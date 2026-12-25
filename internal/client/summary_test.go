package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amate/internal/protocol"
)

func ev(seq int64, typ protocol.EventType, patch func(*protocol.Event)) protocol.Event {
	e := protocol.Event{Seq: seq, Type: typ}
	patch(&e)
	return e
}

// Approvals fold across the WHOLE window: a pending request predating
// the last user.message must survive.
func TestSummarizeApprovalsWholeWindow(t *testing.T) {
	pend := &protocol.ApprovalRequest{ID: "req-old", Kind: "confirm", Title: "old approval"}
	resolved := &protocol.ApprovalRequest{ID: "req-old2", Kind: "confirm"}
	evs := []protocol.Event{
		ev(1, protocol.EventApprovalRequested, func(e *protocol.Event) { e.Approval = pend }),
		ev(2, protocol.EventApprovalRequested, func(e *protocol.Event) { e.Approval = resolved }),
		ev(3, protocol.EventApprovalResolved, func(e *protocol.Event) {
			e.Decision = &protocol.ApprovalDecision{RequestID: "req-old2", Allow: true}
		}),
		ev(4, protocol.EventUserMessage, func(e *protocol.Event) { e.Text = "turn 2" }),
	}
	s := SummarizeEvents("s-1", evs)
	if len(s.PendingApprovals) != 1 || s.PendingApprovals[0].ID != "req-old" {
		t.Fatalf("pending = %+v", s.PendingApprovals)
	}
}

// Multi-turn: only the latest turn's text/tools land in the digest.
func TestSummarizeLatestTurn(t *testing.T) {
	evs := []protocol.Event{
		ev(1, protocol.EventUserMessage, func(e *protocol.Event) { e.Text = "one" }),
		ev(2, protocol.EventTextDone, func(e *protocol.Event) { e.Text = "reply one" }),
		ev(3, protocol.EventToolStart, func(e *protocol.Event) {
			e.ToolCallID = "c1"
			e.ToolName = "bash"
		}),
		ev(4, protocol.EventToolEnd, func(e *protocol.Event) { e.ToolCallID = "c1" }),
		ev(5, protocol.EventUserMessage, func(e *protocol.Event) { e.Text = "two" }),
		ev(6, protocol.EventThinkingDone, func(e *protocol.Event) { e.Thinking = "hmm" }),
		ev(7, protocol.EventTextDone, func(e *protocol.Event) { e.Text = "reply two" }),
		ev(8, protocol.EventTurnError, func(e *protocol.Event) { e.Detail = "boom" }),
	}
	s := SummarizeEvents("s-1", evs)
	if s.LastAssistantText != "reply two" || s.LastThinking != "hmm" {
		t.Fatalf("latest turn wrong: %+v", s)
	}
	if len(s.Errors) != 1 || s.Errors[0] != "boom" {
		t.Fatalf("errors %v", s.Errors)
	}
	// Latest turn has no tool calls; turn-1's bash call is gone.
	if len(s.ToolCalls) != 0 {
		t.Fatalf("tools %v", s.ToolCalls)
	}
}

// An empty-name tool.end must not clobber the name tool.start
// recorded; a failed tool is marked.
func TestSummarizeToolNameAndError(t *testing.T) {
	evs := []protocol.Event{
		ev(1, protocol.EventToolStart, func(e *protocol.Event) {
			e.ToolCallID = "c1"
			e.ToolName = "bash"
		}),
		ev(2, protocol.EventToolEnd, func(e *protocol.Event) {
			e.ToolCallID = "c1" // no ToolName
			e.ToolResult = "exit 1"
			e.IsError = true
		}),
	}
	s := SummarizeEvents("s-1", evs)
	if len(s.ToolCalls) != 1 {
		t.Fatalf("tools %+v", s.ToolCalls)
	}
	tc := s.ToolCalls[0]
	if tc.Name != "bash" || !tc.Done || !tc.IsError || tc.Result != "exit 1" {
		t.Fatalf("tool %+v", tc)
	}
}

// SummarizeSession against a fake daemon: non-git cwd and diff
// failure paths.
func TestSummarizeSessionHTTP(t *testing.T) {
	d := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/sessions/s-1":
			json.NewEncoder(w).Encode(protocol.SessionInfo{ID: "s-1", Agent: protocol.AgentPi, Status: protocol.StatusDone})
		case r.Method == "GET" && r.URL.Path == "/api/v1/sessions/s-1/events":
			pend := protocol.ApprovalRequest{ID: "req-1", Title: "approve me"}
			json.NewEncoder(w).Encode(protocol.EventsResponse{Events: []protocol.Event{
				{Seq: 1, Type: protocol.EventApprovalRequested, Approval: &pend},
				{Seq: 2, Type: protocol.EventTextDone, Text: "hi"},
			}, LastSeq: 2})
		case r.Method == "GET" && r.URL.Path == "/api/v1/sessions/s-1/diff":
			json.NewEncoder(w).Encode(protocol.WorkspaceDiff{IsRepo: false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer d.Close()

	s, err := New(d.URL, "").SummarizeSession(t.Context(), "s-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.LastAssistantText != "hi" || len(s.PendingApprovals) != 1 {
		t.Fatalf("summary %+v", s)
	}
	if s.DiffStat == nil || s.DiffStat.IsRepo {
		t.Fatalf("diff stat %+v", s.DiffStat)
	}
	if s.DiffError != "" {
		t.Fatalf("diff err %q", s.DiffError)
	}
	out := FormatSummary(s)
	for _, want := range []string{"s-1", "hi", "req-1", "not a git repository"} {
		if !strings.Contains(out, want) {
			t.Fatalf("FormatSummary missing %q:\n%s", want, out)
		}
	}
}

func TestSummarizeSessionDiffError(t *testing.T) {
	d := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/diff"):
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/events"):
			json.NewEncoder(w).Encode(protocol.EventsResponse{Events: nil, LastSeq: 0})
		default:
			json.NewEncoder(w).Encode(protocol.SessionInfo{ID: "s-1", Agent: protocol.AgentPi})
		}
	}))
	defer d.Close()
	s, err := New(d.URL, "").SummarizeSession(t.Context(), "s-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.DiffError == "" || s.DiffStat != nil {
		t.Fatalf("diff error %q stat %+v", s.DiffError, s.DiffStat)
	}
}
