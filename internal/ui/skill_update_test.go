package ui

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"
)

type fakeUpdater struct {
	mu           sync.Mutex
	rolledBack   string
	info         *UpdateInfo
	checkErr     error
	installErr   error
	checkCalls   int
	installCalls int
	relaunches   int
	opened       string
}

func (f *fakeUpdater) RolledBack() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rolledBack
}

func (f *fakeUpdater) Check(context.Context) (*UpdateInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkCalls++
	return f.info, f.checkErr
}

func (f *fakeUpdater) Install(_ context.Context, onProgress func(int64, int64)) error {
	f.mu.Lock()
	f.installCalls++
	err := f.installErr
	f.mu.Unlock()
	if onProgress != nil {
		onProgress(50, 100)
	}
	return err
}

func (f *fakeUpdater) Relaunch() {
	f.mu.Lock()
	f.relaunches++
	f.mu.Unlock()
}

func (f *fakeUpdater) OpenRelease(url string) error {
	f.mu.Lock()
	f.opened = url
	f.mu.Unlock()
	return nil
}

// Settings -> Agents shows the bundled skill state and installs it
// through the backend, with a visible error and retry on failure.
func TestSettingsSkillInstallAndRetry(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.skillStatus = protocol.SkillStatus{Status: "missing", Path: "/home/user/.agents/skills/amate/SKILL.md"}
	})
	waitUI(t, tt, func() bool { return a.skillInfo.Peek().Status == "missing" })
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	scrollSettingsToLabel(t, tt, "Install skill")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Agent skill") && textsHave(tt, "Not installed") &&
			textsHave(tt, "/home/user/.agents/skills/amate/SKILL.md")
	})
	m.mu.Lock()
	m.installSkillErr = errors.New("disk full")
	m.mu.Unlock()
	click(t, tt, "Install skill")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Could not install skill: disk full") &&
			a.skillInfo.Peek().Status == "missing"
	})
	m.mu.Lock()
	m.installSkillErr = nil
	m.mu.Unlock()
	click(t, tt, "Install skill")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		calls := m.installCalls
		m.mu.Unlock()
		return calls == 2 && a.skillInfo.Peek().Status == "installed" &&
			textsHave(tt, "Installed") && textsHave(tt, "Skill installed at /home/user/.agents/skills/amate/SKILL.md")
	})
}

// About shows the update controls, auto-check preference persists, and
// an available update appears in the title bar, downloads, then
// offers restart.
func TestSettingsUpdatesCheckInstallAndRestart(t *testing.T) {
	a, _, store, path, tt := seedSettingsApp(t, nil)
	fake := &fakeUpdater{
		rolledBack: "0.2.11",
		info: &UpdateInfo{
			Version: "9.9.9", Notes: "Performance and fixes",
			ReleaseURL: "https://example.test/v9.9.9", CanInstall: true,
		},
	}
	a.SetUpdater(fake)
	tt.Frame()
	click(t, tt, "Settings")
	click(t, tt, "About")
	scrollSettingsToLabel(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Updates") && textsHave(tt, "Amate "+appVersion+" · current version") &&
			textsHave(tt, "The previous update (v0.2.11) was rolled back after a failed start.") &&
			textsHave(tt, "Check for updates automatically on launch")
	})
	click(t, tt, "Check for updates automatically on launch")
	waitUI(t, tt, func() bool { return !store.AutoCheckUpdates() && !config.OpenPath(path).AutoCheckUpdates() })
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		fake.mu.Lock()
		calls := fake.checkCalls
		fake.mu.Unlock()
		return calls == 1 && textsHave(tt, "Update available: v9.9.9") &&
			textsHave(tt, "Performance and fixes") && textsHave(tt, "Update v9.9.9")
	})
	scrollSettingsToLabel(t, tt, "Download & install")
	click(t, tt, "Download & install")
	waitUI(t, tt, func() bool {
		fake.mu.Lock()
		calls := fake.installCalls
		fake.mu.Unlock()
		return calls == 1 && a.updateState.Peek() == "ready" &&
			textsHave(tt, "Update v9.9.9 is ready. Restart to finish updating.") &&
			textsHave(tt, "Restart to update") && textsHave(tt, "Restart to apply")
	})
	scrollSettingsToBottom(t, tt)
	click(t, tt, "Restart to update")
	waitUI(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.relaunches == 1
	})
}

func TestUpdateInstallFailureKeepsRetry(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	fake := &fakeUpdater{
		info:       &UpdateInfo{Version: "9.9.9", CanInstall: true, ReleaseURL: "https://example.test/v9.9.9"},
		installErr: errors.New("signature mismatch"),
	}
	a.SetUpdater(fake)
	tt.Frame()
	click(t, tt, "Settings")
	click(t, tt, "About")
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool { return a.updateState.Peek() == "available" })
	scrollSettingsToLabel(t, tt, "Download & install")
	click(t, tt, "Download & install")
	waitUI(t, tt, func() bool {
		return a.updateState.Peek() == "available" &&
			textsHave(tt, "Could not install the update: signature mismatch") &&
			textsHave(tt, "Download & install") &&
			textsHave(tt, "Update available: v9.9.9")
	})
}

func TestAutoUpdateCheckRunsOnStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	m := newMock()
	fake := &fakeUpdater{info: &UpdateInfo{Version: "9.9.9", CanInstall: false, ReleaseURL: "https://example.test/v9.9.9"}}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.SetUpdater(fake)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.checkCalls == 1 && a.updateState.Peek() == "available" &&
			textsHave(tt, "Update v9.9.9")
	})
	// Disabled preference suppresses the startup check.
	path2 := filepath.Join(t.TempDir(), "config.json")
	store2 := config.OpenPath(path2)
	if err := store2.SetAutoCheckUpdates(false); err != nil {
		t.Fatal(err)
	}
	fake2 := &fakeUpdater{info: &UpdateInfo{Version: "9.9.9"}}
	a2 := NewApp()
	a2.SetConfigStore(store2)
	a2.SetEndpoint("http://127.0.0.1:7777", "tok")
	a2.SetBackend(newMock())
	a2.SetUpdater(fake2)
	a2.newWorkCtx()
	t.Cleanup(a2.Close)
	tt2 := newTester(t, a2.View, 1280, 800)
	tt2.Frame()
	waitUI(t, tt2, func() bool { return a2.online.Peek() })
	fake2.mu.Lock()
	defer fake2.mu.Unlock()
	if fake2.checkCalls != 0 {
		t.Fatalf("disabled auto-check still ran %d times", fake2.checkCalls)
	}
}
