package ui

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// seedSettingsApp boots a desktop-like Local connection with optional
// config/backend mutations before View→Start.
func seedSettingsApp(t *testing.T, setup func(*config.Store, *mockBackend)) (*App, *mockBackend, *config.Store, string, *ui.Tester) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle, Branch: "main"}}
	m.hostInfo = protocol.HostInfo{
		OS: "linux", Arch: "amd64", HomeDir: "/home", DefaultRoot: "/home",
		PiPath: "/usr/local/bin/pi", PiFound: true, PiIsShim: true, PiShimResolved: true,
		AgyPath: "/opt/agy/bin/agy", AgyFound: true,
	}
	if setup != nil {
		setup(store, m)
	}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint("http://127.0.0.1:51234", "loctok")
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) >= 1 })
	return a, m, store, path, tt
}

// Settings has seven left-nav sections; Appearance switches all five
// persisted schemes live, density and 12–18 font size.
func TestSettingsFiveSectionsAndAppearancePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	m := newMock()
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })

	click(t, tt, "Settings")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Connections") && textsHave(tt, "Appearance") &&
			textsHave(tt, "Agents") && textsHave(tt, "Sidebar") && textsHave(tt, "About")
	})
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return textsHave(tt, "Theme: Midnight") })
	for _, name := range []string{"Graphite", "Midnight", "Paper", "Catppuccin Latte"} {
		if !textsHave(tt, name) {
			t.Fatalf("theme %q missing: %v", name, tt.Texts())
		}
	}
	click(t, tt, "Theme: Midnight")
	waitUI(t, tt, func() bool {
		return a.themeName.Peek() == "midnight" && config.OpenPath(path).ThemeName() == "midnight"
	})
	sc, _ := findThemeScheme("midnight")
	if chromeColor != sc.Chrome || deepTerminalBg != sc.TerminalBg {
		t.Fatalf("live scheme globals not applied: chrome=%v want %v", chromeColor, sc.Chrome)
	}
	click(t, tt, "Compact")
	waitUI(t, tt, func() bool { return a.density == "compact" && config.OpenPath(path).Density() == "compact" })
	click(t, tt, "17")
	waitUI(t, tt, func() bool { return a.fontSizeSel.Peek() == 17 && config.OpenPath(path).FontSize() == 17 })

	click(t, tt, "Theme: Paper")
	waitUI(t, tt, func() bool {
		return a.themeName.Peek() == "paper" && !a.darkMode.Peek() &&
			config.OpenPath(path).ThemeName() == "paper"
	})
	scrollSettingsToLabel(t, tt, "Theme: Catppuccin Latte")
	click(t, tt, "Theme: Catppuccin Latte")
	waitUI(t, tt, func() bool {
		return a.themeName.Peek() == "latte" && !a.darkMode.Peek() &&
			config.OpenPath(path).ThemeName() == "latte"
	})
	// Restart reads the persisted scheme, density and font size back.
	s2 := config.OpenPath(path)
	if s2.ThemeName() != "latte" || s2.Density() != "compact" || s2.FontSize() != 17 {
		t.Fatalf("persisted settings = %s/%s/%v", s2.ThemeName(), s2.Density(), s2.FontSize())
	}
	a2 := NewApp()
	a2.SetConfigStore(s2)
	if a2.themeName.Peek() != "latte" || a2.density != "compact" || a2.fontSizeSel.Peek() != 17 {
		t.Fatalf("restart app theme=%s density=%s font=%v", a2.themeName.Peek(), a2.density, a2.fontSizeSel.Peek())
	}
}

// Agents shows detected paths/badges, saves path overrides through the
// desktop callback, and persists default agent/approval choices.
func TestSettingsAgentsDetectionOverridesAndDefaults(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		if err := st.SetDefaultAgent("agy"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetApprovalMode("manual"); err != nil {
			t.Fatal(err)
		}
		mb.hostInfo.Warnings = []string{
			"pi: configured shim detail",
			"agy: trusted cmd.exe shim fallback",
		}
	})
	var gotPi, gotAgy string
	a.SetOnAgentPathsChange(func(pi, agy string) { gotPi, gotAgy = pi, agy })
	waitUI(t, tt, func() bool { return a.agentSel.Peek() == 1 && a.manualAppr.Peek() })

	click(t, tt, "Settings")
	click(t, tt, "Agents")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "/usr/local/bin/pi") && textsHave(tt, "/opt/agy/bin/agy") &&
			textsHave(tt, "shim resolved") && textsHave(tt, "found") &&
			textsHave(tt, "pi: configured shim detail") &&
			textsHave(tt, "agy: trusted cmd.exe shim fallback")
	})
	typeInto(t, tt, "pi executable override", `C:\Tools\pi.exe`)
	typeInto(t, tt, "agy executable override", `/opt/bin/agy`)
	click(t, tt, "Save agent paths")
	waitUI(t, tt, func() bool {
		pi, agy := store.AgentPaths()
		return pi == `C:\Tools\pi.exe` && agy == "/opt/bin/agy" &&
			gotPi == pi && gotAgy == agy
	})
	// Flip defaults through the real Settings controls.
	scrollSettingsToLabel(t, tt, "Default agent: pi")
	click(t, tt, "Default agent: pi")
	scrollSettingsToLabel(t, tt, "Manual approvals (default)")
	click(t, tt, "Manual approvals (default)")
	waitUI(t, tt, func() bool {
		agent, approval := store.AgentDefaults()
		return agent == "pi" && approval == "auto" && !a.manualAppr.Peek()
	})
}

// The About section shows version, host OS/arch, sanitized daemon
// status and connection mode; Connections can test a saved host.
func TestSettingsAboutAndSavedHostTest(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, nil)
	if appVersion == "" {
		t.Fatal("appVersion is empty")
	}
	click(t, tt, "Settings")
	click(t, tt, "About")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Amate "+appVersion) && textsHave(tt, "Host: linux/amd64") &&
			textsHave(tt, "Daemon: 127.0.0.1:7777 — healthy")
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	h, err := store.UpsertHost(config.HostConfig{Name: "box", URL: srv.URL, Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	_ = h
	a.reloadHosts()
	click(t, tt, "Connections")
	waitUI(t, tt, func() bool { return textsHave(tt, "Test box") })
	click(t, tt, "Test box")
	waitUI(t, tt, func() bool { return textsHave(tt, "box: Connected") })
	if got := a.hostTest.Peek(); !strings.Contains(got, "ms") {
		t.Fatalf("saved-host test result missing latency: %q", got)
	}
	if a.hostTestErr.Peek() {
		t.Fatal("successful host test was marked as an error")
	}
}

func TestSavedHostFailureFeedbackMarksErrorWithoutSecrets(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	h, err := store.UpsertHost(config.HostConfig{Name: "offline-box", URL: srv.URL, Token: "secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	a.reloadHosts()
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Test offline-box") })
	click(t, tt, "Test offline-box")
	waitUI(t, tt, func() bool {
		return a.hostTestErr.Peek() && strings.Contains(a.hostTest.Peek(), "offline-box: cannot reach")
	})
	got := a.hostTest.Peek()
	if strings.Contains(got, h.URL) || strings.Contains(got, h.Token) {
		t.Fatalf("host feedback leaked URL or token: %q", got)
	}
	if !textsHave(tt, got) {
		t.Fatalf("semantic host error feedback is not visible: %q", tt.Texts())
	}
}

// New-session Agent/approval choices are dialog-local drafts: temporary
// changes or Cancel never rewrite persisted defaults, while Create
// sends the chosen request values; reopening resets from saved defaults.
func TestNewSessionDraftDoesNotRewriteDefaults(t *testing.T) {
	a, m, store, path, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.dirs[""] = protocol.FSDirsResponse{Path: "/work", Parent: "",
			Roots:   []protocol.DirRoot{{Name: "Home", Path: "/work"}},
			Entries: []protocol.DirEntry{{Name: "repo", Path: "/work/repo", IsGit: true}}}
	})
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && textsHave(tt, "New session agent: agy") })
	click(t, tt, "New session agent: agy")
	click(t, tt, "Manual approvals")
	waitUI(t, tt, func() bool { return a.newAgentSel.Peek() == 1 && a.newManualAppr.Peek() })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
	agent, approval := store.AgentDefaults()
	diskAgent, diskApproval := config.OpenPath(path).AgentDefaults()
	if a.agentSel.Peek() != 0 || a.manualAppr.Peek() || agent != "pi" || approval != "auto" ||
		diskAgent != "pi" || diskApproval != "auto" {
		t.Fatalf("Cancel rewrote defaults: app=%d/%v store=%s/%s disk=%s/%s",
			a.agentSel.Peek(), a.manualAppr.Peek(), agent, approval, diskAgent, diskApproval)
	}
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	if a.newAgentSel.Peek() != 0 || a.newManualAppr.Peek() {
		t.Fatalf("reopened draft = %d/%v, want saved defaults pi/auto",
			a.newAgentSel.Peek(), a.newManualAppr.Peek())
	}
	click(t, tt, "New session agent: agy")
	click(t, tt, "Manual approvals")
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && !a.newSessDlg.Peek() && a.dirReady.Peek() })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && !a.dirOpen.Peek() })
	if a.newAgentSel.Peek() != 1 || !a.newManualAppr.Peek() {
		t.Fatalf("Browse round-trip lost draft: %d/%v", a.newAgentSel.Peek(), a.newManualAppr.Peek())
	}
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return len(m.createReqs) == 1 })
	req := m.createReqs[0]
	if req.Agent != protocol.AgentAgy || req.ApprovalMode != protocol.ApprovalManual {
		t.Fatalf("create request = %+v, want agy/manual", req)
	}
	agent, approval = store.AgentDefaults()
	diskAgent, diskApproval = config.OpenPath(path).AgentDefaults()
	if agent != "pi" || approval != "auto" || diskAgent != "pi" || diskApproval != "auto" ||
		a.agentSel.Peek() != 0 || a.manualAppr.Peek() {
		t.Fatalf("Create rewrote defaults: app=%d/%v store=%s/%s disk=%s/%s",
			a.agentSel.Peek(), a.manualAppr.Peek(), agent, approval, diskAgent, diskApproval)
	}
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	if a.newAgentSel.Peek() != 0 || a.newManualAppr.Peek() {
		t.Fatal("draft did not reset after submit")
	}
}

// Failed config writes must surface persistErr and must not invoke the
// desktop runtime callback (the Local daemon is not restarted).
func TestAgentPathSaveFailureDoesNotRestartRuntime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	m := newMock()
	m.hostInfo = protocol.HostInfo{OS: "linux", Arch: "amd64", PiPath: "/usr/bin/pi", PiFound: true}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint("http://127.0.0.1:51234", "loctok")
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	called := 0
	a.SetOnAgentPathsChange(func(string, string) { called++ })
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	typeInto(t, tt, "pi executable override", "/tmp/new-pi")
	typeInto(t, tt, "agy executable override", "/tmp/new-agy")
	click(t, tt, "Save agent paths")
	waitUI(t, tt, func() bool { return a.persistErr.Peek() != "" })
	waitUI(t, tt, func() bool { return textsHave(tt, "Could not save agent paths") })
	if called != 0 {
		t.Fatalf("runtime callback called %d times after failed persist", called)
	}
	if pi, agy := store.AgentPaths(); pi != "" || agy != "" {
		t.Fatalf("failed save published runtime paths %q/%q", pi, agy)
	}
}

// Compact density changes real rendered row height; Sidebar switches
// and reset widths apply immediately and persist through the store.
func TestSettingsDensityAndSidebarControls(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		mb.sessions[0].Status = protocol.StatusNeedsYou
		mb.needsYou = []protocol.NeedsYouItem{{SessionID: "s-1", SessionName: "Repo one",
			Agent: protocol.AgentPi, Status: protocol.StatusNeedsYou, Reason: "approval"}}
		if err := st.AddWorkspace(config.WorkspaceConfig{Host: "endpoint:http://127.0.0.1:7777", Path: "/repo", Name: "Repo"}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetPaneWidths(300, 400); err != nil {
			t.Fatal(err)
		}
	})
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Workspace: Repo") && textsHave(tt, "Session: Repo one") && textsHave(tt, "Needs you (1)")
	})
	before := findRect(t, tt, "Session: Repo one")
	click(t, tt, "Settings")
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return textsHave(tt, "Compact") })
	click(t, tt, "Compact")
	waitUI(t, tt, func() bool { return a.density == "compact" && store.Density() == "compact" })
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
	tt.Frame()
	compact := findRect(t, tt, "Session: Repo one")
	if compact.H >= before.H-2 {
		t.Fatalf("compact row height %.1f did not shrink from %.1f", compact.H, before.H)
	}

	click(t, tt, "Settings")
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool { return textsHave(tt, "Show Needs You section") })
	click(t, tt, "Show Needs You section")
	waitUI(t, tt, func() bool { return !a.showNeedsYou.Peek() && !store.ShowNeedsYou() })
	waitUI(t, tt, func() bool { return !textsHave(tt, "Needs you (1)") })
	click(t, tt, "Show Needs You section")
	waitUI(t, tt, func() bool { return a.showNeedsYou.Peek() && store.ShowNeedsYou() })
	waitUI(t, tt, func() bool { return textsHave(tt, "Needs you (1)") })
	click(t, tt, "Group sessions by Workspace (folder)")
	waitUI(t, tt, func() bool { return !a.sidebarGrouped.Peek() && !store.SidebarGrouped() })
	waitUI(t, tt, func() bool { return !textsHave(tt, "Workspace: Repo") })
	click(t, tt, "Group sessions by Workspace (folder)")
	waitUI(t, tt, func() bool { return a.sidebarGrouped.Peek() && store.SidebarGrouped() })
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: Repo") })

	if x := findRect(t, tt, "Sidebar width").X; x < 295 || x > 305 {
		t.Fatalf("sidebar divider x = %.1f, want ≈300", x)
	}
	click(t, tt, "Reset split widths")
	waitUI(t, tt, func() bool {
		side, insp := store.PaneWidths()
		return a.sidebarWidth.Peek() == 240 && a.inspWidth.Peek() == 320 && side == 240 && insp == 320
	})
	waitUI(t, tt, func() bool {
		x := findRect(t, tt, "Sidebar width").X
		return x >= 235 && x <= 245
	})
}

// Appearance and Chat preferences persist and take real effect: code
// font drives Markdown/editor sizing, spacious density changes metrics,
// Reduce Motion drives MyGo's motion preference, and the composer cards
// and progress strip follow persisted defaults.
func TestSettingsAppearanceChatPrefsPersistAndDriveBehavior(t *testing.T) {
	a, _, store, path, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		mb.sessions[0].Status = protocol.StatusRunning
		mb.sessions[0].Branch = "feat/x"
	})
	click(t, tt, "Settings")
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return textsHave(tt, "Increase code font") })
	scrollSettingsToLabel(t, tt, "Increase code font")
	click(t, tt, "Increase code font")
	scrollSettingsToLabel(t, tt, "Increase code font")
	click(t, tt, "Increase code font")
	waitUI(t, tt, func() bool {
		return a.codeFontSel.Peek() == 15 && store.CodeFontSize() == 15
	})
	if got := a.md.Theme.CodeSize; got != 15.0/14.0 {
		t.Fatalf("Markdown code size = %v, want 15/14", got)
	}
	st := a.fileEditorState(&protocol.FileReadResponse{Path: "main.go", Content: "package main"})
	if st.Font.Size != 15 {
		t.Fatalf("editor font size = %v, want 15", st.Font.Size)
	}
	// UI and code font sizes are independent: zooming the UI to 17 keeps
	// the displayed code size at the configured 15.
	scrollSettingsToLabel(t, tt, "17")
	click(t, tt, "17")
	waitUI(t, tt, func() bool { return a.fontSizeSel.Peek() == 17 && store.FontSize() == 17 })
	if want := float32(15.0 / 17.0); math.Abs(float64(a.md.Theme.CodeSize-want)) > 1e-4 {
		t.Fatalf("Markdown code size at UI17 = %v, want %v", a.md.Theme.CodeSize, want)
	}
	wantEditor := float32(15) * config.DefaultFontSize / 17
	if got := a.fileEditorState(&protocol.FileReadResponse{Path: "main.go", Content: "package main"}).Font.Size; math.Abs(float64(got-wantEditor)) > 1e-3 {
		t.Fatalf("editor font size at UI17 = %v, want %v", got, wantEditor)
	}
	if got := a.codeFontDIP(); math.Abs(float64(got-wantEditor)) > 1e-3 {
		t.Fatalf("terminal code DIP at UI17 = %v, want %v", got, wantEditor)
	}
	scrollSettingsToLabel(t, tt, "14")
	click(t, tt, "14")
	waitUI(t, tt, func() bool { return a.fontSizeSel.Peek() == 14 && store.FontSize() == 14 })
	scrollSettingsToLabel(t, tt, "Spacious")
	click(t, tt, "Spacious")
	waitUI(t, tt, func() bool { return a.density == "spacious" && store.Density() == "spacious" })
	if a.densitySize(40, 34) <= 40 {
		t.Fatalf("spacious density did not grow metrics: %v", a.densitySize(40, 34))
	}
	scrollSettingsToLabel(t, tt, "Reduce motion")
	click(t, tt, "Reduce motion")
	waitUI(t, tt, func() bool { return a.reduceMotion.Peek() && store.ReduceMotion() })
	if !a.ctx.Preferences().ReduceMotion {
		t.Fatal("Reduce Motion did not reach MyGo Context preferences")
	}
	click(t, tt, "Chat & Composer")
	waitUI(t, tt, func() bool { return textsHave(tt, "Send with Ctrl+Enter") })
	scrollSettingsToLabel(t, tt, "Send with Ctrl+Enter")
	click(t, tt, "Send with Ctrl+Enter")
	waitUI(t, tt, func() bool { return a.sendShortcutSel.Peek() == 1 && store.SendShortcut() == "ctrl-enter" })
	for _, label := range []string{
		"Auto-scroll to newest message",
		"Expand thinking cards by default",
		"Expand tool cards by default",
		"Show live progress strip while running",
	} {
		scrollSettingsToLabel(t, tt, label)
		click(t, tt, label)
	}
	waitUI(t, tt, func() bool {
		return !a.autoScroll.Peek() && a.expandThinking.Peek() && a.expandTools.Peek() &&
			!a.showProgress.Peek() && !store.AutoScroll() && store.ExpandThinking() &&
			store.ExpandTools() && !store.ShowProgress()
	})
	s2 := config.OpenPath(path)
	a2 := NewApp()
	a2.SetConfigStore(s2)
	if a2.codeFontSel.Peek() != 15 || a2.density != "spacious" || !a2.reduceMotion.Peek() ||
		a2.sendShortcutSel.Peek() != 1 || a2.autoScroll.Peek() || !a2.expandThinking.Peek() ||
		!a2.expandTools.Peek() || a2.showProgress.Peek() {
		t.Fatalf("restarted preferences = code=%v density=%s motion=%v shortcut=%d auto=%v think=%v tool=%v progress=%v",
			a2.codeFontSel.Peek(), a2.density, a2.reduceMotion.Peek(), a2.sendShortcutSel.Peek(),
			a2.autoScroll.Peek(), a2.expandThinking.Peek(), a2.expandTools.Peek(), a2.showProgress.Peek())
	}
}

func TestChatPreferencesTakeEffectInComposerThreadProgressAndSidebar(t *testing.T) {
	a, m, store, _, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		mb.sessions[0].Status = protocol.StatusRunning
		mb.sessions[0].Branch = "feat/x"
		_ = st.SetSendShortcut("ctrl-enter")
		_ = st.SetExpandThinking(true)
		_ = st.SetExpandTools(true)
		_ = st.SetShowProgress(false)
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	if textsHave(tt, "Waiting for the first token") {
		t.Fatal("progress strip rendered while Show progress was off")
	}
	click(t, tt, "Settings")
	click(t, tt, "Chat & Composer")
	waitUI(t, tt, func() bool { return textsHave(tt, "Show live progress strip while running") })
	click(t, tt, "Show live progress strip while running")
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool {
		return a.showProgress.Peek() && store.ShowProgress() && textsHave(tt, "Waiting for the first token")
	})
	focus(t, tt, "Message")
	typeInto(t, tt, "Message", "hello")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(m.prompts) != 0 {
		t.Fatalf("plain Enter sent while Ctrl+Enter mode was active: %v", m.prompts)
	}
	if a.composer.Peek() != "hello\n" {
		t.Fatalf("Enter in Ctrl+Enter mode = %q, want newline preserved", a.composer.Peek())
	}
	tt.Key(ui.Ctrl, ui.KeyEnter)
	waitUI(t, tt, func() bool { return len(m.prompts) == 1 })
	if a.composer.Peek() != "" {
		t.Fatalf("composer not cleared after Ctrl+Enter send: %q", a.composer.Peek())
	}
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 1, SessionID: "s-1", Type: protocol.EventThinkingDone, Thinking: "deep"})
	th.ApplyEvent(protocol.Event{Seq: 2, SessionID: "s-1", Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "read", ToolArgs: []byte(`{"path":"/x"}`)})
	a.syncThreadByID("s-1")
	tt.Frame()
	tv := a.threadView("s-1")
	seenThinking, seenTool := false, false
	for _, row := range tv.Rows.Peek() {
		switch row.Kind {
		case KindThinking:
			seenThinking = true
		case KindTool:
			seenTool = true
		default:
			continue
		}
		if !row.Expanded.Peek() {
			t.Fatalf("new %s row was not expanded by default", row.Kind)
		}
	}
	if !seenThinking || !seenTool {
		t.Fatalf("expected both thinking and tool rows, got thinking=%v tool=%v", seenThinking, seenTool)
	}
	click(t, tt, "Settings")
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool { return textsHave(tt, "Show branch and status badges") })
	click(t, tt, "Show branch and status badges")
	waitUI(t, tt, func() bool { return !a.showBranchStatus.Peek() && !store.ShowBranchStatus() })
	waitUI(t, tt, func() bool { return !textsHave(tt, "feat/x · running") })
	click(t, tt, "Show branch and status badges")
	waitUI(t, tt, func() bool {
		return a.showBranchStatus.Peek() && store.ShowBranchStatus() && textsHave(tt, "feat/x · running")
	})
}

func TestCwdPolicyPathResetAboutRestoreAndShortcuts(t *testing.T) {
	const hostKey = "endpoint:http://127.0.0.1:7777"
	a, _, store, path, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		_ = st.SetAgentPaths("/custom/pi", "/custom/agy")
		_ = st.SetCwdStrategy("last")
		_ = st.SetLastCwd(hostKey, "/last/proj")
		_ = st.SetTheme("light")
		_ = st.SetDensity("spacious")
		_ = st.SetCodeFontSize(16)
		_ = st.SetSendShortcut("ctrl-enter")
		_ = st.SetReduceMotion(true)
		mb.dirs[""] = protocol.FSDirsResponse{Path: "/home", Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}
	})
	var gotPi, gotAgy string
	a.SetOnAgentPathsChange(func(pi, agy string) { gotPi, gotAgy = pi, agy })
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	waitUI(t, tt, func() bool { return textsHave(tt, "Reset pi to default") })
	click(t, tt, "Reset pi to default")
	waitUI(t, tt, func() bool {
		pi, agy := store.AgentPaths()
		return pi == "" && agy == "/custom/agy" && gotPi == "" && gotAgy == "/custom/agy"
	})
	scrollSettingsToLabel(t, tt, "Custom")
	click(t, tt, "Custom")
	waitUI(t, tt, func() bool {
		strategy, _ := store.CwdStrategy()
		return a.cwdStrategySel.Peek() == 2 && strategy == "custom"
	})
	scrollSettingsToBottom(t, tt)
	typeInto(t, tt, "Custom working directory", "/typed/proj")
	waitUI(t, tt, func() bool {
		_, custom := store.CwdStrategy()
		return custom == "/typed/proj"
	})
	click(t, tt, "Close settings")
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/typed/proj" })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() && a.activeID.Peek() == "s-2" })
	if got := store.LastCwd(hostKey); got != "/typed/proj" {
		t.Fatalf("successful create did not record last cwd: %q", got)
	}
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	waitUI(t, tt, func() bool { return textsHave(tt, "Default working directory") })
	scrollSettingsToBottom(t, tt)
	click(t, tt, "Last directory")
	waitUI(t, tt, func() bool {
		strategy, _ := store.CwdStrategy()
		return a.cwdStrategySel.Peek() == 1 && strategy == "last"
	})
	click(t, tt, "Close settings")
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/typed/proj" })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
	click(t, tt, "Settings")
	click(t, tt, "About")
	scrollSettingsToLabel(t, tt, "Restore defaults")
	click(t, tt, "Restore defaults")
	waitUI(t, tt, func() bool { return a.resetArmed.Peek() })
	if store.Density() != "spacious" {
		t.Fatal("first Restore defaults click changed settings before confirmation")
	}
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.resetArmed.Peek() })
	scrollSettingsToLabel(t, tt, "Restore defaults")
	click(t, tt, "Restore defaults")
	waitUI(t, tt, func() bool { return a.resetArmed.Peek() })
	scrollSettingsToLabel(t, tt, "Confirm reset")
	click(t, tt, "Confirm reset")
	waitUI(t, tt, func() bool {
		return a.settingsNotice.Peek() == "Defaults restored" && store.Density() == "comfortable" &&
			store.CodeFontSize() == config.DefaultCodeFontSize && store.SendShortcut() == "enter" &&
			!store.ReduceMotion() && store.ThemeName() == "graphite" &&
			a.densitySel.Peek() == 1 && a.fontSizeSel.Peek() == config.DefaultFontSize &&
			a.codeFontSel.Peek() == config.DefaultCodeFontSize && a.themeName.Peek() == "graphite"
	})
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return textsHave(tt, "Theme: Graphite") })
	click(t, tt, "About")
	waitUI(t, tt, func() bool { return textsHave(tt, "Reset preferences") })
	if len(store.Hosts()) != 0 || len(store.Workspaces()) != 0 {
		t.Fatalf("restore defaults changed user data: hosts=%d ws=%d", len(store.Hosts()), len(store.Workspaces()))
	}
	if got := store.LastCwd(hostKey); got != "/typed/proj" {
		t.Fatalf("restore defaults dropped last cwd: %q", got)
	}
	pi, agy := store.AgentPaths()
	if pi != "" || agy != "" {
		t.Fatalf("restore defaults kept path overrides: %q %q", pi, agy)
	}
	if got := config.OpenPath(path).Density(); got != "comfortable" {
		t.Fatalf("disk density after reset = %q", got)
	}
	click(t, tt, "Shortcuts")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Keyboard shortcuts") && textsHave(tt, "Ctrl/Cmd + Enter") &&
			textsHave(tt, "Shift + Enter")
	})
	click(t, tt, "Close settings")
	tt.Key(ui.Cmd, ui.KeyComma)
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && a.settingsTab.Peek() == 0 })
	click(t, tt, "Close settings")
	tt.Key(ui.Cmd, ui.KeyN)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
}

func TestAutoScrollSettingDrivesIncomingEvents(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, func(st *config.Store, _ *mockBackend) {
		_ = st.SetAutoScroll(false)
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	th := a.threads["s-1"]
	for i := range 30 {
		seq := int64(i * 2)
		th.ApplyEvent(protocol.Event{Seq: seq + 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "question"})
		th.ApplyEvent(protocol.Event{Seq: seq + 2, SessionID: "s-1", Type: protocol.EventTextDone, Text: "answer"})
	}
	a.syncThreadByID("s-1")
	tt.Frame()
	tv := a.threadView("s-1")
	if tv.ChatScroll.MaxY() <= 12 || tv.ChatScroll.Y() > 12 {
		t.Fatalf("auto-scroll off should start at top: y=%v max=%v", tv.ChatScroll.Y(), tv.ChatScroll.MaxY())
	}
	yBefore := tv.ChatScroll.Y()
	th.ApplyEvent(protocol.Event{Seq: 900, SessionID: "s-1", Type: protocol.EventTextDone, Text: "late answer"})
	a.syncThreadByID("s-1")
	tt.Frame()
	tt.Frame()
	if math.Abs(float64(tv.ChatScroll.Y()-yBefore)) > 2 {
		t.Fatalf("auto-scroll off moved on new event: before=%v after=%v", yBefore, tv.ChatScroll.Y())
	}
	if _, ok := tt.Find("Scroll to bottom"); !ok {
		t.Fatal("scroll-to-bottom control missing when auto-scroll is off")
	}
	click(t, tt, "Settings")
	click(t, tt, "Chat & Composer")
	waitUI(t, tt, func() bool { return textsHave(tt, "Auto-scroll to newest message") })
	click(t, tt, "Auto-scroll to newest message")
	waitUI(t, tt, func() bool { return a.autoScroll.Peek() && store.AutoScroll() })
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool {
		tt.Frame()
		return !a.settingsOpen.Peek() && a.activeID.Peek() == "s-1"
	})
	th.ApplyEvent(protocol.Event{Seq: 901, SessionID: "s-1", Type: protocol.EventTextDone, Text: "newest answer"})
	a.syncThreadByID("s-1")
	waitUI(t, tt, func() bool {
		tt.Frame()
		return tv.ChatScroll.MaxY()-tv.ChatScroll.Y() <= 12
	})
}

func TestMobileSettingsHideUnavailablePathOverrides(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 844, true)
	openPhoneSettings(t, tt)
	click(t, tt, "Agents")
	waitUI(t, tt, func() bool {
		return a.settingsTab.Peek() == 2 && textsHave(tt, "Executable paths")
	})
	if textsHave(tt, "Path overrides") || textsHave(tt, "pi executable override") {
		t.Fatalf("mobile showed unavailable path override controls: %v", tt.Texts())
	}
	if _, ok := tt.Find("Executable paths"); !ok {
		t.Fatalf("mobile executable paths section missing: %v", tt.Texts())
	}
	click(t, tt, "Refresh detection")
	waitUI(t, tt, func() bool { return !a.hostInfoBusy.Peek() })
}

func TestPhoneNeedsYouToggleHidesTopBarAlertAndSidebarSection(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 844, true)
	if _, ok := tt.Find("Needs you"); !ok {
		t.Fatalf("phone top bar lacks Needs you alert: %v", tt.Texts())
	}
	openPhoneSettings(t, tt)
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool {
		return a.settingsTab.Peek() == 4 && textsHave(tt, "Show Needs You section")
	})
	click(t, tt, "Show Needs You section")
	waitUI(t, tt, func() bool { return !a.showNeedsYou.Peek() })
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool {
		tt.Frame()
		return !a.settingsOpen.Peek()
	})
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	if _, ok := tt.Find("Needs you"); ok {
		t.Fatal("phone top bar still shows Needs you after disabling")
	}
	openPhoneDrawer(t, tt)
	if textsHave(tt, "Needs you (") {
		t.Fatal("phone drawer still shows Needs you section after disabling")
	}
	click(t, tt, "Settings")
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool { return textsHave(tt, "Show Needs You section") })
	click(t, tt, "Show Needs You section")
	waitUI(t, tt, func() bool { return a.showNeedsYou.Peek() })
	click(t, tt, "Close settings")
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool {
		tt.Frame()
		_, ok := tt.Find("Needs you")
		return !a.settingsOpen.Peek() && ok
	})
	openPhoneDrawer(t, tt)
	waitUI(t, tt, func() bool { return textsHave(tt, "Needs you (") })
}

func TestSettingsShortcutRowsStayInsideDesktopAndPhone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  float32
		height float32
		phone  bool
	}{
		{name: "desktop", width: 1280, height: 800},
		{name: "phone", width: 390, height: 600, phone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, tt := seedShotApp(t, tc.width, tc.height, tc.phone)
			if tc.phone {
				openPhoneSettings(t, tt)
			} else {
				click(t, tt, "Settings")
			}
			click(t, tt, "Shortcuts")
			waitUI(t, tt, func() bool { return textsHave(tt, "Rebind shortcuts") })
			scrollSettingsToLabel(t, tt, "Rebind shortcuts")
			scrollSettingsToLabel(t, tt, "Reset shortcut")
			tt.Frame()
			reset := findRect(t, tt, "Reset shortcut")
			if !insideWindow(reset, tc.width, tc.height) || reset.H < 32 {
				t.Fatalf("shortcut reset out of bounds or below 32 DIP: %+v", reset)
			}
			var recorder ui.AccessInfo
			foundRecorder := false
			for _, item := range tt.AccessAll() {
				if item.Name == "Open Settings" && item.Focusable {
					recorder = item
					foundRecorder = true
					break
				}
			}
			if !foundRecorder || !insideWindow(recorder.Bounds, tc.width, tc.height) || recorder.Bounds.H < 32 {
				t.Fatalf("shortcut recorder out of bounds or below 32 DIP: %+v found=%v", recorder, foundRecorder)
			}
		})
	}
}

func assertPhoneSettingsNavTargets(t *testing.T, tt *ui.Tester, width, height float32) {
	t.Helper()
	for _, sec := range settingsSections {
		r, ok := tt.Find(sec.title)
		if !ok || !insideWindow(r, width, height) || r.H < 32 {
			t.Fatalf("settings nav %q is missing, clipped or below 32 DIP: %+v ok=%v", sec.title, r, ok)
		}
	}
}

func TestPhoneSettingsNavTouchTargetsAt390x600(t *testing.T) {
	_, _, tt := seedShotApp(t, 390, 600, true)
	openPhoneSettings(t, tt)
	assertPhoneSettingsNavTargets(t, tt, 390, 600)
}

func TestPhoneSettingsNavTouchTargetsAtFont18Spacious(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 600, true)
	openPhoneSettings(t, tt)
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool {
		tt.Frame()
		return a.settingsTab.Peek() == 1 && textsHave(tt, "Theme: Graphite")
	})
	scrollSettingsToLabel(t, tt, "Spacious")
	click(t, tt, "Spacious")
	waitUI(t, tt, func() bool {
		return a.densitySel.Peek() == 2 && a.density == "spacious" &&
			a.cfg().Density() == "spacious"
	})
	scrollSettingsToLabel(t, tt, "18")
	click(t, tt, "18")
	waitUI(t, tt, func() bool {
		return a.fontSel.Peek() == 6 && a.fontSizeSel.Peek() == 18 &&
			a.cfg().FontSize() == 18
	})
	for range 3 {
		tt.Frame()
	}
	assertPhoneSettingsNavTargets(t, tt, 390, 600)
	scrollSettingsToLabel(t, tt, "18")
	for _, size := range []string{"12", "13", "14", "15", "16", "17", "18"} {
		r, ok := tt.Find(size)
		if !ok || r.W <= 0 || r.H < 32 || r.X < -0.5 || r.X+r.W > 391 || r.Y+r.H > 601 {
			t.Fatalf("font choice %q clipped or too small at 18/spacious: %+v ok=%v", size, r, ok)
		}
	}
	scrollSettingsToLabel(t, tt, "Spacious")
	if !tt.Checked("Spacious") {
		t.Fatal("Spacious is not the checked density choice at 390 DIP")
	}
	for _, name := range []string{"Compact", "Comfortable", "Spacious"} {
		r, ok := tt.Find(name)
		if !ok || r.W <= 0 || r.H < 32 {
			t.Fatalf("density choice %q too small: %+v ok=%v", name, r, ok)
		}
	}
	scrollSettingsToLabel(t, tt, "Comfortable")
	click(t, tt, "Comfortable")
	waitUI(t, tt, func() bool {
		return a.densitySel.Peek() == 1 && a.cfg().Density() == "comfortable"
	})
	scrollSettingsToLabel(t, tt, "Spacious")
	click(t, tt, "Spacious")
	waitUI(t, tt, func() bool {
		return a.densitySel.Peek() == 2 && a.cfg().Density() == "spacious"
	})
	scrollSettingsToLabel(t, tt, "Increase code font")
	for _, name := range []string{"Decrease code font", "Increase code font"} {
		r, ok := tt.Find(name)
		if !ok || r.W < 30 || r.H < 32 {
			t.Fatalf("code font button %q too small: %+v ok=%v", name, r, ok)
		}
	}
	before := a.codeFontSel.Peek()
	click(t, tt, "Increase code font")
	waitUI(t, tt, func() bool {
		return a.codeFontSel.Peek() == before+1 &&
			a.cfg().CodeFontSize() == before+1
	})
	scrollSettingsToLabel(t, tt, "Decrease code font")
	click(t, tt, "Decrease code font")
	waitUI(t, tt, func() bool {
		return a.codeFontSel.Peek() == before &&
			a.cfg().CodeFontSize() == before
	})
	click(t, tt, "About")
	waitUI(t, tt, func() bool {
		return a.settingsTab.Peek() == 6 && textsHave(tt, "Reset preferences")
	})
}
