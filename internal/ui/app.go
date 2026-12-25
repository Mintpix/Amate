// Package ui implements the Amate client shell on MyGo v1 native UI.
//
// v1 views run once: everything that changes lives in signals, and the
// properties that show it are bound to those signals. All UI state is
// owned by the UI thread; background work captures immutable parameters,
// does its blocking call, and delivers through Context.Post (or Window.Update
// on a live window). Tests run with ui.NewTester, where Post is driven by
// Frame.
package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const narrowBelow = 720

type inspectorPane int

const (
	paneNone inspectorPane = iota
	paneDiff
	paneBrief
	panePTY
	paneGit
	paneFiles
)

// App is the window's model. Its signals are written on the UI thread
// (handlers and posted results); plain fields are UI-thread owned too.
type App struct {
	backend Backend

	connURL, connToken string
	connGen            int
	started            bool
	closed             bool
	liveWindow         bool
	async              bool
	ctx                *ui.Context
	startOnce          sync.Once

	workCtx    context.Context
	workCancel context.CancelFunc

	// Signals the view binds.
	daemonURLIn *ui.Signal[string]
	tokenIn     *ui.Signal[string]
	cwdIn       *ui.Signal[string]
	composer    *ui.Signal[string]
	approvalIn  map[string]*ui.Signal[string]
	agentSel    *ui.Signal[int]
	manualAppr  *ui.Signal[bool]

	connErr     *ui.Signal[string]
	online      *ui.Signal[bool]
	sessionsErr *ui.Signal[string]
	sessions    *ui.Signal[[]protocol.SessionInfo]
	needsYou    *ui.Signal[[]protocol.NeedsYouItem]
	activeID    *ui.Signal[string]
	threadsVer  *ui.Signal[int]

	sessionsSeq int
	needsSeq    int

	drawerOpen *ui.Signal[bool]
	sheetOpen  *ui.Signal[bool]
	sheetPane  *ui.Signal[inspectorPane]
	inspector  *ui.Signal[inspectorPane]

	threads map[string]*SessionThread
	views   map[string]*ThreadView
	drafts  map[string]string
	termWS  map[string]*TerminalWorkspace

	stream     streamCtl
	streamSeq  int
	inspSeq    int
	ptySeq     int
	gitSeq     int
	filesSeq   int
	gitDiffSeq int

	md markdown.Options
}

type streamCtl struct {
	ctx    context.Context
	cancel context.CancelFunc
	sid    string
	seq    int
	// replayDone closes after this subscription's replay worker has
	// run its Events call and queued the result post. Tests wait on it
	// to prove a late replay was rejected rather than merely unseen.
	replayDone chan struct{}
}

// NewApp returns an unconnected app. SetEndpoint and Connect, or
// SetBackend in tests, then show View.
func NewApp() *App {
	return &App{
		daemonURLIn: ui.NewSignal("http://127.0.0.1:7777"),
		tokenIn:     ui.NewSignal(""),
		cwdIn:       ui.NewSignal(""),
		composer:    ui.NewSignal(""),
		approvalIn:  map[string]*ui.Signal[string]{},
		agentSel:    ui.NewSignal(0),
		manualAppr:  ui.NewSignal(false),
		connErr:     ui.NewSignal(""),
		online:      ui.NewSignal(false),
		sessionsErr: ui.NewSignal(""),
		sessions:    ui.NewSignalFunc([]protocol.SessionInfo(nil), nil),
		needsYou:    ui.NewSignalFunc([]protocol.NeedsYouItem(nil), nil),
		activeID:    ui.NewSignal(""),
		threadsVer:  ui.NewSignal(0),
		drawerOpen:  ui.NewSignal(false),
		sheetOpen:   ui.NewSignal(false),
		sheetPane:   ui.NewSignal(paneNone),
		inspector:   ui.NewSignal(paneNone),
		threads:     map[string]*SessionThread{},
		views:       map[string]*ThreadView{},
		drafts:      map[string]string{},
		termWS:      map[string]*TerminalWorkspace{},
	}
}

// Wide reports the split layout at tablet and desktop widths.
func Wide(width float32) bool { return width >= narrowBelow }

func (a *App) SetBackend(b Backend) { a.backend = b }

// SetLiveWindow marks a real window so the desktop terminal bridge may
// load libghostty-vt. Headless tests never call it. Async work is
// enabled separately by SetAsync so queued SSE tests do not load the
// desktop plugin.
func (a *App) SetLiveWindow(v bool) {
	a.liveWindow = v
	if v {
		a.async = true
	}
}

// SetAsync lets a headless test exercise the production queued/SSE
// paths without claiming a native window (and so without libghostty).
func (a *App) SetAsync(v bool) { a.async = v }

func (a *App) SetEndpoint(url, token string) {
	a.connURL, a.connToken = url, token
	a.daemonURLIn.Set(url)
	a.tokenIn.Set(token)
}

func (a *App) live(gen int) bool { return gen == a.connGen && !a.closed }

// post delivers fn on the UI thread. In tests a Tester owns Post and
// Frame runs what it queued.
func (a *App) post(fn func()) {
	if a.ctx != nil {
		a.ctx.Post(fn)
		return
	}
	fn()
}

// run performs blocking work off the UI thread on a real window, and
// inline in headless tests so a test never waits on a goroutine.
func (a *App) run(fn func()) {
	if a.async {
		go fn()
		return
	}
	fn()
}

func (a *App) Start() {
	if a.started || a.closed {
		return
	}
	a.started = true
	if a.backend != nil {
		a.begin(a.backend)
		return
	}
	a.Connect()
}

func (a *App) Connect() {
	if a.closed {
		return
	}
	url := strings.TrimSpace(a.daemonURLIn.Peek())
	if url == "" {
		a.connErr.Set("daemon URL is required")
		return
	}
	// An explicitly cleared token means "no bearer token"; it must not
	// resurrect the previous daemon's credential for a different URL.
	token := strings.TrimSpace(a.tokenIn.Peek())
	a.connURL, a.connToken = url, token
	a.begin(client.New(url, token))
}

func (a *App) begin(b Backend) {
	a.connGen++
	gen := a.connGen
	a.backend = b
	a.stopWork()
	a.closeAllTerminals()
	a.threads = map[string]*SessionThread{}
	a.views = map[string]*ThreadView{}
	a.drafts = map[string]string{}
	a.sessions.Set(nil)
	a.needsYou.Set(nil)
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.drawerOpen.Set(false)
	a.connErr.Set("")
	a.online.Set(false)
	a.sessionsErr.Set("")
	a.composer.Set("")
	a.approvalIn = map[string]*ui.Signal[string]{}
	a.threadsVer.Set(0)
	a.sessionsSeq = 0
	a.needsSeq = 0

	ctx := a.newWorkCtx()
	a.run(func() {
		_, err := b.Health(ctx)
		a.post(func() {
			if !a.live(gen) {
				return
			}
			if err != nil {
				a.connErr.Set(err.Error())
				return
			}
			a.online.Set(true)
			a.refreshSessions(gen, b)
			a.refreshNeedsYou(gen, b)
			a.startPoll(gen, b)
		})
	})
}

func (a *App) Close() {
	if a.closed {
		return
	}
	a.closed = true
	a.connGen++
	a.stopWork()
	a.closeAllTerminals()
}

func (a *App) newWorkCtx() context.Context {
	a.stopWork()
	ctx, cancel := context.WithCancel(context.Background())
	a.workCtx, a.workCancel = ctx, cancel
	return ctx
}

func (a *App) stopWork() {
	if a.workCancel != nil {
		a.workCancel()
		a.workCancel = nil
	}
	a.streamSeq++
	if a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
}

func (a *App) refreshSessions(gen int, b Backend) {
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.sessionsSeq++
	seq := a.sessionsSeq
	a.run(func() {
		list, err := b.ListSessions(ctx)
		a.post(func() {
			if !a.live(gen) || seq != a.sessionsSeq {
				return
			}
			if err != nil {
				if ctx.Err() == nil {
					a.sessionsErr.Set(err.Error())
				}
				return
			}
			a.sessionsErr.Set("")
			seen := make(map[string]bool, len(list))
			for i, info := range list {
				seen[info.ID] = true
				th := a.threads[info.ID]
				if th == nil {
					th = NewSessionThread(info)
					a.threads[info.ID] = th
				} else {
					// A slow list reply must not regress status that SSE
					// already advanced past the server's snapshot.
					if th.LastSeq() > info.LastSeq {
						info.Status = th.Info.Status
						info.NeedsYouReason = th.Info.NeedsYouReason
					}
					list[i] = info
					th.Info = info
				}
				if tv := a.views[info.ID]; tv != nil {
					a.syncThread(tv)
				}
			}
			a.sessions.Set(list)
			for id := range a.threads {
				if seen[id] {
					continue
				}
				a.forgetSession(id)
			}
			a.threadsVer.Set(a.threadsVer.Peek() + 1)
		})
	})
}

func (a *App) refreshNeedsYou(gen int, b Backend) {
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.needsSeq++
	seq := a.needsSeq
	a.run(func() {
		items, err := b.NeedsYou(ctx)
		a.post(func() {
			if a.live(gen) && seq == a.needsSeq && err == nil {
				a.needsYou.Set(items)
			}
		})
	})
}

func (a *App) refreshActive() {
	if a.backend == nil {
		return
	}
	gen, b := a.connGen, a.backend
	a.refreshSessions(gen, b)
	a.refreshNeedsYou(gen, b)
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	if th := a.threads[id]; th != nil {
		a.startStream(gen, b, th)
	}
}

func (a *App) startPoll(gen int, b Backend) {
	if !a.async || a.workCtx == nil {
		return
	}
	ctx := a.workCtx
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				a.post(func() {
					if a.live(gen) {
						a.refreshSessions(gen, b)
						a.refreshNeedsYou(gen, b)
					}
				})
			}
		}
	}()
}

func (a *App) activeThread() *SessionThread {
	return a.threads[a.activeID.Get()]
}

func (a *App) selectSession(id string) {
	if id == "" {
		return
	}
	old := a.activeID.Peek()
	if old != id {
		if old != "" {
			a.drafts[old] = a.composer.Peek()
		}
		a.activeID.Set(id)
		a.composer.Set(a.drafts[id])
	}
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.inspector.Set(paneNone)
	a.approvalIn = map[string]*ui.Signal[string]{}
	a.inspSeq++
	a.ptySeq++
	a.gitSeq++
	a.filesSeq++
	a.gitDiffSeq++
	th := a.threads[id]
	if th == nil {
		th = NewSessionThread(protocol.SessionInfo{ID: id})
		a.threads[id] = th
	}
	a.threadView(id)
	if tv := a.views[id]; tv != nil {
		tv.Git.ConfirmDiscard.Set("")
	}
	if a.backend != nil {
		a.startStream(a.connGen, a.backend, th)
	}
}

func (a *App) startStream(gen int, b Backend, th *SessionThread) {
	if a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
	parent := a.workCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	a.streamSeq++
	seq := a.streamSeq
	a.stream = streamCtl{ctx: ctx, cancel: cancel, sid: th.Info.ID, seq: seq,
		replayDone: make(chan struct{})}
	a.replayAndStream(gen, b, th, ctx, seq)
}

func (a *App) replayAndStream(gen int, b Backend, th *SessionThread, sctx context.Context, sseq int) {
	sid := th.Info.ID
	done := a.stream.replayDone
	a.run(func() {
		res, err := b.Events(sctx, sid, th.LastSeq())
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != sid || a.stream.seq != sseq || sctx.Err() != nil {
				return
			}
			if err == nil {
				th.ApplyEvents(res.Events)
				a.syncThreadByID(sid)
			}
		})
		close(done)
		if sctx.Err() != nil || !a.async {
			return
		}
		go a.streamLoop(gen, b, th, sid, sctx, sseq)
	})
}

func (a *App) streamLoop(gen int, b Backend, th *SessionThread, sid string, ctx context.Context, sseq int) {
	backoff := 200 * time.Millisecond
	for {
		_, err := b.StreamEvents(ctx, sid, th.LastSeq(), func(ev protocol.Event) {
			a.post(func() {
				if a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq && ctx.Err() == nil {
					th.ApplyEvent(ev)
					a.syncThreadByID(sid)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if err != nil && ctx.Err() == nil && a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq {
				a.connErr.Set(err.Error())
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff *= 2; backoff > 3*time.Second {
				backoff = 3 * time.Second
			}
		}
	}
}

func (a *App) forgetSession(id string) {
	delete(a.threads, id)
	delete(a.views, id)
	delete(a.drafts, id)
	a.closeSessionTerminals(id)
	if a.activeID.Peek() != id {
		return
	}
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.composer.Set("")
	a.streamSeq++
	if a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
	a.inspSeq++
	a.ptySeq++
	a.gitSeq++
	a.filesSeq++
	a.gitDiffSeq++
}

func (a *App) createSession() {
	b := a.backend
	if b == nil {
		a.connErr.Set("connect to a daemon first")
		return
	}
	gen := a.connGen
	agent := protocol.AgentPi
	if a.agentSel.Peek() == 1 {
		agent = protocol.AgentAgy
	}
	req := protocol.CreateSessionRequest{Agent: agent, Cwd: strings.TrimSpace(a.cwdIn.Peek())}
	if a.manualAppr.Peek() {
		req.ApprovalMode = protocol.ApprovalManual
	}
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		info, err := b.CreateSession(ctx, req)
		a.post(func() {
			if !a.live(gen) {
				return
			}
			if err != nil {
				a.connErr.Set(err.Error())
				return
			}
			list := append([]protocol.SessionInfo(nil), a.sessions.Peek()...)
			list = append(list, info)
			a.sessionsSeq++
			a.sessions.Set(list)
			a.threads[info.ID] = NewSessionThread(info)
			a.selectSession(info.ID)
		})
	})
}

func (a *App) deleteSession(id string) {
	b := a.backend
	if b == nil {
		return
	}
	gen := a.connGen
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		err := b.DeleteSession(ctx, id)
		a.post(func() {
			if !a.live(gen) || err != nil {
				return
			}
			a.forgetSession(id)
			list := a.sessions.Peek()
			out := make([]protocol.SessionInfo, 0, len(list))
			for _, si := range list {
				if si.ID != id {
					out = append(out, si)
				}
			}
			a.sessionsSeq++
			a.sessions.Set(out)
		})
	})
}

func (a *App) sendPrompt() {
	text := strings.TrimSpace(a.composer.Peek())
	id := a.activeID.Peek()
	th := a.threads[id]
	if text == "" || id == "" || th == nil || a.backend == nil {
		return
	}
	running := th.Info.Status == protocol.StatusRunning
	gen := a.connGen
	b := a.backend
	a.composer.Set("")
	a.drafts[id] = ""
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		err := b.SendPrompt(ctx, id, text, running)
		a.post(func() {
			if err != nil && a.live(gen) {
				a.connErr.Set(err.Error())
			}
		})
	})
}

func (a *App) abortActive() {
	if a.backend == nil || a.activeID.Peek() == "" {
		return
	}
	gen, id := a.connGen, a.activeID.Peek()
	b := a.backend
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		err := b.Abort(ctx, id)
		a.post(func() {
			if err != nil && a.live(gen) {
				a.connErr.Set(err.Error())
			}
		})
	})
}

func (a *App) sendKeys(keys string) {
	if a.backend == nil || a.activeID.Peek() == "" {
		return
	}
	gen, id := a.connGen, a.activeID.Peek()
	b := a.backend
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		err := b.SendKeys(ctx, id, keys)
		a.post(func() {
			if err != nil && a.live(gen) {
				a.connErr.Set(err.Error())
			}
		})
	})
}

func (a *App) approvalSignal(id string) *ui.Signal[string] {
	if s, ok := a.approvalIn[id]; ok {
		return s
	}
	s := ui.NewSignal("")
	a.approvalIn[id] = s
	return s
}

func (a *App) resolveApproval(req *protocol.ApprovalRequest, dec protocol.ResolveApprovalRequest) {
	if a.backend == nil || req == nil {
		return
	}
	gen := a.connGen
	reqID := req.ID
	b := a.backend
	a.approvalSignal(reqID).Set("")
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		err := b.ResolveApproval(ctx, reqID, dec)
		a.post(func() {
			if err != nil && a.live(gen) {
				a.connErr.Set(err.Error())
			}
		})
	})
}

func (a *App) openPane(p inspectorPane) chan struct{} {
	if a.inspector.Peek() == p && !a.sheetOpen.Peek() {
		a.inspector.Set(paneNone)
		done := make(chan struct{})
		close(done)
		return done
	}
	a.inspector.Set(p)
	a.sheetPane.Set(p)
	a.sheetOpen.Set(false)
	return a.loadPane(p)
}

func (a *App) openSheet(p inspectorPane) chan struct{} {
	a.sheetPane.Set(p)
	a.sheetOpen.Set(true)
	a.drawerOpen.Set(false)
	return a.loadPane(p)
}

// loadPane dispatches a pane load and returns a channel closed once
// the load's completion callback has been queued (synchronous mode
// closes it before returning). Tests use it as a deterministic barrier
// for stale-load rejection; production callers ignore it.
func (a *App) loadPane(p inspectorPane) chan struct{} {
	done := make(chan struct{})
	b := a.backend
	id := a.activeID.Peek()
	th := a.threads[id]
	if b == nil || id == "" || th == nil {
		close(done)
		return done
	}
	gen := a.connGen
	briefID := th.Info.BriefID
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	tv := a.threadView(id)
	if p == paneGit {
		a.gitSeq++
		tv.Git.Busy.Set(true)
		tv.Git.Err.Set("")
		tv.Git.ConfirmDiscard.Set("")
		tv.Git.Patch.Set(nil)
		a.gitDiffSeq++
		a.loadGitPane(gen, id, tv, a.gitSeq, ctx, done)
		return done
	}
	if p == paneFiles {
		a.filesSeq++
		tv.Files.Busy.Set(true)
		tv.Files.Err.Set("")
		a.loadFilesPane(gen, id, tv, a.filesSeq, ctx, done)
		return done
	}
	if p == paneBrief && briefID == "" {
		a.inspSeq++
		tv.Brief.Set(nil)
		tv.PaneErr.Set("No brief for this session")
		close(done)
		return done
	}
	isPTY := p == panePTY
	var pseq int
	var snapBase int64
	if isPTY {
		a.ptySeq++
		pseq = a.ptySeq
		// A snapshot event may land while the REST call is in flight;
		// only deliver when the thread's snapshot is still the one this
		// request was issued against.
		snapBase = th.SnapshotSeq
	} else {
		a.inspSeq++
		pseq = a.inspSeq
	}
	a.run(func() {
		var (
			diff  *protocol.WorkspaceDiff
			brief *protocol.Brief
			snap  string
			perr  error
		)
		switch p {
		case paneDiff:
			d, err := b.Diff(ctx, id)
			diff, perr = &d, err
		case paneBrief:
			if briefID == "" {
				close(done)
				return
			}
			br, err := b.GetBrief(ctx, briefID)
			brief, perr = &br, err
		case panePTY:
			snap, perr = b.Snapshot(ctx, id)
		}
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != id {
				return
			}
			if isPTY {
				if a.ptySeq != pseq || th.SnapshotSeq != snapBase {
					return
				}
				tv.SnapErr.Set("")
				if perr != nil && ctx.Err() == nil {
					tv.SnapErr.Set(perr.Error())
					return
				}
				tv.SnapshotSeq = th.SnapshotSeq
				tv.Snapshot.Set(snap)
				return
			}
			if a.inspSeq != pseq {
				return
			}
			tv.PaneErr.Set("")
			if perr != nil && ctx.Err() == nil {
				tv.PaneErr.Set(perr.Error())
				return
			}
			switch p {
			case paneDiff:
				tv.Diff.Set(diff)
			case paneBrief:
				tv.Brief.Set(brief)
			}
		})
		close(done)
	})
	return done
}

// --- view ---

// View is the window's view. It runs once; everything that changes is
// bound to a signal.
func (a *App) View() {
	c := ui.Current()
	a.ctx = c
	a.startOnce.Do(func() { c.Post(a.Start) })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return Wide(c.Size().Get().Width) }, a.wideView, a.narrowView)
	})
}

func (a *App) wideView() {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.ScrollView().Style(s.Width(260), s.Height(s.Fill), s.Padding(10),
			s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(a.sidebarContent)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			a.chatPane(true)
		})
		ui.Show(func() bool {
			return a.inspector.Get() != paneNone && a.activeID.Get() != ""
		}, func() {
			ui.Column().Style(s.Width(func() float32 {
				if ui.Current().Size().Get().Width >= 960 {
					return 360
				}
				return 300
			}), s.Height(s.Fill), s.Padding(10), s.Gap(8),
				s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.DynamicOn(a.inspector.Get, func(p inspectorPane) { a.inspectorView(p) })
			})
		})
	})
}

func (a *App) narrowView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.narrowTopBar()
		ui.Box().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.chatPane(false)
		})
	})
	mobileDrawer(a)
	mobileSheet(a)
}

func (a *App) narrowTopBar() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(6),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Button("☰").OnClick(func() { a.drawerOpen.Set(true) })
			ui.Text(func() string { return a.activeTitle() }).Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.Textf("!%d", ui.NewMemo(func() int { return len(a.needsYou.Get()) })).Style(s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
			a.modeButtons()
			a.paneButtons(true)
		})
	})
}

func (a *App) modeButtons() {
	ui.Show(func() bool { return a.activeID.Get() != "" }, func() {
		ws := a.activeWorkspace()
		if ws == nil {
			return
		}
		ui.Button("Chat").OnClick(func() { a.SetTerminalMode(a.activeID.Peek(), 0) })
		ui.Button("Terminal").OnClick(func() { a.SetTerminalMode(a.activeID.Peek(), 1) })
	})
}

func (a *App) paneButtons(narrow bool) {
	open := func(p inspectorPane) {
		if narrow {
			a.openSheet(p)
		} else {
			a.openPane(p)
		}
	}
	ui.Button("Diff").OnClick(func() { open(paneDiff) })
	ui.Button("Git").OnClick(func() { open(paneGit) })
	ui.Button("Files").OnClick(func() { open(paneFiles) })
	ui.Button("Brief").OnClick(func() { open(paneBrief) })
	ui.Dynamic(func() {
		a.threadsVer.Get()
		id := a.activeID.Get()
		th := a.threads[id]
		if th != nil && th.Info.Agent == protocol.AgentAgy {
			ui.Button("PTY").OnClick(func() { open(panePTY) })
		}
	})
	ui.Button("✕").OnClick(func() { a.deleteSession(a.activeID.Peek()) })
}

func (a *App) chatPane(wide bool) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.chatHeader(wide)
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				a.chatBody()
				return
			}
			ws := a.terminalWorkspace(id)
			ui.DynamicOn(ws.Mode.Get, func(mode int) {
				if mode == 1 {
					a.terminalBody()
					return
				}
				a.chatBody()
			})
		})
	})
}

func (a *App) chatHeader(wide bool) {
	if !wide {
		// The narrow top bar already carries the title and mode/pane
		// controls; rendering them again would duplicate the phone header.
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Gap(6),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return a.activeTitle() }).Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.Text(func() string {
				a.threadsVer.Get()
				th := a.activeThread()
				if th == nil {
					return ""
				}
				return th.StatusLine()
			}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
			if wide {
				a.modeButtons()
				a.paneButtons(false)
			}
		})
	})
}

func (a *App) activeTitle() string {
	a.threadsVer.Get()
	id := a.activeID.Get()
	if id == "" {
		return "Amate"
	}
	th := a.threads[id]
	if th == nil {
		return id
	}
	return sessionTitle(th.Info)
}

func sessionTitle(info protocol.SessionInfo) string {
	if info.Name != "" {
		return info.Name
	}
	if info.ID != "" {
		return fmt.Sprintf("%s @ %s", info.Agent, info.ID)
	}
	return "session"
}

func (a *App) statusBadge(st protocol.SessionStatus) string {
	switch st {
	case protocol.StatusRunning:
		return "●"
	case protocol.StatusNeedsYou:
		return "!"
	case protocol.StatusDone:
		return "✓"
	case protocol.StatusError:
		return "✗"
	case protocol.StatusStopped:
		return "◌"
	default:
		return "○"
	}
}

func (a *App) agentBadge(k protocol.AgentKind) string {
	if k == protocol.AgentAgy {
		return "[agy]"
	}
	return "[pi]"
}

// activeWorkspace returns the selected session's terminal workspace,
// creating it lazily on the UI thread.
func (a *App) activeWorkspace() *TerminalWorkspace {
	id := a.activeID.Peek()
	if id == "" {
		return nil
	}
	return a.terminalWorkspace(id)
}
