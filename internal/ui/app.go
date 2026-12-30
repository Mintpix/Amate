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
	"sync/atomic"
	"time"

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
	// composerEl is the live text area of the active composer, used to
	// insert a newline at the caret from the touch New line button.
	composerEl     *ui.TextAreaElement
	approvalIn     map[string]*ui.Signal[string]
	approvalForms  map[string]*approvalFormState
	approvalReason map[string]*ui.Signal[string]
	// Queue editing and message fork state (Node 1).
	queueEditID    *ui.Signal[string]
	queueEditText  *ui.Signal[string]
	queueErr       *ui.Signal[string]
	forkOpen       *ui.Signal[bool]
	forkSeq        *ui.Signal[int64]
	forkText       *ui.Signal[string]
	forkErr        *ui.Signal[string]
	forkBusy       *ui.Signal[bool]
	agentSel       *ui.Signal[int]
	manualAppr     *ui.Signal[bool]
	newAgentSel    *ui.Signal[int]
	newManualAppr  *ui.Signal[bool]
	newSessName    *ui.Signal[string]
	newSessSummary *ui.Signal[string]
	newSessHandoff *ui.Signal[bool]
	newSessWT      *ui.Signal[bool]
	newSessBranch  *ui.Signal[string]
	newSessBaseRef *ui.Signal[string]
	newSessErr     *ui.Signal[string]
	newSessBusy    *ui.Signal[bool]
	newSessSeq     int
	newSessCancel  context.CancelFunc
	newSessDone    chan struct{} // optional test seam: closed after create post is queued

	connErr        *ui.Signal[string]
	persistErr     *ui.Signal[string] // a save that failed after a live connect
	actionErr      *ui.Signal[string] // persistent core-operation failure
	actionCanRetry *ui.Signal[bool]
	actionRetry    func()
	testOpDone     chan struct{}      // optional test seam consumed by next callError
	actionScope    string             // operation key owning actionErr/actionRetry
	opSeq          map[string]int     // per-scope request generation
	sessionSeq     int                // bumped on active-session switch
	connDetail     *ui.Signal[string] // expandable technical detail
	connState      *ui.Signal[string] // "setup" | "connecting" | "offline" | "online"
	hostHealth     *ui.Signal[string] // "unknown" | "healthy" | "unreachable"
	authState      *ui.Signal[string] // "unknown" | "ok" | "rejected"
	streamState    *ui.Signal[string] // "idle" | "live" | "reconnecting" | "failed"
	hostName       *ui.Signal[string] // display name of the active host
	connectedURL   *ui.Signal[string] // URL of the current successful connection
	online         *ui.Signal[bool]
	changeQueued   atomic.Bool
	healthChecking atomic.Bool
	eventsForGen   int
	eventsDisabled bool
	eventsLive     bool
	loopGen        int
	lastPoll       time.Time
	lastDraftFlush time.Time
	connTick       time.Duration
	connActivePoll time.Duration
	connIdlePoll   time.Duration
	connHealthTick time.Duration
	readSeenID     string
	readSeenY      float32
	readSavedID    string
	readSavedY     float32
	sessionsErr    *ui.Signal[string]
	needsErr       *ui.Signal[string]
	sessions       *ui.Signal[[]protocol.SessionInfo]
	needsYou       *ui.Signal[[]protocol.NeedsYouItem]
	activeID       *ui.Signal[string]
	threadsVer     *ui.Signal[int]

	sessionsSeq int
	needsSeq    int

	historyOpen          *ui.Signal[bool]
	historyQuery         *ui.Signal[string]
	historyList          *ui.Signal[[]protocol.SessionInfo]
	historyBusy          *ui.Signal[bool]
	historyErr           *ui.Signal[string]
	historyMore          *ui.Signal[bool]
	historyLoading       *ui.Signal[bool]
	completionItems      *ui.Signal[[]string]
	completionIndex      *ui.Signal[int]
	completionWatch      bool
	completionFiles      []string
	shortcutSigs         map[string]*ui.Signal[ui.KeyShortcut]
	shortcutRev          *ui.Signal[int]
	pendingImages        *ui.Signal[[]protocol.ImageAttachment]
	imageRev             *ui.Signal[int]
	imagePreview         *ui.Signal[imagePreviewState]
	imagePreviewOpen     *ui.Signal[bool]
	imageCache           *imageCache
	imageLoading         map[string]bool
	imageErr             map[string]bool
	imageToken           map[string]int
	imageInflight        map[string]context.CancelFunc
	imageSeq             int
	imageSem             chan struct{}
	imageWG              sync.WaitGroup
	handoff              *ui.Signal[handoffStatus]
	handoffSnap          *handoffSnapshot
	handoffCancel        context.CancelFunc
	handoffSeq           int
	handoffPrepare       func(context.Context, handoffRequest) (handoffPlan, error)
	onPickImages         func() ([]PickedImage, error)
	editorNameIn         *ui.Signal[string]
	editorCmdIn          *ui.Signal[string]
	fmOpenIn             *ui.Signal[string]
	fmRevealIn           *ui.Signal[string]
	openAtLogin          *ui.Signal[bool]
	keepServerRun        *ui.Signal[bool]
	adminNotice          *ui.Signal[string]
	editorsVer           *ui.Signal[int]
	onOpenAtLogin        func(bool)
	onRestartServer      func()
	onKeepServer         func(bool)
	historySeq           int
	retainedHistory      map[string]bool
	resumeContextMissing map[string]bool
	historyReplayReady   map[string]bool

	paletteOpen  *ui.Signal[bool]
	paletteQuery *ui.Signal[string]
	paletteIndex *ui.Signal[int]

	// Workspace lifecycle dialogs: create, clone, rename, pin, open in.
	wsDialogOpen       *ui.Signal[bool]
	quitPrompt         *ui.Signal[bool]
	quitReason         *ui.Signal[string]
	stopConfirm        *ui.Signal[bool]
	stopConfirmID      *ui.Signal[string]
	stopConfirmName    *ui.Signal[string]
	onQuit             func()
	wsCloneURL         *ui.Signal[string]
	wsCloneParent      *ui.Signal[string]
	wsMkdirName        *ui.Signal[string]
	wsMkdirParent      *ui.Signal[string]
	wsBusy             *ui.Signal[bool]
	wsErr              *ui.Signal[string]
	wsRenameOpen       *ui.Signal[bool]
	wsRenameTarget     *ui.Signal[config.WorkspaceConfig]
	wsRenameIn         *ui.Signal[string]
	wsRenameErr        *ui.Signal[string]
	wsOpenInOpen       *ui.Signal[bool]
	wsOpenInTarget     *ui.Signal[config.WorkspaceConfig]
	wsOpenInErr        *ui.Signal[string]
	wsOpenInVer        *ui.Signal[int]
	wsOpenInBusy       *ui.Signal[bool]
	wsOpenTargets      []protocol.OpenTarget
	dirReturnWS        bool
	dirStartOverride   string
	settingsSearch     *ui.Signal[string]
	settingsFocusLabel *ui.Signal[string]

	drawerOpen *ui.Signal[bool]
	sheetOpen  *ui.Signal[bool]
	sheetPane  *ui.Signal[inspectorPane]
	inspector  *ui.Signal[inspectorPane]

	// Shell state: theme mode, dialogs, and the split sizes.
	darkMode       *ui.Signal[bool]
	connectDlg     *ui.Signal[bool]
	newSessDlg     *ui.Signal[bool]
	leftOpen       *ui.Signal[bool]
	sidebarWidth   *ui.Signal[float32]
	inspWidth      *ui.Signal[float32]
	paneLayout     *ui.Signal[config.PaneLayout]
	layoutSplitPct *ui.Signal[float32]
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
	// Sidebar workspace folders + directory browser.
	hostKey        *ui.Signal[string]
	memWorkspaces  []config.WorkspaceConfig
	workspacesVer  *ui.Signal[int]
	sidebarGrouped *ui.Signal[bool]
	showNeedsYou   *ui.Signal[bool]
	sessionsVer    *ui.Signal[int]
	sidebarMeta    map[string]string
	dirOpen        *ui.Signal[bool]
	dirPath        *ui.Signal[string]
	dirEntry       *ui.Signal[string]
	dirParent      *ui.Signal[string]
	dirFilter      *ui.Signal[string]
	dirErr         *ui.Signal[string]
	dirMode        *ui.Signal[int] // 0 = workspace folder, 1 = session cwd
	dirLoading     *ui.Signal[bool]
	dirReady       *ui.Signal[bool]
	dirEntries     *ui.Signal[[]protocol.DirEntry]
	dirRoots       *ui.Signal[[]protocol.DirRoot]
	dirSeq         int
	dirDirty       bool // the user edited the path field after the load began
	dirReturnNew   bool
	dirLastDone    chan struct{}
	dirTarget      string

	// Settings form state: isolated edit/add form + list version.
	hostNameIn    *ui.Signal[string]
	hostFormName  *ui.Signal[string]
	hostFormURL   *ui.Signal[string]
	hostFormToken *ui.Signal[string]
	hostsVer      *ui.Signal[int]
	editHostID    *ui.Signal[string]
	hostFormErr   *ui.Signal[string]
	hostTest      *ui.Signal[string]
	hostTestErr   *ui.Signal[bool]
	themeSel      *ui.Signal[int]
	themeName     *ui.Signal[string]
	themeKey      *ui.Signal[int]
	currentScheme string
	density       string
	densitySel    *ui.Signal[int]
	fontSel       *ui.Signal[int]
	// Agents settings: host diagnostics + executable overrides.
	hostInfo        *ui.Signal[*protocol.HostInfo]
	hostInfoErr     *ui.Signal[string]
	hostInfoSeq     int
	skillInfo       *ui.Signal[protocol.SkillStatus]
	skillBusy       *ui.Signal[bool]
	skillInstalling *ui.Signal[bool]
	skillErr        *ui.Signal[string]
	skillNotice     *ui.Signal[string]
	skillSeq        int
	// In-app updater state (title-bar pill + Settings -> About).
	updater            AppUpdater
	autoUpdateCheck    *ui.Signal[bool]
	updateBusy         *ui.Signal[bool]
	updateErr          *ui.Signal[string]
	updateInfo         *ui.Signal[*UpdateInfo]
	updateState        *ui.Signal[string]
	updateProgress     *ui.Signal[string]
	updateRolledBack   *ui.Signal[string]
	startedUpdateCheck bool
	updateCheckSeq     int
	piPathIn           *ui.Signal[string]
	agentPathMsg       *ui.Signal[string]
	agentPathOK        *ui.Signal[bool]
	agyPathIn          *ui.Signal[string]
	onAgentPathsChange func(pi, agy string)
	onNotify           func(id, title, body string)
	notifiedStatus     map[string]protocol.SessionStatus
	pendingOpenSession string
	pendingOpenHost    string
	notifySeq          int
	notifyLookupQueued chan struct{}
	// restoredFor is the connection generation whose last-conversation
	// restore already ran.
	restoredFor int
	// reconnecting drives a quiet banner while the active stream is
	// auto-retrying; reconnectGrace is how many failed attempts pass
	// before an actionable error card replaces the banner.
	reconnecting   *ui.Signal[bool]
	reconnectGrace int
	// fontSizeSel is the persisted content zoom choice (12..18); the
	// view applies it as a zoom factor.
	fontSizeSel *ui.Signal[float32]
	languageSel *ui.Signal[int]
	// preferredLanguages supplies the OS preferred language tags; first run
	// follows them until the user explicitly picks a language.
	preferredLanguages func() []string
	// advancedOpen reveals rare settings sections inside Connections.
	advancedOpen *ui.Signal[bool]
	// Extended preference signals (v0.2.10): code/terminal font size,
	// reduced motion, composer/chat defaults, sidebar badges, cwd policy
	// and reset/feedback state.
	codeFontSel      *ui.Signal[float32]
	reduceMotion     *ui.Signal[bool]
	notificationsOn  *ui.Signal[bool]
	sendShortcutSel  *ui.Signal[int]
	autoScroll       *ui.Signal[bool]
	expandThinking   *ui.Signal[bool]
	expandTools      *ui.Signal[bool]
	showProgress     *ui.Signal[bool]
	showBranchStatus *ui.Signal[bool]
	cwdStrategySel   *ui.Signal[int]
	customCwdIn      *ui.Signal[string]
	termShellIn      *ui.Signal[string]
	termFontIn       *ui.Signal[string]
	optionAsMeta     *ui.Signal[bool]
	copyOnSelect     *ui.Signal[bool]
	resetArmed       *ui.Signal[bool]
	settingsNotice   *ui.Signal[string]
	hostTesting      *ui.Signal[string]
	hostInfoBusy     *ui.Signal[bool]
	// settingsDensityScroll centers the selected density choice after
	// a live reflow so the control never jumps out of view on phones.
	settingsDensityScroll bool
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

	// Node 3: resumable transfers and loopback port forwards.
	onPickUploadFile   func() (string, error)
	onPickDownloadDest func(string) (string, error)
	transferCancels    map[string]context.CancelFunc
	transferOwners     map[string]transferOwner
	transferLocal      map[string]string
	transferDest       map[string]string
	forwardTargetIn    *ui.Signal[string]
	forwardLocalIn     *ui.Signal[string]
	forwardErr         *ui.Signal[string]
	forwards           *ui.Signal[[]protocol.LoopbackStatus]
	forwardControls    map[string]loopbackControl
	portForwardsOpen   *ui.Signal[bool]

	runConfigCancel  context.CancelFunc
	runConfigSession string
	runConfigSeq     int

	// Node 5: host integration and privacy.
	proxyModeSel         *ui.Signal[int]
	proxyURLIn           *ui.Signal[string]
	proxyErr             *ui.Signal[string]
	proxyNotice          *ui.Signal[string]
	sshHosts             *ui.Signal[[]config.SSHHostRecord]
	sshErr               *ui.Signal[string]
	sshBusy              *ui.Signal[bool]
	sshHint              *ui.Signal[string]
	sshDiscover          func() ([]SSHHostCandidate, error)
	pendingSSH           *config.SSHHostRecord
	keepAwake            *ui.Signal[bool]
	keepAwakeErr         *ui.Signal[string]
	keepAwakeProvider    func() (func(), error)
	keepAwakeRelease     func()
	keepAwakeHeld        bool
	keepAwakeInitialized bool
	keepAwakeApplying    bool
	keepAwakeRollback    bool
	appLockApplying      bool
	appLockEnabled       *ui.Signal[bool]
	appLocked            *ui.Signal[bool]
	privacyOnBackground  *ui.Signal[bool]
	autoLockIn           *ui.Signal[string]
	privacyMask          *ui.Signal[bool]
	appLockBusy          *ui.Signal[bool]
	appLockErr           *ui.Signal[string]
	appLockCtrl          AppLockController
	appActive            bool
	appLockSeq           int
	idleTime             func() time.Duration
	contentProtect       func(bool)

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
	a := &App{
		md:                   markdown.Options{WrapCode: true},
		daemonURLIn:          ui.NewSignal(""),
		endpointIn:           ui.NewSignal(""),
		tokenIn:              ui.NewSignal(""),
		cwdIn:                ui.NewSignal(""),
		composer:             ui.NewSignal(""),
		pendingImages:        ui.NewSignalFunc([]protocol.ImageAttachment(nil), nil),
		imageRev:             ui.NewSignal(0),
		imagePreview:         ui.NewSignal(imagePreviewState{}),
		imagePreviewOpen:     ui.NewSignal(false),
		imageCache:           newImageCache(imageCacheDefaultEntries, imageCacheDefaultBytes),
		imageLoading:         map[string]bool{},
		imageErr:             map[string]bool{},
		imageToken:           map[string]int{},
		imageInflight:        map[string]context.CancelFunc{},
		imageSem:             make(chan struct{}, imageMaxConcurrentFetches),
		handoff:              ui.NewSignal(handoffStatus{}),
		approvalIn:           map[string]*ui.Signal[string]{},
		approvalForms:        map[string]*approvalFormState{},
		approvalReason:       map[string]*ui.Signal[string]{},
		queueEditID:          ui.NewSignal(""),
		queueEditText:        ui.NewSignal(""),
		queueErr:             ui.NewSignal(""),
		forkOpen:             ui.NewSignal(false),
		forkSeq:              ui.NewSignal(int64(0)),
		forkText:             ui.NewSignal(""),
		forkErr:              ui.NewSignal(""),
		forkBusy:             ui.NewSignal(false),
		agentSel:             ui.NewSignal(0),
		manualAppr:           ui.NewSignal(false),
		newAgentSel:          ui.NewSignal(0),
		newManualAppr:        ui.NewSignal(false),
		newSessName:          ui.NewSignal(""),
		newSessSummary:       ui.NewSignal(""),
		newSessHandoff:       ui.NewSignal(false),
		newSessWT:            ui.NewSignal(false),
		newSessBranch:        ui.NewSignal(""),
		newSessBaseRef:       ui.NewSignal(""),
		newSessErr:           ui.NewSignal(""),
		newSessBusy:          ui.NewSignal(false),
		connErr:              ui.NewSignal(""),
		persistErr:           ui.NewSignal(""),
		actionErr:            ui.NewSignal(""),
		actionCanRetry:       ui.NewSignal(false),
		connDetail:           ui.NewSignal(""),
		connState:            ui.NewSignal("setup"),
		hostHealth:           ui.NewSignal("unknown"),
		authState:            ui.NewSignal("unknown"),
		streamState:          ui.NewSignal("idle"),
		hostName:             ui.NewSignal(""),
		connectedURL:         ui.NewSignal(""),
		online:               ui.NewSignal(false),
		sessionsErr:          ui.NewSignal(""),
		needsErr:             ui.NewSignal(""),
		sessions:             ui.NewSignalFunc([]protocol.SessionInfo(nil), nil),
		sessionsVer:          ui.NewSignal(0),
		sidebarMeta:          map[string]string{},
		historyOpen:          ui.NewSignal(false),
		historyQuery:         ui.NewSignal(""),
		historyList:          ui.NewSignalFunc([]protocol.SessionInfo(nil), nil),
		historyBusy:          ui.NewSignal(false),
		historyErr:           ui.NewSignal(""),
		historyMore:          ui.NewSignal(false),
		historyLoading:       ui.NewSignal(false),
		completionItems:      ui.NewSignalFunc([]string(nil), nil),
		completionIndex:      ui.NewSignal(0),
		retainedHistory:      map[string]bool{},
		resumeContextMissing: map[string]bool{},
		historyReplayReady:   map[string]bool{},
		paletteOpen:          ui.NewSignal(false),
		paletteQuery:         ui.NewSignal(""),
		paletteIndex:         ui.NewSignal(0),
		wsDialogOpen:         ui.NewSignal(false),
		quitPrompt:           ui.NewSignal(false),
		quitReason:           ui.NewSignal(""),
		stopConfirm:          ui.NewSignal(false),
		stopConfirmID:        ui.NewSignal(""),
		stopConfirmName:      ui.NewSignal(""),
		wsCloneURL:           ui.NewSignal(""),
		wsCloneParent:        ui.NewSignal(""),
		wsMkdirName:          ui.NewSignal(""),
		wsMkdirParent:        ui.NewSignal(""),
		wsBusy:               ui.NewSignal(false),
		wsErr:                ui.NewSignal(""),
		wsRenameOpen:         ui.NewSignal(false),
		wsRenameTarget:       ui.NewSignal(config.WorkspaceConfig{}),
		wsRenameIn:           ui.NewSignal(""),
		wsRenameErr:          ui.NewSignal(""),
		wsOpenInOpen:         ui.NewSignal(false),
		wsOpenInTarget:       ui.NewSignal(config.WorkspaceConfig{}),
		wsOpenInErr:          ui.NewSignal(""),
		wsOpenInVer:          ui.NewSignal(0),
		wsOpenInBusy:         ui.NewSignal(false),
		settingsSearch:       ui.NewSignal(""),
		settingsFocusLabel:   ui.NewSignal(""),
		needsYou:             ui.NewSignalFunc([]protocol.NeedsYouItem(nil), nil),
		activeID:             ui.NewSignal(""),
		threadsVer:           ui.NewSignal(0),
		drawerOpen:           ui.NewSignal(false),
		sheetOpen:            ui.NewSignal(false),
		sheetPane:            ui.NewSignal(paneNone),
		inspector:            ui.NewSignal(paneNone),
		darkMode:             ui.NewSignal(true),
		connectDlg:           ui.NewSignal(false),
		newSessDlg:           ui.NewSignal(false),
		leftOpen:             ui.NewSignal(true),
		sidebarWidth:         ui.NewSignal(float32(240)),
		inspWidth:            ui.NewSignal(float32(320)),
		paneLayout:           ui.NewSignal(config.DefaultPaneLayout()),
		layoutSplitPct:       ui.NewSignal(float32(50)),
		winSize:              ui.NewSignal(ui.Size{}),
		settingsOpen:         ui.NewSignal(false),
		settingsTab:          ui.NewSignal(0),
		offlineDetail:        ui.NewSignal(false),
		hostKey:              ui.NewSignal(""),
		workspacesVer:        ui.NewSignal(0),
		sidebarGrouped:       ui.NewSignal(true),
		showNeedsYou:         ui.NewSignal(true),
		dirOpen:              ui.NewSignal(false),
		dirPath:              ui.NewSignal(""),
		dirEntry:             ui.NewSignal(""),
		dirParent:            ui.NewSignal(""),
		dirFilter:            ui.NewSignal(""),
		dirErr:               ui.NewSignal(""),
		dirMode:              ui.NewSignal(0),
		dirLoading:           ui.NewSignal(false),
		dirReady:             ui.NewSignal(false),
		dirEntries:           ui.NewSignalFunc([]protocol.DirEntry(nil), nil),
		dirRoots:             ui.NewSignalFunc([]protocol.DirRoot(nil), nil),
		hostNameIn:           ui.NewSignal(""),
		hostFormName:         ui.NewSignal(""),
		hostFormURL:          ui.NewSignal(""),
		hostFormToken:        ui.NewSignal(""),
		hostsVer:             ui.NewSignal(0),
		editHostID:           ui.NewSignal(""),
		hostFormErr:          ui.NewSignal(""),
		themeSel:             ui.NewSignal(0),
		themeName:            ui.NewSignal("graphite"),
		themeKey:             ui.NewSignal(0),
		density:              "comfortable",
		densitySel:           ui.NewSignal(0),
		fontSel:              ui.NewSignal(2),
		hostTest:             ui.NewSignal(""),
		hostTestErr:          ui.NewSignal(false),
		hostInfo:             ui.NewSignal(&protocol.HostInfo{}),
		hostInfoErr:          ui.NewSignal(""),
		piPathIn:             ui.NewSignal(""),
		agentPathMsg:         ui.NewSignal(""),
		agentPathOK:          ui.NewSignal(false),
		agyPathIn:            ui.NewSignal(""),
		fontSizeSel:          ui.NewSignal(float32(14)),
		onboardErr:           ui.NewSignal(""),
		reconnecting:         ui.NewSignal(false),
		reconnectGrace:       5,
		advancedOpen:         ui.NewSignal(false),
		connTick:             time.Second,
		connActivePoll:       5 * time.Second,
		connIdlePoll:         30 * time.Second,
		connHealthTick:       10 * time.Second,
		threads:              map[string]*SessionThread{},
		views:                map[string]*ThreadView{},
		drafts:               map[string]string{},
		termWS:               map[string]*TerminalWorkspace{},
		transferCancels:      map[string]context.CancelFunc{},
		transferOwners:       map[string]transferOwner{},
		transferLocal:        map[string]string{},
		transferDest:         map[string]string{},
		forwardTargetIn:      ui.NewSignal(""),
		forwardLocalIn:       ui.NewSignal(""),
		forwardErr:           ui.NewSignal(""),
		forwards:             ui.NewSignalFunc([]protocol.LoopbackStatus(nil), nil),
		forwardControls:      map[string]loopbackControl{},
		portForwardsOpen:     ui.NewSignal(false),
	}
	a.initPreferenceSignals()
	a.initShortcutSignals()
	a.initAdminSignals()
	a.initSkillSignals()
	a.initUpdateSignals()
	a.initNode5Signals()
	a.md.Theme = a.buildMarkdownTheme()
	a.md.CodeBlock = a.markdownCodeBlock
	return a
}

// Wide reports the split layout at tablet and desktop widths.
func Wide(width float32) bool { return width >= narrowBelow }

func (a *App) SetBackend(b Backend) { a.backend = b }

// SetPreferredLanguagesSource supplies system preferred language tags
// (from the host app) for first-run language detection.
func (a *App) SetPreferredLanguagesSource(fn func() []string) {
	a.preferredLanguages = fn
}

// SetConfigStore attaches the persisted settings/hosts store. Headless
// tests leave it nil: no saved hosts, nothing written to disk.
func (a *App) SetConfigStore(s *config.Store) {
	a.cfgStore = s
	if s == nil {
		return
	}
	// Apply persisted appearance up front; the View binds later.
	key := s.ThemeName()
	sc, _ := applyThemeScheme(key)
	a.currentScheme = key
	a.themeName.Set(key)
	a.darkMode.Set(sc.Dark)
	a.themeSel.Set(themeSchemeIndex(key))
	density := s.Density()
	a.density = density
	a.densitySel.Set(densityIndex(density))
	side, insp := s.PaneWidths()
	a.sidebarWidth.Set(side)
	a.inspWidth.Set(insp)
	layout := s.PaneLayout()
	a.paneLayout.Set(layout)
	a.layoutSplitPct.Set(layout.Ratio * 100)
	fs := s.FontSize()
	a.fontSizeSel.Set(fs)
	a.sidebarGrouped.Set(s.SidebarGrouped())
	a.showNeedsYou.Set(s.ShowNeedsYou())
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
	agent, approval := s.AgentDefaults()
	if agent == "agy" {
		a.agentSel.Set(1)
	}
	a.manualAppr.Set(approval == "manual")
	pi, agy := s.AgentPaths()
	a.piPathIn.Set(pi)
	a.agyPathIn.Set(agy)
	// Keep the font selector in step so its first watcher fire reasserts
	// the loaded value instead of stomping it; 12..18 maps to 0..6.
	idx := min(max(int(fs-12), 0), 6)
	a.fontSel.Set(idx)
	a.loadExtendedPrefs(s)
	a.loadAutoUpdatePref(s)
	a.loadNode5Settings(s)
	a.reloadHosts()
}

func themeSchemeIndex(key string) int {
	for i, sc := range themeSchemeList() {
		if sc.Key == key {
			return i
		}
	}
	return 0
}

// applyTheme switches the live scheme: mutate package surface colors,
// rebuild static styles, update the window palette, persist (when a
// storeKey is supplied), then bump themeKey so the view tree repaints.
func (a *App) applyTheme(storeKey, canonical string) {
	sc, ok := applyThemeScheme(canonical)
	if !ok {
		return
	}
	a.currentScheme = sc.Key
	a.themeName.Set(sc.Key)
	a.themeSel.Set(themeSchemeIndex(sc.Key))
	a.darkMode.Set(sc.Dark)
	a.md.Theme = a.buildMarkdownTheme()
	if a.ctx != nil {
		a.ctx.SetTheme(themeForScheme(sc, a.density))
	}
	if storeKey != "" {
		a.cfgSave(func(s *config.Store) error { return s.SetTheme(storeKey) })
	}
	if a.onThemeChange != nil {
		a.onThemeChange(sc.Dark)
	}
	if a.themeKey != nil {
		a.themeKey.Set(a.themeKey.Peek() + 1)
	}
}

// applyDensity rebuilds the window theme spacing and repaints.
func (a *App) applyDensity(density string) {
	if density != "compact" && density != "spacious" {
		density = "comfortable"
	}
	if a.density == density {
		return
	}
	a.density = density
	a.densitySel.Set(densityIndex(density))
	a.cfgSave(func(s *config.Store) error { return s.SetDensity(density) })
	sc, _ := findThemeScheme(a.currentScheme)
	if a.ctx != nil {
		a.ctx.SetTheme(themeForScheme(sc, density))
	}
	if a.settingsOpen != nil && a.settingsTab != nil &&
		a.settingsOpen.Peek() && a.settingsTab.Peek() == 1 {
		a.settingsDensityScroll = true
	}
	if a.themeKey != nil {
		a.themeKey.Set(a.themeKey.Peek() + 1)
	}
}

// densitySize picks a density-aware metric so switching density changes
// real row heights and gaps, not just the persisted setting.
func (a *App) densitySize(comfortable, compact float32) float32 {
	switch a.density {
	case "compact":
		return compact
	case "spacious":
		return comfortable*1.15 + 1
	default:
		return comfortable
	}
}

// SetOnAgentPathsChange registers the desktop host callback that applies
// persisted pi/agy overrides to the in-process Local daemon.
func (a *App) SetOnAgentPathsChange(fn func(pi, agy string)) { a.onAgentPathsChange = fn }

// SetOnNotify registers the platform callback used to show a desktop
// notification for a background session that needs attention.
func (a *App) SetOnNotify(fn func(id, title, body string)) { a.onNotify = fn }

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

// SetOnOpenAtLogin registers the host hook applying the start-at-login
// preference.
func (a *App) SetOnOpenAtLogin(fn func(bool)) { a.onOpenAtLogin = fn }

// SetOnRestartServer registers the host hook restarting the local daemon.
func (a *App) SetOnRestartServer(fn func()) { a.onRestartServer = fn }

// SetOnKeepServerRunning registers the host hook applying the keep-server
// preference, restarting the local daemon in detached or in-process mode.
func (a *App) SetOnKeepServerRunning(fn func(bool)) { a.onKeepServer = fn }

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

// UpdateLocalEndpoint swaps the built-in Local endpoint after the
// desktop host restarts the in-process daemon (agent path overrides).
// If the window was connected to the old Local endpoint it re-dials the
// new one; a remote connection is left untouched.
func (a *App) UpdateLocalEndpoint(url, token string) {
	old := a.localURL
	a.localURL, a.localToken = url, token
	if old != "" && url != "" && a.isConnectedURL(old) && !a.closed {
		a.connectAs(connectReq{intent: intentLocal, name: localHostName, url: url, token: token})
	}
}

// localAvailable reports whether a built-in Local host exists.
func (a *App) localAvailable() bool { return a.localURL != "" }

// LocalAvailable reports whether this build has a built-in local daemon.
func (a *App) LocalAvailable() bool { return a.localURL != "" }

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

// nextOpSeq advances one operation scope's generation so an older
// callback can never overwrite a newer request or retry.
func (a *App) nextOpSeq(scope string) int {
	if a.opSeq == nil {
		a.opSeq = map[string]int{}
	}
	a.opSeq[scope]++
	return a.opSeq[scope]
}

// showActionError records a core-operation failure in the persistent
// workspace notice; retry (when non-nil) keeps the failed operation
// available without making the user retype or reselect anything, and
// scope lets later actions invalidate a retry that is no longer valid.
func (a *App) showActionError(msg, scope string, retry func()) {
	a.actionScope = scope
	a.actionRetry = retry
	a.actionCanRetry.Set(retry != nil)
	a.actionErr.Set(msg)
}

// clearActionError dismisses the workspace operation notice.
func (a *App) clearActionError() {
	a.actionScope = ""
	a.actionRetry = nil
	a.actionCanRetry.Set(false)
	a.actionErr.Set("")
}

// clearActionErrorScope clears the notice only when it still belongs to
// scope, so a successful recovery cannot erase a newer unrelated error.
func (a *App) clearActionErrorScope(scope string) {
	if scope != "" && a.actionScope == scope {
		a.clearActionError()
	}
}

// callError runs a fire-and-forget backend call off the UI thread and
// surfaces failures as a persistent workspace notice with Retry scoped
// to the operation; valid (when non-nil) drops late callbacks after the
// target session/request is gone, and onSuccess runs before the scoped
// notice is cleared.
func (a *App) callError(gen int, label, scope string, valid func() bool, call func(context.Context) error, retry func(), onSuccess func(), onFail func(error)) {
	a.callErrorHandled(gen, label, scope, valid, call, retry, onSuccess, func(err error) bool {
		if onFail != nil {
			onFail(err)
		}
		return false
	})
}

// callErrorHandled is callError with a classifier hook: when onFail
// returns true the failure was fully handled (for example a graceful
// recovery state was shown) and no raw operation error strip is set.
func (a *App) callErrorHandled(gen int, label, scope string, valid func() bool, call func(context.Context) error, retry func(), onSuccess func(), onFail func(error) bool) {
	ctx := a.workCtxOrBG()
	seq := a.nextOpSeq(scope)
	// A fresh ordinary invocation supersedes the previous failed retry
	// for this same operation.
	if a.actionScope == scope {
		a.clearActionError()
	}
	var err error
	done := a.testOpDone
	a.testOpDone = nil
	a.guardedDone(gen, done, func() { err = call(ctx) }, func() bool {
		if a.opSeq[scope] != seq {
			return false
		}
		return valid == nil || valid()
	}, func() {
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			if onSuccess != nil {
				onSuccess()
			}
			a.clearActionErrorScope(scope)
			return
		}
		if onFail != nil && onFail(err) {
			return
		}
		a.showActionError(label+": "+err.Error(), scope, retry)
	})
}

func (a *App) Close() {
	if a.closed {
		return
	}
	// Keep the unsent text of the visible conversation across a quit.
	a.persistActiveDraft()
	a.saveReadingPosition(a.activeID.Peek())
	a.closed = true
	a.connGen++
	a.releaseKeepAwake()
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
	a.cancelImageFetches()
	a.cancelHandoffOnReset()
	a.cancelTransfersAndForwards()
	a.cancelRunConfig(false)
	a.releaseKeepAwake()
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
	a.applyInitialKeepAwake()
	a.maybeAutoCheckUpdates()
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
