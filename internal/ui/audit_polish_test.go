package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func TestNewSessionWorktreeRequestAndLastCwd(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 1280, 800)
	openNewSessionAt(t, tt, false)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	focus(t, tt, "Working directory")
	tt.Type("/repo")
	focus(t, tt, "Session name")
	tt.Type("Parallel fix")
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return createCount(m) == 0 &&
			textsHave(tt, "Enter a branch name for the new git worktree")
	})
	focus(t, tt, "Worktree branch")
	tt.Type("feat/x")
	focus(t, tt, "Worktree base ref")
	tt.Type("origin/main")
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return createCount(m) == 1 && a.activeID.Peek() == "s-2"
	})
	reqs := createRequests(m)
	req := reqs[0]
	if req.Name != "Parallel fix" || req.Cwd != "/repo" ||
		req.WorktreeBranch != "feat/x" || req.BaseRef != "origin/main" {
		t.Fatalf("create request = %+v", req)
	}
	waitUI(t, tt, func() bool {
		return a.cfg().LastCwd("endpoint:http://127.0.0.1:7777") == "/repo"
	})
}

func TestHistoryReadOnlyHidesLiveActions(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{ID: "h-1", Name: "Old bug",
			Agent: protocol.AgentAgy, Cwd: "/repo", Status: protocol.StatusStopped}}
		mb.events["h-1"] = []protocol.Event{
			{Seq: 1, SessionID: "h-1", Type: protocol.EventUserMessage, Text: "old question"},
			{Seq: 2, SessionID: "h-1", Type: protocol.EventTurnError, Detail: "old crash"},
		}
	})
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Old bug") })
	click(t, tt, "Open conversation: Old bug")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-1" && textsHave(tt, "old crash") &&
			textsHave(tt, "Read-only history")
	})
	for _, label := range []string{"Terminal", "PTY", "Retry", "Open Terminal"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("read-only history still shows %q", label)
		}
	}
}

func TestLiveSessionStoppedForcesReadOnlyChat(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Live agy",
			Agent: protocol.AgentAgy, Cwd: "/repo", Status: protocol.StatusIdle}}
	})
	click(t, tt, "Session: Live agy")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	a.SetTerminalMode("s-1", 1)
	waitUI(t, tt, func() bool {
		return a.terminalWorkspace("s-1").Mode.Peek() == 1 && textsHave(tt, "agy PTY")
	})
	m.mu.Lock()
	m.sessions[0].Status = protocol.StatusStopped
	m.mu.Unlock()
	a.refreshSessions(a.connGen, a.backend)
	waitUI(t, tt, func() bool {
		return a.activeReadOnly() && textsHave(tt, "Read-only history")
	})
	if textsHave(tt, "agy PTY") {
		t.Fatal("stopped session stayed in terminal view behind read-only chat")
	}
	if _, ok := tt.Find("Terminal"); ok {
		t.Fatal("stopped session kept the Chat/Terminal mode switch")
	}
}

func TestHistoryOpenLiveItemStaysWritable(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	a.openHistorySession(protocol.SessionInfo{
		ID: "s-live-new", Name: "Fresh live", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle,
	})
	tt.Frame()
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-live-new" })
	if a.activeReadOnly() || textsHave(tt, "Read-only history") {
		t.Fatal("live session opened from history became read-only")
	}
}

func TestHistoryErrorHidesEmptyState(t *testing.T) {
	a := NewApp()
	a.SetAsync(true)
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	a.openHistory()
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Connect to a daemon to see past conversations")
	})
	if textsHave(tt, "No past conversations yet") {
		t.Fatal("error state also showed the empty-state copy")
	}
}

func TestNotificationClickColdStartOpensSession(t *testing.T) {
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-2", Name: "Background task",
		Agent: protocol.AgentAgy, Cwd: "/work", Status: protocol.StatusIdle}}
	a := NewApp()
	a.SetAsync(true)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	a.OpenNotificationID(notificationID("endpoint:http://127.0.0.1:7777", "s-2"))
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-2" && textsHave(tt, "Background task")
	})
}

func TestNotificationClickOpensStoppedHistory(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{ID: "h-old", Name: "Old incident",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
		mb.events["h-old"] = []protocol.Event{
			{Seq: 1, SessionID: "h-old", Type: protocol.EventTextDone, Text: "stored answer"},
		}
	})
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	a.OpenFromNotification("h-old")
	waitUI(t, tt, func() bool {
		return !a.settingsOpen.Peek() && a.activeID.Peek() == "h-old" &&
			textsHave(tt, "stored answer") && textsHave(tt, "Read-only history")
	})
	a.OpenFromNotification("missing-id")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Conversation not found: it may have been removed.") &&
			a.activeID.Peek() == "h-old"
	})
	m.mu.Lock()
	deleted := append([]string(nil), m.deleted...)
	m.mu.Unlock()
	if len(deleted) != 0 {
		t.Fatalf("notification history open issued DELETE: %v", deleted)
	}
}

func TestPaletteSettingsExitAndShortcutScoping(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	click(t, tt, "Settings")
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && a.settingsTab.Peek() == 1 })
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if !a.settingsOpen.Peek() || a.settingsTab.Peek() != 1 {
		t.Fatalf("Cmd+, reset settings state: open=%v tab=%d",
			a.settingsOpen.Peek(), a.settingsTab.Peek())
	}
	beforePane := a.inspector.Peek()
	tt.Key(ui.Cmd, ui.KeyI)
	tt.Frame()
	if a.inspector.Peek() != beforePane {
		t.Fatalf("Cmd+I changed inspector behind Settings: %v -> %v",
			beforePane, a.inspector.Peek())
	}
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	focus(t, tt, "Search commands and settings")
	tt.Type("past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, "Browse and reopen stored sessions") })
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return !a.settingsOpen.Peek() && !a.paletteOpen.Peek() && a.historyOpen.Peek()
	})
}

func TestUpdateReadyPreservesPendingUntilRelaunch(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	fake := &fakeUpdater{info: &UpdateInfo{Version: "9.9.9", CanInstall: true}}
	a.SetUpdater(fake)
	tt.Frame()
	click(t, tt, "Settings")
	click(t, tt, "About")
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool { return a.updateState.Peek() == "available" })
	scrollSettingsToLabel(t, tt, "Download & install")
	click(t, tt, "Download & install")
	waitUI(t, tt, func() bool { return a.updateState.Peek() == "ready" })
	a.checkForUpdates(true)
	tt.Frame()
	fake.mu.Lock()
	calls := fake.checkCalls
	fake.mu.Unlock()
	if calls != 1 || a.updateState.Peek() != "ready" || a.updateInfo.Peek() == nil {
		t.Fatalf("ready check = %d calls, state %q, info %v",
			calls, a.updateState.Peek(), a.updateInfo.Peek())
	}
	if !textsHave(tt, "Restart to update") || !textsHave(tt, "Restart to apply") {
		t.Fatal("ready update lost its restart actions")
	}
}

func TestUpdateNotesPreviewStaysValidUTF8(t *testing.T) {
	notes := strings.Repeat("a", 599) + "界界"
	got := updateNotesPreview(notes)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("preview is not valid truncated UTF-8: %q", got)
	}
	if got != strings.Repeat("a", 599)+"…" {
		t.Fatalf("preview came from the wrong boundary: %d bytes", len(got))
	}
}

func TestSkillRefreshCannotSupersedeInstall(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.skillStatus = protocol.SkillStatus{Status: "missing", Path: "/home/user/.agents/skills/amate/SKILL.md"}
		mb.installGate = make(chan struct{})
		mb.installEntered = make(chan struct{}, 1)
	})
	a.SetAsync(true)
	waitUI(t, tt, func() bool { return a.skillInfo.Peek().Status == "missing" })
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	waitUI(t, tt, func() bool { return !a.skillBusy.Peek() })
	scrollSettingsToLabel(t, tt, "Install skill")
	click(t, tt, "Install skill")
	select {
	case <-m.installEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("install did not start")
	}
	m.mu.Lock()
	before := m.skillStatusCalls
	m.mu.Unlock()
	a.refreshSkillStatus(a.connGen, a.backend)
	a.refreshSkillStatus(a.connGen, a.backend)
	tt.Frame()
	m.mu.Lock()
	after := m.skillStatusCalls
	m.mu.Unlock()
	if after != before {
		t.Fatalf("refresh during install called SkillStatus: %d -> %d", before, after)
	}
	close(m.installGate)
	waitUI(t, tt, func() bool {
		return a.skillInfo.Peek().Status == "installed" && textsHave(tt, "Installed")
	})
}

func TestNotificationIDsCarryHostAndSession(t *testing.T) {
	host := endpointIdentity("http://127.0.0.1:7777")
	id := notificationID(host, "s.with.dot")
	gotHost, sid, ok := parseNotificationID(id)
	if !ok || gotHost != host || sid != "s.with.dot" {
		t.Fatalf("parse = %q %q %v", gotHost, sid, ok)
	}
	legacyHost, legacySID, ok := parseNotificationID("amate-session:s-legacy")
	if !ok || legacyHost != "" || legacySID != "s-legacy" {
		t.Fatalf("legacy parse = %q %q %v", legacyHost, legacySID, ok)
	}
	for _, bad := range []string{"amate-session:bad!.c2Q", "amate-session:.", "amate-session:abc.", "amate-session:.c2Q"} {
		if _, _, ok := parseNotificationID(bad); ok {
			t.Fatalf("malformed scoped id %q accepted", bad)
		}
	}
}

func TestNotificationRejectsOtherHostTarget(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.history = []protocol.SessionInfo{{ID: "h-shared", Name: "Shared id task",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
	})
	before := a.activeID.Peek()
	a.OpenNotificationID(notificationID(endpointIdentity("http://other:7777"), "h-shared"))
	waitUI(t, tt, func() bool {
		return textsHave(tt, "This conversation belongs to another host. Switch to that host to open it.")
	})
	if a.activeID.Peek() != before || a.pendingOpenSession != "" {
		t.Fatalf("other-host click opened active=%q pending=%q",
			a.activeID.Peek(), a.pendingOpenSession)
	}
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	a.OpenNotificationID(notificationID("endpoint:http://other:7777", "h-shared"))
	tt.Frame()
	if !a.settingsOpen.Peek() {
		t.Fatal("other-host click dismissed settings")
	}
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
	a.OpenNotificationID(notificationID(endpointIdentity("http://127.0.0.1:7777"), "h-shared"))
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "h-shared" && !textsHave(tt, "This conversation belongs to another host. Switch to that host to open it.")
	})
}

func TestNotificationColdStartIgnoresOtherHostTarget(t *testing.T) {
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-2", Name: "Background task",
		Agent: protocol.AgentAgy, Cwd: "/work", Status: protocol.StatusIdle}}
	a := NewApp()
	a.SetAsync(true)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	a.OpenNotificationID(notificationID(endpointIdentity("http://other:7777"), "s-2"))
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
	tt.Frame()
	if a.activeID.Peek() == "s-2" || a.pendingOpenSession != "" {
		t.Fatalf("cold other-host click opened active=%q pending=%q",
			a.activeID.Peek(), a.pendingOpenSession)
	}
}

func TestNotificationLookupDroppedAfterNavigation(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.lookupOnly = []protocol.SessionInfo{{ID: "h-gate", Name: "Gated",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
		mb.historyGate = make(chan struct{})
		mb.historyEntered = make(chan struct{}, 1)
	})
	a.SetAsync(true)
	before := a.activeID.Peek()
	a.OpenFromNotification("h-gate")
	tt.Frame()
	select {
	case <-m.historyEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("history lookup did not start")
	}
	a.openSettings(0)
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	close(m.historyGate)
	select {
	case <-a.notifyLookupQueued:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not queue notification callback")
	}
	tt.Frame()
	if a.activeID.Peek() != before || a.threads["h-gate"] != nil {
		t.Fatalf("stale notification lookup changed active=%q", a.activeID.Peek())
	}
}

func TestPendingNotificationIgnoredWhileModalOpen(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.lookupOnly = []protocol.SessionInfo{{ID: "h-pending", Name: "Pending",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
	})
	a.pendingOpenSession = "h-pending"
	a.pendingOpenHost = a.notificationHostKey()
	a.connectDlg.Set(true)
	tt.Frame()
	a.consumePendingOpenSession()
	tt.Frame()
	if a.activeID.Peek() == "h-pending" || a.threads["h-pending"] != nil ||
		a.pendingOpenSession != "" {
		t.Fatalf("modal-open consume opened active=%q pending=%q",
			a.activeID.Peek(), a.pendingOpenSession)
	}
}

func TestClosingStoppedHistoryClearsRetainedMark(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, nil)
	info := protocol.SessionInfo{ID: "h-close", Name: "Archived",
		Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}
	a.openHistorySession(info)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "h-close" })
	if !a.retainedHistory["h-close"] {
		t.Fatal("stopped history was not retained")
	}
	a.paletteShortcut()
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() && textsHave(tt, "Close history") })
	focus(t, tt, "Search commands and settings")
	tt.Type("close history")
	waitUI(t, tt, func() bool { return textsHave(tt, "Dismiss this read-only conversation from the view") })
	tt.Key(0, ui.KeyEnter)
	waitUI(t, tt, func() bool {
		return !a.paletteOpen.Peek() && !a.retainedHistory["h-close"] && a.activeID.Peek() == ""
	})
	tt.Frame()
	m.mu.Lock()
	deleted := len(m.deleted)
	m.mu.Unlock()
	if deleted != 0 {
		t.Fatalf("Close history issued DELETE: %d", deleted)
	}
}

func TestNotificationLookupDroppedByHostSwitch(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.lookupOnly = []protocol.SessionInfo{{ID: "h-switch", Name: "Switch",
			Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusStopped}}
		mb.historyGate = make(chan struct{})
		mb.historyEntered = make(chan struct{}, 1)
	})
	a.SetAsync(true)
	a.OpenFromNotification("h-switch")
	tt.Frame()
	select {
	case <-m.historyEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("history lookup did not start")
	}
	a.beginWith(m, connectReq{url: "http://127.0.0.1:8888", token: "tok"})
	select {
	case <-a.notifyLookupQueued:
	case <-time.After(2 * time.Second):
		t.Fatal("host switch did not settle notification lookup")
	}
	tt.Frame()
	waitUI(t, tt, func() bool {
		return a.hostKey.Peek() == endpointIdentity("http://127.0.0.1:8888")
	})
	if a.activeID.Peek() == "h-switch" || a.threads["h-switch"] != nil {
		t.Fatalf("host switch left notification session open: %q", a.activeID.Peek())
	}
	close(m.historyGate)
}

func TestUpdateCheckFailureClearsStaleUpdate(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	fake := &fakeUpdater{
		info: &UpdateInfo{Version: "9.9.9", CanInstall: true,
			ReleaseURL: "https://example.test/v9.9.9"},
	}
	a.SetUpdater(fake)
	tt.Frame()
	click(t, tt, "Settings")
	click(t, tt, "About")
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		return a.updateState.Peek() == "available" && textsHave(tt, "Download & install")
	})
	fake.mu.Lock()
	fake.info = nil
	fake.checkErr = errors.New("offline")
	fake.mu.Unlock()
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		return a.updateState.Peek() == "error" &&
			a.updateInfo.Peek() == nil &&
			textsHave(tt, "Could not check for updates: offline") &&
			!textsHave(tt, "Download & install")
	})
}
