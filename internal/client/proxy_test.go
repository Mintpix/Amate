package client

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyModesBypassLoopbackAndRouteRemote(t *testing.T) {
	t.Run("manual proxy routes non-loopback", func(t *testing.T) {
		var hits atomic.Int32
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.URL.Host != "example.invalid:7777" {
				t.Fatalf("proxied host = %q", r.URL.Host)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer proxySrv.Close()
		u, _ := url.Parse(proxySrv.URL)
		tr, err := TransportFor("http://example.invalid:7777", "manual", u.String(), nil)
		if err != nil {
			t.Fatalf("TransportFor: %v", err)
		}
		resp, err := (&http.Client{Transport: tr, Timeout: 3 * time.Second}).Get("http://example.invalid:7777/healthz")
		if err != nil {
			t.Fatalf("Get through proxy: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || hits.Load() != 1 {
			t.Fatalf("status=%d hits=%d", resp.StatusCode, hits.Load())
		}
	})

	t.Run("loopback always direct", func(t *testing.T) {
		direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("direct"))
		}))
		defer direct.Close()
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("proxy must not receive loopback request: %s", r.URL)
		}))
		defer proxySrv.Close()
		u, _ := url.Parse(proxySrv.URL)
		for _, target := range []string{direct.URL, strings.Replace(direct.URL, "127.0.0.1", "localhost", 1)} {
			tr, err := TransportFor(target, "manual", u.String(), nil)
			if err != nil {
				t.Fatalf("TransportFor %s: %v", target, err)
			}
			resp, err := (&http.Client{Transport: tr, Timeout: 3 * time.Second}).Get(target)
			if err != nil {
				t.Fatalf("loopback Get %s: %v", target, err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("status = %d", resp.StatusCode)
			}
		}
	})

	t.Run("none disables environment proxy", func(t *testing.T) {
		tr, err := TransportFor("http://example.invalid:7777", "none", "http://ignored:8080", nil)
		if err != nil {
			t.Fatal(err)
		}
		if tr.Proxy != nil {
			req, _ := http.NewRequest("GET", "http://example.invalid:7777", nil)
			if got, err := tr.Proxy(req); err != nil || got != nil {
				t.Fatalf("none proxy = %v, %v", got, err)
			}
		}
	})

	t.Run("invalid manual proxy is redacted", func(t *testing.T) {
		_, err := TransportFor("http://example.invalid:7777", "manual", "ftp://user:secret@proxy", nil)
		if err == nil {
			t.Fatal("expected validation error")
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "ftp://") || strings.Contains(err.Error(), "user") {
			t.Fatalf("error leaked proxy details: %v", err)
		}
	})
}
