//go:build !android && !ios

package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"
)

// The global /api/v1/events stream advertises capabilities and emits
// sessions.changed on lifecycle mutations, not fixed polling.
func TestGlobalSessionEventsStream(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(ctx)
	}()
	cli := client.New(ts.URL, "")

	info, err := cli.HostInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hasCap := false
	for _, c := range info.Capabilities {
		if c == "session-events" {
			hasCap = true
		}
	}
	if !hasCap {
		t.Fatalf("capabilities = %v, want session-events", info.Capabilities)
	}

	opened := make(chan struct{})
	changed := make(chan struct{}, 4)
	streamCtx, stopStream := context.WithCancel(ctx)
	streamDone := make(chan error, 1)
	go func() {
		streamDone <- cli.StreamSessionsChanged(streamCtx, func() {
			close(opened)
		}, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	select {
	case <-opened:
	case err := <-streamDone:
		t.Fatalf("events stream closed before open: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("events stream never opened")
	}

	created, err := cli.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: cwd, Name: "events",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("create session emitted no sessions.changed")
	}

	if err := cli.DeleteSession(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("stop session emitted no sessions.changed")
	}

	if _, err := cli.ArchiveSession(ctx, created.ID, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("archive session emitted no sessions.changed")
	}

	stopStream()
	select {
	case <-streamDone:
	case <-time.After(5 * time.Second):
		t.Fatal("events stream did not stop on cancel")
	}
}

// The global events route is protected by the same Bearer auth as the
// rest of the API and does not accept ?token= (it is not a session
// stream route).
func TestGlobalEventsRequiresBearer(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{DaemonURL: "http://daemon.test"})
	ts := httptest.NewServer(NewServer(mgr, "secret-token").Handler())
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()

	resp, err := http.Get(ts.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no bearer status = %d, want 401", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/v1/events?token=secret-token")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query token status = %d, want 401", resp.StatusCode)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bearer status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content-type = %q", got)
	}
	cancel()
}
