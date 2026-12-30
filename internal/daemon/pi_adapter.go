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
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// PiConfig configures a Pi subprocess.
type PiConfig struct {
	// Binary is the pi executable (default "pi").
	Binary string
	// Optionally override the executable resolver in tests.
	Resolved *resolvedExec
	// Args overrides the adapter's default arguments.
	Args []string
	// Cwd is the session working directory.
	Cwd string
	// Resume starts transcript following at the existing JSONL tail.
	Resume bool
	// Env carries extra environment entries for the child (e.g.
	// AMATE_DAEMON_URL for extensions).
	Env []string
}

// piAdapter is the retained RPC-mode Pi runtime for adapter compatibility tests.
// Production sessions use piPTYAdapter and one interactive process per session.
type piAdapter struct {
	cfg  PiConfig
	sink EventSink
	sid  string

	mu      sync.Mutex
	writeMu sync.Mutex
	stdin   io.WriteCloser
	pending map[string]*pendingRPC
	uiPend  map[string]*pendingUI
	closed  bool
	exited  bool
	idSeq   int
	lines   []string // recent event summaries for Snapshot()
	launch  string   // resolved executable + args for diagnostics
	stderr  string   // bounded stderr captured from the child

	// Informational extension UI state (setStatus/notify). These
	// never change session lifecycle status; they only feed the live
	// progress detail shown in the Chatbox running strip.
	statusOrder    []string
	statusText     map[string]string
	lastNotify     string
	lastProgress   string
	runActive      bool
	promptStarting bool
	turnSettled    bool
	turnFailed     bool
	textDone       map[int]bool
	thinkingDone   map[int]bool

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

type pendingRPC struct {
	ch        chan rpcResponse
	delivered bool
	prompt    *pendingPrompt
}

type pendingPrompt struct {
	message  string
	steer    bool
	starting bool
	images   []protocol.ImageAttachment
}

type pendingUI struct {
	method string
}

// NewPiAdapter prepares (but does not start) the retained Pi RPC runtime
// emitting events for sessionID into sink.
func NewPiAdapter(sessionID string, cfg PiConfig, sink EventSink) SessionRuntime {
	return &piAdapter{
		cfg:      cfg,
		sink:     sink,
		sid:      sessionID,
		pending:  map[string]*pendingRPC{},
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

// Start launches the configured Pi RPC process and its read loop.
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
	withAgentEnv(cmd, resolved, a.cfg.Env...)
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

// writeLine serializes one JSON record to stdin. The write is
// serialized by writeMu, but a.stdin is snapshotted and a.mu released
// before calling Write so a blocked pipe can never prevent Close from
// closing stdin and terminating the process.
func (a *piAdapter) writeLine(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.mu.Lock()
	if a.closed || a.stdin == nil {
		a.mu.Unlock()
		return errors.New("pi session closed")
	}
	stdin := a.stdin
	launch := a.launch
	a.mu.Unlock()
	_, err = stdin.Write(append(data, '\n'))
	if err != nil {
		msg := err.Error()
		if launch != "" {
			msg += " (" + launch + ")"
		}
		a.mu.Lock()
		stderr := strings.TrimSpace(a.stderr)
		a.mu.Unlock()
		if stderr != "" {
			msg += ": " + stderr
		}
		return errors.New(msg)
	}
	return nil
}

// command sends a command and waits for its correlated response.
func (a *piAdapter) command(ctx context.Context, rec map[string]any) (rpcResponse, error) {
	return a.commandWith(ctx, rec, nil)
}

func (a *piAdapter) commandWith(ctx context.Context, rec map[string]any, pp *pendingPrompt) (rpcResponse, error) {
	id, _ := rec["id"].(string)
	if id == "" {
		id = a.nextID("req")
		rec["id"] = id
	}
	ch := make(chan rpcResponse, 1)
	a.mu.Lock()
	a.pending[id] = &pendingRPC{ch: ch, prompt: pp}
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

// VerifyNativeContext asks Pi's own RPC layer to confirm the resumed
// process loaded the requested session identity. When requireMessages is
// true it also confirms real user/assistant messages are present so a
// conversation with saved history never silently reopens empty. Empty
// stopped sessions pass with only identity verification.
func (a *piAdapter) VerifyNativeContext(ctx context.Context, id string, requireMessages bool) error {
	stateRes, err := a.command(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		return fmt.Errorf("pi get_state: %w", err)
	}
	var state struct {
		SessionID    string `json:"sessionId"`
		MessageCount int    `json:"messageCount"`
	}
	if err := json.Unmarshal(stateRes.Data, &state); err != nil {
		return fmt.Errorf("pi get_state: %w", err)
	}
	if state.SessionID != id {
		return fmt.Errorf("pi loaded session %q instead of %q", state.SessionID, id)
	}
	if !requireMessages {
		return nil
	}
	if state.MessageCount <= 0 {
		return fmt.Errorf("pi session %q has no messages", id)
	}
	msgRes, err := a.command(ctx, map[string]any{"type": "get_messages"})
	if err != nil {
		return fmt.Errorf("pi get_messages: %w", err)
	}
	var messages struct {
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(msgRes.Data, &messages); err != nil {
		return fmt.Errorf("pi get_messages: %w", err)
	}
	conversationMessages := 0
	for _, m := range messages.Messages {
		if m.Role == "user" || m.Role == "assistant" {
			conversationMessages++
		}
	}
	if conversationMessages == 0 {
		return fmt.Errorf("pi session %q has no user or assistant messages", id)
	}
	return nil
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
	a.runActive = false
	a.promptStarting = false
	a.turnSettled = true
	if !closed && !exited {
		a.turnFailed = true
	}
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
	for id, pend := range a.pending {
		delete(a.pending, id)
		out = append(out, pend.ch)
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
		pend, ok := a.pending[rec.ID]
		if ok && pend.delivered {
			ok = false
		}
		if ok {
			pend.delivered = true
		}
		a.mu.Unlock()
		if ok {
			resp := rpcResponse{Success: rec.Success, Error: rec.Err, Data: rec.Data}
			if pend.prompt != nil {
				// Run prompt bookkeeping synchronously before waking
				// the waiter or reading the next record so user.message
				// always precedes assistant/terminal events from a
				// burst of immediately emitted records.
				a.handlePromptResponse(pend.prompt, resp)
			}
			pend.ch <- resp
		}
	case "agent_start":
		a.handleAgentStart()
	case "agent_end":
		a.handleAgentEnd(line)
	case "agent_settled":
		a.handleAgentSettled(line)
	case "message_start":
		a.handleMessageStart(line)
	case "message_end":
		a.handleMessageEnd(line)
	case "turn_end":
		a.handleTurnEnd(line)
	case "auto_retry_start":
		a.handleAutoRetryStart(line)
	case "auto_retry_end":
		a.handleAutoRetryEnd(line)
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
		// turn_start/compaction/queue/extension_error and other
		// bookkeeping records: recorded for Snapshot() but not mapped
		// to chat events.
		var t struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &t) == nil {
			a.note("event " + t.Type)
		}
	}
}

func (a *piAdapter) resetAssistantStateLocked() {
	a.textDone = map[int]bool{}
	a.thinkingDone = map[int]bool{}
}

func (a *piAdapter) handleAgentStart() {
	a.mu.Lock()
	a.runActive = true
	a.promptStarting = false
	a.turnSettled = false
	a.turnFailed = false
	a.resetAssistantStateLocked()
	detail := a.progressDetailLocked()
	if detail != "" {
		a.lastProgress = detail
	}
	a.mu.Unlock()
	a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	if detail != "" {
		// Re-publish active setStatus/notify details after a status
		// reset so the running strip never falls back to a bare
		// "waiting for the first token" while pi has live progress.
		a.emit(protocol.Event{Type: protocol.EventStatusChanged, Detail: detail})
	}
}

func (a *piAdapter) settleDone(detail string) {
	a.mu.Lock()
	if a.turnSettled || a.turnFailed {
		a.mu.Unlock()
		return
	}
	a.turnSettled = true
	a.runActive = false
	a.promptStarting = false
	a.mu.Unlock()
	a.emit(protocol.Event{Type: protocol.EventTurnDone, Detail: detail})
	a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
}

func (a *piAdapter) emitTurnError(detail string) {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = "agent turn failed"
	}
	a.mu.Lock()
	if a.turnFailed || a.turnSettled {
		a.mu.Unlock()
		return
	}
	a.turnFailed = true
	a.turnSettled = true
	a.runActive = false
	a.promptStarting = false
	a.mu.Unlock()
	a.emit(protocol.Event{Type: protocol.EventStatusChanged,
		Status: protocol.StatusError, Detail: detail})
	a.emit(protocol.Event{Type: protocol.EventTurnError, Detail: detail, IsError: true})
}

func (a *piAdapter) emitAbortedTurn(detail string) {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = "pi turn aborted"
	}
	a.mu.Lock()
	if a.turnFailed || a.turnSettled {
		a.mu.Unlock()
		return
	}
	a.turnFailed = true
	a.turnSettled = true
	a.runActive = false
	a.promptStarting = false
	a.mu.Unlock()
	a.emit(protocol.Event{Type: protocol.EventTurnError, Detail: detail, IsError: true})
	a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
}

func (a *piAdapter) handleAgentSettled(line []byte) {
	var settled struct {
		Aborted bool `json:"aborted"`
	}
	if err := json.Unmarshal(line, &settled); err != nil {
		// End the turn as an error rather than reporting a bogus
		// clean finish for an unparseable record.
		a.note(fmt.Sprintf("agent_settled parse: %v", err))
		a.emitTurnError("unparseable agent_settled")
		return
	}
	a.mu.Lock()
	done := a.turnSettled || a.turnFailed
	a.mu.Unlock()
	if done {
		return
	}
	if settled.Aborted {
		a.emitAbortedTurn("agent settled")
		return
	}
	a.settleDone("agent settled")
}

func (a *piAdapter) handleAgentEnd(line []byte) {
	a.mu.Lock()
	done := a.turnSettled || a.turnFailed
	a.mu.Unlock()
	if done {
		return
	}
	var rec struct {
		WillRetry bool            `json:"willRetry"`
		Messages  json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		a.note(fmt.Sprintf("agent_end parse: %v", err))
		a.settleDone("agent end")
		return
	}
	if len(rec.Messages) > 0 {
		var msgs []json.RawMessage
		if err := json.Unmarshal(rec.Messages, &msgs); err != nil {
			a.note(fmt.Sprintf("agent_end messages parse: %v", err))
		} else {
			// Only the last assistant message is a fallback source:
			// earlier turn replies were already delivered through
			// message_update/message_end and must not be duplicated.
			var lastAssistant json.RawMessage
			for _, raw := range msgs {
				var role struct {
					Role string `json:"role"`
				}
				if json.Unmarshal(raw, &role) == nil && role.Role == "assistant" {
					lastAssistant = raw
				}
			}
			if len(lastAssistant) > 0 {
				a.handleAssistantMessage(lastAssistant)
			}
		}
	}
	a.mu.Lock()
	failed := a.turnFailed
	settled := a.turnSettled
	a.mu.Unlock()
	if failed || settled {
		return
	}
	if rec.WillRetry {
		// pi will automatically retry; keep the turn open instead of
		// reporting a bogus done. auto_retry_* publishes progress.
		a.note("agent_end willRetry")
		return
	}
	a.settleDone("agent end")
}

func (a *piAdapter) handleMessageStart(line []byte) {
	var rec struct {
		Message struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	if rec.Message.Role == "assistant" {
		a.mu.Lock()
		a.resetAssistantStateLocked()
		a.mu.Unlock()
	}
}

func (a *piAdapter) handleMessageEnd(line []byte) {
	var rec struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		a.note(fmt.Sprintf("message_end parse: %v", err))
		return
	}
	if len(rec.Message) == 0 {
		return
	}
	a.handleAssistantMessage(rec.Message)
}

func (a *piAdapter) handleTurnEnd(line []byte) {
	var rec struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	if len(rec.Message) > 0 {
		a.handleAssistantMessage(rec.Message)
	}
}

type assistantBlock struct {
	Index    int
	Kind     string
	Text     string
	Thinking string
}

func assistantBlocks(raw json.RawMessage) []assistantBlock {
	if len(raw) == 0 {
		return nil
	}
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		if plain == "" {
			return nil
		}
		return []assistantBlock{{Index: 0, Kind: "text", Text: plain}}
	}
	var blocks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	out := make([]assistantBlock, 0, len(blocks))
	for i, b := range blocks {
		switch b.Type {
		case "text":
			out = append(out, assistantBlock{Index: i, Kind: "text", Text: b.Text})
		case "thinking":
			out = append(out, assistantBlock{Index: i, Kind: "thinking", Thinking: b.Thinking})
		}
	}
	return out
}

func (a *piAdapter) handleAssistantMessage(raw json.RawMessage) {
	var msg struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		StopReason   string          `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		a.note(fmt.Sprintf("assistant message parse: %v", err))
		return
	}
	if msg.Role != "assistant" {
		return
	}
	var texts, thoughts []string
	a.mu.Lock()
	if a.textDone == nil {
		a.textDone = map[int]bool{}
	}
	if a.thinkingDone == nil {
		a.thinkingDone = map[int]bool{}
	}
	for _, b := range assistantBlocks(msg.Content) {
		switch b.Kind {
		case "text":
			if b.Text != "" && !a.textDone[b.Index] {
				texts = append(texts, b.Text)
				a.textDone[b.Index] = true
			}
		case "thinking":
			if b.Thinking != "" && !a.thinkingDone[b.Index] {
				thoughts = append(thoughts, b.Thinking)
				a.thinkingDone[b.Index] = true
			}
		}
	}
	a.mu.Unlock()
	if len(thoughts) > 0 {
		a.emit(protocol.Event{Type: protocol.EventThinkingDone,
			Thinking: strings.Join(thoughts, "\n\n")})
	}
	if len(texts) > 0 {
		a.emit(protocol.Event{Type: protocol.EventTextDone,
			Text: strings.Join(texts, "\n\n")})
	}
	stop := strings.ToLower(strings.TrimSpace(msg.StopReason))
	errText := strings.TrimSpace(msg.ErrorMessage)
	if stop == "aborted" {
		a.emitAbortedTurn(errText)
		return
	}
	if stop == "error" || errText != "" {
		if errText == "" {
			errText = "pi assistant error (stopReason=error)"
		}
		a.emitTurnError(errText)
	}
}

func (a *piAdapter) handleAutoRetryStart(line []byte) {
	var rec struct {
		Attempt      int    `json:"attempt"`
		MaxAttempts  int    `json:"maxAttempts"`
		DelayMs      int    `json:"delayMs"`
		ErrorMessage string `json:"errorMessage"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		a.note(fmt.Sprintf("auto_retry_start parse: %v", err))
		return
	}
	detail := fmt.Sprintf("Retrying (%d/%d)", rec.Attempt, rec.MaxAttempts)
	if rec.DelayMs > 0 {
		detail = fmt.Sprintf("%s in %.1fs", detail, float64(rec.DelayMs)/1000)
	}
	if msg := stripANSI(rec.ErrorMessage); msg != "" {
		detail += ": " + msg
	}
	a.applyNotify(detail)
}

func (a *piAdapter) handleAutoRetryEnd(line []byte) {
	var rec struct {
		Success    bool   `json:"success"`
		FinalError string `json:"finalError"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		a.note(fmt.Sprintf("auto_retry_end parse: %v", err))
		return
	}
	if rec.Success {
		a.applyNotify("Retry succeeded")
		return
	}
	detail := stripANSI(rec.FinalError)
	if detail == "" {
		detail = "pi retry failed"
	}
	a.emitTurnError(detail)
}

func (a *piAdapter) handleMessageUpdate(line []byte) {
	var rec struct {
		AssistantMessageEvent struct {
			Type         string          `json:"type"`
			Reason       string          `json:"reason"`
			Message      string          `json:"message"`
			Delta        string          `json:"delta"`
			Content      string          `json:"content"`
			ContentIndex int             `json:"contentIndex"`
			ToolCall     json.RawMessage `json:"toolCall"`
			Error        json.RawMessage `json:"error"`
			ID           string          `json:"id"`
			ToolName     string          `json:"toolName"`
		} `json:"assistantMessageEvent"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	e := rec.AssistantMessageEvent
	switch e.Type {
	case "text_start":
		a.mu.Lock()
		if a.textDone != nil {
			delete(a.textDone, e.ContentIndex)
		}
		a.mu.Unlock()
	case "text_delta":
		a.emit(protocol.Event{Type: protocol.EventTextDelta, Delta: e.Delta})
	case "text_end":
		if e.Content == "" {
			return
		}
		a.mu.Lock()
		if a.textDone == nil {
			a.textDone = map[int]bool{}
		}
		a.textDone[e.ContentIndex] = true
		a.mu.Unlock()
		a.emit(protocol.Event{Type: protocol.EventTextDone, Text: e.Content})
	case "thinking_start":
		a.mu.Lock()
		if a.thinkingDone != nil {
			delete(a.thinkingDone, e.ContentIndex)
		}
		a.mu.Unlock()
	case "thinking_delta":
		a.emit(protocol.Event{Type: protocol.EventThinkingDelta, Delta: e.Delta})
	case "thinking_end":
		if e.Content == "" {
			return
		}
		a.mu.Lock()
		if a.thinkingDone == nil {
			a.thinkingDone = map[int]bool{}
		}
		a.thinkingDone[e.ContentIndex] = true
		a.mu.Unlock()
		a.emit(protocol.Event{Type: protocol.EventThinkingDone, Thinking: e.Content})
	case "error":
		var msg struct {
			ErrorMessage string `json:"errorMessage"`
			Message      string `json:"message"`
			Error        string `json:"error"`
		}
		detail := firstOf(e.Message, e.Reason)
		if len(e.Error) > 0 {
			var s string
			if json.Unmarshal(e.Error, &s) == nil {
				detail = s
			} else if json.Unmarshal(e.Error, &msg) == nil {
				detail = firstOf(msg.ErrorMessage, msg.Message, msg.Error)
			}
			if detail == "" {
				detail = string(e.Error)
			}
		}
		a.emitTurnError(detail)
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

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i++
			if i < len(s) && s[i] == '[' {
				i++
				for i < len(s) && s[i] >= 0x20 && s[i] <= 0x3f {
					i++
				}
				if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
					i++
				}
			} else if i < len(s) && s[i] == ']' {
				i++
				for i < len(s) && s[i] != '\a' && (s[i] != 0x1b || i+1 >= len(s) || s[i+1] != '\\') {
					i++
				}
				if i < len(s) && s[i] == '\a' {
					i++
				} else if i+1 < len(s) && s[i] == 0x1b {
					i += 2
				}
			} else if i < len(s) {
				i++
			}
			continue
		}
		if s[i] == '\n' || s[i] == '\r' || s[i] == '\t' {
			b.WriteByte(' ')
			i++
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func clipProgress(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func removeStatusKey(order []string, key string) []string {
	for i, k := range order {
		if k == key {
			return append(order[:i], order[i+1:]...)
		}
	}
	return order
}

func (a *piAdapter) progressDetailLocked() string {
	parts := make([]string, 0, len(a.statusOrder)+1)
	if a.lastNotify != "" {
		parts = append(parts, a.lastNotify)
	}
	for _, k := range a.statusOrder {
		if v := a.statusText[k]; v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) > 6 {
		parts = parts[:6]
	}
	return clipProgress(strings.Join(parts, " · "), 360)
}

func (a *piAdapter) takeProgressEmitLocked(force bool) (string, bool) {
	detail := a.progressDetailLocked()
	if !force && detail == a.lastProgress {
		return "", false
	}
	a.lastProgress = detail
	return detail, true
}

func (a *piAdapter) publishProgress(detail string) {
	a.mu.Lock()
	// Extension status updates can trail agent_end/agent_settled by a
	// few milliseconds. Keep them in adapter state for the next run,
	// but never resurrect progress after a turn has settled.
	quiet := a.turnSettled && !a.runActive && !a.promptStarting
	a.mu.Unlock()
	if quiet {
		return
	}
	a.emit(protocol.Event{Type: protocol.EventStatusChanged, Detail: detail})
}

func (a *piAdapter) applyStatus(key, raw string) {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "status"
	}
	text := stripANSI(raw)
	a.mu.Lock()
	if a.statusText == nil {
		a.statusText = map[string]string{}
	}
	if text == "" {
		if _, ok := a.statusText[key]; ok {
			delete(a.statusText, key)
			a.statusOrder = removeStatusKey(a.statusOrder, key)
		}
	} else {
		if _, ok := a.statusText[key]; !ok {
			a.statusOrder = append(a.statusOrder, key)
		}
		a.statusText[key] = text
	}
	detail, ok := a.takeProgressEmitLocked(false)
	a.mu.Unlock()
	if ok {
		a.publishProgress(detail)
	}
}

func (a *piAdapter) applyNotify(text string) {
	text = stripANSI(text)
	if text == "" {
		return
	}
	a.mu.Lock()
	a.lastNotify = text
	detail, ok := a.takeProgressEmitLocked(false)
	a.mu.Unlock()
	if ok {
		a.publishProgress(detail)
	}
}

var dialogMethods = map[string]bool{
	"select": true, "confirm": true, "input": true, "editor": true,
	"form": true, "plan": true,
}

func (a *piAdapter) handleUIRequest(line []byte) {
	var req struct {
		ID          string               `json:"id"`
		Method      string               `json:"method"`
		Title       string               `json:"title"`
		Message     string               `json:"message"`
		Options     []string             `json:"options"`
		Fields      []protocol.FormField `json:"fields"`
		Plan        string               `json:"plan"`
		ToolName    string               `json:"toolName"`
		ToolArgs    json.RawMessage      `json:"toolArgs"`
		StatusKey   string               `json:"statusKey"`
		StatusText  string               `json:"statusText"`
		NotifyType  string               `json:"notifyType"`
		WidgetKey   string               `json:"widgetKey"`
		WidgetLines []string             `json:"widgetLines"`
	}
	if err := json.Unmarshal(line, &req); err != nil {
		return
	}
	if !dialogMethods[req.Method] {
		// Fire-and-forget: notify/setStatus/setWidget/setTitle/...
		// Informational only — never mutate session lifecycle status.
		switch req.Method {
		case "notify":
			msg := stripANSI(req.Message)
			typ := strings.ToLower(strings.TrimSpace(req.NotifyType))
			if msg != "" && (typ == "warning" || typ == "error") {
				msg = typ + ": " + msg
			}
			a.applyNotify(msg)
		case "setStatus":
			a.applyStatus(req.StatusKey, req.StatusText)
		case "setWidget":
			a.note("pi ui setWidget " + req.WidgetKey)
		default:
			a.note("pi ui " + req.Method)
		}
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
		"form": protocol.ApprovalForm, "plan": protocol.ApprovalPlanReview,
	}[req.Method]
	a.emit(protocol.Event{
		Type:   protocol.EventApprovalRequested,
		Status: protocol.StatusNeedsYou,
		Approval: &protocol.ApprovalRequest{
			ID: req.ID, SessionID: a.sid, Kind: kind,
			Title: req.Title, Message: req.Message, Options: req.Options,
			Fields: req.Fields, Plan: req.Plan,
			ToolName: req.ToolName, ToolArgs: req.ToolArgs,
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

func (a *piAdapter) clearPromptStarting(pp *pendingPrompt) {
	if pp == nil || !pp.starting {
		return
	}
	a.mu.Lock()
	if a.promptStarting && !a.runActive {
		a.promptStarting = false
	}
	a.mu.Unlock()
}

// handlePromptResponse runs inside the stdout reader on the correlated
// prompt response, before waking command waiters or reading the next
// record. pi can flush a whole turn immediately after the response, so
// user.message and disposition bookkeeping must be emitted here.
func (a *piAdapter) handlePromptResponse(pp *pendingPrompt, resp rpcResponse) {
	if pp == nil {
		return
	}
	if !resp.Success {
		a.clearPromptStarting(pp)
		return
	}
	a.emit(protocol.Event{Type: protocol.EventUserMessage, Text: pp.message, Images: pp.images})
	var detail string
	var emitProgress bool
	a.mu.Lock()
	if pp.starting || !pp.steer {
		a.lastNotify = ""
		detail, emitProgress = a.takeProgressEmitLocked(false)
	}
	a.mu.Unlock()
	if emitProgress {
		a.publishProgress(detail)
	}
	if len(resp.Data) == 0 {
		a.clearPromptStarting(pp)
		return
	}
	var data struct {
		Disposition string `json:"disposition"`
	}
	// Only a fully parsed response drives the disposition shortcut;
	// a malformed body must not consume a partially parsed field.
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		a.note(fmt.Sprintf("prompt response parse: %v", err))
		a.clearPromptStarting(pp)
		return
	}
	switch data.Disposition {
	case "handled":
		a.mu.Lock()
		active := a.runActive
		if active {
			if pp.starting {
				a.promptStarting = false
			}
			a.mu.Unlock()
			return
		}
		a.promptStarting = false
		a.runActive = false
		a.turnSettled = true
		a.turnFailed = false
		a.mu.Unlock()
		a.emit(protocol.Event{Type: protocol.EventTurnDone,
			Detail: "prompt handled, no run started"})
	case "started":
		// agent_start owns the new-run reset; keep promptStarting
		// until it arrives (or until agent_start already cleared it).
	case "queued":
		a.mu.Lock()
		if pp.starting {
			a.promptStarting = false
			a.runActive = true
			a.turnSettled = false
			a.turnFailed = false
		}
		a.mu.Unlock()
	default:
		a.clearPromptStarting(pp)
	}
}

// SendPrompt maps to pi's `prompt` RPC command. Steering uses
// streamingBehavior="steer", which pi queues while a run streams and
// starts normally when idle, removing the idle-versus-active race.
// When pi answers disposition="handled" the input was consumed without
// starting a run — emit turn.done so callers don't wait on
// agent_settled that will never come.
func (a *piAdapter) SendPrompt(ctx context.Context, message string, steer bool) error {
	return a.SendPromptImages(ctx, message, steer, nil)
}

// SendPromptImages sends pi's prompt command with optional image blocks.
func (a *piAdapter) SendPromptImages(ctx context.Context, message string, steer bool, images []protocol.ImageAttachment) error {
	a.mu.Lock()
	starting := !a.runActive && !a.promptStarting
	if starting {
		// Do NOT clear turnSettled/turnFailed here: a trailing
		// agent_settled from the previous run may still arrive before
		// the new agent_start. agent_start owns the new run reset.
		a.promptStarting = true
	}
	a.mu.Unlock()
	rec, meta := piPromptPayload(message, steer, a.nextID("req"), images)
	pp := &pendingPrompt{message: message, steer: steer, starting: starting, images: meta}
	if _, err := a.commandWith(ctx, rec, pp); err != nil {
		a.clearPromptStarting(pp)
		return err
	}
	return nil
}

func piPromptPayload(message string, steer bool, id string, images []protocol.ImageAttachment) (map[string]any, []protocol.ImageAttachment) {
	rec := map[string]any{"type": "prompt", "message": message, "id": id}
	if steer {
		rec["streamingBehavior"] = "steer"
	}
	meta := make([]protocol.ImageAttachment, 0, len(images))
	if len(images) > 0 {
		blocks := make([]map[string]string, 0, len(images))
		for _, im := range images {
			blocks = append(blocks, map[string]string{"type": "image", "data": im.Data, "mimeType": im.MimeType})
			m := im
			m.Data = ""
			meta = append(meta, m)
		}
		rec["images"] = blocks
	}
	return rec, meta
}

// cancelPendingApprovals withdraws every open extension UI request and
// emits matching approval.resolved events so Needs-you cannot leak a
// phantom request after an abort.
func (a *piAdapter) cancelPendingApprovals(reason string) {
	a.mu.Lock()
	ids := make([]string, 0, len(a.uiPend))
	for id := range a.uiPend {
		ids = append(ids, id)
		delete(a.uiPend, id)
	}
	a.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		_ = a.writeLine(map[string]any{
			"type": "extension_ui_response", "id": id, "cancelled": true,
		})
		a.emit(protocol.Event{Type: protocol.EventApprovalResolved,
			Decision: &protocol.ApprovalDecision{RequestID: id, Cancelled: true, Reason: reason}})
	}
}

// Abort cancels open dialog requests, then sends the abort command,
// which returns once the session is idle.
func (a *piAdapter) Abort(ctx context.Context) error {
	a.cancelPendingApprovals("turn aborted")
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
	case pu.method == "confirm" || pu.method == "plan":
		resp["confirmed"] = d.Allow
		if !d.Allow && d.Value != "" {
			resp["value"] = d.Value
		}
	case pu.method == "form":
		resp["answers"] = d.Answers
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

// piNativeSessionPath finds the native Pi JSONL candidate for a
// conversation ID in the exact project directory derived from cwd. It also
// checks cwd's resolved symlink alias because Pi records process.cwd(). It
// never searches unrelated project directories for the same session ID.
func piNativeSessionPath(cwd, id string) string {
	base := piSessionBaseDir()
	if base == "" || id == "" {
		return ""
	}
	dirs := []string{piProjectSessionDir(base, cwd)}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil && filepath.Clean(resolved) != filepath.Clean(cwd) {
		dirs = append(dirs, piProjectSessionDir(base, resolved))
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() && strings.HasSuffix(e.Name(), "_"+id+".jsonl") {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return ""
}

func piSessionBaseDir() string {
	if d := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_SESSION_DIR")); d != "" {
		return d
	}
	agentDir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR"))
	if agentDir == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		agentDir = filepath.Join(home, ".pi", "agent")
	}
	return filepath.Join(agentDir, "sessions")
}

// piProjectSessionDir mirrors Pi's `--<cwd>--` directory encoding.
func piProjectSessionDir(base, cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	clean := filepath.Clean(cwd)
	clean = strings.TrimLeft(clean, string(filepath.Separator))
	clean = strings.ReplaceAll(clean, string(filepath.Separator), "-")
	clean = strings.ReplaceAll(clean, ":", "-")
	if clean == "" {
		return ""
	}
	return filepath.Join(base, "--"+clean+"--")
}

// piNativeSessionHasMessages validates the session header identity (id
// and cwd), every JSONL row, and that at least one real user/assistant
// message is present. Corrupt or empty files are rejected.
func piNativeSessionHasMessages(path, cwd, id string) bool {
	if path == "" || id == "" || cwd == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	first := true
	messages := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row struct {
			Type    string          `json:"type"`
			Version int             `json:"version"`
			ID      string          `json:"id"`
			Cwd     string          `json:"cwd"`
			Message json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return false
		}
		if first {
			if row.Type != "session" || row.Version <= 0 || row.ID != id {
				return false
			}
			if row.Cwd == "" || !piNativeCwdMatches(row.Cwd, cwd) {
				return false
			}
			first = false
			continue
		}
		if row.Type == "message" {
			if len(row.Message) == 0 || string(row.Message) == "null" {
				return false
			}
			var msg struct {
				Role string `json:"role"`
			}
			if err := json.Unmarshal(row.Message, &msg); err != nil || msg.Role == "" {
				return false
			}
			if msg.Role == "user" || msg.Role == "assistant" {
				messages++
			}
		}
	}
	if sc.Err() != nil || first || messages == 0 {
		return false
	}
	return true
}

func piNativeCwdMatches(recorded, requested string) bool {
	if filepath.Clean(recorded) == filepath.Clean(requested) {
		return true
	}
	recordedResolved, recordedErr := filepath.EvalSymlinks(recorded)
	requestedResolved, requestedErr := filepath.EvalSymlinks(requested)
	return recordedErr == nil && requestedErr == nil && filepath.Clean(recordedResolved) == filepath.Clean(requestedResolved)
}

// piNativeContextPresent reports whether a resumed Pi conversation can
// find a validated native session file in its own project directory.
func piNativeContextPresent(cwd, id string) bool {
	path := piNativeSessionPath(cwd, id)
	return piNativeSessionHasMessages(path, cwd, id)
}

func conversationHasContent(events []protocol.Event) bool {
	for _, ev := range events {
		switch ev.Type {
		case protocol.EventUserMessage, protocol.EventTextDelta,
			protocol.EventTextDone, protocol.EventThinkingDone,
			protocol.EventToolStart, protocol.EventToolEnd:
			return true
		}
	}
	return false
}
