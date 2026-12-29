package ui

import (
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chatWindowSize bounds how many chat rows are laid out at once; older
// history is loaded in explicit chunks so long conversations stay fast.
const chatWindowSize = 80
const chatWindowContext = 20

// ChatRow is the reactive view of one pure ChatItem. The pure reducer
// owns ChatItem; this wrapper mirrors it into signals so a streaming
// delta wakes only the text it changed.
type ChatRow struct {
	ID   string
	Kind ChatKind
	// Seq is the source event seq of this row (0 for synthetic rows;
	// user rows carry the user.message seq used by fork/edit).
	Seq int64

	Text       *ui.Signal[string]
	Images     *ui.Signal[[]protocol.ImageAttachment]
	Streaming  *ui.Signal[bool]
	Done       *ui.Signal[bool]
	ToolName   *ui.Signal[string]
	ToolArgs   *ui.Signal[string]
	ToolResult *ui.Signal[string]
	IsError    *ui.Signal[bool]
	Raw        *ui.Signal[string]
	Decision   *ui.Signal[ApprovalRecord]
	Expanded   *ui.Signal[bool]
	ShowRaw    *ui.Signal[bool]
	Copied     *ui.Signal[bool]

	copyCancel func()
}

// ThreadView is the UI wrapper of one SessionThread.
type ThreadView struct {
	Thread *SessionThread

	Rows        *ui.Signal[[]*ChatRow]
	VisibleRows *ui.Signal[[]*ChatRow]
	HasEarlier  *ui.Signal[bool]
	HasLater    *ui.Signal[bool]
	NewBelow    *ui.Signal[int]
	FindOpen    *ui.Signal[bool]
	FindQuery   *ui.Signal[string]
	FindStatus  *ui.Signal[string]
	Pending     *ui.Signal[[]*protocol.ApprovalRequest]
	Queue       *ui.Signal[[]protocol.QueuedMessage]
	QueuePaused *ui.Signal[bool]
	QueueReason *ui.Signal[string]
	Snapshot    *ui.Signal[string]
	Diff        *ui.Signal[*protocol.WorkspaceDiff]
	Brief       *ui.Signal[*protocol.Brief]
	PaneErr     *ui.Signal[string]
	SnapErr     *ui.Signal[string]

	WorktreeConfirm      *ui.Signal[bool]
	WorktreeBusy         *ui.Signal[bool]
	WorktreeErr          *ui.Signal[string]
	WorktreePreview      *ui.Signal[*protocol.WorktreeRemovalPreview]
	WorktreeDeleteBranch *ui.Signal[bool]
	WorktreeSettingsOpen *ui.Signal[bool]
	WorktreeInclude      *ui.Signal[string]
	WorktreeSetup        *ui.Signal[string]
	WorktreeTeardown     *ui.Signal[string]
	WorktreeSettingsErr  *ui.Signal[string]
	WorktreeSettingsBusy *ui.Signal[bool]
	WorktreeTeardownFail *ui.Signal[bool]

	RunConfigs          *ui.Signal[[]protocol.RunConfig]
	RunConfigRepoRoot   *ui.Signal[string]
	RunConfigErr        *ui.Signal[string]
	RunConfigLoading    *ui.Signal[bool]
	RunConfigConfirmKey *ui.Signal[string]
	RunConfigTrust      *ui.Signal[bool]
	RunConfigRunningKey *ui.Signal[string]
	RunConfigNotice     *ui.Signal[string]
	RunConfigResult     *ui.Signal[*protocol.RunConfigRunResult]

	Git        *GitView
	Files      *FilesView
	BriefUI    *BriefView
	ChatScroll *ui.ScrollState

	rowsByID    map[string]*ChatRow
	rowEls      map[string]ui.Element
	SnapshotSeq int64

	chatScrollEl ui.Element
	winInit      bool
	winTail      bool
	winStart     int
	winEnd       int

	restorePending  bool
	restoreSeq      int64
	pendingScrollID string
	pendingAlign    s.Alignment

	findMatches []int
	findPos     int
	firstUnread string
}

func newThreadView(th *SessionThread) *ThreadView {
	tv := &ThreadView{
		Thread:               th,
		Rows:                 ui.NewSignalFunc([]*ChatRow(nil), nil),
		VisibleRows:          ui.NewSignalFunc([]*ChatRow(nil), nil),
		HasEarlier:           ui.NewSignal(false),
		HasLater:             ui.NewSignal(false),
		NewBelow:             ui.NewSignal(0),
		FindOpen:             ui.NewSignal(false),
		FindQuery:            ui.NewSignal(""),
		FindStatus:           ui.NewSignal(""),
		Pending:              ui.NewSignalFunc([]*protocol.ApprovalRequest(nil), nil),
		Queue:                ui.NewSignalFunc([]protocol.QueuedMessage(nil), nil),
		QueuePaused:          ui.NewSignal(false),
		QueueReason:          ui.NewSignal(""),
		Snapshot:             ui.NewSignal(""),
		Diff:                 ui.NewSignal[*protocol.WorkspaceDiff](nil),
		Brief:                ui.NewSignal[*protocol.Brief](nil),
		PaneErr:              ui.NewSignal(""),
		SnapErr:              ui.NewSignal(""),
		WorktreeConfirm:      ui.NewSignal(false),
		WorktreeBusy:         ui.NewSignal(false),
		WorktreeErr:          ui.NewSignal(""),
		WorktreePreview:      ui.NewSignal[*protocol.WorktreeRemovalPreview](nil),
		WorktreeDeleteBranch: ui.NewSignal(false),
		WorktreeSettingsOpen: ui.NewSignal(false),
		WorktreeInclude:      ui.NewSignal(""),
		WorktreeSetup:        ui.NewSignal(""),
		WorktreeTeardown:     ui.NewSignal(""),
		WorktreeSettingsErr:  ui.NewSignal(""),
		WorktreeSettingsBusy: ui.NewSignal(false),
		WorktreeTeardownFail: ui.NewSignal(false),
		RunConfigs:           ui.NewSignalFunc([]protocol.RunConfig(nil), nil),
		RunConfigRepoRoot:    ui.NewSignal(""),
		RunConfigErr:         ui.NewSignal(""),
		RunConfigLoading:     ui.NewSignal(false),
		RunConfigConfirmKey:  ui.NewSignal(""),
		RunConfigTrust:       ui.NewSignal(false),
		RunConfigRunningKey:  ui.NewSignal(""),
		RunConfigNotice:      ui.NewSignal(""),
		RunConfigResult:      ui.NewSignal[*protocol.RunConfigRunResult](nil),
		Git:                  newGitView(),
		Files:                newFilesView(),
		BriefUI:              newBriefView(),
		ChatScroll:           ui.NewScrollState(),
		rowsByID:             map[string]*ChatRow{},
		rowEls:               map[string]ui.Element{},
	}
	return tv
}

func (a *App) threadView(id string) *ThreadView {
	if tv := a.views[id]; tv != nil {
		return tv
	}
	th := a.threads[id]
	if th == nil {
		th = NewSessionThread(protocol.SessionInfo{ID: id})
		a.threads[id] = th
	}
	tv := newThreadView(th)
	a.views[id] = tv
	a.syncThread(tv)
	return tv
}

func (a *App) syncThreadByID(id string) {
	if tv := a.views[id]; tv != nil {
		a.syncThread(tv)
	}
}

// syncThread mirrors the pure thread into its signals. It runs on the UI
// thread after replay, a stream event, or a session-list refresh.
func (a *App) syncThread(tv *ThreadView) {
	st := tv.Thread
	rows := tv.Rows.Peek()
	if len(rows) != len(st.Items) {
		rows = make([]*ChatRow, 0, len(st.Items))
		for _, it := range st.Items {
			r := tv.rowsByID[it.ID]
			if r == nil {
				r = a.newChatRow(it)
				tv.rowsByID[it.ID] = r
			}
			rows = append(rows, r)
		}
		tv.Rows.Set(rows)
	}
	for _, it := range st.Items {
		r := tv.rowsByID[it.ID]
		if r == nil {
			r = a.newChatRow(it)
			tv.rowsByID[it.ID] = r
			continue
		}
		r.Text.Set(it.Text)
		r.Images.Set(append([]protocol.ImageAttachment(nil), it.Images...))
		r.Streaming.Set(it.Streaming)
		r.Done.Set(it.Done)
		r.ToolName.Set(it.ToolName)
		r.ToolArgs.Set(it.ToolArgs)
		r.ToolResult.Set(it.ToolResult)
		r.IsError.Set(it.IsError)
		r.Raw.Set(it.Raw)
		r.Decision.Set(it.Decision)
	}
	a.publishChatWindow(tv)
	tv.Pending.Set(append([]*protocol.ApprovalRequest(nil), st.Pending...))
	tv.Queue.Set(append([]protocol.QueuedMessage(nil), st.Queue...))
	tv.QueuePaused.Set(st.QueuePaused)
	tv.QueueReason.Set(st.QueuePausedReason)
	// PTY snapshots come from pty.snapshot events and pane loads. The
	// event seq orders them: a pane load captures the thread's
	// SnapshotSeq at dispatch and only delivers when no newer event
	// arrived during the request, while any real newer event still
	// updates the pane. An empty event snapshot never clears it.
	if st.Snapshot != "" && st.SnapshotSeq > tv.SnapshotSeq {
		tv.SnapshotSeq = st.SnapshotSeq
		tv.Snapshot.Set(st.Snapshot)
	}
	// Diff/Brief/PaneErr are owned by ThreadView (pane loads) and are
	// deliberately not overwritten here: a chat event must leave an open
	// inspector intact.
	a.maybeNotifySession(st.Info)
	a.threadsVer.Set(a.threadsVer.Peek() + 1)
	if a.noteSessionMeta(st.Info) {
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
	}
}

// newChatRow builds a row honoring the persisted default expansion
// preferences for newly received thinking and tool cards.
func (a *App) newChatRow(it *ChatItem) *ChatRow {
	r := buildChatRow(it)
	if it.Kind == KindThinking && a.expandThinking != nil && a.expandThinking.Peek() {
		r.Expanded.Set(true)
	}
	if it.Kind == KindTool && a.expandTools != nil && a.expandTools.Peek() {
		r.Expanded.Set(true)
	}
	return r
}

func buildChatRow(it *ChatItem) *ChatRow {
	return &ChatRow{
		ID:         it.ID,
		Kind:       it.Kind,
		Seq:        it.Seq,
		Text:       ui.NewSignal(it.Text),
		Images:     ui.NewSignalFunc(append([]protocol.ImageAttachment(nil), it.Images...), nil),
		Streaming:  ui.NewSignal(it.Streaming),
		Done:       ui.NewSignal(it.Done),
		ToolName:   ui.NewSignal(it.ToolName),
		ToolArgs:   ui.NewSignal(it.ToolArgs),
		ToolResult: ui.NewSignal(it.ToolResult),
		IsError:    ui.NewSignal(it.IsError),
		Raw:        ui.NewSignal(it.Raw),
		Decision:   ui.NewSignal(it.Decision),
		Expanded:   ui.NewSignal(it.Expanded),
		ShowRaw:    ui.NewSignal(it.ShowRaw),
		Copied:     ui.NewSignal(false),
	}
}
