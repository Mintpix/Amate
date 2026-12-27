//go:build !android && !ios

package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartLocalDaemonSmoke(t *testing.T) {
	// Keep Local-mode persistent data inside the test's temp cache dir,
	// never the developer's real cache or a shared /tmp path.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))

	url, token, stop, err := startLocalDaemon(context.Background())
	if err != nil {
		t.Fatalf("startLocalDaemon: %v", err)
	}
	if stop == nil {
		t.Fatal("no stop func")
	}
	t.Cleanup(stop)

	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("local url = %q, want loopback ephemeral", url)
	}
	if len(token) < 32 {
		t.Fatalf("random token too short: %d", len(token))
	}

	// /healthz requires the bearer token too (M0 contract) and answers
	// 200 when given it.
	resp0, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatalf("healthz no-token: %v", err)
	}
	_ = resp0.Body.Close()
	if resp0.StatusCode != 401 {
		t.Fatalf("healthz without token = %d, want 401", resp0.StatusCode)
	}
	hreq, _ := http.NewRequest(http.MethodGet, url+"/healthz", nil)
	hreq.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("healthz status = %d, want 200", resp.StatusCode)
	}

	// A protected route requires the generated bearer token.
	req, _ := http.NewRequest(http.MethodGet, url+"/api/v1/sessions", nil)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sessions no-token: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("sessions without token = %d, want 401", resp2.StatusCode)
	}
	req2, _ := http.NewRequest(http.MethodGet, url+"/api/v1/sessions", nil)
	req2.Header.Set("Authorization", "Bearer "+token)
	resp3, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("sessions with token: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != 200 {
		t.Fatalf("sessions with token = %d, want 200", resp3.StatusCode)
	}

	// Stop shuts the listener down and is idempotent.
	stop()
	stop()
	if _, err := http.Get(url + "/healthz"); err == nil {
		t.Fatal("daemon still answering after stop")
	}
}

func TestStartLocalDaemonHonorsContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))

	ctx, cancel := context.WithCancel(context.Background())
	url, _, stop, err := startLocalDaemon(ctx)
	if err != nil {
		t.Fatalf("startLocalDaemon: %v", err)
	}
	t.Cleanup(stop)
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := http.Get(url + "/healthz"); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon still answering after context cancellation")
}
