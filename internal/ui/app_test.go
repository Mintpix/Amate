package ui

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// --- deterministic mock backend ------------------------------------

type mockBackend struct {
	mu         sync.Mutex
	sessions   []protocol.SessionInfo
	events     map[string][]protocol.Event
	needsYou   []protocol.NeedsYouItem
	briefs     map[string]protocol.Brief
	diff       protocol.WorkspaceDiff
	snapshot   string
	snapGate   chan struct{}
	snapCalled chan struct{}

	prompts   []string
	aborts    []string
	keys      []string
	resolved  []resolvedDec
	healthErr error

	eventsAfter        []int64
	streamAfter        []int64
	streamErr          error
	sseErr             error
	eventsBlock        chan struct{}
	eventsDone         chan<- struct{}
	eventsCtx          context.Context
	eventsIgnoreCancel bool
	staleEvents        map[string][]protocol.Event
	staleSent          map[string]bool
	streamCtxs         []context.Context
	eventsCalls        int
	streamOnly         map[string][]protocol.Event
	diffGate           *paneGate

	gitStatus      protocol.GitStatus
	gitLog         protocol.GitLogResponse
	fileTrees      map[string]protocol.FileTreeResponse
	fileReads      map[string]protocol.FileReadResponse
	termChunks     map[string][]protocol.TerminalChunk
	ptyChunks      map[string][]protocol.TerminalChunk
	termInputs     map[string][]protocol.TerminalInputRequest
	ptyInputs      map[string][]protocol.TerminalInputRequest
	termResizes    map[string][][2]int
	streamPTYCalls atomic.Int32
	gitRequests    []protocol.GitPathsRequest
	gitOps         []gitOp
	gitDiffs       []gitDiffCall
	gitCommits     []string
	gitGate        chan struct{}
	resizeGate     chan struct{}
	nextTerm       int
}

type gitOp struct {
	op    string
	sid   string
	paths []string
	all   bool
}

type gitDiffCall struct {
	sid    string
	staged bool
	path   string
}

type paneGate struct {
	entered   chan struct{}
	release   chan struct{}
	done      chan struct{}
	once      atomic.Int32
	staleDiff protocol.WorkspaceDiff
}

type resolvedDec struct {
	id  string
	dec protocol.ResolveApprovalRequest
}

func newMock() *mockBackend {
	return &mockBackend{
		events:      map[string][]protocol.Event{},
		briefs:      map[string]protocol.Brief{},
		fileTrees:   map[string]protocol.FileTreeResponse{},
		fileReads:   map[string]protocol.FileReadResponse{},
		termChunks:  map[string][]protocol.TerminalChunk{},
		ptyChunks:   map[string][]protocol.TerminalChunk{},
		termInputs:  map[string][]protocol.TerminalInputRequest{},
		ptyInputs:   map[string][]protocol.TerminalInputRequest{},
		termResizes: map[string][][2]int{},
		staleSent:   map[string]bool{},
		diff: protocol.WorkspaceDiff{Cwd: "/repo", Branch: "main", IsRepo: true,
			Files: []protocol.DiffFile{{Path: "main.go", Status: "modified", Added: 3, Removed: 1, Patch: "@@ patch"}}},
		snapshot: "agy ready> ",
	}
}

func (m *mockBackend) Health(ctx context.Context) (map[string]any, error) {
	if m.healthErr != nil {
		return nil, m.healthErr
	}
	return map[string]any{"status": "ok"}, nil
}
func (m *mockBackend) ListSessions(ctx context.Context) ([]protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]protocol.SessionInfo(nil), m.sessions...), nil
}
func (m *mockBackend) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := protocol.SessionInfo{ID: fmt.Sprintf("s-%d", len(m.sessions)+1), Agent: req.Agent, Status: protocol.StatusIdle}
	m.sessions = append(m.sessions, info)
	return info, nil
}
func (m *mockBackend) DeleteSession(ctx context.Context, id string) error { return nil }
func (m *mockBackend) Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error) {
	m.mu.Lock()
	m.eventsAfter = append(m.eventsAfter, afterSeq)
	m.eventsCtx = ctx
	m.eventsCalls++
	block := m.eventsBlock
	m.eventsBlock = nil
	done := m.eventsDone
	// Only the call issued before staleness began sees the stale
	// payload; the flag is consumed at dispatch, not at return, so a
	// newer replay never receives it.
	var stale []protocol.Event
	if extras := m.staleEvents[id]; len(extras) > 0 && !m.staleSent[id] {
		m.staleSent[id] = true
		stale = extras
	}
	m.mu.Unlock()
	defer func() {
		if done != nil {
			select {
			case done <- struct{}{}:
			default:
			}
		}
	}()
	if block != nil {
		if m.eventsIgnoreCancel {
			<-block
		} else {
			select {
			case <-block:
			case <-ctx.Done():
				return protocol.EventsResponse{}, ctx.Err()
			}
		}
	}
	m.mu.Lock()
	src := append([]protocol.Event(nil), m.events[id]...)
	src = append(src, stale...)
	m.mu.Unlock()
	var out []protocol.Event
	for _, e := range src {
		if e.Seq > afterSeq {
			out = append(out, e)
		}
	}
	return protocol.EventsResponse{Events: out}, nil
}
func (m *mockBackend) StreamEvents(ctx context.Context, id string, afterSeq int64, onEvent func(protocol.Event)) (int64, error) {
	m.mu.Lock()
	m.streamAfter = append(m.streamAfter, afterSeq)
	m.streamCtxs = append(m.streamCtxs, ctx)
	if m.sseErr != nil {
		err := m.sseErr
		m.mu.Unlock()
		return afterSeq, err
	}
	m.mu.Unlock()
	last := afterSeq
	src := m.events[id]
	if s2, ok := m.streamOnly[id]; ok {
		src = s2
	}
	for _, e := range src {
		if e.Seq > afterSeq {
			onEvent(e)
			last = e.Seq
		}
	}
	if m.streamErr != nil {
		return last, m.streamErr
	}
	<-ctx.Done()
	return last, ctx.Err()
}
func (m *mockBackend) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prompts = append(m.prompts, id+":"+message)
	return nil
}
func (m *mockBackend) Abort(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aborts = append(m.aborts, id)
	return nil
}
func (m *mockBackend) SendKeys(ctx context.Context, id, keys string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys = append(m.keys, id+":"+keys)
	return nil
}
func (m *mockBackend) Snapshot(ctx context.Context, id string) (string, error) {
	m.mu.Lock()
	called := m.snapCalled
	gate := m.snapGate
	m.mu.Unlock()
	if called != nil {
		select {
		case <-called:
		default:
			close(called)
		}
	}
	if gate != nil {
		<-gate
	}
	return m.snapshot, nil
}
func (m *mockBackend) Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error) {
	if g := m.diffGate; g != nil && g.once.Add(1) == 1 {
		close(g.entered)
		<-g.release
		if g.done != nil {
			close(g.done)
		}
		return g.staleDiff, nil
	}
	return m.diff, nil
}
func (m *mockBackend) ResolveApproval(ctx context.Context, requestID string, req protocol.ResolveApprovalRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolved = append(m.resolved, resolvedDec{id: requestID, dec: req})
	return nil
}
func (m *mockBackend) NeedsYou(ctx context.Context) ([]protocol.NeedsYouItem, error) {
	return m.needsYou, nil
}
func (m *mockBackend) GetBrief(ctx context.Context, id string) (protocol.Brief, error) {
	return m.briefs[id], nil
}
func (m *mockBackend) ListBriefs(ctx context.Context) ([]protocol.Brief, error) {
	return nil, nil
}
func (m *mockBackend) GitStatus(ctx context.Context, sessionID string) (protocol.GitStatus, error) {
	return m.gitStatus, nil
}
func (m *mockBackend) DiffScoped(ctx context.Context, sessionID string, staged bool, path string) (protocol.WorkspaceDiff, error) {
	m.mu.Lock()
	m.gitDiffs = append(m.gitDiffs, gitDiffCall{sid: sessionID, staged: staged, path: path})
	m.mu.Unlock()
	d := m.diff
	p := fmt.Sprintf("@@ %s patch", path)
	if staged {
		p = fmt.Sprintf("@@ staged %s patch", path)
	}
	d.Files = append([]protocol.DiffFile(nil), d.Files...)
	for i := range d.Files {
		d.Files[i].Path = path
		d.Files[i].Patch = p
	}
	return d, nil
}
func (m *mockBackend) GitStage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	m.mu.Lock()
	m.gitRequests = append(m.gitRequests, req)
	m.gitOps = append(m.gitOps, gitOp{op: "stage", sid: sessionID, paths: req.Paths, all: req.All})
	m.mu.Unlock()
	return nil
}
func (m *mockBackend) GitUnstage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	m.mu.Lock()
	m.gitRequests = append(m.gitRequests, req)
	m.gitOps = append(m.gitOps, gitOp{op: "unstage", sid: sessionID, paths: req.Paths, all: req.All})
	m.mu.Unlock()
	return nil
}
func (m *mockBackend) GitDiscard(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	m.mu.Lock()
	m.gitRequests = append(m.gitRequests, req)
	m.gitOps = append(m.gitOps, gitOp{op: "discard", sid: sessionID, paths: req.Paths, all: req.All})
	m.mu.Unlock()
	return nil
}
func (m *mockBackend) GitCommit(ctx context.Context, sessionID, message string) (protocol.GitCommitResult, error) {
	m.mu.Lock()
	gate := m.gitGate
	m.gitCommits = append(m.gitCommits, message)
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return protocol.GitCommitResult{ShortHash: "abc1234", Summary: message}, nil
}
func (m *mockBackend) GitLog(ctx context.Context, sessionID string, limit int) (protocol.GitLogResponse, error) {
	return m.gitLog, nil
}
func (m *mockBackend) FileTree(ctx context.Context, sessionID, path string) (protocol.FileTreeResponse, error) {
	return m.fileTrees[path], nil
}
func (m *mockBackend) ReadFile(ctx context.Context, sessionID, path string) (protocol.FileReadResponse, error) {
	return m.fileReads[path], nil
}
func (m *mockBackend) ListTerminals(ctx context.Context) ([]protocol.TerminalInfo, error) {
	return nil, nil
}
func (m *mockBackend) CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	m.mu.Lock()
	m.nextTerm++
	id := fmt.Sprintf("t-%d", m.nextTerm)
	m.mu.Unlock()
	return protocol.TerminalInfo{ID: id, SessionID: req.SessionID, Alive: true, Cols: 120, Rows: 40}, nil
}
func (m *mockBackend) DeleteTerminal(ctx context.Context, id string) error { return nil }
func (m *mockBackend) StreamTerminal(ctx context.Context, id string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error) {
	m.mu.Lock()
	chunks := append([]protocol.TerminalChunk(nil), m.termChunks[id]...)
	m.mu.Unlock()
	for _, ch := range chunks {
		if ch.Seq > afterSeq {
			onChunk(ch)
			afterSeq = ch.Seq
		}
	}
	<-ctx.Done()
	return afterSeq, ctx.Err()
}
func (m *mockBackend) TerminalInput(ctx context.Context, id string, req protocol.TerminalInputRequest) error {
	m.mu.Lock()
	m.termInputs[id] = append(m.termInputs[id], req)
	m.mu.Unlock()
	return nil
}
func (m *mockBackend) TerminalResize(ctx context.Context, id string, cols, rows int) error {
	m.mu.Lock()
	m.termResizes[id] = append(m.termResizes[id], [2]int{cols, rows})
	gate := m.resizeGate
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return nil
}
func (m *mockBackend) StreamSessionPTY(ctx context.Context, sessionID string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error) {
	m.streamPTYCalls.Add(1)
	m.mu.Lock()
	chunks := append([]protocol.TerminalChunk(nil), m.ptyChunks[sessionID]...)
	m.mu.Unlock()
	for _, ch := range chunks {
		if ch.Seq > afterSeq {
			onChunk(ch)
			afterSeq = ch.Seq
		}
	}
	<-ctx.Done()
	return afterSeq, ctx.Err()
}
func (m *mockBackend) SessionPTYInput(ctx context.Context, sessionID string, req protocol.TerminalInputRequest) error {
	m.mu.Lock()
	m.ptyInputs[sessionID] = append(m.ptyInputs[sessionID], req)
	m.mu.Unlock()
	return nil
}
func (m *mockBackend) SessionPTYResize(ctx context.Context, sessionID string, cols, rows int) error {
	m.mu.Lock()
	m.termResizes[sessionID] = append(m.termResizes[sessionID], [2]int{cols, rows})
	m.mu.Unlock()
	return nil
}

func (m *mockBackend) ptyInputsSnapshot(id string) []protocol.TerminalInputRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]protocol.TerminalInputRequest(nil), m.ptyInputs[id]...)
}

// --- helpers --------------------------------------------------------

// trackTester closes each Tester at test cleanup, once per tester.
var testers sync.Map

func trackTester(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if _, loaded := testers.LoadOrStore(tt, struct{}{}); loaded {
		return
	}
	t.Cleanup(func() {
		tt.Close()
		testers.Delete(tt)
	})
}

// newTester builds a Tester and registers its Close at creation, so
// no leak can slip past a helper-only test.
func newTester(t *testing.T, view func(), w, h float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(view, w, h)
	trackTester(t, tt)
	return tt
}

func find(t *testing.T, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	trackTester(t, tt)
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("Find(%q) found nothing, texts %q", s, tt.Texts())
	}
	return r
}

func focus(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	trackTester(t, tt)
	if err := tt.Focus(label); err != nil {
		t.Fatalf("Focus(%q): %v (texts %q)", label, err, tt.Texts())
	}
}

func click(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	trackTester(t, tt)
	if err := tt.Click(s); err != nil {
		t.Fatalf("Click(%q): %v (texts %q)", s, err, tt.Texts())
	}
}

func seedApp(t *testing.T) (*App, *mockBackend) {
	t.Helper()
	m := newMock()
	m.sessions = []protocol.SessionInfo{
		{ID: "s-1", Name: "pi @ repo", Agent: protocol.AgentPi, Status: protocol.StatusIdle},
		{ID: "s-2", Name: "agy @ work", Agent: protocol.AgentAgy, Status: protocol.StatusRunning, Branch: "feat/x", BriefID: "b-1"},
	}
	m.needsYou = []protocol.NeedsYouItem{{SessionID: "s-2", SessionName: "agy @ work", Agent: protocol.AgentAgy, Status: protocol.StatusNeedsYou, Reason: "tool approval"}}
	m.briefs["b-1"] = protocol.Brief{ID: "b-1", Title: "M2 plan", Goal: "ship", PlanMarkdown: "## Plan\n- do it", AcceptanceCriteria: []string{"a", "b"}}
	m.events["s-1"] = []protocol.Event{
		{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "hello pi"},
		{Seq: 2, SessionID: "s-1", Type: protocol.EventTextDone, Text: "**hi** back"},
	}
	m.events["s-2"] = []protocol.Event{
		{Seq: 1, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "run tests"},
		{Seq: 2, SessionID: "s-2", Type: protocol.EventThinkingDone, Thinking: "thinking…"},
		{Seq: 3, SessionID: "s-2", Type: protocol.EventToolStart, ToolCallID: "c1", ToolName: "read", ToolArgs: []byte(`{"p":"/x"}`), Raw: []byte(`{"raw":1}`)},
		{Seq: 4, SessionID: "s-2", Type: protocol.EventToolEnd, ToolCallID: "c1", ToolName: "read", ToolResult: `{"ok":true}`},
	}
	m.gitStatus = protocol.GitStatus{
		Cwd: "/repo", Branch: "main", IsRepo: true, Ahead: 1, Behind: 2,
		Staged:    []protocol.GitFileEntry{{Path: "staged.go", Status: "M", Added: 2, Removed: 1}},
		Unstaged:  []protocol.GitFileEntry{{Path: "dirty.go", Status: "M", Added: 4, Removed: 0}},
		Untracked: []protocol.GitFileEntry{{Path: "new.go", Status: "??", Added: 3, Removed: 0}},
	}
	m.gitLog = protocol.GitLogResponse{IsRepo: true, Commits: []protocol.GitLogEntry{
		{Hash: "abcdef123456", ShortHash: "abcdef1", Subject: "first commit", Author: "mp", Date: time.Unix(1700000000, 0)},
	}}
	m.fileTrees[""] = protocol.FileTreeResponse{Path: "", Entries: []protocol.FileEntry{
		{Name: "main.go", Path: "main.go", Size: 1234},
		{Name: "internal", Path: "internal", IsDir: true},
		{Name: "blob.bin", Path: "blob.bin", Size: 4096},
		{Name: "big.txt", Path: "big.txt", Size: 99999},
	}}
	m.fileTrees["internal"] = protocol.FileTreeResponse{Path: "internal", Entries: []protocol.FileEntry{
		{Name: "ui.go", Path: "internal/ui.go", Size: 99},
	}}
	m.fileReads["main.go"] = protocol.FileReadResponse{Path: "main.go", Size: 20, LineCount: 2, Content: "package main\n\nfunc main() {}\n"}
	m.fileReads["blob.bin"] = protocol.FileReadResponse{Path: "blob.bin", Size: 4096, Binary: true}
	m.fileReads["big.txt"] = protocol.FileReadResponse{Path: "big.txt", Size: 99999, LineCount: 1, Content: "partial\n", Truncated: true}

	a := NewApp()
	a.SetBackend(m)
	a.started = true
	a.sessions.Set(append([]protocol.SessionInfo(nil), m.sessions...))
	a.needsYou.Set(m.needsYou)
	for _, si := range m.sessions {
		a.threads[si.ID] = NewSessionThread(si)
	}
	a.online.Set(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	return a, m
}

func selectSession(t *testing.T, tt *ui.Tester, a *App, id string) {
	t.Helper()
	trackTester(t, tt)
	if a.activeID.Peek() == id {
		return
	}
	if _, narrow := tt.Find("☰"); narrow {
		if !a.drawerOpen.Peek() {
			click(t, tt, "☰")
		}
		for i := 0; i < 3; i++ {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}
	name := "pi @ repo"
	if id == "s-2" {
		name = "agy @ work"
	}
	click(t, tt, name)
	tt.Frame()
	if _, narrow := tt.Find("☰"); narrow {
		for i := 0; i < 4; i++ {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}
	if a.activeID.Peek() != id {
		t.Fatalf("activeID = %q, want %q (texts %q)", a.activeID.Peek(), id, tt.Texts())
	}
}

// waitDone waits on a load/stream barrier with a deadline so a
// regression cannot hang the suite.
func waitDone(t *testing.T, name string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s barrier never closed", name)
	}
}

func textsHave(tt *ui.Tester, want string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
}

// --- layout and chat ------------------------------------------------

func TestWideLayoutReplayAndSessionClick(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	if !textsHave(tt, "Needs you (1)") {
		t.Fatalf("needs-you badge missing, texts %q", tt.Texts())
	}
	if !textsHave(tt, "Connect to amated") {
		t.Fatalf("empty hint missing, texts %q", tt.Texts())
	}
	selectSession(t, tt, a, "s-1")
	if !textsHave(tt, "hello pi") {
		t.Fatalf("replayed user message missing, texts %q", tt.Texts())
	}
	if !textsHave(tt, "hi") {
		t.Fatalf("replayed assistant markdown missing, texts %q", tt.Texts())
	}
	session := find(t, tt, "pi @ repo")
	chat := find(t, tt, "Message")
	if chat.X <= session.X+session.W {
		t.Fatalf("wide split: chat x=%v not right of sidebar x=%v w=%v", chat.X, session.X, session.W)
	}
}

func TestToolCardAndThinking(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	if !textsHave(tt, "Thinking") || !textsHave(tt, "read") {
		t.Fatalf("thinking/tool card missing, texts %q", tt.Texts())
	}
	click(t, tt, "▸ Thinking")
	if !textsHave(tt, "thinking…") {
		t.Fatalf("thinking body missing after expand, texts %q", tt.Texts())
	}
	click(t, tt, "Show")
	if !textsHave(tt, `{"ok":true}`) {
		t.Fatalf("tool result missing after expand, texts %q", tt.Texts())
	}
}

func TestApprovalAllowAndDeny(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.Pending = []*protocol.ApprovalRequest{
		{ID: "ap-1", SessionID: "s-2", Kind: protocol.ApprovalConfirm, Title: "Run tests?"},
	}
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Run tests?") {
		t.Fatalf("approval missing, texts %q", tt.Texts())
	}
	click(t, tt, "Allow")
	if len(m.resolved) != 1 || m.resolved[0].id != "ap-1" || !m.resolved[0].dec.Allow {
		t.Fatalf("resolved = %+v", m.resolved)
	}
	th.Pending = []*protocol.ApprovalRequest{
		{ID: "ap-2", SessionID: "s-2", Kind: protocol.ApprovalConfirm, Title: "Delete?"},
	}
	a.syncThreadByID("s-2")
	tt.Frame()
	click(t, tt, "Deny")
	if len(m.resolved) != 2 || m.resolved[1].id != "ap-2" || m.resolved[1].dec.Allow {
		t.Fatalf("resolved = %+v", m.resolved)
	}
}

func TestComposerSendAndAbort(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	focus(t, tt, "Message")
	tt.Type("run tests")
	click(t, tt, "Send")
	if len(m.prompts) != 1 || !strings.HasSuffix(m.prompts[0], ":run tests") {
		t.Fatalf("prompts = %+v", m.prompts)
	}
	click(t, tt, "Stop")
	if len(m.aborts) != 1 || m.aborts[0] != "s-2" {
		t.Fatalf("aborts = %+v", m.aborts)
	}
}

func TestNarrowDrawerAndSheet(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 390, 844)
	tt.Frame()
	click(t, tt, "☰")
	tt.Advance(400 * time.Millisecond)
	if !a.drawerOpen.Peek() {
		t.Fatal("drawer did not open")
	}
	selectSession(t, tt, a, "s-1")
	if a.drawerOpen.Peek() {
		t.Fatalf("drawer still open after select")
	}
	for i := 0; i < 4; i++ {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	click(t, tt, "Git")
	tt.Frame()
	if !a.sheetOpen.Peek() || a.sheetPane.Peek() != paneGit {
		t.Fatalf("sheet=%v pane=%v", a.sheetOpen.Peek(), a.sheetPane.Peek())
	}
	if !textsHave(tt, "staged.go") {
		t.Fatalf("sheet Git content missing, texts %q", tt.Texts())
	}
	for i := 0; i < 4; i++ {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	click(t, tt, "Close")
	tt.Frame()
	if a.sheetOpen.Peek() {
		t.Fatal("sheet did not close")
	}
}

func TestResizeAcrossBreakpoint(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	tt.Resize(719, 844)
	tt.Frame()
	if !textsHave(tt, "☰") {
		t.Fatalf("719 DIP should be narrow, texts %q", tt.Texts())
	}
	tt.Resize(720, 844)
	tt.Frame()
	if !textsHave(tt, "Needs you (1)") {
		t.Fatalf("720 DIP should be wide, texts %q", tt.Texts())
	}
	tt.Resize(960, 640)
	tt.Frame()
	if !textsHave(tt, "Needs you (1)") {
		t.Fatalf("wide layout after resize missing sidebar, texts %q", tt.Texts())
	}
}

// --- M4-B terminal --------------------------------------------------

func TestTerminalAgyLivePTYAndSoftKeys(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	m.ptyChunks["s-2"] = []protocol.TerminalChunk{{
		Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("agy ready> ")),
	}}
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-2")
	if ws.Mode.Peek() != 1 || ws.Active.Peek() != termKeySession("s-2") {
		t.Fatalf("mode=%v active=%q", ws.Mode.Peek(), ws.Active.Peek())
	}
	ts := ws.active()
	if ts == nil || !ts.SessionPTY {
		t.Fatalf("active terminal = %+v", ts)
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "agy ready>") })
	click(t, tt, "Ctrl-C")
	var inputs []protocol.TerminalInputRequest
	waitUI(t, tt, func() bool {
		inputs = m.ptyInputsSnapshot("s-2")
		return len(inputs) == 1
	})
	raw, _ := base64.StdEncoding.DecodeString(inputs[0].Data)
	if string(raw) != "\x03" {
		t.Fatalf("pty input = %q", raw)
	}
	click(t, tt, "Chat")
	tt.Frame()
	if ws.Mode.Peek() != 0 || !textsHave(tt, "run tests") {
		t.Fatalf("chat state not preserved, mode=%v texts=%q", ws.Mode.Peek(), tt.Texts())
	}
}

func TestTerminalPiShellTabsAndInput(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-1")
	ts := ws.active()
	if ts == nil || ts.SessionPTY || ts.TerminalID != "t-1" {
		t.Fatalf("active terminal = %+v", ts)
	}
	click(t, tt, "+ Shell")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 2 || ws.Active.Peek() != termKeyTerminal("t-2") {
		t.Fatalf("tabs = %d active=%q", len(ws.Tabs.Peek()), ws.Active.Peek())
	}
	ts = ws.active()
	focus(t, tt, "Type a command, Enter to send")
	tt.Type("ls")
	click(t, tt, "Send")
	if len(m.termInputs["t-2"]) != 1 {
		t.Fatalf("term inputs = %+v", m.termInputs)
	}
	raw, _ := base64.StdEncoding.DecodeString(m.termInputs["t-2"][0].Data)
	if string(raw) != "ls\r" {
		t.Fatalf("term input = %q", raw)
	}
	click(t, tt, "×")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 1 {
		t.Fatalf("tabs after close = %d", len(ws.Tabs.Peek()))
	}
}

// --- M4-B Git and Files ---------------------------------------------

func TestGitInspectorStageDiscardCommitHistory(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	if !textsHave(tt, "staged.go") || !textsHave(tt, "dirty.go") || !textsHave(tt, "new.go") {
		t.Fatalf("git sections missing, texts %q", tt.Texts())
	}
	click(t, tt, "Patch dirty.go worktree")
	tt.Frame()
	tt.Frame()
	if !textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("patch missing, texts %q", tt.Texts())
	}
	click(t, tt, "+ Stage")
	tt.Frame()
	tt.Frame()
	if len(m.gitRequests) != 1 || m.gitRequests[0].Paths[0] != "dirty.go" {
		t.Fatalf("stage requests = %+v", m.gitRequests)
	}
	click(t, tt, "Discard")
	tt.Frame()
	if !textsHave(tt, "Confirm Discard") {
		t.Fatalf("discard confirmation missing, texts %q", tt.Texts())
	}
	click(t, tt, "Confirm Discard")
	tt.Frame()
	if len(m.gitRequests) != 2 || m.gitRequests[1].Paths[0] != "dirty.go" {
		t.Fatalf("discard requests = %+v", m.gitRequests)
	}
	m.mu.Lock()
	ops := append([]gitOp(nil), m.gitOps...)
	m.mu.Unlock()
	if len(ops) != 2 || ops[0].op != "stage" || ops[0].sid != "s-1" || ops[0].paths[0] != "dirty.go" || ops[1].op != "discard" || ops[1].sid != "s-1" || ops[1].paths[0] != "dirty.go" {
		t.Fatalf("git ops = %+v", ops)
	}
	focus(t, tt, "Commit message")
	tt.Type("feat: git ui")
	click(t, tt, "Commit")
	tt.Frame()
	if len(m.gitCommits) != 1 || m.gitCommits[0] != "feat: git ui" {
		t.Fatalf("commits = %+v", m.gitCommits)
	}
	click(t, tt, "History")
	tt.Frame()
	if !textsHave(tt, "first commit") {
		t.Fatalf("history missing, texts %q", tt.Texts())
	}
}

func TestDeleteSessionInvalidatesOnlyActivePaneLoads(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	gitSeq, filesSeq := a.gitSeq, a.filesSeq
	a.deleteSession("s-2")
	tt.Frame()
	if a.activeID.Peek() != "s-1" || a.gitSeq != gitSeq || a.filesSeq != filesSeq {
		t.Fatalf("non-active delete disturbed active session: active=%q gitSeq=%d filesSeq=%d", a.activeID.Peek(), a.gitSeq, a.filesSeq)
	}
	gitSeq, filesSeq = a.gitSeq, a.filesSeq
	a.deleteSession("s-1")
	tt.Frame()
	if a.activeID.Peek() != "" || a.gitSeq == gitSeq || a.filesSeq == filesSeq {
		t.Fatalf("active delete did not invalidate panes: active=%q gitSeq=%d filesSeq=%d", a.activeID.Peek(), a.gitSeq, a.filesSeq)
	}
}

func TestFilesInspectorNavigationAndViewer(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Files")
	tt.Frame()
	if !textsHave(tt, "main.go") || !textsHave(tt, "internal/") {
		t.Fatalf("file tree missing, texts %q", tt.Texts())
	}
	click(t, tt, "main.go")
	tt.Frame()
	if !textsHave(tt, "package main") || !textsHave(tt, "1  package main") {
		t.Fatalf("file viewer missing line numbers, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "blob.bin")
	tt.Frame()
	if !textsHave(tt, "Binary file") {
		t.Fatalf("binary notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "big.txt")
	tt.Frame()
	if !textsHave(tt, "truncated") {
		t.Fatalf("truncation notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "internal/")
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if !textsHave(tt, "ui.go") {
		t.Fatalf("directory navigation missing, texts %q", tt.Texts())
	}
}

func TestStaleSnapshotResultDoesNotOverwriteNewerEvent(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	m.snapGate = make(chan struct{})
	m.snapCalled = make(chan struct{})
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	done := a.openPane(panePTY)
	select {
	case <-m.snapCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("snapshot load never reached the backend")
	}
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 5, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy live> "})
	a.syncThreadByID("s-2")
	close(m.snapGate)
	// The done channel closes after the load queued its result post;
	// Frame then runs it, proving the stale REST result was rejected
	// rather than merely not yet drained.
	waitDone(t, "stale snapshot load", done)
	tt.Frame()
	if !textsHave(tt, "agy live>") {
		t.Fatalf("stale REST snapshot overwrote newer event, texts %q", tt.Texts())
	}
	a.openPane(panePTY) // close the pane, then reopen for a fresh load
	tt.Frame()
	a.openPane(panePTY)
	waitUI(t, tt, func() bool { return textsHave(tt, "agy ready>") })
}

func TestPtySnapshotEventUpdatesVisiblePane(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "PTY")
	tt.Frame()
	if !textsHave(tt, "agy ready>") {
		t.Fatalf("pane snapshot missing, texts %q", tt.Texts())
	}
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 5, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy new> "})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "agy new>") {
		t.Fatalf("new pty.snapshot did not update pane, texts %q", tt.Texts())
	}
	// A pane refresh beats the same event stream position: replaying
	// the older snapshot must not roll back the refreshed pane, and
	// the next real event still wins.
	tv := a.views["s-2"]
	tv.SnapshotSeq = th.SnapshotSeq
	tv.Snapshot.Set("pane fresh")
	th.ApplyEvent(protocol.Event{Seq: 6, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "tick"})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "pane fresh") {
		t.Fatalf("stale snapshot overwrote pane refresh, texts %q", tt.Texts())
	}
	th.ApplyEvent(protocol.Event{Seq: 7, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy newest> "})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "agy newest>") {
		t.Fatalf("latest snapshot lost, texts %q", tt.Texts())
	}
}

func TestTabletAndPhoneTerminalGitFilesParity(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{{"tablet", 960, 640}, {"phone", 390, 844}} {
		t.Run(size.name, func(t *testing.T) {
			a, _ := seedApp(t)
			tt := newTester(t, a.View, size.w, size.h)
			tt.Frame()
			selectSession(t, tt, a, "s-1")
			for _, label := range []string{"Terminal", "Git", "Files"} {
				if _, ok := tt.Find(label); !ok {
					t.Fatalf("%s: %s button missing, texts %q", size.name, label, tt.Texts())
				}
			}
			click(t, tt, "Terminal")
			tt.Frame()
			if a.terminalWorkspace("s-1").Mode.Peek() != 1 {
				t.Fatalf("%s: terminal mode not active", size.name)
			}
			click(t, tt, "Git")
			tt.Frame()
			if !textsHave(tt, "staged.go") {
				t.Fatalf("%s: Git inspector missing, texts %q", size.name, tt.Texts())
			}
			if size.name == "phone" && !a.sheetOpen.Peek() {
				t.Fatalf("phone: Git did not open a sheet")
			}
			if a.sheetOpen.Peek() {
				for i := 0; i < 4; i++ {
					tt.Advance(300 * time.Millisecond)
					tt.Frame()
				}
				click(t, tt, "Close")
				tt.Frame()
				for i := 0; i < 4; i++ {
					tt.Advance(300 * time.Millisecond)
					tt.Frame()
				}
			}
			click(t, tt, "Files")
			tt.Frame()
			if !textsHave(tt, "main.go") {
				t.Fatalf("%s: Files inspector missing, texts %q", size.name, tt.Texts())
			}
		})
	}
}

func TestInspectorsDiffBriefPTY(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Diff")
	tt.Frame()
	if !textsHave(tt, "main.go") || !textsHave(tt, "Workspace diff") {
		t.Fatalf("diff inspector missing, texts %q", tt.Texts())
	}
	click(t, tt, "Brief")
	tt.Frame()
	if !textsHave(tt, "M2 plan") {
		t.Fatalf("brief inspector stale, texts %q", tt.Texts())
	}
	click(t, tt, "PTY")
	tt.Frame()
	if !textsHave(tt, "agy ready>") {
		t.Fatalf("pty inspector missing, texts %q", tt.Texts())
	}
}

func TestApprovalSelectAndInput(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.Pending = []*protocol.ApprovalRequest{{
		ID: "ap-sel", SessionID: "s-2", Kind: protocol.ApprovalSelect,
		Title: "Pick", Options: []string{"alpha", "beta"},
	}}
	a.syncThreadByID("s-2")
	tt.Frame()
	click(t, tt, "beta")
	if len(m.resolved) != 1 || m.resolved[0].dec.Value != "beta" {
		t.Fatalf("select approval = %+v", m.resolved)
	}
	th.Pending = []*protocol.ApprovalRequest{{
		ID: "ap-in", SessionID: "s-2", Kind: protocol.ApprovalInput, Title: "Name?",
	}}
	a.syncThreadByID("s-2")
	tt.Frame()
	focus(t, tt, "Approval answer")
	tt.Type("amate")
	click(t, tt, "Submit")
	if len(m.resolved) != 2 || m.resolved[1].dec.Value != "amate" {
		t.Fatalf("input approval = %+v", m.resolved)
	}
	th.Pending = []*protocol.ApprovalRequest{{
		ID: "ap-ed", SessionID: "s-2", Kind: protocol.ApprovalEditor, Title: "Edit",
	}}
	a.syncThreadByID("s-2")
	tt.Frame()
	focus(t, tt, "Approval answer")
	tt.Type("editor text")
	click(t, tt, "Submit")
	if len(m.resolved) != 3 || m.resolved[2].dec.Value != "editor text" {
		t.Fatalf("editor approval = %+v", m.resolved)
	}
}

func TestComposerDraftPerSession(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	focus(t, tt, "Message")
	tt.Type("draft one")
	selectSession(t, tt, a, "s-2")
	if got := a.composer.Peek(); got != "" {
		t.Fatalf("draft leaked into s-2: %q", got)
	}
	selectSession(t, tt, a, "s-1")
	if got := a.composer.Peek(); got != "draft one" {
		t.Fatalf("draft = %q", got)
	}
}

// --- connect / stream lifecycle ------------------------------------

func TestConnectAgainstRealDaemon(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health", "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sessions":[{"id":"s-1","name":"real","agent":"pi","status":"idle"}]}`))
		case "/api/v1/sessions/s-1/events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"events":[{"seq":1,"session_id":"s-1","type":"user.message","text":"from http"}]}`))
		case "/api/v1/needs-you":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a := NewApp()
	a.SetEndpoint(srv.URL, "tok")
	a.started = true
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	click(t, tt, "Connect")
	tt.Frame()
	if !a.online.Peek() {
		t.Fatalf("not online: connErr=%q sessionsErr=%q", a.connErr.Peek(), a.sessionsErr.Peek())
	}
	a.selectSession("s-1")
	tt.Frame()
	if !textsHave(tt, "from http") {
		t.Fatalf("real REST replay missing, texts %q", tt.Texts())
	}
}

func TestAsyncSSEReconnectCursorAndRefresh(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var afters []int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health", "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sessions":[{"id":"s-1","name":"real","agent":"pi","status":"idle"}]}`))
		case "/api/v1/needs-you":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/api/v1/sessions/s-1/events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"events":[]}`))
		case "/api/v1/sessions/s-1/stream":
			var after int64
			if v := r.URL.Query().Get("after_seq"); v != "" {
				_, _ = fmt.Sscanf(v, "%d", &after)
			}
			mu.Lock()
			afters = append(afters, after)
			mu.Unlock()
			n := calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			if n == 1 {
				_, _ = fmt.Fprintf(w, "id: 2\nevent: user.message\ndata: {\"seq\":2,\"session_id\":\"s-1\",\"type\":\"user.message\",\"text\":\"live one\"}\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	a := NewApp()
	a.SetEndpoint(srv.URL, "tok")
	a.started = true
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(func() {
		a.Close()
		srv.Close()
	})
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	click(t, tt, "Connect")
	waitUI(t, tt, func() bool { return a.online.Peek() })
	a.selectSession("s-1")
	waitUI(t, tt, func() bool { return textsHave(tt, "live one") })
	waitUI(t, tt, func() bool { return calls.Load() >= 2 })
	mu.Lock()
	got := append([]int64(nil), afters...)
	mu.Unlock()
	if len(got) < 2 || got[1] < 2 {
		t.Fatalf("reconnect after_seq = %v, want >=2", got)
	}
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool { return calls.Load() >= 3 })
	mu.Lock()
	got = append([]int64(nil), afters...)
	mu.Unlock()
	if got[len(got)-1] < 2 {
		t.Fatalf("refresh after_seq = %v, want >=2", got)
	}
}

func TestAsyncSSECloseCancelsStream(t *testing.T) {
	streamOpened := make(chan struct{})
	streamClosed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health", "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sessions":[{"id":"s-1","name":"real","agent":"pi","status":"idle"}]}`))
		case "/api/v1/needs-you":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/api/v1/sessions/s-1/events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"events":[]}`))
		case "/api/v1/sessions/s-1/stream":
			close(streamOpened)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
			close(streamClosed)
		default:
			http.NotFound(w, r)
		}
	}))
	a := NewApp()
	a.SetEndpoint(srv.URL, "tok")
	a.started = true
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(func() {
		a.Close()
		srv.Close()
	})
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	click(t, tt, "Connect")
	waitUI(t, tt, func() bool { return a.online.Peek() })
	a.selectSession("s-1")
	waitUI(t, tt, func() bool { return a.stream.cancel != nil })
	select {
	case <-streamOpened:
	case <-time.After(3 * time.Second):
		t.Fatal("stream handler never opened")
	}
	a.Close()
	select {
	case <-streamClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not cancel the SSE handler")
	}
}

func waitUI(t *testing.T, tt *ui.Tester, cond func() bool) {
	t.Helper()
	trackTester(t, tt)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not reached (texts %q)", tt.Texts())
}

func TestInspectorSurvivesChatEvent(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Diff")
	tt.Frame()
	tv := a.threadView("s-1")
	if tv.Diff.Peek() == nil {
		t.Fatal("diff not loaded")
	}
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 99, SessionID: "s-1", Type: protocol.EventTextDelta, Text: "more"})
	a.syncThread(tv)
	tt.Frame()
	if tv.Diff.Peek() == nil {
		t.Fatal("chat event cleared an open diff inspector")
	}
}

func TestAsyncReplaySwitchAndRefresh(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	waitUI(t, tt, func() bool {
		for _, it := range a.threads["s-1"].Items {
			if it.Text == "hello pi" {
				return true
			}
		}
		return false
	})
	selectSession(t, tt, a, "s-2")
	waitUI(t, tt, func() bool { return a.threads["s-2"].LastSeq() >= 4 })
	selectSession(t, tt, a, "s-1")
	waitUI(t, tt, func() bool { return a.threads["s-1"].LastSeq() >= 2 })
	m.mu.Lock()
	m.sessions[0].Name = "renamed pi"
	m.mu.Unlock()
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool { return a.sessions.Peek()[0].Name == "renamed pi" })
}

func TestStaleDiffLoadDoesNotOverwriteNewSession(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	gate := &paneGate{
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
		done:      make(chan struct{}),
		staleDiff: protocol.WorkspaceDiff{Cwd: "/stale"},
	}
	m.diffGate = gate
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Diff")
	select {
	case <-gate.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("diff load did not start")
	}
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Diff")
	waitUI(t, tt, func() bool { return a.threadView("s-2").Diff.Peek() != nil })
	close(gate.release)
	select {
	case <-gate.done:
	case <-time.After(3 * time.Second):
		t.Fatal("stale diff callback did not run")
	}
	tt.Frame()
	got := a.threadView("s-2").Diff.Peek()
	if got == nil || got.Cwd != m.diff.Cwd {
		t.Fatalf("stale diff overwrote new session: %+v", got)
	}
	if old := a.threadView("s-1").Diff.Peek(); old != nil {
		t.Fatalf("stale diff applied to old session: %+v", old)
	}
}

func TestAsyncDelayedReplaySwitchAndRefresh(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	block := make(chan struct{})
	m.mu.Lock()
	m.eventsBlock = block
	m.eventsIgnoreCancel = true
	m.staleEvents = map[string][]protocol.Event{
		"s-1": {
			{Seq: 900, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "stale replay"},
		},
	}
	m.mu.Unlock()
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	done1 := a.stream.replayDone
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.eventsCalls >= 1
	})
	selectSession(t, tt, a, "s-2")
	waitUI(t, tt, func() bool { return a.threads["s-2"].LastSeq() >= 4 })
	selectSession(t, tt, a, "s-1")
	done3 := a.stream.replayDone
	close(block)
	// done1 closes after the stale worker queued its (rejected) post;
	// done3 closes after the fresh replay queued its post. Waiting on
	// both makes the rejection deterministic rather than a race.
	waitDone(t, "stale replay", done1)
	waitDone(t, "fresh replay", done3)
	waitUI(t, tt, func() bool { return a.threads["s-1"].LastSeq() >= 2 })
	tt.Frame()
	m.mu.Lock()
	calls := m.eventsCalls
	m.mu.Unlock()
	if calls < 3 {
		t.Fatalf("events calls = %d, want delayed replay plus fresh replay", calls)
	}
	if got := a.threads["s-1"].LastSeq(); got != 2 {
		t.Fatalf("s-1 cursor = %d, want 2", got)
	}
	seen := 0
	for _, it := range a.threads["s-1"].Items {
		if it.Text == "hello pi" {
			seen++
		}
		if it.Text == "stale replay" {
			t.Fatal("stale replay delivered after refresh")
		}
	}
	if seen != 1 {
		t.Fatalf("late replay duplicated hello pi: %d", seen)
	}
}

func TestGitStageAllAndUnstageAll(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Stage All")
	tt.Frame()
	if len(m.gitRequests) != 1 || !m.gitRequests[0].All {
		t.Fatalf("stage all = %+v", m.gitRequests)
	}
	click(t, tt, "Unstage All")
	tt.Frame()
	if len(m.gitRequests) != 2 || !m.gitRequests[1].All {
		t.Fatalf("unstage all = %+v", m.gitRequests)
	}
	m.mu.Lock()
	ops := append([]gitOp(nil), m.gitOps...)
	m.mu.Unlock()
	if len(ops) != 2 || ops[0].op != "stage" || !ops[0].all || ops[1].op != "unstage" || !ops[1].all {
		t.Fatalf("git ops = %+v", ops)
	}
}

func TestGitPatchSelectionsForStagedAndUnstaged(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Patch staged.go staged")
	tt.Frame()
	if !textsHave(tt, "@@ staged staged.go patch") {
		t.Fatalf("staged patch missing, texts %q", tt.Texts())
	}
	click(t, tt, "Patch dirty.go worktree")
	tt.Frame()
	if !textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("unstaged patch missing, texts %q", tt.Texts())
	}
	m.mu.Lock()
	diffs := append([]gitDiffCall(nil), m.gitDiffs...)
	m.mu.Unlock()
	if len(diffs) < 2 || !diffs[0].staged || diffs[1].staged || diffs[0].path != "staged.go" || diffs[1].path != "dirty.go" || diffs[0].sid != "s-1" || diffs[1].sid != "s-1" {
		t.Fatalf("patch selections = %+v", diffs)
	}
}

func TestGitWriteCompletionAfterSessionSwitch(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	tv := a.threadView("s-1")
	tv.Git.CommitMsg.Set("one")
	m.mu.Lock()
	m.gitGate = make(chan struct{})
	gate := m.gitGate
	m.mu.Unlock()
	a.gitCommit("s-1")
	waitUI(t, tt, func() bool { return tv.Git.Writing.Peek() })
	selectSession(t, tt, a, "s-2")
	tv.Git.CommitMsg.Set("edited while away")
	close(gate)
	waitUI(t, tt, func() bool { return !tv.Git.Writing.Peek() })
	if got := tv.Git.CommitMsg.Peek(); got != "edited while away" {
		t.Fatalf("draft cleared after switch: %q", got)
	}
}

func TestConnectUsesClearedToken(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health", "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := NewApp()
	a.SetEndpoint(srv.URL, "old-token")
	a.tokenIn.Set("")
	a.started = true
	a.newWorkCtx()
	t.Cleanup(a.Close)
	a.Connect()
	mu.Lock()
	defer mu.Unlock()
	if len(auths) == 0 {
		t.Fatal("no requests reached the daemon")
	}
	for _, h := range auths {
		if h != "" {
			t.Fatalf("cleared token still sent Authorization %q", h)
		}
	}
}
