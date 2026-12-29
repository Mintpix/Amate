//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

// testServer spins a Manager + Server on httptest with the fake
// subprocess adapters.
func testServer(t *testing.T, token string) (*httptest.Server, *Manager) {
	t.Helper()
	ts, _, mgr := testServerFull(t, token)
	return ts, mgr
}

func testServerFull(t *testing.T, token string) (*httptest.Server, *Server, *Manager) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		DaemonURL: "http://daemon.test",
		Token:     token,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			cfg.Binary = os.Args[0]
			cfg.Args = []string{"-test.run", "TestHelperPiRPC"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_PI=1")
			return NewPiAdapter(sid, cfg, sink)
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			cfg.Binary = os.Args[0]
			cfg.Args = []string{"-test.run", "TestHelperAgyPTY"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_AGY=1")
			cfg.HookCommand = "amate hook" // fake agy never fires hooks anyway
			return NewAgyAdapter(sid, cfg, sink)
		},
	})
	srv := NewServer(mgr, token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
		mgr.Close(context.Background())
	})
	return ts, srv, mgr
}

func post(t *testing.T, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr *strings.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rdr = strings.NewReader(string(data))
	} else {
		rdr = strings.NewReader("")
	}
	req, _ := http.NewRequest("POST", url, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := readAll(resp)
	return resp, out
}

func readAll(resp *http.Response) ([]byte, error) {
	return io.ReadAll(resp.Body)
}

func getJSON(t *testing.T, url, token string, v any) int {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if v != nil {
		json.NewDecoder(resp.Body).Decode(v)
	}
	return resp.StatusCode
}

// sseEvent is one parsed SSE record.
type sseEvent struct {
	id, event, data string
}

// readSSE reads SSE records until pred matches or timeout.
func readSSE(t *testing.T, body interface {
	Read([]byte) (int, error)
}, pred func(sseEvent) bool, timeout time.Duration) (sseEvent, error) {
	t.Helper()
	type result struct {
		ev  sseEvent
		err error
	}
	ch := make(chan result, 1)
	go func() {
		sc := bufio.NewScanner(body)
		sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				ev.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				ev.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			case line == "":
				if ev.event != "" {
					if pred(ev) {
						ch <- result{ev: ev}
						return
					}
					ev = sseEvent{}
				}
			}
		}
		ch <- result{err: fmt.Errorf("stream ended: %v", sc.Err())}
	}()
	select {
	case r := <-ch:
		return r.ev, r.err
	case <-time.After(timeout):
		return sseEvent{}, fmt.Errorf("SSE timeout")
	}
}

func TestServerPiSessionEndToEnd(t *testing.T) {
	ts, _ := testServer(t, "")

	// Create a pi session in a real git repo.
	repoDir := initRepo(t)
	resp, body := post(t, ts.URL+"/api/v1/sessions", "", map[string]any{
		"agent": "pi", "cwd": repoDir, "name": "pi sess",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var info protocol.SessionInfo
	json.Unmarshal(body, &info)
	if info.ID == "" || info.Status != protocol.StatusIdle || info.Branch != "main" {
		t.Fatalf("session info: %+v", info)
	}

	// Open the SSE stream before prompting so no event is missed.
	sseResp, err := http.Get(ts.URL + "/api/v1/sessions/" + info.ID + "/stream?after_seq=0")
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE content type: %q", ct)
	}
	// Replay must include session.created (seq 1).
	ev, err := readSSE(t, sseResp.Body, func(e sseEvent) bool {
		return e.event == string(protocol.EventSessionCreated)
	}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ev.id != "1" {
		t.Fatalf("first replayed seq: %q", ev.id)
	}

	// Prompt → the fake pi streams a turn and asks a dialog.
	resp, body = post(t, ts.URL+"/api/v1/sessions/"+info.ID+"/prompt", "", map[string]any{
		"message": "do work",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prompt: %d %s", resp.StatusCode, body)
	}

	// Live events on the stream.
	ev, err = readSSE(t, sseResp.Body, func(e sseEvent) bool {
		return e.event == string(protocol.EventApprovalRequested)
	}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var approvalEv protocol.Event
	json.Unmarshal([]byte(ev.data), &approvalEv)
	reqID := approvalEv.Approval.ID

	// needs-you aggregation.
	var ny protocol.NeedsYouResponse
	if code := getJSON(t, ts.URL+"/api/v1/needs-you", "", &ny); code != 200 {
		t.Fatalf("needs-you: %d", code)
	}
	if len(ny.Items) != 1 || ny.Items[0].Approval == nil || ny.Items[0].Approval.ID != reqID {
		t.Fatalf("needs-you items: %+v", ny.Items)
	}

	// Resolve → turn settles.
	resp, body = post(t, ts.URL+"/api/v1/approvals/"+reqID, "", map[string]any{"allow": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve: %d %s", resp.StatusCode, body)
	}
	ev, err = readSSE(t, sseResp.Body, func(e sseEvent) bool {
		return e.event == string(protocol.EventTurnDone)
	}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	// Wait endpoint returns settled info.
	resp, body = post(t, ts.URL+"/api/v1/sessions/"+info.ID+"/wait", "", map[string]any{"timeout_ms": 2000})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wait: %d %s", resp.StatusCode, body)
	}
	var wr protocol.WaitResponse
	json.Unmarshal(body, &wr)
	if !wr.Settled || wr.Status != protocol.StatusDone {
		t.Fatalf("wait response: %+v", wr)
	}

	// A malformed wait body is a 400, not silently defaulting.
	waitReq, _ := http.NewRequest(http.MethodPost,
		ts.URL+"/api/v1/sessions/"+info.ID+"/wait",
		strings.NewReader("{not json"))
	waitReq.Header.Set("Content-Type", "application/json")
	badResp, err := ts.Client().Do(waitReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed wait body: %d, want 400", badResp.StatusCode)
	}

	// Events endpoint replays everything.
	var evs protocol.EventsResponse
	if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID+"/events?after_seq=0", "", &evs); code != 200 {
		t.Fatalf("events: %d", code)
	}
	if len(evs.Events) < 5 || evs.LastSeq < 5 {
		t.Fatalf("events replay: %d events, last %d", len(evs.Events), evs.LastSeq)
	}

	// Diff endpoint on the clean repo.
	var diff protocol.WorkspaceDiff
	if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID+"/diff", "", &diff); code != 200 {
		t.Fatalf("diff: %d", code)
	}
	if !diff.IsRepo || !diff.Clean {
		t.Fatalf("diff: %+v", diff)
	}

	// Delete → stopped, metadata still readable.
	req, _ := http.NewRequest("DELETE", ts.URL+"/api/v1/sessions/"+info.ID, nil)
	delResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", delResp.StatusCode)
	}
	var stored protocol.SessionInfo
	if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID, "", &stored); code != 200 {
		t.Fatalf("get deleted session: %d", code)
	}
	if stored.Status != protocol.StatusStopped {
		t.Fatalf("deleted status: %q", stored.Status)
	}
}

func TestServerAgySessionAndHook(t *testing.T) {
	requireAgyPTY(t)
	ts, _ := testServer(t, "")

	resp, body := post(t, ts.URL+"/api/v1/sessions", "", map[string]any{
		"agent": "agy", "cwd": t.TempDir(), "name": "agy sess",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var info protocol.SessionInfo
	json.Unmarshal(body, &info)

	// Snapshot eventually shows the PTY banner.
	var snap protocol.SnapshotResponse
	deadline := time.Now().Add(5 * time.Second)
	for {
		if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID+"/snapshot", "", &snap); code == 200 &&
			strings.Contains(snap.Snapshot, "agy ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot never showed banner: %q", snap.Snapshot)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// SendKeys reaches the PTY.
	resp, _ = post(t, ts.URL+"/api/v1/sessions/"+info.ID+"/keys", "", map[string]any{"keys": "hi"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("keys: %d", resp.StatusCode)
	}

	// Hook round-trip: auto PreToolUse returns explicit allow.
	resp, body = post(t, ts.URL+"/api/v1/hooks/agy", "", map[string]any{
		"session_id": info.ID,
		"event":      "PreToolUse",
		"payload":    json.RawMessage(`{"toolCall":{"id":"k1","name":"read"}}`),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hook: %d %s", resp.StatusCode, body)
	}
	var hookRes map[string]any
	json.Unmarshal(body, &hookRes)
	if hookRes["decision"] != "allow" {
		t.Fatalf("hook decision: %v", hookRes)
	}

	// Prompt echo through the PTY.
	resp, _ = post(t, ts.URL+"/api/v1/sessions/"+info.ID+"/prompt", "", map[string]any{
		"message": "ping"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prompt: %d", resp.StatusCode)
	}
}

func TestServerAuth(t *testing.T) {
	ts, _ := testServer(t, "tok123")

	if code := getJSON(t, ts.URL+"/api/v1/sessions", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", code)
	}
	if code := getJSON(t, ts.URL+"/api/v1/sessions", "tok123", nil); code != http.StatusOK {
		t.Fatalf("bearer: %d", code)
	}
	// ?token= is scoped to the SSE stream route only — rejected elsewhere.
	if code := getJSON(t, ts.URL+"/api/v1/sessions?token=tok123", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("query token on non-stream route: %d, want 401", code)
	}
	// ...but accepted on the stream route (SSE clients can't set headers).
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/sessions/nope/stream?token=tok123", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound { // auth passed; session missing → 404
		t.Fatalf("query token on stream: %d, want 404 (auth passed)", resp.StatusCode)
	}
	// M0 contract: /healthz requires the bearer when a token is set,
	// and rejects non-GET with 405 even before auth.
	if code := getJSON(t, ts.URL+"/healthz", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("healthz no token: %d, want 401", code)
	}
	if code := getJSON(t, ts.URL+"/healthz", "tok123", nil); code != http.StatusOK {
		t.Fatalf("healthz bearer: %d, want 200", code)
	}
	postHealth, _ := post(t, ts.URL+"/healthz", "", nil)
	if postHealth.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz no token: %d, want 405", postHealth.StatusCode)
	}
	// ?token= must NOT match malformed stream paths like /api/v1/sessions/stream.
	badStreamReq, _ := http.NewRequest("GET", ts.URL+"/api/v1/sessions/stream?token=tok123", nil)
	badStreamResp, err := http.DefaultClient.Do(badStreamReq)
	if err != nil {
		t.Fatal(err)
	}
	badStreamResp.Body.Close()
	if badStreamResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query token on /api/v1/sessions/stream: %d, want 401", badStreamResp.StatusCode)
	}
}

// Blasts N events into the session right after the client connects,
// then goes silent — the LAST event must still arrive without waiting
// for a heartbeat. Under the old drain→select order an event landing
// between the replay drain and the subscribe select would be missed
// forever.
func TestSSENoLostEventUnderBurst(t *testing.T) {
	ts, mgr := testServer(t, "")

	resp, body := post(t, ts.URL+"/api/v1/sessions", "", map[string]any{
		"agent": "pi", "cwd": t.TempDir(),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var info protocol.SessionInfo
	json.Unmarshal(body, &info)

	sseResp, err := http.Get(ts.URL + "/api/v1/sessions/" + info.ID + "/stream?after_seq=0")
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	// Burst 400 events immediately — some land inside the server's
	// replay/subscribe window. Then silence: no more events, no ping
	// shortcut (ping is 15s; assertion waits 4s). broadcast() is the
	// exact path a runtime's sink calls.
	const N = 400
	for i := range N {
		mgr.broadcast(info.ID, protocol.Event{
			Type: protocol.EventTextDelta, Delta: fmt.Sprintf("burst-%d", i)})
	}

	// Collect all events inside the reader goroutine so there is no
	// shared-state race on timeout, then verify exact contiguity and
	// final payload.
	type batchRes struct {
		events []sseEvent
		err    error
	}
	ch := make(chan batchRes, 1)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
		var got []sseEvent
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				ev.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				ev.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			case line == "":
				if ev.event != "" {
					got = append(got, ev)
					if n, err := strconv.ParseInt(ev.id, 10, 64); err == nil && n >= int64(N+1) {
						ch <- batchRes{events: got}
						return
					}
					ev = sseEvent{}
				}
			}
		}
		ch <- batchRes{events: got, err: fmt.Errorf("stream ended at %d events: %v", len(got), sc.Err())}
	}()

	var res batchRes
	select {
	case res = <-ch:
	case <-time.After(4 * time.Second):
		sseResp.Body.Close()
		res = <-ch
		t.Fatalf("timeout waiting for burst events: got %d (%v)", len(res.events), res.err)
	}
	if res.err != nil {
		t.Fatal(res.err)
	}
	if len(res.events) != N+1 {
		t.Fatalf("got %d events, want %d", len(res.events), N+1)
	}
	for i, e := range res.events {
		wantID := strconv.Itoa(i + 1)
		if e.id != wantID {
			t.Fatalf("event[%d] id = %q, want %q", i, e.id, wantID)
		}
	}
	var lastEv protocol.Event
	if err := json.Unmarshal([]byte(res.events[len(res.events)-1].data), &lastEv); err != nil {
		t.Fatalf("unmarshal last event: %v", err)
	}
	if lastEv.Delta != fmt.Sprintf("burst-%d", N-1) {
		t.Fatalf("last burst delta = %q, want %q", lastEv.Delta, fmt.Sprintf("burst-%d", N-1))
	}
}

// Deleted-session stream still replays existing events one-shot
// honoring after_seq, then ends; unknown sessions 404.
func TestSSEFinishedSessionReplay(t *testing.T) {
	ts, _ := testServer(t, "")
	resp, body := post(t, ts.URL+"/api/v1/sessions", "", map[string]any{
		"agent": "pi", "cwd": t.TempDir(),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var info protocol.SessionInfo
	json.Unmarshal(body, &info)

	req, _ := http.NewRequest("DELETE", ts.URL+"/api/v1/sessions/"+info.ID, nil)
	d, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	d.Body.Close()

	// after_seq beyond history → empty stream, 200, immediate EOF.
	sseResp, err := http.Get(ts.URL + "/api/v1/sessions/" + info.ID + "/stream?after_seq=9999")
	if err != nil {
		t.Fatal(err)
	}
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("finished stream: %d", sseResp.StatusCode)
	}
	out, _ := io.ReadAll(sseResp.Body)
	sseResp.Body.Close()
	if strings.Contains(string(out), "event:") {
		t.Fatalf("expected empty replay, got %q", out[:min(200, len(out))])
	}

	// Unknown session → 404.
	sseResp2, err := http.Get(ts.URL + "/api/v1/sessions/nope/stream")
	if err != nil {
		t.Fatal(err)
	}
	sseResp2.Body.Close()
	if sseResp2.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown stream: %d", sseResp2.StatusCode)
	}
}

func TestServerBriefs(t *testing.T) {
	ts, _ := testServer(t, "")
	resp, body := post(t, ts.URL+"/api/v1/briefs", "", map[string]any{
		"title": "M1 plan", "goal": "ship", "acceptance_criteria": []string{"a", "b"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save brief: %d %s", resp.StatusCode, body)
	}
	var b protocol.Brief
	json.Unmarshal(body, &b)

	var got protocol.Brief
	if code := getJSON(t, ts.URL+"/api/v1/briefs/"+b.ID, "", &got); code != 200 || got.Title != "M1 plan" {
		t.Fatalf("get brief: %d %+v", code, got)
	}
	var list protocol.BriefsResponse
	if code := getJSON(t, ts.URL+"/api/v1/briefs", "", &list); code != 200 || len(list.Briefs) != 1 {
		t.Fatalf("list briefs: %d %+v", code, list)
	}
}

func TestServerUnknownSession(t *testing.T) {
	ts, _ := testServer(t, "")
	resp, _ := post(t, ts.URL+"/api/v1/sessions/nope/prompt", "", map[string]any{"message": "x"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("prompt unknown: %d", resp.StatusCode)
	}
	resp, _ = post(t, ts.URL+"/api/v1/approvals/nope", "", map[string]any{"allow": true})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("resolve unknown: %d", resp.StatusCode)
	}
	if code := getJSON(t, ts.URL+"/api/v1/sessions/nope", "", nil); code != http.StatusNotFound {
		t.Fatalf("get unknown: %d", code)
	}
}

// Worktree creation through the API.
func TestServerWorktreeSession(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	resp, body := post(t, ts.URL+"/api/v1/sessions", "", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/feat",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var info protocol.SessionInfo
	json.Unmarshal(body, &info)
	if info.WorktreePath == "" || info.Branch != "iso/feat" {
		t.Fatalf("worktree info: %+v", info)
	}
	want := filepath.Join(repoDir, WorktreesDir, "iso-feat")
	if info.WorktreePath != want || info.Cwd != want {
		t.Fatalf("worktree path: %+v", info)
	}
}
