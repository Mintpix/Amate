//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

// m4Server wires stub pi runtimes, the fake agy PTY helper, and the
// fake shell hub so HTTP tests exercise the full daemon stack.
func m4Server(t *testing.T, token string) (*httptest.Server, *Manager) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		DaemonURL: "http://daemon.test",
		Token:     token,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &stubRuntime{sink: sink}
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			return NewAgyAdapter(sid, fakeAgyConfig(t, protocol.ApprovalAuto), sink)
		},
	})
	hub := mgr.Terminals()
	hub.Shell = os.Args[0]
	hub.ShellArgs = []string{"-test.run", "TestHelperTerminalShell"}
	hub.ExtraEnv = []string{"GO_AMATE_FAKE_SHELL=1"}
	srv := NewServer(mgr, token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		mgr.Close(context.Background())
	})
	return ts, mgr
}

func postJSON(t *testing.T, url, token string, body any, out any) int {
	t.Helper()
	resp, raw := post(t, url, token, body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s: %v (%s)", url, err, raw)
		}
	}
	return resp.StatusCode
}

func createM4Session(t *testing.T, ts *httptest.Server, token string, agent protocol.AgentKind, cwd string) protocol.SessionInfo {
	t.Helper()
	if agent == protocol.AgentAgy {
		requireAgyPTY(t)
	}
	var info protocol.SessionInfo
	code := postJSON(t, ts.URL+"/api/v1/sessions", token, protocol.CreateSessionRequest{
		Agent: agent, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
	}, &info)
	if code != http.StatusCreated {
		t.Fatalf("create session: %d", code)
	}
	return info
}

func openSSE(t *testing.T, url, bearer string) *http.Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("GET %s: %d, want 200", url, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		resp.Body.Close()
		t.Fatalf("GET %s content-type %q", url, ct)
	}
	return resp
}

// readTerminalFrames decodes SSE terminal chunks until stop returns
// true, EOF, or timeout. The caller closes resp.Body (also registered
// in t.Cleanup by openSSE) so a failure never leaves a reader blocked
// in httptest.Server.Close.
func readTerminalFrames(resp *http.Response, stop func(protocol.TerminalChunk, int) bool, timeout time.Duration) ([]protocol.TerminalChunk, error) {
	type frame struct {
		c   protocol.TerminalChunk
		err error
	}
	ch := make(chan frame, 64)
	stopCh := make(chan struct{})
	defer close(stopCh)
	send := func(f frame) bool {
		select {
		case ch <- f:
			return true
		case <-stopCh:
			return false
		}
	}
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			var c protocol.TerminalChunk
			if err := json.Unmarshal([]byte(payload), &c); err != nil {
				_ = send(frame{err: err})
				return
			}
			if !send(frame{c: c}) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			_ = send(frame{err: err})
		}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var out []protocol.TerminalChunk
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				return out, nil
			}
			if f.err != nil {
				return out, f.err
			}
			out = append(out, f.c)
			if stop != nil && stop(f.c, len(out)) {
				return out, nil
			}
		case <-timer.C:
			return out, fmt.Errorf("timeout after %v (%d frames)", timeout, len(out))
		}
	}
}

// readTerminalSSE consumes SSE frames from resp until decoded terminal
// output contains want (or timeout). The caller closes resp.Body.
func readTerminalSSE(t *testing.T, resp *http.Response, want string, timeout time.Duration) (string, int64) {
	t.Helper()
	type frame struct {
		chunk protocol.TerminalChunk
		err   error
	}
	ch := make(chan frame, 256)
	stopCh := make(chan struct{})
	defer close(stopCh)
	send := func(f frame) bool {
		select {
		case ch <- f:
			return true
		case <-stopCh:
			return false
		}
	}
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			var c protocol.TerminalChunk
			if err := json.Unmarshal([]byte(payload), &c); err != nil {
				_ = send(frame{err: err})
				return
			}
			if !send(frame{chunk: c}) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			_ = send(frame{err: err})
		}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var sb strings.Builder
	var last int64
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				t.Fatalf("stream ended before %q; got %q", want, sb.String())
			}
			if f.err != nil {
				t.Fatalf("bad chunk frame: %v", f.err)
			}
			if f.chunk.Seq != 0 {
				if last != 0 && f.chunk.Seq != last+1 {
					t.Fatalf("non-contiguous chunk seq: %d after %d", f.chunk.Seq, last)
				}
				last = f.chunk.Seq
			}
			if !f.chunk.Closed {
				b, err := base64.StdEncoding.DecodeString(f.chunk.Data)
				if err != nil {
					t.Fatalf("chunk base64: %v", err)
				}
				sb.Write(b)
			}
			if strings.Contains(sb.String(), want) {
				return sb.String(), last
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; got %q", want, sb.String())
		}
	}
}

func TestServerGitEndpoints(t *testing.T) {
	ts, _ := m4Server(t, "")
	dir := initRepo(t)
	info := createM4Session(t, ts, "", protocol.AgentPi, dir)
	base := ts.URL + "/api/v1/sessions/" + info.ID

	// untracked + modified
	writeFile(t, filepath.Join(dir, "f.txt"), "one\ntwo\n")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\nmod\n")

	var st protocol.GitStatus
	if code := getJSON(t, base+"/git/status", "", &st); code != http.StatusOK {
		t.Fatalf("status code %d", code)
	}
	if !st.IsRepo || st.Branch != "main" || st.Clean || len(st.Untracked) != 1 ||
		st.Untracked[0].Path != "f.txt" || st.Untracked[0].Added != 2 ||
		len(st.Unstaged) != 1 || st.Unstaged[0].Path != "a.txt" {
		t.Fatalf("status: %+v", st)
	}

	// stage f.txt → staged diff filtered to f.txt
	if code := postJSON(t, base+"/git/stage", "", protocol.GitPathsRequest{Paths: []string{"f.txt"}}, nil); code != http.StatusOK {
		t.Fatalf("stage code %d", code)
	}
	var staged protocol.WorkspaceDiff
	if code := getJSON(t, base+"/diff?staged=true&path=f.txt", "", &staged); code != http.StatusOK {
		t.Fatalf("staged diff code %d", code)
	}
	if len(staged.Files) != 1 || staged.Files[0].Path != "f.txt" || staged.Files[0].Status != "added" ||
		staged.Files[0].Added != 2 || !strings.Contains(staged.Files[0].Patch, "+two") {
		t.Fatalf("staged diff: %+v", staged.Files)
	}
	// staged=false explicitly selects the scoped unstaged diff, while no
	// parameters keeps the legacy combined diff.
	var unstagedOnly protocol.WorkspaceDiff
	if code := getJSON(t, base+"/diff?staged=false", "", &unstagedOnly); code != http.StatusOK {
		t.Fatalf("unstaged diff code %d", code)
	}
	if !unstagedOnly.IsRepo || len(unstagedOnly.Files) != 1 || unstagedOnly.Files[0].Path != "a.txt" {
		t.Fatalf("unstaged scoped diff: %+v", unstagedOnly.Files)
	}
	var combined protocol.WorkspaceDiff
	if code := getJSON(t, base+"/diff", "", &combined); code != http.StatusOK {
		t.Fatalf("legacy diff code %d", code)
	}
	if len(combined.Files) != 2 {
		t.Fatalf("legacy combined diff: %+v", combined.Files)
	}

	// unstage → untracked again
	if code := postJSON(t, base+"/git/unstage", "", protocol.GitPathsRequest{Paths: []string{"f.txt"}}, nil); code != http.StatusOK {
		t.Fatalf("unstage code %d", code)
	}
	st = protocol.GitStatus{}
	if code := getJSON(t, base+"/git/status", "", &st); code != http.StatusOK || len(st.Staged) != 0 {
		t.Fatalf("after unstage: %d %+v", code, st)
	}

	// discard untracked file (all=true refused) and tracked modification
	if code := postJSON(t, base+"/git/discard", "", protocol.GitPathsRequest{All: true}, nil); code != http.StatusBadRequest {
		t.Fatalf("discard all code %d, want 400", code)
	}
	if code := postJSON(t, base+"/git/discard", "", protocol.GitPathsRequest{Paths: []string{"f.txt"}}, nil); code != http.StatusOK {
		t.Fatalf("discard code %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); !os.IsNotExist(err) {
		t.Fatalf("discarded untracked file remains: %v", err)
	}
	if code := postJSON(t, base+"/git/discard", "", protocol.GitPathsRequest{Paths: []string{"a.txt"}}, nil); code != http.StatusOK {
		t.Fatalf("discard tracked code %d", code)
	}

	// stage all → commit → log
	writeFile(t, filepath.Join(dir, "c.txt"), "see\n")
	if code := postJSON(t, base+"/git/stage", "", protocol.GitPathsRequest{All: true}, nil); code != http.StatusOK {
		t.Fatalf("stage all code %d", code)
	}
	var commit protocol.GitCommitResult
	if code := postJSON(t, base+"/git/commit", "", protocol.GitCommitRequest{Message: "m4 commit"}, &commit); code != http.StatusOK {
		t.Fatalf("commit code %d", code)
	}
	if commit.Hash == "" || commit.ShortHash == "" || commit.Summary != "m4 commit" {
		t.Fatalf("commit result: %+v", commit)
	}
	var log protocol.GitLogResponse
	if code := getJSON(t, base+"/git/log?limit=5", "", &log); code != http.StatusOK {
		t.Fatalf("log code %d", code)
	}
	if !log.IsRepo || len(log.Commits) != 2 || log.Commits[0].Subject != "m4 commit" ||
		log.Commits[0].Author != "t" || log.Commits[0].Date.IsZero() {
		t.Fatalf("log: %+v", log)
	}
	if code := getJSON(t, base+"/git/log?limit=x", "", nil); code != http.StatusBadRequest {
		t.Fatalf("bad limit code %d", code)
	}

	// Path escapes and bad bodies are refused without side effects.
	if code := postJSON(t, base+"/git/stage", "", protocol.GitPathsRequest{Paths: []string{"../x"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("escape stage code %d", code)
	}
	if code := postJSON(t, base+"/git/unstage", "", protocol.GitPathsRequest{Paths: []string{".git/config"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("git path unstage code %d", code)
	}
	if code := postJSON(t, base+"/git/commit", "", protocol.GitCommitRequest{Message: "  "}, nil); code != http.StatusBadRequest {
		t.Fatalf("blank commit code %d", code)
	}
	if code := getJSON(t, base+"/diff?staged=maybe", "", nil); code != http.StatusBadRequest {
		t.Fatalf("bad staged flag code %d", code)
	}
	// Unknown session → 404 on every git route.
	if code := getJSON(t, ts.URL+"/api/v1/sessions/missing/git/status", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown session status code %d", code)
	}
	if code := postJSON(t, ts.URL+"/api/v1/sessions/missing/git/stage", "", protocol.GitPathsRequest{All: true}, nil); code != http.StatusNotFound {
		t.Fatalf("unknown session stage code %d", code)
	}
}

func TestServerFilesEndpoints(t *testing.T) {
	ts, _ := m4Server(t, "")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "hello.txt"), "a\nb\n")
	writeFile(t, filepath.Join(root, "bin.dat"), string([]byte{0x00, 0x01, 0xff}))
	writeFile(t, filepath.Join(root, "sub/deep.txt"), "deep")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	info := createM4Session(t, ts, "", protocol.AgentPi, root)
	base := ts.URL + "/api/v1/sessions/" + info.ID

	var tree protocol.FileTreeResponse
	if code := getJSON(t, base+"/files/tree", "", &tree); code != http.StatusOK {
		t.Fatalf("tree code %d", code)
	}
	if tree.Cwd != root || len(tree.Entries) != 3 {
		t.Fatalf("tree: %+v", tree)
	}
	if tree.Entries[0].Name != "sub" || !tree.Entries[0].IsDir || tree.Entries[0].Path != "sub" {
		t.Fatalf("first entry: %+v", tree.Entries[0])
	}
	var sub protocol.FileTreeResponse
	if code := getJSON(t, base+"/files/tree?path=sub", "", &sub); code != http.StatusOK {
		t.Fatalf("nested tree code %d", code)
	}
	if sub.Path != "sub" || len(sub.Entries) != 1 || sub.Entries[0].Path != "sub/deep.txt" {
		t.Fatalf("nested tree: %+v", sub.Entries)
	}

	var txt protocol.FileReadResponse
	if code := getJSON(t, base+"/files/read?path=hello.txt", "", &txt); code != http.StatusOK {
		t.Fatalf("read code %d", code)
	}
	if txt.Binary || txt.Truncated || txt.Content != "a\nb\n" || txt.LineCount != 2 || txt.Path != "hello.txt" {
		t.Fatalf("read: %+v", txt)
	}
	var bin protocol.FileReadResponse
	if code := getJSON(t, base+"/files/read?path=bin.dat", "", &bin); code != http.StatusOK || !bin.Binary || bin.Content != "" {
		t.Fatalf("binary read: %d %+v", code, bin)
	}
	// Escapes, missing, directory, missing query.
	cases := []struct {
		query string
		code  int
	}{
		{"", http.StatusBadRequest},
		{"?path=leak.txt", http.StatusBadRequest},
		{"?path=../x", http.StatusBadRequest},
		{"?path=nope.txt", http.StatusNotFound},
		{"?path=sub", http.StatusBadRequest},
	}
	for _, c := range cases {
		if code := getJSON(t, base+"/files/read"+c.query, "", nil); code != c.code {
			t.Errorf("read %q: %d, want %d", c.query, code, c.code)
		}
	}
	if code := getJSON(t, base+"/files/tree?path=../", "", nil); code != http.StatusBadRequest {
		t.Errorf("escape tree code %d", code)
	}
	if code := getJSON(t, ts.URL+"/api/v1/sessions/missing/files/tree", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown session tree code %d", code)
	}
}

func TestServerRejectsPiTerminalForSession(t *testing.T) {
	ts, mgr := m4Server(t, "")
	cwd := t.TempDir()
	info := createM4Session(t, ts, "", protocol.AgentPi, cwd)
	request := protocol.CreateTerminalRequest{
		SessionID: info.ID,
		Kind:      protocol.TerminalKindPi,
		Cwd:       cwd,
	}
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "", request, nil); code != http.StatusConflict {
		t.Fatalf("session-bound Pi terminal HTTP status = %d, want %d", code, http.StatusConflict)
	}
	if _, err := mgr.Terminals().Create(context.Background(), request, cwd); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("session-bound Pi terminal create error = %v, want ErrUnsupported", err)
	}
}

func TestServerTerminalEndpoints(t *testing.T) {
	ts, _ := m4Server(t, "")
	root := t.TempDir()
	info := createM4Session(t, ts, "", protocol.AgentPi, root)

	// Create linked to the session: cwd defaults to the session's.
	var term protocol.TerminalInfo
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "", protocol.CreateTerminalRequest{
		SessionID: info.ID, Cols: 100, Rows: 30,
	}, &term); code != http.StatusCreated {
		t.Fatalf("create terminal code %d", code)
	}
	if term.ID == "" || term.SessionID != info.ID || term.Cwd != root ||
		term.Cols != 100 || term.Rows != 30 || !term.Alive {
		t.Fatalf("terminal info: %+v", term)
	}
	tbase := ts.URL + "/api/v1/terminals/" + term.ID

	// List includes it.
	var list protocol.TerminalsResponse
	if code := getJSON(t, ts.URL+"/api/v1/terminals", "", &list); code != http.StatusOK ||
		len(list.Terminals) != 1 || list.Terminals[0].ID != term.ID {
		t.Fatalf("list: %d %+v", code, list)
	}

	// Stream emits SSE chunks with contiguous seq; banner arrives.
	resp := openSSE(t, tbase+"/stream?after_seq=0", "")
	_, last := readTerminalSSE(t, resp, "shell ready", 10*time.Second)
	resp.Body.Close()

	// Input (UTF-8 Text) echoes; a fresh stream resumes after the cursor.
	if code := postJSON(t, tbase+"/input", "", protocol.TerminalInputRequest{Text: "hello\r"}, nil); code != http.StatusOK {
		t.Fatalf("input code %d", code)
	}
	resp = openSSE(t, tbase+"/stream?after_seq="+itoa(last), "")
	text, last := readTerminalSSE(t, resp, "echo: hello", 10*time.Second)
	resp.Body.Close()
	if strings.Contains(text, "shell ready") {
		t.Fatalf("after_seq replay repeated old output: %q", text)
	}

	// Base64 Data input also works.
	if code := postJSON(t, tbase+"/input", "", protocol.TerminalInputRequest{
		Data: base64.StdEncoding.EncodeToString([]byte("world\r")),
	}, nil); code != http.StatusOK {
		t.Fatalf("data input code %d", code)
	}
	resp = openSSE(t, tbase+"/stream?after_seq="+itoa(last), "")
	_, _ = readTerminalSSE(t, resp, "echo: world", 10*time.Second)
	resp.Body.Close()

	// Invalid input and resize errors.
	if code := postJSON(t, tbase+"/input", "", protocol.TerminalInputRequest{}, nil); code != http.StatusBadRequest {
		t.Fatalf("empty input code %d", code)
	}
	if code := postJSON(t, tbase+"/input", "", protocol.TerminalInputRequest{Data: "!!!"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad base64 code %d", code)
	}
	if code := postJSON(t, tbase+"/resize", "", protocol.TerminalResizeRequest{Cols: 90, Rows: 35}, nil); code != http.StatusOK {
		t.Fatalf("resize code %d", code)
	}
	list = protocol.TerminalsResponse{}
	if code := getJSON(t, ts.URL+"/api/v1/terminals", "", &list); code != http.StatusOK ||
		list.Terminals[0].Cols != 90 || list.Terminals[0].Rows != 35 {
		t.Fatalf("resized list: %+v", list.Terminals)
	}
	if code := postJSON(t, tbase+"/resize", "", protocol.TerminalResizeRequest{Cols: 2, Rows: 2}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad resize code %d", code)
	}
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "", protocol.CreateTerminalRequest{SessionID: "missing"}, nil); code != http.StatusNotFound {
		t.Fatalf("create unknown session code %d", code)
	}
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "", protocol.CreateTerminalRequest{Cwd: filepath.Join(root, "nope")}, nil); code != http.StatusBadRequest {
		t.Fatalf("create bad cwd code %d", code)
	}

	// Delete → 204, then everything 404s.
	delReq, _ := http.NewRequest(http.MethodDelete, tbase, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete code %d", delResp.StatusCode)
	}
	if code := postJSON(t, tbase+"/input", "", protocol.TerminalInputRequest{Text: "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("input after delete code %d", code)
	}
	if code := getJSON(t, tbase+"/stream", "", nil); code != http.StatusNotFound {
		t.Fatalf("stream after delete code %d", code)
	}
	delResp2, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp2.Body.Close()
	if delResp2.StatusCode != http.StatusNotFound {
		t.Fatalf("second delete code %d", delResp2.StatusCode)
	}
}

// Burst terminal output then exit: SSE delivers every chunk before the
// single final Closed chunk, and reconnecting with after_seq resumes
// without duplicates or gaps.
func TestServerTerminalSSEBurstFinalAndReconnect(t *testing.T) {
	ts, mgr := m4Server(t, "")
	mgr.Terminals().ExtraEnv = append(mgr.Terminals().ExtraEnv, "GO_AMATE_FAKE_MODE=burst")
	root := t.TempDir()
	var term protocol.TerminalInfo
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "", protocol.CreateTerminalRequest{Cwd: root}, &term); code != http.StatusCreated {
		t.Fatalf("create burst terminal code %d", code)
	}
	tbase := ts.URL + "/api/v1/terminals/" + term.ID

	// First connection: read only the first data frame then disconnect.
	resp := openSSE(t, tbase+"/stream?after_seq=0", "")
	first, err := readTerminalFrames(resp, func(c protocol.TerminalChunk, n int) bool {
		return n >= 1
	}, 10*time.Second)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("first SSE: %v", err)
	}
	if len(first) == 0 || first[0].Closed {
		t.Fatalf("first frame unexpected: %+v", first)
	}
	cursor := first[len(first)-1].Seq
	var text strings.Builder
	for _, c := range first {
		b, _ := base64.StdEncoding.DecodeString(c.Data)
		text.Write(b)
	}

	// Reconnect: replays only seq > cursor and ends with Closed after
	// the final burst output.
	resp2 := openSSE(t, tbase+"/stream?after_seq="+itoa(cursor), "")
	rest, err := readTerminalFrames(resp2, func(c protocol.TerminalChunk, n int) bool {
		return c.Closed
	}, 10*time.Second)
	resp2.Body.Close()
	if err != nil {
		t.Fatalf("reconnect SSE: %v", err)
	}
	if len(rest) == 0 || !rest[len(rest)-1].Closed {
		t.Fatalf("reconnect did not end with Closed: %+v", rest)
	}
	closedCount := 0
	prev := cursor
	for i, c := range rest {
		if i == 0 && c.Seq != cursor+1 {
			t.Fatalf("first resumed seq = %d, want %d", c.Seq, cursor+1)
		}
		if c.Seq <= prev {
			t.Fatalf("reconnect seq %d <= cursor %d", c.Seq, prev)
		}
		if i > 0 && c.Seq != prev+1 {
			t.Fatalf("reconnect seq gap: %d after %d", c.Seq, prev)
		}
		prev = c.Seq
		if c.Closed {
			closedCount++
			if i != len(rest)-1 {
				t.Fatalf("Closed chunk not last: %+v", rest)
			}
			continue
		}
		b, _ := base64.StdEncoding.DecodeString(c.Data)
		text.Write(b)
	}
	if closedCount != 1 {
		t.Fatalf("Closed chunk count = %d", closedCount)
	}
	got := text.String()
	if !strings.Contains(got, "burst-start") || !strings.Contains(got, "burst-end") ||
		!strings.Contains(got, "burst-line-399") {
		t.Fatalf("burst SSE text missing final output (len %d)", len(got))
	}
}

// servePTYStream exits promptly when writing to the client fails.
type failResponseWriter struct{ hdr http.Header }

func (w *failResponseWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = http.Header{}
	}
	return w.hdr
}
func (w *failResponseWriter) WriteHeader(int) {}
func (w *failResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}
func (w *failResponseWriter) Flush() {}

func TestServePTYStreamWriteError(t *testing.T) {
	stream := newPTYStream(1024)
	stream.Append([]byte("hello"))
	req := httptest.NewRequest("GET", "/api/v1/terminals/t-1/stream?after_seq=0", nil)
	srv := &Server{}
	done := make(chan struct{})
	go func() {
		srv.servePTYStream(&failResponseWriter{}, req, stream)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("servePTYStream did not exit on write error")
	}
}

// flushFailWriter accepts every write but returns an error from
// FlushError starting at failOn (1-based), exercising
// http.ResponseController flush-error checks.
type flushFailWriter struct {
	hdr     http.Header
	mu      sync.Mutex
	flushes int
	failOn  int
	err     error
}

func (w *flushFailWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = http.Header{}
	}
	return w.hdr
}
func (w *flushFailWriter) WriteHeader(int) {}
func (w *flushFailWriter) Write(p []byte) (int, error) {
	return len(p), nil
}
func (w *flushFailWriter) Flush() {}
func (w *flushFailWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushes++
	if w.flushes >= w.failOn {
		return w.err
	}
	return nil
}
func (w *flushFailWriter) flushCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.flushes
}

func waitServeDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("servePTYStream did not exit on %s", what)
	}
}

func TestServePTYStreamFlushErrors(t *testing.T) {
	// First data frame: first FlushError fails after a successful Write.
	t.Run("first frame", func(t *testing.T) {
		stream := newPTYStream(1024)
		stream.Append([]byte("hello"))
		w := &flushFailWriter{failOn: 1, err: errors.New("flush failed")}
		req := httptest.NewRequest("GET", "/api/v1/terminals/t-1/stream?after_seq=0", nil)
		done := make(chan struct{})
		go func() { (&Server{}).servePTYStream(w, req, stream); close(done) }()
		waitServeDone(t, done, "first-frame flush error")
	})

	// Later data frame: first flush succeeds, second data flush fails.
	t.Run("subsequent frame", func(t *testing.T) {
		stream := newPTYStream(1024)
		stream.Append([]byte("one"))
		w := &flushFailWriter{failOn: 2, err: errors.New("flush failed")}
		req := httptest.NewRequest("GET", "/api/v1/terminals/t-1/stream?after_seq=0", nil)
		done := make(chan struct{})
		go func() { (&Server{}).servePTYStream(w, req, stream); close(done) }()
		deadline := time.Now().Add(2 * time.Second)
		for w.flushCount() < 1 {
			if time.Now().After(deadline) {
				t.Fatal("first frame was not flushed")
			}
			time.Sleep(5 * time.Millisecond)
		}
		stream.Append([]byte("two"))
		waitServeDone(t, done, "subsequent-frame flush error")
		if w.flushCount() < 2 {
			t.Fatalf("flushes = %d, want >= 2", w.flushCount())
		}
	})

	// Ping: first frame flush succeeds, keepalive ping flush fails.
	t.Run("ping", func(t *testing.T) {
		old := ptyStreamPingInterval
		ptyStreamPingInterval = 10 * time.Millisecond
		t.Cleanup(func() { ptyStreamPingInterval = old })
		stream := newPTYStream(1024)
		stream.Append([]byte("hello"))
		w := &flushFailWriter{failOn: 2, err: errors.New("ping flush failed")}
		req := httptest.NewRequest("GET", "/api/v1/terminals/t-1/stream?after_seq=0", nil)
		done := make(chan struct{})
		go func() { (&Server{}).servePTYStream(w, req, stream); close(done) }()
		waitServeDone(t, done, "ping flush error")
		if w.flushCount() < 2 {
			t.Fatalf("flushes = %d, want >= 2", w.flushCount())
		}
	})
}

// Query-token auth is restricted to GET SSE stream routes with strict
// single-segment non-dot IDs; every other M4 route requires bearer.
func TestServerAuthQueryTokenBoundaries(t *testing.T) {
	ts, _ := m4Server(t, "tok123")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x\n")
	info := createM4Session(t, ts, "tok123", protocol.AgentPi, root)

	// Standalone terminal stream accepts ?token=.
	var term protocol.TerminalInfo
	if code := postJSON(t, ts.URL+"/api/v1/terminals", "tok123",
		protocol.CreateTerminalRequest{Cwd: root}, &term); code != http.StatusCreated {
		t.Fatalf("create terminal code %d", code)
	}
	resp := openSSE(t, ts.URL+"/api/v1/terminals/"+term.ID+"/stream?after_seq=0&token=tok123", "")
	readTerminalSSE(t, resp, "shell ready", 10*time.Second)
	resp.Body.Close()

	// Wrong method on a stream path with query token is rejected.
	if code := postJSON(t, ts.URL+"/api/v1/sessions/"+info.ID+"/stream?token=tok123", "", map[string]any{}, nil); code != http.StatusUnauthorized {
		t.Errorf("POST session stream with query token: %d, want 401", code)
	}
	if code := postJSON(t, ts.URL+"/api/v1/terminals/"+term.ID+"/stream?token=tok123", "", map[string]any{}, nil); code != http.StatusUnauthorized {
		t.Errorf("POST terminal stream with query token: %d, want 401", code)
	}

	// Reads/writes outside the three SSE routes reject query tokens.
	base := ts.URL + "/api/v1/sessions/" + info.ID
	tbase := ts.URL + "/api/v1/terminals/" + term.ID
	getPaths := []string{
		ts.URL + "/api/v1/terminals",
		base + "/git/status",
		base + "/git/log",
		base + "/files/tree",
		base + "/files/read?path=a.txt",
	}
	for _, p := range getPaths {
		sep := "?"
		if strings.Contains(p, "?") {
			sep = "&"
		}
		if code := getJSON(t, p+sep+"token=tok123", "", nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s with query token: %d, want 401", p, code)
		}
	}
	postPaths := []struct {
		url  string
		body any
	}{
		{ts.URL + "/api/v1/terminals?token=tok123", protocol.CreateTerminalRequest{Cwd: root}},
		{tbase + "/input?token=tok123", protocol.TerminalInputRequest{Text: "x"}},
		{tbase + "/resize?token=tok123", protocol.TerminalResizeRequest{Cols: 90, Rows: 30}},
		{base + "/git/stage?token=tok123", protocol.GitPathsRequest{Paths: []string{"a.txt"}}},
		{base + "/git/unstage?token=tok123", protocol.GitPathsRequest{Paths: []string{"a.txt"}}},
		{base + "/git/discard?token=tok123", protocol.GitPathsRequest{Paths: []string{"a.txt"}}},
		{base + "/git/commit?token=tok123", protocol.GitCommitRequest{Message: "m"}},
		{base + "/pty/input?token=tok123", protocol.TerminalInputRequest{Text: "x"}},
		{base + "/pty/resize?token=tok123", protocol.TerminalResizeRequest{Cols: 90, Rows: 30}},
	}
	for _, pc := range postPaths {
		if code := postJSON(t, pc.url, "", pc.body, nil); code != http.StatusUnauthorized {
			t.Errorf("POST %s with query token: %d, want 401", pc.url, code)
		}
	}
	// DELETE terminal with query token rejected.
	delReq, _ := http.NewRequest(http.MethodDelete, tbase+"?token=tok123", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("DELETE terminal with query token: %d, want 401", delResp.StatusCode)
	}

	// Strict path checks: dot segments, empty/extra segments, encoded
	// slashes and wrong shapes are never stream-token paths.
	malformed := []string{
		"/api/v1/terminals/./stream?token=tok123",
		"/api/v1/terminals/../stream?token=tok123",
		"/api/v1/terminals/%2e%2e/stream?token=tok123",
		"/api/v1/terminals//stream?token=tok123",
		"/api/v1/terminals/" + term.ID + "/stream/?token=tok123",
		"/api/v1/terminals/t%2F1/stream?token=tok123",
		"/api/v1/sessions/./pty/stream?token=tok123",
		"/api/v1/sessions/../pty/stream?token=tok123",
		"/api/v1/sessions/x/pty/stream/extra?token=tok123",
		"/api/v1/sessions//stream?token=tok123",
	}
	for _, p := range malformed {
		req, err := http.NewRequest(http.MethodGet, ts.URL+p, nil)
		if err != nil {
			t.Fatalf("bad test url %q: %v", p, err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s with query token: %d, want 401", p, resp.StatusCode)
		}
	}
}

// itoa avoids importing strconv just for the test query strings.
func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestServerSessionPTYEndpoints(t *testing.T) {
	ts, _ := m4Server(t, "tok123")
	agy := createM4Session(t, ts, "tok123", protocol.AgentAgy, t.TempDir())
	base := ts.URL + "/api/v1/sessions/" + agy.ID

	// ?token= is allowed on the PTY stream route (SSE clients cannot
	// set headers) but NOT on input/resize.
	resp := openSSE(t, base+"/pty/stream?after_seq=0&token=tok123", "")
	text, last := readTerminalSSE(t, resp, "agy ready", 15*time.Second)
	resp.Body.Close()
	if !strings.Contains(text, "agy ready") {
		t.Fatalf("pty stream banner %q", text)
	}

	// Input requires the bearer header (query token refused).
	if code := postJSON(t, base+"/pty/input?token=tok123", "", protocol.TerminalInputRequest{Text: "x"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("pty input query token code %d, want 401", code)
	}
	if code := postJSON(t, base+"/pty/input", "tok123", protocol.TerminalInputRequest{Text: "hello\r"}, nil); code != http.StatusOK {
		t.Fatalf("pty input code %d", code)
	}
	resp2 := openSSE(t, base+"/pty/stream?after_seq="+itoa(last), "tok123")
	text2, _ := readTerminalSSE(t, resp2, "echo: hello", 15*time.Second)
	resp2.Body.Close()
	if strings.Contains(text2, "agy ready") {
		t.Fatalf("after_seq replay repeated agy banner: %q", text2)
	}

	if code := postJSON(t, base+"/pty/resize", "tok123", protocol.TerminalResizeRequest{Cols: 90, Rows: 30}, nil); code != http.StatusOK {
		t.Fatalf("pty resize code %d", code)
	}
	if code := postJSON(t, base+"/pty/resize", "tok123", protocol.TerminalResizeRequest{Cols: 0, Rows: 0}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad pty resize code %d", code)
	}
	if code := postJSON(t, base+"/pty/input", "tok123", protocol.TerminalInputRequest{}, nil); code != http.StatusBadRequest {
		t.Fatalf("empty pty input code %d", code)
	}

	// pi has no PTY → 400; unknown session → 404.
	pi := createM4Session(t, ts, "tok123", protocol.AgentPi, t.TempDir())
	pbase := ts.URL + "/api/v1/sessions/" + pi.ID
	if code := postJSON(t, pbase+"/pty/input", "tok123", protocol.TerminalInputRequest{Text: "x"}, nil); code != http.StatusBadRequest {
		t.Fatalf("pi pty input code %d, want 400", code)
	}
	if code := postJSON(t, pbase+"/pty/resize", "tok123", protocol.TerminalResizeRequest{Cols: 80, Rows: 24}, nil); code != http.StatusBadRequest {
		t.Fatalf("pi pty resize code %d, want 400", code)
	}
	if code := getJSON(t, pbase+"/pty/stream", "tok123", nil); code != http.StatusBadRequest {
		t.Fatalf("pi pty stream code %d, want 400", code)
	}
	if code := postJSON(t, ts.URL+"/api/v1/sessions/missing/pty/input", "tok123", protocol.TerminalInputRequest{Text: "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("missing pty input code %d, want 404", code)
	}

	// Malformed stream-token paths are still rejected.
	for _, p := range []string{
		"/api/v1/terminals/stream",
		"/api/v1/sessions/stream",
		"/api/v1/sessions/x/pty/stream/extra",
		"/api/v1/terminals/a/b/stream",
		"/api/v1/terminals/t-1/token", // non-route with ?token=
	} {
		if code := getJSON(t, ts.URL+p+"?token=tok123", "", nil); code != http.StatusUnauthorized {
			t.Errorf("path %q with ?token=: %d, want 401", p, code)
		}
	}
}
