//go:build !android && !ios

package client

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/daemon"
	"amate/internal/protocol"
)

func startLoopbackTestDaemon(t *testing.T, token string) (*httptest.Server, *Client) {
	t.Helper()
	st, err := daemon.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := daemon.NewManager(st, daemon.ManagerOptions{DaemonURL: "http://127.0.0.1", Token: token})
	srv := daemon.NewServer(mgr, token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
		mgr.Close(context.Background())
	})
	return ts, New(ts.URL, token)
}

func startEchoTarget(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.Port, func() { _ = ln.Close() }
}

func waitLoopbackState(t *testing.T, f *LoopbackForward, want string) protocol.LoopbackStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := f.Status()
		if st.State == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("loopback never reached %q; status=%+v", want, f.Status())
	return protocol.LoopbackStatus{}
}

func TestLoopbackForwardEchoCancelReleasesPortAndHidesToken(t *testing.T) {
	const token = "loopback-secret-token"
	_, cl := startLoopbackTestDaemon(t, token)
	targetPort, stopTarget := startEchoTarget(t)
	defer stopTarget()
	var mu sync.Mutex
	var states []string
	f, err := cl.StartLoopbackForward(context.Background(), targetPort, LoopbackOptions{
		ProbeBase: 5 * time.Millisecond, ProbeMax: 20 * time.Millisecond,
		OnStatus: func(st protocol.LoopbackStatus) {
			mu.Lock()
			states = append(states, st.State)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitLoopbackState(t, f, "active")
	if !strings.HasPrefix(f.LocalAddr(), "127.0.0.1:") {
		t.Fatalf("forward bound non-loopback address %q", f.LocalAddr())
	}
	conn, err := net.Dial("tcp", f.LocalAddr())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "hello-loopback"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("hello-loopback"))
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "hello-loopback" {
		t.Fatalf("echo=%q err=%v", buf, err)
	}
	stJSON, _ := json.Marshal(f.Status())
	if strings.Contains(string(stJSON), token) || strings.Contains(f.Status().LastError, token) {
		t.Fatalf("token leaked in status: %s", stJSON)
	}
	// Cancel while a connection is still open must close it and free the port.
	localAddr := f.LocalAddr()
	f.Cancel()
	select {
	case <-f.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("forward cleanup did not finish after cancel")
	}
	f.Wait()
	f.Cancel() // idempotent
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("active forwarded connection still open after cancel")
	}
	_ = conn.Close()
	rebound, err := net.Listen("tcp", localAddr)
	if err != nil {
		t.Fatalf("port %s not released after cancel: %v", localAddr, err)
	}
	_ = rebound.Close()
	if got := f.Status().State; got != "stopped" {
		t.Fatalf("state after cancel = %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(states, ",")
	if !strings.Contains(joined, "probing") || !strings.Contains(joined, "active") {
		t.Fatalf("status transitions = %s", joined)
	}
}

func TestLoopbackProbeBackoffAndStatus(t *testing.T) {
	const token = "backoff-secret"
	_, cl := startLoopbackTestDaemon(t, token)
	var mu sync.Mutex
	calls := 0
	var seen []string
	f, err := cl.StartLoopbackForward(context.Background(), 65000, LoopbackOptions{
		ProbeBase: 5 * time.Millisecond, ProbeMax: 20 * time.Millisecond,
		probe: func(ctx context.Context, port int) (bool, string, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n <= 2 {
				return false, "target port not reachable", nil
			}
			return true, "", nil
		},
		OnStatus: func(st protocol.LoopbackStatus) {
			mu.Lock()
			seen = append(seen, st.State)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f.Cancel()
		f.Wait()
	}()
	st := waitLoopbackState(t, f, "active")
	if st.Attempts != 2 {
		t.Fatalf("attempts = %d want 2", st.Attempts)
	}
	if strings.Contains(st.LastError, token) {
		t.Fatalf("token leaked: %+v", st)
	}
	mu.Lock()
	joined := strings.Join(seen, ",")
	mu.Unlock()
	if !strings.Contains(joined, "probing") || !strings.Contains(joined, "retrying") || !strings.Contains(joined, "active") {
		t.Fatalf("transitions = %s", joined)
	}
	// The default schedule caps at 30s: 2s, 4s, 8s, 16s, 30s, 30s.
	want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, w := range want {
		if got := NextLoopbackProbeDelay(i+1, DefaultLoopbackProbeBase, DefaultLoopbackProbeMax); got != w {
			t.Fatalf("attempt %d delay = %v want %v", i+1, got, w)
		}
	}
	if _, err := cl.StartLoopbackForward(context.Background(), 0, LoopbackOptions{}); err == nil {
		t.Fatal("target port 0 should be rejected")
	}
}

func TestLoopbackTunnelAuthFailureDoesNotLeakToken(t *testing.T) {
	const token = "wrong-secret-token"
	_, cl := startLoopbackTestDaemon(t, token)
	cl.Token = "invalid-token-value"
	targetPort, stopTarget := startEchoTarget(t)
	defer stopTarget()
	f, err := cl.StartLoopbackForward(context.Background(), targetPort, LoopbackOptions{
		ProbeBase: 5 * time.Millisecond, ProbeMax: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f.Cancel()
		f.Wait()
	}()
	st := waitLoopbackState(t, f, "retrying")
	if strings.Contains(st.LastError, "invalid-token-value") || strings.Contains(st.LastError, token) {
		t.Fatalf("token leaked in probe status: %+v", st)
	}
	// The local listener stays bound during retries, but forwarding fails
	// closed on a rejected tunnel without surfacing credentials.
	conn, err := net.Dial("tcp", f.LocalAddr())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	_, _ = io.WriteString(conn, "x")
	_, _ = conn.Read(make([]byte, 1))
	_ = conn.Close()
	if strings.Contains(f.Status().LastError, "invalid-token-value") {
		t.Fatalf("token leaked after tunnel rejection: %+v", f.Status())
	}
}

func TestLoopbackForwardProbeCancelledOnParentContext(t *testing.T) {
	_, cl := startLoopbackTestDaemon(t, "ctx-token")
	ctx, cancel := context.WithCancel(context.Background())
	f, err := cl.StartLoopbackForward(ctx, 65001, LoopbackOptions{
		ProbeBase: 50 * time.Millisecond, ProbeMax: 100 * time.Millisecond,
		probe: func(ctx context.Context, port int) (bool, string, error) {
			return false, "target port not reachable", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	localAddr := f.LocalAddr()
	cancel()
	select {
	case <-f.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("forward did not stop when parent context cancelled")
	}
	rebound, err := net.Listen("tcp", localAddr)
	if err != nil {
		t.Fatalf("port not released after parent cancel: %v", err)
	}
	_ = rebound.Close()
	_ = http.MethodGet
}
