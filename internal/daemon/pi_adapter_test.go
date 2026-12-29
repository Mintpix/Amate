//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "form-1",
				"method": "form", "title": "Release form", "message": "fill all fields",
				"fields": []map[string]any{
					{"id": "name", "prompt": "Release name", "kind": "text", "required": true},
					{"id": "count", "prompt": "Build count", "kind": "number", "required": true},
					{"id": "target", "prompt": "Target", "kind": "select", "options": []string{"staging", "prod"}},
					{"id": "checks", "prompt": "Checks", "kind": "multi", "options": []string{"lint", "tests"}},
					{"id": "confirm", "prompt": "Confirm", "kind": "confirm", "required": true},
				}}
		},
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "plan-1",
				"method": "plan", "title": "Review plan", "plan": "## Plan\n1. audit"}
		},
		func() map[string]any {
			return map[string]any{"t": "extension_ui_request", "id": "plan-2",
				"method": "plan", "title": "Review plan", "plan": "## Plan v2"}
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
	if os.Getenv("GO_AMATE_FAKE_PI_STARTUP") == "1" {
		emitEvent(map[string]any{"t": "extension_ui_request", "method": "notify",
			"message": "Advisor restored: test", "notifyType": "info"})
		emitEvent(map[string]any{"t": "extension_ui_request", "method": "setStatus",
			"statusKey": "pi-lens-lsp", "statusText": "\x1b[38;2;135;144;149mLSP ✗\x1b[39m"})
		emitEvent(map[string]any{"t": "extension_ui_request", "method": "setStatus",
			"statusKey": "sync"})
		emitEvent(map[string]any{"t": "extension_ui_request", "method": "setWidget",
			"widgetKey": "sync:attention"})
		emitEvent(map[string]any{"t": "extension_ui_request", "method": "setStatus",
			"statusKey": "magpie", "statusText": "magpie worker"})
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var cmd struct {
			ID                string          `json:"id"`
			Type              string          `json:"type"`
			Message           string          `json:"message"`
			StreamingBehavior string          `json:"streamingBehavior"`
			Raw               json.RawMessage `json:"-"`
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
			switch cmd.Message {
			case "late_settle":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": "first reply"}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{map[string]any{"type": "text", "text": "first reply"}}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				time.Sleep(150 * time.Millisecond)
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "active_steer_start":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				continue
			case "steer-now":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "queued"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": "steer via " + cmd.StreamingBehavior}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{map[string]any{"type": "text", "text": "steer via " + cmd.StreamingBehavior}}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "empty_text_end":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_delta", "contentIndex": 0, "delta": "streamed "}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": ""}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{map[string]any{"type": "text", "text": "streamed final"}}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "multi_tool_turn":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": "first reply"}})
				firstMsg := map[string]any{
					"role": "assistant", "stopReason": "toolUse",
					"content": []any{map[string]any{"type": "text", "text": "first reply"}},
				}
				emitEvent(map[string]any{"t": "message_end", "message": firstMsg})
				emitEvent(map[string]any{"t": "turn_end", "message": firstMsg})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_delta", "contentIndex": 1, "delta": "partial second"}})
				secondMsg := map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{
						map[string]any{"type": "thinking", "thinking": "second thought"},
						map[string]any{"type": "text", "text": "second authoritative"},
					},
				}
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{firstMsg, secondMsg}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "simple":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": "reply via " + cmd.Type}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{map[string]any{"type": "text", "text": "reply via " + cmd.Type}}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "message_end_only":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_delta", "contentIndex": 1, "delta": "partial "}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "stop",
					"content": []any{
						map[string]any{"type": "thinking", "thinking": "deep thought"},
						map[string]any{"type": "text", "text": "Authoritative reply"},
						map[string]any{"type": "text", "text": "Second block"},
					}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				continue
			case "error_only":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "error",
					"errorMessage": "Error only, no agent_end"}})
				continue
			case "message_end_error":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_end", "message": map[string]any{
					"role": "assistant", "stopReason": "error",
					"errorMessage": "API rate limit exceeded: 429 too many requests",
					"content":      []any{}}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
				emitEvent(map[string]any{"t": "agent_settled", "aborted": false})
				emitEvent(map[string]any{"t": "queue_update", "steering": []string{}, "followUp": []string{}})
				continue
			case "agent_end_only":
				resp(cmd.ID, cmd.Type, map[string]any{"disposition": "started"})
				emitEvent(map[string]any{"t": "agent_start"})
				emitEvent(map[string]any{"t": "message_start", "message": map[string]any{"role": "assistant"}})
				emitEvent(map[string]any{"t": "message_update", "assistantMessageEvent": map[string]any{
					"type": "text_end", "contentIndex": 0, "content": "Reply via agent_end"}})
				emitEvent(map[string]any{"t": "agent_end", "messages": []any{}, "willRetry": false})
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

// startupPiConfig emits real-pi-shaped fire-and-forget extension UI
// notifications before reading commands.
func startupPiConfig(t *testing.T) PiConfig {
	t.Helper()
	cfg := fakePiConfig(t)
	cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_PI_STARTUP=1")
	return cfg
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
		snapshot := append([]protocol.Event(nil), c.evs...)
		c.mu.Unlock()
		for _, e := range snapshot {
			if pred(e) {
				return e
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; events: %v", what, c.types())
	return protocol.Event{}
}

func (c *collectSink) types() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.evs))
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

	// Form request: fields arrive intact and answers are echoed in the
	// extension_ui_response payload.
	formReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "form-1"
	}, "form request", 5*time.Second)
	if formReq.Approval.Kind != protocol.ApprovalForm || len(formReq.Approval.Fields) != 5 ||
		formReq.Approval.Fields[0].ID != "name" || formReq.Approval.Fields[0].Kind != protocol.FormFieldText ||
		formReq.Approval.Fields[1].Kind != protocol.FormFieldNumber ||
		formReq.Approval.Fields[2].Options[1] != "prod" ||
		formReq.Approval.Fields[3].Kind != protocol.FormFieldMulti ||
		formReq.Approval.Fields[4].Kind != protocol.FormFieldConfirm {
		t.Fatalf("form approval = %+v", formReq.Approval)
	}
	formAnswers := []protocol.FormAnswer{
		{FieldID: "name", Value: "1.4"},
		{FieldID: "count", Value: "7"},
		{FieldID: "target", Value: "staging"},
		{FieldID: "checks", Selected: []string{"lint", "tests"}},
		{FieldID: "confirm", Value: "true"},
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: "form-1", Allow: true, Answers: formAnswers}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta &&
			strings.Contains(e.Delta, `"answers":[{"field_id":"name","value":"1.4"}`) &&
			strings.Contains(e.Delta, `"field_id":"checks","selected":["lint","tests"]`)
	}, "form response echo", 5*time.Second)

	// Plan review: approve and revise both carry confirmed/value.
	planReq := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "plan-1"
	}, "plan request", 5*time.Second)
	if planReq.Approval.Kind != protocol.ApprovalPlanReview || planReq.Approval.Plan != "## Plan\n1. audit" {
		t.Fatalf("plan approval = %+v", planReq.Approval)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{RequestID: "plan-1", Allow: true}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `"id":"plan-1"`) &&
			strings.Contains(e.Delta, `"confirmed":true`)
	}, "plan approve echo", 5*time.Second)

	planRev := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "plan-2"
	}, "second plan request", 5*time.Second)
	if planRev.Approval.Kind != protocol.ApprovalPlanReview || planRev.Approval.Plan != "## Plan v2" {
		t.Fatalf("second plan approval = %+v", planRev.Approval)
	}
	if err := a.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: "plan-2", Allow: false, Value: "split step 1"}); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDelta && strings.Contains(e.Delta, `"id":"plan-2"`) &&
			strings.Contains(e.Delta, `"confirmed":false`) &&
			strings.Contains(e.Delta, `"value":"split step 1"`)
	}, "plan revision echo", 5*time.Second)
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

// Real pi 1.12 emits fire-and-forget extension UI notifications
// (notify/setStatus/setWidget) during startup. They must feed live
// progress without marking an idle session running, and an idle first
// message must go out as `prompt`, never a queued `steer`.
func TestPiStartupUIProgressDoesNotMarkRunningAndIdleSteerUsesPrompt(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-startup", startupPiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	ev := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == "" &&
			strings.Contains(e.Detail, "Advisor restored: test") &&
			strings.Contains(e.Detail, "LSP ✗") &&
			strings.Contains(e.Detail, "magpie worker")
	}, "startup progress", 5*time.Second)
	if strings.ContainsRune(ev.Detail, 0x1b) {
		t.Fatalf("ANSI escape leaked into progress: %q", ev.Detail)
	}
	for _, e := range cs.ofType(protocol.EventStatusChanged) {
		if e.Status != "" {
			t.Fatalf("startup notification changed lifecycle status: %+v", e)
		}
	}

	// Sending with steer=true on an idle adapter must fall back to
	// prompt; the fake echoes the actual command type in its reply.
	if err := a.SendPrompt(ctx, "simple", true); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "reply via prompt"
	}, "prompt fallback reply", 5*time.Second)
	for _, e := range cs.ofType(protocol.EventTextDone) {
		if strings.Contains(e.Text, "reply via steer") {
			t.Fatalf("idle steer was sent as steer: %+v", e)
		}
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusDone
	}, "done status", 5*time.Second)
}

func TestPiFireAndForgetProgressKeyedClear(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-progress", PiConfig{}, cs.sink).(*piAdapter)
	for _, rec := range []string{
		`{"type":"extension_ui_request","method":"setStatus","statusKey":"a","statusText":"\u001b[31mAlpha\u001b[0m"}`,
		`{"type":"extension_ui_request","method":"setStatus","statusKey":"b","statusText":"Beta"}`,
		`{"type":"extension_ui_request","method":"notify","message":"Heads up","notifyType":"warning"}`,
		`{"type":"extension_ui_request","method":"setWidget","widgetKey":"w"}`,
		`{"type":"extension_ui_request","method":"setStatus","statusKey":"a"}`,
	} {
		a.handleRecord([]byte(rec))
	}
	var details []string
	for _, e := range cs.ofType(protocol.EventStatusChanged) {
		if e.Status != "" {
			t.Fatalf("fire-and-forget emitted lifecycle status: %+v", e)
		}
		details = append(details, e.Detail)
	}
	if len(details) == 0 {
		t.Fatal("no progress details emitted")
	}
	last := details[len(details)-1]
	if strings.Contains(last, "Alpha") || strings.ContainsRune(last, 0x1b) {
		t.Fatalf("keyed clear/ANSI handling wrong: %q", last)
	}
	if !strings.Contains(last, "warning: Heads up") || !strings.Contains(last, "Beta") {
		t.Fatalf("progress missing notify/Beta: %q", last)
	}
	if !strings.Contains(details[0], "Alpha") {
		t.Fatalf("initial ANSI status missing Alpha: %q", details[0])
	}
}

// Real-pi end-of-turn chronology: message_end carries authoritative
// content / stopReason errors, agent_end settles when no later error
// occurred, and a settled error must not be overwritten by a trailing
// agent_end/agent_settled.
func TestPiMessageEndAgentEndAndErrorLifecycle(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-lifecycle", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	pa := a.(*piAdapter)
	barrier := func() {
		t.Helper()
		if _, err := pa.command(ctx, map[string]any{"type": "get_state"}); err != nil {
			t.Fatalf("get_state barrier: %v", err)
		}
	}

	countStatus := func(st protocol.SessionStatus) int {
		n := 0
		for _, e := range cs.ofType(protocol.EventStatusChanged) {
			if e.Status == st {
				n++
			}
		}
		return n
	}

	if err := a.SendPrompt(ctx, "message_end_only", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "Authoritative reply\n\nSecond block"
	}, "authoritative text", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventThinkingDone && e.Thinking == "deep thought"
	}, "authoritative thinking", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "turn done from agent_end", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusDone
	}, "done from agent_end", 5*time.Second)
	barrier()
	if n := len(cs.ofType(protocol.EventTurnDone)); n != 1 {
		t.Fatalf("turn.done count = %d, want 1 (agent_end + agent_settled dedup)", n)
	}
	if n := countStatus(protocol.StatusDone); n != 1 {
		t.Fatalf("done status count = %d, want 1", n)
	}
	if n := len(cs.ofType(protocol.EventTurnError)); n != 0 {
		t.Fatalf("unexpected turn.error: %+v", cs.ofType(protocol.EventTurnError))
	}

	doneBefore := len(cs.ofType(protocol.EventTurnDone))
	statusDoneBefore := countStatus(protocol.StatusDone)
	if err := a.SendPrompt(ctx, "message_end_error", false); err != nil {
		t.Fatal(err)
	}
	errEv := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError && strings.Contains(e.Detail, "API rate limit exceeded: 429")
	}, "message_end error", 5*time.Second)
	if !errEv.IsError {
		t.Fatalf("turn error IsError=false: %+v", errEv)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusError
	}, "error status", 5*time.Second)
	barrier()
	if n := len(cs.ofType(protocol.EventTurnDone)); n != doneBefore {
		t.Fatalf("error turn emitted turn.done: %d -> %d", doneBefore, n)
	}
	if n := countStatus(protocol.StatusDone); n != statusDoneBefore {
		t.Fatalf("error turn emitted done status: %d -> %d", statusDoneBefore, n)
	}

	if err := a.SendPrompt(ctx, "agent_end_only", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "Reply via agent_end"
	}, "agent_end reply", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return len(cs.ofType(protocol.EventTurnDone)) == doneBefore+1
	}, "agent_end-only turn.done", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return countStatus(protocol.StatusDone) == statusDoneBefore+1
	}, "agent_end-only done status", 5*time.Second)
}

// The fake emits the prompt response and the whole turn in one immediate
// burst. user.message must still precede the first assistant event and
// the terminal outcome because prompt bookkeeping runs on the response.
func TestPiUserMessagePrecedesAssistantAndTerminalEvents(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-order", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	if err := a.SendPrompt(ctx, "simple", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusDone
	}, "done status", 5*time.Second)
	if _, err := a.(*piAdapter).command(ctx, map[string]any{"type": "get_state"}); err != nil {
		t.Fatal(err)
	}
	cs.mu.Lock()
	events := append([]protocol.Event(nil), cs.evs...)
	cs.mu.Unlock()
	userIdx := -1
	firstAssistant := -1
	firstTerminal := -1
	for i, e := range events {
		switch e.Type {
		case protocol.EventUserMessage:
			if userIdx < 0 {
				userIdx = i
			}
		case protocol.EventTextDelta, protocol.EventTextDone,
			protocol.EventThinkingDelta, protocol.EventThinkingDone,
			protocol.EventToolStart, protocol.EventToolEnd:
			if firstAssistant < 0 {
				firstAssistant = i
			}
		case protocol.EventTurnDone, protocol.EventTurnError:
			if firstTerminal < 0 {
				firstTerminal = i
			}
		case protocol.EventStatusChanged:
			if e.Status == protocol.StatusDone || e.Status == protocol.StatusError {
				if firstTerminal < 0 {
					firstTerminal = i
				}
			}
		}
	}
	if userIdx < 0 || firstAssistant < 0 || firstTerminal < 0 {
		t.Fatalf("missing ordered events: user=%d assistant=%d terminal=%d all=%v",
			userIdx, firstAssistant, firstTerminal, cs.types())
	}
	if userIdx > firstAssistant {
		t.Fatalf("user.message index %d after first assistant event %d: %v",
			userIdx, firstAssistant, cs.types())
	}
	if userIdx > firstTerminal {
		t.Fatalf("user.message index %d after terminal outcome %d: %v",
			userIdx, firstTerminal, cs.types())
	}
}

// A trailing agent_settled from the previous turn must not settle the
// next prompt while its prompt command is still in flight.
func TestPiLateSettledDoesNotSettleNextPrompt(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-late", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	if err := a.SendPrompt(ctx, "late_settle", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "first reply"
	}, "first reply", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "first done", 5*time.Second)
	if err := a.SendPrompt(ctx, "simple", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "reply via prompt"
	}, "second reply", 5*time.Second)
	if _, err := a.(*piAdapter).command(ctx, map[string]any{"type": "get_state"}); err != nil {
		t.Fatal(err)
	}
	if n := len(cs.ofType(protocol.EventTurnDone)); n != 2 {
		t.Fatalf("turn.done count = %d, want 2 (late settled must not settle next prompt): %+v",
			n, cs.ofType(protocol.EventTurnDone))
	}
	var doneStatuses int
	for _, e := range cs.ofType(protocol.EventStatusChanged) {
		if e.Status == protocol.StatusDone {
			doneStatuses++
		}
	}
	if doneStatuses != 2 {
		t.Fatalf("status done count = %d, want 2", doneStatuses)
	}
}

// Genuine steering while a run is active must still go out as steer.
func TestPiActiveSteerKeepsSteer(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-steer", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	if err := a.SendPrompt(ctx, "active_steer_start", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusRunning
	}, "running", 5*time.Second)
	if err := a.SendPrompt(ctx, "steer-now", true); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "steer via steer"
	}, "steer reply", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "steer done", 5*time.Second)
}

// Error-only turn: a message_end error settles the run immediately even
// when pi never sends agent_end or agent_settled.
func TestPiErrorOnlyMessageEndSettlesWithoutAgentEnd(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-error-only", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	if err := a.SendPrompt(ctx, "error_only", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError &&
			strings.Contains(e.Detail, "Error only, no agent_end")
	}, "error only", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusError
	}, "error status", 5*time.Second)
	if _, err := a.(*piAdapter).command(ctx, map[string]any{"type": "get_state"}); err != nil {
		t.Fatal(err)
	}
	if got := cs.ofType(protocol.EventTurnDone); len(got) != 0 {
		t.Fatalf("error-only turn emitted done: %+v", got)
	}
	if got := cs.ofType(protocol.EventStatusChanged); len(got) == 0 {
		t.Fatal("no status events")
	} else {
		last := got[len(got)-1]
		if last.Status != protocol.StatusError {
			t.Fatalf("last status = %q, want error", last.Status)
		}
	}
}

type blockingWriteCloser struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingWriteCloser) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return 0, fmt.Errorf("write interrupted")
}

func (b *blockingWriteCloser) Close() error { return nil }

// A blocked stdin write must not hold the adapter mutex that Close needs
// to mark the session closed and terminate the child.
func TestPiWriteLineDoesNotBlockClose(t *testing.T) {
	w := &blockingWriteCloser{started: make(chan struct{}), release: make(chan struct{})}
	a := &piAdapter{stdin: w}
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- a.writeLine(map[string]string{"type": "get_state"})
	}()
	select {
	case <-w.started:
	case <-time.After(2 * time.Second):
		t.Fatal("writeLine never reached stdin")
	}
	closeDone := make(chan struct{})
	go func() {
		_ = a.Close(context.Background())
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		close(w.release)
		t.Fatal("Close blocked on a blocked writeLine")
	}
	close(w.release)
	select {
	case err := <-writeDone:
		if err == nil {
			t.Fatal("blocked writeLine returned nil after write interruption")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("writeLine did not return after release")
	}
}

func TestPiNativeContextValidation(t *testing.T) {
	base := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "ws")
	otherCwd := filepath.Join(t.TempDir(), "other")
	id := "s-native"
	header := func(hid, hcwd string) string {
		return fmt.Sprintf(`{"type":"session","version":3,"id":%q,"cwd":%q}`+"\n", hid, hcwd)
	}
	msg := `{"type":"message","id":"m1","message":{"role":"user","content":"hello"}}` + "\n"
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		body string
		ok   bool
	}{
		{"valid", header(id, cwd) + msg, true},
		{"header-id-mismatch", header("other-id", cwd) + msg, false},
		{"header-cwd-mismatch", header(id, otherCwd) + msg, false},
		{"empty-context", header(id, cwd), false},
		{"corrupt-json", header(id, cwd) + msg + "{broken\n", false},
		{"corrupt-message", header(id, cwd) + `{"type":"message","id":"m1","message":null}` + "\n", false},
		{"system-only", header(id, cwd) + `{"type":"message","id":"m1","message":{"role":"system","content":"x"}}` + "\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
			dir := piProjectSessionDir(base, cwd)
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
			write(dir, "2026-01-01T00-00-00-000Z_"+id+".jsonl", tc.body)
			if got := piNativeContextPresent(cwd, id); got != tc.ok {
				t.Fatalf("piNativeContextPresent = %v, want %v", got, tc.ok)
			}
		})
	}
	t.Run("wrong-project-only", func(t *testing.T) {
		t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
		otherDir := piProjectSessionDir(base, otherCwd)
		write(otherDir, "2026-01-01T00-00-00-000Z_"+id+".jsonl", header(id, otherCwd)+msg)
		if piNativeContextPresent(cwd, id) {
			t.Fatal("same-id file in another project was accepted")
		}
	})
}

func TestPiVerifyNativeContextUsesRPCIdentityAndMessages(t *testing.T) {
	cases := []struct {
		name           string
		requireMessage bool
		state          string
		msgs           string
		wantOK         bool
	}{
		{"ok", true, `{"sessionId":"s-rpc","messageCount":2}`, `{"messages":[{"role":"user"},{"role":"assistant"}]}`, true},
		{"wrong-session", true, `{"sessionId":"other","messageCount":2}`, `{"messages":[{"role":"user"}]}`, false},
		{"empty-required", true, `{"sessionId":"s-rpc","messageCount":0}`, `{"messages":[]}`, false},
		{"no-conversation-messages", true, `{"sessionId":"s-rpc","messageCount":1}`, `{"messages":[{"role":"system"}]}`, false},
		{"empty-allowed", false, `{"sessionId":"s-rpc","messageCount":0}`, `{"messages":[]}`, true},
		{"wrong-session-empty-allowed", false, `{"sessionId":"other","messageCount":0}`, `{"messages":[]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &piAdapter{pending: map[string]*pendingRPC{}}
			inR, inW := io.Pipe()
			a.stdin = inW
			go func() {
				sc := bufio.NewScanner(inR)
				for sc.Scan() {
					var rec struct {
						ID   string `json:"id"`
						Type string `json:"type"`
					}
					if json.Unmarshal(sc.Bytes(), &rec) != nil {
						continue
					}
					data := tc.state
					if rec.Type == "get_messages" {
						data = tc.msgs
					}
					a.handleRecord(fmt.Appendf(nil, `{"id":%q,"type":"response","command":%q,"success":true,"data":%s}`,
						rec.ID, rec.Type, data))
				}
				_ = sc.Err()
			}()
			err := a.VerifyNativeContext(context.Background(), "s-rpc", tc.requireMessage)
			_ = inW.Close()
			_ = inR.Close()
			if (err == nil) != tc.wantOK {
				t.Fatalf("VerifyNativeContext error = %v, wantOK=%v", err, tc.wantOK)
			}
		})
	}
}

// Multi-message tool turns must not duplicate earlier assistant content
// and empty text_end must not erase valid deltas/message_end content.
func TestPiMultiAssistantContentAndEmptyTextEnd(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-multi", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	if err := a.SendPrompt(ctx, "multi_tool_turn", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "second authoritative"
	}, "second authoritative", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventThinkingDone && e.Thinking == "second thought"
	}, "second thinking", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "multi done", 5*time.Second)
	if _, err := a.(*piAdapter).command(ctx, map[string]any{"type": "get_state"}); err != nil {
		t.Fatal(err)
	}
	var firstCount, laterCount int
	for _, e := range cs.ofType(protocol.EventTextDone) {
		switch e.Text {
		case "first reply":
			firstCount++
		case "second authoritative":
			laterCount++
		}
	}
	if firstCount != 1 || laterCount != 1 {
		t.Fatalf("text.done duplicates: first=%d later=%d all=%+v",
			firstCount, laterCount, cs.ofType(protocol.EventTextDone))
	}

	doneBefore := len(cs.ofType(protocol.EventTurnDone))
	if err := a.SendPrompt(ctx, "empty_text_end", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "streamed final"
	}, "streamed final", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return len(cs.ofType(protocol.EventTurnDone)) == doneBefore+1
	}, "empty text end done", 5*time.Second)
	if _, err := a.(*piAdapter).command(ctx, map[string]any{"type": "get_state"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range cs.ofType(protocol.EventTextDone) {
		if e.Text == "" {
			t.Fatal("empty text_end emitted an empty text.done")
		}
	}
}
