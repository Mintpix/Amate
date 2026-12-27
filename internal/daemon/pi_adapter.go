//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// PiConfig configures a pi --mode rpc subprocess.
type PiConfig struct {
	// Binary is the pi executable (default "pi").
	Binary string
	// Optionally override the executable resolver in tests.
	Resolved *resolvedExec
	// Args replaces the default ["--mode", "rpc"].
	Args []string
	// Cwd is the session working directory.
	Cwd string
	// Env carries extra environment entries for the child (e.g.
	// AMATE_DAEMON_URL for extensions).
	Env []string
}

// piAdapter drives `pi --mode rpc`: LF-framed JSONL commands on stdin,
// responses and session events on stdout.
type piAdapter struct {
	cfg  PiConfig
	sink EventSink
	sid  string

	mu      sync.Mutex
	stdin   io.WriteCloser
	pending map[string]chan rpcResponse
	uiPend  map[string]*pendingUI
	closed  bool
	exited  bool
	idSeq   int
	lines   []string // recent event summaries for Snapshot()
	launch  string   // resolved executable + args for diagnostics
	stderr  string   // bounded stderr captured from the child

	cmd      *exec.Cmd
	done     chan struct{} // closed when stdout reaches EOF (command waiters)
	diagDone chan struct{} // closed after cmd.Wait, stderr drain and exit diagnostics
	waited   chan struct{} // closed after cmd.Wait() returns
	waitE    error         // process wait result
}

type rpcResponse struct {
	Success bool
	Error   string
	Data    json.RawMessage
}

type pendingUI struct {
	method string
}

// NewPiAdapter prepares (but does not start) a pi RPC session emitting
// events for sessionID into sink.
func NewPiAdapter(sessionID string, cfg PiConfig, sink EventSink) SessionRuntime {
	return &piAdapter{
		cfg:      cfg,
		sink:     sink,
		sid:      sessionID,
		pending:  map[string]chan rpcResponse{},
		uiPend:   map[string]*pendingUI{},
		done:     make(chan struct{}),
		diagDone: make(chan struct{}),
		waited:   make(chan struct{}),
	}
}

func (a *piAdapter) emit(ev protocol.Event) {
	ev.SessionID = a.sid
	a.mu.Lock()
	if len(a.lines) >= 32 {
		a.lines = a.lines[1:]
	}
	a.lines = append(a.lines, fmt.Sprintf("%s %s", ev.Timestamp.Format("15:04:05"), ev.Type))
	a.mu.Unlock()
	if a.sink != nil {
		a.sink(ev)
	}
}

func (a *piAdapter) note(line string) {
	a.mu.Lock()
	if len(a.lines) >= 32 {
		a.lines = a.lines[1:]
	}
	a.lines = append(a.lines, line)
	a.mu.Unlock()
}

// Start launches `pi --mode rpc` and the read loop.
func (a *piAdapter) Start(ctx context.Context) error {
	resolved := resolveAgentExecutable("pi", a.cfg.Binary)
	if a.cfg.Resolved != nil {
		resolved = *a.cfg.Resolved
	}
	if !resolved.Found {
		return fmt.Errorf("pi executable unavailable: %s", resolved.Warning)
	}
	args := a.cfg.Args
	if args == nil {
		args = []string{"--mode", "rpc"}
	}
	launch := formatLaunch(resolved, args)
	// Config comes from the daemon operator/session spec, not from the
	// agent or the network: exec of a configured binary is the point of
	// this adapter (host-only package).
	cmd, err := buildAgentCommand(resolved, args)
	if err != nil {
		return fmt.Errorf("pi command (%s): %w", launch, err)
	}
	cmd.Dir = a.cfg.Cwd
	cmd.Env = append(os.Environ(), a.cfg.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("pi stdin (%s): %w", launch, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pi stdout (%s): %w", launch, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("pi stderr (%s): %w", launch, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pi (%s): %w", launch, err)
	}
	a.mu.Lock()
	a.cmd = cmd
	a.stdin = stdin
	a.launch = launch
	a.mu.Unlock()
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		a.captureStderr(stderr)
	}()
	go func() {
		// StdoutPipe docs require the read to finish before Wait;
		// run both in ONE goroutine so no trailing RPC record can
		// be dropped by a racing Wait. done still closes at stdout
		// EOF (before Wait) so command waiters and Close semantics
		// keep observing EOF promptly; exit diagnostics land when
		// Wait and the stderr drain finish.
		a.readLoop(stdout)
		close(a.done)
		waitErr := cmd.Wait()
		a.mu.Lock()
		a.waitE = waitErr
		a.mu.Unlock()
		close(a.waited)
		select {
		case <-stderrDone:
		case <-time.After(500 * time.Millisecond):
		}
		a.finishExit(waitErr)
	}()
	return nil
}

// formatLaunch renders the resolved executable and argv for error
// surfaces so users see exactly what the daemon tried to run.
func formatLaunch(res resolvedExec, args []string) string {
	parts := make([]string, 0, len(args)+2)
	if res.CmdShim != "" {
		parts = append(parts, res.CommandPath+" /d /s /c "+res.CmdShim)
	} else {
		parts = append(parts, res.CommandPath)
	}
	parts = append(parts, res.PrefixArgs...)
	parts = append(parts, args...)
	return strings.Join(parts, " ")
}

// captureStderr drains the child's stderr continuously, keeping the
// last 8 KiB for crash/startup diagnostics.
func (a *piAdapter) captureStderr(r io.Reader) {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
			if b.Len() > 8192 {
				s := b.String()
				s = s[len(s)-8192:]
				b.Reset()
				b.WriteString(s)
			}
		}
		if err != nil {
			break
		}
	}
	a.mu.Lock()
	a.stderr = b.String()
	a.mu.Unlock()
}

func (a *piAdapter) nextID(prefix string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.idSeq++
	return fmt.Sprintf("%s-%d", prefix, a.idSeq)
}

// writeLine serializes one JSON record to stdin.
func (a *piAdapter) writeLine(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.stdin == nil {
		return errors.New("pi session closed")
	}
	_, err = a.stdin.Write(append(data, '\n'))
	if err != nil {
		msg := err.Error()
		if a.launch != "" {
			msg += " (" + a.launch + ")"
		}
		if stderr := strings.TrimSpace(a.stderr); stderr != "" {
			msg += ": " + stderr
		}
		return errors.New(msg)
	}
	return nil
}

// command sends a command and waits for its correlated response.
func (a *piAdapter) command(ctx context.Context, rec map[string]any) (rpcResponse, error) {
	id, _ := rec["id"].(string)
	if id == "" {
		id = a.nextID("req")
		rec["id"] = id
	}
	ch := make(chan rpcResponse, 1)
	a.mu.Lock()
	a.pending[id] = ch
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	}()

	if err := a.writeLine(rec); err != nil {
		return rpcResponse{}, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return rpcResponse{}, a.exitError(ctx)
		}
		if !r.Success {
			return r, fmt.Errorf("pi %s: %s", rec["type"], r.Error)
		}
		return r, nil
	case <-a.done:
		return rpcResponse{}, a.exitError(ctx)
	case <-ctx.Done():
		return rpcResponse{}, ctx.Err()
	}
}

// exitError waits briefly for Wait and the stderr drain to finish so an
// immediate crash reports the exit status and real stderr instead of
// only a bare EOF.
func (a *piAdapter) exitError(ctx context.Context) error {
	select {
	case <-a.diagDone:
	case <-time.After(120 * time.Millisecond):
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	launch, stderr, waitE := a.launch, strings.TrimSpace(a.stderr), a.waitE
	a.mu.Unlock()
	msg := "pi process exited"
	if waitE != nil {
		msg = fmt.Sprintf("pi exited: %v", waitE)
	}
	if launch != "" {
		msg += " (" + launch + ")"
	}
	if stderr != "" {
		msg += ": " + stderr
	}
	return errors.New(msg)
}

// readLoop drains stdout continuously (strict LF framing, tolerant of a
// trailing \r, no line-size cap) and dispatches records. Exit handling
// waits for cmd.Wait and stderr capture in finishExit.
func (a *piAdapter) readLoop(stdout io.Reader) {
	r := bufio.NewReader(stdout)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = []byte(strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"))
			if len(line) > 0 {
				a.handleRecord(line)
			}
		}
		if err != nil {
			return
		}
	}
}

// finishExit publishes a diagnostic error event for an unexpected exit
// (resolved command, argv, exit status and real stderr) before waking
// pending commands and closing done.
func (a *piAdapter) finishExit(waitErr error) {
	a.mu.Lock()
	closed := a.closed
	exited := a.exited
	a.exited = true
	launch := a.launch
	stderr := strings.TrimRight(a.stderr, "\r\n")
	a.mu.Unlock()
	if !closed && !exited {
		detail := "pi process exited unexpectedly"
		if waitErr != nil {
			detail = fmt.Sprintf("pi exited: %v", waitErr)
		}
		if launch != "" {
			detail += "\ncommand: " + launch
		}
		if stderr != "" {
			detail += "\nstderr:\n" + stderr
		} else {
			detail += "\nstderr: (empty)"
		}
		a.emit(protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusError, Detail: detail})
		a.emit(protocol.Event{Type: protocol.EventTurnError,
			Detail: detail, IsError: true})
	}
	for _, ch := range a.allPending() {
		close(ch)
	}
	close(a.diagDone)
}

func (a *piAdapter) allPending() []chan rpcResponse {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]chan rpcResponse, 0, len(a.pending))
	for id, ch := range a.pending {
		delete(a.pending, id)
		out = append(out, ch)
	}
	return out
}

// handleRecord routes one stdout record.
func (a *piAdapter) handleRecord(line []byte) {
	var rec struct {
		ID      string          `json:"id"`
		Type    string          `json:"type"`
		Command string          `json:"command"`
		Success bool            `json:"success"`
		Err     string          `json:"error"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		// Outer envelope failed: not necessarily a turn record at
		// all — log and skip without ending the turn.
		a.note(fmt.Sprintf("unparsed record: %s", truncate(string(line), 120)))
		return
	}
	switch rec.Type {
	case "response":
		a.mu.Lock()
		ch, ok := a.pending[rec.ID]
		a.mu.Unlock()
		if ok {
			ch <- rpcResponse{Success: rec.Success, Error: rec.Err, Data: rec.Data}
		}
	case "agent_start":
		a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	case "agent_settled":
		var settled struct {
			Aborted bool `json:"aborted"`
		}
		if err := json.Unmarshal(line, &settled); err != nil {
			// End the turn as an error rather than reporting a bogus
			// clean finish for an unparseable record.
			a.note(fmt.Sprintf("agent_settled parse: %v", err))
			a.emit(protocol.Event{Type: protocol.EventTurnError,
				Detail: "unparseable agent_settled", IsError: true})
			return
		}
		et := protocol.EventTurnDone
		if settled.Aborted {
			et = protocol.EventTurnError
		}
		a.emit(protocol.Event{Type: et, Detail: "agent settled", IsError: settled.Aborted})
		a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	case "message_update":
		a.handleMessageUpdate(line)
	case "tool_execution_start":
		var e struct {
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			Args       json.RawMessage `json:"args"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			a.note(fmt.Sprintf("tool_execution_start parse: %v", err))
			return
		}
		a.emit(protocol.Event{Type: protocol.EventToolStart,
			ToolCallID: e.ToolCallID, ToolName: e.ToolName, ToolArgs: e.Args})
	case "tool_execution_update":
		var e struct {
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			Partial    json.RawMessage `json:"partialResult"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			a.note(fmt.Sprintf("tool_execution_update parse: %v", err))
			return
		}
		a.emit(protocol.Event{Type: protocol.EventToolUpdate,
			ToolCallID: e.ToolCallID, ToolName: e.ToolName,
			ToolResult: string(e.Partial)})
	case "tool_execution_end":
		var e struct {
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			Result     json.RawMessage `json:"result"`
			IsError    bool            `json:"isError"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			a.note(fmt.Sprintf("tool_execution_end parse: %v", err))
			return
		}
		a.emit(protocol.Event{Type: protocol.EventToolEnd,
			ToolCallID: e.ToolCallID, ToolName: e.ToolName,
			ToolResult: string(e.Result), IsError: e.IsError})
	case "extension_ui_request":
		a.handleUIRequest(line)
	default:
		// turn_start/turn_end/message_start/message_end, compaction,
		// retry, queue events: recorded for Snapshot() but not mapped
		// to chat events in M1.
		var t struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &t) == nil {
			a.note("event " + t.Type)
		}
	}
}

func (a *piAdapter) handleMessageUpdate(line []byte) {
	var rec struct {
		AssistantMessageEvent struct {
			Type         string          `json:"type"`
			Delta        string          `json:"delta"`
			Content      string          `json:"content"`
			ContentIndex int             `json:"contentIndex"`
			ToolCall     json.RawMessage `json:"toolCall"`
			ID           string          `json:"id"`
			ToolName     string          `json:"toolName"`
		} `json:"assistantMessageEvent"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	e := rec.AssistantMessageEvent
	switch e.Type {
	case "text_delta":
		a.emit(protocol.Event{Type: protocol.EventTextDelta, Delta: e.Delta})
	case "text_end":
		a.emit(protocol.Event{Type: protocol.EventTextDone, Text: e.Content})
	case "thinking_delta":
		a.emit(protocol.Event{Type: protocol.EventThinkingDelta, Delta: e.Delta})
	case "thinking_end":
		a.emit(protocol.Event{Type: protocol.EventThinkingDone, Thinking: e.Content})
	case "toolcall_end":
		var tc struct {
			ID   string          `json:"id"`
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		}
		if err := json.Unmarshal(e.ToolCall, &tc); err != nil {
			a.note(fmt.Sprintf("toolCall parse: %v", err))
			return
		}
		a.emit(protocol.Event{Type: protocol.EventToolStart,
			ToolCallID: tc.ID, ToolName: tc.Name, ToolArgs: tc.Args})
	}
}

var dialogMethods = map[string]bool{
	"select": true, "confirm": true, "input": true, "editor": true,
}

func (a *piAdapter) handleUIRequest(line []byte) {
	var req struct {
		ID      string   `json:"id"`
		Method  string   `json:"method"`
		Title   string   `json:"title"`
		Message string   `json:"message"`
		Options []string `json:"options"`
	}
	if err := json.Unmarshal(line, &req); err != nil {
		return
	}
	if !dialogMethods[req.Method] {
		// Fire-and-forget: notify/setStatus/setWidget/setTitle/...
		a.emit(protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusRunning,
			Detail: fmt.Sprintf("pi ui %s: %s", req.Method, firstOf(req.Title, req.Message))})
		return
	}

	// Register the pending request BEFORE emitting the event so a fast
	// ResolveApproval can never miss.
	a.mu.Lock()
	a.uiPend[req.ID] = &pendingUI{method: req.Method}
	a.mu.Unlock()

	kind := map[string]protocol.ApprovalRequestKind{
		"select": protocol.ApprovalSelect, "confirm": protocol.ApprovalConfirm,
		"input": protocol.ApprovalInput, "editor": protocol.ApprovalEditor,
	}[req.Method]
	a.emit(protocol.Event{
		Type:   protocol.EventApprovalRequested,
		Status: protocol.StatusNeedsYou,
		Approval: &protocol.ApprovalRequest{
			ID: req.ID, SessionID: a.sid, Kind: kind,
			Title: req.Title, Message: req.Message, Options: req.Options,
			CreatedAt: time.Now(),
		},
	})
	a.emit(protocol.Event{Type: protocol.EventStatusChanged,
		Status: protocol.StatusNeedsYou, Detail: "agent dialog: " + firstOf(req.Title, req.Method)})
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// SendPrompt maps to the `prompt` (or `steer`) RPC command. When pi
// answers disposition="handled" the input was consumed without
// starting a run — emit turn.done so callers don't wait on
// agent_settled that will never come.
func (a *piAdapter) SendPrompt(ctx context.Context, message string, steer bool) error {
	cmd := "prompt"
	if steer {
		cmd = "steer"
	}
	resp, err := a.command(ctx, map[string]any{"type": cmd, "message": message})
	if err != nil {
		return err
	}
	a.emit(protocol.Event{Type: protocol.EventUserMessage, Text: message})
	if len(resp.Data) > 0 {
		var data struct {
			Disposition string `json:"disposition"`
		}
		// Only a fully parsed response drives the "handled" shortcut;
		// a malformed body must not consume a partially parsed field.
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			a.note(fmt.Sprintf("prompt response parse: %v", err))
		} else if data.Disposition == "handled" {
			a.emit(protocol.Event{Type: protocol.EventTurnDone,
				Detail: "prompt handled, no run started"})
		}
	}
	return nil
}

// Abort sends the abort command, which returns once the session is idle.
func (a *piAdapter) Abort(ctx context.Context) error {
	_, err := a.command(ctx, map[string]any{"type": "abort"})
	return err
}

// ResolveApproval writes the extension_ui_response for a pending
// dialog request and emits approval.resolved.
func (a *piAdapter) ResolveApproval(ctx context.Context, d protocol.ApprovalDecision) error {
	a.mu.Lock()
	pu, ok := a.uiPend[d.RequestID]
	a.mu.Unlock()
	if !ok {
		return ErrNoPendingApproval
	}

	resp := map[string]any{"type": "extension_ui_response", "id": d.RequestID}
	switch {
	case d.Cancelled:
		resp["cancelled"] = true
	case pu.method == "confirm":
		resp["confirmed"] = d.Allow
	default:
		resp["value"] = d.Value
		if d.Value == "" && d.Allow {
			resp["value"] = ""
		}
	}
	// Deliver first — only a response that actually reached the agent
	// gets resolved. On write failure the pending entry is restored so
	// the resolve can be retried, and nothing bogus is emitted. The
	// manager restores `running` itself when the last pending approval
	// of a needs_you session resolves, so no adapter running event can
	// ever arrive stale and overwrite a settled status.
	if err := a.writeLine(resp); err != nil {
		a.mu.Lock()
		a.uiPend[d.RequestID] = pu
		a.mu.Unlock()
		return err
	}
	a.mu.Lock()
	delete(a.uiPend, d.RequestID)
	a.mu.Unlock()
	a.emit(protocol.Event{Type: protocol.EventApprovalResolved, Decision: &d})
	return nil
}

// SendKeys is unsupported: pi RPC has no terminal input channel.
func (a *piAdapter) SendKeys(ctx context.Context, keys string) error {
	return ErrUnsupported
}

// Snapshot returns a short textual summary of recent activity.
func (a *piAdapter) Snapshot() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	lines := append([]string(nil), a.lines...)
	sort.Strings(lines) // timestamps sort chronologically
	if len(lines) > 10 {
		lines = lines[len(lines)-10:]
	}
	return strings.Join(lines, "\n")
}

// Close shuts pi down: close stdin (orderly shutdown), SIGTERM, wait
// bounded, then SIGKILL.
func (a *piAdapter) Close(ctx context.Context) error {
	a.mu.Lock()
	a.closed = true
	cmd := a.cmd
	stdin := a.stdin
	a.mu.Unlock()
	if cmd == nil {
		return nil
	}
	if stdin != nil {
		_ = stdin.Close() // best-effort shutdown of the agent pipe
	}
	// An already-exited agent (ErrProcessDone) is fine; a real signal
	// failure still falls through to the bounded wait and Kill below.
	// (Windows: procTerminate is Kill — the wait below returns fast.)
	if err := procTerminate(cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
		a.note(fmt.Sprintf("SIGTERM: %v", err))
	}

	deadline := 5 * time.Second
	if d, ok := ctx.Deadline(); ok {
		if rem := time.Until(d); rem < deadline {
			deadline = rem
		}
	}
	select {
	case <-a.waited:
		return nil
	case <-time.After(deadline):
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("kill pi process: %w", err)
		}
		// A killed (or already-reaped) process can still take a
		// moment for Wait() to return; wait bounded again for real
		// exit evidence instead of blocking forever. Still no
		// confirmation → report the unconfirmed exit honestly.
		select {
		case <-a.waited:
			return nil
		case <-time.After(2 * time.Second):
			return errors.New("pi process did not exit after SIGKILL within 2s")
		}
	}
}
