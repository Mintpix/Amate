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

// Browse… from New session returns to the dialog on Escape and keeps
// the typed cwd bytes intact.
func TestDirBrowserEscapeReturnsAndPreservesCWD(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.dirs["/keep/me"] = protocol.FSDirsResponse{
		Path: "/keep/me", Parent: "/keep",
		Entries: []protocol.DirEntry{{Name: "alpha", Path: "/keep/me/alpha"}},
	}
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", "/keep/me ")
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && !a.newSessDlg.Peek() && textsHave(tt, "Directory: alpha")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.newSessDlg.Peek() && a.cwdIn.Peek() == "/keep/me "
	})
}

// A failed listing clears the current path and cannot be selected.
func TestDirBrowserFailureDisablesSelect(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	m.dirs[""] = protocol.FSDirsResponse{
		Path: "/home", Parent: "",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "bad", Path: "/bad"}, {Name: "alpha", Path: "/home/alpha"}},
	}
	m.dirErrs["/bad"] = errors.New("denied")
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirReady.Peek() && textsHave(tt, "Directory: bad") })
	click(t, tt, "Directory: bad")
	waitUI(t, tt, func() bool {
		return !a.dirReady.Peek() && !a.dirLoading.Peek() && a.dirErr.Peek() != "" &&
			a.dirPath.Peek() == "" && len(a.dirEntries.Peek()) == 0
	})
	a.dirSelect()
	if len(store.Workspaces()) != 2 {
		t.Fatalf("failed listing added workspace: %+v", store.Workspaces())
	}
}

// A late reply after closing the picker is discarded; closing also
// invalidates the in-flight request so Select cannot commit it.
func TestDirBrowserLateReplyDiscarded(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	gate := make(chan struct{})
	m.dirGates[""] = gate
	a.SetAsync(true)
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && a.dirLoading.Peek() })
	done := a.dirLastDone
	a.dirSelect()
	if len(store.Workspaces()) != 2 {
		t.Fatalf("select during load added workspace: %+v", store.Workspaces())
	}
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.dirOpen.Peek() })
	close(gate)
	<-done
	tt.Frame()
	if a.dirReady.Peek() || a.dirPath.Peek() != "" || len(a.dirEntries.Peek()) != 0 {
		t.Fatalf("late reply leaked into picker: ready=%v path=%q entries=%v",
			a.dirReady.Peek(), a.dirPath.Peek(), a.dirEntries.Peek())
	}
	if len(store.Workspaces()) != 2 {
		t.Fatalf("late reply committed workspace: %+v", store.Workspaces())
	}
}

// Switching hosts closes the picker, clears the old host's cwd and
// hides workspaces belonging to the previous host.
func TestHostSwitchResetsPickerAndWorkspaces(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	a.cwdIn.Set("/old-host")
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && a.dirReady.Peek() })
	m2 := newMock()
	m2.sessions = []protocol.SessionInfo{{ID: "n-1", Name: "Other repo",
		Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
	req := connectReq{intent: intentTransient, url: "http://other.example:8888"}
	a.lastReq = req
	a.hostKey.Set(a.hostKeyForReq(req))
	a.beginWith(m2, req)
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" && len(a.sessions.Peek()) == 1 &&
			!a.dirOpen.Peek() && !a.dirReady.Peek() && a.cwdIn.Peek() == ""
	})
	if len(a.dirEntries.Peek()) != 0 || a.dirPath.Peek() != "" {
		t.Fatalf("picker state survived host switch: %q %v", a.dirPath.Peek(), a.dirEntries.Peek())
	}
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Workspace: amate") && textsHave(tt, "Session: Other repo")
	})
}

// The + on a workspace group prefills cwd and Create sends it verbatim;
// closing a non-active row deletes only that session and keeps focus.
func TestWorkspaceNewSessionCwdAndCloseInactive(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "New session in amate") })
	hover(t, tt, "Workspace: amate")
	click(t, tt, "New session in amate")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/repo" })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return a.activeID.Peek() != "" && len(a.sessions.Peek()) == 4 })
	m.mu.Lock()
	reqs := append([]protocol.CreateSessionRequest(nil), m.createReqs...)
	m.mu.Unlock()
	if len(reqs) == 0 || reqs[len(reqs)-1].Cwd != "/repo" {
		t.Fatalf("CreateSession reqs = %+v, want cwd /repo", reqs)
	}
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Stop agent: Repo two")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() })
	click(t, tt, "Stop agent")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Session: Repo two") &&
			textsHave(tt, "Archive conversation: Repo two") &&
			len(a.sessions.Peek()) == 4 && a.sessionReadOnly("s-3")
	})
	m.mu.Lock()
	deleted := append([]string(nil), m.deleted...)
	m.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "s-3" {
		t.Fatalf("deleted = %v, want [s-3]", deleted)
	}
	if a.activeID.Peek() != "s-1" {
		t.Fatalf("closing inactive row changed activeID to %q", a.activeID.Peek())
	}
}

func rectInside(t *testing.T, tt *ui.Tester, label string, w, h float32) {
	t.Helper()
	r := findRect(t, tt, label)
	if r.W <= 0 || r.H <= 0 || !insideWindow(r, w, h) {
		t.Fatalf("%q rect %v is not a visible in-window control (%v×%v)", label, r, w, h)
	}
}

// Phone and 720 DIP modals/settings stay inside the window and close
// through their visible controls; opening from the Drawer dismisses it.
func TestNode2NarrowAnd720Geometry(t *testing.T) {
	// Phone 390×844.
	a, _, _, tt := seedWorkspaceAppAt(t, 390, 844)
	// Real touch devices have no hover pointer: row actions must be
	// always visible and clickable in the drawer.
	tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true})
	tt.Frame()
	settlePhone := func() {
		for range 4 {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}
	openPhoneDrawer(t, tt)
	waitUI(t, tt, func() bool { return textsHave(tt, "Stop agent: Repo one") })
	rectInside(t, tt, "Stop agent: Repo one", 390, 844)
	click(t, tt, "Settings")
	settlePhone()
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && !a.drawerOpen.Peek() })
	waitUI(t, tt, func() bool { return textsHave(tt, "Close settings") })
	for _, lab := range []string{"Back to workspace", "Close settings"} {
		rectInside(t, tt, lab, 390, 844)
	}
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool { return textsHave(tt, "Show Needs You section") })
	rectInside(t, tt, "Reset split widths", 390, 844)
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })

	openPhoneDrawer(t, tt)
	openWorkspaceFolderPicker(t, tt)
	settlePhone()
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && !a.drawerOpen.Peek() && textsHave(tt, "Directory: alpha")
	})
	for _, lab := range []string{"Close directory browser", "Cancel", "Select Folder", "Up one folder",
		"Filter folders", "Folder Root", "Folder home", "Quick location Home"} {
		rectInside(t, tt, lab, 390, 844)
	}
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.dirOpen.Peek() })

	openPhoneDrawer(t, tt)
	click(t, tt, "New session")
	settlePhone()
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && !a.drawerOpen.Peek() })
	for _, lab := range []string{"Close New session dialog", "Cancel", "Create session", "Browse working directory",
		"Working directory"} {
		rectInside(t, tt, lab, 390, 844)
	}
	click(t, tt, "Close New session dialog")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })

	// 720 DIP wide layout.
	a2, _, _, tt2 := seedWorkspaceAppAt(t, 720, 800)
	click(t, tt2, "Settings")
	waitUI(t, tt2, func() bool { return a2.settingsOpen.Peek() && textsHave(tt2, "Close settings") })
	rectInside(t, tt2, "Close settings", 720, 800)
	click(t, tt2, "Close settings")
	waitUI(t, tt2, func() bool { return !a2.settingsOpen.Peek() })
	openWorkspaceFolderPicker(t, tt2)
	waitUI(t, tt2, func() bool { return a2.dirOpen.Peek() && textsHave(tt2, "Directory: alpha") })
	for _, lab := range []string{"Close directory browser", "Cancel", "Select Folder", "Up one folder",
		"Filter folders", "Folder Root", "Folder home", "Quick location Home"} {
		rectInside(t, tt2, lab, 720, 800)
	}
	click(t, tt2, "Cancel")
	waitUI(t, tt2, func() bool { return !a2.dirOpen.Peek() })
	assertNewSessionGeometry(t, a2, tt2, 720, 800)

	// Desktop 1280×720.
	a3, _, _, tt3 := seedWorkspaceAppAt(t, 1280, 720)
	openWorkspaceFolderPicker(t, tt3)
	waitUI(t, tt3, func() bool { return a3.dirOpen.Peek() && textsHave(tt3, "Directory: alpha") })
	for _, lab := range []string{"Close directory browser", "Cancel", "Select Folder", "Up one folder",
		"Filter folders", "Folder Root", "Folder home", "Quick location Home"} {
		rectInside(t, tt3, lab, 1280, 720)
	}
	click(t, tt3, "Quick location Home")
	waitUI(t, tt3, func() bool { return a3.dirReady.Peek() && textsHave(tt3, "Directory: alpha") })
	click(t, tt3, "Cancel")
	waitUI(t, tt3, func() bool { return !a3.dirOpen.Peek() })
	assertNewSessionGeometry(t, a3, tt3, 1280, 720)
}

// assertNewSessionGeometry checks the 720/1280 New session dialog's
// cwd input and Browse button are real, visible, in-window controls;
// Browse round-trips through the picker without losing typed cwd.
func assertNewSessionGeometry(t *testing.T, a *App, tt *ui.Tester, w, h float32) {
	t.Helper()
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && textsHave(tt, "Working directory") })
	for _, lab := range []string{"Working directory", "Browse working directory",
		"Close New session dialog", "Cancel", "Create session"} {
		rectInside(t, tt, lab, w, h)
	}
	typeInto(t, tt, "Working directory", "/tmp/check ")
	if a.cwdIn.Peek() != "/tmp/check " {
		t.Fatalf("typed cwd = %q", a.cwdIn.Peek())
	}
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && !a.newSessDlg.Peek() })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && !a.dirOpen.Peek() })
	if a.cwdIn.Peek() != "/tmp/check " {
		t.Fatalf("Browse round-trip lost cwd: %q", a.cwdIn.Peek())
	}
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
}

// Streaming text deltas must not bump the sidebar's data version; a
// status change does.
func TestSessionTextDeltaDoesNotBumpSidebarVersion(t *testing.T) {
	a, _, _, _ := seedWorkspaceApp(t)
	th := a.threads["s-1"]
	a.threadView("s-1")
	sv := a.sessionsVer.Peek()
	th.ApplyEvent(protocol.Event{Seq: 1, SessionID: "s-1", Type: protocol.EventTextDelta, Text: "chunk"})
	a.syncThreadByID("s-1")
	if a.sessionsVer.Peek() != sv {
		t.Fatalf("text delta bumped sessionsVer %d→%d", sv, a.sessionsVer.Peek())
	}
	th.Info.Status = protocol.StatusDone
	a.syncThreadByID("s-1")
	if a.sessionsVer.Peek() == sv {
		t.Fatal("status change did not bump sessionsVer")
	}
}

// Saved-host edits, deleted/ reused IDs and empty hosts never inherit
// another host's workspace groups; Local stays "local" across port
// changes.
func TestHostIdentitySavedEditReuseAndEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	h1, _ := store.UpsertHost(config.HostConfig{Name: "box-a", URL: "http://a.example:7777"})
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: endpointIdentity(h1.URL), Path: "/repo", Name: "box-a repo"})
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: "local", Path: "/repo", Name: "local repo"})
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "r-1", Name: "Repo job", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle}}
	a := NewApp()
	a.SetConfigStore(store)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	reqA := connectReq{intent: intentHost, hostID: h1.ID, url: h1.URL}
	a.lastReq = reqA
	a.beginWith(m, reqA)
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: box-a repo") })

	// Same host ID edited to a new URL: old workspace disappears.
	reqEdited := connectReq{intent: intentHost, hostID: h1.ID, url: "http://b.example:8888"}
	a.lastReq = reqEdited
	a.beginWith(newMock(), reqEdited)
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Workspace: box-a repo") && textsHave(tt, "No workspace folders yet")
	})

	// Delete and reuse the same host ID for a third URL: still isolated.
	_, _ = store.DeleteHost(h1.ID)
	h2, _ := store.UpsertHost(config.HostConfig{ID: h1.ID, Name: "box-c", URL: "http://c.example:9999"})
	if h2.ID != h1.ID {
		t.Fatalf("reused host id = %q, want %q", h2.ID, h1.ID)
	}
	reqC := connectReq{intent: intentHost, hostID: h2.ID, url: h2.URL}
	a.lastReq = reqC
	a.beginWith(newMock(), reqC)
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Workspace: box-a repo") && textsHave(tt, "No workspace folders yet")
	})

	// Local with changing random ports keeps the same local workspace.
	a.SetLocalEndpoint("http://127.0.0.1:41001", "tok1")
	mLocal := newMock()
	mLocal.sessions = []protocol.SessionInfo{{ID: "l-1", Name: "Local job", Agent: protocol.AgentPi,
		Cwd: "/repo", Status: protocol.StatusIdle}}
	reqL1 := connectReq{intent: intentLocal, name: localHostName, url: a.localURL, token: "tok1"}
	a.lastReq = reqL1
	a.beginWith(mLocal, reqL1)
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: local repo") })
	a.SetLocalEndpoint("http://127.0.0.1:42002", "tok2")
	reqL2 := connectReq{intent: intentLocal, name: localHostName, url: a.localURL, token: "tok2"}
	a.lastReq = reqL2
	a.beginWith(newMock(), reqL2)
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Workspace: local repo") && !textsHave(tt, "Workspace: box-a repo")
	})
}

// A failed Health never publishes the target host key, so an offline
// or unconfigured window cannot show the target host's workspace groups.
func TestHostKeyClearsOnHealthFailure(t *testing.T) {
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	target := "http://down.example:7777"
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: endpointIdentity(target), Path: "/repo", Name: "down repo"})
	m := newMock()
	m.healthErr = errors.New("refused")
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint(target, "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.connState.Peek() != "connecting" && !a.online.Peek() })
	if got := a.hostKey.Peek(); got != "" {
		t.Fatalf("failed Health published host key %q", got)
	}
	if ws := a.workspaceList(); len(ws) != 0 {
		t.Fatalf("failed Health exposed target workspaces: %+v", ws)
	}
	if textsHave(tt, "Workspace: down repo") {
		t.Fatal("target workspace rendered while unconnected")
	}
}

// Endpoint identity is stable for Local across random-port restarts,
// follows URL changes even when a host ID is reused/edited, and never
// embeds credentials or falls back to Local without a Local dial.
func TestCurrentHostKeyStable(t *testing.T) {
	a := NewApp()
	if got := a.currentHostKey(); got != "" {
		t.Fatalf("unconnected host key = %q, want empty", got)
	}
	a.SetLocalEndpoint("http://127.0.0.1:51234", "secret-token")
	reqLocal := connectReq{intent: intentLocal, url: "http://127.0.0.1:51234", token: "secret-token"}
	if got := a.hostKeyForReq(reqLocal); got != "local" {
		t.Fatalf("local host key = %q, want local", got)
	}
	a.SetLocalEndpoint("http://127.0.0.1:61234", "new-token")
	reqLocal2 := connectReq{intent: intentLocal, url: "http://127.0.0.1:61234", token: "new-token"}
	if got := a.hostKeyForReq(reqLocal2); got != "local" {
		t.Fatalf("restarted local host key = %q, want local", got)
	}
	reqA := connectReq{intent: intentHost, hostID: "h7", url: "http://box:7777", token: "tok"}
	reqB := connectReq{intent: intentHost, hostID: "h7", url: "http://other:8888", token: "tok"}
	ka, kb := a.hostKeyForReq(reqA), a.hostKeyForReq(reqB)
	if ka != "endpoint:http://box:7777" || kb != "endpoint:http://other:8888" || ka == kb {
		t.Fatalf("endpoint keys = %q / %q", ka, kb)
	}
	if strings.Contains(ka, "tok") || strings.Contains(kb, "tok") {
		t.Fatal("host key leaked credential")
	}
	// Same ID reused after deletion/new target still gets a fresh key.
	reqReused := connectReq{intent: intentHost, hostID: "h7", url: "https://replacement:443", token: "x"}
	if k := a.hostKeyForReq(reqReused); k == ka || k == kb {
		t.Fatalf("reused host id inherited key %q", k)
	}
}

func TestEscapeClosesSettingsAndConversationFind(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	a.openChatFind("s-1")
	tt.Frame()
	if !a.threadView("s-1").FindOpen.Peek() {
		t.Fatal("find did not open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.threadView("s-1").FindOpen.Peek() })

	a.openSettings(0)
	tt.Frame()
	if !a.settingsOpen.Peek() {
		t.Fatal("settings did not open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
}

func TestSessionSwitchClosesConversationFind(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	a.openChatFind("s-1")
	waitUI(t, tt, func() bool { return a.threadView("s-1").FindOpen.Peek() })
	selectSession(t, tt, a, "s-2")
	tt.Frame()
	if a.threadView("s-1").FindOpen.Peek() {
		t.Fatal("find stayed open after leaving the session")
	}
}
