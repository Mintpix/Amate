//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

// TestHelperPiRPC is not a test: when the test binary runs with
// GO_AMATE_FAKE_PI=1 it impersonates `pi --mode rpc`, reading JSONL
// commands on stdin and emitting the scripted session on stdout.
func TestHelperPiRPC(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_PI") != "1" {
		return
	}
	fakePiRPCMain()
}

// TestHelperPiDialogs is not a test: with GO_AMATE_FAKE_PI_DIALOGS=1 it
// exercises every pi extension_ui_request kind over real JSONL RPC,
// echoing each received extension_ui_response as a text delta before
// emitting the next dialog.
func TestHelperPiDialogs(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_PI_DIALOGS") != "1" {
		return
	}
	fakePiDialogsMain()
}

func fakePiDialogsMain() {
	out := bufio.NewWriter(os.Stdout)
	emit := func(v any) {
		data, _ := json.Marshal(v)
		out.Write(data)
		out.WriteByte('\n')
		out.Flush()
	}
	emitEvent := func(m map[string]any) {
		m["type"] = m["t"]
		delete(m, "t")
		emit(m)
	}
	dialogs := []func() map[string]any{
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "sel-1",
				"method": "select", "title": "Pick one", "message": "choose",
				"options": []string{"alpha", "beta"}}
		},
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "conf-1",
				"method": "confirm", "title": "Proceed?", "message": "really"}
		},
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "in-1",
				"method": "input", "title": "Name?", "message": "release name"}
		},
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "ed-1",
				"method": "editor", "title": "Notes?", "message": "release notes"}
		},
	}
	next := 0
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			continue
		}
		switch line["type"] {
		case "prompt":
			emit(map[string]any{"id": line["id"], "type": "response", "command": "prompt",
				"success": true, "data": map[string]any{"disposition": "started"}})
			emitEvent(dialogs[next]())
		case "extension_ui_response":
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": 0, "delta": string(sc.Bytes())}})
			next++
			if next < len(dialogs) {
				emitEvent(dialogs[next]())
			} else {
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return
	}
}

// TestHelperPiDie is not a test: with GO_AMATE_FAKE_PI_DIE=1 it writes
// a diagnostic to stderr and exits with status 7 before any RPC record.
func TestHelperPiDie(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_PI_DIE") != "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "fatal: missing API key for test-provider")
	os.Exit(7)
}

// TestHelperPiSticky is not a test: with GO_AMATE_FAKE_PI_STICKY=1 it
// closes stdout immediately (done fires) but keeps the process alive
// for 30s unless SIGTERM/SIGKILL arrives — modeling a wedged agent
// that must not make Close report success via stdout EOF alone.
func TestHelperPiSticky(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_PI_STICKY") != "1" {
		return
	}
	_ = os.Stdout.Close()
	time.Sleep(30 * time.Second)
}

// fakePiRPCMain implements a deterministic pi RPC peer.
func fakePiRPCMain() {
	out := bufio.NewWriter(os.Stdout)
	emit := func(v any) {
		data, _ := json.Marshal(v)
		out.Write(data)
		out.WriteByte('\n')
		out.Flush()
	}
	resp := func(id, cmd string, data any) {
		emit(map[string]any{
			"id": id, "type": "response", "command": cmd,
			"success": true, "data": data,
		})
	}
	emitEvent := func(m map[string]any) {
		m["type"] = m["t"]
		delete(m, "t")
		emit(m)
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var cmd struct {
			ID      string          `json:"id"`
			Type    string          `json:"type"`
			Message string          `json:"message"`
			Raw     json.RawMessage `json:"-"`
		}
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			emit(map[string]any{"type": "response", "command": "parse",
				"success": false, "error": err.Error()})
			continue
		}
		switch cmd.Type {
		case "prompt", "steer":
			// Sentinel messages probe response-edge cases: "nodata"
			// returns a response with no data key at all, "baddata"
			// returns unparseable data bytes.
			if cmd.Message == "nodata" {
				emit(map[string]any{"id": cmd.ID, "type": "response",
					"command": cmd.Type, "success": true})
				continue
			}
			if cmd.Message == "baddata" {
				// Valid JSON whose data decodes PARTIALLY: the first
				// disposition key writes "handled" into the struct, the
				// second errors — SendPrompt must still refuse the
				// "handled" shortcut because the decode failed.
				fmt.Fprintf(out,
					`{"id":%q,"type":"response","command":%q,`+
						`"success":true,`+
						`"data":{"disposition":"handled","disposition":[]}}`+"\n",
					cmd.ID, cmd.Type)
				out.Flush()
				continue
			}
			resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
			// Scripted turn: thinking + text + a tool call + a dialog.
			emitEvent(map[string]any{"t": "agent_start"})
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "thinking_delta", "contentIndex": 0, "delta": "pondering "}})
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "thinking_end", "contentIndex": 0, "content": "pondering done"}})
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": 1, "delta": "Hello "}})
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": 1, "delta": "world"}})
			emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
				"type": "text_end", "contentIndex": 1, "content": "Hello world"}})
			emitEvent(map[string]any{"t": "tool_execution_start",
				"toolCallId": "call_1", "toolName": "read",
				"args": map[string]any{"path": "/tmp/x"}})
			emitEvent(map[string]any{"t": "tool_execution_update",
				"toolCallId": "call_1", "toolName": "read",
				"partialResult": map[string]any{"pct": 50}})
			emitEvent(map[string]any{"t": "tool_execution_end",
				"toolCallId": "call_1", "toolName": "read",
				"result": map[string]any{"ok": true}, "isError": false})
			// Approval dialog the client must answer before settling.
			emitEvent(map[string]any{"t": "extension_ui_request",
				"id": "ui-1", "method": "confirm",
				"title": "Run tests?", "message": "about to run go test"})
		case "extension_ui_response":
			// Settle only after the dialog is resolved.
			emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
		case "abort":
			emitEvent(map[string]any{"t": "agent_settled", "aborted": true})
			resp(cmd.ID, "abort", nil)
		case "get_state":
			resp(cmd.ID, "get_state", map[string]any{"isStreaming": false})
		default:
			emit(map[string]any{"id": cmd.ID, "type": "response",
				"command": cmd.Type, "success": false,
				"error": "unknown command " + cmd.Type})
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "fake pi stdin:", err)
		os.Exit(1)
	}
	// stdin closed → orderly shutdown
	os.Exit(0)
}

// fakePiConfig returns a PiConfig that spawns this test binary as the
// fake pi RPC subprocess.
func fakePiConfig(t *testing.T) PiConfig {
	t.Helper()
	return PiConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run", "TestHelperPiRPC"},
		Env:    []string{"GO_AMATE_FAKE_PI=1"},
	}
}

// dialogPiConfig spawns the fake pi that exercises all extension UI
// dialog kinds in order.
func dialogPiConfig(t *testing.T) PiConfig {
	t.Helper()
	return PiConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run", "TestHelperPiDialogs"},
		Env:    []string{"GO_AMATE_FAKE_PI_DIALOGS=1"},
	}
}

// stickyPiConfig spawns the wedged fake pi that closes stdout early
// but keeps running until signaled.
func stickyPiConfig(t *testing.T) PiConfig {
	t.Helper()
	return PiConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run", "TestHelperPiSticky"},
		Env:    []string{"GO_AMATE_FAKE_PI_STICKY=1"},
	}
}

type collectSink struct {
	mu  sync.Mutex
	evs []protocol.Event
}

func (c *collectSink) sink(ev protocol.Event) {
	c.mu.Lock()
	c.evs = append(c.evs, ev)
	c.mu.Unlock()
}

func (c *collectSink) ofType(t protocol.EventType) []protocol.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []protocol.Event
	for _, e := range c.evs {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

func (c *collectSink) waitFor(t *testing.T, pred func(protocol.Event) bool, what string, timeout time.Duration) protocol.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for _, e := range c.evs {
			if pred(e) {
				c.mu.Unlock()
				return e
			}
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; events: %v", what, c.types())
	return protocol.Event{}
}

func (c *collectSink) types() []string {
	var out []string
	for _, e := range c.evs {
		out = append(out, string(e.Type))
	}
	return out
}

func TestPiAdapterFullTurn(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-1", fakePiConfig(t), cs.sink)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := a.SendPrompt(ctx, "hello", false); err != nil {
		t.Fatal(err)
	}

	// Streaming thinking + text deltas.
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventThinkingDone && strings.Contains(e.Thinking, "pondering done")
	}, "thinking.done", 10*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "Hello world"
	}, "text.done", 10*time.Second)

	deltas := cs.ofType(protocol.EventTextDelta)
	var joined strings.Builder
	for _, d := range deltas {
		joined.WriteString(d.Delta)
	}
	if joined.String() != "Hello world" {
		t.Fatalf("text deltas: %q", joined.String())
	}

	// Tool lifecycle.
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventToolEnd && e.ToolCallID == "call_1" && !e.IsError
	}, "tool.end", 10*time.Second)
	if n := len(cs.ofType(protocol.EventToolStart)); n == 0 {
		t.Fatal("no tool.start")
	}

	// Approval round-trip: dialog arrives → needs_you.
	reqEv := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil &&
			e.Approval.ID == "ui-1" && e.Approval.Kind == protocol.ApprovalConfirm
	}, "approval.requested", 10*time.Second)
	if reqEv.Approval.Title != "Run tests?" {
		t.Fatalf("approval title: %q", reqEv.Approval.Title)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusNeedsYou
	}, "needs_you", 10*time.Second)

	// Settled must NOT have happened yet: the fake waits for the response.
	if evs := cs.ofType(protocol.EventTurnDone); len(evs) != 0 {
		t.Fatalf("turn.done before approval resolved: %+v", evs)
	}

	err := a.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: "ui-1", Allow: true})
	if err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalResolved &&
			e.Decision != nil && e.Decision.Allow
	}, "approval.resolved", 10*time.Second)

	// Now the turn settles: turn.done + status done.
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "turn.done", 10*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusDone
	}, "status done", 10*time.Second)

	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestPiAdapterDialogKindsRoundTrip verifies all four extension UI
// request kinds reach the UI as distinct approval kinds and that the
// wire responses carry the expected values.
func TestPiAdapterDialogKindsRoundTrip(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-dialogs", dialogPiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.SendPrompt(ctx, "start", false); err != nil {
		t.Fatal(err)
	}

	selectReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "sel-1"
	}, "select request", 5*time.Second)
	if selectReq.Approval.Kind != protocol.ApprovalSelect || len(selectReq.Approval.Options) != 2 || selectReq.Approval.Options[1] != "beta" {
		t.Fatalf("select approval = %+v", selectReq.Approval)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{RequestID: "sel-1", Allow: true, Value: "custom-choice"}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `"value":"custom-choice"`)
	}, "select response echo", 5*time.Second)

	confirmReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "conf-1"
	}, "confirm request", 5*time.Second)
	if confirmReq.Approval.Kind != protocol.ApprovalConfirm {
		t.Fatalf("confirm kind = %s", confirmReq.Approval.Kind)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{RequestID: "conf-1", Allow: false}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `"confirmed":false`)
	}, "confirm response echo", 5*time.Second)

	inputReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "in-1"
	}, "input request", 5*time.Second)
	if inputReq.Approval.Kind != protocol.ApprovalInput {
		t.Fatalf("input kind = %s", inputReq.Approval.Kind)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{RequestID: "in-1", Allow: true, Value: "Amate"}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `"value":"Amate"`)
	}, "input response echo", 5*time.Second)

	editorReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "ed-1"
	}, "editor request", 5*time.Second)
	if editorReq.Approval.Kind != protocol.ApprovalEditor {
		t.Fatalf("editor kind = %s", editorReq.Approval.Kind)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{RequestID: "ed-1", Allow: true, Value: "line one\nline two"}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `line one\nline two`)
	}, "editor response echo", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool { return e.Type == protocol.EventTurnDone }, "turn done", 5*time.Second)

	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPiAdapterImmediateExitForwardsDiagnostics(t *testing.T) {
	cs := &collectSink{}
	cfg := PiConfig{
		Binary: os.Args[0],
		Args:   []string{"-test.run", "TestHelperPiDie"},
		Env:    []string{"GO_AMATE_FAKE_PI_DIE=1"},
	}
	a := NewPiAdapter("sess-die", cfg, cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ev := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError && e.IsError
	}, "detailed turn error", 5*time.Second)
	for _, want := range []string{
		os.Args[0], "TestHelperPiDie", "exit status 7",
		"fatal: missing API key for test-provider",
	} {
		if !strings.Contains(ev.Detail, want) {
			t.Fatalf("exit detail missing %q:\n%s", want, ev.Detail)
		}
	}
	// A prompt sent after the crash must fail promptly with the same
	// resolved command/stderr context instead of hanging until timeout.
	if err := a.SendPrompt(ctx, "hello", false); err == nil {
		t.Fatal("SendPrompt after immediate exit should fail")
	} else if !strings.Contains(err.Error(), "fatal: missing API key") {
		t.Fatalf("SendPrompt error lacks stderr: %v", err)
	}
}

func TestPiAdapterAbort(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-2", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError && e.IsError
	}, "aborted turn", 10*time.Second)
	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPiAdapterResolveUnknownApproval(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-3", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: "nope", Allow: true}); err != ErrNoPendingApproval {
		t.Fatalf("resolve unknown: %v", err)
	}
}

func TestPiAdapterSendKeysUnsupported(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-4", fakePiConfig(t), cs.sink)
	if err := a.SendKeys(context.Background(), "y"); err != ErrUnsupported {
		t.Fatalf("SendKeys: %v", err)
	}
}

func TestPiAdapterCloseIdempotent(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-5", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// Writes after close fail cleanly.
	if err := a.SendPrompt(ctx, "late", false); err == nil {
		t.Fatal("prompt after close should fail")
	}
	fmt.Println("snapshot:", a.Snapshot())
}

// An agent_settled whose payload fails to parse (valid JSON, wrong
// field types) must end the turn as an ERROR, never as a bogus
// clean finish.
func TestPiMalformedAgentSettledEmitsError(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("s1", PiConfig{}, cs.sink).(*piAdapter)

	// Outer record is valid JSON, but `aborted` has the wrong type,
	// so the settled-branch unmarshal fails.
	a.handleRecord([]byte(`{"type":"agent_settled","aborted":"bad"}`))

	var found bool
	for _, e := range cs.ofType(protocol.EventTurnError) {
		found = true
		if !e.IsError {
			t.Fatalf("turn error IsError=false: %+v", e)
		}
	}
	if !found {
		t.Fatalf("no EventTurnError; events=%v", cs.types())
	}
	if got := cs.ofType(protocol.EventTurnDone); len(got) > 0 {
		t.Fatalf("malformed agent_settled emitted EventTurnDone: %+v", got)
	}
}

// Tool events whose payload fields have the wrong types are
// skipped, not emitted with zero values.
func TestPiMalformedToolEventSkipped(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("s1", PiConfig{}, cs.sink).(*piAdapter)

	for _, bad := range []string{
		`{"type":"tool_execution_start","toolCallId":42}`,
		`{"type":"tool_execution_update","toolCallId":42}`,
		`{"type":"tool_execution_end","isError":"notabool"}`,
	} {
		a.handleRecord([]byte(bad))
	}
	for _, et := range []protocol.EventType{
		protocol.EventToolStart, protocol.EventToolUpdate, protocol.EventToolEnd,
	} {
		if got := cs.ofType(et); len(got) > 0 {
			t.Fatalf("malformed record emitted %v: %+v", et, got)
		}
	}
}

// Real SendPrompt against the fake pi: a response with NO data, and
// one with unparseable data, must both complete without emitting the
// "handled, no run started" turn-done shortcut.
func TestPiSendPromptEdgeResponses(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-edge", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	for _, msg := range []string{"nodata", "baddata"} {
		if err := a.SendPrompt(ctx, msg, false); err != nil {
			t.Fatalf("SendPrompt(%q): %v", msg, err)
		}
	}
	for _, e := range cs.ofType(protocol.EventTurnDone) {
		if strings.Contains(e.Detail, "handled") {
			t.Fatalf("edge response produced handled turn-done: %+v", e)
		}
	}
}

// Close must wait for real process exit (cmd.Wait), not merely for
// stdout EOF: a wedged agent that closed stdout but stayed alive is
// terminated via SIGTERM and Close returns only after Wait() ran.
func TestPiCloseWaitsForProcessExit(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-sticky", stickyPiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	pa := a.(*piAdapter)
	// Give readLoop a moment to observe the stdout EOF.
	select {
	case <-pa.done:
	case <-time.After(5 * time.Second):
		t.Fatal("readLoop did not observe stdout EOF")
	}
	select {
	case <-pa.waited:
		t.Fatal("waited closed before process actually exited")
	default:
	}
	if err := a.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Non-blocking check: Close must not have returned before
	// cmd.Wait() produced real exit evidence.
	select {
	case <-pa.waited:
	default:
		t.Fatal("Close returned before cmd.Wait() completed")
	}
}
