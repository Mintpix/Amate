package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// The command palette filters commands, settings and sessions and runs
// the selected action through the real keyboard shortcut path.
func TestCommandPaletteFiltersAndRunsActions(t *testing.T) {
	a, m, store, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{
			{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi,
				Cwd: "/repo", Status: protocol.StatusIdle, Branch: "main"},
			{ID: "s-2", Name: "Docs pass", Agent: protocol.AgentAgy,
				Cwd: "/docs", Status: protocol.StatusIdle},
		}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool {
		return a.paletteOpen.Peek() && textsHave(tt, "Command palette")
	})
	focus(t, tt, "Search commands and settings")
	tt.Type("theme")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Toggle light and dark theme") &&
			!textsHave(tt, "Settings: Connections")
	})
	click(t, tt, "Run: Toggle light and dark theme")
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.themeName.Peek() == config.ThemePaper &&
			store.ThemeName() == config.ThemePaper
	})
	// Cmd+Shift+P filters a setting and opens its settings section.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("auto-scroll")
	waitUI(t, tt, func() bool { return textsHave(tt, "Auto-scroll to newest message") })
	click(t, tt, "Run: Auto-scroll to newest message")
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.settingsOpen.Peek() && a.settingsTab.Peek() == 3
	})
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
	// Session jump selects that conversation.
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("Docs pass")
	waitUI(t, tt, func() bool { return textsHave(tt, "Run: Docs pass") })
	click(t, tt, "Run: Docs pass")
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.activeID.Peek() == "s-2" && textsHave(tt, "Docs pass")
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) != 2 {
		t.Fatalf("palette mutated session list: %+v", m.sessions)
	}
}

// Typing in the palette resets the highlighted row to the top match,
// and arrow keys plus Enter run the chosen row.
func TestCommandPaletteKeyboardNavigation(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo one",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Key(0, ui.KeyDown)
	waitUI(t, tt, func() bool { return a.paletteIndex.Peek() == 1 })
	tt.Type("theme")
	waitUI(t, tt, func() bool {
		return a.paletteIndex.Peek() == 0 && textsHave(tt, "Toggle light and dark theme")
	})
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.themeName.Peek() == config.ThemePaper &&
			!a.settingsOpen.Peek()
	})
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Settings: Connections") })
	tt.Key(0, ui.KeyDown)
	waitUI(t, tt, func() bool { return a.paletteIndex.Peek() == 1 })
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.settingsOpen.Peek() && a.settingsTab.Peek() == 1
	})
}

func TestCommandPaletteSettingsRowsUseCompactMetadata(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	section := compactPaletteSection(t, a)
	assertPaletteGroups(t, a, section)

	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("settings")
	waitUI(t, tt, func() bool { return textsHave(tt, section.title) })
	if textsHave(tt, "Open this settings section") {
		t.Fatal("settings section still repeats a generic subtitle")
	}
	hint := a.paletteShortcutHint(section)
	if hint == "" || !textsHave(tt, hint) {
		t.Fatalf("settings shortcut hint %q is missing: %v", hint, tt.Texts())
	}
	row := findRect(t, tt, "Run: "+section.title)
	if row.H > 40 {
		t.Fatalf("single-line settings result height = %.1f, want at most 40 DIP", row.H)
	}
}

func compactPaletteSection(t *testing.T, a *App) paletteItem {
	t.Helper()
	var section, setting paletteItem
	for _, item := range a.paletteSettings() {
		if item.id == "settings-section-"+settingsSections[0].title {
			section = item
		}
		if item.id == "setting-Auto-scroll to newest message" {
			setting = item
		}
	}
	if section.title == "" || section.sub != "" || section.category != "" {
		t.Fatalf("settings section row has duplicate copy: %+v", section)
	}
	if setting.title == "" || setting.sub == "" || setting.category != "" {
		t.Fatalf("individual setting metadata = %+v", setting)
	}
	return section
}

func assertPaletteGroups(t *testing.T, a *App, section paletteItem) {
	t.Helper()
	if got := paletteGroup(a.paletteActions()[0]); got != "Actions" {
		t.Fatalf("action group = %q", got)
	}
	if got := paletteGroup(section); got != "Settings" {
		t.Fatalf("settings group = %q", got)
	}
	if got := paletteGroup(paletteItem{id: "session-s-1"}); got != "Sessions" {
		t.Fatalf("session group = %q", got)
	}
}

// A failed history replay surfaces a persistent error with Retry that
// replays through Events only, never subscribing to the live stream.
func TestStoppedHistoryReplayFailureRetryAsync(t *testing.T) {
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Live", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle}}
	m.history = []protocol.SessionInfo{{ID: "h-1", Name: "Stopped async",
		Agent: protocol.AgentAgy, Cwd: "/repo", Status: protocol.StatusStopped}}
	m.events["h-1"] = []protocol.Event{
		{Seq: 1, SessionID: "h-1", Type: protocol.EventTextDone, Text: "recovered answer"},
	}
	m.eventsErr = map[string]error{"h-1": errors.New("daemon offline")}
	a := NewApp()
	a.SetAsync(true)
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 2 })
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open conversation: Stopped async") })
	click(t, tt, "Open conversation: Stopped async")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-1" &&
			textsHave(tt, "Could not load conversation: daemon offline") &&
			a.actionCanRetry.Peek() && a.actionScope == "stream:h-1"
	})
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "recovered answer") && a.actionErr.Peek() == ""
	})
	time.Sleep(60 * time.Millisecond)
	tt.Frame()
	m.mu.Lock()
	calls := m.eventsCalls
	streams := len(m.streamCtxs)
	m.mu.Unlock()
	if calls != 2 {
		t.Fatalf("retry replay called Events %d times, want 2", calls)
	}
	if streams != 0 {
		t.Fatalf("stopped history retry called StreamEvents %d time(s)", streams)
	}
}

// On a phone-sized viewport the palette's pane action opens the mobile
// inspector sheet instead of mutating the hidden desktop inspector.
func TestCommandPalettePaneOpensPhoneSheet(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 844, true)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	openPhoneDrawer(t, tt)
	click(t, tt, "Open command palette")
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open Files pane") })
	tt.Key(0, ui.KeyEnter)
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.sheetOpen.Peek() &&
			a.sheetPane.Peek() == paneFiles
	})
}

// Stopped history sessions replay persisted events once and never enter
// the async live stream loop.
func TestStoppedHistorySessionDoesNotStreamAsync(t *testing.T) {
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Live", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle}}
	m.history = []protocol.SessionInfo{{ID: "h-1", Name: "Stopped async",
		Agent: protocol.AgentAgy, Cwd: "/repo", Status: protocol.StatusStopped}}
	m.events["h-1"] = []protocol.Event{
		{Seq: 1, SessionID: "h-1", Type: protocol.EventUserMessage, Text: "old question"},
		{Seq: 2, SessionID: "h-1", Type: protocol.EventTextDone, Text: "old async answer"},
	}
	a := NewApp()
	a.SetAsync(true)
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 2 })
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open conversation: Stopped async") })
	click(t, tt, "Open conversation: Stopped async")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-1" && textsHave(tt, "old async answer")
	})
	time.Sleep(80 * time.Millisecond)
	tt.Frame()
	m.mu.Lock()
	streams := len(m.streamCtxs)
	m.mu.Unlock()
	if streams != 0 {
		t.Fatalf("stopped history session called StreamEvents %d time(s)", streams)
	}
	if a.actionErr.Peek() != "" {
		t.Fatalf("stopped history session raised action error: %q", a.actionErr.Peek())
	}
}

// Past conversations lists stopped sessions, filters them, opens one
// read-only and replaces the composer with a new-session action.
func TestPastConversationsSearchAndReadOnlyOpen(t *testing.T) {
	stoppedAt := time.Date(2026, 12, 20, 10, 30, 0, 0, time.Local)
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{
			{ID: "h-1", Name: "Old bug", Agent: protocol.AgentAgy,
				Cwd: "/work/legacy", Status: protocol.StatusStopped, UpdatedAt: stoppedAt},
			{ID: "h-2", Name: "Docs rewrite", Agent: protocol.AgentPi,
				Cwd: "/work/docs", Status: protocol.StatusStopped, UpdatedAt: stoppedAt},
		}
		mb.events["h-1"] = []protocol.Event{
			{Seq: 1, SessionID: "h-1", Type: protocol.EventUserMessage, Text: "old question"},
			{Seq: 2, SessionID: "h-1", Type: protocol.EventTextDone, Text: "old answer"},
		}
	})
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool {
		return a.historyOpen.Peek() && textsHave(tt, "Old bug") && textsHave(tt, "Docs rewrite")
	})
	focus(t, tt, "Search past conversations")
	tt.Type("legacy")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Open conversation: Old bug") && !textsHave(tt, "Open conversation: Docs rewrite")
	})
	click(t, tt, "Open conversation: Old bug")
	waitUI(t, tt, func() bool {
		return !a.historyOpen.Peek() && a.activeID.Peek() == "h-1" &&
			a.activeReadOnly() && textsHave(tt, "Read-only history") &&
			textsHave(tt, "New session here")
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "old answer") })
	if a.activeReadOnly() == false {
		t.Fatal("stopped history session should be read-only")
	}
}

// Replaying historical running or approval events must not flip a
// stopped history thread back to a live status or stale progress.
func TestHistoryReplayPreservesStoppedStatus(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{ID: "h-1", Name: "Old run",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
		mb.events["h-1"] = []protocol.Event{
			{Seq: 1, SessionID: "h-1", Type: protocol.EventTextDelta, Delta: "partial answer"},
			{Seq: 2, SessionID: "h-1", Type: protocol.EventStatusChanged,
				Status: protocol.StatusRunning, Detail: "working"},
			{Seq: 3, SessionID: "h-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{ID: "ap-1", SessionID: "h-1",
					Kind: protocol.ApprovalConfirm, Title: "Proceed?"}},
			{Seq: 4, SessionID: "h-1", Type: protocol.EventTurnDone},
		}
	})
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Old run") })
	click(t, tt, "Open conversation: Old run")
	waitUI(t, tt, func() bool {
		th := a.threads["h-1"]
		return a.activeID.Peek() == "h-1" && th != nil && th.LastSeq() == 4 &&
			textsHave(tt, "partial answer") && textsHave(tt, "Read-only history")
	})
	th := a.threads["h-1"]
	if th.Info.Status != protocol.StatusStopped {
		t.Fatalf("history status = %q, want stopped", th.Info.Status)
	}
	if th.Info.NeedsYouReason != "" || th.Progress != "" {
		t.Fatalf("history kept stale live state: reason=%q progress=%q",
			th.Info.NeedsYouReason, th.Progress)
	}
	if len(th.Pending) != 0 {
		t.Fatalf("history kept actionable approvals: %+v", th.Pending)
	}
	for _, it := range th.Items {
		if it.Streaming {
			t.Fatalf("history item stayed streaming: %+v", it)
		}
	}
	click(t, tt, "✕")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "" })
	m.mu.Lock()
	deleted := append([]string(nil), m.deleted...)
	m.mu.Unlock()
	if len(deleted) != 0 {
		t.Fatalf("closing read-only history issued DELETE: %v", deleted)
	}
}

// Inspector error surfaces expose Retry actions that reissue the failed
// scoped request instead of requiring a full pane recreation.
func TestDiffInspectorRetry(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	m.mu.Lock()
	m.diffErr = errors.New("diff failed")
	m.mu.Unlock()
	click(t, tt, "Diff")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "diff failed") && textsHave(tt, "Retry diff")
	})
	m.mu.Lock()
	m.diffErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry diff")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Workspace diff") && !textsHave(tt, "diff failed")
	})
}

func TestPTYInspectorRetry(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	m.mu.Lock()
	m.snapErr = errors.New("snapshot failed")
	m.mu.Unlock()
	click(t, tt, "PTY")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "snapshot failed") && textsHave(tt, "Retry snapshot")
	})
	m.mu.Lock()
	m.snapErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry snapshot")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "agy ready>") && !textsHave(tt, "snapshot failed")
	})
}

func TestGitPatchRetry(t *testing.T) {
	const wt = "/repo/.amate-worktrees/feat-x"
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo",
			Agent: protocol.AgentPi, Cwd: wt, Status: protocol.StatusIdle}}
		mb.gitStatus = protocol.GitStatus{IsRepo: true, Cwd: wt, Branch: "feat/x",
			Unstaged: []protocol.GitFileEntry{{Path: "dirty.go", Status: "M"}}}
		mb.diff = protocol.WorkspaceDiff{Files: []protocol.DiffFile{{
			Path: "dirty.go", Patch: "@@ dirty.go patch"}}}
	})
	click(t, tt, "Session: Repo")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open patch dirty.go") })
	m.mu.Lock()
	m.diffScopedErr = errors.New("patch failed")
	m.mu.Unlock()
	click(t, tt, "Open patch dirty.go")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "patch failed") && textsHave(tt, "Retry")
	})
	m.mu.Lock()
	m.diffScopedErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "@@ dirty.go patch") && !textsHave(tt, "patch failed")
	})
}

// A failed mutation after a failed scoped patch must clear patch retry
// ownership so Retry reloads Git status instead of the old patch.
func TestGitMutationFailureRetryAfterPatchError(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
		mb.gitStatus = protocol.GitStatus{IsRepo: true, Cwd: "/repo", Branch: "main",
			Unstaged: []protocol.GitFileEntry{{Path: "dirty.go", Status: "M"}}}
		mb.diff = protocol.WorkspaceDiff{Files: []protocol.DiffFile{{
			Path: "dirty.go", Patch: "@@ dirty.go patch"}}}
	})
	click(t, tt, "Session: Repo")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open patch dirty.go") })
	m.mu.Lock()
	m.diffScopedErr = errors.New("patch failed")
	m.mu.Unlock()
	click(t, tt, "Open patch dirty.go")
	waitUI(t, tt, func() bool { return textsHave(tt, "patch failed") })
	m.mu.Lock()
	m.diffScopedErr = nil
	m.gitStageErr = errors.New("stage failed")
	m.mu.Unlock()
	click(t, tt, "Stage dirty.go")
	waitUI(t, tt, func() bool { return textsHave(tt, "stage failed") })
	m.mu.Lock()
	diffsBefore := len(m.gitDiffs)
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool { return !textsHave(tt, "stage failed") })
	m.mu.Lock()
	diffsAfter := len(m.gitDiffs)
	m.mu.Unlock()
	if diffsAfter != diffsBefore {
		t.Fatalf("Retry reissued old scoped patch: diffs %d -> %d", diffsBefore, diffsAfter)
	}
}

// Desktop notifications fire for background status transitions, respect
// the persisted toggle, and clicks open the matching session.
func TestBackgroundNotificationsToggleAndClick(t *testing.T) {
	var got []string
	a, m, store, path, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{
			{ID: "s-1", Name: "Active work", Agent: protocol.AgentPi,
				Cwd: "/repo", Status: protocol.StatusIdle},
			{ID: "s-2", Name: "Background task", Agent: protocol.AgentAgy,
				Cwd: "/work", Status: protocol.StatusIdle},
		}
	})
	a.SetOnNotify(func(id, title, body string) {
		got = append(got, id+"|"+title+"|"+body)
	})
	click(t, tt, "Session: Active work")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	a.refreshSessions(a.connGen, a.backend)
	tt.Frame()
	if len(got) != 0 {
		t.Fatalf("initial load notified: %v", got)
	}
	m.mu.Lock()
	m.sessions[1].Status = protocol.StatusNeedsYou
	m.sessions[1].NeedsYouReason = "tool approval"
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	waitUI(t, tt, func() bool { return len(got) == 1 })
	wantID := notificationID("endpoint:http://127.0.0.1:7777", "s-2")
	if got[0] != wantID+"|Background task|Needs your input · tool approval" {
		t.Fatalf("notification = %q, want id %q", got[0], wantID)
	}
	// The active session never notifies itself.
	m.mu.Lock()
	m.sessions[0].Status = protocol.StatusDone
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	tt.Frame()
	if len(got) != 1 {
		t.Fatalf("active session notified: %v", got)
	}
	// Turning notifications off persists and suppresses later alerts.
	click(t, tt, "Settings")
	click(t, tt, "Sidebar")
	scrollSettingsToLabel(t, tt, "Desktop notifications for background sessions")
	click(t, tt, "Desktop notifications for background sessions")
	waitUI(t, tt, func() bool {
		return !a.notificationsOn.Peek() && !store.NotificationsEnabled() &&
			!config.OpenPath(path).NotificationsEnabled()
	})
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
	m.mu.Lock()
	m.sessions[1].Status = protocol.StatusRunning
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	tt.Frame()
	m.mu.Lock()
	m.sessions[1].Status = protocol.StatusDone
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	tt.Frame()
	if len(got) != 1 {
		t.Fatalf("disabled preference still notified: %v", got)
	}
	// Re-enable in memory and simulate clicking the notification.
	a.notificationsOn.Set(true)
	got = nil
	m.mu.Lock()
	m.sessions[1].Status = protocol.StatusRunning
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	tt.Frame()
	m.mu.Lock()
	m.sessions[1].Status = protocol.StatusDone
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	waitUI(t, tt, func() bool { return len(got) == 1 })
	if !strings.HasPrefix(got[0], notificationID("endpoint:http://127.0.0.1:7777", "s-2")+"|Background task|Finished") {
		t.Fatalf("done notification = %q", got[0])
	}
	notifyID := got[0][:strings.Index(got[0], "|")]
	a.OpenNotificationID(notifyID)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	if err := store.ResetPreferences(); err != nil {
		t.Fatal(err)
	}
	if !store.NotificationsEnabled() {
		t.Fatal("reset should restore notifications enabled")
	}
}

// A stopped worktree session shows its managed worktree in Git and can
// remove it with confirmation; failures stay visible and retryable.
func TestWorktreeRemovalFromGitPane(t *testing.T) {
	wt := "/repo/.amate-worktrees/feat-x"
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{
			ID: "s-wt", Name: "Worktree task", Agent: protocol.AgentPi,
			Cwd: wt, WorktreePath: wt, Branch: "feat/x", Status: protocol.StatusStopped,
		}}
		mb.gitStatus = protocol.GitStatus{IsRepo: true, Cwd: wt, Branch: "feat/x"}
	})
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree task") })
	click(t, tt, "Open conversation: Worktree task")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-wt" &&
			textsHave(tt, "No messages recorded in this conversation.") &&
			!textsHave(tt, "Send a prompt below.")
	})
	click(t, tt, "Git")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Managed worktree") && textsHave(tt, "Remove worktree") &&
			textsHave(tt, "feat/x") && textsHave(tt, wt)
	})
	m.mu.Lock()
	m.removeWorktreeErr = errors.New("worktree has local modifications")
	m.mu.Unlock()
	click(t, tt, "Remove worktree")
	waitUI(t, tt, func() bool {
		tv := a.views["s-wt"]
		return tv != nil && tv.WorktreePreview.Peek() != nil &&
			textsHave(tt, "Confirm removal")
	})
	click(t, tt, "Confirm removal")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Could not remove worktree: worktree has local modifications") &&
			textsHave(tt, "Remove worktree")
	})
	m.mu.Lock()
	m.removeWorktreeErr = nil
	m.mu.Unlock()
	click(t, tt, "Remove worktree")
	waitUI(t, tt, func() bool {
		tv := a.views["s-wt"]
		return tv != nil && tv.WorktreePreview.Peek() != nil &&
			textsHave(tt, "Confirm removal")
	})
	click(t, tt, "Confirm removal")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		calls := len(m.removeWorktreeCalls)
		m.mu.Unlock()
		return calls == 2 && textsHave(tt, "Worktree removed · /repo") &&
			!textsHave(tt, "Managed worktree") &&
			a.threads["s-wt"].Info.Cwd == "/repo" &&
			a.threads["s-wt"].Info.WorktreePath == ""
	})
}

// Palette keyboard scroll coverage.
func TestCommandPaletteKeyboardSelectionScrollsLastMatch(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("settings")
	items := filterPalette(a.paletteItems(), "settings")
	if len(items) < 8 {
		t.Fatalf("expected settings overflow, got %d matches", len(items))
	}
	last := items[len(items)-1]
	lastLabel := "Run: " + last.title
	waitUI(t, tt, func() bool { return textsHave(tt, last.title) })
	tt.Frame()
	viewport := findRect(t, tt, "Command palette results")
	before := findRect(t, tt, lastLabel)
	if before.Y < viewport.Y+viewport.H-0.5 {
		t.Fatalf("final row starts inside viewport: row=%+v viewport=%+v", before, viewport)
	}
	for range len(items) - 1 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return a.paletteIndex.Peek() == len(items)-1 })
	tt.Frame()
	row := findRect(t, tt, lastLabel)
	if row.Y < viewport.Y-0.5 || row.Y+row.H > viewport.Y+viewport.H+0.5 {
		t.Fatalf("selected final row clipped: row=%+v viewport=%+v", row, viewport)
	}
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && a.settingsOpen.Peek() && a.settingsTab.Peek() == 6
	})
}

// The working-directory field is full-width on its own row, with a
// 32-DIP Browse action above it and wrapped path feedback below, including
// on a phone with the worktree options expanded and a long path typed in.
func assertPhoneDirectoryLayout(t *testing.T, tt *ui.Tester) {
	t.Helper()
	dir := findRect(t, tt, "Working directory")
	browse := findRect(t, tt, "Browse working directory")
	if dir.W < 280 {
		t.Fatalf("working directory input width = %v, want >= 280", dir.W)
	}
	if dir.X < 8 || dir.X+dir.W > 382 || browse.X < 8 || browse.X+browse.W > 382 {
		t.Fatalf("directory controls outside phone dialog: dir=%+v browse=%+v", dir, browse)
	}
	if browse.Y+browse.H > dir.Y+0.5 {
		t.Fatalf("Browse should sit above the full-width field: dir=%+v browse=%+v", dir, browse)
	}
}

func TestNewSessionDirectoryInputFitsPhoneDialog(t *testing.T) {
	a, _, tt := seedNewSessionApp(t, 390, 844)
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && textsHave(tt, "New session agent: agy")
	})
	longPath := "/home/pixel/code/Amate/internal/ui/feature-demo-long-directory-name"
	focus(t, tt, "Working directory")
	tt.Type(longPath)
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	focus(t, tt, "Worktree branch")
	tt.Type("feat/phone-worktree-layout")
	focus(t, tt, "Worktree base ref")
	tt.Type("origin/main")
	tt.Frame()
	if a.cwdIn.Peek() != longPath || !textsHave(tt, longPath) {
		t.Fatalf("cwd input/hint = %q texts=%v", a.cwdIn.Peek(), tt.Texts())
	}
	assertPhoneDirectoryLayout(t, tt)
	branch := findRect(t, tt, "Worktree branch")
	base := findRect(t, tt, "Worktree base ref")
	if branch.W < 180 || base.W < 180 {
		t.Fatalf("worktree fields too narrow: branch=%+v base=%+v", branch, base)
	}
	for _, label := range []string{"Worktree branch", "Worktree base ref", "Create session"} {
		r := findRect(t, tt, label)
		if r.Y < 0 || r.Y+r.H > 845 {
			t.Fatalf("%s outside phone viewport: %+v", label, r)
		}
	}
}

func seedCustomCwdBrowseApp(t *testing.T) (*App, *config.Store, string, *ui.Tester) {
	t.Helper()
	a, _, store, path, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		home := protocol.FSDirsResponse{
			Path: "/home", Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}},
			Entries: []protocol.DirEntry{{Name: "alpha", Path: "/home/alpha", IsGit: true}},
		}
		mb.dirs[""] = home
		mb.dirs["/home"] = home
		mb.dirs["/home/alpha"] = protocol.FSDirsResponse{
			Path: "/home/alpha", Parent: "/home",
			Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
			Entries: []protocol.DirEntry{{Name: "repo", Path: "/home/alpha/repo", IsGit: true}},
		}
	})
	return a, store, path, tt
}

func openSettingsCustomCwd(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	scrollSettingsToLabel(t, tt, "Custom")
	click(t, tt, "Custom")
	waitUI(t, tt, func() bool { return textsHave(tt, "Custom working directory") })
	scrollSettingsToBottom(t, tt)
}

func TestCustomWorkingDirectoryBrowsePersistsAndPrefills(t *testing.T) {
	a, store, path, tt := seedCustomCwdBrowseApp(t)
	openSettingsCustomCwd(t, tt)
	click(t, tt, "Browse custom working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirPath.Peek() == "/home" &&
			textsHave(tt, "Choose default working directory") &&
			textsHave(tt, "Directory: alpha")
	})
	click(t, tt, "Directory: alpha")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home/alpha" })
	click(t, tt, "Select Folder")
	waitUI(t, tt, func() bool {
		if a.dirOpen.Peek() || a.customCwdIn.Peek() != "/home/alpha" {
			return false
		}
		_, custom := store.CwdStrategy()
		return custom == "/home/alpha" && a.settingsOpen.Peek()
	})
	if _, custom := config.OpenPath(path).CwdStrategy(); custom != "/home/alpha" {
		t.Fatalf("reloaded custom cwd = %q", custom)
	}
	click(t, tt, "Close settings")
	click(t, tt, "New session")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/home/alpha"
	})
	click(t, tt, "Cancel")
}

func TestCustomWorkingDirectoryBrowseCancelPreservesDraft(t *testing.T) {
	a, store, _, tt := seedCustomCwdBrowseApp(t)
	openSettingsCustomCwd(t, tt)
	typeInto(t, tt, "Custom working directory", "/typed/custom")
	waitUI(t, tt, func() bool {
		_, custom := store.CwdStrategy()
		return a.customCwdIn.Peek() == "/typed/custom" && custom == "/typed/custom"
	})
	scrollSettingsToBottom(t, tt)
	click(t, tt, "Browse custom working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirEntry.Peek() == "/typed/custom"
	})
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.settingsOpen.Peek() &&
			a.customCwdIn.Peek() == "/typed/custom"
	})
	if _, custom := store.CwdStrategy(); custom != "/typed/custom" {
		t.Fatalf("cancelled picker rewrote custom cwd = %q", custom)
	}
}

func TestDirectoryBrowserStartsFromDraftPathEntryAndHomeRecovery(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 1280, 800)
	home := protocol.FSDirsResponse{Path: "/home",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "alpha", Path: "/home/alpha"}}}
	m.mu.Lock()
	m.dirs[""] = home
	m.dirs["/home"] = home
	m.dirs["/repo"] = protocol.FSDirsResponse{Path: "/repo", Parent: "/",
		Entries: []protocol.DirEntry{{Name: "sub", Path: "/repo/sub"}}}
	m.dirs["/repo/sub"] = protocol.FSDirsResponse{Path: "/repo/sub", Parent: "/repo"}
	m.dirErrs["/missing"] = errors.New("no such directory")
	m.mu.Unlock()
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", "/repo")
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirEntry.Peek() == "/repo" &&
			a.dirPath.Peek() == "/repo"
	})
	typeInto(t, tt, "Folder path", "/repo/sub")
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "/repo/sub" && a.dirEntry.Peek() == "/repo/sub"
	})
	typeInto(t, tt, "Folder path", "/missing")
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "" && strings.Contains(a.dirErr.Peek(), "no such directory")
	})
	click(t, tt, "Go to home folder")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "/home" && a.dirErr.Peek() == ""
	})
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.newSessDlg.Peek() && a.cwdIn.Peek() == "/repo"
	})
}

func seedStyledPhoneNewSessionApp(t *testing.T, h float32) (*App, *mockBackend, *ui.Tester) {
	t.Helper()
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	_ = store.SetFontSize(18)
	_ = store.SetDensity("spacious")
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo one",
		Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
	m.dirs[""] = protocol.FSDirsResponse{Path: "/home",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 390, h)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 1 })
	return a, m, tt
}

func assertDialogGutters(t *testing.T, tt *ui.Tester, label string, w, h float32) ui.Rect {
	t.Helper()
	r := findRect(t, tt, label)
	if !insideWindow(r, w, h) {
		t.Fatalf("%s outside viewport: %+v", label, r)
	}
	left, right := r.X, w-(r.X+r.W)
	if left < 8 || right < 8 || left > 24 || right > 24 {
		t.Fatalf("%s gutters = %.1f/%.1f, want 8..24: %+v", label, left, right, r)
	}
	if r.Y < 8 || r.Y+r.H > h-8 {
		t.Fatalf("%s vertical bounds outside 8-DIP gutter: %+v", label, r)
	}
	return r
}

func assertDirectoryHintAndActions(t *testing.T, tt *ui.Tester, h float32) {
	t.Helper()
	panel := assertDialogGutters(t, tt, "New session", 390, h)
	dir := findRect(t, tt, "Working directory")
	hint := findRect(t, tt, "Working directory full path")
	browse := findRect(t, tt, "Browse working directory")
	if dir.W < 280 || browse.H < 32 || !insideWindow(browse, 390, h) {
		t.Fatalf("directory field/browse too small: dir=%+v browse=%+v", dir, browse)
	}
	if !insideWindow(hint, 390, h) || hint.H <= 0 || hint.H > 64 {
		t.Fatalf("path hint out of bounds: dir=%+v browse=%+v hint=%+v", dir, browse, hint)
	}
	if hint.Y < dir.Y+dir.H-0.5 {
		t.Fatalf("path hint should follow input: dir=%+v hint=%+v", dir, hint)
	}
	for _, label := range []string{"Cancel", "Create session"} {
		r := findRect(t, tt, label)
		if !insideWindow(r, 390, h) || r.H < 32 ||
			r.X < panel.X || r.X+r.W > panel.X+panel.W+0.5 {
			t.Fatalf("%s outside phone dialog or under 32 DIP: %+v", label, r)
		}
	}
}

func TestNewSessionDirectoryFieldPathVariantsFitPhone(t *testing.T) {
	variants := []struct{ name, path string }{
		{"unbroken", "/home/" + strings.Repeat("very-long-unbroken-folder-name-", 6)},
		{"windows", `C:\Users\pixel\` + strings.Repeat("very-long-folder-name\\", 6)},
		{"chinese", "/用户/像素/项目/" + strings.Repeat("非常长的中文目录名称", 5)},
	}
	for _, vc := range variants {
		t.Run(vc.name, func(t *testing.T) {
			a, _, tt := seedStyledPhoneNewSessionApp(t, 844)
			openNewSessionAt(t, tt, true)
			waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
			typeInto(t, tt, "Working directory", vc.path)
			waitUI(t, tt, func() bool {
				return a.cwdIn.Peek() == vc.path && textsHave(tt, vc.path)
			})
			assertDirectoryHintAndActions(t, tt, 844)
			click(t, tt, "Cancel")
			waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
		})
	}
}

func TestNewSessionDirectoryFieldShortViewportActions(t *testing.T) {
	a, _, tt := seedStyledPhoneNewSessionApp(t, 600)
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", "/home/"+strings.Repeat("very-long-unbroken-folder-name-", 6))
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	panel := assertDialogGutters(t, tt, "New session", 390, 600)
	fields := findRect(t, tt, "New session fields")
	if !insideWindow(fields, 390, 600) || fields.Y+fields.H > panel.Y+panel.H {
		t.Fatalf("fields scroll viewport outside panel: fields=%+v panel=%+v", fields, panel)
	}
	for _, label := range []string{"Cancel", "Create session"} {
		r := findRect(t, tt, label)
		if !insideWindow(r, 390, 600) || r.H < 32 {
			t.Fatalf("%s outside short viewport or under 32 DIP: %+v", label, r)
		}
	}
}

func TestNewSessionShortViewportBlankBranchErrorVisible(t *testing.T) {
	a, _, tt := seedStyledPhoneNewSessionApp(t, 600)
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", "/home/"+strings.Repeat("very-long-unbroken-folder-name-", 6))
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.newSessErr.Peek(), "Enter a branch name")
	})
	panel := assertDialogGutters(t, tt, "New session", 390, 600)
	fields := findRect(t, tt, "New session fields")
	errRect := findRect(t, tt, "New session error")
	if !insideWindow(errRect, 390, 600) || errRect.Y < fields.Y+fields.H-0.5 ||
		errRect.X < panel.X || errRect.X+errRect.W > panel.X+panel.W+0.5 {
		t.Fatalf("error not visible below scroll viewport: fields=%+v error=%+v panel=%+v",
			fields, errRect, panel)
	}
	cancel := findRect(t, tt, "Cancel")
	if cancel.Y < errRect.Y+errRect.H-0.5 || cancel.H < 32 {
		t.Fatalf("actions should follow visible error: error=%+v cancel=%+v", errRect, cancel)
	}
	if !a.newSessDlg.Peek() || len(a.sessions.Peek()) != 1 {
		t.Fatalf("invalid submit closed dialog or created a session")
	}
}

func assertDialogControls(t *testing.T, tt *ui.Tester, panel ui.Rect, w, h, minH float32, labels ...string) {
	t.Helper()
	for _, label := range labels {
		r := findRect(t, tt, label)
		if !insideWindow(r, w, h) || r.H < minH ||
			r.X < panel.X || r.X+r.W > panel.X+panel.W+0.5 {
			t.Fatalf("%s outside dialog or under %.0f DIP: %+v", label, minH, r)
		}
	}
}

func assertDirPathRowFits(t *testing.T, tt *ui.Tester, panel ui.Rect, w, h float32) {
	t.Helper()
	path := findRect(t, tt, "Folder path")
	open := findRect(t, tt, "Open folder path")
	if path.W < 140 || path.H < 32 || open.H < 32 ||
		!insideWindow(path, w, h) || !insideWindow(open, w, h) ||
		path.X < panel.X || open.X+open.W > panel.X+panel.W+0.5 {
		t.Fatalf("dir path controls out of bounds: panel=%+v path=%+v open=%+v",
			panel, path, open)
	}
}

func assertLastDirCall(t *testing.T, m *mockBackend, want string) {
	t.Helper()
	m.mu.Lock()
	calls := append([]string(nil), m.dirCalls...)
	m.mu.Unlock()
	if len(calls) == 0 || calls[len(calls)-1] != want {
		t.Fatalf("picker requested %v, want %q", calls, want)
	}
}

func TestDirectoryBrowserPathControlsFitPhoneLargeFont(t *testing.T) {
	a, m, tt := seedStyledPhoneNewSessionApp(t, 844)
	longPath := "/home/very-long-workspace-folder-name"
	home := protocol.FSDirsResponse{Path: "/home", Parent: "/",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "very-long-workspace-folder-name", Path: longPath, IsGit: true}}}
	m.mu.Lock()
	m.dirs[""] = home
	m.dirs["/home"] = home
	m.dirs[longPath] = protocol.FSDirsResponse{Path: longPath, Parent: "/home",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "app", Path: longPath + "/app", IsGit: true}}}
	m.dirErrs["/missing/"+strings.Repeat("missing-folder-", 6)] = errors.New("no such directory on this host")
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", longPath)
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirPath.Peek() == longPath &&
			a.dirReady.Peek() && textsHave(tt, "Directory: app")
	})
	panel := assertDialogGutters(t, tt, "Directory Browser", 390, 844)
	assertDirPathRowFits(t, tt, panel, 390, 844)
	assertLastDirCall(t, m, longPath)
	missing := "/missing/" + strings.Repeat("missing-folder-", 6)
	typeInto(t, tt, "Folder path", missing)
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool { return strings.Contains(a.dirErr.Peek(), "no such directory") })
	assertDialogControls(t, tt, panel, 390, 844, 32,
		"Cancel", "Select Folder", "Go to home folder")
	click(t, tt, "Go to home folder")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "/home" && a.dirErr.Peek() == "" && a.dirReady.Get()
	})
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.newSessDlg.Peek() &&
			a.cwdIn.Peek() == longPath
	})
}

func TestDirectoryBrowserLargeFontShortViewportWindowsRoots(t *testing.T) {
	a, m, tt := seedStyledPhoneNewSessionApp(t, 600)
	winPath := `C:\Users\pixel`
	roots := []protocol.DirRoot{
		{Name: "C:\\", Path: "C:\\"}, {Name: "D:\\", Path: "D:\\"},
		{Name: "E:\\", Path: "E:\\"}, {Name: "F:\\", Path: "F:\\"},
	}
	listing := protocol.FSDirsResponse{Path: winPath, Parent: `C:\Users`,
		Roots: roots, Entries: []protocol.DirEntry{{Name: "work", Path: winPath + `\work`}}}
	bad := `C:\missing\` + strings.Repeat(`long-folder-name\`, 5)
	m.mu.Lock()
	m.dirs[""] = listing
	m.dirs[winPath] = listing
	m.dirErrs[bad] = errors.New(strings.Repeat("access is denied for this path ", 4))
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", winPath)
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirPath.Peek() == winPath && a.dirReady.Peek()
	})
	panel := assertDialogGutters(t, tt, "Directory Browser", 390, 600)
	assertDialogControls(t, tt, panel, 390, 600, 0,
		"Quick location C:\\", "Open folder path", "Filter folders")
	typeInto(t, tt, "Folder path", bad)
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.dirErr.Peek(), "access is denied") &&
			textsHave(tt, "No folder loaded") && !textsHave(tt, "Loading…")
	})
	assertDialogControls(t, tt, panel, 390, 600, 32,
		"Cancel", "Select Folder", "Go to home folder")
	click(t, tt, "Go to home folder")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == winPath && a.dirReady.Peek() &&
			a.dirErr.Peek() == "" && textsHave(tt, "Directory: work") &&
			!textsHave(tt, "Loading…")
	})
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.newSessDlg.Peek() && a.cwdIn.Peek() == winPath
	})
}

func TestDirectoryBrowserRetryUsesEditedPath(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.dirs["/home/beta"] = protocol.FSDirsResponse{Path: "/home/beta", Parent: "/home",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "beta-proj", Path: "/home/beta/beta-proj"}}}
	m.dirErrs["/home/missing"] = errors.New("no such directory")
	m.mu.Unlock()
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirReady.Peek() && a.dirPath.Peek() == "/home" })
	typeInto(t, tt, "Folder path", "/home/missing")
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.dirErr.Peek(), "no such directory") &&
			textsHave(tt, "No folder loaded") && !textsHave(tt, "Loading…")
	})
	typeInto(t, tt, "Folder path", "/home/beta")
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "/home/beta" && a.dirReady.Peek() &&
			a.dirErr.Peek() == "" && textsHave(tt, "Directory: beta-proj")
	})
	assertLastDirCall(t, m, "/home/beta")
}

func TestDirectoryBrowserLoadingEmptyStateReactive(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.dirs[""] = protocol.FSDirsResponse{Path: "/home",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}
	gate := make(chan struct{})
	m.dirGates[""] = gate
	m.mu.Unlock()
	a.SetAsync(true)
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirLoading.Peek() && textsHave(tt, "Loading folders…")
	})
	close(gate)
	waitUI(t, tt, func() bool {
		return !a.dirLoading.Peek() && a.dirReady.Peek() &&
			textsHave(tt, "No subdirectories here.") && !textsHave(tt, "Loading folders…")
	})
}

func TestDirectoryBrowserFilterNoMatchReactive(t *testing.T) {
	_, _, _, tt := seedWorkspaceApp(t)
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Directory: alpha") && textsHave(tt, "Directory: beta")
	})
	typeInto(t, tt, "Filter folders", "zzz")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "No folders match this filter.") && !textsHave(tt, "Directory: alpha")
	})
}

func TestDirectoryBrowserSelectRequiresLoadedPath(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.dirs["/home/beta"] = protocol.FSDirsResponse{Path: "/home/beta", Parent: "/home",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}
	m.mu.Unlock()
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirReady.Peek() && a.dirPath.Peek() == "/home" })
	typeInto(t, tt, "Folder path", "/home/beta")
	waitUI(t, tt, func() bool { return a.dirEntry.Peek() == "/home/beta" })
	a.dirSelect()
	if !a.dirOpen.Peek() || len(store.Workspaces()) != 2 {
		t.Fatalf("typed path committed without Go: open=%v workspaces=%d", a.dirOpen.Peek(), len(store.Workspaces()))
	}
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool {
		return a.dirReady.Peek() && a.dirPath.Peek() == "/home/beta" &&
			a.dirEntry.Peek() == "/home/beta"
	})
	click(t, tt, "Select Folder")
	waitUI(t, tt, func() bool { return !a.dirOpen.Peek() })
	ws := store.Workspaces()
	if len(ws) != 3 || ws[len(ws)-1].Path != "/home/beta" {
		t.Fatalf("selected workspaces = %+v, want final /home/beta", ws)
	}
}

func TestDirectoryBrowserLateLoadDoesNotOverwriteTyping(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	gate := make(chan struct{})
	m.mu.Lock()
	m.dirGates["/home/alpha"] = gate
	m.dirs["/home/beta"] = protocol.FSDirsResponse{Path: "/home/beta", Parent: "/home",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}}}
	m.mu.Unlock()
	a.SetAsync(true)
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirReady.Peek() && a.dirPath.Peek() == "/home" })
	click(t, tt, "Directory: alpha")
	waitUI(t, tt, func() bool { return a.dirLoading.Peek() && a.dirPath.Peek() == "" })
	typeInto(t, tt, "Folder path", "/home/beta")
	waitUI(t, tt, func() bool { return a.dirEntry.Peek() == "/home/beta" })
	close(gate)
	waitUI(t, tt, func() bool {
		return !a.dirLoading.Peek() && a.dirReady.Peek() && a.dirPath.Peek() == "/home/alpha"
	})
	if a.dirEntry.Peek() != "/home/beta" {
		t.Fatalf("late load overwrote typing: entry=%q", a.dirEntry.Peek())
	}
	a.dirSelect()
	if !a.dirOpen.Peek() || len(store.Workspaces()) != 2 {
		t.Fatalf("stale loaded path committed: open=%v workspaces=%d",
			a.dirOpen.Peek(), len(store.Workspaces()))
	}
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool {
		return a.dirReady.Peek() && a.dirPath.Peek() == "/home/beta" &&
			a.dirEntry.Peek() == "/home/beta"
	})
	click(t, tt, "Select Folder")
	waitUI(t, tt, func() bool { return !a.dirOpen.Peek() })
	ws := store.Workspaces()
	if len(ws) != 3 || ws[len(ws)-1].Path != "/home/beta" {
		t.Fatalf("selected workspaces = %+v, want final /home/beta", ws)
	}
}

func scrollNewSessionToLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for range 120 {
		content, ok := tt.Find("New session fields")
		if !ok {
			t.Fatalf("new session scroll viewport missing: %v", tt.Texts())
		}
		el, found := tt.Find(label)
		if found && el.H > 0 && el.Y >= content.Y-0.5 && el.Y+el.H <= content.Y+content.H+0.5 {
			return
		}
		dy := float32(24)
		if found && el.Y < content.Y {
			dy = -24
		}
		tt.Scroll(ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2}, 0, dy)
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into the new session viewport", label)
}

func TestNewSessionShortViewportBackendErrorAndRetry(t *testing.T) {
	a, m, tt := seedStyledPhoneNewSessionApp(t, 600)
	longMsg := "agy start failed: " + strings.Repeat("ConPTY shell handshake did not complete; ", 12)
	m.mu.Lock()
	m.createErr = errors.New(longMsg)
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory",
		"/home/pixel/code/Amate-internal-ui-feature-demo-long-directory-name")
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	scrollNewSessionToLabel(t, tt, "Worktree branch")
	typeInto(t, tt, "Worktree branch", "feat/retry-short")
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.newSessErr.Peek(), "ConPTY shell handshake") &&
			!a.newSessBusy.Peek()
	})
	panel := assertDialogGutters(t, tt, "New session", 390, 600)
	assertDialogControls(t, tt, panel, 390, 600, 32, "Cancel", "Create session")
	details := findRect(t, tt, "New session error details")
	if !insideWindow(details, 390, 600) || details.Y+details.H > panel.Y+panel.H+0.5 {
		t.Fatalf("long error details out of dialog: panel=%+v details=%+v", panel, details)
	}
	before := findRect(t, tt, "New session error")
	if before.Y+before.H > details.Y+details.H+0.5 {
		tt.Scroll(ui.Point{X: details.X + details.W/2, Y: details.Y + details.H/2}, 0, 48)
		tt.Frame()
		if after := findRect(t, tt, "New session error"); after.Y >= before.Y {
			t.Fatalf("long error details did not scroll: before=%+v after=%+v", before, after)
		}
	}
	scrollNewSessionToLabel(t, tt, "Worktree branch")
	assertDialogControls(t, tt, panel, 390, 600, 32, "Cancel", "Create session")
	m.mu.Lock()
	m.createErr = nil
	m.mu.Unlock()
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return !a.newSessDlg.Peek() && len(a.sessions.Peek()) == 2 && a.activeID.Peek() != ""
	})
	m.mu.Lock()
	requests := len(m.createReqs)
	m.mu.Unlock()
	if requests != 2 {
		t.Fatalf("create requests = %d, want 2 (failed attempt then retry)", requests)
	}
}

func TestWorktreeRemovalCompletesAfterNavigation(t *testing.T) {
	t.Run("success", func(t *testing.T) { checkWorktreeRemovalNavigation(t, false) })
	t.Run("failure", func(t *testing.T) { checkWorktreeRemovalNavigation(t, true) })
}

func checkWorktreeRemovalNavigation(t *testing.T, fail bool) {
	wt := "/repo/.amate-worktrees/feat-x"
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{ID: "s-wt", Name: "Worktree task",
			Agent: protocol.AgentPi, Cwd: wt, WorktreePath: wt,
			Branch: "feat/x", Status: protocol.StatusStopped}}
		mb.gitStatus = protocol.GitStatus{IsRepo: true, Cwd: wt}
		mb.removeWorktreeGate = make(chan struct{})
		mb.removeWorktreeEntered = make(chan struct{}, 1)
		if fail {
			mb.removeWorktreeErr = errors.New("worktree dirty")
		}
	})
	a.SetAsync(true)
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open conversation: Worktree task") })
	click(t, tt, "Open conversation: Worktree task")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-wt" })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { return textsHave(tt, "Remove worktree") })
	click(t, tt, "Remove worktree")
	waitUI(t, tt, func() bool {
		tv := a.views["s-wt"]
		return tv != nil && tv.WorktreePreview.Peek() != nil &&
			textsHave(tt, "Confirm removal")
	})
	click(t, tt, "Confirm removal")
	waitUI(t, tt, func() bool {
		select {
		case <-m.removeWorktreeEntered:
			return true
		default:
			return false
		}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	tv := a.views["s-wt"]
	if tv == nil || !tv.WorktreeBusy.Peek() {
		t.Fatalf("worktree removal not pending while navigating: %+v", tv)
	}
	close(m.removeWorktreeGate)
	waitUI(t, tt, func() bool { return !tv.WorktreeBusy.Peek() })
	if a.activeID.Peek() != "s-1" {
		t.Fatalf("navigation changed active session: %q", a.activeID.Peek())
	}
	if fail {
		if tv.WorktreeErr.Peek() != "Could not remove worktree: worktree dirty" ||
			tv.WorktreeConfirm.Peek() || tv.Thread.Info.WorktreePath != wt {
			t.Fatalf("inactive failure state wrong: err=%q confirm=%v info=%+v",
				tv.WorktreeErr.Peek(), tv.WorktreeConfirm.Peek(), tv.Thread.Info)
		}
		return
	}
	if tv.WorktreeErr.Peek() != "" || tv.Thread.Info.Cwd != "/repo" ||
		tv.Thread.Info.WorktreePath != "" {
		t.Fatalf("inactive success state wrong: err=%q info=%+v",
			tv.WorktreeErr.Peek(), tv.Thread.Info)
	}
}
