package ui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

func decisionItems(th *SessionThread) []*ChatItem {
	var out []*ChatItem
	for _, it := range th.Items {
		if it.Kind == KindDecision {
			out = append(out, it)
		}
	}
	return out
}

func TestApprovalSelectVerticalCardsAndCustomAnswer(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-sel", SessionID: "s-2", Kind: protocol.ApprovalSelect,
			Title: "How should I proceed?", Message: "Pick one or write your own answer.",
			Options: []string{"Fix tests", "Refactor UI", "Skip"},
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Agent question") || textsHave(tt, "Approval needed") {
		t.Fatalf("select header/copy wrong, texts %q", tt.Texts())
	}
	first := find(t, tt, "Fix tests")
	second := find(t, tt, "Refactor UI")
	if second.Y <= first.Y || second.X != first.X {
		t.Fatalf("options are not stacked vertically full-width: %+v vs %+v", first, second)
	}
	if first.W < 300 {
		t.Fatalf("select option is not a full-width card: %+v", first)
	}
	if _, ok := tt.Find("Custom answer input"); !ok {
		t.Fatalf("custom answer input missing, texts %q", tt.Texts())
	}
	click(t, tt, "Refactor UI")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && len(th.Pending) == 0 && textsHave(tt, "Answered")
	})
	m.mu.Lock()
	dec := m.resolved[0].dec
	m.mu.Unlock()
	if dec.Value != "Refactor UI" || !dec.Allow {
		t.Fatalf("select click decision = %+v", dec)
	}
	if !textsHave(tt, "Refactor UI") || !textsHave(tt, "Agent question") {
		t.Fatalf("answered trace missing choice, texts %q", tt.Texts())
	}

	// A custom answer bypasses the preset options and still records.
	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-custom", SessionID: "s-2", Kind: protocol.ApprovalSelect,
			Title: "Which branch?", Options: []string{"main", "release"},
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	focus(t, tt, "Custom answer input")
	tt.Type("feature/custom")
	tt.Frame()
	click(t, tt, "Send answer")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 2 && len(th.Pending) == 0
	})
	m.mu.Lock()
	dec = m.resolved[1].dec
	m.mu.Unlock()
	if dec.Value != "feature/custom" {
		t.Fatalf("custom select decision = %+v", dec)
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "feature/custom") })
}

func TestConfirmCancelAndAnsweredTraceIdempotent(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-cancel", SessionID: "s-2", Kind: protocol.ApprovalConfirm,
			Title: "Deploy to production?", Message: "This cannot be undone.",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Deploy to production?") || !textsHave(tt, "This cannot be undone.") {
		t.Fatalf("confirm content missing, texts %q", tt.Texts())
	}
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && len(th.Pending) == 0 && textsHave(tt, "Answered")
	})
	m.mu.Lock()
	dec := m.resolved[0].dec
	m.mu.Unlock()
	if !dec.Cancelled || dec.Allow {
		t.Fatalf("cancel decision = %+v", dec)
	}
	if !textsHave(tt, "Cancelled") {
		t.Fatalf("cancelled trace missing, texts %q", tt.Texts())
	}
	if n := len(decisionItems(th)); n != 1 {
		t.Fatalf("decision items after local resolve = %d, want 1", n)
	}
	// The daemon's approval.resolved event replays the same decision; the
	// timeline must not gain a duplicate answered card.
	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-2", Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-cancel", Cancelled: true},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if n := len(decisionItems(th)); n != 1 {
		t.Fatalf("duplicate answered trace after event: %d items", n)
	}
}

func TestApprovalInputAndEditorHaveClearPrompts(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-input", SessionID: "s-2", Kind: protocol.ApprovalInput,
			Title: "Release name?", Message: "Use the short version.",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Type your answer, then press Enter or Submit.") {
		t.Fatalf("input hint missing, texts %q", tt.Texts())
	}
	focus(t, tt, "Your answer")
	tt.Type("v0.2.7")
	click(t, tt, "Submit")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && len(th.Pending) == 0
	})
	m.mu.Lock()
	if got := m.resolved[0].dec.Value; got != "v0.2.7" {
		t.Fatalf("input value = %q", got)
	}
	m.mu.Unlock()

	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-editor", SessionID: "s-2", Kind: protocol.ApprovalEditor,
			Title: "Edit release notes",
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Write your response, then press Cmd/Ctrl+Enter or Submit.") {
		t.Fatalf("editor hint missing, texts %q", tt.Texts())
	}
	if r, ok := tt.Find("Your answer"); !ok || r.H < 70 {
		t.Fatalf("editor text area too small: %+v ok=%v", r, ok)
	}
	focus(t, tt, "Your answer")
	tt.Type("line one\nline two")
	click(t, tt, "Submit")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 2 && len(th.Pending) == 0
	})
	m.mu.Lock()
	if got := m.resolved[1].dec.Value; got != "line one\nline two" {
		t.Fatalf("editor value = %q", got)
	}
	m.mu.Unlock()
}

func TestToolPermissionCardShowsToolAndFormattedArgs(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	args := json.RawMessage(`{"path":"internal/ui/chat.go","content":"package ui"}`)
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-perm", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
			Title: "Allow tool edit?", Message: "agy requests edit",
			ToolName: "edit", ToolArgs: args,
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Tool permission") || textsHave(tt, "Agent question") {
		t.Fatalf("permission header wrong, texts %q", tt.Texts())
	}
	if !textsHave(tt, "edit") || !textsHave(tt, `"path": "internal/ui/chat.go"`) {
		t.Fatalf("tool name/args missing, texts %q", tt.Texts())
	}
	if argsBox := find(t, tt, "Permission arguments"); argsBox.H > 180 {
		t.Fatalf("permission args preview height = %v, want bounded ≤180", argsBox.H)
	}
	for _, lab := range []string{"Allow", "Deny", "Cancel"} {
		r := find(t, tt, lab)
		if r.X < 0 || r.X+r.W > 1280 {
			t.Fatalf("%q outside window: %+v", lab, r)
		}
	}
	click(t, tt, "Allow")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && len(th.Pending) == 0 && textsHave(tt, "Allowed")
	})
	m.mu.Lock()
	if dec := m.resolved[0].dec; !dec.Allow {
		t.Fatalf("allow decision = %+v", dec)
	}
	m.mu.Unlock()

	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-perm-deny", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
			Title: "Allow tool bash?", ToolName: "bash",
			ToolArgs: json.RawMessage(`{"command":"rm -rf build"}`),
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	click(t, tt, "Deny")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 2 && len(th.Pending) == 0 && textsHave(tt, "Denied")
	})
	m.mu.Lock()
	dec := m.resolved[1].dec
	m.mu.Unlock()
	if dec.Allow || dec.Reason != "denied" {
		t.Fatalf("deny decision = %+v", dec)
	}
	// The agy-style permission event leaves a Tool permission trace.
	if n := len(decisionItems(th)); n != 2 {
		t.Fatalf("permission traces = %d, want 2", n)
	}
}

func TestAnsweredRecordRunningStatusAndSteerHint(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-run", SessionID: "s-2", Kind: protocol.ApprovalSelect,
			Title: "Pick a mode", Options: []string{"fast", "careful"},
		},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("pending status = %s", th.Info.Status)
	}
	click(t, tt, "careful")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && len(th.Pending) == 0 &&
			th.Info.Status == protocol.StatusRunning &&
			textsHave(tt, "Answered") && textsHave(tt, "Running…") &&
			textsHave(tt, "Steer") && textsHave(tt, "careful")
	})
	// Late matching event is idempotent.
	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-2", Type: protocol.EventApprovalResolved,
		Decision: &protocol.ApprovalDecision{RequestID: "ap-run", Allow: true, Value: "careful"},
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if n := len(decisionItems(th)); n != 1 {
		t.Fatalf("answered items = %d, want 1", n)
	}
}

func TestStartupProgressDoesNotMakeIdleSessionSteer(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	th := a.threads["s-1"]
	if th.Info.Status != protocol.StatusIdle {
		t.Fatalf("seed status = %s", th.Info.Status)
	}
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-1", Type: protocol.EventStatusChanged,
		Detail: "Advisor restored: test · LSP ✗ · magpie worker",
	})
	a.syncThreadByID("s-1")
	tt.Frame()
	if th.Info.Status != protocol.StatusIdle {
		t.Fatalf("progress event changed status to %s", th.Info.Status)
	}
	if !textsHave(tt, "Advisor restored: test · LSP ✗ · magpie worker") {
		t.Fatalf("idle progress missing from status strip: %q", tt.Texts())
	}
	if label, _ := a.runningStatusParts(); label != "Idle" {
		t.Fatalf("idle progress label = %q, want Idle", label)
	}
	if textsHave(tt, "Running…") || textsHave(tt, "Waiting for the first token") {
		t.Fatalf("idle session rendered running strip: %q", tt.Texts())
	}
	typeInto(t, tt, "Message", "hello")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 1 && len(m.promptSteers) == 1
	})
	m.mu.Lock()
	steer := m.promptSteers[0]
	m.mu.Unlock()
	if steer {
		t.Fatal("idle session sent first message as steer")
	}
}

func TestIdleStripHiddenForPendingApproval(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{
		Seq: 10, SessionID: "s-1", Type: protocol.EventStatusChanged,
		Detail: "Startup restored: test · LSP ✗",
	})
	a.syncThreadByID("s-1")
	tt.Frame()
	if label, _ := a.runningStatusParts(); label != "Idle" {
		t.Fatalf("idle label = %q, want Idle", label)
	}
	th.ApplyEvent(protocol.Event{
		Seq: 11, SessionID: "s-1", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-idle", SessionID: "s-1", Kind: protocol.ApprovalConfirm,
			Title: "Allow file edit?", Message: "approval pending",
		},
	})
	a.syncThreadByID("s-1")
	tt.Frame()
	if th.Info.Status != protocol.StatusNeedsYou {
		t.Fatalf("pending approval status = %s", th.Info.Status)
	}
	if label, _ := a.runningStatusParts(); label == "Idle" {
		t.Fatalf("pending approval mislabeled as Idle")
	}
	if textsHave(tt, "Startup restored: test · LSP ✗") {
		t.Fatalf("pending approval still rendered idle progress strip: %q", tt.Texts())
	}
}

// Async replay/SSE regression: startup progress on idle must not steer,
// live progress must render while a text bubble streams, reconnect replays
// completion events, and an error turn must end running with full detail.
func TestAsyncStartupProgressLiveCompletionErrorAndReplay(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	live1 := make(chan protocol.Event, 8)
	m.mu.Lock()
	m.events["s-1"] = []protocol.Event{{
		Seq: 1, SessionID: "s-1", Type: protocol.EventStatusChanged,
		Detail: "Startup restored: test · LSP ✗",
	}}
	m.streamLive["s-1"] = live1
	m.mu.Unlock()
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	waitUI(t, tt, func() bool {
		return a.threads["s-1"].LastSeq() >= 1 &&
			textsHave(tt, "Startup restored: test · LSP ✗") &&
			!textsHave(tt, "Waiting for the first token")
	})
	if a.threads["s-1"].Info.Status != protocol.StatusIdle {
		t.Fatalf("startup progress changed status to %s", a.threads["s-1"].Info.Status)
	}
	typeInto(t, tt, "Message", "first async prompt")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 1 && len(m.promptSteers) == 1
	})
	m.mu.Lock()
	firstSteer := m.promptSteers[0]
	m.mu.Unlock()
	if firstSteer {
		t.Fatal("async idle session sent first message as steer")
	}

	live1 <- protocol.Event{Seq: 2, SessionID: "s-1", Type: protocol.EventStatusChanged, Status: protocol.StatusRunning}
	live1 <- protocol.Event{Seq: 3, SessionID: "s-1", Type: protocol.EventStatusChanged, Detail: "LSP ✗ · magpie worker"}
	live1 <- protocol.Event{Seq: 4, SessionID: "s-1", Type: protocol.EventTextDelta, Delta: "partial reply"}
	waitUI(t, tt, func() bool {
		th := a.threads["s-1"]
		return th.LastSeq() >= 4 && th.Info.Status == protocol.StatusRunning &&
			textsHave(tt, "LSP ✗ · magpie worker") &&
			textsHave(tt, "Streaming response") && textsHave(tt, "partial reply")
	})
	// A progress-only update while the text bubble is open must refresh
	// the status strip without finalizing or closing the streaming row.
	live1 <- protocol.Event{Seq: 5, SessionID: "s-1", Type: protocol.EventStatusChanged,
		Detail: "LSP ✓ · index ready"}
	waitUI(t, tt, func() bool {
		th := a.threads["s-1"]
		return th.LastSeq() >= 5 && th.Info.Status == protocol.StatusRunning &&
			textsHave(tt, "LSP ✓ · index ready") &&
			textsHave(tt, "Streaming response") && textsHave(tt, "partial reply")
	})

	// Disconnect, persist the final events server-side, and reconnect.
	live2 := make(chan protocol.Event, 8)
	m.mu.Lock()
	m.events["s-1"] = append(m.events["s-1"],
		protocol.Event{Seq: 6, SessionID: "s-1", Type: protocol.EventTextDone, Text: "final reply"},
		protocol.Event{Seq: 7, SessionID: "s-1", Type: protocol.EventTurnDone},
		protocol.Event{Seq: 8, SessionID: "s-1", Type: protocol.EventStatusChanged, Status: protocol.StatusDone},
	)
	m.streamLive["s-1"] = live2
	m.mu.Unlock()
	close(live1)
	waitUI(t, tt, func() bool {
		th := a.threads["s-1"]
		return th.LastSeq() >= 8 && th.Info.Status == protocol.StatusDone &&
			textsHave(tt, "final reply") && !textsHave(tt, "partial reply") &&
			!textsHave(tt, "Streaming response") && !textsHave(tt, "stream closed")
	})
	if th := a.threads["s-1"]; th.Progress != "" {
		t.Fatalf("done status kept progress %q", th.Progress)
	}
	m.mu.Lock()
	afters := append([]int64(nil), m.streamAfter...)
	m.mu.Unlock()
	replayed := false
	for _, seq := range afters {
		if seq >= 5 {
			replayed = true
		}
	}
	if !replayed || len(afters) < 2 {
		t.Fatalf("reconnect after_seq values = %v, want replay after >=5", afters)
	}

	// Second turn: full error must end running immediately.
	typeInto(t, tt, "Message", "second async prompt")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 2 && len(m.promptSteers) == 2
	})
	m.mu.Lock()
	secondSteer := m.promptSteers[1]
	m.mu.Unlock()
	if secondSteer {
		t.Fatal("done session sent next message as steer")
	}
	live2 <- protocol.Event{Seq: 9, SessionID: "s-1", Type: protocol.EventStatusChanged, Status: protocol.StatusRunning}
	live2 <- protocol.Event{Seq: 10, SessionID: "s-1", Type: protocol.EventStatusChanged, Detail: "LSP ✗ · retrying"}
	live2 <- protocol.Event{Seq: 11, SessionID: "s-1", Type: protocol.EventTurnError, IsError: true,
		Detail: "API rate limit exceeded: 429 too many requests"}
	live2 <- protocol.Event{Seq: 12, SessionID: "s-1", Type: protocol.EventStatusChanged, Status: protocol.StatusError}
	waitUI(t, tt, func() bool {
		th := a.threads["s-1"]
		return th.LastSeq() >= 12 && th.Info.Status == protocol.StatusError &&
			th.Progress == "" &&
			textsHave(tt, "API rate limit exceeded: 429 too many requests") &&
			!textsHave(tt, "Running…") && !textsHave(tt, "Waiting for the first token") &&
			!textsHave(tt, "LSP ✗ · retrying")
	})
}

func TestRunningStatusStripShowsLiveProgress(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Running…") && textsHave(tt, "Waiting for the first token")
	})
	th.ApplyEvent(protocol.Event{
		Seq: 20, SessionID: "s-2", Type: protocol.EventStatusChanged,
		Detail: "LSP ✗ · magpie worker",
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if th.Info.Status != protocol.StatusRunning {
		t.Fatalf("progress changed running status to %s", th.Info.Status)
	}
	if !textsHave(tt, "LSP ✗ · magpie worker") {
		t.Fatalf("live progress missing from running strip: %q", tt.Texts())
	}
	if textsHave(tt, "Waiting for the first token") {
		t.Fatalf("waiting placeholder still rendered with progress: %q", tt.Texts())
	}
	th.ApplyEvent(protocol.Event{
		Seq: 21, SessionID: "s-2", Type: protocol.EventStatusChanged,
		Status: protocol.StatusDone,
	})
	a.syncThreadByID("s-2")
	tt.Frame()
	if th.Progress != "" {
		t.Fatalf("done status kept stale progress %q", th.Progress)
	}
	if textsHave(tt, "LSP ✗ · magpie worker") {
		t.Fatalf("progress still rendered after done: %q", tt.Texts())
	}
}

func TestRunningStatusReflectsThinkingAndToolActivity(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Running…") && textsHave(tt, "Waiting for the first token")
	})
	th.ApplyEvent(protocol.Event{Seq: 20, SessionID: "s-2", Type: protocol.EventThinkingDelta, Delta: "pondering"})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Thinking…") || !textsHave(tt, "Streaming reasoning") {
		t.Fatalf("streaming thinking status missing, texts %q", tt.Texts())
	}
	th.ApplyEvent(protocol.Event{Seq: 21, SessionID: "s-2", Type: protocol.EventThinkingDone, Thinking: "done"})
	th.ApplyEvent(protocol.Event{Seq: 22, SessionID: "s-2", Type: protocol.EventToolStart,
		ToolCallID: "live-tool", ToolName: "bash", ToolArgs: []byte(`{"command":"go test ./internal/ui"}`)})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Running bash…") || !textsHave(tt, "Tool execution in progress") {
		t.Fatalf("tool running status missing, texts %q", tt.Texts())
	}
	if !textsHave(tt, "go test ./internal/ui") {
		t.Fatalf("collapsed tool summary missing command, texts %q", tt.Texts())
	}
	th.ApplyEvent(protocol.Event{Seq: 23, SessionID: "s-2", Type: protocol.EventToolEnd,
		ToolCallID: "live-tool", ToolName: "bash", ToolResult: "ok"})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Running…") {
		t.Fatalf("waiting status missing after tool end, texts %q", tt.Texts())
	}
}

func TestToolCardCollapsedSummaryAndBoundedExpandedOutput(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 20, SessionID: "s-1", Type: protocol.EventToolStart,
		ToolCallID: "long", ToolName: "bash", ToolArgs: []byte(`{"command":"go test ./internal/ui"}`)})
	result := "UNIQUE_RESULT\n" + strings.Repeat("output line\n", 60)
	th.ApplyEvent(protocol.Event{Seq: 21, SessionID: "s-1", Type: protocol.EventToolEnd,
		ToolCallID: "long", ToolName: "bash", ToolResult: result})
	a.syncThreadByID("s-1")
	tt.Frame()
	if !textsHave(tt, "go test ./internal/ui") || textsHave(tt, `{"command"`) {
		t.Fatalf("collapsed summary not human-readable, texts %q", tt.Texts())
	}
	click(t, tt, "Show")
	tt.Frame()
	if !textsHave(tt, "UNIQUE_RESULT") {
		t.Fatalf("expanded result missing, texts %q", tt.Texts())
	}
	// The result lives in a max-height scroll container rather than
	// expanding the whole chat column without bound.
	out := find(t, tt, "Tool output")
	if out.H > 260 {
		t.Fatalf("expanded output viewport height = %v, want bounded ≤260", out.H)
	}
	if _, ok := tt.Find("Tool arguments"); !ok {
		t.Fatalf("expanded args block missing, texts %q", tt.Texts())
	}
	click(t, tt, "Raw")
	tt.Frame()
	if !textsHave(tt, "result: UNIQUE_RESULT") {
		t.Fatalf("raw toggle missing synthesized raw, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Pretty"); !ok {
		t.Fatalf("raw toggle did not flip to Pretty")
	}
}

func TestAssistantCopyAndBlankPlaceholderFiltering(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	waitUI(t, tt, func() bool { return textsHave(tt, "hi back") })
	th := a.threads["s-1"]
	th.Items = nil
	th.ApplyEvent(protocol.Event{Seq: 50, SessionID: "s-1", Type: protocol.EventTextDone,
		Text: "  \nfirst paragraph   \n\n\n\u200b\nsecond paragraph\n \n"})
	a.syncThreadByID("s-1")
	tt.Frame()
	if !textsHave(tt, "first paragraph") || !textsHave(tt, "second paragraph") {
		t.Fatalf("cleaned reply missing, texts %q", tt.Texts())
	}
	click(t, tt, "Copy")
	waitUI(t, tt, func() bool { return textsHave(tt, "Copied") })
	if got, want := tt.Clipboard(), "first paragraph\n\nsecond paragraph"; got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if textsHave(tt, "Copied") {
		t.Fatalf("Copied feedback did not reset, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Copy"); !ok {
		t.Fatalf("Copy button missing after feedback reset")
	}
}

func TestSendFailurePersistsAboveComposerAndOfflineDoesNotDropDraft(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	m.mu.Lock()
	m.promptErr = errors.New("connection reset")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "hello")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" &&
			textsHave(tt, "Could not send message: connection reset") &&
			textsHave(tt, "Retry")
	})
	errRect := find(t, tt, "Could not send message: connection reset")
	msgRect := find(t, tt, "Message")
	if errRect.Y+errRect.H > msgRect.Y+1 {
		t.Fatalf("send error is not above composer: err=%+v input=%+v", errRect, msgRect)
	}
	if n := countExactText(tt, "Could not send message: connection reset"); n != 1 {
		t.Fatalf("send error rendered %d times, want 1", n)
	}
	if a.composer.Peek() != "hello" {
		t.Fatalf("failed send dropped draft: %q", a.composer.Peek())
	}

	// A send with no backend must also surface a persistent error and
	// keep the typed draft.
	click(t, tt, "Dismiss error")
	waitUI(t, tt, func() bool { return a.actionErr.Peek() == "" })
	a.SetBackend(nil)
	typeInto(t, tt, "Message", "offline")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" &&
			textsHave(tt, "Could not send message: not connected to a daemon")
	})
	if a.composer.Peek() != "offline" {
		t.Fatalf("offline send dropped draft: %q", a.composer.Peek())
	}
}

func TestErrorCardReadableRetryAndAgyOpenTerminal(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 20, SessionID: "s-2", Type: protocol.EventTurnError,
		Detail: "upstream failed: rate limit exceeded"})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "Error") || !textsHave(tt, "upstream failed: rate limit exceeded") {
		t.Fatalf("error card missing readable detail, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Retry"); !ok {
		t.Fatalf("error retry missing, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Open Terminal"); !ok {
		t.Fatalf("agy error terminal entry missing, texts %q", tt.Texts())
	}
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 1 && m.prompts[0] == "s-2:run tests"
	})
	click(t, tt, "Open Terminal")
	waitUI(t, tt, func() bool {
		ws := a.termWS["s-2"]
		return ws != nil && ws.Mode.Peek() == 1
	})
	if _, ok := tt.Find("agy PTY"); !ok {
		t.Fatalf("agy terminal did not open, texts %q", tt.Texts())
	}
}

func TestChatFormatHelpers(t *testing.T) {
	if got := toolArgPreview("read", `{"path":"internal/ui/chat.go"}`); got != "internal/ui/chat.go" {
		t.Fatalf("path preview = %q", got)
	}
	if got := toolArgPreview("bash", `{"command":"go test ./..."}`); got != "go test ./..." {
		t.Fatalf("command preview = %q", got)
	}
	if got := toolArgPreview("grep", `{"pattern":"quickstart","path":"docs"}`); got != "quickstart in docs" {
		t.Fatalf("grep preview = %q", got)
	}
	if strings.Contains(toolArgPreview("x", `{"a":{"nested":1},"b":2}`), "{") {
		t.Fatal("fallback preview leaked raw JSON")
	}
	pretty := prettyToolArgs(`{"path":"x","command":"y"}`)
	if !strings.Contains(pretty, "\n  \"path\": \"x\"") {
		t.Fatalf("prettyToolArgs = %q", pretty)
	}
	if got := cleanAssistantText("\n \nhello  \n\n\n\u200b\nworld\n\n"); got != "hello\n\nworld" {
		t.Fatalf("cleanAssistantText = %q", got)
	}
}

func TestToolCardRowToggleAndCopyOutput(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 20, SessionID: "s-1", Type: protocol.EventToolStart,
		ToolCallID: "copy-tool", ToolName: "bash", ToolArgs: []byte(`{"command":"echo hi"}`)})
	th.ApplyEvent(protocol.Event{Seq: 21, SessionID: "s-1", Type: protocol.EventToolEnd,
		ToolCallID: "copy-tool", ToolName: "bash", ToolResult: "hello output"})
	a.syncThreadByID("s-1")
	tt.Frame()
	click(t, tt, "bash")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Copy tool output"); return ok })
	click(t, tt, "Copy tool output")
	waitUI(t, tt, func() bool { return tt.Clipboard() == "hello output" })
	// Clicking expanded content (output area) must not collapse the card.
	click(t, tt, "hello output")
	tt.Frame()
	if _, ok := tt.Find("Tool arguments"); !ok {
		t.Fatal("clicking expanded output collapsed the tool card")
	}
	// The explicit Hide button still toggles, and Show reopens.
	click(t, tt, "Hide")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Tool arguments"); return !ok })
	click(t, tt, "Show")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Tool arguments"); return ok })
	// Clicking the summary toggles the card closed.
	click(t, tt, "bash")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Tool arguments"); return !ok })
}

func TestApprovalInlineCodeAndSecondaryButtons(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 10, SessionID: "s-2", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "ap-code", SessionID: "s-2", Kind: protocol.ApprovalConfirm,
			Title: "Run `git commit` now?", Message: "Check `go test ./...` first.",
		}})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "git commit") || !textsHave(tt, "go test ./...") {
		t.Fatalf("inline code spans missing, texts %q", tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), " "), "`") {
		t.Fatalf("raw backticks leaked into approval text: %q", tt.Texts())
	}
	// Secondary actions are visible bordered buttons, not bare labels.
	for _, label := range []string{"No", "Cancel"} {
		b := find(t, tt, label)
		if b.H <= 24 {
			t.Fatalf("secondary button %q too small: %+v", label, b)
		}
	}
}
