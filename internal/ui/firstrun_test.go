package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/config"

	"github.com/egoist/mygo/ui"
)

// healthServer counts /healthz calls; ok (atomic) switches a 500 into
// a healthy answer; delay holds the response for stale-ordering tests.
func healthServer(t *testing.T, calls *atomic.Int64, ok *atomic.Bool, delay time.Duration) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		if !ok.Load() {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

// A fresh install must NOT dial anything, must not even create a
// backend, and must show the first-run card.
func TestFreshStartNeverDials(t *testing.T) {
	a := NewApp()
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if !a.started {
		t.Fatal("View did not trigger Start")
	}
	if a.connState.Peek() != "setup" {
		t.Fatalf("connState = %q, want setup", a.connState.Peek())
	}
	if a.backend != nil {
		t.Fatal("fresh start created a backend — it must not dial")
	}
	if a.connGen != 0 {
		t.Fatalf("connGen = %d, a dial was attempted", a.connGen)
	}
	if a.endpointIn.Peek() != "" {
		t.Fatalf("endpoint = %q, want empty", a.endpointIn.Peek())
	}
	if a.connErr.Peek() != "" || a.connDetail.Peek() != "" {
		t.Fatalf("fresh start shows error %q / %q", a.connErr.Peek(), a.connDetail.Peek())
	}
	if !textsHave(tt, "Connect to amated") {
		t.Fatalf("first-run card missing, texts %q", tt.Texts())
	}
}

// An env-style transient endpoint connects but never writes hosts,
// its token rides the real Authorization header on protected calls,
// and it never lands in the settings/first-run form.
func TestTransientConnectDoesNotPersist(t *testing.T) {
	var calls atomic.Int64
	var sawAuth atomic.Int64
	var sessionAuth atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") == "Bearer envtok" {
			sawAuth.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			// Protected route — REQUIRE the env token.
			if r.Header.Get("Authorization") != "Bearer envtok" {
				w.WriteHeader(401)
				return
			}
			sessionAuth.Add(1)
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "config.json")
	pre := config.OpenPath(path)
	ph, _ := pre.UpsertHost(config.HostConfig{Name: "other-box", URL: "http://192.0.2.9:7777", Token: "zzz"})
	_ = pre.SetActiveHost(ph.ID)

	a := NewApp()
	a.SetConfigStore(config.OpenPath(path))
	a.SetEndpoint(srv.URL, "envtok")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if calls.Load() == 0 {
		t.Fatal("health never dialed")
	}
	if sawAuth.Load() == 0 {
		t.Fatal("env token never rode the Authorization header")
	}
	// Independently verify a protected route was accepted with it.
	waitUI(t, tt, func() bool { return sessionAuth.Load() > 0 })
	if a.tokenIn.Peek() != "" {
		t.Fatalf("env token leaked into the host form: %q", a.tokenIn.Peek())
	}
	s2 := config.OpenPath(path)
	if len(s2.Hosts()) != 1 {
		t.Fatalf("transient connect mutated host list: %+v", s2.Hosts())
	}
	h2, _ := s2.ActiveHost()
	if h2.Name != "other-box" || h2.URL != "http://192.0.2.9:7777" || h2.Token != "zzz" {
		t.Fatalf("active host record changed: %+v", h2)
	}
}

// A saved host is re-dialed at start with its own credentials and
// identity; killing the daemon flips to the offline card.
func TestSavedHostReconnectAndOffline(t *testing.T) {
	var calls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	srv := healthServer(t, &calls, &ok, 0)

	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	h, _ := store.UpsertHost(config.HostConfig{Name: "nixos-box", URL: srv.URL, Token: "tok9"})
	_ = store.SetActiveHost(h.ID)
	_ = store.SetTheme("light")
	_ = store.SetFontSize(17)

	a := NewApp()
	a.SetConfigStore(store)
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.darkMode.Peek() {
		t.Fatal("saved light theme not applied")
	}
	if a.fontSizeSel.Peek() != 17 {
		t.Fatalf("saved font size = %v", a.fontSizeSel.Peek())
	}
	if a.hostName.Peek() != "nixos-box" {
		t.Fatalf("hostName = %q", a.hostName.Peek())
	}
	if h2, _ := config.OpenPath(path).ActiveHost(); h2.Token != "tok9" || h2.Name != "nixos-box" {
		t.Fatalf("host record mutated: %+v", h2)
	}
	srv.Close()
	a.RetryHost()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "offline" })
	waitUI(t, tt, func() bool { return textsHave(tt, "Open Settings") })
}

// Saved host that is DOWN at first launch lands offline, and the real
// Retry button re-dials with the saved credentials — credentials on
// every /healthz call are asserted server-side.
func TestSavedHostStartsOfflineThenRetry(t *testing.T) {
	var calls atomic.Int64
	var ok atomic.Bool // starts failing
	var sawAuth atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") == "Bearer tok-retry" {
			sawAuth.Add(1)
		}
		if !ok.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	h, _ := store.UpsertHost(config.HostConfig{Name: "flaky-box", URL: srv.URL, Token: "tok-retry"})
	_ = store.SetActiveHost(h.ID)

	a := NewApp()
	a.SetConfigStore(store)
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "offline" })
	if calls.Load() == 0 || sawAuth.Load() == 0 {
		t.Fatalf("saved host not dialed with its token: calls=%d authed=%d", calls.Load(), sawAuth.Load())
	}
	if !textsHave(tt, "Retry") {
		t.Fatalf("offline card missing Retry, texts %q", tt.Texts())
	}
	// Bring the daemon up, then click the REAL Retry button.
	ok.Store(true)
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.connToken != "tok-retry" {
		t.Fatalf("retry lost saved token: %q", a.connToken)
	}
}

// A failed first-run connect keeps the card + error inside the form —
// driven through the REAL input and button.
func TestFailedFirstRunStaysSetup(t *testing.T) {
	var calls atomic.Int64
	var ok atomic.Bool // always 500
	srv := healthServer(t, &calls, &ok, 0)
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "config.json")
	a := NewApp()
	a.SetConfigStore(config.OpenPath(path))
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	focus(t, tt, "Daemon URL field")
	tt.Type(srv.URL)
	click(t, tt, "Connect & Save")
	waitUI(t, tt, func() bool { return calls.Load() >= 1 && a.connState.Peek() != "connecting" })
	if a.connState.Peek() != "setup" {
		t.Fatalf("failed first run connState = %q, want setup", a.connState.Peek())
	}
	if a.onboardErr.Peek() == "" {
		t.Fatal("first-run card did not receive the error summary")
	}
	// The failed host must NOT be persisted (save-intent failed).
	if got := config.OpenPath(path).Hosts(); len(got) != 0 {
		t.Fatalf("failed save-intent wrote hosts: %+v", got)
	}
}

// A corrupt config file stays untouched until a real mutation — the
// initial watcher fires must not clobber it.
func TestCorruptConfigNotOverwrittenByWatchers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}

	a := NewApp()
	a.SetConfigStore(config.OpenPath(path))
	tt := newTester(t, a.View, 1280, 800)
	defer tt.Close()
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	data, _ := os.ReadFile(path)
	if string(data) != "{not json" {
		t.Fatalf("corrupt config was overwritten by init: %q", data)
	}
	if a.cfg().LoadError() == nil {
		t.Fatal("corrupt config did not report LoadError")
	}
}

// blockedHealthBackend is a mockBackend whose Health waits on a
// channel (ignoring context cancellation) so a stale reply can be
// released deterministically AFTER a newer dial completed.
type blockedHealthBackend struct {
	mockBackend
	release chan struct{}
	done    chan struct{}
}

func (b *blockedHealthBackend) Health(ctx context.Context) (map[string]any, error) {
	<-b.release // ignore ctx: the reply lands whenever it lands
	b.done <- struct{}{}
	return map[string]any{"status": "ok"}, nil // SUCCESS — the test is whether the stale apply ever runs
}

// A stale Health reply (even a successful one) must not touch the
// config or the state once a newer dial has completed.
func TestStaleHealthDoesNotWrite(t *testing.T) {
	var fastCalls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	fast := healthServer(t, &fastCalls, &ok, 0)
	defer fast.Close()

	path := filepath.Join(t.TempDir(), "config.json")
	a := NewApp()
	a.SetConfigStore(config.OpenPath(path))
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()

	// Release the stale reply; wait on the specific Health-post barrier
	// (onHealthPosted for the stale generation), then drain it.
	stalePosted := make(chan int, 1)
	a.onHealthPosted = func(gen int) {
		if gen == 1 {
			stalePosted <- gen
		}
	}
	rel := make(chan struct{})
	blocked := &blockedHealthBackend{release: rel, done: make(chan struct{}, 1)}
	req := connectReq{intent: intentSave, name: "slow", url: "http://slow:7777"}
	a.lastReq = req
	a.connURL = req.url
	a.connState.Set("connecting")
	a.beginWith(blocked, req)
	tt.Frame()
	// Supersede with a fast healthy dial.
	a.connectAs(connectReq{intent: intentHost, url: fast.URL})
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	close(rel)
	<-blocked.done
	select {
	case <-stalePosted:
	case <-time.After(3 * time.Second):
		t.Fatal("stale Health callback was never enqueued")
	}

	tt.Frame()
	if a.connState.Peek() != "online" {
		t.Fatalf("stale reply changed state: %q", a.connState.Peek())
	}
	if a.connURL != fast.URL {
		t.Fatalf("stale reply rewrote endpoint: %q", a.connURL)
	}
	if got := config.OpenPath(path).Hosts(); len(got) != 0 {
		t.Fatalf("stale save-intent wrote config: %+v", got)
	}
}

// A store that cannot write reports WriteError — and the UI surfaces
// it instead of silently displaying the wrong host.
func TestStoreWriteFailureSurfaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.Mkdir(path, 0700); err != nil { // a directory, not a file
		t.Fatal(err)
	}
	s := config.OpenPath(path)
	if err := s.SetTheme("light"); err == nil {
		t.Fatal("write into a directory path reported success")
	}
	if s.WriteError() == nil {
		t.Fatal("WriteError not recorded")
	}
	if err := s.SetFontSize(15); err == nil {
		t.Fatal("second failing write reported success")
	}
}

// Desktop Local (This Machine): with nothing configured, the app
// auto-connects to the built-in endpoint at start — zero config.
func TestLocalAutoConnectOnFirstRun(t *testing.T) {
	var calls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	srv := healthServer(t, &calls, &ok, 0)
	defer srv.Close()

	a := NewApp()
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.SetLocalEndpoint(srv.URL, "loctok")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.hostName.Peek() != "Local (This Machine)" {
		t.Fatalf("hostName = %q", a.hostName.Peek())
	}
	// The built-in host never lands in the config file.
	if len(a.cfg().Hosts()) != 0 {
		t.Fatalf("local connect wrote hosts: %+v", a.cfg().Hosts())
	}
}

// An unreachable saved remote lands on the offline card WITH a
// Switch to Local entry — clicking it dials the built-in endpoint.
func TestOfflineCardSwitchToLocal(t *testing.T) {
	var calls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	local := healthServer(t, &calls, &ok, 0)
	defer local.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	store := config.OpenPath(path)
	h, _ := store.UpsertHost(config.HostConfig{Name: "dead-box", URL: "http://127.0.0.1:1", Token: "t"})
	_ = store.SetActiveHost(h.ID)

	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint(local.URL, "loctok")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "offline" })
	waitUI(t, tt, func() bool { return textsHave(tt, "Switch to Local") })
	click(t, tt, "Switch to Local")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.hostName.Peek() != "Local (This Machine)" {
		t.Fatalf("hostName = %q", a.hostName.Peek())
	}
	// Local never overwrites the saved selection on disk.
	cur, _ := config.OpenPath(path).ActiveHost()
	if cur.Name != "dead-box" {
		t.Fatalf("local connect clobbered saved host: %+v", cur)
	}
}

// Connected to host B while the store fails to persist the selection:
// the UI must show B's identity and the save-failure notice — never
// fall back to displaying still-active host A. Writes fail because the
// config file was moved aside and a directory now sits at its path
// (no chmod, works for any user).
func TestConnectedIdentitySurvivesPersistFailure(t *testing.T) {
	var callsA, callsB atomic.Int64
	var okA, okB atomic.Bool
	okA.Store(true)
	okB.Store(true)
	srvA := authHealthServer(t, "atok", &callsA, &okA)
	defer srvA.Close()
	srvB := authHealthServer(t, "btok", &callsB, &okB)
	defer srvB.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	seed := config.OpenPath(path)
	ha, _ := seed.UpsertHost(config.HostConfig{Name: "alpha-box", URL: srvA.URL, Token: "atok"})
	_, _ = seed.UpsertHost(config.HostConfig{Name: "beta-box", URL: srvB.URL, Token: "btok"})
	_ = seed.SetActiveHost(ha.ID)

	// Load the saved config into memory, then make the path unwritable
	// by replacing the file with a directory at the same path while
	// keeping the original file intact as a backup.
	store := config.OpenPath(path)
	backup := filepath.Join(dir, "config.orig.json")
	if err := os.Rename(path, backup); err != nil {
		t.Fatalf("move config aside: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("occupy config path: %v", err)
	}

	a := NewApp()
	a.SetConfigStore(store)
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	// Start reconnects saved active host A.
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.hostName.Peek() != "alpha-box" {
		t.Fatalf("startup hostName = %q, want alpha-box", a.hostName.Peek())
	}

	// Real path: open Settings, click Connect on beta-box.
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "beta-box") })
	click(t, tt, "Connect beta-box")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" && a.hostName.Peek() == "beta-box" })
	if callsB.Load() == 0 {
		t.Fatal("beta-box never dialed")
	}
	if a.connectedURL.Peek() != srvB.URL {
		t.Fatalf("connectedURL = %q, want B %q", a.connectedURL.Peek(), srvB.URL)
	}
	if a.persistErr.Peek() == "" {
		t.Fatal("persist failure not surfaced")
	}
	// The thin amber banner is visible in the workspace and can be
	// dismissed by the real close control.
	waitUI(t, tt, func() bool { return textsHave(tt, a.persistErr.Peek()) })
	click(t, tt, "Dismiss notice")
	waitUI(t, tt, func() bool { return a.persistErr.Peek() == "" })
	// In-memory and on-disk original config still show A active.
	if cur, _ := store.ActiveHost(); cur.ID != ha.ID {
		t.Fatalf("in-memory selection changed to %+v", cur)
	}
	cur, _ := config.OpenPath(backup).ActiveHost()
	if cur.ID != ha.ID || cur.Name != "alpha-box" {
		t.Fatalf("original config changed: %+v", cur)
	}
}

// typeInto replaces the contents of a labelled text field using the
// real focus/select-all/type interaction.
func typeInto(t *testing.T, tt *ui.Tester, label, value string) {
	t.Helper()
	click(t, tt, label)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(value)
	tt.Frame()
}

// countExactText counts exactly-matching rendered text labels.
func countExactText(tt *ui.Tester, want string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == want {
			n++
		}
	}
	return n
}

// authHealthServer is a minimal healthy daemon that records whether
// protected requests carried the expected bearer token.
func authHealthServer(t *testing.T, wantToken string, calls *atomic.Int64, ok *atomic.Bool) *httptest.Server {
	t.Helper()
	var wrongAuth atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+wantToken {
			wrongAuth.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !ok.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		srv.Close()
		if wrongAuth.Load() > 0 {
			t.Errorf("protected request used the wrong bearer token (%d times)", wrongAuth.Load())
		}
	})
	return srv
}

// Settings pins Local above saved hosts, keeps exactly one Active
// marker, supports real-click add/edit/delete, and never leaks the
// built-in Local token into the UI or the saved config.
func TestSettingsLocalPinnedAndHostLifecycle(t *testing.T) {
	var localCalls, betaCalls, gammaCalls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	local := authHealthServer(t, "loc-secret", &localCalls, &ok)
	beta := authHealthServer(t, "tok-beta", &betaCalls, &ok)
	gamma := authHealthServer(t, "tok-gamma", &gammaCalls, &ok)

	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	hb, _ := store.UpsertHost(config.HostConfig{Name: "beta-box", URL: beta.URL, Token: "tok-beta"})

	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint(local.URL, "loc-secret")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 900)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	if a.hostName.Peek() != localHostName {
		t.Fatalf("auto-connect hostName = %q, want Local", a.hostName.Peek())
	}

	// The sidebar Host area pins a Local entry; clicking it while
	// already connected to Local is a true no-op (no re-dial).
	click(t, tt, "Local host: "+localHostName)
	tt.Frame()
	if a.connGen != 1 {
		t.Fatalf("clicking active Local re-dialed (connGen=%d)", a.connGen)
	}

	// Settings: Local pinned above beta-box, exactly one Active marker.
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "beta-box") })
	if n := countExactText(tt, "Active"); n != 1 {
		t.Fatalf("Active markers = %d, want 1 (Local only)", n)
	}
	if a.isConnectedURL(beta.URL) {
		t.Fatal("saved host marked active while Local is connected")
	}
	// Local credentials never appear in UI text or form inputs.
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "loc-secret") {
			t.Fatalf("Local token leaked into UI text %q", txt)
		}
	}
	if a.daemonURLIn.Peek() != "" || a.tokenIn.Peek() != "" {
		t.Fatalf("Local credentials pre-filled into form: %q / %q", a.daemonURLIn.Peek(), a.tokenIn.Peek())
	}
	if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "loc-secret") {
		t.Fatal("Local token written to config file")
	}

	// Connect to the saved LAN host via the real button.
	click(t, tt, "Connect beta-box")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" && a.hostName.Peek() == "beta-box" })
	if betaCalls.Load() == 0 {
		t.Fatal("beta-box never dialed")
	}
	if cur, _ := store.ActiveHost(); cur.ID != hb.ID {
		t.Fatalf("active host = %+v, want beta-box", cur)
	}
	// Reopen Settings: only beta-box is Active now.
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "beta-box") })
	if n := countExactText(tt, "Active"); n != 1 {
		t.Fatalf("Active markers = %d, want 1 (beta only)", n)
	}
	if a.isConnectedURL(local.URL) {
		t.Fatal("Local still marked active while remote is connected")
	}

	// Switch to Local: Local becomes the only active identity; the
	// saved remote stays the persisted selection.
	click(t, tt, "Switch to Local")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" && a.hostName.Peek() == localHostName })
	if cur, _ := store.ActiveHost(); cur.ID != hb.ID {
		t.Fatalf("Switch to Local clobbered saved selection: %+v", cur)
	}

	// Add a host through the form with real typing and button click.
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "beta-box") })
	typeInto(t, tt, "Host name field", "gamma-box")
	typeInto(t, tt, "Daemon URL field", gamma.URL)
	typeInto(t, tt, "Token field", "tok-gamma")
	click(t, tt, "Add host")
	waitUI(t, tt, func() bool { return a.hostName.Peek() == "gamma-box" && a.connState.Peek() == "online" })
	foundGamma := false
	for _, h := range store.Hosts() {
		if h.Name == "gamma-box" && h.URL == gamma.URL {
			foundGamma = true
		}
	}
	if !foundGamma {
		t.Fatalf("added host missing from store: %+v", store.Hosts())
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "gamma-box") })
	if n := countExactText(tt, "Active"); n != 1 {
		t.Fatalf("Active markers after add = %d, want 1", n)
	}

	// Edit gamma-box: rename it and Save.
	click(t, tt, "Edit gamma-box")
	tt.Frame()
	typeInto(t, tt, "Host name field", "gamma-renamed")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" && a.hostName.Peek() == "gamma-renamed"
	})
	waitUI(t, tt, func() bool {
		for _, h := range store.Hosts() {
			if h.Name == "gamma-renamed" {
				return true
			}
		}
		return false
	})
	// The row rebuilds with the renamed delete label (the form input
	// still holds the typed name, so match the row's action label).
	waitUI(t, tt, func() bool { _, ok := tt.Find("Delete gamma-renamed"); return ok })

	// Delete gamma-renamed through the row icon button.
	click(t, tt, "Delete gamma-renamed")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Delete gamma-renamed"); return !ok })
	for _, h := range store.Hosts() {
		if h.Name == "gamma-renamed" {
			t.Fatalf("deleted host still in store: %+v", h)
		}
	}
}

// Stored font sizes outside the segmented control's 13..16 range must
// survive View mount — the selector is display-only.
func TestOutOfRangeFontSizeSurvivesMount(t *testing.T) {
	for _, fs := range []float32{12, 17, 18} {
		path := filepath.Join(t.TempDir(), "config.json")
		store := config.OpenPath(path)
		if err := store.SetFontSize(fs); err != nil {
			t.Fatal(err)
		}
		a := NewApp()
		a.SetConfigStore(store)
		tt := newTester(t, a.View, 1280, 800)
		tt.Frame()
		if a.fontSizeSel.Peek() != fs {
			t.Fatalf("font size %v stomped to %v", fs, a.fontSizeSel.Peek())
		}
		if got := config.OpenPath(path).FontSize(); got != fs {
			t.Fatalf("font size %v rewritten to %v on disk", fs, got)
		}
		tt.Close()
	}
}

// Sensitive URLs are rejected by the form, and dial errors never echo
// userinfo or token anywhere in the UI signals.
func TestSensitiveURLRejectedAndErrorsSafe(t *testing.T) {
	a := NewApp()
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	tt := newTester(t, a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	a.daemonURLIn.Set("http://user:secret@10.0.0.1:7777/x?q=1")
	a.Connect()
	if a.connGen != 0 {
		t.Fatal("userinfo URL was dialed")
	}
	if a.onboardErr.Peek() == "" {
		t.Fatal("sensitive URL not rejected")
	}

	// A token-bearing URL's error text must not leak the token (port 1
	// refuses immediately — no dial timeout).
	a.daemonURLIn.Set("http://127.0.0.1:1")
	a.tokenIn.Set("supertoken123")
	a.Connect()
	waitUI(t, tt, func() bool { return a.connDetail.Peek() != "" || a.connErr.Peek() != "" })
	for _, s := range []string{a.connDetail.Peek(), a.connErr.Peek(), a.onboardErr.Peek()} {
		if len(s) > 0 && (strings.Contains(s, "supertoken123") || strings.Contains(s, "secret")) {
			t.Fatalf("credential leaked into UI: %q", s)
		}
	}
}

// The real footer theme toggle persists; a restart re-reads it.
func TestThemePersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	a := NewApp()
	a.SetConfigStore(config.OpenPath(path))
	tt := newTester(t, a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	click(t, tt, "Toggle theme")
	tt.Frame()
	s2 := config.OpenPath(path)
	if s2.Theme() != "light" {
		t.Fatalf("theme not persisted, got %q", s2.Theme())
	}
	a2 := NewApp()
	a2.SetConfigStore(s2)
	if a2.darkMode.Peek() {
		t.Fatal("second app did not load light theme")
	}
}

// Editing host A must never leak A's token or editHostID into a later
// Connect / add-host submission, and switching hosts must leave A's
// stored record untouched. Two real servers with distinct tokens catch
// both failures.
func TestSettingsEditIsolationNoTokenLeak(t *testing.T) {
	var localCalls, alphaCalls, betaCalls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	local := authHealthServer(t, "loc-secret", &localCalls, &ok)
	alpha := authHealthServer(t, "tok-alpha", &alphaCalls, &ok)
	beta := authHealthServer(t, "tok-beta", &betaCalls, &ok)

	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	ha, _ := store.UpsertHost(config.HostConfig{Name: "alpha-box", URL: alpha.URL, Token: "tok-alpha"})
	hb, _ := store.UpsertHost(config.HostConfig{Name: "beta-box", URL: beta.URL, Token: "tok-beta"})

	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint(local.URL, "loc-secret")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 900)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })

	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "alpha-box") && textsHave(tt, "beta-box") })

	// Start editing alpha-box, then Cancel edit: the editor fields and
	// id must be wiped, and the connect/first-run form must stay clean.
	click(t, tt, "Edit alpha-box")
	waitUI(t, tt, func() bool { return a.editHostID.Peek() == ha.ID })
	if a.hostFormToken.Peek() != "tok-alpha" {
		t.Fatalf("edit form token = %q, want alpha token", a.hostFormToken.Peek())
	}
	if a.tokenIn.Peek() != "" || a.daemonURLIn.Peek() != "" {
		t.Fatalf("edit filled connect form: %q / %q", a.daemonURLIn.Peek(), a.tokenIn.Peek())
	}
	click(t, tt, "Cancel edit")
	waitUI(t, tt, func() bool {
		return a.editHostID.Peek() == "" && a.hostFormToken.Peek() == "" &&
			a.hostFormURL.Peek() == "" && a.hostFormName.Peek() == ""
	})

	// Start editing alpha-box again, then connect to beta-box directly.
	// The abandoned edit must be cleared and beta-box must dial with its
	// own token; alpha-box's record must not be overwritten.
	click(t, tt, "Edit alpha-box")
	waitUI(t, tt, func() bool { return a.editHostID.Peek() == ha.ID })
	click(t, tt, "Connect beta-box")
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" && a.isConnectedURL(beta.URL)
	})
	if a.editHostID.Peek() != "" || a.hostFormToken.Peek() != "" {
		t.Fatalf("edit state survived host switch: id=%q token=%q", a.editHostID.Peek(), a.hostFormToken.Peek())
	}
	if a.tokenIn.Peek() != "" || a.daemonURLIn.Peek() != "" {
		t.Fatalf("host switch leaked tokens into connect form: %q / %q", a.daemonURLIn.Peek(), a.tokenIn.Peek())
	}
	if betaCalls.Load() == 0 {
		t.Fatal("beta-box was never dialed")
	}
	var gotA, gotB config.HostConfig
	for _, h := range store.Hosts() {
		switch h.ID {
		case ha.ID:
			gotA = h
		case hb.ID:
			gotB = h
		}
	}
	if gotA.URL != alpha.URL || gotA.Token != "tok-alpha" || gotA.Name != "alpha-box" {
		t.Fatalf("alpha record mutated: %+v", gotA)
	}
	if gotB.URL != beta.URL || gotB.Token != "tok-beta" || gotB.Name != "beta-box" {
		t.Fatalf("beta record mutated: %+v", gotB)
	}
}

// A desktop remote dial that fails — even with no saved host (env
// endpoint or a failed Settings add) — enters the Offline card so
// Switch to Local is reachable. Mobile stays in setup with inline error.
func TestDesktopRemoteFailureWithoutSavedHostOffline(t *testing.T) {
	var localCalls atomic.Int64
	var ok atomic.Bool
	ok.Store(true)
	local := authHealthServer(t, "loc-secret", &localCalls, &ok)
	deadOK := new(atomic.Bool)
	dead := healthServer(t, new(atomic.Int64), deadOK, 0)

	// Case 1: env-provided unreachable remote endpoint, empty config.
	store1 := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	a := NewApp()
	a.SetConfigStore(store1)
	a.SetLocalEndpoint(local.URL, "loc-secret")
	a.SetEndpoint(dead.URL, "envtok")
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 900)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "offline" })
	if a.connState.Peek() != "offline" {
		t.Fatalf("env remote failure state = %q, want offline", a.connState.Peek())
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Switch to Local") })
	click(t, tt, "Switch to Local")
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" && a.hostName.Peek() == localHostName })
	tt.Close()

	// Case 2: start on Local, Settings add-host to an unreachable URL.
	store2 := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	b := NewApp()
	b.SetConfigStore(store2)
	b.SetLocalEndpoint(local.URL, "loc-secret")
	b.SetAsync(true)
	b.newWorkCtx()
	t.Cleanup(b.Close)
	tt2 := newTester(t, b.View, 1280, 900)
	tt2.Frame()
	waitUI(t, tt2, func() bool { return b.connState.Peek() == "online" })
	click(t, tt2, "Settings")
	waitUI(t, tt2, func() bool { return textsHave(tt2, "Add host") })
	typeInto(t, tt2, "Host name field", "dead-box")
	typeInto(t, tt2, "Daemon URL field", dead.URL)
	typeInto(t, tt2, "Token field", "tok-dead")
	click(t, tt2, "Add host")
	waitUI(t, tt2, func() bool { return b.connState.Peek() == "offline" })
	if len(store2.Hosts()) != 0 {
		t.Fatalf("failed add persisted host: %+v", store2.Hosts())
	}
	click(t, tt2, "Back to workspace")
	waitUI(t, tt2, func() bool { return textsHave(tt2, "Switch to Local") })
	click(t, tt2, "Switch to Local")
	waitUI(t, tt2, func() bool { return b.connState.Peek() == "online" && b.hostName.Peek() == localHostName })
	if len(store2.Hosts()) != 0 {
		t.Fatalf("Switch to Local wrote a saved host: %+v", store2.Hosts())
	}
}
