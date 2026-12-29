//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// agyProcess is the platform PTY transport for an agy child process:
// Unix uses a real pty master; Windows uses ConPTY.
type agyProcess interface {
	ReadOutput(buf []byte) (int, error)
	WriteInput(b []byte) error
	Resize(cols, rows int) error
	CancelRead()
	CancelWrite()
	Close()
	Terminate()
	Kill()
	Wait() error
	// ProcessExited runs in the waiter goroutine immediately after the
	// child exits, before the drain completes. On Windows it closes the
	// pseudoconsole so pending output flushes and the reader reaches EOF.
	ProcessExited()
}

// agyAdapter runs agy inside a real PTY and exposes HookHandler for the
// daemon's /api/v1/hooks/agy endpoint.
type agyAdapter struct {
	cfg  AgyConfig
	sink EventSink
	sid  string

	lifecycleMu     sync.Mutex // serialises Start/Close; Close also cancels in-flight calls
	mu              sync.Mutex
	writeMu         sync.Mutex // serialises PTY writes without blocking Close
	fdMu            sync.Mutex // serialises ResizePTY vs. transport close
	proc            agyProcess
	started         bool
	closed          bool
	hooksRegistered bool
	done            chan struct{}
	drainDone       chan struct{}
	readCancelOnce  sync.Once
	finishOnce      sync.Once
	waitErr         error
	pending         map[string]chan protocol.ApprovalDecision // approvalID -> answer

	ring       *ptyRing
	transcript *transcriptTailer
	stream     *ptyStream

	conversationID string
}

// NewAgyAdapter prepares (but does not start) an agy PTY session.
func NewAgyAdapter(sessionID string, cfg AgyConfig, sink EventSink) SessionRuntime {
	a := &agyAdapter{
		cfg:            cfg,
		sink:           sink,
		sid:            sessionID,
		conversationID: cfg.ResumeConversationID,
		done:           make(chan struct{}),
		drainDone:      make(chan struct{}),
		pending:        map[string]chan protocol.ApprovalDecision{},
		ring:           newPtyRing(64 << 10),
		stream:         newPTYStream(ptyReplayBytes),
	}
	a.transcript = newTranscriptTailer(a.emit)
	a.transcript.start() // idle until bind() sets a path
	return a
}

func (a *agyAdapter) emit(ev protocol.Event) {
	ev.SessionID = a.sid
	if a.sink != nil {
		a.sink(ev)
	}
}

// Start spawns agy inside a PTY and begins draining output. When
// RegisterHooks is set it fails hard when the forwarder cannot be
// wired: an agy without hooks runs with no approval gate.
func (a *agyAdapter) Start(ctx context.Context) error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	a.mu.Lock()
	alreadyClosed := a.closed
	alreadyStarted := a.started || a.proc != nil
	a.mu.Unlock()
	if alreadyClosed {
		return errors.New("agy session closed")
	}
	if alreadyStarted {
		return errors.New("agy session already started")
	}
	resolved := resolveAgentExecutable("agy", a.cfg.Binary)
	if !resolved.Found {
		return fmt.Errorf("agy executable unavailable: %s", resolved.Warning)
	}
	hooksRegistered := false
	if a.cfg.RegisterHooks {
		command, err := hookCommand(a.cfg)
		if err != nil {
			return err
		}
		if err := registerHooks(a.cfg.Cwd, command); err != nil {
			return fmt.Errorf("hooks.json registration: %w", err)
		}
		hooksRegistered = true
	}

	// Configured binary, spawned under a PTY on the host — the adapter's
	// purpose; argv never passes through a shell except the validated
	// Windows batch-shim fallback built by buildAgentCommand.
	cmd, err := buildAgentCommand(resolved, a.cfg.Args)
	if err != nil {
		if hooksRegistered {
			deregisterHooks(a.cfg.Cwd)
		}
		return fmt.Errorf("agy command: %w", err)
	}
	cmd.Dir = a.cfg.Cwd
	baseEnv := []string{
		"AMATE_DAEMON_URL=" + a.cfg.DaemonURL,
		"AMATE_SESSION_ID=" + a.sid,
		"AMATE_TOKEN=" + a.cfg.Token,
	}
	withAgentEnv(cmd, resolved, append(baseEnv, a.cfg.Env...)...)

	proc, err := startAgyProcess(cmd, 40, 120)
	if err != nil {
		if hooksRegistered {
			deregisterHooks(a.cfg.Cwd)
		}
		return fmt.Errorf("pty start %s: %w", resolved.Path, err)
	}
	a.mu.Lock()
	a.proc = proc
	a.started = true
	a.hooksRegistered = hooksRegistered
	a.mu.Unlock()

	go a.drainPTY(proc)
	go func() {
		a.waitErr = proc.Wait()
		proc.ProcessExited()
		a.cancelWrite()
		a.mu.Lock()
		exited := a.closed
		a.mu.Unlock()
		if !exited {
			a.emit(protocol.Event{Type: protocol.EventStatusChanged,
				Status: protocol.StatusError,
				Detail: fmt.Sprintf("agy exited: %v", a.waitErr)})
		}
		a.finish()
	}()
	return nil
}

// finish closes a.done exactly once — via the process waiter, or via
// Close when the process never started.
func (a *agyAdapter) finish() {
	a.finishOnce.Do(func() { close(a.done) })
}

// closePTY closes the platform PTY under fdMu so resize cannot race a
// transport close. Safe to call multiple times.
func (a *agyAdapter) closePTY() {
	a.fdMu.Lock()
	defer a.fdMu.Unlock()
	if a.proc != nil {
		a.proc.Close()
	}
}

// cancelRead unblocks a blocked drain even when a descendant still
// holds the slave open or a ConPTY output pipe is stalled.
func (a *agyAdapter) cancelRead() {
	a.readCancelOnce.Do(func() {
		a.fdMu.Lock()
		defer a.fdMu.Unlock()
		if a.proc != nil {
			a.proc.CancelRead()
		}
	})
}

// cancelWrite unblocks a blocked input write without waiting for
// descriptor closure.
func (a *agyAdapter) cancelWrite() {
	a.fdMu.Lock()
	p := a.proc
	a.fdMu.Unlock()
	if p != nil {
		p.CancelWrite()
	}
}

// drainPTY reads the PTY continuously so the child never stalls,
// feeding the ring buffer for Snapshot() and the sequenced stream
// for interactive terminal attach. It is the only place that ends
// the output stream for a started process: the final Closed chunk is
// appended strictly after the last read, then the transport is closed
// and drainDone unblocks Close.
func (a *agyAdapter) drainPTY(p agyProcess) {
	defer close(a.drainDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := p.ReadOutput(buf)
		if n > 0 {
			a.ring.Write(buf[:n])
			a.stream.Append(buf[:n])
		}
		if err != nil || n == 0 {
			break
		}
	}
	a.stream.Close()
	a.closePTY()
}

// PTYStream exposes agy's live sequenced PTY output for terminal
// attach (GET /api/v1/sessions/{id}/pty/stream).
func (a *agyAdapter) PTYStream() *ptyStream { return a.stream }

// WriteRawPTY writes raw bytes (already-decoded input) to agy's PTY.
func (a *agyAdapter) WriteRawPTY(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return a.writeTTY(data)
}

// ResizePTY changes agy's PTY window size, synchronized with every
// transport close path via fdMu.
func (a *agyAdapter) ResizePTY(cols, rows int) error {
	if err := validTermSize(cols, rows); err != nil {
		return err
	}
	a.fdMu.Lock()
	a.mu.Lock()
	p := a.proc
	closed := a.closed
	a.mu.Unlock()
	if closed || p == nil {
		a.fdMu.Unlock()
		return errors.New("agy session closed")
	}
	err := p.Resize(cols, rows)
	a.fdMu.Unlock()
	if err != nil {
		return err
	}
	a.mu.Lock()
	stopped := a.closed
	a.mu.Unlock()
	if stopped {
		return errors.New("agy session closed")
	}
	return nil
}

// SendPrompt writes the message plus carriage return to the PTY.
func (a *agyAdapter) SendPrompt(ctx context.Context, message string, steer bool) error {
	a.emit(protocol.Event{Type: protocol.EventUserMessage, Text: message})
	return a.writeTTY([]byte(message + "\r"))
}

func (a *agyAdapter) writeTTY(b []byte) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.mu.Lock()
	if a.closed || a.proc == nil {
		a.mu.Unlock()
		return errors.New("agy session closed")
	}
	p := a.proc
	a.mu.Unlock()
	if err := p.WriteInput(b); err != nil {
		return err
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("agy session closed")
	}
	return nil
}

var agyKeys = map[string]string{
	"Enter": "\r", "Esc": "\x1b", "Ctrl-C": "\x03", "Ctrl-D": "\x04",
	"Tab": "\t", "Backspace": "\x7f",
	"y": "y", "n": "n", "1": "1", "2": "2",
}

// SendKeys maps named keys to control bytes; anything else is sent as
// literal text.
func (a *agyAdapter) SendKeys(ctx context.Context, keys string) error {
	if seq, ok := agyKeys[keys]; ok {
		return a.writeTTY([]byte(seq))
	}
	return a.writeTTY([]byte(keys))
}

// cancelPendingApprovals unblocks every pending PreToolUse hook with a
// cancelled decision and emits approval.resolved exactly once.
func (a *agyAdapter) cancelPendingApprovals(reason string) {
	a.mu.Lock()
	type pendingApproval struct {
		id string
		ch chan protocol.ApprovalDecision
	}
	open := make([]pendingApproval, 0, len(a.pending))
	for id, ch := range a.pending {
		open = append(open, pendingApproval{id: id, ch: ch})
		delete(a.pending, id)
	}
	a.mu.Unlock()
	for _, p := range open {
		select {
		case p.ch <- protocol.ApprovalDecision{RequestID: p.id, Cancelled: true, Reason: reason}:
		default:
		}
		a.emit(protocol.Event{Type: protocol.EventApprovalResolved,
			Decision: &protocol.ApprovalDecision{RequestID: p.id, Cancelled: true, Reason: reason}})
	}
}

// Abort clears pending approvals and interrupts with Ctrl-C.
func (a *agyAdapter) Abort(ctx context.Context) error {
	a.cancelPendingApprovals("turn aborted")
	return a.writeTTY([]byte("\x03"))
}

// ResolveApproval unblocks a PreToolUse handler waiting on a decision.
func (a *agyAdapter) ResolveApproval(ctx context.Context, d protocol.ApprovalDecision) error {
	a.mu.Lock()
	ch, ok := a.pending[d.RequestID]
	a.mu.Unlock()
	if !ok {
		return ErrNoPendingApproval
	}
	// Deliver first — only a decision that actually reached the hook
	// goroutine gets resolved. On ctx failure the pending entry stays,
	// so the resolve can be retried.
	select {
	case ch <- d:
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	delete(a.pending, d.RequestID)
	a.mu.Unlock()
	// The manager restores `running` itself when the last pending
	// approval of a needs_you session resolves — adapters never emit
	// that transition, so it can never arrive stale after a settle.
	a.emit(protocol.Event{Type: protocol.EventApprovalResolved, Decision: &d})
	return nil
}

// Snapshot returns recent terminal text.
func (a *agyAdapter) Snapshot() string { return a.ring.String() }

// Close terminates the PTY child: graceful terminate, bounded wait,
// force kill. For a started process drainPTY owns the final Closed
// chunk; Close waits for drain completion (expiring the read deadline
// or closing the ConPTY output if the reader stalls) so no buffered
// output is lost. A process that never started has no drain goroutine,
// so Close ends the stream directly.
func (a *agyAdapter) Close(ctx context.Context) error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	a.mu.Lock()
	a.closed = true
	p := a.proc
	started := a.started
	hooksRegistered := a.hooksRegistered
	a.hooksRegistered = false // double Close must not deregister twice
	a.mu.Unlock()

	// Terminate before closing the input side: on Windows synchronous
	// input closure may wait on a blocked write, so termination must not
	// depend on it completing first.
	if p != nil {
		p.Terminate()
	}
	a.cancelWrite()
	if hooksRegistered {
		deregisterHooks(a.cfg.Cwd)
	}
	if p != nil {
		deadline := 5 * time.Second
		if d, ok := ctx.Deadline(); ok {
			if rem := time.Until(d); rem < deadline {
				deadline = rem
			}
		}
		select {
		case <-a.done:
		case <-time.After(deadline):
			p.Kill()
			<-a.done
		}
	}
	if started {
		// Wait for drain to emit its final chunk and close the PTY.
		select {
		case <-a.drainDone:
		case <-time.After(2 * time.Second):
			// Descendant may still hold the slave; expire the read
			// deadline or close the output side instead of relying on close.
			a.cancelRead()
			<-a.drainDone
		}
	} else {
		a.stream.Close()
	}
	// These run even when the process never started: pending hook
	// callers must be denied and the tailer must stop.
	a.transcript.stop()
	a.mu.Lock()
	for id, ch := range a.pending {
		delete(a.pending, id)
		select {
		case ch <- protocol.ApprovalDecision{RequestID: id, Reason: "session closed"}:
		default:
		}
	}
	a.mu.Unlock()
	a.finish() // unblock any pending PreToolUse select
	return nil
}

// noteConversation binds the root agy conversation identity from hook
// payloads and notifies the manager once. Child/sub-agent hooks
// (conversationId differs from rootConversationId) are not owned by
// this Amate session and return owned=false. A bound identity is never
// overwritten: drift is rejected so resume cannot silently attach to a
// different conversation.
func (a *agyAdapter) noteConversation(convID, rootID string) (owned bool, err error) {
	if convID == "" && rootID == "" {
		return true, nil
	}
	if convID != "" && rootID != "" && convID != rootID {
		return false, nil
	}
	id := rootID
	if id == "" {
		id = convID
	}
	a.mu.Lock()
	existing := a.conversationID
	if existing != "" && existing != id {
		a.mu.Unlock()
		return false, fmt.Errorf("agy conversation identity changed from %q to %q", existing, id)
	}
	changed := existing == ""
	if changed {
		a.conversationID = id
	}
	cb := a.cfg.OnConversation
	a.mu.Unlock()
	if changed && cb != nil {
		cb(id)
	}
	return true, nil
}

// HandleHook serves one agy hook event and returns the JSON result the
// hook forwarder must print to stdout. It never returns an empty result
// for PreToolUse.
func (a *agyAdapter) HandleHook(ctx context.Context, event string, raw json.RawMessage) (any, error) {
	var p agyHookPayload
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			if event == "PreToolUse" {
				// never a bare error for PreToolUse — explicit deny
				return map[string]any{
					"decision": "deny",
					"reason":   "unparsable hook payload",
				}, nil
			}
			return nil, fmt.Errorf("bad hook payload: %w", err)
		}
	}
	owned, idErr := a.noteConversation(p.ConversationID, p.RootConversationID)
	if idErr != nil {
		if event == "PreToolUse" {
			return map[string]any{"decision": "deny", "reason": idErr.Error()}, nil
		}
		return nil, idErr
	}
	if owned && p.TranscriptPath != "" {
		a.transcript.bindMode(p.TranscriptPath, a.cfg.ResumeConversationID != "")
	}
	if !owned && event != "PreToolUse" {
		return map[string]any{}, nil
	}
	switch event {
	case "SessionStart":
		a.emit(protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusIdle, Detail: "agy session started"})
		return map[string]any{}, nil
	case "PreInvocation":
		a.emit(protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusRunning})
		return map[string]any{}, nil
	case "PreToolUse":
		return a.handlePreToolUse(ctx, &p)
	case "PostToolUse":
		var isErr bool
		if p.Error != "" {
			isErr = true
		}
		ev := protocol.Event{Type: protocol.EventToolEnd, IsError: isErr}
		if p.ToolCall != nil {
			ev.ToolCallID = p.ToolCall.ID
			ev.ToolName = p.ToolCall.Name
		}
		ev.ToolResult = p.Error
		a.emit(ev)
		a.transcript.poll()
		return map[string]any{}, nil
	case "Stop":
		a.transcript.poll() // synchronous final read before turn.done
		if p.Error != "" {
			a.emit(protocol.Event{Type: protocol.EventTurnError,
				IsError: true, Detail: p.Error})
			a.emit(protocol.Event{Type: protocol.EventStatusChanged,
				Status: protocol.StatusError, Detail: p.Error})
		} else {
			a.emit(protocol.Event{Type: protocol.EventTurnDone})
			a.emit(protocol.Event{Type: protocol.EventStatusChanged,
				Status: protocol.StatusDone})
		}
		// Any non-"continue" decision lets the agent stop — returned
		// explicitly so the forwarder's contract stays readable.
		return map[string]any{"decision": "stop"}, nil
	default:
		return map[string]any{}, nil
	}
}

// handlePreToolUse implements the approval bridge. It ALWAYS returns an
// explicit {"decision": ...} — auto mode allows, manual mode blocks on
// ResolveApproval and denies on cancellation/close/error.
func (a *agyAdapter) handlePreToolUse(ctx context.Context, p *agyHookPayload) (any, error) {
	tc := agyHookToolCall{}
	if p.ToolCall != nil {
		tc = *p.ToolCall
	}
	a.emit(protocol.Event{Type: protocol.EventToolStart,
		ToolCallID: tc.ID, ToolName: tc.Name, ToolArgs: tc.Args})

	if a.cfg.ApprovalMode != protocol.ApprovalManual {
		return map[string]any{"decision": "allow"}, nil
	}

	reqID := fmt.Sprintf("agy-%s-%d", a.sid, time.Now().UnixNano())
	ch := make(chan protocol.ApprovalDecision, 1)
	a.mu.Lock()
	a.pending[reqID] = ch
	a.mu.Unlock()

	// dropPending removes our pending entry and reports whether we
	// won the race against ResolveApproval; the winner emits a
	// cancelled approval.resolved so the manager's needs-you state
	// cannot leak a phantom pending request.
	dropPending := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		_, still := a.pending[reqID]
		delete(a.pending, reqID)
		return still
	}
	cancelled := func(reason string) (any, error) {
		if dropPending() {
			a.emit(protocol.Event{Type: protocol.EventApprovalResolved,
				Decision: &protocol.ApprovalDecision{
					RequestID: reqID, Cancelled: true, Reason: reason}})
		}
		return map[string]any{"decision": "deny", "reason": reason}, nil
	}

	a.emit(protocol.Event{
		Type:   protocol.EventApprovalRequested,
		Status: protocol.StatusNeedsYou,
		Approval: &protocol.ApprovalRequest{
			ID: reqID, SessionID: a.sid, Kind: protocol.ApprovalToolPermission,
			Title:    "Allow tool " + tc.Name + "?",
			Message:  fmt.Sprintf("agy requests %s", tc.Name),
			ToolName: tc.Name, ToolArgs: tc.Args, CreatedAt: time.Now(),
		},
	})
	a.emit(protocol.Event{Type: protocol.EventStatusChanged,
		Status: protocol.StatusNeedsYou, Detail: "tool approval: " + tc.Name})

	select {
	case d := <-ch:
		dropPending()
		switch {
		case d.Cancelled:
			return map[string]any{"decision": "deny", "reason": "cancelled"}, nil
		case d.Allow:
			return map[string]any{"decision": "allow"}, nil
		default:
			reason := d.Reason
			if reason == "" {
				reason = "denied by user"
			}
			return map[string]any{"decision": "deny", "reason": reason}, nil
		}
	case <-ctx.Done():
		return cancelled("request cancelled")
	case <-a.done:
		return cancelled("session closed")
	}
}

// amateHookName namespaces amate's entry inside a workspace's
// .agents/hooks.json so it merges with — never overwrites — existing
// user/project hooks (e.g. mini-trellis).
const amateHookName = "amate"

// amateHookTimeout is deliberately generous: a manual PreToolUse hook
// blocks on a human decision far longer than agy's 30s default.
const amateHookTimeout = 600

// HookCommandForExecutable formats the hook command for a specific
// forwarder executable, using platform-appropriate quoting.
func HookCommandForExecutable(exe string) string {
	return quoteHookCommand(exe) + " hook"
}

// hookCommand resolves how agy invokes the forwarder. cfg.HookCommand
// wins (tests, Local desktop, custom layouts); otherwise the platform
// default resolves a sibling CLI or PATH entry (never the host binary,
// which has no hook dispatch).
func hookCommand(cfg AgyConfig) (string, error) {
	if cfg.HookCommand != "" {
		return cfg.HookCommand, nil
	}
	exe, err := defaultHookForwarderExecutable()
	if err != nil {
		return "", err
	}
	if exe == "" {
		return "", errors.New("amate hook forwarder executable not found")
	}
	return HookCommandForExecutable(exe), nil
}

// amateHookEntry is the hooks.json document fragment registered under
// amateHookName. SessionStart/Pre/PostInvocation/Stop are flat handler
// lists; PreToolUse/PostToolUse are matcher-grouped (see agy's builtin
// agy-customizations skill docs).
func amateHookEntry(command string) map[string]any {
	flat := func(timeout int) []any {
		return []any{map[string]any{
			"type": "command", "command": command, "timeout": timeout}}
	}
	grouped := func(timeout int) []any {
		return []any{map[string]any{
			"matcher": "*",
			"hooks": []any{map[string]any{
				"type": "command", "command": command, "timeout": timeout}},
		}}
	}
	return map[string]any{
		"SessionStart":   flat(30),
		"PreInvocation":  flat(30),
		"PostInvocation": flat(30),
		"Stop":           flat(60),
		"PreToolUse":     grouped(amateHookTimeout),
		"PostToolUse":    grouped(30),
	}
}

// isAmateHookCommand reports whether command has the forwarder
// executable and trailing "hook" argument that Amate writes.
func isAmateHookCommand(command string) bool {
	const suffix = " hook"
	if !strings.HasSuffix(command, suffix) {
		return false
	}
	exe := strings.TrimSuffix(command, suffix)
	if exe == "" {
		return false
	}
	switch {
	case strings.HasPrefix(exe, "'"):
		if len(exe) < 2 || !strings.HasSuffix(exe, "'") {
			return false
		}
		inner := exe[1 : len(exe)-1]
		parts := strings.Split(inner, `'\''`)
		for _, part := range parts {
			if strings.Contains(part, "'") {
				return false
			}
		}
		exe = strings.Join(parts, "'")
	case strings.HasPrefix(exe, `"`):
		if len(exe) < 2 || !strings.HasSuffix(exe, `"`) {
			return false
		}
		exe = exe[1 : len(exe)-1]
		if strings.Contains(exe, `"`) {
			return false
		}
	default:
		if strings.ContainsAny(exe, " \t\r\n\"'") {
			return false
		}
	}
	idx := strings.LastIndexAny(exe, `/\`)
	base := strings.ToLower(exe[idx+1:])
	return base == "amate" || base == "amate.exe"
}

// isAmateOwnedHookEntry reports whether raw is exactly an entry
// generated by amateHookEntry, and returns its forwarder command when
// it is safe to reclaim.
func isAmateOwnedHookEntry(raw json.RawMessage) (string, bool) {
	entry := map[string]any{}
	if err := json.Unmarshal(raw, &entry); err != nil || entry == nil {
		return "", false
	}
	events, ok := entry["SessionStart"].([]any)
	if !ok || len(events) == 0 {
		return "", false
	}
	first, ok := events[0].(map[string]any)
	if !ok {
		return "", false
	}
	command, ok := first["command"].(string)
	if !ok || !isAmateHookCommand(command) {
		return "", false
	}
	var rawNorm any
	if err := json.Unmarshal(raw, &rawNorm); err != nil {
		return "", false
	}
	rawBytes, err := json.Marshal(rawNorm)
	if err != nil {
		return "", false
	}
	wantBytes, err := json.Marshal(amateHookEntry(command))
	if err != nil {
		return "", false
	}
	var wantNorm any
	if err := json.Unmarshal(wantBytes, &wantNorm); err != nil {
		return "", false
	}
	wantCanon, err := json.Marshal(wantNorm)
	if err != nil || !bytes.Equal(rawBytes, wantCanon) {
		return "", false
	}
	return command, true
}

// hookReg records what amate changed in a workspace's
// .agents/hooks.json so the LAST release can restore exactly that.
type hookReg struct {
	orig    []byte      // file bytes before our write (nil = absent)
	mode    os.FileMode // original file mode
	existed bool        // hooks.json existed before us
	madeDir bool        // we created .agents (removed only if still empty)
	wrote   []byte      // bytes we last wrote (current-state check)
	refs    int
	command string
}

// hookRegs serializes the ENTIRE registry operation — lookup, ref
// accounting, file IO and release — so two sessions can never split a
// registration or interleave write/restore. Hook ops are rare (once
// per session start/close), so one lock is cheap and simple.
var hookRegs = struct {
	mu   sync.Mutex
	regs map[string]*hookReg
}{regs: map[string]*hookReg{}}

// registerHooks merges the amate entry into <cwd>/.agents/hooks.json,
// preserving all other keys, original bytes/mode, and sibling
// sessions. Refuses: symlinked .agents or file, non-regular files,
// unparseable JSON, JSON `null`, and a pre-existing `"amate"` key that
// is not an Amate-managed hook. A stale Amate-managed entry is
// reclaimed, with it removed from the snapshot so cleanup never
// restores a dead forwarder.
func registerHooks(cwd, command string) error {
	if cwd == "" {
		return errors.New("no session cwd")
	}
	dir := filepath.Join(cwd, ".agents")
	file := filepath.Join(dir, "hooks.json")

	hookRegs.mu.Lock()
	defer hookRegs.mu.Unlock()
	if reg := hookRegs.regs[cwd]; reg != nil && reg.refs > 0 {
		if reg.command != command {
			return fmt.Errorf("hook command conflict in %s: %q already registered", cwd, reg.command)
		}
		reg.refs++
		return nil
	}

	// First registration: refuse dangerous paths, snapshot the file.
	// Only publish into hookRegs.regs after the write succeeds so a
	// failed registration never leaves an empty entry behind.
	reg := &hookReg{}
	di, err := os.Lstat(dir)
	switch {
	case err == nil:
		if di.Mode()&os.ModeSymlink != 0 || !di.IsDir() {
			return fmt.Errorf("%s is a symlink or non-directory; not writing hooks", dir)
		}
	case errors.Is(err, os.ErrNotExist):
		reg.madeDir = true
	default:
		return err
	}

	info, err := os.Lstat(file)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%s is a symlink or non-regular file; not writing hooks", file)
		}
		orig, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		doc := map[string]json.RawMessage{}
		if len(strings.TrimSpace(string(orig))) > 0 {
			if err := json.Unmarshal(orig, &doc); err != nil {
				return fmt.Errorf("existing %s unparsable, not touching it: %w", file, err)
			}
			if doc == nil { // `null` document
				return fmt.Errorf("existing %s is JSON null; refusing to replace it", file)
			}
			if clashRaw, clash := doc[amateHookName]; clash {
				if _, owned := isAmateOwnedHookEntry(clashRaw); !owned {
					return fmt.Errorf("%s defines an %q hook that amate did not generate; refusing to overwrite (remove or rename that key)", file, amateHookName)
				}
				log.Printf("amated: reclaimed stale amate hook in %s", file)
				delete(doc, amateHookName)
				if len(doc) > 0 {
					stripped, err := json.MarshalIndent(doc, "", "  ")
					if err != nil {
						return err
					}
					reg.orig = append(stripped, '\n')
					reg.mode = info.Mode().Perm()
					reg.existed = true
				} else {
					reg.orig = nil
					reg.mode = info.Mode().Perm()
					reg.existed = false
				}
			} else {
				reg.orig, reg.mode, reg.existed = orig, info.Mode().Perm(), true
			}
		} else {
			reg.orig, reg.mode, reg.existed = orig, info.Mode().Perm(), true
		}
	case errors.Is(err, os.ErrNotExist):
		reg.orig, reg.mode, reg.existed = nil, 0o644, false
	default:
		return err
	}

	wrote, err := writeHooksFile(file, command, reg.orig, reg.mode)
	if err != nil {
		return err
	}
	reg.wrote, reg.command, reg.refs = wrote, command, 1
	hookRegs.regs[cwd] = reg
	return nil
}

// writeHooksFile merges the amate entry into the doc described by
// orig and writes atomically preserving mode. Returns the bytes
// written so the release can detect foreign edits.
func writeHooksFile(file, command string, orig []byte, mode os.FileMode) ([]byte, error) {
	doc := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(orig))) > 0 {
		if err := json.Unmarshal(orig, &doc); err != nil {
			return nil, err
		}
		if doc == nil {
			return nil, errors.New("hooks.json is JSON null")
		}
	}
	entry, err := json.Marshal(amateHookEntry(command))
	if err != nil {
		return nil, err
	}
	doc[amateHookName] = entry
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	if mode == 0 {
		mode = 0o644
	}
	return out, writeFileAtomicMode(filepath.Dir(file), filepath.Base(file), out, mode)
}

// deregisterHooks drops this session's reference. The last reference
// restores exactly what existed before amate — but only while the
// file still holds content we wrote; concurrent foreign edits are
// preserved by stripping just our entry, and foreign content we can't
// parse is never touched.
func deregisterHooks(cwd string) {
	if cwd == "" {
		return
	}
	hookRegs.mu.Lock()
	defer hookRegs.mu.Unlock()
	reg := hookRegs.regs[cwd]
	if reg == nil || reg.refs <= 0 {
		return
	}

	reg.refs--
	if reg.refs > 0 {
		return
	}
	delete(hookRegs.regs, cwd)

	dir := filepath.Join(cwd, ".agents")
	file := filepath.Join(dir, "hooks.json")

	// Re-verify directory and file safety before modifying anything.
	di, err := os.Lstat(dir)
	if err != nil {
		return
	}
	if di.Mode()&os.ModeSymlink != 0 || !di.IsDir() {
		log.Printf("amated: %s became a symlink or non-directory; leaving untouched", dir)
		return
	}
	fi, err := os.Lstat(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && reg.madeDir {
			if ents, derr := os.ReadDir(dir); derr == nil && len(ents) == 0 {
				_ = os.Remove(dir) // undo the dir we made; leftover is harmless
			}
		}
		return
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		log.Printf("amated: %s became a symlink or non-regular file; leaving untouched", file)
		return
	}

	cur, err := os.ReadFile(file)
	if err != nil {
		return
	}
	if !bytes.Equal(cur, reg.wrote) {
		// Someone else changed the file. Strip ONLY our entry if it
		// still matches what we wrote; if our key was removed or
		// replaced by the user, leave their file untouched.
		doc := map[string]json.RawMessage{}
		if err := json.Unmarshal(cur, &doc); err != nil || doc == nil {
			log.Printf("amated: %s changed outside amate and is unparsable; leaving untouched", file)
			return
		}
		curEntry, ok := doc[amateHookName]
		if !ok {
			return
		}
		var curVal, oursVal any
		oursRaw, _ := json.Marshal(amateHookEntry(reg.command))
		if json.Unmarshal(curEntry, &curVal) != nil || json.Unmarshal(oursRaw, &oursVal) != nil {
			return
		}
		curNorm, _ := json.Marshal(curVal)
		oursNorm, _ := json.Marshal(oursVal)
		if !bytes.Equal(curNorm, oursNorm) {
			log.Printf("amated: %q entry in %s was modified externally; leaving untouched", amateHookName, file)
			return
		}
		delete(doc, amateHookName)
		if len(doc) == 0 && !reg.existed {
			// A failed remove leaves our merged hook LIVE in the
			// workspace — that is a real defect, so log it.
			if err := os.Remove(file); err != nil {
				log.Printf("amated: unregister agy hook %s: %v "+
					"(merged hook remains active)", file, err)
			}
			if reg.madeDir {
				if ents, derr := os.ReadDir(dir); derr == nil && len(ents) == 0 {
					_ = os.Remove(dir) // best-effort dir cleanup
				}
			}
			return
		}
		out, err := json.MarshalIndent(doc, "", "  ")
		if err == nil {
			mode := fi.Mode().Perm()
			if mode == 0 {
				mode = 0o644
			}
			// A failed restore-write leaves the merged hook LIVE.
			if werr := writeFileAtomicMode(dir, "hooks.json",
				append(out, '\n'), mode); werr != nil {
				log.Printf("amated: restore %s: %v "+
					"(merged hook remains active)", file, werr)
			}
		}
		return
	}
	// Content is still ours: restore the exact pre-registration state.
	if reg.existed {
		mode := reg.mode
		if mode == 0 {
			mode = 0o644
		}
		// A failed restore-write leaves the merged hook LIVE.
		if werr := writeFileAtomicMode(dir, "hooks.json", reg.orig, mode); werr != nil {
			log.Printf("amated: restore %s: %v "+
				"(merged hook remains active)", file, werr)
		}
	} else {
		// A failed remove leaves the merged hook LIVE — log it.
		if err := os.Remove(file); err != nil {
			log.Printf("amated: unregister agy hook %s: %v "+
				"(merged hook remains active)", file, err)
		}
		if reg.madeDir {
			if ents, derr := os.ReadDir(dir); derr == nil && len(ents) == 0 {
				_ = os.Remove(dir) // best-effort dir cleanup
			}
		}
	}
}
