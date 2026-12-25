//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"
)

// startDaemon launches run() against a free port and returns its addr
// plus a cancel that triggers graceful shutdown.
func startDaemon(t *testing.T, args ...string) (string, context.CancelFunc, chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	stderr := log.New(io.Discard, "", 0)
	done := make(chan error, 1)
	full := append([]string{"--addr", addr, "--data-dir", t.TempDir()}, args...)
	go func() { done <- run(ctx, full, stderr) }()
	return addr, cancel, done
}

// testClient is a dedicated client with a hard timeout —
// http.DefaultClient has none and can hang a test forever.
var testClient = &http.Client{Timeout: 5 * time.Second}

func waitHealthy(t *testing.T, addr string, tokens ...string) {
	t.Helper()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		req, _ := http.NewRequest("GET", "http://"+addr+"/healthz", nil)
		if len(tokens) > 0 && tokens[0] != "" {
			req.Header.Set("Authorization", "Bearer "+tokens[0])
		}
		resp, err := client.Do(req)
		if err == nil {
			code := resp.StatusCode
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if code == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon did not come up within 5s")
}

func TestHealthzContract(t *testing.T) {
	addr, cancel, done := startDaemon(t)
	defer cancel()
	waitHealthy(t, addr)

	resp, err := testClient.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	// Close before shutdown: an open keep-alive connection makes
	// httpSrv.Shutdown wait out its deadline.
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if body["status"] != "ok" || body["service"] != "amated" {
		t.Fatalf("healthz body: %v", body)
	}

	// /healthz is GET-only: other methods must 405, unauthenticated.
	resp2, err := testClient.Post("http://"+addr+"/healthz", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz: %d, want 405", resp2.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v on shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown did not complete within 10s")
	}
}

func TestTokenAuth(t *testing.T) {
	addr, cancel, _ := startDaemon(t, "--token", "s3cret")
	defer cancel()
	waitHealthy(t, addr, "s3cret")

	// M0 contract: /healthz itself requires the bearer when --token is set.
	resp, err := testClient.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("healthz no token: %d, want 401", resp.StatusCode)
	}

	resp, err = testClient.Get("http://" + addr + "/api/v1/sessions")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d, want 401", resp.StatusCode)
	}

	req, _ := http.NewRequest("GET", "http://"+addr+"/api/v1/sessions", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err = testClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with token: %d, want 200", resp.StatusCode)
	}
}

func TestGracefulShutdown(t *testing.T) {
	_, cancel, done := startDaemon(t)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v, want nil on graceful shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return within 10s of cancellation")
	}
}

// A TCP connection that never sends a request sits in StateNew: net/http
// exempts those from idle reaping for a hardcoded 5s. ReadHeaderTimeout
// must reap it sooner, so Shutdown stays inside its grace window and
// run() still returns cleanly (force-close fallback covers the rest).
func TestStragglerConnectionShutdown(t *testing.T) {
	addr, cancel, done := startDaemon(t)
	waitHealthy(t, addr)

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() // no request is ever written

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v on shutdown with straggler conn", err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("shutdown blocked by a silent TCP connection")
	}
}

func TestBadFlags(t *testing.T) {
	stderr := log.New(io.Discard, "", 0)
	if err := run(context.Background(), []string{"--bogus"}, stderr); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestDefaultDataDir(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/xdg-test")
	if got := defaultDataDir(); got != "/tmp/xdg-test/amate" {
		t.Fatalf("data dir: %q", got)
	}
	fmt.Println("default:", defaultDataDir())
}
