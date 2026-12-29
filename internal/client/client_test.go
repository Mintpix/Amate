package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestIsNativeContextMissing(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"other-409", &HTTPError{Status: http.StatusConflict, Body: "session is still live"}, false},
		{"normal-409", &HTTPError{Status: http.StatusConflict, Body: "conversation cannot be resumed: native agent context is missing: pi native context for this conversation was not found"}, true},
		{"empty-messages", &HTTPError{Status: http.StatusConflict, Body: "conversation cannot be resumed: native agent context is missing: pi session \"s-1\" has no messages"}, true},
		{"not-http", errors.New("native agent context is missing"), false},
	}
	for _, tc := range cases {
		if got := IsNativeContextMissing(tc.err); got != tc.want {
			t.Fatalf("%s: IsNativeContextMissing=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestClientRESTAndAuth(t *testing.T) {
	const tok = "lan-secret"
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer "+tok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/healthz":
			json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "amated"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions":
			json.NewEncoder(w).Encode(protocol.SessionsResponse{
				Sessions: []protocol.SessionInfo{{ID: "s-1", Name: "pi @ repo", Agent: protocol.AgentPi, Status: protocol.StatusIdle}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(protocol.SessionInfo{ID: "s-2", Name: "new", Agent: protocol.AgentAgy, Status: protocol.StatusIdle})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/briefs":
			json.NewEncoder(w).Encode(protocol.Brief{ID: "b-1", Title: "Plan"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/briefs/b-1":
			json.NewEncoder(w).Encode(protocol.Brief{ID: "b-1", Title: "Plan", Goal: "Ship"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s-1/diff":
			json.NewEncoder(w).Encode(protocol.WorkspaceDiff{Cwd: "/repo", Branch: "main", IsRepo: true, Clean: false,
				Files: []protocol.DiffFile{{Path: "main.go", Status: "modified", Added: 3, Removed: 1}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/needs-you":
			json.NewEncoder(w).Encode(protocol.NeedsYouResponse{
				Items: []protocol.NeedsYouItem{{SessionID: "s-1", SessionName: "pi @ repo", Agent: protocol.AgentPi, Status: protocol.StatusNeedsYou}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/approvals/ap-1":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s-1/snapshot":
			json.NewEncoder(w).Encode(protocol.SnapshotResponse{SessionID: "s-1", Snapshot: "agy ready>"})
		default:
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		}
	}))
	defer ts.Close()

	// Reject without token.
	unauth := New(ts.URL, "")
	if _, err := unauth.Health(context.Background()); err == nil {
		t.Fatal("expected unauthorized error")
	}

	// Bare host:port normalization.
	bare := strings.TrimPrefix(ts.URL, "http://")
	c := New(bare, tok)
	ctx := context.Background()

	h, err := c.Health(ctx)
	if err != nil || h["status"] != "ok" {
		t.Fatalf("health: %v %+v", err, h)
	}
	sessions, err := c.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].ID != "s-1" {
		t.Fatalf("list sessions: %v %+v", err, sessions)
	}
	created, err := c.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentAgy})
	if err != nil || created.ID != "s-2" {
		t.Fatalf("create session: %v %+v", err, created)
	}
	b, err := c.SaveBrief(ctx, protocol.SaveBriefRequest{Title: "Plan"})
	if err != nil || b.ID != "b-1" {
		t.Fatalf("save brief: %v %+v", err, b)
	}
	gotB, err := c.GetBrief(ctx, "b-1")
	if err != nil || gotB.Goal != "Ship" {
		t.Fatalf("get brief: %v %+v", err, gotB)
	}
	diff, err := c.Diff(ctx, "s-1")
	if err != nil || len(diff.Files) != 1 || diff.Files[0].Added != 3 {
		t.Fatalf("diff: %v %+v", err, diff)
	}
	ny, err := c.NeedsYou(ctx)
	if err != nil || len(ny) != 1 {
		t.Fatalf("needs-you: %v %+v", err, ny)
	}
	if err := c.ResolveApproval(ctx, "ap-1", protocol.ResolveApprovalRequest{Allow: true}); err != nil {
		t.Fatalf("resolve approval: %v", err)
	}
	snap, err := c.Snapshot(ctx, "s-1")
	if err != nil || snap != "agy ready>" {
		t.Fatalf("snapshot: %v %q", err, snap)
	}
}

func TestClientStreamEvents(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/s-9/stream" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("after_seq") != "2" {
			t.Errorf("after_seq = %q, want 2", r.URL.Query().Get("after_seq"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		fmt.Fprint(w, ": ping\n\n")
		ev3, _ := json.Marshal(protocol.Event{Seq: 3, SessionID: "s-9", Type: protocol.EventTextDelta, Delta: "hi "})
		ev4, _ := json.Marshal(protocol.Event{Seq: 4, SessionID: "s-9", Type: protocol.EventTextDone, Text: "hi there"})
		fmt.Fprintf(w, "id: 3\nevent: text.delta\ndata: %s\n\n", ev3)
		fmt.Fprintf(w, "id: 4\nevent: text.done\ndata: %s\n\n", ev4)
		if fl != nil {
			fl.Flush()
		}
	}))
	defer ts.Close()

	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var got []protocol.Event
	lastSeq, err := c.StreamEvents(ctx, "s-9", 2, func(ev protocol.Event) {
		got = append(got, ev)
	})
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if lastSeq != 4 || len(got) != 2 {
		t.Fatalf("lastSeq=%d len=%d", lastSeq, len(got))
	}
	if got[0].Delta != "hi " || got[1].Text != "hi there" {
		t.Fatalf("events: %+v", got)
	}
}

// sseServer writes `frames` to a /stream endpoint after checking the
// optional auth token and after_seq.
func sseServer(t *testing.T, token, wantAfter string, frames string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if wantAfter != "" && r.URL.Query().Get("after_seq") != wantAfter {
			t.Errorf("after_seq = %q, want %q", r.URL.Query().Get("after_seq"), wantAfter)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, frames)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}))
}

// A replayed seq already consumed must not be delivered twice and must
// not regress the returned cursor.
func TestStreamDedupesReplayedSeq(t *testing.T) {
	ev3, _ := json.Marshal(protocol.Event{Seq: 3, SessionID: "s", Type: protocol.EventTextDelta, Delta: "a"})
	ev4, _ := json.Marshal(protocol.Event{Seq: 4, SessionID: "s", Type: protocol.EventTextDelta, Delta: "b"})
	var frames string
	frames += fmt.Sprintf("id: 3\nevent: text.delta\ndata: %s\n\n", ev3)
	frames += fmt.Sprintf("id: 4\nevent: text.delta\ndata: %s\n\n", ev4)
	frames += fmt.Sprintf("id: 3\nevent: text.delta\ndata: %s\n\n", ev3) // replay

	ts := sseServer(t, "", "0", frames)
	defer ts.Close()
	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var got []protocol.Event
	lastSeq, err := c.StreamEvents(ctx, "s", 0, func(ev protocol.Event) { got = append(got, ev) })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(got) != 2 || lastSeq != 4 {
		t.Fatalf("got %d events, lastSeq %d (replay leaked or cursor regressed)", len(got), lastSeq)
	}
}

// A malformed data record aborts the stream with an error instead of
// silently hiding a gap.
func TestStreamMalformedRecordAborts(t *testing.T) {
	frames := "id: 1\ndata: {\"seq\":1,\"session_id\":\"s\",\"type\":\"text.delta\",\"delta\":\"ok\"}\n\n" +
		"id: 2\ndata: {this is not json}\n\n"
	ts := sseServer(t, "", "", frames)
	defer ts.Close()
	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var got []protocol.Event
	_, err := c.StreamEvents(ctx, "s", 0, func(ev protocol.Event) { got = append(got, ev) })
	if err == nil {
		t.Fatal("expected malformed-record error")
	}
	if len(got) != 1 {
		t.Fatalf("got %d events before error, want 1", len(got))
	}
}

// An oversized data frame (runaway peer) aborts rather than
// accumulating unbounded memory.
func TestStreamOversizedEventAborts(t *testing.T) {
	big := strings.Repeat("x", maxEventBytes+16)
	frames := "id: 1\ndata: " + big + "\n\n"
	ts := sseServer(t, "", "", frames)
	defer ts.Close()
	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.StreamEvents(ctx, "s", 0, nil); err == nil {
		t.Fatal("expected oversized-event error")
	}
}

// A record split by EOF is NOT delivered — the next connect
// replays it from the cursor instead.
func TestStreamTruncatedTailNotDelivered(t *testing.T) {
	frames := "id: 1\ndata: {\"seq\":1,\"session_id\":\"s\",\"type\":\"text.delta\",\"delta\":\"ok\"}\n\n" +
		"id: 2\ndata: {\"seq\":2,\"session_id\":\"s\",\"type\":\"text.delta\",\"delta\":\"lost" // no newline
	ts := sseServer(t, "", "", frames)
	defer ts.Close()
	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var got []protocol.Event
	last, err := c.StreamEvents(ctx, "s", 0, func(ev protocol.Event) { got = append(got, ev) })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(got) != 1 || last != 1 {
		t.Fatalf("got %d events last=%d — truncated tail must not deliver", len(got), last)
	}
}

// A legitimate record larger than the 64 KiB reader buffer is
// accumulated in chunks and delivered whole.
func TestStreamLargeRecord(t *testing.T) {
	big := strings.Repeat("y", 200*1024) // 200 KiB > 64 KiB buffer
	ev, _ := json.Marshal(protocol.Event{Seq: 1, SessionID: "s", Type: protocol.EventTextDelta, Delta: big})
	frames := fmt.Sprintf("id: 1\ndata: %s\n\n", ev)
	ts := sseServer(t, "", "", frames)
	defer ts.Close()
	c := New(ts.URL, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var got []protocol.Event
	if _, err := c.StreamEvents(ctx, "s", 0, func(ev protocol.Event) { got = append(got, ev) }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(got) != 1 || got[0].Delta != big {
		t.Fatalf("large record mangled: %d events", len(got))
	}
}

// The stream sends the bearer token and a cancel cleanly ends the
// loop with context.Canceled and the cursor so far.
func TestStreamCancelAndAuth(t *testing.T) {
	ev1, _ := json.Marshal(protocol.Event{Seq: 1, SessionID: "s", Type: protocol.EventTextDelta, Delta: "x"})
	frames := fmt.Sprintf("id: 1\nevent: text.delta\ndata: %s\n\n: ping\n\n", ev1)
	// Keeps the connection open until the client cancels.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sekret" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, frames)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer ts.Close()
	c := New(ts.URL, "sekret")
	ctx, cancel := context.WithCancel(context.Background())

	gotEv := make(chan struct{}, 1)
	type streamResult struct {
		last int64
		err  error
	}
	done := make(chan streamResult, 1)
	var got []protocol.Event
	go func() {
		last, err := c.StreamEvents(ctx, "s", 0, func(ev protocol.Event) {
			got = append(got, ev)
			select {
			case gotEv <- struct{}{}:
			default:
			}
		})
		done <- streamResult{last, err}
	}()
	// Cancel once the first event actually arrived — no timing guess.
	// Every exit path cancels so no request is left dangling.
	defer cancel()
	select {
	case <-gotEv:
	case <-time.After(5 * time.Second):
		t.Fatal("first event never arrived")
	}
	cancel()
	select {
	case r := <-done:
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("cancel: %v", r.err)
		}
		if r.last != 1 {
			t.Fatalf("cursor %d, want 1 (delivered seq)", r.last)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not stop on cancel")
	}
	if len(got) != 1 {
		t.Fatalf("got %d events", len(got))
	}

	// Wrong token → 401 surfaces as an error.
	bad := New(ts.URL, "wrong")
	if _, err := bad.StreamEvents(context.Background(), "s", 0, nil); err == nil {
		t.Fatal("expected 401 error")
	}
}
