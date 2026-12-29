package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	history    []protocol.SessionInfo
	events     map[string][]protocol.Event
	needsYou   []protocol.NeedsYouItem
	needsErr   error
	needsCalls int
	briefs     map[string]protocol.Brief
	diff       protocol.WorkspaceDiff
	snapshot   string
	snapErr    error
	snapGate   chan struct{}
	snapCalled chan struct{}

	prompts        []string
	promptSteers   []bool
	promptImages   []int
	imageSeq       int
	images         map[string][]byte
	uploadImageErr error
	aborts         []string
	keys           []string
	resolved       []resolvedDec
	healthErr      error
	promptErr      error
	deleteErr      error
	promptGate     chan struct{}

	eventsAfter        []int64
	eventsErr          map[string]error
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
	streamLive         map[string]chan protocol.Event
	diffGate           *paneGate
	diffErr            error
	diffScopedErr      error
	gitStageErr        error

	gitStatus             protocol.GitStatus
	gitLog                protocol.GitLogResponse
	gitLogLimits          []int
	fileTrees             map[string]protocol.FileTreeResponse
	fileReads             map[string]protocol.FileReadResponse
	fileGate              chan struct{}
	fileReadErr           error
	termChunks            map[string][]protocol.TerminalChunk
	ptyChunks             map[string][]protocol.TerminalChunk
	termInputs            map[string][]protocol.TerminalInputRequest
	ptyInputs             map[string][]protocol.TerminalInputRequest
	termResizes           map[string][][2]int
	termInputErr          error
	termResizeErr         error
	deleteTermErr         error
	deletedTerms          []string
	inputGate             chan struct{}
	streamPTYCalls        atomic.Int32
	gitRequests           []protocol.GitPathsRequest
	gitOps                []gitOp
	gitDiffs              []gitDiffCall
	gitCommits            []string
	gitGate               chan struct{}
	resizeGate            chan struct{}
	nextTerm              int
	nextBrief             int
	briefSaveErr          error
	createTerms           []protocol.CreateTerminalRequest
	hostInfo              protocol.HostInfo
	skillStatus           protocol.SkillStatus
	skillErr              error
	skillStatusCalls      int
	installSkillErr       error
	installCalls          int
	installGate           chan struct{}
	installEntered        chan struct{}
	historyGate           chan struct{}
	historyEntered        chan struct{}
	dirs                  map[string]protocol.FSDirsResponse
	dirGates              map[string]chan struct{}
	dirErrs               map[string]error
	dirCalls              []string
	createReqs            []protocol.CreateSessionRequest
	createErr             error
	createGate            chan struct{}
	createEntered         chan struct{}
	listErr               error
	deleted               []string
	resumed               []string
	resumeErr             error
	archived              []string
	archiveErr            error
	lookupOnly            []protocol.SessionInfo
	removeWorktreeCalls   []string
	removeWorktreeErr     error
	removeWorktreeGate    chan struct{}
	removeWorktreeEntered chan struct{}
	removeWorktreeOpts    []mockWorktreeOpts
	previewWorktreeCalls  []string
	previewWorktree       protocol.WorktreeRemovalPreview
	previewWorktreeErr    error
	worktreeSettings      protocol.WorktreeSettings
	savedWorktreeSettings protocol.WorktreeSettings
	mkdirCalls            []protocol.FSMkdirRequest
	mkdirRes              protocol.FSMkdirResponse
	mkdirErr              error
	cloneReqs             []protocol.GitCloneRequest
	cloneRes              protocol.GitCloneResponse
	cloneErr              error
	openTargetList        []protocol.OpenTarget
	openTargetsErr        error
	openReqs              []protocol.OpenPathRequest
	openPathErr           error
	fileWrites            []mockFileWrite
	fileWriteErr          error
	fileWriteVersion      string
	fileMutations         []string
	fileMutationErr       error

	// Queue and fork mock state (Node 1).
	enqueueReq   []mockQueueOp
	editQueueReq []mockQueueEdit
	removeQueue  []string
	queuePaused  []mockQueueControl
	queueErr     error
	forkReqs     []mockFork
	forkRes      protocol.SessionInfo
}

type mockQueueOp struct {
	sid string
	req protocol.QueuePromptRequest
}

type mockQueueEdit struct {
	sid, itemID, message string
}

type mockQueueControl struct {
	sid    string
	paused bool
	reason string
}

type mockFork struct {
	sid string
	req protocol.ForkSessionRequest
}

type mockFileWrite struct {
	sid string
	req protocol.FileWriteRequest
}

type mockWorktreeOpts struct {
	id           string
	force        bool
	deleteBranch bool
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
		streamLive:  map[string]chan protocol.Event{},
		briefs:      map[string]protocol.Brief{},
		fileTrees:   map[string]protocol.FileTreeResponse{},
		fileReads:   map[string]protocol.FileReadResponse{},
		termChunks:  map[string][]protocol.TerminalChunk{},
		ptyChunks:   map[string][]protocol.TerminalChunk{},
		termInputs:  map[string][]protocol.TerminalInputRequest{},
		ptyInputs:   map[string][]protocol.TerminalInputRequest{},
		termResizes: map[string][][2]int{},
		staleSent:   map[string]bool{},
		dirs:        map[string]protocol.FSDirsResponse{},
		dirGates:    map[string]chan struct{}{},
		dirErrs:     map[string]error{},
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
	if m.listErr != nil {
		return nil, m.listErr
	}
	return append([]protocol.SessionInfo(nil), m.sessions...), nil
}
func (m *mockBackend) RemoveWorktree(ctx context.Context, id string) (protocol.SessionInfo, error) {
	m.mu.Lock()
	m.removeWorktreeCalls = append(m.removeWorktreeCalls, id)
	gate := m.removeWorktreeGate
	entered := m.removeWorktreeEntered
	m.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return protocol.SessionInfo{}, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removeWorktreeErr != nil {
		return protocol.SessionInfo{}, m.removeWorktreeErr
	}
	for i := range m.history {
		if m.history[i].ID == id {
			m.history[i].WorktreePath = ""
			m.history[i].Cwd = "/repo"
			return m.history[i], nil
		}
	}
	return protocol.SessionInfo{}, errors.New("session not found")
}
func (m *mockBackend) RemoveWorktreeOptions(ctx context.Context, id string, force, deleteBranch, skipTeardown bool) (protocol.SessionInfo, error) {
	m.mu.Lock()
	m.removeWorktreeOpts = append(m.removeWorktreeOpts, mockWorktreeOpts{id: id, force: force, deleteBranch: deleteBranch})
	m.mu.Unlock()
	return m.RemoveWorktree(ctx, id)
}
func (m *mockBackend) WorktreeSettings(ctx context.Context, sessionID string) (protocol.WorktreeSettings, error) {
	return m.worktreeSettings, nil
}
func (m *mockBackend) SaveWorktreeSettings(ctx context.Context, sessionID string, st protocol.WorktreeSettings) (protocol.WorktreeSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedWorktreeSettings = st
	m.worktreeSettings = st
	return st, nil
}

func (m *mockBackend) PreviewWorktreeRemoval(ctx context.Context, id string) (protocol.WorktreeRemovalPreview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.previewWorktreeCalls = append(m.previewWorktreeCalls, id)
	if m.previewWorktreeErr != nil {
		return protocol.WorktreeRemovalPreview{}, m.previewWorktreeErr
	}
	if m.previewWorktree.SessionID == "" {
		return protocol.WorktreeRemovalPreview{SessionID: id, CanRemove: true}, nil
	}
	return m.previewWorktree, nil
}

func (m *mockBackend) WriteFile(ctx context.Context, sessionID string, req protocol.FileWriteRequest) (protocol.FileWriteResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fileWrites = append(m.fileWrites, mockFileWrite{sid: sessionID, req: req})
	if m.fileWriteErr != nil {
		return protocol.FileWriteResponse{}, m.fileWriteErr
	}
	version := "v2"
	if m.fileWriteVersion != "" {
		version = m.fileWriteVersion
	}
	return protocol.FileWriteResponse{Path: req.Path, Size: int64(len(req.Content)), Version: version}, nil
}

func (m *mockBackend) FileMkdir(ctx context.Context, sessionID string, req protocol.FileMkdirRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fileMutations = append(m.fileMutations, "mkdir:"+req.Path)
	return m.fileMutationErr
}

func (m *mockBackend) FileRename(ctx context.Context, sessionID string, req protocol.FileRenameRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fileMutations = append(m.fileMutations, "rename:"+req.From+"->"+req.To)
	return m.fileMutationErr
}

func (m *mockBackend) FileDelete(ctx context.Context, sessionID, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fileMutations = append(m.fileMutations, "delete:"+path)
	return m.fileMutationErr
}

func (m *mockBackend) FSMkdir(ctx context.Context, parent, name string) (protocol.FSMkdirResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mkdirCalls = append(m.mkdirCalls, protocol.FSMkdirRequest{Parent: parent, Name: name})
	if m.mkdirErr != nil {
		return protocol.FSMkdirResponse{}, m.mkdirErr
	}
	return m.mkdirRes, nil
}

func (m *mockBackend) GitClone(ctx context.Context, req protocol.GitCloneRequest) (protocol.GitCloneResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cloneReqs = append(m.cloneReqs, req)
	if m.cloneErr != nil {
		return protocol.GitCloneResponse{}, m.cloneErr
	}
	return m.cloneRes, nil
}

func (m *mockBackend) OpenTargets(ctx context.Context) ([]protocol.OpenTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.openTargetsErr != nil {
		return nil, m.openTargetsErr
	}
	return append([]protocol.OpenTarget(nil), m.openTargetList...), nil
}

func (m *mockBackend) OpenPath(ctx context.Context, req protocol.OpenPathRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openReqs = append(m.openReqs, req)
	return m.openPathErr
}

func (m *mockBackend) ListConversations(ctx context.Context) ([]protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := append([]protocol.SessionInfo(nil), m.sessions...)
	for _, si := range m.history {
		if !si.Archived {
			out = append(out, si)
		}
	}
	return out, nil
}

func (m *mockBackend) ListSessionsWithStopped(ctx context.Context) ([]protocol.SessionInfo, error) {
	m.mu.Lock()
	gate := m.historyGate
	entered := m.historyEntered
	m.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]protocol.SessionInfo(nil), m.sessions...)
	out = append(out, m.history...)
	out = append(out, m.lookupOnly...)
	return out, nil
}
func (m *mockBackend) SearchSessions(ctx context.Context, query string, limit, offset int) (protocol.SessionsResponse, error) {
	m.mu.Lock()
	listErr := m.listErr
	m.mu.Unlock()
	if listErr != nil {
		return protocol.SessionsResponse{}, listErr
	}
	all, err := m.ListSessionsWithStopped(ctx)
	if err != nil {
		return protocol.SessionsResponse{}, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q != "" {
		filtered := make([]protocol.SessionInfo, 0, len(all))
		for _, info := range all {
			haystack := strings.ToLower(info.Name + " " + string(info.Agent) + " " +
				info.Cwd + " " + info.ID + " " + string(info.Status) + " " + info.Branch)
			if strings.Contains(haystack, q) {
				filtered = append(filtered, info)
			}
		}
		all = filtered
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(all) {
		offset = len(all)
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	return protocol.SessionsResponse{Sessions: all[offset:end], Total: len(all), HasMore: end < len(all)}, nil
}
func (m *mockBackend) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	m.mu.Lock()
	m.createReqs = append(m.createReqs, req)
	gate := m.createGate
	entered := m.createEntered
	err := m.createErr
	m.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	info := protocol.SessionInfo{ID: fmt.Sprintf("s-%d", len(m.sessions)+1), Agent: req.Agent,
		Name: req.Name, Branch: req.WorktreeBranch,
		Cwd: req.Cwd, ApprovalMode: req.ApprovalMode, Status: protocol.StatusIdle}
	if req.WorktreeBranch != "" && req.Cwd != "" {
		sanitized := strings.ReplaceAll(req.WorktreeBranch, "/", "-")
		info.WorktreePath = strings.TrimSuffix(req.Cwd, "/") +
			"/.amate-worktrees/" + sanitized
		info.Cwd = info.WorktreePath
	}
	m.sessions = append(m.sessions, info)
	return info, nil
}
func (m *mockBackend) DeleteSession(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleted = append(m.deleted, id)
	if m.deleteErr != nil {
		return m.deleteErr
	}
	out := m.sessions[:0]
	for _, si := range m.sessions {
		if si.ID == id {
			si.Status = protocol.StatusStopped
			si.NeedsYouReason = ""
			m.history = append(m.history, si)
			continue
		}
		out = append(out, si)
	}
	m.sessions = out
	return nil
}
func (m *mockBackend) ResumeSession(ctx context.Context, id string) (protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resumed = append(m.resumed, id)
	if m.resumeErr != nil {
		return protocol.SessionInfo{}, m.resumeErr
	}
	for i, si := range m.history {
		if si.ID != id {
			continue
		}
		si.Status = protocol.StatusIdle
		si.Interrupted = false
		si.Archived = false
		si.NeedsYouReason = ""
		m.history = append(m.history[:i:i], m.history[i+1:]...)
		m.sessions = append(m.sessions, si)
		return si, nil
	}
	for i, si := range m.sessions {
		if si.ID == id {
			if si.Status == protocol.StatusStopped {
				si.Status = protocol.StatusIdle
				si.Interrupted = false
				si.Archived = false
				si.NeedsYouReason = ""
				m.sessions[i] = si
			}
			return si, nil
		}
	}
	return protocol.SessionInfo{}, os.ErrNotExist
}

func (m *mockBackend) ArchiveSession(ctx context.Context, id string, archived bool) (protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.archived = append(m.archived, id)
	if m.archiveErr != nil {
		return protocol.SessionInfo{}, m.archiveErr
	}
	for i, si := range m.history {
		if si.ID == id {
			si.Archived = archived
			m.history[i] = si
			return si, nil
		}
	}
	return protocol.SessionInfo{}, os.ErrNotExist
}

func (m *mockBackend) Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error) {
	m.mu.Lock()
	m.eventsAfter = append(m.eventsAfter, afterSeq)
	m.eventsCtx = ctx
	m.eventsCalls++
	eventErr := m.eventsErr[id]
	if eventErr != nil {
		delete(m.eventsErr, id)
	}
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
	if eventErr != nil {
		return protocol.EventsResponse{}, eventErr
	}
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
	return m.StreamEventsOpen(ctx, id, afterSeq, nil, onEvent)
}

func (m *mockBackend) StreamEventsOpen(ctx context.Context, id string, afterSeq int64, onOpen func(), onEvent func(protocol.Event)) (int64, error) {
	m.mu.Lock()
	m.streamAfter = append(m.streamAfter, afterSeq)
	m.streamCtxs = append(m.streamCtxs, ctx)
	if m.sseErr != nil {
		err := m.sseErr
		m.mu.Unlock()
		return afterSeq, err
	}
	src := append([]protocol.Event(nil), m.events[id]...)
	if s2, ok := m.streamOnly[id]; ok {
		src = append([]protocol.Event(nil), s2...)
	}
	streamErr := m.streamErr
	live := m.streamLive[id]
	m.mu.Unlock()
	if onOpen != nil {
		onOpen()
	}
	last := afterSeq
	for _, e := range src {
		if e.Seq > afterSeq {
			onEvent(e)
			last = e.Seq
		}
	}
	if streamErr != nil {
		return last, streamErr
	}
	if live == nil {
		<-ctx.Done()
		return last, ctx.Err()
	}
	for {
		select {
		case ev, ok := <-live:
			if !ok {
				return last, errors.New("stream closed")
			}
			if ev.Seq > last {
				onEvent(ev)
				last = ev.Seq
			}
		case <-ctx.Done():
			return last, ctx.Err()
		}
	}
}
func (m *mockBackend) SendPromptImages(ctx context.Context, id, message string, steer bool, images []protocol.ImageAttachment) error {
	m.mu.Lock()
	m.promptImages = append(m.promptImages, len(images))
	m.mu.Unlock()
	return m.SendPrompt(ctx, id, message, steer)
}

func (m *mockBackend) UploadImage(ctx context.Context, id, name, mimeType, data string) (protocol.ImageAttachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uploadImageErr != nil {
		return protocol.ImageAttachment{}, m.uploadImageErr
	}
	m.imageSeq++
	att := protocol.ImageAttachment{ID: fmt.Sprintf("img-%d", m.imageSeq), Name: name, MimeType: mimeType, Size: int64(len(data))}
	if m.images == nil {
		m.images = map[string][]byte{}
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		raw = []byte(data)
	}
	m.images[att.ID] = raw
	return att, nil
}

func (m *mockBackend) GetImage(ctx context.Context, id, imageID string) ([]byte, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.images[imageID]
	if !ok {
		return nil, "", os.ErrNotExist
	}
	return raw, "image/png", nil
}

func (m *mockBackend) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	m.mu.Lock()
	m.prompts = append(m.prompts, id+":"+message)
	m.promptSteers = append(m.promptSteers, steer)
	gate := m.promptGate
	m.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.promptErr
}

func (m *mockBackend) EnqueuePrompt(ctx context.Context, id string, req protocol.QueuePromptRequest) (protocol.QueuedMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enqueueReq = append(m.enqueueReq, mockQueueOp{sid: id, req: req})
	if m.queueErr != nil {
		return protocol.QueuedMessage{}, m.queueErr
	}
	return protocol.QueuedMessage{ID: fmt.Sprintf("q-%d", len(m.enqueueReq)), Message: req.Message}, nil
}

func (m *mockBackend) EditQueuedMessage(ctx context.Context, id, itemID, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.editQueueReq = append(m.editQueueReq, mockQueueEdit{sid: id, itemID: itemID, message: message})
	return m.queueErr
}

func (m *mockBackend) RemoveQueuedMessage(ctx context.Context, id, itemID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeQueue = append(m.removeQueue, id+":"+itemID)
	return m.queueErr
}

func (m *mockBackend) PauseQueue(ctx context.Context, id string, paused bool, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queuePaused = append(m.queuePaused, mockQueueControl{sid: id, paused: paused, reason: reason})
	return m.queueErr
}

func (m *mockBackend) ForkSession(ctx context.Context, id string, req protocol.ForkSessionRequest) (protocol.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forkReqs = append(m.forkReqs, mockFork{sid: id, req: req})
	if m.queueErr != nil {
		return protocol.SessionInfo{}, m.queueErr
	}
	info := m.forkRes
	if info.ID == "" {
		info = protocol.SessionInfo{ID: "fork-1", Name: "Fork"}
	}
	return info, nil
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
	m.mu.Lock()
	err := m.snapErr
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	return m.snapshot, nil
}
func (m *mockBackend) Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error) {
	m.mu.Lock()
	err := m.diffErr
	m.mu.Unlock()
	if err != nil {
		return protocol.WorkspaceDiff{}, err
	}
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
	m.mu.Lock()
	defer m.mu.Unlock()
	m.needsCalls++
	if m.needsErr != nil {
		return nil, m.needsErr
	}
	return append([]protocol.NeedsYouItem(nil), m.needsYou...), nil
}
func (m *mockBackend) GetBrief(ctx context.Context, id string) (protocol.Brief, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.briefs[id]
	if !ok {
		return protocol.Brief{}, errors.New("brief not found")
	}
	return b, nil
}
func (m *mockBackend) ListBriefs(ctx context.Context) ([]protocol.Brief, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.Brief, 0, len(m.briefs))
	for _, b := range m.briefs {
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b protocol.Brief) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
func (m *mockBackend) SaveBrief(ctx context.Context, req protocol.SaveBriefRequest) (protocol.Brief, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.briefSaveErr != nil {
		return protocol.Brief{}, m.briefSaveErr
	}
	id := req.ID
	if id == "" {
		m.nextBrief++
		id = fmt.Sprintf("b-n%d", m.nextBrief)
	}
	b := protocol.Brief{
		ID: id, Title: req.Title, Goal: req.Goal,
		PlanMarkdown: req.PlanMarkdown, AcceptanceCriteria: append([]string(nil), req.AcceptanceCriteria...),
	}
	m.briefs[id] = b
	return b, nil
}
func (m *mockBackend) GitStatus(ctx context.Context, sessionID string) (protocol.GitStatus, error) {
	return m.gitStatus, nil
}
func (m *mockBackend) DiffScoped(ctx context.Context, sessionID string, staged bool, path string) (protocol.WorkspaceDiff, error) {
	m.mu.Lock()
	m.gitDiffs = append(m.gitDiffs, gitDiffCall{sid: sessionID, staged: staged, path: path})
	err := m.diffScopedErr
	m.mu.Unlock()
	if err != nil {
		return protocol.WorkspaceDiff{}, err
	}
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
	err := m.gitStageErr
	m.mu.Unlock()
	return err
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
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gitLogLimits = append(m.gitLogLimits, limit)
	res := m.gitLog
	if limit > 0 && limit < len(res.Commits) {
		res.Commits = res.Commits[:limit]
	}
	return res, nil
}
func (m *mockBackend) GitBranches(ctx context.Context, sessionID string) (protocol.GitBranchesResponse, error) {
	return protocol.GitBranchesResponse{Cwd: "/repo", IsRepo: true, Branch: m.gitLog.Branch,
		Local: []string{"main", "feature"}, Remotes: []string{"origin/main"}}, nil
}
func (m *mockBackend) GitCheckout(ctx context.Context, sessionID string, req protocol.GitCheckoutRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gitOps = append(m.gitOps, gitOp{op: "checkout", sid: sessionID, paths: []string{req.Branch}})
	m.gitLog.Branch = req.Branch
	return nil
}
func (m *mockBackend) GitCommitDetail(ctx context.Context, sessionID, hash string) (protocol.GitCommitDetailResponse, error) {
	res := protocol.GitCommitDetailResponse{Patch: "@@ -1 +1 @@\n-old\n+new", Files: []protocol.DiffFile{{
		Path: "main.go", Added: 1, Removed: 1, Patch: "@@ -1 +1 @@\n-old\n+new",
	}}}
	for _, c := range m.gitLog.Commits {
		if c.Hash == hash || c.ShortHash == hash {
			res.Commit = c
			break
		}
	}
	return res, nil
}
func (m *mockBackend) HostInfo(ctx context.Context) (protocol.HostInfo, error) {
	return m.hostInfo, nil
}
func (m *mockBackend) SkillStatus(ctx context.Context) (protocol.SkillStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skillStatusCalls++
	return m.skillStatus, m.skillErr
}
func (m *mockBackend) InstallSkill(ctx context.Context) (protocol.SkillStatus, error) {
	m.mu.Lock()
	m.installCalls++
	gate := m.installGate
	entered := m.installEntered
	err := m.installSkillErr
	m.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return protocol.SkillStatus{}, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		return protocol.SkillStatus{}, err
	}
	m.skillStatus = protocol.SkillStatus{Status: "installed", Path: m.skillStatus.Path}
	if m.skillStatus.Path == "" {
		m.skillStatus.Path = "/home/user/.agents/skills/amate/SKILL.md"
	}
	return m.skillStatus, nil
}
func (m *mockBackend) FSDirs(ctx context.Context, path string) (protocol.FSDirsResponse, error) {
	m.mu.Lock()
	m.dirCalls = append(m.dirCalls, path)
	gate := m.dirGates[path]
	err := m.dirErrs[path]
	res, ok := m.dirs[path]
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return protocol.FSDirsResponse{}, err
	}
	if ok {
		return res, nil
	}
	return protocol.FSDirsResponse{Path: path, Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}, nil
}
func (m *mockBackend) FileTree(ctx context.Context, sessionID, path string) (protocol.FileTreeResponse, error) {
	return m.fileTrees[path], nil
}
func (m *mockBackend) ReadFile(ctx context.Context, sessionID, path string) (protocol.FileReadResponse, error) {
	m.mu.Lock()
	gate := m.fileGate
	err := m.fileReadErr
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	return m.fileReads[path], nil
}
func (m *mockBackend) ListTerminals(ctx context.Context) ([]protocol.TerminalInfo, error) {
	return nil, nil
}
func (m *mockBackend) CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	m.mu.Lock()
	m.nextTerm++
	m.createTerms = append(m.createTerms, req)
	id := fmt.Sprintf("t-%d", m.nextTerm)
	m.mu.Unlock()
	kind := req.Kind
	if kind == "" {
		kind = protocol.TerminalKindShell
	}
	name := req.Name
	if name == "" {
		if kind == protocol.TerminalKindPi {
			name = "Pi"
		} else {
			name = "Shell"
		}
	}
	return protocol.TerminalInfo{ID: id, SessionID: req.SessionID, Name: name, Kind: kind,
		Cwd: req.Cwd, Alive: true, Cols: 120, Rows: 40}, nil
}
func (m *mockBackend) DeleteTerminal(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedTerms = append(m.deletedTerms, id)
	return m.deleteTermErr
}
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
	gate := m.inputGate
	err := m.termInputErr
	m.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}
func (m *mockBackend) TerminalResize(ctx context.Context, id string, cols, rows int) error {
	m.mu.Lock()
	m.termResizes[id] = append(m.termResizes[id], [2]int{cols, rows})
	gate := m.resizeGate
	err := m.termResizeErr
	m.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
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
	gate := m.inputGate
	err := m.termInputErr
	m.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}
func (m *mockBackend) SessionPTYResize(ctx context.Context, sessionID string, cols, rows int) error {
	m.mu.Lock()
	m.termResizes[sessionID] = append(m.termResizes[sessionID], [2]int{cols, rows})
	err := m.termResizeErr
	m.mu.Unlock()
	return err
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

func hover(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	trackTester(t, tt)
	if err := tt.Hover(s); err != nil {
		t.Fatalf("Hover(%q): %v (texts %q)", s, err, tt.Texts())
	}
	tt.Frame()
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
		Staged:     []protocol.GitFileEntry{{Path: "staged.go", Status: "M", Added: 2, Removed: 1}},
		Unstaged:   []protocol.GitFileEntry{{Path: "dirty.go", Status: "M", Added: 4, Removed: 0}},
		Untracked:  []protocol.GitFileEntry{{Path: "new.go", Status: "??", Added: 3, Removed: 0}},
		Conflicted: []protocol.GitFileEntry{{Path: "conflict.go", Status: "U", Added: 1, Removed: 1}},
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
	a.connState.Set("online")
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
		for range 3 {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}
	name := "pi @ repo"
	if id == "s-2" {
		name = "agy @ work"
	}
	click(t, tt, "Session: "+name)
	tt.Frame()
	if _, narrow := tt.Find("☰"); narrow {
		for range 4 {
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

// pumpUntil frames and sleeps until cond holds or the deadline hits,
// for async-mode tests waiting on posted work.
func pumpUntil(t *testing.T, tt *ui.Tester, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("pumpUntil timed out, texts %q", tt.Texts())
		}
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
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
	if !textsHave(tt, "No session selected.") {
		t.Fatalf("empty hint missing, texts %q", tt.Texts())
	}
	selectSession(t, tt, a, "s-1")
	if !textsHave(tt, "hello pi") {
		t.Fatalf("replayed user message missing, texts %q", tt.Texts())
	}
	if !textsHave(tt, "hi") {
		t.Fatalf("replayed assistant markdown missing, texts %q", tt.Texts())
	}
	session := find(t, tt, "Session: pi @ repo")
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
	click(t, tt, "Thinking")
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
	click(t, tt, "Yes")
	if len(m.resolved) != 1 || m.resolved[0].id != "ap-1" || !m.resolved[0].dec.Allow {
		t.Fatalf("resolved = %+v", m.resolved)
	}
	th.Pending = []*protocol.ApprovalRequest{
		{ID: "ap-2", SessionID: "s-2", Kind: protocol.ApprovalConfirm, Title: "Delete?"},
	}
	a.syncThreadByID("s-2")
	tt.Frame()
	click(t, tt, "No")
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
	for range 4 {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	click(t, tt, "Inspector")
	tt.Frame()
	for range 4 {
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
	for range 4 {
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

// --- M4-B Git and Files ---------------------------------------------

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
	if a.activeID.Peek() != "s-1" || !a.activeReadOnly() || a.gitSeq != gitSeq || a.filesSeq != filesSeq {
		t.Fatalf("active stop changed focus or panes: active=%q readOnly=%v gitSeq=%d filesSeq=%d",
			a.activeID.Peek(), a.activeReadOnly(), a.gitSeq, a.filesSeq)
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
	focus(t, tt, "Your answer")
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
	focus(t, tt, "Your answer")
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
	// The first-run card's Connect & Save is the real entry point.
	click(t, tt, "Connect & Save")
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
	click(t, tt, "Connect & Save")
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
	click(t, tt, "Connect & Save")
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

func TestConnHostSanitizesDaemonURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://127.0.0.1:7777", "127.0.0.1:7777"},
		{"http://user:secret@host.lan:7777/?token=abc", "host.lan:7777"},
		{"https://amated.lan", "amated.lan"},
		{"http://[::1]:7777", "[::1]:7777"},
		{"::1:7777", "daemon"}, // port-like suffix without brackets
		{"", "daemon"},
		{"http://%zz", "daemon"},
		{"not a url at all", "daemon"},
	}
	for _, c := range cases {
		if got := connHost(c.in); got != c.want {
			t.Fatalf("connHost(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestToolCardMultibyteArgsExpand(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	// s-1 has no tool cards: the only "Show" targets the new card.
	selectSession(t, tt, a, "s-1")
	th := a.threads["s-1"]
	long := `{"path":"中文路径/很长的参数示例/工具预览.txt"}`
	th.ApplyEvent(protocol.Event{Seq: 20, SessionID: "s-1", Type: protocol.EventToolStart,
		ToolCallID: "cx", ToolName: "read", ToolArgs: []byte(long),
		Raw: []byte(`{"raw":"中文"}`)})
	a.syncThreadByID("s-1")
	tt.Frame()
	click(t, tt, "Show")
	tt.Frame()
	if !textsHave(tt, "中文路径") {
		t.Fatalf("expanded args missing multibyte text, texts %q", tt.Texts())
	}
	click(t, tt, "Raw")
	tt.Frame()
	if !textsHave(tt, `{"raw":"中文"}`) {
		t.Fatalf("raw view missing, texts %q", tt.Texts())
	}
}

func TestAbortClearsPendingApprovalLocally(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.Info.Status = protocol.StatusNeedsYou
	th.Info.NeedsYouReason = "tool approval"
	th.Pending = []*protocol.ApprovalRequest{{
		ID: "ap-abort", SessionID: "s-2", Kind: protocol.ApprovalConfirm, Title: "Run?",
	}}
	a.syncThreadByID("s-2")
	tt.Frame()
	a.abortActive()
	waitUI(t, tt, func() bool { return len(th.Pending) == 0 && th.Info.Status == protocol.StatusIdle })
	if th.Info.NeedsYouReason != "" {
		t.Fatalf("reason leaked after abort: %q", th.Info.NeedsYouReason)
	}
	if len(m.aborts) != 1 || m.aborts[0] != "s-2" {
		t.Fatalf("aborts = %+v", m.aborts)
	}
}

func TestAgyStartupHintOpensTerminalWithoutSendingKeys(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.Items = nil
	th.Info.Status = protocol.StatusRunning
	th.ApplyEvent(protocol.Event{Seq: 10, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "hello"})
	a.syncThreadByID("s-2")
	tt.Frame()
	const hint = "Workspace trust may be required"
	waitUI(t, tt, func() bool { return textsHave(tt, hint) })
	click(t, tt, "Open Terminal")
	tt.Frame()
	if ws := a.terminalWorkspace("s-2"); ws == nil || ws.Mode.Peek() != 1 {
		t.Fatalf("Open Terminal did not switch mode: %+v", ws)
	}
	if len(m.keys) != 0 {
		t.Fatalf("trust hint auto-sent keys: %+v", m.keys)
	}
	// The hint is startup-only: a bound native conversation or any
	// agent output hides it.
	th.Info.NativeConversationID = "conv-1"
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return !textsHave(tt, hint) })
	th.Info.NativeConversationID = ""
	th.ApplyEvent(protocol.Event{Seq: 11, SessionID: "s-2", Type: protocol.EventTextDone, Text: "started"})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return !textsHave(tt, hint) })
}
