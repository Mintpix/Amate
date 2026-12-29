// state.go is the pure, platform-free session-thread state machine.
// It folds protocol.Events (from Events replay + StreamEvents live)
// into the SessionThread the view layer draws. No mygo imports — this
// file is shared by tests and any target.
package ui

import (
	"fmt"
	"strings"
	"sync/atomic"

	"amate/internal/protocol"
)

// ChatKind classifies a rendered chat item.
type ChatKind string

const (
	KindUser      ChatKind = "user"
	KindAssistant ChatKind = "assistant"
	KindThinking  ChatKind = "thinking"
	KindTool      ChatKind = "tool"
	KindError     ChatKind = "error"
	KindSystem    ChatKind = "system"
	KindDecision  ChatKind = "decision"
)

// ApprovalRecord is the concise timeline trace left after a question or
// tool-permission request is answered.
type ApprovalRecord struct {
	RequestID string
	Kind      protocol.ApprovalRequestKind
	Title     string
	Answer    string
	// Reason preserves a denial or revision reason when the user gave one.
	Reason string
}

// ChatItem is one rendered card/bubble in a session thread.
type ChatItem struct {
	ID        string
	Seq       int64 // seq of the event that created the item (0 for synthetic)
	Kind      ChatKind
	Text      string // assistant/user/system/error text
	Streaming bool   // still receiving deltas (text/thinking kinds)
	// Tool fields (Kind == KindTool). Done reports the call finished
	// (success or error) — never inferred from ToolResult emptiness.
	ToolCallID string
	ToolName   string
	ToolArgs   string
	ToolResult string
	Done       bool
	IsError    bool
	Raw        string
	// autoRaw marks Raw as synthesized (args+result) rather than
	// event-supplied — synthesized Raw is rebuilt on each result so it
	// never shows a stale snapshot.
	autoRaw bool
	// Decision is the answered-question trace (Kind == KindDecision).
	Decision ApprovalRecord
	// UI toggles.
	Expanded bool // collapsible card open
	ShowRaw  bool // tool raw view vs. pretty
	// Images attached to a user message (metadata only).
	Images []protocol.ImageAttachment
}

// SessionThread is everything the UI shows for one session. All fields
// are owned by the UI thread EXCEPT seq, an atomic cursor the stream
// goroutine reads to reconnect (see app.go).
type SessionThread struct {
	Info  protocol.SessionInfo
	Items []*ChatItem
	// Pending approvals awaiting a human answer, in request order.
	Pending []*protocol.ApprovalRequest
	// Queue mirrors the daemon's persisted ordered message queue.
	Queue             []protocol.QueuedMessage
	QueuePaused       bool
	QueuePausedReason string
	Snapshot          string
	SnapshotSeq       int64
	// Progress carries live informational extension UI status
	// (pi setStatus/notify) for the Chatbox running strip. It is not
	// lifecycle status and never makes an idle session running.
	Progress string
	// DiffOpen tracks which file patches are expanded.
	DiffOpen map[string]bool

	// seq is the seq of the last event APPLIED to this thread — the
	// replay/stream resume cursor, independent of Info.LastSeq (server
	// metadata). Atomic: streamLoop reads it off the UI thread.
	seq atomic.Int64

	// nextID mints stable chat-item IDs (list keys) per thread.
	nextID int
	// tools correlates tool lifecycle events by tool_call_id (pi can
	// re-emit tool.start for the same call in parallel mode).
	tools map[string]*ChatItem
	// openText/openThinking are the bubbles currently receiving deltas;
	// interleaved kinds each keep their own open item.
	openText     *ChatItem
	openThinking *ChatItem
	// approvals retains pending request metadata so a resolved event can
	// still leave an answered trace; answered keeps that trace idempotent.
	approvals map[string]*protocol.ApprovalRequest
	answered  map[string]bool
	// turnSettled mirrors the daemon's deferred done/error outcome that
	// arrived while waiting on an approval; resolving the last pending
	// approval restores this instead of blindly returning to running.
	turnSettled protocol.SessionStatus
}

// NewSessionThread builds an empty thread for a session, adopting the
// persisted queue metadata so reconnects render the queue immediately.
func NewSessionThread(info protocol.SessionInfo) *SessionThread {
	t := &SessionThread{
		Info:      info,
		DiffOpen:  map[string]bool{},
		tools:     map[string]*ChatItem{},
		approvals: map[string]*protocol.ApprovalRequest{},
		answered:  map[string]bool{},
	}
	t.SetQueueFromInfo(info)
	return t
}

// LastSeq is the seq of the last applied event (replay/stream cursor).
func (t *SessionThread) LastSeq() int64 { return t.seq.Load() }

// MatchChatItems is the pure search matcher used by active-conversation
// find; it returns indices into t.Items.

// SetCursor sets the resume cursor directly (tests / restore paths).
func (t *SessionThread) SetCursor(seq int64) { t.seq.Store(seq) }

// SetQueueFromInfo adopts the persisted queue metadata from a session
// list/detail snapshot so reconnects restore the queue even when the
// thread has not folded the latest queue.changed event yet.
func (t *SessionThread) SetQueueFromInfo(info protocol.SessionInfo) {
	t.Queue = append([]protocol.QueuedMessage(nil), info.Queue...)
	t.QueuePaused = info.QueuePaused
	t.QueuePausedReason = info.QueuePausedReason
}

func (t *SessionThread) add(k ChatKind, seq int64) *ChatItem {
	t.nextID++
	it := &ChatItem{ID: fmt.Sprintf("%s-%d", t.Info.ID, t.nextID), Seq: seq, Kind: k}
	t.Items = append(t.Items, it)
	return it
}

func (t *SessionThread) toolItem(id string) *ChatItem {
	return t.tools[id]
}

// finalizeStreaming closes both open streaming bubbles — called at
// status/turn boundaries so nothing stays "streaming" after a settle.
func (t *SessionThread) finalizeStreaming() {
	if t.openText != nil {
		t.openText.Streaming = false
		t.openText = nil
	}
	if t.openThinking != nil {
		t.openThinking.Streaming = false
		t.openThinking = nil
	}
}

func (t *SessionThread) pendingIndex(requestID string) int {
	for i, p := range t.Pending {
		if p.ID == requestID {
			return i
		}
	}
	return -1
}

// ApplyEvent folds one protocol.Event into the thread. It is
// idempotent on seq: an event with Seq != 0 already applied is
// dropped, so replay + live overlap is safe.
func (t *SessionThread) ApplyEvent(ev protocol.Event) {
	if ev.Seq > 0 && ev.Seq <= t.seq.Load() {
		return
	}
	if ev.Seq > t.seq.Load() {
		t.seq.Store(ev.Seq)
	}

	switch ev.Type {
	case protocol.EventSessionCreated:
		// Already reflected in Info; no card.
	case protocol.EventUserMessage:
		it := t.add(KindUser, ev.Seq)
		it.Text = ev.Text
		it.Images = append([]protocol.ImageAttachment(nil), ev.Images...)

	case protocol.EventTextDelta:
		if t.openText == nil {
			t.openText = t.add(KindAssistant, ev.Seq)
			t.openText.Streaming = true
		}
		t.openText.Text += ev.Delta
	case protocol.EventTextDone:
		// Authoritative: replaces accumulated deltas when present.
		it := t.openText
		if it == nil {
			if cleanAssistantText(ev.Text) == "" {
				break
			}
			it = t.add(KindAssistant, ev.Seq)
		}
		it.Text = ev.Text
		it.Streaming = false
		t.openText = nil

	case protocol.EventThinkingDelta:
		if t.openThinking == nil {
			t.openThinking = t.add(KindThinking, ev.Seq)
			t.openThinking.Streaming = true
		}
		t.openThinking.Text += ev.Delta
	case protocol.EventThinkingDone:
		it := t.openThinking
		if it == nil {
			it = t.add(KindThinking, ev.Seq)
		}
		it.Text = ev.Thinking
		it.Streaming = false
		t.openThinking = nil

	case protocol.EventToolStart:
		it := t.tools[ev.ToolCallID]
		if it == nil {
			it = t.add(KindTool, ev.Seq)
			t.tools[ev.ToolCallID] = it
		}
		// A repeated start for the same call keeps the one item.
		it.ToolCallID = ev.ToolCallID
		it.ToolName = ev.ToolName
		it.ToolArgs = string(ev.ToolArgs)
		if len(ev.Raw) > 0 {
			it.Raw = string(ev.Raw)
			it.autoRaw = false
		}
	case protocol.EventToolUpdate:
		// partialResult is a cumulative snapshot: replace, not append.
		if it := t.toolItem(ev.ToolCallID); it != nil {
			it.ToolResult = ev.ToolResult
			if ev.IsError {
				it.IsError = true
			}
			it.ensureRaw()
		}
	case protocol.EventToolEnd:
		it := t.toolItem(ev.ToolCallID)
		if it == nil {
			it = t.add(KindTool, ev.Seq)
			it.ToolCallID = ev.ToolCallID
			it.ToolName = ev.ToolName
			t.tools[ev.ToolCallID] = it
		}
		it.ToolResult = ev.ToolResult
		it.IsError = ev.IsError
		it.Done = true
		if len(ev.Raw) > 0 {
			it.Raw = string(ev.Raw)
			it.autoRaw = false
		}
		it.ensureRaw()

	case protocol.EventApprovalRequested:
		if ev.Approval != nil && t.pendingIndex(ev.Approval.ID) < 0 {
			t.Pending = append(t.Pending, ev.Approval)
			if t.approvals == nil {
				t.approvals = map[string]*protocol.ApprovalRequest{}
			}
			t.approvals[ev.Approval.ID] = ev.Approval
			// Mirrors the daemon's manager: a pending approval means
			// the session is waiting on a human.
			t.Info.Status = protocol.StatusNeedsYou
			t.Info.NeedsYouReason = firstOf(ev.Approval.Title, ev.Approval.Message, string(ev.Approval.Kind))
		}
	case protocol.EventApprovalResolved:
		if ev.Decision != nil {
			req := t.approvals[ev.Decision.RequestID]
			if i := t.pendingIndex(ev.Decision.RequestID); i >= 0 {
				if t.Pending[i] != nil {
					req = t.Pending[i]
				}
				t.Pending = append(t.Pending[:i], t.Pending[i+1:]...)
			}
			t.recordDecision(req, ev.Decision.RequestID, ev.Decision.Allow, ev.Decision.Value, ev.Decision.Cancelled, ev.Decision.Answers, ev.Decision.Reason)
			// Mirrors the manager: clearing the last pending of a
			// needs_you session restores the deferred turn outcome when
			// one landed while waiting, otherwise running; settled
			// sessions (done/error) are not regressed.
			if len(t.Pending) == 0 && t.Info.Status == protocol.StatusNeedsYou {
				if t.turnSettled != "" {
					t.Info.Status = t.turnSettled
				} else {
					t.Info.Status = protocol.StatusRunning
				}
				t.turnSettled = ""
				t.Info.NeedsYouReason = ""
			}
		}

	case protocol.EventPtySnapshot:
		t.Snapshot = ev.Text
		t.SnapshotSeq = ev.Seq

	case protocol.EventQueueChanged:
		// Each queue.changed carries the complete queue snapshot, so a
		// reconnect converges from the last event without local drift.
		if ev.Queue != nil {
			t.Queue = append([]protocol.QueuedMessage(nil), ev.Queue.Items...)
			t.QueuePaused = ev.Queue.Paused
			t.QueuePausedReason = ev.Queue.PausedReason
		} else {
			t.Queue = nil
			t.QueuePaused = false
			t.QueuePausedReason = ""
		}

	case protocol.EventStatusChanged:
		if ev.Status == "" {
			// Informational progress only: update the running-strip
			// detail without touching lifecycle status.
			t.Progress = ev.Detail
			break
		}
		// Drop a stale needs_you that would regress an already settled
		// or stopped thread once nothing is pending. Status-only
		// needs_you from running/idle remains valid.
		if ev.Status == protocol.StatusNeedsYou && len(t.Pending) == 0 &&
			(t.Info.Status == protocol.StatusDone || t.Info.Status == protocol.StatusError ||
				t.Info.Status == protocol.StatusStopped) {
			break
		}
		t.Info.Status = ev.Status
		if ev.Status == protocol.StatusNeedsYou {
			t.Info.NeedsYouReason = ev.Detail
		} else {
			t.Info.NeedsYouReason = ""
		}
		switch ev.Status {
		case protocol.StatusRunning:
			t.turnSettled = ""
		case protocol.StatusError, protocol.StatusStopped, protocol.StatusIdle:
			t.Pending = nil
			t.turnSettled = ""
		}
		switch ev.Status {
		case protocol.StatusDone, protocol.StatusError, protocol.StatusStopped, protocol.StatusIdle:
			t.Progress = ""
		}
		t.Info.UpdatedAt = ev.Timestamp
		// A status transition ends any streaming output.
		t.finalizeStreaming()
	case protocol.EventTurnDone:
		t.finalizeStreaming()
		t.Progress = ""
		if t.Info.Status == protocol.StatusNeedsYou {
			t.turnSettled = protocol.StatusDone
		} else {
			t.Info.Status = protocol.StatusDone
			t.Info.NeedsYouReason = ""
		}
	case protocol.EventTurnError:
		t.finalizeStreaming()
		t.Progress = ""
		if t.Info.Status == protocol.StatusNeedsYou {
			t.turnSettled = protocol.StatusError
		} else {
			t.Info.Status = protocol.StatusError
		}
		it := t.add(KindError, ev.Seq)
		it.Text = ev.Detail
		if it.Text == "" {
			it.Text = "agent turn failed"
		}
	}
}

// ApplyEvents folds a batch (replay) in order.
func (t *SessionThread) ApplyEvents(evs []protocol.Event) {
	for _, ev := range evs {
		t.ApplyEvent(ev)
	}
}

// ensureRaw gives the Raw view real content when the daemon didn't
// attach a raw record: a readable args+result dump. Event-supplied
// Raw is authoritative and never rebuilt; synthesized Raw is rebuilt
// on every call so it tracks the latest result.
func (it *ChatItem) ensureRaw() {
	if it.Raw != "" && !it.autoRaw {
		return
	}
	var b strings.Builder
	if it.ToolArgs != "" {
		b.WriteString("args: ")
		b.WriteString(it.ToolArgs)
		b.WriteByte('\n')
	}
	if it.ToolResult != "" {
		b.WriteString("result: ")
		b.WriteString(it.ToolResult)
	}
	it.Raw = b.String()
	it.autoRaw = true
}

// StatusLine is a short human-readable session status for badges.
func (t *SessionThread) StatusLine() string {
	if t.Info.Status == protocol.StatusNeedsYou && t.Info.NeedsYouReason != "" {
		return fmt.Sprintf("%s — %s", t.Info.Status, t.Info.NeedsYouReason)
	}
	return string(t.Info.Status)
}

// ToolSummary is the one-line badge for a tool card.
func (it *ChatItem) ToolSummary() string {
	name := it.ToolName
	if name == "" {
		name = "tool"
	}
	switch {
	case it.IsError:
		return name + " ✗"
	case !it.Done:
		return name + " …"
	default:
		return name + " ✓"
	}
}

// ArgsPretty returns tool args formatted for the expanded card.
func (it *ChatItem) ArgsPretty() string {
	return prettyToolArgs(it.ToolArgs)
}

// ApplyLocalApproval records a successful resolve response immediately
// so the pending card is replaced by its answered timeline trace without
// waiting for the matching approval.resolved event.
func (t *SessionThread) ApplyLocalApproval(req *protocol.ApprovalRequest, dec protocol.ResolveApprovalRequest) {
	if req == nil {
		return
	}
	if t.approvals == nil {
		t.approvals = map[string]*protocol.ApprovalRequest{}
	}
	t.approvals[req.ID] = req
	if i := t.pendingIndex(req.ID); i >= 0 {
		t.Pending = append(t.Pending[:i], t.Pending[i+1:]...)
	}
	t.recordDecision(req, req.ID, dec.Allow, dec.Value, dec.Cancelled, dec.Answers, dec.Reason)
	if len(t.Pending) == 0 && t.Info.Status == protocol.StatusNeedsYou {
		if t.turnSettled != "" {
			t.Info.Status = t.turnSettled
		} else {
			t.Info.Status = protocol.StatusRunning
		}
		t.turnSettled = ""
		t.Info.NeedsYouReason = ""
	}
}

func (t *SessionThread) recordDecision(req *protocol.ApprovalRequest, reqID string, allow bool, value string, cancelled bool, answers []protocol.FormAnswer, reason string) {
	if t.answered == nil {
		t.answered = map[string]bool{}
	}
	key := reqID
	if key == "" && req != nil {
		key = req.ID
	}
	if key != "" {
		if t.answered[key] {
			return
		}
		t.answered[key] = true
	}
	var kind protocol.ApprovalRequestKind
	title := "Question"
	if req != nil {
		kind = req.Kind
		title = approvalQuestionSummary(req)
	}
	answer := approvalAnswerText(kind, allow, value, cancelled)
	if len(answers) > 0 {
		answer = formAnswerSummary(req, answers)
	}
	it := t.add(KindDecision, 0)
	it.Decision = ApprovalRecord{
		RequestID: key,
		Kind:      kind,
		Title:     title,
		Answer:    answer,
		Reason:    reason,
	}
}

// formAnswerSummary renders structured form answers with their prompt
// labels so the answered timeline trace stays readable.
func formAnswerSummary(req *protocol.ApprovalRequest, answers []protocol.FormAnswer) string {
	labels := map[string]string{}
	if req != nil {
		for _, f := range req.Fields {
			label := strings.TrimSpace(f.Prompt)
			if label == "" {
				label = f.ID
			}
			labels[f.ID] = label
		}
	}
	parts := make([]string, 0, len(answers))
	for _, a := range answers {
		label := labels[a.FieldID]
		if label == "" {
			label = a.FieldID
		}
		v := strings.TrimSpace(a.Value)
		if len(a.Selected) > 0 {
			v = strings.Join(a.Selected, ", ")
		}
		if v == "" {
			v = "—"
		}
		parts = append(parts, label+": "+v)
	}
	return strings.Join(parts, "; ")
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
