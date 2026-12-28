package ui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"
)

type changeStreamMock struct {
	*mockBackend
	opened  chan struct{}
	changes chan struct{}
	once    sync.Once
	calls   atomic.Int32
}

func (s *changeStreamMock) StreamSessionsChanged(ctx context.Context, onOpen func(), onChange func()) error {
	s.calls.Add(1)
	if onOpen != nil {
		onOpen()
	}
	s.once.Do(func() { close(s.opened) })
	for {
		select {
		case <-s.changes:
			if onChange != nil {
				onChange()
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func waitFrameUntil(t *testing.T, tt interface{ Frame() }, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition never became true")
}

// Status light derives from host reachability, auth acceptance and
// stream state instead of the old connect-only flag.
func TestConnectionStatusDerivesHealthAuthAndStream(t *testing.T) {
	a := NewApp()
	a.connURL = "http://192.168.1.5:7777"
	a.connState.Set("online")
	a.hostHealth.Set("healthy")
	a.authState.Set("ok")
	a.streamState.Set("live")
	if got := a.connectionStateKey(); got != "online" {
		t.Fatalf("healthy online key = %q", got)
	}
	if got := a.connectionStatusText(); got != "online" {
		t.Fatalf("healthy status text = %q", got)
	}

	a.streamState.Set("reconnecting")
	if got := a.connectionStateKey(); got != "reconnecting" {
		t.Fatalf("reconnecting key = %q", got)
	}
	if got := a.connectionStatusText(); got != "reconnecting" {
		t.Fatalf("reconnecting status text = %q", got)
	}

	a.streamState.Set("live")
	a.hostHealth.Set("unreachable")
	if got := a.connectionStateKey(); got != "offline" {
		t.Fatalf("unreachable key = %q", got)
	}

	a.applyAuthRejected(&client.HTTPError{Method: "GET", Path: "/api/v1/sessions", Status: 401})
	if got := a.connectionStateKey(); got != "token-rejected" {
		t.Fatalf("auth rejected key = %q", got)
	}
	if !strings.Contains(a.connErr.Peek(), "Token rejected") {
		t.Fatalf("auth error = %q", a.connErr.Peek())
	}
	if a.online.Peek() {
		t.Fatal("auth rejection left online true")
	}

	// A successful health probe restores online and refreshes the list.
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-recovered", Name: "recovered", Agent: protocol.AgentPi, Status: protocol.StatusIdle}}
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	t.Cleanup(a.Close)
	a.applyHealthResult(1, m, nil)
	if a.connectionStateKey() != "online" || !a.online.Peek() {
		t.Fatalf("health recovery key=%q online=%v", a.connectionStateKey(), a.online.Peek())
	}
	if len(a.sessions.Peek()) != 1 || a.sessions.Peek()[0].ID != "s-recovered" {
		t.Fatalf("recovered sessions = %+v", a.sessions.Peek())
	}
}

// Capability-probed global events refresh the conversation list on a
// mutation without waiting for a fixed poll tick.
func TestSessionEventsStreamTriggersListRefresh(t *testing.T) {
	m := &changeStreamMock{
		mockBackend: newMock(),
		opened:      make(chan struct{}),
		changes:     make(chan struct{}, 1),
	}
	hostInfo := protocol.HostInfo{OS: "linux", Arch: "amd64", Capabilities: []string{"session-events"}}
	m.hostInfo = hostInfo

	a := NewApp()
	a.SetBackend(m)
	a.SetAsync(true)
	a.started = true
	a.connGen = 1
	a.connURL = "http://192.168.1.5:7777"
	a.endpointIn.Set(a.connURL)
	a.connState.Set("online")
	a.hostHealth.Set("healthy")
	a.authState.Set("ok")
	a.online.Set(true)
	hi := hostInfo
	a.hostInfo.Set(&hi)
	a.newWorkCtx()
	t.Cleanup(a.Close)

	tt := newTester(t, a.View, 800, 600)
	a.startSessionEvents(1, m)
	waitFrameUntil(t, tt, func() bool {
		select {
		case <-m.opened:
			return true
		default:
			return false
		}
	})
	if m.calls.Load() != 1 {
		t.Fatalf("stream connects = %d, want 1", m.calls.Load())
	}

	m.mu.Lock()
	m.sessions = []protocol.SessionInfo{{ID: "s-live", Name: "appeared", Agent: protocol.AgentPi, Status: protocol.StatusIdle}}
	m.mu.Unlock()
	m.changes <- struct{}{}
	waitFrameUntil(t, tt, func() bool {
		list := a.sessions.Peek()
		return len(list) == 1 && list[0].ID == "s-live"
	})
}
