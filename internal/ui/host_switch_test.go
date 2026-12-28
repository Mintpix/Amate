package ui

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

type switchableBackend struct {
	*mockBackend
	listCalls atomic.Int32
}

func (s *switchableBackend) ListConversations(ctx context.Context) ([]protocol.SessionInfo, error) {
	s.listCalls.Add(1)
	return s.mockBackend.ListConversations(ctx)
}

type switchableStreamBackend struct {
	*switchableBackend
	onceStart sync.Once
	onceEnd   sync.Once
	opened    chan struct{}
	ended     chan struct{}
	mu        sync.Mutex
	onChange  func()
	onOpen    func()
}

func newSwitchableStreamBackend(m *mockBackend) *switchableStreamBackend {
	return &switchableStreamBackend{
		switchableBackend: &switchableBackend{mockBackend: m},
		opened:            make(chan struct{}),
		ended:             make(chan struct{}),
	}
}

func (s *switchableStreamBackend) StreamSessionsChanged(ctx context.Context, onOpen func(), onChange func()) error {
	s.mu.Lock()
	s.onOpen = onOpen
	s.onChange = onChange
	s.mu.Unlock()
	if onOpen != nil {
		onOpen()
	}
	s.onceStart.Do(func() { close(s.opened) })
	<-ctx.Done()
	s.onceEnd.Do(func() { close(s.ended) })
	return ctx.Err()
}

func (s *switchableStreamBackend) fireChange() {
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

type failingStreamBackend struct {
	*switchableBackend
	attempts atomic.Int32
}

func (s *failingStreamBackend) StreamSessionsChanged(ctx context.Context, onOpen func(), onChange func()) error {
	s.attempts.Add(1)
	return errors.New("stream unavailable")
}

func waitFrameFor(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not reached (texts %q)", tt.Texts())
}

func TestHostSwitchIsolatesStreamsSessionsAndDrafts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	urlA, urlB := "http://192.168.1.31:7777", "http://192.168.1.32:7777"
	hA, err := store.UpsertHost(config.HostConfig{Name: "box-a", URL: urlA, Token: "tok-a"})
	if err != nil {
		t.Fatal(err)
	}
	hB, err := store.UpsertHost(config.HostConfig{Name: "box-b", URL: urlB, Token: "tok-b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveHost(hA.ID); err != nil {
		t.Fatal(err)
	}
	keyA, keyB := endpointIdentity(urlA), endpointIdentity(urlB)
	if err := store.SetLastSession(keyA, "s-a1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetLastSession(keyB, "s-b1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDraft(keyA, "s-a1", "draft on A"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDraft(keyB, "s-b1", "draft on B"); err != nil {
		t.Fatal(err)
	}

	mA := newMock()
	mA.sessions = []protocol.SessionInfo{{ID: "s-a1", Name: "A session", Agent: protocol.AgentPi, Status: protocol.StatusIdle}}
	mA.hostInfo = protocol.HostInfo{OS: "linux", Arch: "amd64", Capabilities: []string{"session-events"}}
	backendA := newSwitchableStreamBackend(mA)

	mB := newMock()
	mB.sessions = []protocol.SessionInfo{{ID: "s-b1", Name: "B session", Agent: protocol.AgentPi, Status: protocol.StatusIdle}}
	mB.hostInfo = protocol.HostInfo{OS: "linux", Arch: "amd64"} // no session-events capability
	backendB := &switchableBackend{mockBackend: mB}

	a := NewApp()
	a.SetConfigStore(store)
	a.SetAsync(true)
	a.started = true
	a.connTick = 10 * time.Millisecond
	a.connIdlePoll = 20 * time.Millisecond
	a.connActivePoll = 20 * time.Millisecond
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1000, 700)
	tt.Frame()

	a.beginWith(backendA, connectReq{intent: intentHost, hostID: hA.ID, name: hA.Name, url: urlA, token: hA.Token})
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" && a.eventsLive && a.activeID.Peek() == "s-a1"
	})
	select {
	case <-backendA.opened:
	default:
		t.Fatal("host A stream did not open")
	}
	genA := a.connGen
	if a.composer.Peek() != "draft on A" {
		t.Fatalf("host A draft = %q", a.composer.Peek())
	}
	if a.eventsForGen != genA || a.loopGen != genA {
		t.Fatalf("host A generations: events=%d loop=%d gen=%d", a.eventsForGen, a.loopGen, genA)
	}

	// A server-side change refreshes A's list through the push stream.
	mA.mu.Lock()
	mA.sessions = append(mA.sessions, protocol.SessionInfo{ID: "s-a2", Name: "A second", Agent: protocol.AgentPi, Status: protocol.StatusIdle})
	mA.mu.Unlock()
	backendA.fireChange()
	waitUI(t, tt, func() bool {
		for _, si := range a.sessions.Peek() {
			if si.ID == "s-a2" {
				return true
			}
		}
		return false
	})

	// Switch to B: A's stream context is cancelled, A's state is gone,
	// and B's own last session + draft are restored.
	a.beginWith(backendB, connectReq{intent: intentHost, hostID: hB.ID, name: hB.Name, url: urlB, token: hB.Token})
	select {
	case <-backendA.ended:
	case <-time.After(3 * time.Second):
		t.Fatal("host A stream context was not cancelled on switch")
	}
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" && a.activeID.Peek() == "s-b1"
	})
	genB := a.connGen
	if genB == genA {
		t.Fatal("host switch did not advance connection generation")
	}
	if a.composer.Peek() != "draft on B" {
		t.Fatalf("host B draft = %q", a.composer.Peek())
	}
	list := a.sessions.Peek()
	if len(list) != 1 || list[0].ID != "s-b1" {
		t.Fatalf("host B sessions = %+v", list)
	}
	if a.eventsLive || a.eventsDisabled || a.eventsForGen != 0 || a.loopGen != genB {
		t.Fatalf("host B generations: live=%v disabled=%v eventsGen=%d loopGen=%d gen=%d",
			a.eventsLive, a.eventsDisabled, a.eventsForGen, a.loopGen, genB)
	}

	// A's stale change callback after the switch must not touch B.
	backendA.fireChange()
	for range 4 {
		tt.Frame()
	}
	list = a.sessions.Peek()
	if len(list) != 1 || list[0].ID != "s-b1" || a.activeID.Peek() != "s-b1" {
		t.Fatalf("stale host A callback changed host B: sessions=%+v active=%q", list, a.activeID.Peek())
	}

	// Without capability B uses fallback polling.
	before := backendB.listCalls.Load()
	waitUI(t, tt, func() bool { return backendB.listCalls.Load() > before })
}

func TestEventsDisabledResetsOnHostSwitchAndStreamRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	urlB, urlC := "http://192.168.1.42:7777", "http://192.168.1.43:7777"
	hB, _ := store.UpsertHost(config.HostConfig{Name: "fail-b", URL: urlB, Token: "tb"})
	hC, _ := store.UpsertHost(config.HostConfig{Name: "good-c", URL: urlC, Token: "tc"})
	_ = store.SetActiveHost(hB.ID)

	mB := newMock()
	mB.hostInfo = protocol.HostInfo{Capabilities: []string{"session-events"}}
	failB := &failingStreamBackend{switchableBackend: &switchableBackend{mockBackend: mB}}

	mC := newMock()
	mC.hostInfo = protocol.HostInfo{Capabilities: []string{"session-events"}}
	streamC := newSwitchableStreamBackend(mC)

	a := NewApp()
	a.SetConfigStore(store)
	a.SetAsync(true)
	a.started = true
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 900, 700)
	tt.Frame()

	a.beginWith(failB, connectReq{intent: intentHost, hostID: hB.ID, name: hB.Name, url: urlB, token: hB.Token})
	waitFrameFor(t, tt, 8*time.Second, func() bool { return a.eventsDisabled })
	if failB.attempts.Load() < 3 {
		t.Fatalf("failing stream attempts = %d, want >=3", failB.attempts.Load())
	}

	a.beginWith(streamC, connectReq{intent: intentHost, hostID: hC.ID, name: hC.Name, url: urlC, token: hC.Token})
	waitFrameFor(t, tt, 4*time.Second, func() bool {
		return a.connState.Peek() == "online" && a.eventsLive
	})
	select {
	case <-streamC.opened:
	default:
		t.Fatal("host C stream was not retried after switch reset")
	}
	if a.eventsDisabled {
		t.Fatal("eventsDisabled survived host switch")
	}
	if a.eventsForGen != a.connGen {
		t.Fatalf("host C eventsGen=%d gen=%d", a.eventsForGen, a.connGen)
	}
}
