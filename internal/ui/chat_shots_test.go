package ui

import (
	"errors"
	"os"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func resetShotThread(a *App, sid string) *SessionThread {
	th := a.threads[sid]
	th.Items = nil
	th.Pending = nil
	th.tools = map[string]*ChatItem{}
	th.approvals = map[string]*protocol.ApprovalRequest{}
	th.answered = map[string]bool{}
	th.openText = nil
	th.openThinking = nil
	th.Info.Status = protocol.StatusRunning
	th.Info.NeedsYouReason = ""
	a.syncThreadByID(sid)
	return th
}

func applyShotEvents(t *testing.T, a *App, tt *ui.Tester, sid string, evs ...protocol.Event) *SessionThread {
	t.Helper()
	th := resetShotThread(a, sid)
	for _, ev := range evs {
		th.ApplyEvent(ev)
	}
	a.syncThreadByID(sid)
	tt.Frame()
	return th
}

func markShotSessionRunning(t *testing.T, a *App, m *shotMock, tt *ui.Tester, sid string) {
	t.Helper()
	m.mu.Lock()
	for i := range m.sessions {
		if m.sessions[i].ID == sid {
			m.sessions[i].Status = protocol.StatusRunning
			m.sessions[i].NeedsYouReason = ""
		}
	}
	kept := make([]protocol.NeedsYouItem, 0, len(m.needsYou))
	for _, it := range m.needsYou {
		if it.SessionID != sid {
			kept = append(kept, it)
		}
	}
	m.needsYou = kept
	wantNeeds := len(kept)
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	a.refreshNeedsYou(a.connGen, a.backend)
	waitUI(t, tt, func() bool {
		if len(a.needsYou.Peek()) != wantNeeds {
			return false
		}
		for _, info := range a.sessions.Peek() {
			if info.ID == sid {
				return info.Status == protocol.StatusRunning
			}
		}
		return false
	})
}

func shotSelectApproval(id string) *protocol.ApprovalRequest {
	return &protocol.ApprovalRequest{
		ID: id, SessionID: "s-1", Kind: protocol.ApprovalSelect,
		Title:   "How should I proceed with the Q&A redesign?",
		Message: "Pick a preset below or type your own answer.",
		Options: []string{
			"Build vertical option cards",
			"Add a custom answer input",
			"Polish answered timeline records",
		},
	}
}

func TestRenderChatShotsV027(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}

	// 1) Desktop streaming chat with an expanded tool card, Copy button,
	// running status and steer hint.
	{
		a, m, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 500, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Check the Q&A flow and run the UI tests."},
			protocol.Event{Seq: 501, SessionID: "s-1", Type: protocol.EventThinkingDone,
				Thinking: "Inspecting the chat reducer and the card renderers."},
			protocol.Event{Seq: 502, SessionID: "s-1", Type: protocol.EventStatusChanged,
				Status: protocol.StatusRunning},
			protocol.Event{Seq: 503, SessionID: "s-1", Type: protocol.EventToolStart,
				ToolCallID: "shot-bash", ToolName: "bash",
				ToolArgs: []byte(`{"command":"go test ./internal/ui -run TestApproval"}`)},
			protocol.Event{Seq: 504, SessionID: "s-1", Type: protocol.EventToolEnd,
				ToolCallID: "shot-bash", ToolName: "bash",
				ToolResult: "ok  \tamate/internal/ui\t0.82s\nPASS\n"},
			protocol.Event{Seq: 505, SessionID: "s-1", Type: protocol.EventTextDone,
				Text: "The Q&A cards now keep an answered trace in the timeline."},
			protocol.Event{Seq: 506, SessionID: "s-1", Type: protocol.EventTextDelta,
				Delta: "Running a final check on the tool output and release notes."},
		)
		markShotSessionRunning(t, a, m, tt, "s-1")
		click(t, tt, "Show")
		waitUI(t, tt, func() bool { return textsHave(tt, "Tool output") })
		tt.Advance(800 * time.Millisecond)
		tt.Frame()
		saveShot(t, tt, dir, "01-desktop-streaming-tool.png", 1280, 720)
	}

	// 2) Desktop Select Q&A card: full-width stacked options + custom answer.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 510, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Plan the next step for the chat Q&A redesign."},
			protocol.Event{Seq: 511, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: shotSelectApproval("shot-select")},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "Agent question") })
		saveShot(t, tt, dir, "02-desktop-select-qa.png", 1280, 720)
	}

	// 3) Desktop Confirm Q&A card.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 520, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Prepare to deploy the release build."},
			protocol.Event{Seq: 521, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-confirm", SessionID: "s-1", Kind: protocol.ApprovalConfirm,
					Title:   "Deploy v0.2.7 to production?",
					Message: "This publishes all six release assets and updates the latest release.",
				}},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "Deploy v0.2.7 to production?") })
		saveShot(t, tt, dir, "03-desktop-confirm-qa.png", 1280, 720)
	}

	// 4) Desktop Input Q&A card.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 530, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Tag the release after the screenshots are approved."},
			protocol.Event{Seq: 531, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-input", SessionID: "s-1", Kind: protocol.ApprovalInput,
					Title:   "Release tag name?",
					Message: "Use a short semantic version without the leading v if you prefer.",
				}},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "Type your answer, then press Enter or Submit.") })
		saveShot(t, tt, dir, "04-desktop-input-qa.png", 1280, 720)
	}

	// 5) Desktop Editor Q&A card.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 540, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Draft the v0.2.7 release notes."},
			protocol.Event{Seq: 541, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-editor", SessionID: "s-1", Kind: protocol.ApprovalEditor,
					Title:   "Edit release notes",
					Message: "Describe the Q&A rework and note that screenshots need review.",
				}},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "Write your response, then press Cmd/Ctrl+Enter or Submit.") })
		saveShot(t, tt, dir, "05-desktop-editor-qa.png", 1280, 720)
	}

	// 6) Desktop Tool Permission card: tool name + formatted, bounded args.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
		applyShotEvents(t, a, tt, "s-2",
			protocol.Event{Seq: 550, SessionID: "s-2", Type: protocol.EventUserMessage,
				Text: "Update the Q&A card labels and run the UI tests."},
			protocol.Event{Seq: 551, SessionID: "s-2", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-perm", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
					Title:    "Allow file edit?",
					Message:  "agy wants to edit internal/ui/chat.go.",
					ToolName: "edit",
					ToolArgs: []byte(`{"path":"internal/ui/chat.go","edits":2,` +
						`"summary":"Restyle agent questions and tool permissions",` +
						`"command":"go test ./internal/ui -run TestApproval"}`),
				}},
		)
		waitUI(t, tt, func() bool {
			return textsHave(tt, "Allow file edit?") && textsHave(tt, "Permission arguments")
		})
		saveShot(t, tt, dir, "06-desktop-tool-permission.png", 1280, 720)
	}

	// 7) Desktop answered timeline trace + running status with steer hint.
	{
		a, m, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		th := applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 560, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Ship the release notes after checking the Q&A cards."},
			protocol.Event{Seq: 561, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-answer", SessionID: "s-1", Kind: protocol.ApprovalSelect,
					Title:   "Which release channel should I use?",
					Message: "Pick the channel for the next publication.",
					Options: []string{"stable", "beta", "nightly"},
				}},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "stable") })
		click(t, tt, "stable")
		waitUI(t, tt, func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return len(m.resolved) > 0 && len(th.Pending) == 0 && textsHave(tt, "Answered")
		})
		markShotSessionRunning(t, a, m, tt, "s-1")
		th.ApplyEvent(protocol.Event{Seq: 562, SessionID: "s-1", Type: protocol.EventThinkingDelta,
			Delta: "Drafting the release notes and checking the answered record."})
		a.syncThreadByID("s-1")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Answered") && textsHave(tt, "Thinking…") })
		saveShot(t, tt, dir, "07-desktop-answered-running.png", 1280, 720)
	}

	// 8) Desktop persistent send failure above the composer with Retry.
	{
		a, m, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 570, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Please run the full verification gate."},
			protocol.Event{Seq: 571, SessionID: "s-1", Type: protocol.EventTextDone,
				Text: "I’ll run tests, vet, and lint, then report back."},
		)
		markShotSessionRunning(t, a, m, tt, "s-1")
		m.mu.Lock()
		m.promptErr = errors.New("connection reset by peer")
		m.mu.Unlock()
		typeInto(t, tt, "Message", "Also update the release notes")
		click(t, tt, "Send")
		waitUI(t, tt, func() bool {
			return a.actionErr.Peek() != "" &&
				textsHave(tt, "Could not send message: connection reset by peer") &&
				textsHave(tt, "Retry")
		})
		saveShot(t, tt, dir, "08-desktop-send-error.png", 1280, 720)
	}

	// 9) Mobile Select Q&A card.
	{
		a, _, tt := seedShotApp(t, 390, 844, true)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1",
			protocol.Event{Seq: 580, SessionID: "s-1", Type: protocol.EventUserMessage,
				Text: "Which Q&A improvement matters most on mobile?"},
			protocol.Event{Seq: 581, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: shotSelectApproval("shot-mobile-select")},
		)
		waitUI(t, tt, func() bool { return textsHave(tt, "Agent question") })
		saveShot(t, tt, dir, "09-mobile-select-qa.png", 390, 844)
	}

	// 10) Mobile Tool Permission card.
	{
		a, _, tt := seedShotApp(t, 390, 844, true)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
		applyShotEvents(t, a, tt, "s-2",
			protocol.Event{Seq: 590, SessionID: "s-2", Type: protocol.EventUserMessage,
				Text: "Apply the card refinements."},
			protocol.Event{Seq: 591, SessionID: "s-2", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{
					ID: "shot-mobile-perm", SessionID: "s-2", Kind: protocol.ApprovalToolPermission,
					Title:    "Allow file edit?",
					Message:  "agy wants to edit internal/ui/chat.go.",
					ToolName: "edit",
					ToolArgs: []byte(`{"path":"internal/ui/chat.go","edits":2,` +
						`"summary":"Restyle agent questions and tool permissions"}`),
				}},
		)
		waitUI(t, tt, func() bool {
			return textsHave(tt, "Allow file edit?") && textsHave(tt, "Permission arguments")
		})
		saveShot(t, tt, dir, "10-mobile-tool-permission.png", 390, 844)
	}
}
