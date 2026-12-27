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
	"strings"
	"sync"

	"amate/internal/config"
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
	lastReq            connectReq // the request behind the in-flight/latest dial
	localURL           string     // built-in Local (This Machine) endpoint, desktop only
	localToken         string
	endpointIn         *ui.Signal[string]
	connGen            int
	started            bool
	closed             bool
	liveWindow         bool
	async              bool
	ctx                *ui.Context
	startOnce          sync.Once
	// onHealthPosted is an optional test seam called with the dial
	// generation right after its Health result was enqueued on the UI
	// thread: a per-Health completion barrier, no global state.
	onHealthPosted func(gen int)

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

	connErr      *ui.Signal[string]
	persistErr   *ui.Signal[string] // a save that failed after a live connect
	connDetail   *ui.Signal[string] // expandable technical detail
	connState    *ui.Signal[string] // "setup" | "connecting" | "offline" | "online"
	hostName     *ui.Signal[string] // display name of the active host
	connectedURL *ui.Signal[string] // URL of the current successful connection
	online       *ui.Signal[bool]
	sessionsErr  *ui.Signal[string]
	sessions     *ui.Signal[[]protocol.SessionInfo]
	needsYou     *ui.Signal[[]protocol.NeedsYouItem]
	activeID     *ui.Signal[string]
	threadsVer   *ui.Signal[int]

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

	// cfgStore is the persisted settings/hosts store (nil in headless
	// tests = memory-only behavior: no saved hosts, no writes).
	cfgStore *config.Store
	// onThemeChange notifies the host (main.go) to switch the native
	// window appearance when the in-app theme toggles.
	onThemeChange func(dark bool)
	// settingsOpen shows the Settings page instead of the workspace.
	settingsOpen *ui.Signal[bool]
	settingsTab  *ui.Signal[int]
	// offlineDetail expands the technical detail on the offline card.
	offlineDetail *ui.Signal[bool]
	// Settings form state: isolated edit/add form + list version.
	hostNameIn    *ui.Signal[string]
	hostFormName  *ui.Signal[string]
	hostFormURL   *ui.Signal[string]
	hostFormToken *ui.Signal[string]
	hostsVer      *ui.Signal[int]
	editHostID    *ui.Signal[string]
	hostFormErr   *ui.Signal[string]
	themeSel      *ui.Signal[int]
	fontSel       *ui.Signal[int]
	// fontSizeSel is the persisted content zoom choice (12..18); the
	// view applies it as a zoom factor.
	fontSizeSel *ui.Signal[float32]
	// onboardErr is the short human-readable connect failure shown
	// inside the first-run card (never the sidebar).
	onboardErr *ui.Signal[string]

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
		daemonURLIn:   ui.NewSignal(""),
		endpointIn:    ui.NewSignal(""),
		tokenIn:       ui.NewSignal(""),
		cwdIn:         ui.NewSignal(""),
		composer:      ui.NewSignal(""),
		approvalIn:    map[string]*ui.Signal[string]{},
		agentSel:      ui.NewSignal(0),
		manualAppr:    ui.NewSignal(false),
		connErr:       ui.NewSignal(""),
		persistErr:    ui.NewSignal(""),
		connDetail:    ui.NewSignal(""),
		connState:     ui.NewSignal("setup"),
		hostName:      ui.NewSignal(""),
		connectedURL:  ui.NewSignal(""),
		online:        ui.NewSignal(false),
		sessionsErr:   ui.NewSignal(""),
		sessions:      ui.NewSignalFunc([]protocol.SessionInfo(nil), nil),
		needsYou:      ui.NewSignalFunc([]protocol.NeedsYouItem(nil), nil),
		activeID:      ui.NewSignal(""),
		threadsVer:    ui.NewSignal(0),
		drawerOpen:    ui.NewSignal(false),
		sheetOpen:     ui.NewSignal(false),
		sheetPane:     ui.NewSignal(paneNone),
		inspector:     ui.NewSignal(paneNone),
		darkMode:      ui.NewSignal(true),
		connectDlg:    ui.NewSignal(false),
		newSessDlg:    ui.NewSignal(false),
		leftOpen:      ui.NewSignal(true),
		sidebarWidth:  ui.NewSignal(float32(248)),
		inspWidth:     ui.NewSignal(float32(320)),
		winSize:       ui.NewSignal(ui.Size{}),
		settingsOpen:  ui.NewSignal(false),
		settingsTab:   ui.NewSignal(0),
		offlineDetail: ui.NewSignal(false),
		hostNameIn:    ui.NewSignal(""),
		hostFormName:  ui.NewSignal(""),
		hostFormURL:   ui.NewSignal(""),
		hostFormToken: ui.NewSignal(""),
		hostsVer:      ui.NewSignal(0),
		editHostID:    ui.NewSignal(""),
		hostFormErr:   ui.NewSignal(""),
		themeSel:      ui.NewSignal(0),
		fontSel:       ui.NewSignal(1),
		fontSizeSel:   ui.NewSignal(float32(14)),
		onboardErr:    ui.NewSignal(""),
		threads:       map[string]*SessionThread{},
		views:         map[string]*ThreadView{},
		drafts:        map[string]string{},
		termWS:        map[string]*TerminalWorkspace{},
	}
}

// Wide reports the split layout at tablet and desktop widths.
func Wide(width float32) bool { return width >= narrowBelow }

func (a *App) SetBackend(b Backend) { a.backend = b }

// SetConfigStore attaches the persisted settings/hosts store. Headless
// tests leave it nil: no saved hosts, nothing written to disk.
func (a *App) SetConfigStore(s *config.Store) {
	a.cfgStore = s
	if s == nil {
		return
	}
	// Apply persisted appearance up front; the View binds later.
	a.darkMode.Set(s.Theme() != "light")
	side, insp := s.PaneWidths()
	a.sidebarWidth.Set(side)
	a.inspWidth.Set(insp)
	fs := s.FontSize()
	a.fontSizeSel.Set(fs)
	// Keep the settings selectors in step so their first watcher fire
	// reasserts the loaded value instead of stomping it. fontSel is
	// display-only; out-of-range stored sizes keep their real value.
	if a.darkMode.Peek() {
		a.themeSel.Set(0)
	} else {
		a.themeSel.Set(1)
	}
	idx := int(fs - 13)
	if idx < 0 {
		idx = 0
	}
	if idx > 3 {
		idx = 3
	}
	a.fontSel.Set(idx)
	a.reloadHosts()
}

// cfg returns the store, or nil.
func (a *App) cfg() *config.Store { return a.cfgStore }

// cfgSave runs a config mutation; a write failure surfaces once as a
// quiet amber notice (persistErr) instead of vanishing silently.
func (a *App) cfgSave(fn func(*config.Store) error) {
	const msg = "Settings could not be saved — they'll reset on restart"
	if s := a.cfg(); s != nil {
		if err := fn(s); err != nil {
			a.persistErr.Set(msg)
		}
	}
}

// SetOnThemeChange registers a hook fired on the UI thread whenever
// the in-app theme toggles — main.go uses it for the native window
// appearance (a no-op on headless/Android where SetSource is absent).
func (a *App) SetOnThemeChange(fn func(dark bool)) { a.onThemeChange = fn }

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
	// The env/test token stays transient — it is never pre-filled into
	// the settings/first-run form where it could be re-saved or shown.
}

// SetLocalEndpoint registers the built-in Local (This Machine) host —
// the desktop's in-process amated. Mobile never calls this.
func (a *App) SetLocalEndpoint(url, token string) {
	a.localURL, a.localToken = url, token
}

// localAvailable reports whether a built-in Local host exists.
func (a *App) localAvailable() bool { return a.localURL != "" }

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
	// Resolve which host to dial. Priority: explicit AMATE_DAEMON_URL
	// env (transient — never written to the config), then the saved
	// active host (re-select on success), otherwise stay unconfigured —
	// the first-run card asks; nothing auto-dials a default address.
	if url := strings.TrimSpace(a.connURL); url != "" {
		// connURL/connToken hold the env/test endpoint — the form
		// (tokenIn) deliberately never sees that token.
		a.connectAs(connectReq{
			intent: intentTransient,
			url:    url,
			token:  a.connToken,
		})
		return
	}
	if s := a.cfg(); s != nil {
		if h, ok := s.ActiveHost(); ok {
			a.connectAs(connectReq{
				intent: intentHost,
				hostID: h.ID,
				name:   h.Name,
				url:    h.URL,
				token:  h.Token,
			})
			return
		}
	}
	// Nothing configured: the desktop's built-in Local host connects
	// on first run — zero config, online out of the box. Mobile has
	// no local daemon and lands on the first-run card instead.
	if a.localAvailable() {
		a.connectAs(connectReq{
			intent: intentLocal,
			name:   localHostName,
			url:    a.localURL,
			token:  a.localToken,
		})
		return
	}
	a.connState.Set("setup")
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
