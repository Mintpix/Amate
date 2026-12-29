//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

// queueTestRuntime is a controllable SessionRuntime for queue, fork and
// approval form tests. It emits real events through the manager sink.
type queueTestRuntime struct {
	sid  string
	sink EventSink

	mu        sync.Mutex
	prompts   []string
	steers    []bool
	imageLens []int
	sendErr   error
	resolved  []protocol.ApprovalDecision
	resolveCh chan protocol.ApprovalDecision
	fmtErr    map[string]error
}

func (r *queueTestRuntime) Start(ctx context.Context) error { return nil }
func (r *queueTestRuntime) SendPrompt(ctx context.Context, m string, steer bool) error {
	return r.SendPromptImages(ctx, m, steer, nil)
}
func (r *queueTestRuntime) SendPromptImages(ctx context.Context, m string, steer bool, images []protocol.ImageAttachment) error {
	r.mu.Lock()
	err := r.sendErr
	if err == nil {
		r.prompts = append(r.prompts, m)
		r.steers = append(r.steers, steer)
		r.imageLens = append(r.imageLens, len(images))
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	r.sink(protocol.Event{Type: protocol.EventUserMessage, Text: m})
	r.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	return nil
}
func (r *queueTestRuntime) Abort(ctx context.Context) error { return nil }
func (r *queueTestRuntime) ResolveApproval(ctx context.Context, d protocol.ApprovalDecision) error {
	r.mu.Lock()
	if err := r.fmtErr[d.RequestID]; err != nil {
		r.mu.Unlock()
		return err
	}
	r.resolved = append(r.resolved, d)
	ch := r.resolveCh
	r.mu.Unlock()
	r.sink(protocol.Event{Type: protocol.EventApprovalResolved, Decision: &d})
	if ch != nil {
		select {
		case ch <- d:
		default:
		}
	}
	return nil
}
func (r *queueTestRuntime) SendKeys(ctx context.Context, k string) error { return nil }
func (r *queueTestRuntime) Snapshot() string                             { return "" }
func (r *queueTestRuntime) Close(ctx context.Context) error              { return nil }

func (r *queueTestRuntime) promptList() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.prompts...)
}

func (r *queueTestRuntime) resolvedList() []protocol.ApprovalDecision {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]protocol.ApprovalDecision(nil), r.resolved...)
}

func newQueueManager(t *testing.T, dir string, rts *[]*queueTestRuntime) (*Manager, *Store) {
	t.Helper()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, ManagerOptions{
		DaemonURL:              "http://d.test",
		SkipNativeContextCheck: true,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			rt := &queueTestRuntime{sid: sid, sink: sink}
			*rts = append(*rts, rt)
			return rt
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			rt := &queueTestRuntime{sid: sid, sink: sink}
			*rts = append(*rts, rt)
			return rt
		},
	})
	return m, st
}

func latestRuntime(t *testing.T, rts []*queueTestRuntime) *queueTestRuntime {
	t.Helper()
	if len(rts) == 0 {
		t.Fatal("no runtime created")
	}
	return rts[len(rts)-1]
}

func runtimeFor(t *testing.T, m *Manager, id string) *queueTestRuntime {
	t.Helper()
	m.mu.Lock()
	ms := m.sessions[id]
	m.mu.Unlock()
	if ms == nil {
		t.Fatalf("session %s not live", id)
	}
	return ms.runtime.(*queueTestRuntime)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestQueueEditPauseDispatchAndPersistence(t *testing.T) {
	var rts []*queueTestRuntime
	m, st := newQueueManager(t, t.TempDir(), &rts)
	defer m.Close(context.Background())
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(), Name: "queue",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFor(t, m, info.ID)
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})

	first, err := m.EnqueuePrompt(context.Background(), info.ID, protocol.QueuePromptRequest{Message: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.EnqueuePrompt(context.Background(), info.ID, protocol.QueuePromptRequest{Message: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.EnqueuePrompt(context.Background(), info.ID, protocol.QueuePromptRequest{Message: "   "}); !errors.Is(err, ErrPromptEmpty) {
		t.Fatalf("empty enqueue error = %v", err)
	}
	// Running session keeps queued prompts without dispatching.
	time.Sleep(30 * time.Millisecond)
	if got := rt.promptList(); len(got) != 0 {
		t.Fatalf("dispatched while running: %v", got)
	}
	// Edit failure (empty text) leaves the queue untouched.
	if err := m.EditQueuedMessage(context.Background(), info.ID, first.ID, "  "); !errors.Is(err, ErrPromptEmpty) {
		t.Fatalf("edit empty error = %v", err)
	}
	got, _ := m.GetSession(info.ID)
	if len(got.Queue) != 2 || got.Queue[0].Message != "first" {
		t.Fatalf("queue after failed edit = %+v", got.Queue)
	}
	if err := m.EditQueuedMessage(context.Background(), info.ID, first.ID, "first edited"); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveQueuedMessage(context.Background(), info.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveQueuedMessage(context.Background(), info.ID, second.ID); !errors.Is(err, ErrQueueItemNotFound) {
		t.Fatalf("remove unknown error = %v", err)
	}
	if err := m.PauseQueue(context.Background(), info.ID, true, "hold"); err != nil {
		t.Fatal(err)
	}
	stored, err := st.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Queue) != 1 || stored.Queue[0].Message != "first edited" || !stored.QueuePaused || stored.QueuePausedReason != "hold" {
		t.Fatalf("persisted queue = %+v paused=%v reason=%q", stored.Queue, stored.QueuePaused, stored.QueuePausedReason)
	}
	// Settling while paused must not dispatch.
	rt.sink(protocol.Event{Type: protocol.EventTurnDone})
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	time.Sleep(30 * time.Millisecond)
	if got := rt.promptList(); len(got) != 0 {
		t.Fatalf("dispatched while paused: %v", got)
	}
	// Resuming dispatches the edited prompt (not steer).
	if err := m.PauseQueue(context.Background(), info.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed magic dispatch", func() bool { return len(rt.promptList()) == 1 })
	if got := rt.promptList(); got[0] != "first edited" {
		t.Fatalf("dispatched prompt = %q", got[0])
	}
	rt.mu.Lock()
	steer := rt.steers[0]
	rt.mu.Unlock()
	if steer {
		t.Fatal("queued dispatch must not steer")
	}
	got, _ = m.GetSession(info.ID)
	if len(got.Queue) != 0 {
		t.Fatalf("queue after dispatch = %+v", got.Queue)
	}
	evs, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	queueEvents := 0
	for _, ev := range evs {
		if ev.Type == protocol.EventQueueChanged {
			queueEvents++
		}
	}
	if queueEvents < 3 {
		t.Fatalf("persisted queue.changed events = %d", queueEvents)
	}
}

func TestQueueDispatchFailureRestoresAndPauses(t *testing.T) {
	var rts []*queueTestRuntime
	m, _ := newQueueManager(t, t.TempDir(), &rts)
	defer m.Close(context.Background())
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFor(t, m, info.ID)
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	if _, err := m.EnqueuePrompt(context.Background(), info.ID, protocol.QueuePromptRequest{Message: "keep me"}); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.sendErr = errors.New("pty write failed")
	rt.mu.Unlock()
	rt.sink(protocol.Event{Type: protocol.EventTurnDone})
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	waitFor(t, "queue paused after dispatch failure", func() bool {
		got, _ := m.GetSession(info.ID)
		return got.QueuePaused && len(got.Queue) == 1 && got.Queue[0].Message == "keep me"
	})
	got, _ := m.GetSession(info.ID)
	if !strings.Contains(got.QueuePausedReason, "pty write failed") {
		t.Fatalf("paused reason = %q", got.QueuePausedReason)
	}
}

func TestQueueSurvivesRestartAndResumesOnResumeSession(t *testing.T) {
	dir := t.TempDir()
	var rts []*queueTestRuntime
	m, _ := newQueueManager(t, dir, &rts)
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFor(t, m, info.ID)
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	if _, err := m.EnqueuePrompt(context.Background(), info.ID, protocol.QueuePromptRequest{Message: "after restart"}); err != nil {
		t.Fatal(err)
	}
	m.Close(context.Background())

	var rts2 []*queueTestRuntime
	m2, st2 := newQueueManager(t, dir, &rts2)
	defer m2.Close(context.Background())
	stored, err := st2.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Queue) != 1 || stored.Queue[0].Message != "after restart" {
		t.Fatalf("queue lost across restart: %+v", stored.Queue)
	}
	if _, err := m2.ResumeSession(context.Background(), info.ID); err != nil {
		t.Fatal(err)
	}
	rt2 := latestRuntime(t, rts2)
	waitFor(t, "queued prompt after resume", func() bool { return len(rt2.promptList()) == 1 })
	if got := rt2.promptList()[0]; got != "after restart" {
		t.Fatalf("resumed dispatch = %q", got)
	}
}

func TestForkSessionReplacesTextAndRollsBackOnFailure(t *testing.T) {
	var rts []*queueTestRuntime
	m, st := newQueueManager(t, t.TempDir(), &rts)
	defer m.Close(context.Background())
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(), Name: "source",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SendPrompt(context.Background(), info.ID, "original prompt", false); err != nil {
		t.Fatal(err)
	}
	evs, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var userSeq int64
	var sourceEventCount int
	for _, ev := range evs {
		if ev.Type == protocol.EventUserMessage {
			userSeq = ev.Seq
			sourceEventCount++
		}
	}
	if userSeq == 0 {
		t.Fatal("no user.message persisted")
	}
	// Invalid fork point fails without creating anything.
	if _, err := m.ForkSession(context.Background(), info.ID, protocol.ForkSessionRequest{Seq: 999999}); !errors.Is(err, ErrForkPointNotFound) {
		t.Fatalf("bad fork seq error = %v", err)
	}
	// Failing prompt send rolls the fork back: the created session is
	// stopped and archived, never left live or listed as active.
	origCreate := m.opts.NewPiRuntime
	var createdIDs []string
	m.opts.NewPiRuntime = func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
		createdIDs = append(createdIDs, sid)
		rt := &queueTestRuntime{sid: sid, sink: sink, sendErr: errors.New("send failed")}
		rts = append(rts, rt)
		return rt
	}
	_, err = m.ForkSession(context.Background(), info.ID, protocol.ForkSessionRequest{
		Seq: userSeq, Message: "edited prompt",
	})
	if err == nil || !strings.Contains(err.Error(), "send failed") {
		t.Fatalf("fork send error = %v", err)
	}
	m.opts.NewPiRuntime = origCreate
	if len(createdIDs) != 1 {
		t.Fatalf("created fork ids = %v", createdIDs)
	}
	if _, live := m.GetSession(createdIDs[0]); live {
		t.Fatal("rolled-back fork is still live")
	}
	rolled, err := st.LoadSession(createdIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if rolled.Status != protocol.StatusStopped || !rolled.Archived {
		t.Fatalf("rolled-back fork metadata = status %s archived %v", rolled.Status, rolled.Archived)
	}
	// Successful fork sends the replaced text and records the parent.
	forked, err := m.ForkSession(context.Background(), info.ID, protocol.ForkSessionRequest{
		Seq: userSeq, Message: "edited prompt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if forked.ParentSessionID != info.ID {
		t.Fatalf("fork parent = %q", forked.ParentSessionID)
	}
	forkRT := runtimeFor(t, m, forked.ID)
	if got := forkRT.promptList(); len(got) != 1 || got[0] != "edited prompt" {
		t.Fatalf("fork prompts = %v", got)
	}
	// Source conversation stays untouched.
	after, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range after {
		if ev.Type == protocol.EventUserMessage {
			count++
		}
	}
	if count != sourceEventCount {
		t.Fatalf("source user messages changed: %d -> %d", sourceEventCount, count)
	}
}

func TestApprovalFormValidationAndSessionScope(t *testing.T) {
	var rts []*queueTestRuntime
	m, _ := newQueueManager(t, t.TempDir(), &rts)
	defer m.Close(context.Background())
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFor(t, m, info.ID)
	reqID := "form-1"
	rt.sink(protocol.Event{
		Type:   protocol.EventApprovalRequested,
		Status: protocol.StatusNeedsYou,
		Approval: &protocol.ApprovalRequest{
			ID: reqID, SessionID: info.ID, Kind: protocol.ApprovalForm, Title: "Release form",
			Fields: []protocol.FormField{
				{ID: "version", Prompt: "Version", Kind: protocol.FormFieldText, Required: true},
				{ID: "count", Prompt: "Count", Kind: protocol.FormFieldNumber, Required: true},
				{ID: "target", Prompt: "Target", Kind: protocol.FormFieldSelect, Options: []string{"staging", "prod"}, Required: true},
				{ID: "checks", Prompt: "Checks", Kind: protocol.FormFieldMulti, Options: []string{"lint", "test"}},
				{ID: "confirm", Prompt: "Confirm", Kind: protocol.FormFieldConfirm, Required: true},
			},
		},
	})
	waitFor(t, "pending form", func() bool { return len(m.NeedsYou()) == 1 })

	// Missing required text field: rejected, pending stays open.
	err = m.ResolveApproval(context.Background(), reqID, protocol.ResolveApprovalRequest{
		Answers: []protocol.FormAnswer{
			{FieldID: "count", Value: "3"},
			{FieldID: "target", Value: "staging"},
			{FieldID: "confirm", Value: "true"},
		},
	})
	if !errors.Is(err, ErrFormInvalid) || !strings.Contains(err.Error(), "Version") {
		t.Fatalf("missing required error = %v", err)
	}
	if len(m.NeedsYou()) != 1 || len(rt.resolvedList()) != 0 {
		t.Fatal("invalid form submission must keep the request pending and unreached")
	}
	// Non-numeric number field: rejected.
	err = m.ResolveApproval(context.Background(), reqID, protocol.ResolveApprovalRequest{
		Answers: []protocol.FormAnswer{
			{FieldID: "version", Value: "1.2"},
			{FieldID: "count", Value: "three"},
			{FieldID: "target", Value: "staging"},
			{FieldID: "confirm", Value: "true"},
		},
	})
	if !errors.Is(err, ErrFormInvalid) || !strings.Contains(err.Error(), "number") {
		t.Fatalf("numeric validation error = %v", err)
	}
	// Unknown option rejected.
	err = m.ResolveApproval(context.Background(), reqID, protocol.ResolveApprovalRequest{
		Answers: []protocol.FormAnswer{
			{FieldID: "version", Value: "1.2"},
			{FieldID: "count", Value: "3"},
			{FieldID: "target", Value: "mars"},
			{FieldID: "confirm", Value: "true"},
		},
	})
	if !errors.Is(err, ErrFormInvalid) {
		t.Fatalf("unknown option error = %v", err)
	}
	// Valid submission reaches the runtime with canonical answers.
	err = m.ResolveApproval(context.Background(), reqID, protocol.ResolveApprovalRequest{
		Answers: []protocol.FormAnswer{
			{FieldID: "version", Value: " 1.2 "},
			{FieldID: "count", Value: "3"},
			{FieldID: "target", Selected: []string{"staging"}},
			{FieldID: "checks", Selected: []string{"lint", "test"}},
			{FieldID: "confirm", Value: "yes"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolved := rt.resolvedList()
	if len(resolved) != 1 || !resolved[0].Allow || len(resolved[0].Answers) != 5 {
		t.Fatalf("resolved form decision = %+v", resolved)
	}
	if resolved[0].Answers[0].Value != "1.2" || resolved[0].Answers[4].Value != "true" {
		t.Fatalf("canonical answers = %+v", resolved[0].Answers)
	}
	waitFor(t, "form cleared from needs-you", func() bool { return len(m.NeedsYou()) == 0 })

	// Session-scoped allow auto-resolves a repeat tool request.
	toolReq := func(id string) {
		rt.sink(protocol.Event{
			Type:   protocol.EventApprovalRequested,
			Status: protocol.StatusNeedsYou,
			Approval: &protocol.ApprovalRequest{
				ID: id, SessionID: info.ID, Kind: protocol.ApprovalToolPermission,
				ToolName: "shell", Title: "Allow tool shell?",
			},
		})
	}
	waitFor(t, "ready for tool approvals", func() bool { return len(m.NeedsYou()) == 0 })
	toolReq("tool-1")
	waitFor(t, "tool-1 pending", func() bool { return len(m.NeedsYou()) == 1 })
	if err := m.ResolveApproval(context.Background(), "tool-1", protocol.ResolveApprovalRequest{
		Allow: true, Scope: "session",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "tool-1 resolved", func() bool { return len(m.NeedsYou()) == 0 })
	toolReq("tool-2")
	waitFor(t, "tool-2 auto-resolved", func() bool {
		return len(rt.resolvedList()) == 3 && len(m.NeedsYou()) == 0
	})
	auto := rt.resolvedList()[2]
	if auto.RequestID != "tool-2" || !auto.Allow || auto.Scope != "session" {
		t.Fatalf("auto-approved decision = %+v", auto)
	}
	// A different tool name still requires a human answer.
	rt.sink(protocol.Event{
		Type:   protocol.EventApprovalRequested,
		Status: protocol.StatusNeedsYou,
		Approval: &protocol.ApprovalRequest{
			ID: "tool-3", SessionID: info.ID, Kind: protocol.ApprovalToolPermission,
			ToolName: "write", Title: "Allow tool write?",
		},
	})
	waitFor(t, "tool-3 pending", func() bool { return len(m.NeedsYou()) == 1 })
	time.Sleep(30 * time.Millisecond)
	if len(rt.resolvedList()) != 3 {
		t.Fatalf("unexpected auto approval for other tool: %+v", rt.resolvedList())
	}
}
