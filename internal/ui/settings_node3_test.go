package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 1 })
	return a, m, store, path, tt
}

// Settings has five left-nav sections; Appearance switches all five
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
	waitUI(t, tt, func() bool { return textsHave(tt, "Theme: Tokyo Night") })
	for _, name := range []string{"GitHub Dark", "Tokyo Night", "Catppuccin Mocha", "Gruvbox Dark", "GitHub Light"} {
		if !textsHave(tt, name) {
			t.Fatalf("theme %q missing: %v", name, tt.Texts())
		}
	}
	click(t, tt, "Theme: Tokyo Night")
	waitUI(t, tt, func() bool {
		return a.themeName.Peek() == "tokyo-night" && config.OpenPath(path).ThemeName() == "tokyo-night"
	})
	sc, _ := findThemeScheme("tokyo-night")
	if chromeColor != sc.Chrome || deepTerminalBg != sc.TerminalBg {
		t.Fatalf("live scheme globals not applied: chrome=%v want %v", chromeColor, sc.Chrome)
	}
	click(t, tt, "Compact")
	waitUI(t, tt, func() bool { return a.density == "compact" && config.OpenPath(path).Density() == "compact" })
	click(t, tt, "17")
	waitUI(t, tt, func() bool { return a.fontSizeSel.Peek() == 17 && config.OpenPath(path).FontSize() == 17 })

	click(t, tt, "Theme: GitHub Light")
	waitUI(t, tt, func() bool {
		return a.themeName.Peek() == "github-light" && !a.darkMode.Peek() &&
			config.OpenPath(path).ThemeName() == "github-light"
	})
	// Restart reads the persisted scheme, density and font size back.
	s2 := config.OpenPath(path)
	if s2.ThemeName() != "github-light" || s2.Density() != "compact" || s2.FontSize() != 17 {
		t.Fatalf("persisted settings = %s/%s/%v", s2.ThemeName(), s2.Density(), s2.FontSize())
	}
	a2 := NewApp()
	a2.SetConfigStore(s2)
	if a2.themeName.Peek() != "github-light" || a2.density != "compact" || a2.fontSizeSel.Peek() != 17 {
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
			"agy: interactive PTY unavailable on windows; agy sessions cannot start on this host",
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
			textsHave(tt, "agy: interactive PTY unavailable on windows; agy sessions cannot start on this host") &&
			textsHave(tt, "Overrides apply only to the desktop's built-in Local daemon. Remote hosts and mobile devices keep their own executable paths.")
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
	click(t, tt, "Default agent: pi")
	click(t, tt, "Manual approvals (default)")
	waitUI(t, tt, func() bool {
		agent, approval := store.AgentDefaults()
		return agent == "pi" && approval == "auto" && !a.manualAppr.Peek()
	})
}

// The About section shows version, host OS/arch, sanitized daemon
// status and the project URL; Connections can test a saved host.
func TestSettingsAboutAndSavedHostTest(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, nil)
	if appVersion == "" {
		t.Fatal("appVersion is empty")
	}
	click(t, tt, "Settings")
	click(t, tt, "About")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Amate "+appVersion) && textsHave(tt, "Host: linux/amd64") &&
			textsHave(tt, "Daemon: 127.0.0.1:7777 — healthy") &&
			textsHave(tt, "https://github.com/Mintpix/Amate")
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
	waitUI(t, tt, func() bool { return textsHave(tt, "box: healthy") })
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
		return a.sidebarWidth.Peek() == 248 && a.inspWidth.Peek() == 320 && side == 248 && insp == 320
	})
	waitUI(t, tt, func() bool {
		x := findRect(t, tt, "Sidebar width").X
		return x >= 243 && x <= 253
	})
}
