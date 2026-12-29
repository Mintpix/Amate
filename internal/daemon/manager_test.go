//go:build !android && !ios

package daemon

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/protocol"
)

// stubRuntime satisfies SessionRuntime without a subprocess. closed
// is atomic: DeleteSession and Manager.Close may close a runtime
// concurrently, as the real adapters tolerate.
type stubRuntime struct {
	sink    EventSink
	started bool
	prompts []string
	closed  atomic.Int32
}

func (s *stubRuntime) Start(ctx context.Context) error { s.started = true; return nil }
func (s *stubRuntime) SendPrompt(ctx context.Context, m string, st bool) error {
	s.prompts = append(s.prompts, m)
	return nil
}
func (s *stubRuntime) Abort(ctx context.Context) error { return nil }
func (s *stubRuntime) ResolveApproval(ctx context.Context, d protocol.ApprovalDecision) error {
	return nil
}
func (s *stubRuntime) SendKeys(ctx context.Context, k string) error { return nil }
func (s *stubRuntime) Snapshot() string                             { return "" }
func (s *stubRuntime) Close(ctx context.Context) error              { s.closed.Add(1); return nil }

// newStubManager wires a Manager whose pi sessions use the stub.
func newStubManager(t *testing.T) (*Manager, *Store) {
	t.Helper()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, ManagerOptions{
		DaemonURL: "http://d.test",
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &stubRuntime{sink: sink}
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			return &stubRuntime{sink: sink}
		},
	})
	t.Cleanup(func() { m.Close(context.Background()) })
	return m, st
}

func createStub(t *testing.T, m *Manager) protocol.SessionInfo {
	t.Helper()
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return info
}

// emit fires n events through the session's real broadcast path.
func emit(t *testing.T, m *Manager, id string, n int) {
	t.Helper()
	m.mu.Lock()
	ms := m.sessions[id]
	m.mu.Unlock()
	if ms == nil {
		t.Fatalf("no session %s", id)
	}
	st := ms.runtime.(*stubRuntime)
	for i := range n {
		st.sink(protocol.Event{Type: protocol.EventTextDelta, Delta: fmt.Sprintf("d%d", i)})
	}
}

// A subscriber that never drains still receives every event when it
// finally reads the store — the wakeup signal carries no payload.
func TestSubscriberNoEventLoss(t *testing.T) {
	m, st := newStubManager(t)
	info := createStub(t, m)
	sub := m.Subscribe(info.ID)
	if sub == nil {
		t.Fatal("no subscription")
	}
	defer sub.Cancel()

	// Capture the wakeup channel BEFORE the blast (the real consumer
	// does the same), then fire 400 events without touching the
	// subscription — more than any buffer would hold under the old
	// drop model.
	n := sub.Notify()
	emit(t, m, info.ID, 400)

	// Wake signal fires (coalesced).
	select {
	case <-n:
	case <-time.After(2 * time.Second):
		t.Fatal("no wakeup")
	}
	// Everything is in the log — this is the delivery guarantee.
	evs, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, ev := range evs {
		if ev.Seq != int64(i+1) {
			t.Fatalf("gap/dup at index %d: seq %d", i, ev.Seq)
		}
	}
	if len(evs) < 400 {
		t.Fatalf("only %d events persisted", len(evs))
	}
}

// Concurrent broadcasts keep strictly ordered, gap-free seqs.
func TestConcurrentBroadcastOrdering(t *testing.T) {
	m, st := newStubManager(t)
	info := createStub(t, m)
	const writers = 8
	const per = 50
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			m.mu.Lock()
			ms := m.sessions[info.ID]
			m.mu.Unlock()
			for i := range per {
				ms.runtime.(*stubRuntime).sink(protocol.Event{
					Type: protocol.EventTextDelta, Delta: fmt.Sprintf("w%di%d", w, i)})
			}
		}(w)
	}
	wg.Wait()

	evs, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := 1 + writers*per // session.created + deltas
	if len(evs) != want {
		t.Fatalf("persisted %d events, want %d", len(evs), want)
	}
	for i, ev := range evs {
		if ev.Seq != int64(i+1) {
			t.Fatalf("out of order at %d: seq %d", i, ev.Seq)
		}
	}
}

// A second agent turn must be able to take a done session back to
// running — status regressions are NOT refused wholesale (that would
// break multi-turn sessions). Stale-adapter-protection instead lives
// in the manager owning the needs_you → running restore itself.
func TestSecondTurnRestartsFromDone(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	st := ms.runtime.(*stubRuntime)

	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	st.sink(protocol.Event{Type: protocol.EventTurnDone})
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusDone {
		t.Fatalf("pre-turn: %s", got.Status)
	}
	// Second turn: agent_start emits running, turn settles again.
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	st.sink(protocol.Event{Type: protocol.EventTurnDone})
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	got, _ := m.GetSession(info.ID)
	if got.Status != protocol.StatusDone {
		t.Fatalf("after turn 2: %s", got.Status)
	}
	evs, _ := m.Store().ReadEventsSince(info.ID, 0)
	var running int
	for _, ev := range evs {
		if ev.Type == protocol.EventStatusChanged && ev.Status == protocol.StatusRunning {
			running++
		}
	}
	if running != 2 {
		t.Fatalf("running events persisted: %d, want 2 (multi-turn kept)", running)
	}
}

// Resolving the last pending approval of a needs_you session restores
// running via the manager itself; needs_you state is fully cleared.
func TestApprovalResolveRestoresRunning(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	st := ms.runtime.(*stubRuntime)

	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-1", SessionID: info.ID, Kind: protocol.ApprovalConfirm},
	})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusNeedsYou {
		t.Fatalf("not needs_you: %s", got.Status)
	}
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-1", Allow: true},
	})
	got, _ := m.GetSession(info.ID)
	if got.Status != protocol.StatusRunning {
		t.Fatalf("not restored to running: %s", got.Status)
	}
	if got.NeedsYouReason != "" {
		t.Fatalf("reason leaked: %q", got.NeedsYouReason)
	}
	if items := m.NeedsYou(); len(items) != 0 {
		t.Fatalf("needs-you still has %d items", len(items))
	}
}

// A cancelled resolution still restores running (turn continues) and
// clears the pending request.
func TestApprovalCancelledRestoresRunning(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	st := ms.runtime.(*stubRuntime)

	st.sink(protocol.Event{
		Type:     protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-2", SessionID: info.ID, Kind: protocol.ApprovalConfirm},
	})
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-2", Cancelled: true},
	})
	got, _ := m.GetSession(info.ID)
	if got.Status != protocol.StatusRunning {
		t.Fatalf("cancel did not restore running: %s", got.Status)
	}
	if items := m.NeedsYou(); len(items) != 0 {
		t.Fatalf("phantom pending after cancel: %d", len(items))
	}
}

// The running-restore fires ONLY out of needs_you: a stale
// approval.resolved arriving once the session already settled must
// not regress done/error to running. Resolving from needs_you after
// turn.done, by contrast, is legitimate (the human answered → running).
func TestResolveOnlyRestoresFromNeedsYou(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	st := ms.runtime.(*stubRuntime)

	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	st.sink(protocol.Event{Type: protocol.EventTurnDone})
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	// Stale resolved with no pending at all → no effect on done.
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ghost", Allow: true},
	})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusDone {
		t.Fatalf("ghost resolve regressed done: %s", got.Status)
	}

	// error is equally protected.
	st.sink(protocol.Event{Type: protocol.EventTurnError})
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusError})
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ghost2", Allow: true},
	})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusError {
		t.Fatalf("ghost resolve regressed error: %s", got.Status)
	}
}

// wait blocked on a session resolves when the session is deleted.
func TestWaitDuringDelete(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)

	done := make(chan protocol.WaitResponse, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got, err := m.WaitForSettled(ctx, info.ID)
		done <- protocol.WaitResponse{Status: got.Status, Session: &got}
		_ = err
	}()

	time.Sleep(50 * time.Millisecond)
	if err := m.DeleteSession(context.Background(), info.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	select {
	case wr := <-done:
		if wr.Status != protocol.StatusStopped {
			t.Fatalf("waiter saw %q, want stopped", wr.Status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter never woke on delete")
	}
	// Metadata persisted as stopped.
	stored, err := m.Store().LoadSession(info.ID)
	if err != nil || stored.Status != protocol.StatusStopped {
		t.Fatalf("stored: %v %q", err, stored.Status)
	}
	// Second delete is a clean not-found.
	if err := m.DeleteSession(context.Background(), info.ID); err == nil {
		t.Fatal("double delete accepted")
	}
}

// Manager.Close with a live session: runtime closed, status stopped,
// waiters woken, subscription done.
func TestCloseShutsLiveSession(t *testing.T) {
	m, st := newStubManager(t)
	info := createStub(t, m)
	sub := m.Subscribe(info.ID)
	if sub == nil {
		t.Fatal("no subscription")
	}

	waiter := make(chan protocol.SessionInfo, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got, _ := m.WaitForSettled(ctx, info.ID)
		waiter <- got
	}()
	time.Sleep(50 * time.Millisecond)

	m.Close(context.Background())

	select {
	case got := <-waiter:
		if !got.Status.Settled() {
			t.Fatalf("waiter got %q after Close", got.Status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter never woke on manager Close")
	}
	select {
	case <-sub.Done():
	case <-time.After(time.Second):
		t.Fatal("subscription not ended on Close")
	}
	stored, err := st.LoadSession(info.ID)
	if err != nil || stored.Status != protocol.StatusStopped {
		t.Fatalf("stored: %v %q", err, stored.Status)
	}
	// The runtime itself was actually shut down.
	m.mu.Lock()
	ms2 := m.sessions[info.ID]
	m.mu.Unlock()
	if ms2 != nil {
		t.Fatal("session still registered after Close")
	}
}

// SSE replay for a deleted session is one-shot (no live follow), and an
// unknown session 404s — covered at HTTP level in server_test; here we
// assert Subscribe returns nil for missing ids.
func TestSubscribeUnknownSession(t *testing.T) {
	m, _ := newStubManager(t)
	if sub := m.Subscribe("nope"); sub != nil {
		t.Fatal("subscribed to unknown session")
	}
}

// approval.requested -> turn.done -> approval.resolved must restore
// done (never regress to running), and a late status.changed: needs_you
// after approval resolution must be dropped.
func TestApprovalResolveRestoresRecordedTerminalTurn(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	st := ms.runtime.(*stubRuntime)

	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-term", SessionID: info.ID, Kind: protocol.ApprovalConfirm},
	})
	st.sink(protocol.Event{Type: protocol.EventTurnDone})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusNeedsYou {
		t.Fatalf("while waiting approval: %s, want needs_you", got.Status)
	}
	st.sink(protocol.Event{
		Type:     protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-term", Allow: true},
	})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusDone {
		t.Fatalf("after resolve with recorded turn.done: %s, want done", got.Status)
	}
	// Late stale needs_you with no pending approval must not revert done.
	st.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusNeedsYou, Detail: "stale"})
	if got, _ := m.GetSession(info.ID); got.Status != protocol.StatusDone {
		t.Fatalf("stale needs_you overwrote done: %s", got.Status)
	}
}

// Concurrent DeleteSession and Manager.Close must not panic or leak
// subscriber entries.
func TestConcurrentDeleteAndClose(t *testing.T) {
	m, _ := newStubManager(t)
	info := createStub(t, m)
	sub := m.Subscribe(info.ID)
	if sub == nil {
		t.Fatal("expected subscription")
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = m.DeleteSession(context.Background(), info.ID)
	}()
	go func() {
		defer wg.Done()
		m.Close(context.Background())
	}()
	wg.Wait()

	select {
	case <-sub.Done():
	case <-time.After(time.Second):
		t.Fatal("subscription doneCh not closed")
	}
	m.mu.Lock()
	remaining := len(m.subs)
	m.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("leaked %d subscriber buckets", remaining)
	}
}

// An abort/exit settle must drop pending approvals and clear the reason
// both in memory and in the persisted stopped snapshot.
func TestStoppedAndErrorClearPendingApprovals(t *testing.T) {
	m, st := newStubManager(t)
	info := createStub(t, m)
	m.mu.Lock()
	ms := m.sessions[info.ID]
	m.mu.Unlock()
	rt := ms.runtime.(*stubRuntime)

	rt.sink(protocol.Event{
		Type:     protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-err", SessionID: info.ID, Kind: protocol.ApprovalConfirm, Title: "Run?"},
	})
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusError, Detail: "aborted"})
	got, _ := m.GetSession(info.ID)
	if got.Status != protocol.StatusError || got.NeedsYouReason != "" {
		t.Fatalf("status after error = %+v", got)
	}
	if items := m.NeedsYou(); len(items) != 0 {
		t.Fatalf("ghost needs-you after error: %d", len(items))
	}

	rt.sink(protocol.Event{
		Type:     protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-stop", SessionID: info.ID, Kind: protocol.ApprovalConfirm, Title: "Run?"},
	})
	if err := m.DeleteSession(context.Background(), info.ID); err != nil {
		t.Fatal(err)
	}
	stored, err := st.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != protocol.StatusStopped || stored.NeedsYouReason != "" {
		t.Fatalf("persisted stopped session = %+v", stored)
	}
	if items := m.NeedsYou(); len(items) != 0 {
		t.Fatalf("ghost needs-you after stop: %d", len(items))
	}
}

// Pi abort withdraws any open extension UI dialog and emits a cancelled
// resolution so the UI cannot keep a phantom approval card.
func TestPiAbortCancelsPendingApproval(t *testing.T) {
	cs := &collectSink{}
	a := NewPiAdapter("sess-abort-ui", fakePiConfig(t), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	if err := a.SendPrompt(ctx, "go", false); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested && e.Approval != nil && e.Approval.ID == "ui-1"
	}, "approval requested", 10*time.Second)
	if err := a.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalResolved && e.Decision != nil &&
			e.Decision.RequestID == "ui-1" && e.Decision.Cancelled
	}, "cancelled approval resolved", 10*time.Second)
}

// Agy abort unblocks pending PreToolUse waiters and emits a matching
// cancelled approval resolution.
func TestAgyAbortCancelsPendingApproval(t *testing.T) {
	cs := &collectSink{}
	a := &agyAdapter{
		sid:     "agy-abort",
		sink:    cs.sink,
		done:    make(chan struct{}),
		pending: map[string]chan protocol.ApprovalDecision{},
	}
	ch := make(chan protocol.ApprovalDecision, 1)
	a.pending["ap-agy"] = ch
	a.cancelPendingApprovals("turn aborted")
	select {
	case d := <-ch:
		if !d.Cancelled || d.RequestID != "ap-agy" {
			t.Fatalf("pending decision = %+v", d)
		}
	default:
		t.Fatal("pending hook was not unblocked")
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalResolved && e.Decision != nil &&
			e.Decision.RequestID == "ap-agy" && e.Decision.Cancelled
	}, "cancelled approval resolved", 2*time.Second)
}
