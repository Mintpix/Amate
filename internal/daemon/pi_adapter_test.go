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
