package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func TestQueueBarPauseEditRollbackAndEnqueue(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 20, SessionID: "s-2", Type: protocol.EventQueueChanged,
		Queue: &protocol.QueueState{Items: []protocol.QueuedMessage{{ID: "q-1", Message: "later prompt"}}},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Queued") && textsHave(tt, "later prompt") })
	if !textsHave(tt, "1 waiting") {
		t.Fatalf("queue count missing: %v", tt.Texts())
	}

	// Pause routes through the backend.
	click(t, tt, "Pause")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.queuePaused) == 1 && m.queuePaused[0].paused
	})
	// Resume control appears after the state signal flips.
	th.QueuePaused = true
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Resume") && textsHave(tt, "Paused") })

	// Failed edit rolls back: editor stays open with the typed text and
	// the queue item keeps its original message.
	m.mu.Lock()
	m.queueErr = errors.New("disk full")
	m.mu.Unlock()
	click(t, tt, "Edit queued message q-1")
	waitUI(t, tt, func() bool { return a.queueEditID.Peek() == "q-1" && textsHave(tt, "Edit queued message") })
	typeInto(t, tt, "Edit queued message", "changed prompt")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool { return strings.Contains(a.queueErr.Peek(), "disk full") })
	if a.queueEditID.Peek() != "q-1" || a.queueEditText.Peek() != "changed prompt" {
		t.Fatalf("failed edit lost editor state: id=%q text=%q", a.queueEditID.Peek(), a.queueEditText.Peek())
	}
	if got := th.Queue[0].Message; got != "later prompt" {
		t.Fatalf("queue item changed despite failed edit: %q", got)
	}

	// Successful edit clears the editor.
	m.mu.Lock()
	m.queueErr = nil
	m.mu.Unlock()
	click(t, tt, "Save")
	waitUI(t, tt, func() bool { return a.queueEditID.Peek() == "" })
	m.mu.Lock()
	edits := append([]mockQueueEdit(nil), m.editQueueReq...)
	m.mu.Unlock()
	if len(edits) != 2 || edits[1].itemID != "q-1" || edits[1].message != "changed prompt" {
		t.Fatalf("edit requests = %+v", edits)
	}

	// Enqueue through the real composer and `Queue` button clears the
	// composer on success.
	focus(t, tt, "Message")
	tt.Type("next prompt")
	tt.Frame()
	click(t, tt, "Queue")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.enqueueReq) == 1
	})
	waitUI(t, tt, func() bool { return a.composer.Peek() == "" })
	m.mu.Lock()
	enq := m.enqueueReq[0]
	m.mu.Unlock()
	if enq.sid != "s-2" || enq.req.Message != "next prompt" {
		t.Fatalf("enqueue request = %+v", enq)
	}

	// Failed enqueue restores the composer text.
	m.mu.Lock()
	m.queueErr = errors.New("queue unavailable")
	m.mu.Unlock()
	focus(t, tt, "Message")
	tt.Type("keep me")
	tt.Frame()
	click(t, tt, "Queue")
	waitUI(t, tt, func() bool { return a.composer.Peek() == "keep me" })
}

// Reconnect/replay: persisted queue metadata restores the thread and
// replayed or late queue.changed snapshots converge without duplicates.
func TestSessionThreadQueueRestoreAndReplayConvergence(t *testing.T) {
	info := protocol.SessionInfo{
		ID: "s-q", Name: "queued", Agent: protocol.AgentPi, Status: protocol.StatusRunning,
		Queue: []protocol.QueuedMessage{
			{ID: "q-1", Message: "first"},
			{ID: "q-2", Message: "second"},
		},
		QueuePaused: true, QueuePausedReason: "waiting on disk",
	}
	th := NewSessionThread(info)
	if len(th.Queue) != 2 || th.Queue[0].Message != "first" || !th.QueuePaused || th.QueuePausedReason != "waiting on disk" {
		t.Fatalf("restored queue = %+v paused=%v reason=%q", th.Queue, th.QueuePaused, th.QueuePausedReason)
	}
	snap := protocol.Event{
		Seq: 5, SessionID: "s-q", Type: protocol.EventQueueChanged,
		Queue: &protocol.QueueState{Items: []protocol.QueuedMessage{
			{ID: "q-1", Message: "first"},
			{ID: "q-2", Message: "second"},
			{ID: "q-3", Message: "third"},
		}},
	}
	th.ApplyEvent(snap)
	// Exact replay (same seq) and late older snapshot must not mutate.
	th.ApplyEvent(snap)
	th.ApplyEvent(protocol.Event{
		Seq: 4, SessionID: "s-q", Type: protocol.EventQueueChanged,
		Queue: &protocol.QueueState{Items: []protocol.QueuedMessage{{ID: "old", Message: "stale"}}},
	})
	if len(th.Queue) != 3 || th.Queue[2].ID != "q-3" || th.QueuePaused {
		t.Fatalf("queue after replay/stale = %+v paused=%v", th.Queue, th.QueuePaused)
	}
	// A fresh SessionInfo refresh adopts the authoritative snapshot.
	th.SetQueueFromInfo(protocol.SessionInfo{
		ID: "s-q", Queue: []protocol.QueuedMessage{{ID: "q-9", Message: "after reconnect"}},
		QueuePaused: true, QueuePausedReason: "paused",
	})
	if len(th.Queue) != 1 || th.Queue[0].Message != "after reconnect" || !th.QueuePaused || th.QueuePausedReason != "paused" {
		t.Fatalf("info refresh queue = %+v paused=%v reason=%q", th.Queue, th.QueuePaused, th.QueuePausedReason)
	}
	// An empty snapshot clears the queue and pause state once.
	th.ApplyEvent(protocol.Event{
		Seq: 6, SessionID: "s-q", Type: protocol.EventQueueChanged,
		Queue: &protocol.QueueState{},
	})
	if len(th.Queue) != 0 || th.QueuePaused || th.QueuePausedReason != "" {
		t.Fatalf("cleared queue = %+v paused=%v reason=%q", th.Queue, th.QueuePaused, th.QueuePausedReason)
	}
}

func TestForkEditorRollbackAndSuccess(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	waitUI(t, tt, func() bool { return textsHave(tt, "hello pi") })

	click(t, tt, "Edit & fork message")
	waitUI(t, tt, func() bool {
		return a.forkOpen.Peek() && a.forkText.Peek() == "hello pi" && textsHave(tt, "Edit message & fork")
	})
	focus(t, tt, "Message to fork")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("edited hello")
	tt.Frame()

	// Failed fork keeps the editor and typed text (rollback).
	m.mu.Lock()
	m.queueErr = errors.New("fork refused")
	m.mu.Unlock()
	click(t, tt, "Fork session")
	waitUI(t, tt, func() bool { return strings.Contains(a.forkErr.Peek(), "fork refused") })
	if !a.forkOpen.Peek() || a.forkText.Peek() != "edited hello" || !textsHave(tt, "Fork failed: fork refused") {
		t.Fatalf("failed fork did not roll back: open=%v text=%q texts=%v",
			a.forkOpen.Peek(), a.forkText.Peek(), tt.Texts())
	}
	m.mu.Lock()
	reqs := append([]mockFork(nil), m.forkReqs...)
	m.mu.Unlock()
	if len(reqs) != 1 || reqs[0].sid != "s-1" || reqs[0].req.Seq != 1 || reqs[0].req.Message != "edited hello" {
		t.Fatalf("fork request = %+v", reqs)
	}

	// Successful fork selects the new session and closes the editor.
	m.mu.Lock()
	m.queueErr = nil
	m.forkRes = protocol.SessionInfo{ID: "s-fork", Name: "pi @ repo (fork)",
		Agent: protocol.AgentPi, Status: protocol.StatusIdle, ParentSessionID: "s-1"}
	m.mu.Unlock()
	click(t, tt, "Fork session")
	waitUI(t, tt, func() bool {
		return !a.forkOpen.Peek() && a.activeID.Peek() == "s-fork"
	})
	if a.forkErr.Peek() != "" {
		t.Fatalf("fork error after success = %q", a.forkErr.Peek())
	}
}

func TestApprovalFormNarrow390x600ValidationAndOptimisticTrace(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 390, 600)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 30, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "form-ui", SessionID: "s-2", Kind: protocol.ApprovalForm, Title: "Release form",
			Fields: []protocol.FormField{
				{ID: "name", Prompt: "Release name", Kind: protocol.FormFieldText, Required: true},
				{ID: "count", Prompt: "Build count", Kind: protocol.FormFieldNumber, Required: true},
				{ID: "target", Prompt: "Target", Kind: protocol.FormFieldSelect,
					Options: []string{"staging", "prod"}, Required: true},
				{ID: "checks", Prompt: "Checks", Kind: protocol.FormFieldMulti,
					Options: []string{"lint", "tests"}},
				{ID: "confirm", Prompt: "Confirm release", Kind: protocol.FormFieldConfirm, Required: true},
			},
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Question form") && textsHave(tt, "Release name *") &&
			textsHave(tt, "staging") && textsHave(tt, "Submit answers")
	})
	// Every control fits the 390px phone viewport.
	for _, label := range []string{"Release name *", "Build count *", "staging", "lint", "Submit answers"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("phone viewport missing %q: %v", label, tt.Texts())
		}
		if r.W <= 0 || r.X+r.W > 392 {
			t.Fatalf("%q overflows 390px viewport: x=%.1f w=%.1f", label, r.X, r.W)
		}
	}

	// Local validation blocks missing required fields before any request.
	scrollPendingToLabel(t, tt, "Submit answers")
	click(t, tt, "Submit answers")
	waitUI(t, tt, func() bool {
		return strings.Contains(tt.Texts()[0]+strings.Join(tt.Texts(), "|"), "Release name is required")
	})
	m.mu.Lock()
	if len(m.resolved) != 0 {
		m.mu.Unlock()
		t.Fatal("invalid form reached the backend")
	}
	m.mu.Unlock()
	if len(th.Pending) != 1 {
		t.Fatalf("pending lost after validation error: %d", len(th.Pending))
	}

	scrollQuestionFormToLabel(t, tt, "Release name *")
	focus(t, tt, "Release name")
	tt.Type("1.4")
	tt.Frame()
	scrollQuestionFormToLabel(t, tt, "Build count *")
	focus(t, tt, "Build count")
	tt.Type("abc")
	tt.Frame()
	scrollPendingToLabel(t, tt, "Submit answers")
	click(t, tt, "Submit answers")
	waitUI(t, tt, func() bool {
		for _, s := range tt.Texts() {
			if strings.Contains(s, "Build count must be a number") {
				return true
			}
		}
		return false
	})
	m.mu.Lock()
	if len(m.resolved) != 0 {
		m.mu.Unlock()
		t.Fatal("non-numeric form reached the backend")
	}
	m.mu.Unlock()

	scrollQuestionFormToLabel(t, tt, "Build count *")
	focus(t, tt, "Build count")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("7")
	tt.Frame()
	scrollQuestionFormToLabel(t, tt, "staging")
	click(t, tt, "staging")
	tt.Frame()
	if got := a.approvalForms["form-ui"].selected["target"].Peek(); len(got) != 1 || got[0] != "staging" {
		t.Fatalf("target selection after click = %v", got)
	}
	scrollQuestionFormToLabel(t, tt, "lint")
	click(t, tt, "lint")
	tt.Frame()
	scrollQuestionFormToLabel(t, tt, "Yes")
	click(t, tt, "Yes")
	tt.Frame()
	// Keyboard path: pressing Enter in a form input submits the form.
	scrollQuestionFormToLabel(t, tt, "Build count *")
	focus(t, tt, "Build count")
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1
	})
	m.mu.Lock()
	dec := m.resolved[0].dec
	m.mu.Unlock()
	if !dec.Allow || len(dec.Answers) != 5 {
		t.Fatalf("form decision = %+v", dec)
	}
	if dec.Answers[0].Value != "1.4" || dec.Answers[1].Value != "7" ||
		dec.Answers[2].Value != "staging" || len(dec.Answers[3].Selected) != 1 ||
		dec.Answers[3].Selected[0] != "lint" || dec.Answers[4].Value != "true" {
		t.Fatalf("form answers = %+v", dec.Answers)
	}
	// Optimistic trace appears immediately.
	waitUI(t, tt, func() bool { return len(decisionItems(th)) == 1 && textsHave(tt, "Question form") })
	// A late approval.resolved event for the same request must not add a
	// duplicate decision or regress the status.
	th.ApplyEvent(protocol.Event{
		Seq: 31, SessionID: "s-2", Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "form-ui", Allow: true, Answers: dec.Answers},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if got := len(decisionItems(th)); got != 1 {
		t.Fatalf("late resolved event duplicated decision trace: %d", got)
	}
	if len(th.Pending) != 0 {
		t.Fatalf("pending after late resolve: %d", len(th.Pending))
	}
	if countExactText(tt, "Answered") != 1 {
		t.Fatalf("answered trace count = %d", countExactText(tt, "Answered"))
	}
}

func TestApprovalPlanReviewAndToolPermissionReasonScope(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 40, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "plan-1", SessionID: "s-2", Kind: protocol.ApprovalPlanReview,
			Title: "Review plan", Plan: "## Plan\n1. audit\n2. close gaps",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Plan under review") && textsHave(tt, "Approve plan") })
	click(t, tt, "Approve plan")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && m.resolved[0].dec.Allow && len(th.Pending) == 0
	})

	th.ApplyEvent(protocol.Event{
		Seq: 41, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "plan-2", SessionID: "s-2", Kind: protocol.ApprovalPlanReview,
			Title: "Review plan", Plan: "## Plan v2",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Request revision") })
	focus(t, tt, "Revision instructions")
	tt.Type("split node 3")
	tt.Frame()
	click(t, tt, "Request revision")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 2
	})
	m.mu.Lock()
	rev := m.resolved[1].dec
	m.mu.Unlock()
	if rev.Allow || rev.Value != "split node 3" || rev.Reason == "" {
		t.Fatalf("plan revision decision = %+v", rev)
	}

	// Tool permission denial carries the typed reason.
	th.ApplyEvent(protocol.Event{
		Seq: 42, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "tool-1", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
			Title: "Allow tool shell?", ToolName: "shell",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Rejection reason (optional)") })
	focus(t, tt, "Rejection reason")
	tt.Type("touches production")
	tt.Frame()
	click(t, tt, "Deny")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 3
	})
	m.mu.Lock()
	deny := m.resolved[2].dec
	m.mu.Unlock()
	if deny.Allow || deny.Reason != "touches production" {
		t.Fatalf("deny decision = %+v", deny)
	}

	// Session-scoped allow is forwarded with Scope=session.
	th.ApplyEvent(protocol.Event{
		Seq: 43, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "tool-2", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
			Title: "Allow tool shell?", ToolName: "shell",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Allow for session") })
	click(t, tt, "Allow for session")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 4
	})
	m.mu.Lock()
	allow := m.resolved[3].dec
	m.mu.Unlock()
	if !allow.Allow || allow.Scope != "session" {
		t.Fatalf("session-scope allow decision = %+v", allow)
	}
	// Advance time window so no delayed animation leaks into later tests.
	tt.Advance(20 * time.Millisecond)
}

func scrollPendingToLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for range 120 {
		viewport, ok := tt.Find("Pending approvals")
		if !ok {
			t.Fatalf("pending approvals viewport missing: %v", tt.Texts())
		}
		el, found := tt.Find(label)
		if found && el.H > 0 && el.Y >= viewport.Y-0.5 && el.Y+el.H <= viewport.Y+viewport.H+0.5 {
			return
		}
		dy := float32(16)
		if found && el.Y < viewport.Y {
			dy = -16
		}
		tt.Scroll(ui.Point{X: viewport.X + viewport.W/2, Y: viewport.Y + viewport.H/2}, 0, dy)
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into the pending approvals viewport", label)
}

func scrollQuestionFormToLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	scrollPendingToLabel(t, tt, "Question form")
	for range 120 {
		viewport, ok := tt.Find("Question form")
		if !ok {
			t.Fatalf("question form viewport missing: %v", tt.Texts())
		}
		el, found := tt.Find(label)
		if found && el.H > 0 && el.Y >= viewport.Y-0.5 && el.Y+el.H <= viewport.Y+viewport.H+0.5 {
			return
		}
		dy := float32(24)
		if found && el.Y < viewport.Y {
			dy = -24
		}
		tt.Scroll(ui.Point{X: viewport.X + viewport.W/2, Y: viewport.Y + viewport.H/2}, 0, dy)
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into the question form viewport", label)
}
