package ui

import (
	"errors"
	"path/filepath"
	"testing"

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
			textsHave(tt, "The daemon restarted and this conversation was interrupted. Continue picks it up again in the same context on pi.")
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
			!textsHave(tt, "Session: Repo two")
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
