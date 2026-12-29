package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

type node5Lock struct {
	available bool
	err       error
	unlocks   int
	protected []bool
}

func (l *node5Lock) Available() bool { return l.available }
func (l *node5Lock) Unlock(context.Context) error {
	l.unlocks++
	return l.err
}
func (l *node5Lock) SetProtected(v bool) { l.protected = append(l.protected, v) }

type node5Updater struct {
	proxyMode, proxyURL string
}

func (u *node5Updater) RolledBack() string                         { return "" }
func (u *node5Updater) Check(context.Context) (*UpdateInfo, error) { return nil, nil }
func (u *node5Updater) Install(context.Context, func(int64, int64)) error {
	return nil
}
func (u *node5Updater) Relaunch()                {}
func (u *node5Updater) OpenRelease(string) error { return nil }
func (u *node5Updater) SetProxy(mode, url string) {
	u.proxyMode, u.proxyURL = mode, url
}

func TestNode5AppLockCurtainBackgroundAndUnlockPreservesNetwork(t *testing.T) {
	store := config.OpenPath(t.TempDir() + "/config.json")
	if err := store.SetAppLockEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPrivacyOnBackground(true); err != nil {
		t.Fatal(err)
	}
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
	a := NewApp()
	lock := &node5Lock{available: true}
	a.SetConfigStore(store)
	a.SetAppLockController(lock)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })
	if !a.appLocked.Peek() || !a.privacyMask.Peek() {
		t.Fatalf("startup should be locked: locked=%v mask=%v", a.appLocked.Peek(), a.privacyMask.Peek())
	}
	if !textsHave(tt, "Amate is locked") {
		t.Fatalf("locked curtain missing: %q", tt.Texts())
	}

	// Canceled/failed unlock keeps the curtain and shows an error.
	lock.err = errors.New("canceled")
	click(t, tt, "Unlock")
	waitUI(t, tt, func() bool { return a.appLockErr.Peek() != "" })
	if !a.appLocked.Peek() || !textsHave(tt, "Unlock was canceled or failed.") {
		t.Fatalf("failed unlock must keep curtain: locked=%v texts=%q", a.appLocked.Peek(), tt.Texts())
	}

	lock.err = nil
	click(t, tt, "Unlock")
	waitUI(t, tt, func() bool { return !a.appLocked.Peek() && !a.privacyMask.Peek() })
	if lock.unlocks != 2 {
		t.Fatalf("unlock calls = %d", lock.unlocks)
	}
	if _, ok := tt.Find("Amate is locked"); ok {
		t.Fatal("curtain still visible after unlock")
	}

	ctx := a.workCtx
	a.SetAppActive(false)
	tt.Frame()
	if !a.appLocked.Peek() || !a.privacyMask.Peek() {
		t.Fatal("backgrounding did not immediately cover content")
	}
	if a.workCtx != ctx || ctx.Err() != nil || !a.online.Peek() {
		t.Fatal("locking/background must not stop the network connection loop")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if a.settingsOpen.Peek() || a.paletteOpen.Peek() {
		t.Fatal("shortcuts must be blocked while the privacy curtain is visible")
	}
	// Returning active still requires unlock, not an automatic reveal.
	a.SetAppActive(true)
	tt.Frame()
	if !a.appLocked.Peek() || !a.privacyMask.Peek() {
		t.Fatal("returning active revealed locked content")
	}
	if len(lock.protected) == 0 || !lock.protected[len(lock.protected)-1] {
		t.Fatalf("content protection not enabled: %v", lock.protected)
	}
	click(t, tt, "Unlock")
	waitUI(t, tt, func() bool { return !a.appLocked.Peek() && !a.privacyMask.Peek() })
	if len(lock.protected) == 0 || lock.protected[len(lock.protected)-1] {
		t.Fatalf("content protection not cleared: %v", lock.protected)
	}
}

func TestNode5PrivacyCurtainWithoutAppLockClearsOnActive(t *testing.T) {
	store := config.OpenPath(t.TempDir() + "/config.json")
	_ = store.SetPrivacyOnBackground(true)
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(newMock())
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 390, 600)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })
	a.SetAppActive(false)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return a.privacyMask.Peek() && textsHave(tt, "Content hidden while the app is in the background")
	})
	a.SetAppActive(true)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.privacyMask.Peek() })
	if _, ok := tt.Find("Content hidden while the app is in the background"); ok {
		t.Fatal("privacy curtain did not clear on active without app lock")
	}
}

func TestNode5KeepAwakeRollbackAndCloseRelease(t *testing.T) {
	a, m, store, _, tt := seedSettingsApp(t, nil)
	m.mu.Lock()
	m.sessions[0].Status = protocol.StatusRunning
	m.mu.Unlock()
	a.refreshSessions(a.connGen, m)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return len(a.sessions.Peek()) == 1 && a.sessions.Peek()[0].Status == protocol.StatusRunning
	})
	click(t, tt, "Settings")
	scrollSettingsToLabel(t, tt, "Keep awake while Amate is active")
	calls := 0
	a.SetKeepAwakeProvider(func() (func(), error) {
		calls++
		return nil, errors.New("unsupported")
	})
	click(t, tt, "Keep awake while Amate is active")
	waitUI(t, tt, func() bool { return a.keepAwakeErr.Peek() != "" })
	if calls != 1 || a.keepAwake.Peek() || store.KeepAwake() || !textsHave(tt, "Keep awake is unavailable on this device; the setting was turned off.") {
		t.Fatalf("rollback failed: calls=%d signal=%v persisted=%v texts=%q", calls, a.keepAwake.Peek(), store.KeepAwake(), tt.Texts())
	}
	released := 0
	a.SetKeepAwakeProvider(func() (func(), error) {
		calls++
		return func() { released++ }, nil
	})
	click(t, tt, "Keep awake while Amate is active")
	waitUI(t, tt, func() bool { return a.keepAwake.Peek() && a.keepAwakeHeld && store.KeepAwake() })
	if calls != 2 {
		t.Fatalf("provider calls = %d", calls)
	}
	// Background releases; returning active reacquires.
	a.SetAppActive(false)
	if a.keepAwakeHeld || released != 1 {
		t.Fatalf("background release: held=%v released=%d", a.keepAwakeHeld, released)
	}
	a.SetAppActive(true)
	if !a.keepAwakeHeld || calls != 3 {
		t.Fatalf("active reacquire: held=%v calls=%d", a.keepAwakeHeld, calls)
	}
	// Idle releases without turning the preference off; running reacquires.
	m.mu.Lock()
	m.sessions[0].Status = protocol.StatusIdle
	m.mu.Unlock()
	a.refreshSessions(a.connGen, m)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.keepAwakeHeld && released == 2 })
	if !a.keepAwake.Peek() || !store.KeepAwake() {
		t.Fatal("idle should keep the enabled preference but release the lease")
	}
	m.mu.Lock()
	m.sessions[0].Status = protocol.StatusRunning
	m.mu.Unlock()
	a.refreshSessions(a.connGen, m)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.keepAwakeHeld && calls == 4 })
	// Turning the switch off releases and persists; turning it on reacquires.
	click(t, tt, "Keep awake while Amate is active")
	waitUI(t, tt, func() bool { return !a.keepAwake.Peek() && !a.keepAwakeHeld && !store.KeepAwake() && released == 3 })
	click(t, tt, "Keep awake while Amate is active")
	waitUI(t, tt, func() bool { return a.keepAwake.Peek() && a.keepAwakeHeld && store.KeepAwake() && calls == 5 })
	a.Close()
	a.Close()
	if released != 4 || a.keepAwakeHeld {
		t.Fatalf("App.Close release: released=%d held=%v", released, a.keepAwakeHeld)
	}
}

func TestNode5ProxySettingsUIValidationAndUpdater(t *testing.T) {
	a, _, store, path, tt := seedSettingsApp(t, nil)
	up := &node5Updater{}
	a.SetUpdater(up)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && textsHave(tt, "Outbound proxy") })
	click(t, tt, "Manual proxy")
	waitUI(t, tt, func() bool { return a.proxyModeSel.Peek() == 2 && textsHave(tt, "Manual proxy URL") })
	focus(t, tt, "Manual proxy URL")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("ftp://user:secret@host")
	tt.Frame()
	click(t, tt, "Save proxy")
	waitUI(t, tt, func() bool { return a.proxyErr.Peek() != "" })
	if mode, u := store.Proxy(); mode != "system" || u != "" {
		t.Fatalf("invalid proxy persisted: %q %q", mode, u)
	}
	for _, txt := range []string{a.proxyErr.Peek(), a.proxyNotice.Peek()} {
		if strings.Contains(txt, "secret") || strings.Contains(txt, "ftp://") {
			t.Fatalf("invalid proxy leaked secret in message: %q", txt)
		}
	}
	focus(t, tt, "Manual proxy URL")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("socks5://127.0.0.1:1080")
	tt.Frame()
	click(t, tt, "Save proxy")
	waitUI(t, tt, func() bool {
		mode, u := config.OpenPath(path).Proxy()
		return mode == "manual" && u == "socks5://127.0.0.1:1080" && up.proxyMode == "manual" && up.proxyURL == u
	})
	if !textsHave(tt, "Proxy settings saved. New connections use this proxy.") {
		t.Fatalf("saved proxy notice missing: %q", tt.Texts())
	}
}

func TestNode5SSHDiscoveryExplicitFillAndIsolation(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, nil)
	calls := 0
	a.SetSSHConfigDiscovery(func() ([]SSHHostCandidate, error) {
		calls++
		return []SSHHostCandidate{{Alias: "devbox", HostName: "192.168.1.20", User: "alice", Port: "2222"}}, nil
	})
	if calls != 0 || len(store.SSHHosts()) != 0 {
		t.Fatal("SSH config must not be read before explicit action")
	}
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "SSH host metadata") })
	if calls != 0 {
		t.Fatal("SSH config read merely by opening settings")
	}
	click(t, tt, "Discover SSH hosts")
	waitUI(t, tt, func() bool { return calls == 1 && textsHave(tt, "devbox") && textsHave(tt, "192.168.1.20:2222") })
	if len(store.SSHHosts()) != 1 || len(store.Hosts()) != 0 {
		t.Fatalf("discovery isolation failed: ssh=%d hosts=%d", len(store.SSHHosts()), len(store.Hosts()))
	}
	scrollSettingsToLabel(t, tt, "Fill connection form for devbox")
	click(t, tt, "Fill connection form for devbox")
	waitUI(t, tt, func() bool { return a.hostFormName.Peek() == "devbox" && a.pendingSSH != nil })
	if a.hostFormURL.Peek() != "" || a.editHostID.Peek() != "" || len(store.Hosts()) != 0 {
		t.Fatalf("fill must not save/connect: url=%q id=%q hosts=%d", a.hostFormURL.Peek(), a.editHostID.Peek(), len(store.Hosts()))
	}
	if !textsHave(tt, "SSH metadata filled the host name. Enter the LAN amated URL and token; nothing was connected or saved.") {
		t.Fatal("fill isolation hint missing")
	}
	rec := store.SSHHosts()[0]
	a.applyConnectIntent(connectReq{intent: intentSave, name: "devbox", url: "http://192.168.1.20:7777", discovery: &rec})
	hosts := store.Hosts()
	if len(hosts) != 1 || hosts[0].LastDiscovery == nil || hosts[0].LastDiscovery.Alias != "devbox" {
		t.Fatalf("saved host discovery metadata = %#v", hosts)
	}
	if len(store.SSHHosts()) != 1 {
		t.Fatal("discovery record list must stay separate from saved hosts")
	}

	a.SetSSHConfigDiscovery(func() ([]SSHHostCandidate, error) {
		return nil, errors.New("open /home/private/.ssh/config: secret")
	})
	scrollSettingsToLabel(t, tt, "Discover SSH hosts")
	click(t, tt, "Discover SSH hosts")
	waitUI(t, tt, func() bool { return a.sshErr.Peek() != "" })
	if strings.Contains(a.sshErr.Peek(), "/home/private") || strings.Contains(a.sshErr.Peek(), "secret") {
		t.Fatalf("SSH error leaked path: %q", a.sshErr.Peek())
	}
}

func TestNode5SavedHostTestUsesProxyAndLiveStatusUpdatesKeepAwake(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Host != "remote.invalid:7777" || r.URL.Path != "/healthz" {
			t.Errorf("proxy request = %s %s", r.URL.Host, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer proxy.Close()
	a, _, _, _, tt := seedSettingsApp(t, func(st *config.Store, _ *mockBackend) {
		if err := st.SetProxy("manual", proxy.URL); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertHost(config.HostConfig{Name: "remote", URL: "http://remote.invalid:7777", Token: "tok"}); err != nil {
			t.Fatal(err)
		}
	})
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Test remote") })
	click(t, tt, "Test remote")
	waitUI(t, tt, func() bool { return textsHave(tt, "remote: Connected") })
	if hits != 1 {
		t.Fatalf("test host proxy hits = %d", hits)
	}

	// Live thread status drives keep-awake before the next session poll.
	calls := 0
	a.SetKeepAwakeProvider(func() (func(), error) {
		calls++
		return func() {}, nil
	})
	a.keepAwake.Set(true)
	tt.Frame()
	// Mock snapshot is idle, so enabling alone must not acquire the lease.
	waitUI(t, tt, func() bool { return a.keepAwake.Peek() })
	if a.keepAwakeHeld {
		t.Fatal("idle session acquired keep-awake lease")
	}
	th := a.threads["s-1"]
	if th == nil {
		t.Fatal("missing thread s-1")
	}
	th.Info.Status = protocol.StatusRunning
	a.syncKeepAwake()
	if !a.keepAwakeHeld || calls != 1 {
		t.Fatalf("live running thread did not acquire: held=%v calls=%d", a.keepAwakeHeld, calls)
	}
	th.Info.Status = protocol.StatusIdle
	a.syncKeepAwake()
	if a.keepAwakeHeld {
		t.Fatal("live idle thread did not release keep-awake lease")
	}
}

func TestNode5SettingsNarrowLayoutAndDaemonVersionBoundary(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.hostInfo.Version = "0.2.14"
	})
	click(t, tt, "Settings")
	a.openSettingsControl(0, "server-admin")
	tt.Frame()
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Daemon version: 0.2.14") &&
			textsHave(tt, "Local daemon upgrades are delivered with signed Amate app updates. For a standalone daemon, run amated --version or amated --check-update and install the matching signed release.")
	})

	tt.Resize(390, 600)
	tt.Frame()
	scrollSettingsToLabel(t, tt, "SSH host metadata")
	r, ok := tt.Find("SSH host metadata")
	if !ok || !insideWindow(r, 390, 600) {
		t.Fatalf("SSH metadata block outside narrow window: %+v ok=%v", r, ok)
	}
	scrollSettingsToLabel(t, tt, "Outbound proxy")
	r, ok = tt.Find("Outbound proxy")
	if !ok || !insideWindow(r, 390, 600) {
		t.Fatalf("proxy block outside narrow window: %+v ok=%v", r, ok)
	}
	scrollSettingsToLabel(t, tt, "Device protection")
	r, ok = tt.Find("Device protection")
	if !ok || !insideWindow(r, 390, 600) {
		t.Fatalf("device protection block outside narrow window: %+v ok=%v", r, ok)
	}
}
