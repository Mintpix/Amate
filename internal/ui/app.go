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
	"sync"

	"amate/internal/protocol"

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
	endpointIn         *ui.Signal[string]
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

	// Condr shell state: theme mode, dialogs, and the split sizes.
	darkMode     *ui.Signal[bool]
	connectDlg   *ui.Signal[bool]
	newSessDlg   *ui.Signal[bool]
	leftOpen     *ui.Signal[bool]
	sidebarWidth *ui.Signal[float32]
	inspWidth    *ui.Signal[float32]
	// winSize mirrors the window's DIP size so non-view code can
	// read it (the inspector's sidebar auto-collapse).
	winSize *ui.Signal[ui.Size]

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
		daemonURLIn:  ui.NewSignal("http://127.0.0.1:7777"),
		endpointIn:   ui.NewSignal("http://127.0.0.1:7777"),
		tokenIn:      ui.NewSignal(""),
		cwdIn:        ui.NewSignal(""),
		composer:     ui.NewSignal(""),
		approvalIn:   map[string]*ui.Signal[string]{},
		agentSel:     ui.NewSignal(0),
		manualAppr:   ui.NewSignal(false),
		connErr:      ui.NewSignal(""),
		online:       ui.NewSignal(false),
		sessionsErr:  ui.NewSignal(""),
		sessions:     ui.NewSignalFunc([]protocol.SessionInfo(nil), nil),
		needsYou:     ui.NewSignalFunc([]protocol.NeedsYouItem(nil), nil),
		activeID:     ui.NewSignal(""),
		threadsVer:   ui.NewSignal(0),
		drawerOpen:   ui.NewSignal(false),
		sheetOpen:    ui.NewSignal(false),
		sheetPane:    ui.NewSignal(paneNone),
		inspector:    ui.NewSignal(paneNone),
		darkMode:     ui.NewSignal(true),
		connectDlg:   ui.NewSignal(false),
		newSessDlg:   ui.NewSignal(false),
		leftOpen:     ui.NewSignal(true),
		sidebarWidth: ui.NewSignal(float32(248)),
		inspWidth:    ui.NewSignal(float32(320)),
		winSize:      ui.NewSignal(ui.Size{}),
		threads:      map[string]*SessionThread{},
		views:        map[string]*ThreadView{},
		drafts:       map[string]string{},
		termWS:       map[string]*TerminalWorkspace{},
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
	a.endpointIn.Set(url)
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

// workCtxOrBG returns the app work context, or Background when no
// session work is running yet (e.g. before the first connect).
func (a *App) workCtxOrBG() context.Context {
	if a.workCtx != nil {
		return a.workCtx
	}
	return context.Background()
}

// guarded runs work off the UI thread, then posts apply on the UI
// thread only while the app is still live for conn generation gen
// AND fresh reports the request is still current (caller passes a
// closure checking seq/activeID/etc; nil means "always"). This is
// the shared boilerplate for every background load — the apply owns
// its own error handling. Delegates to guardedDone with no channel.
func (a *App) guarded(gen int, work func(), fresh func() bool, apply func()) {
	a.guardedDone(gen, nil, work, fresh, apply)
}

// guardedDone is guarded plus a done channel closed on the WORKER
// right after apply is queued — the historical close(done)
// after-post ordering that pane-load callers rely on to bound
// their waits without requiring a UI frame.
func (a *App) guardedDone(gen int, done chan struct{}, work func(), fresh func() bool, apply func()) {
	a.run(func() {
		work()
		a.post(func() {
			if !a.live(gen) || (fresh != nil && !fresh()) {
				return
			}
			apply()
		})
		if done != nil {
			close(done)
		}
	})
}

// callError runs a fire-and-forget backend call off the UI thread and
// surfaces only real errors (live gen, non-nil) on connErr.
func (a *App) callError(gen int, call func(context.Context) error) {
	ctx := a.workCtxOrBG()
	var err error
	a.guarded(gen, func() { err = call(ctx) }, nil, func() {
		if err != nil {
			a.connErr.Set(err.Error())
		}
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
