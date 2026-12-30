package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"amate/internal/config"

	mygoui "github.com/egoist/mygo/ui"
)

type round7Viewport struct {
	name   string
	width  float32
	height float32
	mobile bool
}

var round7Desktop = round7Viewport{name: "desktop", width: 1280, height: 800}
var round7Phone = round7Viewport{name: "phone", width: 390, height: 600, mobile: true}

func TestRenderRound7SettingsShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for _, viewport := range []round7Viewport{round7Desktop, round7Phone} {
		viewport := viewport
		t.Run(viewport.name, func(t *testing.T) {
			round7RenderAppearance(t, dir, viewport)
			round7RenderHostFeedback(t, dir, viewport)
			round7RenderConnectionSections(t, dir, viewport)
			round7RenderOtherSettings(t, dir, viewport)
			round7RenderShortcuts(t, dir, viewport)
			round7RenderAbout(t, dir, viewport)
		})
	}
	round7RenderPrivacyCurtain(t, dir)
}

func round7OpenSettings(t *testing.T, viewport round7Viewport) (*App, *mygoui.Tester) {
	t.Helper()
	a, _, tt := fullShotSeed(t, viewport.width, viewport.height, viewport.mobile, nil)
	if viewport.mobile {
		openPhoneSettings(t, tt)
	} else {
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
	}
	return a, tt
}

func round7OpenSection(t *testing.T, a *App, tt *mygoui.Tester, label string, index int) {
	t.Helper()
	if a.settingsTab.Peek() != index {
		click(t, tt, label)
	}
	waitUI(t, tt, func() bool { return a.settingsTab.Peek() == index })
}

func round7RenderAppearance(t *testing.T, dir string, viewport round7Viewport) {
	for _, theme := range []string{"graphite", "paper"} {
		a, tt := round7OpenSettings(t, viewport)
		round7OpenSection(t, a, tt, "Appearance", 1)
		if theme == "paper" {
			scrollSettingsToLabel(t, tt, "Theme: Paper")
			click(t, tt, "Theme: Paper")
			waitUI(t, tt, func() bool { return a.currentScheme == "paper" })
			scrollSettingsToLabel(t, tt, "Theme: Paper")
		} else {
			scrollSettingsToLabel(t, tt, "Theme: Graphite")
		}
		saveShot(t, tt, dir, "round7-"+viewport.name+"-appearance-"+theme+"-swatches.png", int(viewport.width), int(viewport.height))
		if theme != "graphite" {
			continue
		}
		scrollSettingsToLabel(t, tt, "Aa 0123")
		scrollSettingsToLabel(t, tt, "Interface density")
		saveShot(t, tt, dir, "round7-"+viewport.name+"-appearance-font-preview.png", int(viewport.width), int(viewport.height))
		scrollSettingsToLabel(t, tt, "Copy selection to clipboard on select")
		saveShot(t, tt, dir, "round7-"+viewport.name+"-appearance-terminal.png", int(viewport.width), int(viewport.height))
	}
}

func round7ConnectionApp(t *testing.T, viewport round7Viewport) (*App, *mygoui.Tester) {
	t.Helper()
	a, _, tt := fullShotSeed(t, viewport.width, viewport.height, viewport.mobile, nil)
	store := a.cfg()
	if err := store.SetProxy("manual", "socks5://127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddSSHHost(config.SSHHostRecord{
		Alias: "build-node", HostName: "build-node.lan", User: "ci", Port: "2222", Source: "test config",
	}); err != nil {
		t.Fatal(err)
	}
	a.SetSSHConfigDiscovery(func() ([]SSHHostCandidate, error) { return nil, nil })
	a.SetAppLockController(&node5Lock{available: true})
	a.loadNode5Settings(store)
	a.appLockEnabled.Set(true)
	a.privacyOnBackground.Set(true)
	a.autoLockIn.Set("10")
	a.reloadHosts()
	tt.Frame()
	return a, tt
}

func round7RenderHostFeedback(t *testing.T, dir string, viewport round7Viewport) {
	a, tt := round7ConnectionApp(t, viewport)
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"offline"}`))
	}))
	t.Cleanup(okServer.Close)
	t.Cleanup(badServer.Close)
	store := a.cfg()
	for _, host := range []config.HostConfig{
		{Name: "qa-host", URL: okServer.URL, Token: "shot-token"},
		{Name: "ci-lab", URL: badServer.URL, Token: "shot-token"},
	} {
		if _, err := store.UpsertHost(host); err != nil {
			t.Fatal(err)
		}
	}
	a.reloadHosts()
	if viewport.mobile {
		openPhoneSettings(t, tt)
	} else {
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
	}
	round7OpenSection(t, a, tt, "Connections", 0)
	scrollSettingsToLabel(t, tt, "Test qa-host")
	click(t, tt, "Test qa-host")
	waitUI(t, tt, func() bool {
		return a.hostTest.Peek() != "" && !a.hostTestErr.Peek() && textsHave(tt, "qa-host: Connected")
	})
	scrollSettingsToLabel(t, tt, a.hostTest.Peek())
	saveShot(t, tt, dir, "round7-"+viewport.name+"-connections-host-success.png", int(viewport.width), int(viewport.height))
	scrollSettingsToLabel(t, tt, "Test ci-lab")
	click(t, tt, "Test ci-lab")
	waitUI(t, tt, func() bool {
		return a.hostTestErr.Peek() && textsHave(tt, "ci-lab: cannot reach")
	})
	scrollSettingsToLabel(t, tt, a.hostTest.Peek())
	saveShot(t, tt, dir, "round7-"+viewport.name+"-connections-host-failure.png", int(viewport.width), int(viewport.height))
}

func round7RenderConnectionSections(t *testing.T, dir string, viewport round7Viewport) {
	a, tt := round7ConnectionApp(t, viewport)
	if viewport.mobile {
		openPhoneSettings(t, tt)
	} else {
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
	}
	round7OpenSection(t, a, tt, "Connections", 0)
	for _, scene := range []struct {
		label string
		name  string
	}{
		{label: "SSH host metadata", name: "proxy"},
		{label: "Device protection", name: "ssh"},
		{label: "Lock now", name: "device-protection"},
	} {
		scrollSettingsToLabel(t, tt, scene.label)
		saveShot(t, tt, dir, "round7-"+viewport.name+"-connections-"+scene.name+".png", int(viewport.width), int(viewport.height))
	}
	scrollSettingsToLabel(t, tt, "Advanced")
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	if viewport.mobile {
		scrollSettingsToLabel(t, tt, "Server is remote")
	} else {
		scrollSettingsToLabel(t, tt, "Test local server")
	}
	saveShot(t, tt, dir, "round7-"+viewport.name+"-connections-advanced.png", int(viewport.width), int(viewport.height))
}

func round7RenderOtherSettings(t *testing.T, dir string, viewport round7Viewport) {
	for _, section := range []struct {
		label string
		index int
		name  string
	}{
		{label: "Agents", index: 2, name: "agents"},
		{label: "Chat & Composer", index: 3, name: "chat"},
		{label: "Sidebar", index: 4, name: "sidebar"},
	} {
		a, tt := round7OpenSettings(t, viewport)
		round7OpenSection(t, a, tt, section.label, section.index)
		saveShot(t, tt, dir, "round7-"+viewport.name+"-settings-"+section.name+".png", int(viewport.width), int(viewport.height))
	}
}

func round7RenderShortcuts(t *testing.T, dir string, viewport round7Viewport) {
	a, tt := round7OpenSettings(t, viewport)
	round7OpenSection(t, a, tt, "Shortcuts", 5)
	scrollSettingsToLabel(t, tt, "Rebind shortcuts")
	scrollSettingsToLabel(t, tt, "Reset shortcut")
	saveShot(t, tt, dir, "round7-"+viewport.name+"-settings-shortcuts.png", int(viewport.width), int(viewport.height))
	started := false
	for _, item := range tt.AccessAll() {
		if item.Name == "Open Settings" && item.Focusable && item.Bounds.H > 0 {
			tt.ClickAt(mygoui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
			started = true
			break
		}
	}
	if !started {
		t.Fatal("shortcut recorder was not visible")
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Press Shortcut") })
	saveShot(t, tt, dir, "round7-"+viewport.name+"-settings-shortcuts-recording.png", int(viewport.width), int(viewport.height))
}

func round7RenderAbout(t *testing.T, dir string, viewport round7Viewport) {
	a, tt := round7OpenSettings(t, viewport)
	a.SetUpdater(&fakeUpdater{
		rolledBack: "0.2.11",
		info: &UpdateInfo{
			Version: "9.9.9", Notes: "Faster startup and smoother streaming.",
			ReleaseURL: "https://example.test/v9.9.9", CanInstall: true,
		},
	})
	round7OpenSection(t, a, tt, "About", 6)
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		return a.updateState.Peek() == "available" && textsHave(tt, "Update available: v9.9.9")
	})
	scrollSettingsToLabel(t, tt, "Download & install")
	saveShot(t, tt, dir, "round7-"+viewport.name+"-settings-about-update.png", int(viewport.width), int(viewport.height))
	scrollSettingsToLabel(t, tt, "Restore defaults")
	click(t, tt, "Restore defaults")
	waitUI(t, tt, func() bool { return textsHave(tt, "Confirm reset") })
	scrollSettingsToLabel(t, tt, "Confirm reset")
	saveShot(t, tt, dir, "round7-"+viewport.name+"-settings-about-reset.png", int(viewport.width), int(viewport.height))
}

func round7RenderPrivacyCurtain(t *testing.T, dir string) {
	a, tt := round7ConnectionApp(t, round7Phone)
	a.LockNow()
	waitUI(t, tt, func() bool { return textsHave(tt, "Amate is locked") })
	saveShot(t, tt, dir, "round7-phone-app-lock-privacy-curtain.png", 390, 600)
}
