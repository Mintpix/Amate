//go:build !android && !ios

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"amate/internal/config"
	amateui "amate/internal/ui"
)

func TestDetachedEndpointRoundTripAndHealth(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ep := detachedEndpoint{URL: srv.URL, Token: "tok", PID: 12345}
	if err := writeDetachedEndpoint(ep); err != nil {
		t.Fatal(err)
	}
	got, ok := readDetachedEndpoint()
	if !ok || got != ep {
		t.Fatalf("round trip = %+v ok=%v", got, ok)
	}
	if !detachedAlive(ep) {
		t.Fatal("healthy endpoint reported dead")
	}
	bad := ep
	bad.Token = "wrong"
	if detachedAlive(bad) {
		t.Fatal("wrong token reported alive")
	}
	removeDetachedEndpoint()
	if _, ok := readDetachedEndpoint(); ok {
		t.Fatal("endpoint still present after remove")
	}
}

func TestLocalDaemonRunnerRestartReplacesDetachedDaemon(t *testing.T) {
	origStart, origKill := startDetachedFn, killDetachedFn
	t.Cleanup(func() { startDetachedFn, killDetachedFn = origStart, origKill })
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if err := store.SetKeepServerRunning(true); err != nil {
		t.Fatal(err)
	}
	app := amateui.NewApp()
	starts, kills := 0, 0
	detachedAlive := false
	startDetachedFn = func(string, string) (string, string, func(), error) {
		starts++
		detachedAlive = true
		return fmt.Sprintf("http://127.0.0.1:%d", 9000+starts), fmt.Sprintf("tok%d", starts), func() {}, nil
	}
	killDetachedFn = func() {
		if detachedAlive {
			kills++
		}
		detachedAlive = false
	}
	r := newLocalDaemonRunner(app, store, "/pi", "/agy")
	r.start()
	if starts != 1 || !detachedAlive {
		t.Fatalf("initial start=%d alive=%v", starts, detachedAlive)
	}
	r.restart()
	if starts != 2 || kills != 1 || !detachedAlive {
		t.Fatalf("restart starts=%d kills=%d alive=%v", starts, kills, detachedAlive)
	}
	r.close()
}

func TestKillDetachedEndpointDoesNotSignalDeadPID(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	ep := detachedEndpoint{URL: "http://127.0.0.1:1", Token: "tok", PID: os.Getpid()}
	if err := writeDetachedEndpoint(ep); err != nil {
		t.Fatal(err)
	}
	killDetachedEndpoint()
	if _, ok := readDetachedEndpoint(); ok {
		t.Fatal("stale endpoint file not removed")
	}
}
