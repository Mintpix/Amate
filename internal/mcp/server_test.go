//go:build !android && !ios

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/daemon"
	"amate/internal/protocol"
)

// stubRuntime emits its turn output only when a prompt ARRIVES — so
// send/wait read real turn events, not a pre-baked done state.
type stubRuntime struct {
	sink    daemon.EventSink
	mu      sync.Mutex
	prompts []string
}

func (s *stubRuntime) Start(ctx context.Context) error { return nil }
func (s *stubRuntime) SendPrompt(ctx context.Context, message string, steer bool) error {
	s.mu.Lock()
	s.prompts = append(s.prompts, message)
	s.mu.Unlock()
	s.sink(protocol.Event{Type: protocol.EventUserMessage, Text: message})
	s.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	s.sink(protocol.Event{Type: protocol.EventTextDone, Text: "reply: " + message})
	s.sink(protocol.Event{Type: protocol.EventTurnDone})
	s.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	return nil
}
func (s *stubRuntime) Abort(ctx context.Context) error { return nil }
func (s *stubRuntime) ResolveApproval(ctx context.Context, d protocol.ApprovalDecision) error {
	return nil
}
func (s *stubRuntime) SendKeys(ctx context.Context, k string) error { return nil }
func (s *stubRuntime) Snapshot() string                             { return "" }
func (s *stubRuntime) Close(ctx context.Context) error              { return nil }

// recordingBackend captures tools/call arguments and a call
// count — the >64KiB frame test asserts the payload arrives intact,
// and the notification test proves zero side effects.
type recordingBackend struct {
	lastMsg string
	calls   int
	err     error // when set, backend calls fail (isError path)
	mu      sync.Mutex
}

func (r *recordingBackend) ListSessions(ctx context.Context) ([]protocol.SessionInfo, error) {
	return nil, nil
}
func (r *recordingBackend) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	return protocol.SessionInfo{ID: "s-1"}, nil
}
func (r *recordingBackend) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.lastMsg = message
	return r.err
}
func (r *recordingBackend) Wait(ctx context.Context, id string, timeoutMS int64) (protocol.WaitResponse, error) {
	return protocol.WaitResponse{SessionID: id, Settled: true, Status: protocol.StatusDone}, nil
}
func (r *recordingBackend) SummarizeSession(ctx context.Context, id string, afterSeq int64) (*client.TurnSummary, error) {
	return nil, errors.New("unimplemented")
}
func (r *recordingBackend) Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error) {
	return protocol.WorkspaceDiff{}, nil
}
func (r *recordingBackend) Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error) {
	return protocol.EventsResponse{}, nil
}
func (r *recordingBackend) SaveBrief(ctx context.Context, req protocol.SaveBriefRequest) (protocol.Brief, error) {
	return protocol.Brief{ID: "b-1", Title: req.Title}, nil
}
func (r *recordingBackend) GetBrief(ctx context.Context, id string) (protocol.Brief, error) {
	return protocol.Brief{ID: id}, nil
}
func (r *recordingBackend) ListBriefs(ctx context.Context) ([]protocol.Brief, error) {
	return nil, nil
}
func (r *recordingBackend) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastMsg
}
func (r *recordingBackend) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// realDaemon spins a Manager + Server on httptest with stub runtimes.
func realDaemon(t *testing.T) (*httptest.Server, *client.Client) {
	t.Helper()
	store, err := daemon.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := daemon.NewManager(store, daemon.ManagerOptions{
		DaemonURL: "http://d.test",
		NewPiRuntime: func(sid string, cfg daemon.PiConfig, sink daemon.EventSink) daemon.SessionRuntime {
			return &stubRuntime{sink: sink}
		},
		NewAgyRuntime: func(sid string, cfg daemon.AgyConfig, sink daemon.EventSink) daemon.SessionRuntime {
			return &stubRuntime{sink: sink}
		},
	})
	srv := daemon.NewServer(mgr, "")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		mgr.Close(context.Background())
	})
	return ts, client.New(ts.URL, "")
}

// rpc pipes one Server over io.Pipe pairs and exchanges frames.
// Reads carry a 5s deadline so a missing response fails the test
// instead of hanging. t.Cleanup closes pipes and waits for Serve.
type rpc struct {
	inW  *io.PipeWriter
	outR *bufio.Reader
	done chan error
}

func newRPC(t *testing.T, b Backend) *rpc {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- New(b).Serve(context.Background(), inR, outW)
	}()
	r := &rpc{inW: inW, outR: bufio.NewReader(outR), done: done}
	t.Cleanup(func() {
		inW.Close()
		outW.Close()
		inR.Close()
		outR.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("Serve did not return after pipe close")
		}
	})
	return r
}

// writeFrame sends one LF-terminated frame with a bounded wait —
// a wedged server never hangs the test.
func (r *rpc) writeFrame(t *testing.T, data []byte) {
	t.Helper()
	done := make(chan error, 1)
	go func() { _, err := r.inW.Write(data); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("write frame: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out writing a frame")
	}
}

// readLine reads one response line with a bounded wait.
func (r *rpc) readLine(t *testing.T) string {
	t.Helper()
	type got struct {
		line string
		err  error
	}
	ch := make(chan got, 1)
	go func() {
		l, e := r.outR.ReadString('\n')
		ch <- got{l, e}
	}()
	select {
	case g := <-ch:
		if g.err != nil {
			t.Fatalf("read response: %v", g.err)
		}
		return g.line
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a response line")
		return ""
	}
}

// call sends one request and reads one response line.
func (r *rpc) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	id := fmt.Sprintf("%d", time.Now().UnixNano())
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	res := r.callRaw(t, req)
	if res["id"] == nil || fmt.Sprint(res["id"]) != id {
		t.Fatalf("response id %v != request id %s", res["id"], id)
	}
	return res
}

// callRaw sends a raw request map and reads the response.
func (r *rpc) callRaw(t *testing.T, req map[string]any) map[string]any {
	t.Helper()
	data, _ := json.Marshal(req)
	r.writeFrame(t, append(data, '\n'))
	var res map[string]any
	if err := json.Unmarshal([]byte(r.readLine(t)), &res); err != nil {
		t.Fatalf("unparsable response: %v", err)
	}
	return res
}

// notify sends a JSON-RPC notification (no response expected).
func (r *rpc) notify(t *testing.T, method string) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	r.writeFrame(t, append(data, '\n'))
}

// toolText extracts the text payload of a SUCCESSFUL tools/call.
func toolText(t *testing.T, res map[string]any) string {
	t.Helper()
	if res["error"] != nil {
		t.Fatalf("tool call protocol error: %v", res["error"])
	}
	result, ok := res["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", res)
	}
	// isError MUST be present and exactly false — a missing or
	// mistyped flag must not silently pass.
	if v, ok := result["isError"]; !ok || v != false {
		t.Fatalf("tool result isError %v (absent/non-false): %v", v, res)
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("empty content: %v", res)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

// mustJSON unmarshals tool text into dst, failing on bad JSON.
func mustJSON(t *testing.T, res map[string]any, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(toolText(t, res)), dst); err != nil {
		t.Fatalf("tool payload %v: %v", res, err)
	}
}

func TestMCPInitializeListPing(t *testing.T) {
	c := client.New("http://127.0.0.1:9", "") // unreachable fine — no daemon calls here
	r := newRPC(t, c)

	res := r.call(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	result := res["result"].(map[string]any)
	if result["protocolVersion"] != ProtocolVersion {
		t.Fatalf("protocolVersion %v", result["protocolVersion"])
	}
	info := result["serverInfo"].(map[string]any)
	if info["name"] != ServerName || info["version"] != ServerVersion {
		t.Fatalf("serverInfo %v", info)
	}
	caps := result["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatalf("capabilities %v", caps)
	}

	r.notify(t, "notifications/initialized")

	res = r.call(t, "ping", nil)
	if res["result"] == nil {
		t.Fatalf("ping result %v", res)
	}

	res = r.call(t, "tools/list", nil)
	tools := res["result"].(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	var spawnSchema map[string]any
	for _, tl := range tools {
		m := tl.(map[string]any)
		names[m["name"].(string)] = true
		// "required" is an array (possibly empty), never null.
		schema := m["inputSchema"].(map[string]any)
		if _, ok := schema["required"].([]any); !ok {
			t.Fatalf("required not an array for %v", tl)
		}
		if m["name"] == "session_spawn" {
			spawnSchema = schema
		}
	}
	for _, want := range []string{
		"session_list", "session_spawn", "session_send", "session_wait",
		"session_read", "brief_save", "brief_get", "brief_list",
	} {
		if !names[want] {
			t.Fatalf("tools/list missing %s: %v", want, names)
		}
	}
	if len(tools) != 8 {
		t.Fatalf("tools/list count %d, want 8", len(tools))
	}
	// Schema carries enum + minimum where the contract bounds values.
	props := spawnSchema["properties"].(map[string]any)
	wantEnum := func(prop string, vals ...string) {
		t.Helper()
		e, ok := props[prop].(map[string]any)["enum"].([]any)
		if !ok || len(e) != len(vals) {
			t.Fatalf("%s enum %v", prop, props[prop])
		}
		for i, v := range vals {
			if e[i] != v {
				t.Fatalf("%s enum %v want %v", prop, e, vals)
			}
		}
	}
	wantEnum("agent", "pi", "agy")
	wantEnum("approval_mode", "auto", "manual")
	// Every integer prop across all tools has minimum 0.
	for _, tl := range tools {
		p := tl.(map[string]any)["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for name, spec := range p {
			if spec.(map[string]any)["type"] == "integer" {
				if m := spec.(map[string]any)["minimum"]; m != float64(0) {
					t.Fatalf("%s.%s minimum %v", tl.(map[string]any)["name"], name, m)
				}
			}
		}
		// session_read mode enum.
		if tl.(map[string]any)["name"] == "session_read" {
			e := p["mode"].(map[string]any)["enum"].([]any)
			if len(e) != 3 || e[0] != "summary" || e[1] != "diff" || e[2] != "full" {
				t.Fatalf("mode enum %v", e)
			}
		}
	}
}

func TestMCPErrors(t *testing.T) {
	r := newRPC(t, client.New("http://127.0.0.1:9", ""))

	// Malformed JSON → -32700 with null id.
	r.writeFrame(t, []byte("{not json\n"))
	var res map[string]any
	json.Unmarshal([]byte(r.readLine(t)), &res)
	if res["id"] != nil {
		t.Fatalf("parse-error id %v, want null", res["id"])
	}
	if code := res["error"].(map[string]any)["code"]; code != float64(codeParseError) {
		t.Fatalf("code %v", code)
	}

	// VALID JSON but not a request object → -32600.
	for _, raw := range []string{
		`[]`,
		`{"jsonrpc":"2.0","id":1,"method":123}`, // non-string method
		`{"id":1,"method":"ping"}`,              // missing jsonrpc
		`{"jsonrpc":"2.0","id":{"x":1},"method":"ping"}`, // non-echoable id
	} {
		r.writeFrame(t, []byte(raw+"\n"))
		var got map[string]any
		json.Unmarshal([]byte(r.readLine(t)), &got)
		if got["error"].(map[string]any)["code"] != float64(codeInvalidRequest) {
			t.Fatalf("%q → %v", raw, got["error"])
		}
	}

	// A side-effecting tools/call WITHOUT an id is silently ignored:
	// no frame, no execution. Prove zero backend calls with a
	// recording backend, and a following ping answering normally.
	rec := &recordingBackend{}
	r2 := newRPC(t, rec)
	r2.writeFrame(t, []byte(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"session_send","arguments":{"session_id":"s","message":"hi"}}}`+"\n"))
	res = r2.callRaw(t, map[string]any{"jsonrpc": "2.0", "id": 42, "method": "ping"})
	if res["id"] != float64(42) || res["error"] != nil {
		t.Fatalf("ping after silent notification: %v", res)
	}
	if n := rec.callCount(); n != 0 {
		t.Fatalf("notification executed %d backend calls", n)
	}
	// The first rpc's ping still answers — ids echo verbatim.
	res = r.callRaw(t, map[string]any{"jsonrpc": "2.0", "id": "abc-1", "method": "ping"})
	if res["id"] != "abc-1" {
		t.Fatalf("string id echo: %v", res["id"])
	}
	res = r.callRaw(t, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "ping"})
	if res["id"] != float64(7) {
		t.Fatalf("number id echo: %v", res["id"])
	}
	// tools/call with non-object params → -32600.
	for _, raw := range []string{
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":null}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":[1]}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call"}`,
	} {
		r.writeFrame(t, []byte(raw+"\n"))
		var got map[string]any
		json.Unmarshal([]byte(r.readLine(t)), &got)
		if got["error"].(map[string]any)["code"] != float64(codeInvalidRequest) {
			t.Fatalf("%q → %v", raw, got["error"])
		}
	}

	// Explicit arguments:null → -32602 (params is an object but
	// its arguments field is not).
	res = r.callRaw(t, map[string]any{
		"jsonrpc": "2.0", "id": 11, "method": "tools/call",
		"params": map[string]any{"name": "session_list", "arguments": nil}})
	if res["error"].(map[string]any)["code"] != float64(codeInvalidParams) {
		t.Fatalf("arguments:null → %v", res["error"])
	}

	// A legal numeric id far beyond ANY float64 (400 digits)
	// echoes VERBATIM — decode the response id as RawMessage and
	// compare exactly; a float64 path would mangle or reject it.
	bigID := "1" + strings.Repeat("0", 400)
	r.writeFrame(t, []byte(`{"jsonrpc":"2.0","id":`+bigID+`,"method":"ping"}`+"\n"))
	rawLine := r.readLine(t)
	var res2 struct {
		ID     json.RawMessage `json:"id"`
		Result any             `json:"result"`
		Err    *rpcError       `json:"error"`
	}
	if err := json.Unmarshal([]byte(rawLine), &res2); err != nil {
		t.Fatalf("unparsable response %q: %v", rawLine, err)
	}
	if res2.Err != nil {
		t.Fatalf("big-id request errored: %v", res2.Err)
	}
	if res2.Result == nil {
		t.Fatalf("big-id response missing result: %s", rawLine)
	}
	if string(res2.ID) != bigID {
		t.Fatalf("big id echoed %s… want %s…", res2.ID[:20], bigID[:20])
	}

	res = r.call(t, "bogus/method", nil)
	if res["error"].(map[string]any)["code"] != float64(codeMethodNotFound) {
		t.Fatalf("method-not-found: %v", res["error"])
	}

	res = r.call(t, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}})
	if res["error"].(map[string]any)["code"] != float64(codeInvalidParams) {
		t.Fatalf("unknown tool: %v", res["error"])
	}
}

// Argument VALIDATION is -32602 and happens BEFORE any backend call.
func TestMCPValidationBeforeSideEffects(t *testing.T) {
	_, c := realDaemon(t)
	r := newRPC(t, c)

	bad := []map[string]any{
		{"agent": "codex"},                       // bad enum
		{"agent": "pi", "approval_mode": "yolo"}, // bad enum
		{"agent": "pi", "approval_mode": ""},     // explicit "" ≠ omitted
		{"agent": "pi", "timeout_ms": -5},        // negative
		{"agent": "pi", "timeout_ms": "fast"},    // wrong type
		{"agent": nil},                           // explicit null
		{"agent": "pi", "prompt": nil},           // explicit null prompt
		{"agent": "pi", "timeout_ms": nil},       // explicit null timeout
		{"agent": "pi", "prompt": "   "},         // blank prompt
		{"agent": "pi", "cwd": t.TempDir(), "prompt": "hi", "wait": true, "timeout_ms": -1},
	}
	for _, args := range bad {
		res := r.call(t, "tools/call", map[string]any{
			"name": "session_spawn", "arguments": args})
		if res["error"] == nil {
			t.Fatalf("args %v did not yield a protocol error: %v", args, res)
		}
		if res["error"].(map[string]any)["code"] != float64(codeInvalidParams) {
			t.Fatalf("args %v → code %v", args, res["error"])
		}
	}
	// Same discipline on other tools: send/read/wait params.
	other := []map[string]any{
		{"name": "session_send", "arguments": map[string]any{"session_id": "s", "message": "  "}},
		{"name": "session_send", "arguments": map[string]any{"session_id": "s", "message": nil}},
		{"name": "session_send", "arguments": map[string]any{"session_id": "s", "message": "x", "wait": true, "timeout_ms": -2}},
		{"name": "session_read", "arguments": map[string]any{"session_id": "s", "after_seq": -1}},
		{"name": "session_read", "arguments": map[string]any{"session_id": "s", "mode": "bogus"}},
		{"name": "session_wait", "arguments": map[string]any{"session_id": " "}},
		{"name": "brief_save", "arguments": map[string]any{"title": " "}},
	}
	for _, tc := range other {
		res := r.call(t, "tools/call", tc)
		if res["error"] == nil || res["error"].(map[string]any)["code"] != float64(codeInvalidParams) {
			t.Fatalf("%v → %v", tc, res)
		}
	}
	res := r.call(t, "tools/call", map[string]any{"name": "session_list"})
	var sessions []protocol.SessionInfo
	mustJSON(t, res, &sessions)
	if len(sessions) != 0 {
		t.Fatalf("bad calls still created sessions: %v", sessions)
	}
}

// A real BACKEND failure (not validation) lands as isError:true,
// never a protocol error.
func TestMCPBackendFailureIsError(t *testing.T) {
	rec := &recordingBackend{err: errors.New("daemon unreachable")}
	r := newRPC(t, rec)
	res := r.call(t, "tools/call", map[string]any{
		"name": "session_send",
		"arguments": map[string]any{
			"session_id": "s-1", "message": "hi",
		},
	})
	result, ok := res["result"].(map[string]any)
	if !ok || result["isError"] != true {
		t.Fatalf("backend error should be isError result: %v", res)
	}
	content := result["content"].([]any)
	if !strings.Contains(content[0].(map[string]any)["text"].(string), "daemon unreachable") {
		t.Fatalf("error text %v", content)
	}
}

// Frames larger than the old 64KB bufio.Scanner cap still parse AND
// the whole payload reaches the backend.
func TestMCPLargeFrame(t *testing.T) {
	rec := &recordingBackend{}
	r := newRPC(t, rec)
	big := strings.Repeat("x", 200*1024)
	res := r.call(t, "tools/call", map[string]any{
		"name": "session_send",
		"arguments": map[string]any{
			"session_id": "s-1",
			"message":    big, // 200KB — must arrive intact
		},
	})
	toolText(t, res) // asserts success
	if got := rec.last(); got != big {
		t.Fatalf("backend got %d bytes, want %d", len(got), len(big))
	}
}

// A write failure surfaces as a non-nil Serve error.
func TestMCPWriteErrorPropagates(t *testing.T) {
	inR, inW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- New(client.New("http://127.0.0.1:9", "")).Serve(
			context.Background(), inR, failWriter{})
	}()
	inW.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"))
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "write stdout") {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
	inW.Close()
	inR.Close()
}

type failWriter struct{}

func (failWriter) Write(p []byte) (int, error) { return 0, errors.New("boom") }

// End-to-end against a REAL daemon.Server: spawn → wait → read →
// diff → brief_list → second turn. The temp cwd is a non-repo
// (never the dirty worktree) so diff assertions are deterministic.
func TestMCPAgainstRealDaemon(t *testing.T) {
	_, c := realDaemon(t)
	r := newRPC(t, c)
	cwd := t.TempDir() // NOT a git repo — deterministic IsRepo=false

	r.call(t, "initialize", nil)
	r.notify(t, "notifications/initialized")

	res := r.call(t, "tools/call", map[string]any{
		"name": "brief_save",
		"arguments": map[string]any{
			"title":               "m3-brief",
			"goal":                "test it",
			"acceptance_criteria": []string{"a", "b"},
		},
	})
	var brief protocol.Brief
	mustJSON(t, res, &brief)
	if brief.ID == "" || brief.Title != "m3-brief" {
		t.Fatalf("brief_save: %v", res)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name":      "brief_get",
		"arguments": map[string]any{"id": brief.ID},
	})
	var got protocol.Brief
	mustJSON(t, res, &got)
	if got.Goal != "test it" {
		t.Fatalf("brief_get: %v", res)
	}

	res = r.call(t, "tools/call", map[string]any{"name": "brief_list"})
	var briefs []protocol.Brief
	mustJSON(t, res, &briefs)
	if len(briefs) != 1 || briefs[0].ID != brief.ID {
		t.Fatalf("brief_list: %v", res)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name": "session_spawn",
		"arguments": map[string]any{
			"agent":      "pi",
			"cwd":        cwd,
			"brief_id":   brief.ID,
			"prompt":     "hello",
			"wait":       true,
			"timeout_ms": 5000,
		},
	})
	var spawnOut struct {
		Session protocol.SessionInfo  `json:"session"`
		Wait    protocol.WaitResponse `json:"wait"`
	}
	mustJSON(t, res, &spawnOut)
	if spawnOut.Session.ID == "" {
		t.Fatalf("spawn: %v", res)
	}
	if spawnOut.Wait.Status != protocol.StatusDone {
		t.Fatalf("wait: %+v", spawnOut.Wait)
	}
	sid := spawnOut.Session.ID

	res = r.call(t, "tools/call", map[string]any{
		"name":      "session_read",
		"arguments": map[string]any{"session_id": sid},
	})
	var sum client.TurnSummary
	mustJSON(t, res, &sum)
	if sum.LastAssistantText != "reply: hello" || sum.Status != protocol.StatusDone {
		t.Fatalf("summary: %+v", sum)
	}
	if sum.DiffStat == nil || sum.DiffStat.IsRepo || sum.Branch != "" {
		t.Fatalf("diff stat %+v want non-repo", sum.DiffStat)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name":      "session_read",
		"arguments": map[string]any{"session_id": sid, "mode": "diff"},
	})
	var diff protocol.WorkspaceDiff
	mustJSON(t, res, &diff)
	if diff.IsRepo || diff.Cwd != cwd {
		t.Fatalf("diff: %+v want non-repo cwd %q", diff, cwd)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name":      "session_read",
		"arguments": map[string]any{"session_id": sid, "mode": "full"},
	})
	var evs protocol.EventsResponse
	mustJSON(t, res, &evs)
	if len(evs.Events) == 0 {
		t.Fatalf("full read empty")
	}

	res = r.call(t, "tools/call", map[string]any{"name": "session_list"})
	var sessions []protocol.SessionInfo
	mustJSON(t, res, &sessions)
	if len(sessions) != 1 || sessions[0].ID != sid {
		t.Fatalf("session_list: %v", sessions)
	}

	// Second turn: the stub emits "reply: again" on the new prompt.
	res = r.call(t, "tools/call", map[string]any{
		"name": "session_send",
		"arguments": map[string]any{
			"session_id": sid, "message": "again",
			"wait": true, "timeout_ms": 5000,
		},
	})
	var sendOut struct {
		Sent bool                  `json:"sent"`
		Wait protocol.WaitResponse `json:"wait"`
	}
	mustJSON(t, res, &sendOut)
	if !sendOut.Sent || !sendOut.Wait.Settled {
		t.Fatalf("send+wait: %v", res)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name":      "session_read",
		"arguments": map[string]any{"session_id": sid},
	})
	var sum2 client.TurnSummary
	mustJSON(t, res, &sum2)
	if sum2.LastAssistantText != "reply: again" {
		t.Fatalf("second turn text %q", sum2.LastAssistantText)
	}

	res = r.call(t, "tools/call", map[string]any{
		"name":      "session_wait",
		"arguments": map[string]any{"session_id": sid, "timeout_ms": 2000},
	})
	var waitRes protocol.WaitResponse
	mustJSON(t, res, &waitRes)
	if !waitRes.Settled {
		t.Fatalf("session_wait unsettled: %+v", waitRes)
	}
}
