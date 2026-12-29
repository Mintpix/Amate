//go:build !android && !ios

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amate/internal/appupdate"

	"github.com/egoist/mygo"
)

func releaseServer(t *testing.T, status *int, body *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(*status)
		_, _ = w.Write([]byte(*body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The desktop updater's non-packaged fallback talks to the release API
// over real HTTP and never offers self-install without a signed update.
func TestDesktopUpdaterFallbackCheck(t *testing.T) {
	status := http.StatusOK
	body := `{"tag_name":"v9.9.9","body":"release notes",` +
		`"html_url":"https://example.test/v9.9.9",` +
		`"published_at":"2026-12-27T10:00:00Z"}`
	srv := releaseServer(t, &status, &body)
	u := &desktopUpdater{
		checker:       &appupdate.Checker{Client: srv.Client(), APIURL: srv.URL, Current: "0.2.12"},
		nativeEnabled: func() bool { return false },
	}
	info, err := u.Check(context.Background())
	if err != nil || info == nil {
		t.Fatalf("Check = %+v err=%v", info, err)
	}
	if info.Version != "9.9.9" || info.Notes != "release notes" ||
		info.ReleaseURL != "https://example.test/v9.9.9" || info.CanInstall {
		t.Fatalf("fallback info = %+v", info)
	}
	if err := u.Install(context.Background(), nil); err == nil {
		t.Fatal("Install without a pending signed update should fail")
	}
	status = http.StatusForbidden
	body = `{"message":"rate limit"}`
	if _, err := u.Check(context.Background()); err == nil {
		t.Fatal("expected HTTP error from release API")
	}
}

// A packaged build whose release has no signed MyGo manifests falls
// back to public release discovery, clears any stale pending signed
// update, and still refuses self-install.
func TestDesktopUpdaterNativeManifestFailureFallsBack(t *testing.T) {
	status := http.StatusOK
	body := `{"tag_name":"v9.9.9","body":"release notes",` +
		`"html_url":"https://example.test/v9.9.9",` +
		`"published_at":"2026-12-27T10:00:00Z"}`
	srv := releaseServer(t, &status, &body)
	u := &desktopUpdater{
		checker:       &appupdate.Checker{Client: srv.Client(), APIURL: srv.URL, Current: "0.2.12"},
		pending:       &mygo.Update{Version: "1.0.0"},
		nativeEnabled: func() bool { return true },
		nativeCheck: func(context.Context) (*mygo.Update, error) {
			return nil, errors.New("update manifest not found")
		},
	}
	info, err := u.Check(context.Background())
	if err != nil || info == nil || info.Version != "9.9.9" || info.CanInstall {
		t.Fatalf("fallback Check = %+v err=%v", info, err)
	}
	u.mu.Lock()
	pending := u.pending
	u.mu.Unlock()
	if pending != nil {
		t.Fatalf("stale pending update survived fresh fallback check: %+v", pending)
	}
	if err := u.Install(context.Background(), nil); err == nil {
		t.Fatal("fallback must never arm signed self-install")
	}
}

func TestDesktopUpdaterNativeSuccessAndPendingReset(t *testing.T) {
	status := http.StatusOK
	body := `{"tag_name":"v9.9.9"}`
	srv := releaseServer(t, &status, &body)
	signed := &mygo.Update{Version: "2.0.0", Notes: "signed notes"}
	calls := 0
	u := &desktopUpdater{
		checker:       &appupdate.Checker{Client: srv.Client(), APIURL: srv.URL, Current: "0.2.12"},
		pending:       &mygo.Update{Version: "stale"},
		nativeEnabled: func() bool { return true },
		nativeCheck: func(context.Context) (*mygo.Update, error) {
			calls++
			if calls == 1 {
				return signed, nil
			}
			return nil, nil
		},
	}
	info, err := u.Check(context.Background())
	if err != nil || info == nil || info.Version != "2.0.0" ||
		!info.CanInstall || info.Notes != "signed notes" {
		t.Fatalf("native Check = %+v err=%v", info, err)
	}
	u.mu.Lock()
	if u.pending != signed {
		t.Fatalf("pending = %+v, want signed update", u.pending)
	}
	u.mu.Unlock()
	// A nil, nil native result means the signed manifest is present and
	// not newer than the running version; it must not fall through to
	// the release API even though that API would offer 9.9.9.
	info, err = u.Check(context.Background())
	if err != nil || info != nil {
		t.Fatalf("up-to-date native Check = %+v err=%v", info, err)
	}
	u.mu.Lock()
	pending := u.pending
	u.mu.Unlock()
	if pending != nil {
		t.Fatalf("pending not cleared on fresh check: %+v", pending)
	}
}

// Release checks use the configured outbound proxy for public hosts while
// loopback targets remain direct.
func TestDesktopUpdaterFallbackCheckUsesManualProxy(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Host != "releases.example.test" {
			t.Errorf("proxy request host = %q", r.URL.Host)
		}
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","html_url":"https://example.test/v9.9.9"}`))
	}))
	defer proxy.Close()
	u := &desktopUpdater{
		checker:       &appupdate.Checker{APIURL: "http://releases.example.test/latest", Current: "0.2.12"},
		nativeEnabled: func() bool { return false },
	}
	u.SetProxy("manual", proxy.URL)
	info, err := u.Check(context.Background())
	if err != nil || info == nil || info.Version != "9.9.9" || hits != 1 {
		t.Fatalf("proxy Check = %+v err=%v hits=%d", info, err, hits)
	}
	if !strings.HasPrefix(proxy.URL, "http://") {
		t.Fatalf("unexpected proxy URL %q", proxy.URL)
	}
}
