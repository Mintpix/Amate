// summary.go builds the session_read "summary" payload shared by the
// `amate session read` CLI and the MCP server: a structured digest of
// the latest turn plus workspace diff stats. Pure stdlib + protocol —
// it reads daemon data only (no local git access).
package client

import (
	"context"
	"fmt"
	"strings"

	"amate/internal/protocol"
)

// TurnSummary is the structured result of `session_read --mode summary`.
type TurnSummary struct {
	SessionID      string                 `json:"session_id"`
	Name           string                 `json:"name,omitempty"`
	Agent          protocol.AgentKind     `json:"agent"`
	Status         protocol.SessionStatus `json:"status"`
	NeedsYouReason string                 `json:"needs_you_reason,omitempty"`
	Branch         string                 `json:"branch,omitempty"`
	LastSeq        int64                  `json:"last_seq"`
	// LastAssistantText is the final text block of the latest turn.
	LastAssistantText string `json:"last_assistant_text,omitempty"`
	// LastThinking is the final thinking block of the latest turn.
	LastThinking string `json:"last_thinking,omitempty"`
	// ToolCalls summarizes the latest turn's tool activity.
	ToolCalls []ToolCallSummary `json:"tool_calls,omitempty"`
	// PendingApprovals lists approval requests still unanswered.
	PendingApprovals []protocol.ApprovalRequest `json:"pending_approvals,omitempty"`
	// Errors is every turn.error detail seen in the window.
	Errors []string `json:"errors,omitempty"`
	// DiffStat summarizes the workspace diff (nil when Cwd is not a
	// git repo or the diff fetch failed — DiffError then explains).
	DiffStat  *DiffStat `json:"diff_stat,omitempty"`
	DiffError string    `json:"diff_error,omitempty"`
}

// ToolCallSummary is one tool invocation of the latest turn.
type ToolCallSummary struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name,omitempty"`
	Done    bool   `json:"done"`
	IsError bool   `json:"is_error,omitempty"`
	Result  string `json:"result,omitempty"`
}

// DiffStat is `git diff --stat`-like output derived from Diff files.
type DiffStat struct {
	IsRepo  bool `json:"is_repo"`
	Clean   bool `json:"clean"`
	Files   int  `json:"files"`
	Added   int  `json:"added"`
	Removed int  `json:"removed"`
}

// SummarizeSession fetches session metadata, persisted events since
// afterSeq (0 = all), and the workspace diff, then folds them into a
// TurnSummary. The "latest turn" starts at the last user.message in
// the fetched window (or the window start when none).
func (c *Client) SummarizeSession(ctx context.Context, id string, afterSeq int64) (*TurnSummary, error) {
	info, err := c.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	res, err := c.Events(ctx, id, afterSeq)
	if err != nil {
		return nil, err
	}
	sum := SummarizeEvents(id, res.Events)
	sum.Name = info.Name
	sum.Agent = info.Agent
	sum.Status = info.Status
	sum.NeedsYouReason = info.NeedsYouReason
	sum.Branch = info.Branch
	sum.LastSeq = res.LastSeq

	if d, err := c.Diff(ctx, id); err != nil {
		sum.DiffError = err.Error()
	} else if d.IsRepo {
		st := &DiffStat{IsRepo: true, Clean: d.Clean, Files: len(d.Files)}
		for _, f := range d.Files {
			st.Added += f.Added
			st.Removed += f.Removed
		}
		sum.DiffStat = st
	} else {
		sum.DiffStat = &DiffStat{IsRepo: false, Clean: true}
	}
	return sum, nil
}

// SummarizeEvents folds a window of persisted events into a
// TurnSummary skeleton (no session metadata, no diff). Shared by the
// HTTP path above and tests.
func SummarizeEvents(id string, evs []protocol.Event) *TurnSummary {
	sum := &TurnSummary{SessionID: id}

	// Latest turn = events after the last user.message; approvals
	// are folded over the WHOLE window so a request that predates
	// the last user.message (e.g. an agy approval still pending
	// from an earlier turn) is not dropped.
	turnStart := 0
	for i, ev := range evs {
		if ev.Type == protocol.EventUserMessage {
			turnStart = i
		}
	}

	tools := map[string]*ToolCallSummary{}
	var order []string
	pending := map[string]protocol.ApprovalRequest{}

	// Pending approvals fold over the whole window by request ID.
	for _, ev := range evs {
		switch ev.Type {
		case protocol.EventApprovalRequested:
			if ev.Approval != nil {
				pending[ev.Approval.ID] = *ev.Approval
			}
		case protocol.EventApprovalResolved:
			if ev.Decision != nil {
				delete(pending, ev.Decision.RequestID)
			}
		}
	}

	for _, ev := range evs[turnStart:] {
		switch ev.Type {
		case protocol.EventTextDone:
			sum.LastAssistantText = ev.Text
		case protocol.EventThinkingDone:
			sum.LastThinking = ev.Thinking
		case protocol.EventToolStart:
			tc := tools[ev.ToolCallID]
			if tc == nil {
				tc = &ToolCallSummary{CallID: ev.ToolCallID}
				tools[ev.ToolCallID] = tc
				order = append(order, ev.ToolCallID)
			}
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
		case protocol.EventToolUpdate:
			if tc := tools[ev.ToolCallID]; tc != nil {
				tc.Result = ev.ToolResult
				tc.IsError = tc.IsError || ev.IsError
			}
		case protocol.EventToolEnd:
			tc := tools[ev.ToolCallID]
			if tc == nil {
				tc = &ToolCallSummary{CallID: ev.ToolCallID}
				tools[ev.ToolCallID] = tc
				order = append(order, ev.ToolCallID)
			}
			// An empty-name tool.end must not clobber the name
			// tool.start recorded.
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
			tc.Result = ev.ToolResult
			tc.IsError = ev.IsError
			tc.Done = true
		case protocol.EventTurnError:
			d := ev.Detail
			if d == "" {
				d = "agent turn failed"
			}
			sum.Errors = append(sum.Errors, d)
		}
	}
	for _, cid := range order {
		sum.ToolCalls = append(sum.ToolCalls, *tools[cid])
	}
	for _, req := range pending {
		sum.PendingApprovals = append(sum.PendingApprovals, req)
	}
	return sum
}

// FormatSummary renders a TurnSummary as a compact human-readable
// text block (used when --json is off).
func FormatSummary(s *TurnSummary) string {
	var b strings.Builder
	push := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
	}
	push("session %s (%s) — %s\n", s.SessionID, s.Agent, s.Status)
	if s.Name != "" {
		push("  name: %s\n", s.Name)
	}
	if s.NeedsYouReason != "" {
		push("  waiting: %s\n", s.NeedsYouReason)
	}
	if s.LastAssistantText != "" {
		push("last assistant text:\n  %s\n", s.LastAssistantText)
	}
	if len(s.ToolCalls) > 0 {
		push("tool calls (%d):\n", len(s.ToolCalls))
		for _, tc := range s.ToolCalls {
			mark := "…"
			if tc.Done {
				mark = "✓"
			}
			if tc.IsError {
				mark = "✗"
			}
			push("  %s %s %s\n", mark, tc.Name, tc.CallID)
		}
	}
	for _, req := range s.PendingApprovals {
		push("pending approval %s: %s\n", req.ID, req.Title)
	}
	for _, e := range s.Errors {
		push("error: %s\n", e)
	}
	if s.DiffStat != nil {
		if !s.DiffStat.IsRepo {
			push("diff: not a git repository\n")
		} else {
			state := "dirty"
			if s.DiffStat.Clean {
				state = "clean"
			}
			push("diff: %s, %d files (+%d/-%d)\n", state,
				s.DiffStat.Files, s.DiffStat.Added, s.DiffStat.Removed)
		}
	}
	if s.DiffError != "" {
		push("diff error: %s\n", s.DiffError)
	}
	return b.String()
}
