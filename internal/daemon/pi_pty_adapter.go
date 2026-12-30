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
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// piPTYAdapter runs one interactive Pi process for the lifetime of an Amate session.
type piPTYAdapter struct {
	cfg  PiConfig
	sink EventSink
	sid  string

	lifecycleMu    sync.Mutex
	mu             sync.Mutex
	writeMu        sync.Mutex
	fdMu           sync.Mutex
	proc           agyProcess
	started        bool
	closed         bool
	waitErr        error
	done           chan struct{}
	drainDone      chan struct{}
	finishOnce     sync.Once
	readCancelOnce sync.Once

	ring   *ptyRing
	stream *ptyStream
	tailer *piTranscriptTailer
}

// NewPiPTYAdapter prepares an interactive Pi session attached to a real PTY.
func NewPiPTYAdapter(sessionID string, cfg PiConfig, sink EventSink) SessionRuntime {
	a := &piPTYAdapter{
		cfg:       cfg,
		sink:      sink,
		sid:       sessionID,
		done:      make(chan struct{}),
		drainDone: make(chan struct{}),
		ring:      newPtyRing(64 << 10),
		stream:    newPTYStream(ptyReplayBytes),
	}
	a.tailer = newPiTranscriptTailer(cfg.Cwd, sessionID, a.emit)
	return a
}

func (a *piPTYAdapter) emit(ev protocol.Event) {
	ev.SessionID = a.sid
	if a.sink != nil {
		a.sink(ev)
	}
}

// Start launches interactive Pi in the session PTY and starts following its native JSONL.
func (a *piPTYAdapter) Start(ctx context.Context) error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	a.mu.Lock()
	closed, started := a.closed, a.started
	a.mu.Unlock()
	if closed {
		return errors.New("pi session closed")
	}
	if started {
		return errors.New("pi session already started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved := resolveAgentExecutable("pi", a.cfg.Binary)
	if a.cfg.Resolved != nil {
		resolved = *a.cfg.Resolved
	}
	if !resolved.Found {
		return fmt.Errorf("pi executable unavailable: %s", resolved.Warning)
	}
	args := append([]string(nil), a.cfg.Args...)
	if args == nil {
		args = []string{"--session-id", a.sid}
	}
	launch := formatLaunch(resolved, args)
	cmd, err := buildAgentCommand(resolved, args)
	if err != nil {
		return fmt.Errorf("pi command (%s): %w", launch, err)
	}
	cmd.Dir = a.cfg.Cwd
	env := append([]string(nil), a.cfg.Env...)
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	withAgentEnv(cmd, resolved, env...)
	if a.cfg.Resume {
		if err := a.tailer.seedAtEnd(); err != nil {
			return fmt.Errorf("seed pi transcript cursor: %w", err)
		}
	}
	proc, err := startAgyProcess(cmd, defaultTermRows, defaultTermCols)
	if err != nil {
		return fmt.Errorf("pi pty start %s: %w", resolved.Path, err)
	}
	a.mu.Lock()
	a.proc = proc
	a.started = true
	a.mu.Unlock()
	a.tailer.start()
	go a.drainPTY(proc)
	go func() {
		waitErr := proc.Wait()
		proc.ProcessExited()
		a.cancelWrite()
		a.mu.Lock()
		a.waitErr = waitErr
		closed := a.closed
		a.mu.Unlock()
		if !closed {
			detail := "pi exited"
			if waitErr != nil {
				detail = fmt.Sprintf("pi exited: %v", waitErr)
			}
			a.emit(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusError, Detail: detail})
		}
		a.finish()
	}()
	return nil
}

func (a *piPTYAdapter) finish() {
	a.finishOnce.Do(func() { close(a.done) })
}

func (a *piPTYAdapter) closePTY() {
	a.fdMu.Lock()
	defer a.fdMu.Unlock()
	if a.proc != nil {
		a.proc.Close()
	}
}

func (a *piPTYAdapter) cancelRead() {
	a.readCancelOnce.Do(func() {
		a.fdMu.Lock()
		defer a.fdMu.Unlock()
		if a.proc != nil {
			a.proc.CancelRead()
		}
	})
}

func (a *piPTYAdapter) cancelWrite() {
	a.fdMu.Lock()
	p := a.proc
	a.fdMu.Unlock()
	if p != nil {
		p.CancelWrite()
	}
}

func (a *piPTYAdapter) drainPTY(p agyProcess) {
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

// PTYStream exposes the interactive Pi process through the session PTY endpoint.
func (a *piPTYAdapter) PTYStream() *ptyStream { return a.stream }

// WriteRawPTY writes terminal bytes to the same Pi process used by Chat.
func (a *piPTYAdapter) WriteRawPTY(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return a.writeTTY(data)
}

func (a *piPTYAdapter) ResizePTY(cols, rows int) error {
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
		return errors.New("pi session closed")
	}
	err := p.Resize(cols, rows)
	a.fdMu.Unlock()
	if err != nil {
		return err
	}
	a.mu.Lock()
	closed = a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("pi session closed")
	}
	return nil
}

// SendPrompt pastes text into Pi's prompt editor and submits it. Pi's TUI decides
// whether the input steers an active run from its own streaming state; there is no
// separate PTY steering command. Lifecycle status comes from the native transcript
// after Pi records the user message.
func (a *piPTYAdapter) SendPrompt(ctx context.Context, message string, steer bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload := message
	if strings.ContainsAny(message, "\r\n") {
		payload = "\x1b[200~" + strings.ReplaceAll(strings.ReplaceAll(message, "\r\n", "\n"), "\r", "\n") + "\x1b[201~"
	}
	if err := a.writeTTY([]byte(payload + "\r")); err != nil {
		return err
	}
	return nil
}

func (a *piPTYAdapter) writeTTY(data []byte) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.mu.Lock()
	if a.closed || a.proc == nil {
		a.mu.Unlock()
		return errors.New("pi session closed")
	}
	p := a.proc
	a.mu.Unlock()
	if err := p.WriteInput(data); err != nil {
		return err
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("pi session closed")
	}
	return nil
}

// SendKeys maps named terminal keys to control bytes; other values are literal input.
func (a *piPTYAdapter) SendKeys(ctx context.Context, keys string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if seq, ok := agyKeys[keys]; ok {
		return a.WriteRawPTY([]byte(seq))
	}
	return a.WriteRawPTY([]byte(keys))
}

// Abort interrupts Pi's current prompt without sending the terminal's process interrupt.
func (a *piPTYAdapter) Abort(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.writeTTY([]byte("\x1b"))
}

func (a *piPTYAdapter) ResolveApproval(context.Context, protocol.ApprovalDecision) error {
	return ErrUnsupported
}

// Snapshot returns recent terminal text.
func (a *piPTYAdapter) Snapshot() string { return a.ring.String() }

// VerifyNativeContext checks that a resumed Pi session still resolves to its saved JSONL.
func (a *piPTYAdapter) VerifyNativeContext(ctx context.Context, id string, requireMessages bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !requireMessages {
		return nil
	}
	path := piNativeSessionPath(a.cfg.Cwd, id)
	if !piNativeSessionHasMessages(path, a.cfg.Cwd, id) {
		return errors.New("saved pi session is missing or invalid")
	}
	return nil
}

// Close stops the one interactive Pi process and drains both PTY and transcript output.
func (a *piPTYAdapter) Close(ctx context.Context) error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	a.mu.Lock()
	a.closed = true
	p := a.proc
	started := a.started
	a.mu.Unlock()
	if p != nil {
		p.Terminate()
	}
	a.cancelWrite()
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
		select {
		case <-a.drainDone:
		case <-time.After(2 * time.Second):
			a.cancelRead()
			<-a.drainDone
		}
	} else {
		a.stream.Close()
	}
	if started {
		a.tailer.stop()
	}
	a.finish()
	return nil
}

// piTranscriptTailer follows complete native Pi JSONL message rows.
type piTranscriptTailer struct {
	cwd  string
	sid  string
	emit func(protocol.Event)

	mu      sync.Mutex
	path    string
	offset  int64
	seen    map[string]struct{}
	started bool
	stopped bool
	stopCh  chan struct{}
	doneCh  chan struct{}
}

func newPiTranscriptTailer(cwd, sid string, emit func(protocol.Event)) *piTranscriptTailer {
	return &piTranscriptTailer{
		cwd: cwd, sid: sid, emit: emit, seen: map[string]struct{}{},
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

func (t *piTranscriptTailer) seedAtEnd() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	path := piNativeSessionPath(t.cwd, t.sid)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	lastNewline := strings.LastIndexByte(string(data), '\n')
	if lastNewline < 0 {
		t.path = path
		t.offset = 0
		return nil
	}
	for line := range strings.SplitSeq(string(data[:lastNewline+1]), "\n") {
		t.markSeenLine(line, false)
	}
	t.path = path
	t.offset = int64(lastNewline + 1)
	return nil
}

func (t *piTranscriptTailer) start() {
	t.mu.Lock()
	if t.started || t.stopped {
		t.mu.Unlock()
		return
	}
	t.started = true
	t.mu.Unlock()
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		defer close(t.doneCh)
		for {
			select {
			case <-ticker.C:
				t.poll()
			case <-t.stopCh:
				t.poll()
				return
			}
		}
	}()
}

func (t *piTranscriptTailer) stop() {
	t.mu.Lock()
	if t.stopped {
		done, started := t.doneCh, t.started
		t.mu.Unlock()
		if started {
			<-done
		}
		return
	}
	t.stopped = true
	started := t.started
	if started {
		close(t.stopCh)
	}
	t.mu.Unlock()
	if started {
		<-t.doneCh
	}
}

func (t *piTranscriptTailer) poll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	path := piNativeSessionPath(t.cwd, t.sid)
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if path != t.path {
		t.path = path
		t.offset = 0
	}
	if info.Size() < t.offset {
		t.offset = 0
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	reader := bufio.NewReader(f)
	var consumed int64
	for {
		line, readErr := reader.ReadString('\n')
		if strings.HasSuffix(line, "\n") {
			consumed += int64(len(line))
			t.markSeenLine(strings.TrimSuffix(line, "\n"), true)
		}
		if readErr != nil {
			break
		}
	}
	t.offset += consumed
}

func (t *piTranscriptTailer) markSeenLine(line string, emit bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	var row struct {
		Type    string          `json:"type"`
		ID      string          `json:"id"`
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal([]byte(line), &row) != nil || row.Type != "message" || row.ID == "" {
		return
	}
	if _, ok := t.seen[row.ID]; ok {
		return
	}
	t.seen[row.ID] = struct{}{}
	if !emit {
		return
	}
	for _, ev := range piNativeMessageEvents(row.Message) {
		ev.SessionID = t.sid
		t.emit(ev)
	}
}

func piNativeMessageEvents(raw json.RawMessage) []protocol.Event {
	var msg struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		StopReason   string          `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
		ToolCallID   string          `json:"toolCallId"`
		ToolName     string          `json:"toolName"`
		IsError      bool            `json:"isError"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	var events []protocol.Event
	switch msg.Role {
	case "user":
		text := piNativeContentText(msg.Content)
		if text != "" {
			events = append(events,
				protocol.Event{Type: protocol.EventUserMessage, Text: text},
				protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
		}
	case "assistant":
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(msg.Content, &blocks) == nil {
			for _, block := range blocks {
				switch block.Type {
				case "text":
					if block.Text != "" {
						events = append(events, protocol.Event{Type: protocol.EventTextDone, Text: block.Text})
					}
				case "thinking":
					if block.Thinking != "" {
						events = append(events, protocol.Event{Type: protocol.EventThinkingDone, Thinking: block.Thinking})
					}
				case "toolCall":
					args := block.Arguments
					if len(args) == 0 {
						args = json.RawMessage(`{}`)
					}
					events = append(events, protocol.Event{Type: protocol.EventToolStart,
						ToolCallID: block.ID, ToolName: block.Name, ToolArgs: args})
				}
			}
		} else if text := piNativeContentText(msg.Content); text != "" {
			events = append(events, protocol.Event{Type: protocol.EventTextDone, Text: text})
		}
		stop := strings.ToLower(strings.TrimSpace(msg.StopReason))
		switch {
		case stop == "error" || msg.ErrorMessage != "":
			detail := strings.TrimSpace(msg.ErrorMessage)
			if detail == "" {
				detail = "pi assistant error"
			}
			events = append(events,
				protocol.Event{Type: protocol.EventTurnError, Detail: detail, IsError: true},
				protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusError, Detail: detail})
		case stop == "aborted":
			events = append(events,
				protocol.Event{Type: protocol.EventTurnError, Detail: "turn aborted", IsError: true},
				protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
		case stop != "tooluse":
			events = append(events,
				protocol.Event{Type: protocol.EventTurnDone, Detail: "pi turn settled"},
				protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
		}
	case "toolResult":
		events = append(events, protocol.Event{Type: protocol.EventToolEnd,
			ToolCallID: msg.ToolCallID, ToolName: msg.ToolName,
			ToolResult: piNativeContentText(msg.Content), IsError: msg.IsError})
	}
	return events
}

func piNativeContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}
