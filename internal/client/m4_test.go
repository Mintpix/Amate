package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

type m4Rec struct {
	mu     sync.Mutex
	method string
	path   string
	query  string
	auth   string
	body   json.RawMessage
}

func (r *m4Rec) capture(req *http.Request) {
	raw := json.RawMessage{}
	if req.Body != nil {
		var v json.RawMessage
		if json.NewDecoder(req.Body).Decode(&v) == nil {
			raw = v
		}
	}
	r.mu.Lock()
	r.method, r.path, r.query = req.Method, req.URL.Path, req.URL.RawQuery
	r.auth = req.Header.Get("Authorization")
	r.body = raw
	r.mu.Unlock()
}

func TestClientM4REST(t *testing.T) {
	rec := &m4Rec{}
	branch := "main"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.capture(r)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/sessions/s-1/git/status":
			json.NewEncoder(w).Encode(protocol.GitStatus{
				Cwd: "/repo", Branch: branch, IsRepo: true,
				Untracked: []protocol.GitFileEntry{{Path: "u.txt", Status: "untracked"}},
			})
		case r.URL.Path == "/api/v1/sessions/s-1/diff":
			json.NewEncoder(w).Encode(protocol.WorkspaceDiff{
				Cwd: "/repo", IsRepo: true, Files: []protocol.DiffFile{{Path: "f.go", Status: "modified"}},
			})
		case strings.HasPrefix(r.URL.Path, "/api/v1/sessions/s-1/git/stage"),
			strings.HasPrefix(r.URL.Path, "/api/v1/sessions/s-1/git/unstage"),
			strings.HasPrefix(r.URL.Path, "/api/v1/sessions/s-1/git/discard"):
			w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/v1/sessions/s-1/git/commit":
			json.NewEncoder(w).Encode(protocol.GitCommitResult{Hash: "abc123", ShortHash: "abc", Summary: "msg"})
		case r.URL.Path == "/api/v1/sessions/s-1/git/log":
			json.NewEncoder(w).Encode(protocol.GitLogResponse{
				Cwd: "/repo", Branch: "main", IsRepo: true,
				Commits: []protocol.GitLogEntry{{Hash: "abc123", ShortHash: "abc", Subject: "msg",
					Author: "t", Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Refs: []string{"HEAD -> main"}}},
			})
		case r.URL.Path == "/api/v1/sessions/s-1/files/tree":
			json.NewEncoder(w).Encode(protocol.FileTreeResponse{
				Cwd: "/repo", Path: "sub",
				Entries: []protocol.FileEntry{{Name: "a.go", Path: "sub/a.go"}},
			})
		case r.URL.Path == "/api/v1/sessions/s-1/files/read":
			json.NewEncoder(w).Encode(protocol.FileReadResponse{
				Path: "a.go", Content: "hi\n", Size: 3, LineCount: 1,
			})
		case r.URL.Path == "/api/v1/terminals" && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(protocol.TerminalsResponse{Terminals: []protocol.TerminalInfo{
				{ID: "t-1", Cwd: "/repo", Cols: 100, Rows: 30, Alive: true},
			}})
		case r.URL.Path == "/api/v1/terminals" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(protocol.TerminalInfo{ID: "t-2", SessionID: "s-1", Alive: true})
		case r.URL.Path == "/api/v1/terminals/t-1" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/terminals/t-1/input":
			w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/v1/terminals/t-1/resize":
			w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/v1/sessions/s-1/pty/input":
			w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/v1/sessions/s-1/pty/resize":
			w.Write([]byte(`{"ok":true}`))
		default:
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := New(ts.URL, "tok")
	ctx := context.Background()

	// Git status.
	st, err := c.GitStatus(ctx, "s-1")
	if err != nil || !st.IsRepo || st.Branch != "main" || len(st.Untracked) != 1 || st.Untracked[0].Path != "u.txt" {
		t.Fatalf("GitStatus: %+v (%v)", st, err)
	}
	if rec.method != http.MethodGet || rec.query != "" || rec.auth != "Bearer tok" {
		t.Fatalf("GitStatus request: %+v", rec)
	}

	// DiffScoped encodes staged and path.
	d, err := c.DiffScoped(ctx, "s-1", true, "sub/f.go")
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "f.go" {
		t.Fatalf("DiffScoped: %+v (%v)", d, err)
	}
	if rec.query != "path=sub%2Ff.go&staged=true" {
		t.Fatalf("DiffScoped query %q", rec.query)
	}
	if _, err := c.DiffScoped(ctx, "s-1", false, ""); err != nil || rec.query != "staged=false" {
		t.Fatalf("plain diff err=%v query=%q", err, rec.query)
	}
	if _, err := c.DiffScoped(ctx, "s-1", false, "sub/f.go"); err != nil || rec.query != "path=sub%2Ff.go&staged=false" {
		t.Fatalf("unstaged diff err=%v query=%q", err, rec.query)
	}

	// Stage / unstage / discard forward the body.
	if err := c.GitStage(ctx, "s-1", protocol.GitPathsRequest{Paths: []string{"a.txt"}, All: false}); err != nil {
		t.Fatal(err)
	}
	var gp protocol.GitPathsRequest
	json.Unmarshal(rec.body, &gp)
	if rec.path != "/api/v1/sessions/s-1/git/stage" || len(gp.Paths) != 1 || gp.Paths[0] != "a.txt" {
		t.Fatalf("stage req: %+v body=%s", rec, rec.body)
	}
	if err := c.GitUnstage(ctx, "s-1", protocol.GitPathsRequest{All: true}); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(rec.body, &gp)
	if rec.path != "/api/v1/sessions/s-1/git/unstage" || !gp.All {
		t.Fatalf("unstage req: %+v body=%s", rec, rec.body)
	}
	if err := c.GitDiscard(ctx, "s-1", protocol.GitPathsRequest{Paths: []string{"u.txt"}}); err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/sessions/s-1/git/discard" {
		t.Fatalf("discard path %q", rec.path)
	}

	// Commit + log.
	res, err := c.GitCommit(ctx, "s-1", "msg")
	if err != nil || res.Hash != "abc123" || res.ShortHash != "abc" {
		t.Fatalf("GitCommit: %+v (%v)", res, err)
	}
	var cr protocol.GitCommitRequest
	json.Unmarshal(rec.body, &cr)
	if cr.Message != "msg" {
		t.Fatalf("commit body %s", rec.body)
	}
	log, err := c.GitLog(ctx, "s-1", 5)
	if err != nil || len(log.Commits) != 1 || log.Commits[0].Subject != "msg" || rec.query != "limit=5" {
		t.Fatalf("GitLog: %+v (%v) query=%q", log, err, rec.query)
	}
	if _, err := c.GitLog(ctx, "s-1", 0); err != nil || rec.query != "" {
		t.Fatalf("GitLog default query=%q err=%v", rec.query, err)
	}

	// Files.
	tree, err := c.FileTree(ctx, "s-1", "sub")
	if err != nil || len(tree.Entries) != 1 || rec.query != "path=sub" {
		t.Fatalf("FileTree: %+v (%v) q=%q", tree, err, rec.query)
	}
	if _, err := c.FileTree(ctx, "s-1", ""); err != nil || rec.query != "" {
		t.Fatalf("FileTree root q=%q err=%v", rec.query, err)
	}
	rf, err := c.ReadFile(ctx, "s-1", "dir/a b.go")
	if err != nil || rf.Content != "hi\n" || rf.LineCount != 1 || rec.query != "path=dir%2Fa+b.go" {
		t.Fatalf("ReadFile: %+v (%v) q=%q", rf, err, rec.query)
	}

	// Terminals.
	terms, err := c.ListTerminals(ctx)
	if err != nil || len(terms) != 1 || terms[0].ID != "t-1" {
		t.Fatalf("ListTerminals: %+v (%v)", terms, err)
	}
	created, err := c.CreateTerminal(ctx, protocol.CreateTerminalRequest{SessionID: "s-1", Cols: 100, Rows: 30})
	if err != nil || created.ID != "t-2" || rec.method != http.MethodPost {
		t.Fatalf("CreateTerminal: %+v (%v)", created, err)
	}
	if err := c.TerminalInput(ctx, "t-1", protocol.TerminalInputRequest{Text: "hi\r"}); err != nil {
		t.Fatal(err)
	}
	var ti protocol.TerminalInputRequest
	json.Unmarshal(rec.body, &ti)
	if rec.path != "/api/v1/terminals/t-1/input" || ti.Text != "hi\r" {
		t.Fatalf("input req: %+v body=%s", rec, rec.body)
	}
	if err := c.TerminalResize(ctx, "t-1", 90, 35); err != nil {
		t.Fatal(err)
	}
	var rs protocol.TerminalResizeRequest
	json.Unmarshal(rec.body, &rs)
	if rec.path != "/api/v1/terminals/t-1/resize" || rs.Cols != 90 || rs.Rows != 35 {
		t.Fatalf("resize req: %+v body=%s", rec, rec.body)
	}
	if err := c.DeleteTerminal(ctx, "t-1"); err != nil || rec.method != http.MethodDelete {
		t.Fatalf("DeleteTerminal err=%v method=%s", err, rec.method)
	}

	// Session PTY input/resize.
	if err := c.SessionPTYInput(ctx, "s-1", protocol.TerminalInputRequest{Text: "y"}); err != nil || rec.path != "/api/v1/sessions/s-1/pty/input" {
		t.Fatalf("SessionPTYInput err=%v path=%q", err, rec.path)
	}
	if err := c.SessionPTYResize(ctx, "s-1", 120, 40); err != nil || rec.path != "/api/v1/sessions/s-1/pty/resize" {
		t.Fatalf("SessionPTYResize err=%v path=%q", err, rec.path)
	}
}

// terminal SSE frames: cursor dedupe, id fallback, event name ignored.
func TestClientStreamTerminal(t *testing.T) {
	var gotSeq string
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSeq = r.URL.Query().Get("after_seq")
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/v1/terminals/t-1/stream" {
			http.Error(w, "bad path", 404)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": ping\n\n")
		// seq 5 at/below cursor → deduped
		fmt.Fprintf(w, "id: 5\nevent: chunk\ndata: %s\n\n", chunkJSON(t, 5, "old", false))
		// seq 6 with no inline seq, id line supplies it
		fmt.Fprintf(w, "id: 6\nevent: chunk\ndata: %s\n\n", mustJSON(t, map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("hello "))}))
		// seq 7 inline; then closed chunk seq 8
		fmt.Fprintf(w, "event: chunk\ndata: %s\n\n", chunkJSON(t, 7, "world", false))
		fmt.Fprintf(w, "id: 8\ndata: %s\n\n", chunkJSON(t, 8, "", true))
	}))
	defer ts.Close()
	c := New(ts.URL, "tok")

	var chunks []protocol.TerminalChunk
	var text strings.Builder
	last, err := c.StreamTerminal(context.Background(), "t-1", 5, func(ch protocol.TerminalChunk) {
		chunks = append(chunks, ch)
		if !ch.Closed {
			b, _ := base64.StdEncoding.DecodeString(ch.Data)
			text.Write(b)
		}
	})
	if err != nil {
		t.Fatalf("StreamTerminal: %v", err)
	}
	if gotSeq != "5" || gotAuth != "Bearer tok" {
		t.Fatalf("query=%q auth=%q", gotSeq, gotAuth)
	}
	if last != 8 {
		t.Fatalf("last seq %d, want 8", last)
	}
	if len(chunks) != 3 || chunks[0].Seq != 6 || chunks[1].Seq != 7 || chunks[1].Data != base64.StdEncoding.EncodeToString([]byte("world")) ||
		!chunks[2].Closed {
		t.Fatalf("chunks: %+v", chunks)
	}
	if text.String() != "hello world" {
		t.Fatalf("text %q", text.String())
	}
}

func chunkJSON(t *testing.T, seq int64, text string, closed bool) string {
	t.Helper()
	c := protocol.TerminalChunk{Seq: seq, Closed: closed}
	if text != "" {
		c.Data = base64.StdEncoding.EncodeToString([]byte(text))
	}
	return mustJSON(t, c)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Session PTY stream decodes chunks + closed marker; malformed chunks
// abort without advancing the cursor; truncated tails aren't delivered.
func TestClientStreamSessionPTYAndErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/s-1/pty/stream" {
			http.Error(w, "bad path", 404)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Query().Get("after_seq") {
		case "0":
			fmt.Fprintf(w, "data: %s\n\n", chunkJSON(t, 1, "agy ", false))
			fmt.Fprintf(w, "data: %s\n\n", chunkJSON(t, 2, "ready", false))
			fmt.Fprintf(w, "data: %s\n\n", chunkJSON(t, 3, "", true))
		case "10": // malformed record
			fmt.Fprint(w, "data: {not json\n\n")
			fmt.Fprintf(w, "data: %s\n\n", chunkJSON(t, 11, "after", false))
		case "20": // unterminated tail (no blank line) then EOF
			fmt.Fprintf(w, "data: %s\n", chunkJSON(t, 21, "tail", false))
		}
	}))
	defer ts.Close()
	c := New(ts.URL, "")

	// Happy path: chunks 1..3 including the closed marker.
	var text strings.Builder
	var closed bool
	last, err := c.StreamSessionPTY(context.Background(), "s-1", 0, func(ch protocol.TerminalChunk) {
		if ch.Closed {
			closed = true
			return
		}
		b, _ := base64.StdEncoding.DecodeString(ch.Data)
		text.Write(b)
	})
	if err != nil || last != 3 || text.String() != "agy ready" || !closed {
		t.Fatalf("pty stream: last=%d text=%q closed=%v err=%v", last, text.String(), closed, err)
	}

	// Malformed chunk aborts and returns the cursor unchanged (10).
	last, err = c.StreamSessionPTY(context.Background(), "s-1", 10, func(protocol.TerminalChunk) {
		t.Error("chunk delivered after malformed record")
	})
	if err == nil || last != 10 {
		t.Fatalf("malformed: last=%d err=%v", last, err)
	}

	// Truncated tail is not delivered; cursor stays at 20.
	last, err = c.StreamSessionPTY(context.Background(), "s-1", 20, func(protocol.TerminalChunk) {
		t.Error("unterminated chunk delivered")
	})
	if last != 20 || err != nil {
		t.Fatalf("truncated: last=%d err=%v", last, err)
	}
}
