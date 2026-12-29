package ui

import (
	"testing"

	"amate/internal/protocol"
)

func thread() *SessionThread {
	return NewSessionThread(protocol.SessionInfo{ID: "s-1", Agent: protocol.AgentPi, Status: protocol.StatusRunning})
}

func ev(seq int64, typ protocol.EventType) protocol.Event {
	return protocol.Event{Seq: seq, SessionID: "s-1", Type: typ}
}

func TestApplyUserAndTextStream(t *testing.T) {
	th := thread()
	th.ApplyEvent(ev(1, protocol.EventSessionCreated))
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventUserMessage, Text: "hi"})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventTextDelta, Delta: "Hello "})
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventTextDelta, Delta: "there"})
	th.ApplyEvent(protocol.Event{Seq: 5, Type: protocol.EventTextDone, Text: "Hello there!"})

	if len(th.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(th.Items))
	}
	if th.Items[0].Kind != KindUser || th.Items[0].Text != "hi" {
		t.Fatalf("user item: %+v", th.Items[0])
	}
	as := th.Items[1]
	if as.Kind != KindAssistant || as.Text != "Hello there!" || as.Streaming {
		t.Fatalf("assistant item: %+v", as)
	}
	if th.LastSeq() != 5 {
		t.Fatalf("LastSeq = %d", th.LastSeq())
	}
}

// text.done is authoritative: it replaces whatever deltas accumulated.
func TestTextDoneAuthoritative(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventTextDelta, Delta: "partial junk"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventTextDone, Text: "final"})
	if th.Items[0].Text != "final" || th.Items[0].Streaming {
		t.Fatalf("done did not finalize: %+v", th.Items[0])
	}
}

func TestThinkingStreamSeparate(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventThinkingDelta, Delta: "hmm "})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventThinkingDelta, Delta: "..."})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventThinkingDone, Thinking: "hmm ...done"})
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventTextDelta, Delta: "answer"})
	if len(th.Items) != 2 || th.Items[0].Kind != KindThinking || th.Items[1].Kind != KindAssistant {
		t.Fatalf("items: %+v", th.Items)
	}
	if th.Items[0].Text != "hmm ...done" || th.Items[0].Streaming {
		t.Fatalf("thinking not finalized: %+v", th.Items[0])
	}
	if th.Items[1].Text != "answer" || !th.Items[1].Streaming {
		t.Fatalf("assistant: %+v", th.Items[1])
	}
}

func TestToolLifecycle(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "read", ToolArgs: []byte(`{"p":"/x"}`)})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolUpdate,
		ToolCallID: "c1", ToolResult: `{"pct":50}`})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventToolUpdate,
		ToolCallID: "c1", ToolResult: `{"pct":100}`})
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventToolEnd,
		ToolCallID: "c1", ToolName: "read", ToolResult: `{"ok":true}`})

	if len(th.Items) != 1 {
		t.Fatalf("tool produced %d items", len(th.Items))
	}
	it := th.Items[0]
	if it.ToolResult != `{"ok":true}` || it.IsError {
		t.Fatalf("tool: %+v", it)
	}
}

// tool.update carries a cumulative partialResult — replace semantics,
// not append (else results concat into garbage).
func TestToolUpdateReplaces(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart, ToolCallID: "c1", ToolName: "run"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolUpdate, ToolCallID: "c1", ToolResult: "half"})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventToolUpdate, ToolCallID: "c1", ToolResult: "full"})
	if th.Items[0].ToolResult != "full" {
		t.Fatalf("update did not replace: %q", th.Items[0].ToolResult)
	}
}

func TestToolEndError(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolEnd,
		ToolCallID: "c9", ToolName: "exec", ToolResult: "boom", IsError: true})
	it := th.Items[0]
	if !it.IsError || it.ToolResult != "boom" || it.ToolSummary() != "exec ✗" {
		t.Fatalf("tool end: %+v", it)
	}
}

func TestApprovalPending(t *testing.T) {
	th := thread()
	req := &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1", Kind: protocol.ApprovalConfirm, Title: "Run?"}
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventApprovalRequested, Approval: req})
	if len(th.Pending) != 1 {
		t.Fatalf("pending = %d", len(th.Pending))
	}
	// Duplicate request doesn't double-add.
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventApprovalRequested, Approval: req})
	if len(th.Pending) != 1 {
		t.Fatalf("dup pending = %d", len(th.Pending))
	}
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-1", Allow: true}})
	if len(th.Pending) != 0 {
		t.Fatalf("resolved still pending = %d", len(th.Pending))
	}
}

func TestStatusTransitions(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventTextDelta, Delta: "work"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventStatusChanged,
		Status: protocol.StatusNeedsYou, Detail: "tool approval"})
	if th.Info.Status != protocol.StatusNeedsYou || th.Info.NeedsYouReason != "tool approval" {
		t.Fatalf("status: %+v", th.Info)
	}
	// needs_you is preserved across turn.done.
	th.ApplyEvent(ev(3, protocol.EventTurnDone))
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("turn.done over needs_you: %s", th.Info.Status)
	}
	// Resolving the pending then a status.changed restores running.
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	if th.Info.Status != protocol.StatusRunning || th.Info.NeedsYouReason != "" {
		t.Fatalf("restore: %+v", th.Info)
	}
	th.ApplyEvent(ev(5, protocol.EventTurnDone))
	th.ApplyEvent(protocol.Event{Seq: 6, Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	if th.Info.Status != protocol.StatusDone {
		t.Fatalf("done: %s", th.Info.Status)
	}
	// Streaming was finalized at turn.done.
	if th.Items[0].Streaming {
		t.Fatal("streaming bubble still open after settle")
	}
}

func TestTurnErrorCard(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventTextDelta, Delta: "work"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventTurnError, Detail: "agent crashed"})
	if th.Info.Status != protocol.StatusError {
		t.Fatalf("status %s", th.Info.Status)
	}
	last := th.Items[len(th.Items)-1]
	if last.Kind != KindError || last.Text != "agent crashed" {
		t.Fatalf("error card: %+v", last)
	}
}

// Re-applied (replayed) seqs are dropped — replay+live overlap is safe.
func TestApplyIdempotentOnSeq(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventUserMessage, Text: "a"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventTextDelta, Delta: "x"})
	n := len(th.Items)
	text := th.Items[1].Text
	// Replay events 1-2 again (e.g. reconnect overlap): must not append.
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventUserMessage, Text: "a"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventTextDelta, Delta: "x"})
	if len(th.Items) != n || th.Items[1].Text != text {
		t.Fatalf("replay mutated thread: %d %q", len(th.Items), th.Items[1].Text)
	}
	if th.LastSeq() != 2 {
		t.Fatalf("LastSeq = %d", th.LastSeq())
	}
}

// A second turn legitimately returns to running from done — the
// thread records status verbatim and re-opens streaming.
func TestSecondTurnRestart(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventTextDelta, Delta: "t1"})
	th.ApplyEvent(ev(2, protocol.EventTurnDone))
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	th.ApplyEvent(protocol.Event{Seq: 5, Type: protocol.EventTextDelta, Delta: "t2"})
	if th.Info.Status != protocol.StatusRunning {
		t.Fatalf("turn 2: %s", th.Info.Status)
	}
	if len(th.Items) != 2 || !th.Items[1].Streaming {
		t.Fatalf("turn-2 bubble: %+v", th.Items)
	}
}

func TestPtySnapshot(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventPtySnapshot, Text: "agy> "})
	if th.Snapshot != "agy> " {
		t.Fatalf("snapshot %q", th.Snapshot)
	}
}

// Interleaved text and thinking deltas keep SEPARATE open bubbles —
// a thinking delta between text deltas must not split the text bubble
// nor route into it.
func TestInterleavedTextThinking(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventTextDelta, Delta: "A"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventThinkingDelta, Delta: "t1"})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventTextDelta, Delta: "B"})
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventThinkingDelta, Delta: "t2"})
	if len(th.Items) != 2 {
		t.Fatalf("interleave produced %d items: %+v", len(th.Items), th.Items)
	}
	if th.Items[0].Kind != KindAssistant || th.Items[0].Text != "AB" {
		t.Fatalf("text bubble: %+v", th.Items[0])
	}
	if th.Items[1].Kind != KindThinking || th.Items[1].Text != "t1t2" {
		t.Fatalf("thinking bubble: %+v", th.Items[1])
	}
}

// pi re-emits tool.start for the same call in parallel mode: all
// lifecycle events for one ToolCallID fold into ONE card.
func TestToolStartRepeatedMerges(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "read", ToolArgs: []byte(`{"p":"/a"}`)})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "read", ToolArgs: []byte(`{"p":"/b"}`)})
	if len(th.Items) != 1 {
		t.Fatalf("repeated start made %d items", len(th.Items))
	}
	if th.Items[0].ToolArgs != `{"p":"/b"}` {
		t.Fatalf("args not updated: %q", th.Items[0].ToolArgs)
	}
	// Two DIFFERENT calls still get two cards.
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventToolStart,
		ToolCallID: "c2", ToolName: "exec"})
	if len(th.Items) != 2 {
		t.Fatalf("distinct calls merged: %d", len(th.Items))
	}
}

// A tool.end with an empty result is still DONE — Done is an explicit
// field, never inferred from ToolResult emptiness.
func TestToolEndEmptyResultDone(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "write"})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolEnd,
		ToolCallID: "c1", ToolName: "write", ToolResult: ""})
	it := th.Items[0]
	if !it.Done || it.ToolSummary() != "write ✓" {
		t.Fatalf("empty-result end not marked done: %+v", it)
	}
}

// approval.requested sets needs_you; resolving the LAST pending of a
// needs_you session restores running — mirroring the daemon manager.
func TestApprovalResolveRestoresRunning(t *testing.T) {
	th := thread()
	req := &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1", Kind: protocol.ApprovalConfirm, Title: "Run?"}
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventApprovalRequested, Approval: req})
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("requested did not set needs_you: %s", th.Info.Status)
	}
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-1", Allow: true}})
	if th.Info.Status != protocol.StatusRunning {
		t.Fatalf("last-pending resolve did not restore running: %s", th.Info.Status)
	}
}

// A late approval.resolved for a session that already settled (done)
// must NOT regress it back to running.
func TestLateApprovalResolveNoRegress(t *testing.T) {
	th := thread()
	req := &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1", Kind: protocol.ApprovalConfirm}
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventApprovalRequested, Approval: req})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventStatusChanged, Status: protocol.StatusDone})
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-1", Cancelled: true}})
	if len(th.Pending) != 0 {
		t.Fatal("late resolve left pending")
	}
	if th.Info.Status != protocol.StatusDone {
		t.Fatalf("settled session regressed: %s", th.Info.Status)
	}
}

// Synthesized Raw tracks the latest result — it must rebuild after a
// tool.update instead of keeping the first snapshot.
func TestAutoRawRebuilds(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "run", ToolArgs: []byte(`{"x":1}`)})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolUpdate,
		ToolCallID: "c1", ToolResult: "half"})
	first := th.Items[0].Raw
	if first == "" {
		t.Fatal("raw not synthesized")
	}
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventToolUpdate,
		ToolCallID: "c1", ToolResult: "full"})
	if th.Items[0].Raw == first {
		t.Fatalf("raw stale after update: %q", th.Items[0].Raw)
	}
	// Event-supplied raw is authoritative: not rebuilt by later updates.
	th2 := thread()
	th2.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventToolStart,
		ToolCallID: "c1", ToolName: "run", Raw: []byte(`{"raw":true}`)})
	th2.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventToolUpdate,
		ToolCallID: "c1", ToolResult: "more"})
	if th2.Items[0].Raw != `{"raw":true}` {
		t.Fatalf("event raw clobbered: %q", th2.Items[0].Raw)
	}
}

func TestApprovalDeferredOutcomeMirrorsDaemon(t *testing.T) {
	th := thread()
	req := &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1", Kind: protocol.ApprovalToolPermission, Title: "Allow?"}
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventApprovalRequested, Approval: req})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventTurnDone})
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("turn.done over approval changed status: %s", th.Info.Status)
	}
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-1", Allow: true}})
	if th.Info.Status != protocol.StatusDone || th.Info.NeedsYouReason != "" {
		t.Fatalf("resolved deferred outcome = %s reason=%q", th.Info.Status, th.Info.NeedsYouReason)
	}

	req2 := &protocol.ApprovalRequest{ID: "ap-2", SessionID: "s-1", Kind: protocol.ApprovalConfirm, Title: "Again?"}
	th.ApplyEvent(protocol.Event{Seq: 4, Type: protocol.EventApprovalRequested, Approval: req2})
	th.ApplyEvent(protocol.Event{Seq: 5, Type: protocol.EventTurnError, Detail: "boom"})
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("turn.error over approval changed status: %s", th.Info.Status)
	}
	th.ApplyEvent(protocol.Event{Seq: 6, Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-2", Cancelled: true}})
	if th.Info.Status != protocol.StatusError || len(th.Pending) != 0 {
		t.Fatalf("resolved deferred error = %s pending=%d", th.Info.Status, len(th.Pending))
	}
}

func TestStoppedStatusClearsPendingApprovals(t *testing.T) {
	th := thread()
	th.ApplyEvent(protocol.Event{Seq: 1, Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1", Kind: protocol.ApprovalConfirm, Title: "Run?"}})
	th.ApplyEvent(protocol.Event{Seq: 2, Type: protocol.EventStatusChanged, Status: protocol.StatusStopped})
	if len(th.Pending) != 0 || th.Info.Status != protocol.StatusStopped || th.Info.NeedsYouReason != "" {
		t.Fatalf("stopped did not clear approval: status=%s pending=%d reason=%q",
			th.Info.Status, len(th.Pending), th.Info.NeedsYouReason)
	}
	th.ApplyEvent(protocol.Event{Seq: 3, Type: protocol.EventStatusChanged, Status: protocol.StatusNeedsYou, Detail: "ghost"})
	if th.Info.Status != protocol.StatusStopped {
		t.Fatalf("stale needs_you regressed stopped: %s", th.Info.Status)
	}
}
