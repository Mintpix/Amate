package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// seedWorkspaceApp boots an app with two persisted workspace folders
// and sessions whose Cwd maps into them.
func seedWorkspaceApp(t *testing.T) (*App, *mockBackend, *config.Store, *ui.Tester) {
	t.Helper()
	return seedWorkspaceAppAt(t, 1280, 800)
}

func seedWorkspaceAppAt(t *testing.T, w, h float32) (*App, *mockBackend, *config.Store, *ui.Tester) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	const host = "endpoint:http://127.0.0.1:7777"
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: host, Path: "/repo", Name: "amate"})
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: host, Path: "/docs", Name: "docs"})
	m := newMock()
	m.sessions = []protocol.SessionInfo{
		{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo",
			Status: protocol.StatusIdle, Branch: "main"},
		{ID: "s-2", Name: "Docs one", Agent: protocol.AgentAgy, Cwd: "/docs",
			Status: protocol.StatusNeedsYou, Branch: "docs/fix", NeedsYouReason: "approval"},
		{ID: "s-3", Name: "Repo two", Agent: protocol.AgentPi, Cwd: "/repo",
			Status: protocol.StatusRunning, Branch: "main"},
	}
	m.needsYou = []protocol.NeedsYouItem{{SessionID: "s-2", SessionName: "Docs one",
		Agent: protocol.AgentAgy, Status: protocol.StatusNeedsYou, Reason: "approval"}}
	m.dirs[""] = protocol.FSDirsResponse{
		Path: "/home", Parent: "",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{
			{Name: "alpha", Path: "/home/alpha", IsGit: true},
			{Name: "beta", Path: "/home/beta"},
		},
	}
	m.dirs["/home"] = m.dirs[""]
	m.dirs["/home/alpha"] = protocol.FSDirsResponse{
		Path: "/home/alpha", Parent: "/home",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "repo", Path: "/home/alpha/repo", IsGit: true}},
	}
	m.dirs["/home/alpha/repo"] = protocol.FSDirsResponse{
		Path: "/home/alpha/repo", Parent: "/home/alpha",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}},
	}

	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, w, h)
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.sessions.Peek()) == 3 && a.online.Peek() })
	return a, m, store, tt
}

// Workspace groups show folder + branch + summary, collapse/expand
// persists, and removing a group falls back to the regular session
// list without deleting the session.
func TestWorkspaceGroupsCollapseAndRemove(t *testing.T) {
	a, _, store, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: amate") })
	if !textsHave(tt, "Workspace: docs") {
		t.Fatal("docs workspace group missing")
	}
	if !textsHave(tt, "main · 2 sessions · 1 running") {
		t.Fatalf("workspace summary missing: %v", tt.Texts())
	}

	click(t, tt, "Workspace: amate")
	waitUI(t, tt, func() bool {
		ws := store.Workspaces()
		return len(ws) == 2 && ws[0].Path == "/repo" && ws[0].Collapsed
	})
	if textsHave(tt, "Session: Repo one") {
		t.Fatal("collapsed workspace still shows its sessions")
	}
	click(t, tt, "Workspace: amate")
	waitUI(t, tt, func() bool { return !store.Workspaces()[0].Collapsed })
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })

	hover(t, tt, "Workspace: docs")
	click(t, tt, "Close workspace docs")
	waitUI(t, tt, func() bool {
		ws := store.Workspaces()
		return len(ws) == 1 && ws[0].Path == "/repo"
	})
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Workspace: docs") && textsHave(tt, "Session: Docs one")
	})
	// Session still in the backend list — only the folder group closed.
	if len(a.sessions.Peek()) != 3 {
		t.Fatalf("sessions after removing group = %d, want 3", len(a.sessions.Peek()))
	}
}

// Session close button lives on every row and deletes only that row.
func TestSidebarSessionRowCloseButton(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "Stop agent: Repo one") })
	click(t, tt, "Stop agent: Repo one")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() })
	click(t, tt, "Stop agent")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Session: Repo one") &&
			textsHave(tt, "Archive conversation: Repo one") &&
			textsHave(tt, "Session: Repo two") &&
			!hasTextPrefix(tt, "Sessions (")
	})
}

// New session in a workspace presets cwd; Browse… opens the directory
// browser, filters/navigates, and Select Folder returns the path.
func TestNewSessionBrowseAndDirectoryPicker(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "New session in amate") })
	hover(t, tt, "Workspace: amate")
	click(t, tt, "New session in amate")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/repo" })
	click(t, tt, "Close New session dialog")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })

	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && !a.newSessDlg.Peek() })
	waitUI(t, tt, func() bool { return textsHave(tt, "Directory: alpha") && textsHave(tt, "Directory: beta") })

	typeInto(t, tt, "Filter folders", "alp")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Directory: alpha") && !textsHave(tt, "Directory: beta")
	})
	click(t, tt, "Directory: alpha")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home/alpha" && a.dirFilter.Peek() == "" })
	click(t, tt, "Up one folder")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home" })
	click(t, tt, "Quick location Home")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home" })
	click(t, tt, "Directory: alpha")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home/alpha" })
	click(t, tt, "Select Folder")
	waitUI(t, tt, func() bool {
		return !a.dirOpen.Peek() && a.cwdIn.Peek() == "/home/alpha" && a.newSessDlg.Peek()
	})
}

// + New Workspace opens the browser and persists the picked folder;
// × and Cancel close every modal and Settings cleanly.
func TestWorkspaceAddAndModalCloseButtons(t *testing.T) {
	a, _, store, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "New Workspace") })

	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirOpen.Peek() && textsHave(tt, "Close directory browser") })
	click(t, tt, "Close directory browser")
	waitUI(t, tt, func() bool { return !a.dirOpen.Peek() })

	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return textsHave(tt, "Directory: alpha") })
	click(t, tt, "Directory: alpha")
	waitUI(t, tt, func() bool { return textsHave(tt, "Directory: repo") })
	click(t, tt, "Directory: repo")
	waitUI(t, tt, func() bool { return a.dirPath.Peek() == "/home/alpha/repo" })
	click(t, tt, "Select Folder")
	waitUI(t, tt, func() bool {
		for _, w := range store.Workspaces() {
			if w.Path == "/home/alpha/repo" && w.Name == "repo" {
				return !a.dirOpen.Peek()
			}
		}
		return false
	})

	click(t, tt, "Connect to daemon")
	waitUI(t, tt, func() bool { return a.connectDlg.Peek() && textsHave(tt, "Close Connect dialog") })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.connectDlg.Peek() })

	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && textsHave(tt, "Close settings") })
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
}

// Grouped/flat switching is reactive and every session appears once
// in either mode; the Settings Sidebar toggle persists the choice.
func TestSidebarGroupedToggleAndUniqueness(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: amate") })
	if n := countPrefixText(tt, "Session: "); n != 3 {
		t.Fatalf("grouped sessions = %d, want 3", n)
	}
	// Every session is owned by a workspace group, so the empty
	// Sessions heading is hidden in grouped mode.
	if hasTextPrefix(tt, "Sessions (") {
		t.Fatalf("grouped mode kept an empty Sessions heading: %v", tt.Texts())
	}
	// Adding an ungrouped session brings the heading back with its count.
	m.sessions = append(m.sessions, protocol.SessionInfo{
		ID: "s-4", Name: "Loose one", Agent: protocol.AgentPi, Cwd: "/misc",
		Status: protocol.StatusIdle, Branch: "main",
	})
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Session: Loose one") && textsHave(tt, "Sessions (1)")
	})
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && textsHave(tt, "Saved hosts") })
	click(t, tt, "Sidebar")
	waitUI(t, tt, func() bool { return textsHave(tt, "Group sessions by Workspace (folder)") })
	click(t, tt, "Group sessions by Workspace (folder)")
	waitUI(t, tt, func() bool { return !a.sidebarGrouped.Peek() })
	waitUI(t, tt, func() bool { return !store.SidebarGrouped() })
	click(t, tt, "Close settings")
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Workspace: amate") && countPrefixText(tt, "Session: ") == 4 &&
			textsHave(tt, "Sessions (4)")
	})
}

// openWorkspaceFolderPicker opens the workspace dialog from the sidebar
// and enters the directory browser on its existing-folder path.
func openWorkspaceFolderPicker(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "New Workspace")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open folder…") })
	click(t, tt, "Open folder…")
}

func hasTextPrefix(tt *ui.Tester, prefix string) bool {
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func countPrefixText(tt *ui.Tester, prefix string) int {
	n := 0
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}
