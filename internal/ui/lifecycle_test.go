package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"amate/internal/client"
	"amate/internal/config"
	"amate/internal/protocol"
)

// Clear new i18n keys for the lifecycle UI additions.
var _ = T("Restore to sidebar")

// A stopped pi conversation now lives in the sidebar; opening it stays
// read-only and offers Continue, which resumes the agent in place.
func TestStoppedSidebarConversationOffersContinue(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "h-pi", Name: "Interrupted pi", Agent: protocol.AgentPi,
			Cwd: "/repo", Status: protocol.StatusStopped, Interrupted: true,
		}}
		mb.events["h-pi"] = []protocol.Event{
			{Seq: 1, SessionID: "h-pi", Type: protocol.EventTextDone, Text: "old answer"},
		}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Interrupted pi") })
	click(t, tt, "Session: Interrupted pi")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-pi" && a.activeReadOnly() &&
			textsHave(tt, "Read-only history") &&
			textsHave(tt, "Continue conversation") &&
			textsHave(tt, "Continue conversation")
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "old answer") })
	click(t, tt, "Continue conversation")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		resumed := append([]string(nil), m.resumed...)
		m.mu.Unlock()
		return len(resumed) == 1 && resumed[0] == "h-pi" &&
			!a.activeReadOnly() && textsHave(tt, "Message") &&
			!textsHave(tt, "Read-only history")
	})
}

// A stopped Pi conversation whose native context is missing turns the
// Continue dead-end into an explicit summary recovery that preserves the
// saved transcript and unsent draft.
func TestResumeMissingNativeContextOffersSummaryWithoutDeadEnd(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(st *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "h-missing", Name: "Missing context", Agent: protocol.AgentPi,
			Cwd: "/repo", Status: protocol.StatusStopped, Interrupted: true,
		}}
		mb.events["h-missing"] = []protocol.Event{
			{Seq: 1, SessionID: "h-missing", Type: protocol.EventUserMessage, Text: "saved question"},
			{Seq: 2, SessionID: "h-missing", Type: protocol.EventTextDone, Text: "saved answer"},
		}
		mb.resumeErr = &client.HTTPError{
			Method: "POST", Path: "/api/v1/sessions/h-missing/resume", Status: 409,
			Body: "conversation cannot be resumed: native agent context is missing: pi native context for this conversation was not found; start a new conversation with a summary instead",
		}
		_ = st.SetDraft("endpoint:http://127.0.0.1:7777", "h-missing", "unsent draft stays")
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Missing context") })
	click(t, tt, "Session: Missing context")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-missing" && textsHave(tt, "Continue conversation") &&
			textsHave(tt, "saved answer")
	})
	if got := a.composer.Peek(); got != "unsent draft stays" {
		t.Fatalf("read-only draft = %q, want unsent draft stays", got)
	}
	click(t, tt, "Continue conversation")
	waitUI(t, tt, func() bool {
		return a.resumeContextMissing["h-missing"] &&
			textsHave(tt, "Native context missing. Transcript and draft preserved.") &&
			!textsHave(tt, "Continue conversation")
	})
	if textsHave(tt, "Retry") {
		t.Fatalf("missing-context failure still offered a dead-end Retry: %v", tt.Texts())
	}
	if errText := a.actionErr.Peek(); strings.Contains(errText, "409") || strings.Contains(errText, "POST") {
		t.Fatalf("raw HTTP error leaked into action strip: %q", errText)
	}
	if got := a.composer.Peek(); got != "unsent draft stays" {
		t.Fatalf("missing-context resume lost draft: %q", got)
	}
	r := find(t, tt, "New conversation with summary")
	if r.W < 8 || r.H < 30 {
		t.Fatalf("promoted summary action too small: %+v", r)
	}
	click(t, tt, "New conversation with summary")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && a.newSessHandoff.Peek() &&
			strings.Contains(a.newSessSummary.Peek(), "saved question") &&
			strings.Contains(a.newSessSummary.Peek(), "saved answer") &&
			strings.Contains(a.newSessSummary.Peek(), "unsent draft stays")
	})
	if a.activeID.Peek() != "h-missing" {
		t.Fatalf("summary dialog changed active conversation: %q", a.activeID.Peek())
	}
	m.mu.Lock()
	deleted, archived := len(m.deleted), len(m.archived)
	m.mu.Unlock()
	if deleted != 0 || archived != 0 {
		t.Fatalf("missing-context recovery mutated original: deleted=%d archived=%d", deleted, archived)
	}
}

// Archiving a stopped sidebar row hides it without deleting anything;
// the conversation stays reachable from Past conversations and can be
// restored to the sidebar.
func TestArchiveStoppedRowAndRestore(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "h-agy", Name: "Old agy", Agent: protocol.AgentAgy,
			Cwd: "/repo", Status: protocol.StatusStopped,
		}}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Old agy") })
	click(t, tt, "Archive conversation: Old agy")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		archived := append([]string(nil), m.archived...)
		m.mu.Unlock()
		return len(archived) == 1 && archived[0] == "h-agy" && !textsHave(tt, "Session: Old agy")
	})
	m.mu.Lock()
	deleted := len(m.deleted)
	m.mu.Unlock()
	if deleted != 0 {
		t.Fatalf("archive issued DELETE %d times", deleted)
	}
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open conversation: Old agy") })
	click(t, tt, "Open conversation: Old agy")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-agy" && textsHave(tt, "Restore to sidebar")
	})
	click(t, tt, "Restore to sidebar")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Session: Old agy") &&
			!textsHave(tt, "Restore to sidebar") && !a.threads["h-agy"].Info.Archived
	})
}

// Stopping a live agent asks first; Cancel keeps it running and only
// the explicit confirm ends it.
func TestStopAgentRequiresConfirmation(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Stop agent: Repo two")
	waitUI(t, tt, func() bool {
		return a.stopConfirm.Peek() && textsHave(tt, "Stop agent?")
	})
	m.mu.Lock()
	if got := append([]string(nil), m.deleted...); len(got) != 0 {
		m.mu.Unlock()
		t.Fatalf("stop dialog already deleted: %v", got)
	}
	m.mu.Unlock()
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		return !a.stopConfirm.Peek() && textsHave(tt, "Session: Repo two")
	})
	m.mu.Lock()
	if got := append([]string(nil), m.deleted...); len(got) != 0 {
		m.mu.Unlock()
		t.Fatalf("cancel still deleted: %v", got)
	}
	m.mu.Unlock()
	click(t, tt, "Stop agent: Repo two")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() })
	click(t, tt, "Stop agent")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		deleted := append([]string(nil), m.deleted...)
		m.mu.Unlock()
		return len(deleted) == 1 && deleted[0] == "s-3" &&
			textsHave(tt, "Session: Repo two") &&
			textsHave(tt, "Archive conversation: Repo two") &&
			a.sessionReadOnly("s-3")
	})
}

// Network drops show a quiet reconnecting banner while retries stay
// within the grace window, instead of an actionable error.
func TestReconnectBannerStaysQuietThenRecovers(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	a.async = true
	a.reconnectGrace = 50
	m.mu.Lock()
	m.sseErr = errors.New("sse down")
	m.mu.Unlock()
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-1" && a.reconnecting.Peek() &&
			textsHave(tt, "Reconnecting…") && a.actionErr.Peek() == ""
	})
	if textsHave(tt, "Retry") || textsHave(tt, "Session stream disconnected: sse down") {
		t.Fatalf("transient reconnect surfaced an actionable error: %v", tt.Texts())
	}
	m.mu.Lock()
	m.sseErr = nil
	m.mu.Unlock()
	waitUI(t, tt, func() bool {
		return !a.reconnecting.Peek() && !textsHave(tt, "Reconnecting…") &&
			a.actionErr.Peek() == ""
	})
}

// Phones have no Shift+Enter, so the composer exposes a New line
// button that inserts a newline without sending the prompt.
func TestPhoneNewlineButtonInsertsWithoutSending(t *testing.T) {
	a, m, _, tt := seedWorkspaceAppAt(t, 390, 844)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	waitUI(t, tt, func() bool { return textsHave(tt, "New line") })
	focus(t, tt, "Message")
	tt.Type("line one")
	waitUI(t, tt, func() bool { return a.composer.Peek() == "line one" })
	click(t, tt, "New line")
	waitUI(t, tt, func() bool { return a.composer.Peek() == "line one\n" })
	focus(t, tt, "Message")
	tt.Type("line two")
	waitUI(t, tt, func() bool { return a.composer.Peek() == "line one\nline two" })
	m.mu.Lock()
	sent := append([]string(nil), m.prompts...)
	m.mu.Unlock()
	if len(sent) != 0 {
		t.Fatalf("New line sent the prompt: %v", sent)
	}
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 1 && m.prompts[0] == "s-1:line one\nline two"
	})
}

// A stopped agy conversation has no reliable native resume path, so it
// offers an editable summary handoff in a new conversation. Creating
// the handoff must only prefill a draft, never send it or touch the
// original stored conversation.
func TestStoppedAgyOffersEditableSummaryHandoff(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "h-agy", Name: "Old agy", Agent: protocol.AgentAgy,
			Cwd: "/repo", Status: protocol.StatusStopped,
		}}
		mb.events["h-agy"] = []protocol.Event{
			{Seq: 1, SessionID: "h-agy", Type: protocol.EventUserMessage, Text: "Plan the migration"},
			{Seq: 2, SessionID: "h-agy", Type: protocol.EventTextDone, Text: "Migration plan ready"},
		}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Old agy") })
	click(t, tt, "Session: Old agy")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-agy" &&
			textsHave(tt, "New conversation with summary") &&
			textsHave(tt, "Migration plan ready")
	})
	click(t, tt, "New conversation with summary")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() &&
			strings.Contains(a.newSessSummary.Peek(), "Plan the migration") &&
			strings.Contains(a.newSessSummary.Peek(), "Migration plan ready") &&
			textsHave(tt, "Conversation summary (editable, not sent automatically)")
	})
	if got := a.newAgentSel.Peek(); got != 1 {
		t.Fatalf("summary handoff agent selector = %d, want agy", got)
	}
	typeInto(t, tt, "Conversation summary", "Edited handoff summary")
	waitUI(t, tt, func() bool { return a.newSessSummary.Peek() == "Edited handoff summary" })
	click(t, tt, "Create session")
	newID := ""
	waitUI(t, tt, func() bool {
		newID = a.activeID.Peek()
		return newID != "" && newID != "h-agy" &&
			a.composer.Peek() == "Edited handoff summary" && !a.activeReadOnly()
	})
	m.mu.Lock()
	reqs := append([]protocol.CreateSessionRequest(nil), m.createReqs...)
	prompts := append([]string(nil), m.prompts...)
	deleted := append([]string(nil), m.deleted...)
	archived := append([]string(nil), m.archived...)
	history := append([]protocol.SessionInfo(nil), m.history...)
	m.mu.Unlock()
	if len(reqs) != 1 || reqs[0].Agent != protocol.AgentAgy || reqs[0].Cwd != "/repo" {
		t.Fatalf("create requests = %+v, want agy in /repo", reqs)
	}
	if len(prompts) != 0 {
		t.Fatalf("summary handoff auto-sent prompts: %v", prompts)
	}
	if len(deleted) != 0 || len(archived) != 0 {
		t.Fatalf("summary handoff mutated original conversation: deleted=%v archived=%v", deleted, archived)
	}
	if a.threads["h-agy"] == nil {
		t.Fatal("original conversation thread was removed")
	}
	foundOriginal := false
	for _, h := range history {
		if h.ID == "h-agy" {
			foundOriginal = true
		}
	}
	if !foundOriginal {
		t.Fatalf("original conversation disappeared from history: %+v", history)
	}
	if a.drafts[newID] != "Edited handoff summary" {
		t.Fatalf("handoff draft = %q, want edited summary", a.drafts[newID])
	}
}

// The last selected conversation and its unsent draft survive closing
// and reopening the client on the same host.
func TestDraftAndLastSessionSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	m := newMock()
	m.sessions = []protocol.SessionInfo{
		{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
		{ID: "s-2", Name: "Repo two", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
	}
	m.events["s-1"] = []protocol.Event{{Seq: 1, SessionID: "s-1", Type: protocol.EventTextDone, Text: "hi"}}
	m.events["s-2"] = []protocol.Event{{Seq: 1, SessionID: "s-2", Type: protocol.EventTextDone, Text: "yo"}}

	a1 := NewApp()
	a1.SetAsync(true)
	a1.SetConfigStore(config.OpenPath(path))
	a1.SetEndpoint("http://127.0.0.1:7777", "tok")
	a1.SetBackend(m)
	a1.newWorkCtx()
	tt1 := newTester(t, a1.View, 1280, 800)
	tt1.Frame()
	waitUI(t, tt1, func() bool { return a1.online.Peek() && len(a1.sessions.Peek()) == 2 })
	click(t, tt1, "Session: Repo one")
	waitUI(t, tt1, func() bool { return a1.activeID.Peek() == "s-1" })
	focus(t, tt1, "Message")
	tt1.Type("unsent words")
	waitUI(t, tt1, func() bool { return a1.composer.Peek() == "unsent words" })
	click(t, tt1, "Session: Repo two")
	waitUI(t, tt1, func() bool { return a1.activeID.Peek() == "s-2" })
	a1.Close()

	a2 := NewApp()
	a2.SetAsync(true)
	a2.SetConfigStore(config.OpenPath(path))
	a2.SetEndpoint("http://127.0.0.1:7777", "tok")
	a2.SetBackend(m)
	a2.newWorkCtx()
	t.Cleanup(a2.Close)
	tt2 := newTester(t, a2.View, 1280, 800)
	tt2.Frame()
	waitUI(t, tt2, func() bool {
		return a2.online.Peek() && a2.activeID.Peek() == "s-2"
	})
	click(t, tt2, "Session: Repo one")
	waitUI(t, tt2, func() bool {
		return a2.activeID.Peek() == "s-1" && a2.composer.Peek() == "unsent words"
	})
}

// A stopped agy conversation with a hook-captured conversation ID can be
// resumed in place, while the summary handoff remains available as a
// fallback.
func TestStoppedAgyWithConversationIDOffersContinue(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = nil
		mb.history = []protocol.SessionInfo{{
			ID: "h-agy-native", Name: "Native agy", Agent: protocol.AgentAgy,
			Cwd: "/repo", Status: protocol.StatusStopped,
			NativeConversationID: "conv-agy-existing",
		}}
		mb.events["h-agy-native"] = []protocol.Event{
			{Seq: 1, SessionID: "h-agy-native", Type: protocol.EventUserMessage, Text: "Old question"},
		}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Native agy") })
	click(t, tt, "Session: Native agy")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-agy-native" &&
			textsHave(tt, "Continue conversation") &&
			textsHave(tt, "New conversation with summary")
	})
	click(t, tt, "Continue conversation")
	waitUI(t, tt, func() bool {
		id := a.activeID.Peek()
		return id == "h-agy-native" && !a.sessionReadOnly(id)
	})
	m.mu.Lock()
	resumed := append([]string(nil), m.resumed...)
	m.mu.Unlock()
	if len(resumed) != 1 || resumed[0] != "h-agy-native" {
		t.Fatalf("resumed sessions = %v, want h-agy-native", resumed)
	}
}

// A handoff summary is only offered after historical replay succeeds and
// edits typed while CreateSession is in flight are preserved as the new
// conversation's draft.
func TestHandoffSummaryWaitsForReplayAndKeepsCreateEdits(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "h-agy-replay", Name: "Replay agy", Agent: protocol.AgentAgy,
			Cwd: "/repo", Status: protocol.StatusStopped,
		}}
		mb.events["h-agy-replay"] = []protocol.Event{
			{Seq: 1, SessionID: "h-agy-replay", Type: protocol.EventUserMessage, Text: "Plan the migration"},
			{Seq: 2, SessionID: "h-agy-replay", Type: protocol.EventTextDone, Text: "Migration plan ready"},
		}
		mb.eventsErr = map[string]error{"h-agy-replay": errors.New("daemon offline")}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Replay agy") })
	click(t, tt, "Session: Replay agy")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-agy-replay" &&
			textsHave(tt, "Could not load conversation: daemon offline")
	})
	if textsHave(tt, "New conversation with summary") {
		t.Fatal("summary action appeared before historical replay succeeded")
	}
	// Direct call also refuses to summarize an unreplayed thread.
	a.openSummaryNewSession()
	tt.Frame()
	if a.newSessDlg.Peek() || !strings.Contains(a.actionErr.Peek(), "still loading") {
		t.Fatalf("unreplayed summary opened dialog=%v err=%q", a.newSessDlg.Peek(), a.actionErr.Peek())
	}
	a.clearActionError()
	m.mu.Lock()
	m.eventsErr = nil
	m.mu.Unlock()
	// Re-selecting restarts replay in this mock app.
	click(t, tt, "Session: Replay agy")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Migration plan ready") &&
			textsHave(tt, "New conversation with summary")
	})
	a.SetAsync(true)
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	m.mu.Lock()
	m.createGate = gate
	m.createEntered = entered
	m.mu.Unlock()
	click(t, tt, "New conversation with summary")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && a.newSessHandoff.Peek()
	})
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return a.newSessBusy.Peek() })
	<-entered
	typeInto(t, tt, "Conversation summary", "Edited while creating")
	waitUI(t, tt, func() bool { return a.newSessSummary.Peek() == "Edited while creating" })
	close(gate)
	newID := ""
	waitUI(t, tt, func() bool {
		newID = a.activeID.Peek()
		return newID != "" && newID != "h-agy-replay" &&
			!a.newSessDlg.Peek() && a.composer.Peek() == "Edited while creating"
	})
	if a.drafts[newID] != "Edited while creating" {
		t.Fatalf("in-flight summary edit lost: %q", a.drafts[newID])
	}
}

// Stopping a live session keeps its sidebar row, transcript, and unsent
// draft; Continue restores the same draft into the composer.
func TestStopPreservesHistoryTranscriptAndDraft(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.events["s-1"] = []protocol.Event{
			{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "keep this question"},
			{Seq: 2, SessionID: "s-1", Type: protocol.EventTextDone, Text: "keep this answer"},
		}
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-1" && textsHave(tt, "keep this answer")
	})
	focus(t, tt, "Message")
	tt.Type("draft survives stop")
	waitUI(t, tt, func() bool { return a.composer.Peek() == "draft survives stop" })
	click(t, tt, "Stop agent: Repo one")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() })
	click(t, tt, "Stop agent")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-1" && a.sessionReadOnly("s-1") &&
			textsHave(tt, "Session: Repo one") &&
			textsHave(tt, "Archive conversation: Repo one") &&
			textsHave(tt, "keep this answer") &&
			textsHave(tt, "Read-only history")
	})
	if got := a.composer.Peek(); got != "draft survives stop" {
		t.Fatalf("stop cleared active draft: %q", got)
	}
	if got := a.storedDraft("s-1"); got != "draft survives stop" {
		t.Fatalf("stop did not persist draft: %q", got)
	}
	click(t, tt, "Continue conversation")
	waitUI(t, tt, func() bool {
		return !a.sessionReadOnly("s-1") && a.composer.Peek() == "draft survives stop"
	})
	m.mu.Lock()
	deleted := append([]string(nil), m.deleted...)
	resumed := append([]string(nil), m.resumed...)
	m.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "s-1" {
		t.Fatalf("deleted = %v, want [s-1]", deleted)
	}
	if len(resumed) != 1 || resumed[0] != "s-1" {
		t.Fatalf("resumed = %v, want [s-1]", resumed)
	}
}

// At phone width a stopped Pi conversation still fits both the summary
// handoff and Continue controls inside the viewport.
func TestNarrowHistoryFooterOffersSummaryAndContinue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	m := newMock()
	m.sessions = []protocol.SessionInfo{{
		ID: "h-pi-narrow", Name: "Narrow pi", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusStopped, Interrupted: true,
	}}
	m.events["h-pi-narrow"] = []protocol.Event{
		{Seq: 1, SessionID: "h-pi-narrow", Type: protocol.EventUserMessage, Text: "Earlier work"},
		{Seq: 2, SessionID: "h-pi-narrow", Type: protocol.EventTextDone, Text: "Earlier answer"},
	}
	a := NewApp()
	a.SetAsync(true)
	a.SetConfigStore(config.OpenPath(path))
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 390, 844)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 1 })
	a.selectSession("h-pi-narrow")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-pi-narrow" &&
			textsHave(tt, "Continue conversation") &&
			textsHave(tt, "New conversation with summary")
	})
	for _, label := range []string{"Continue conversation", "New conversation with summary"} {
		r := find(t, tt, label)
		if r.X < 0 || r.W < 8 || r.X+r.W > 390.5 {
			t.Fatalf("%q rect = %+v outside 390-wide viewport", label, r)
		}
	}
	click(t, tt, "New conversation with summary")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() &&
			strings.Contains(a.newSessSummary.Peek(), "Earlier answer")
	})
}
