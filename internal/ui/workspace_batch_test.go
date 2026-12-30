package ui

import (
	"errors"
	"strings"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"
)

func TestSettingsSearchOpensOwningControl(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	typeInto(t, tt, "Search settings", "spacious")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Interface density") &&
			!textsHave(tt, "Connections & saved hosts")
	})
	click(t, tt, "Interface density")
	waitUI(t, tt, func() bool {
		return a.settingsTab.Peek() == 1 && a.settingsSearch.Peek() == "" &&
			textsHave(tt, "Theme") && textsHave(tt, "Interface density")
	})
	waitUI(t, tt, func() bool { return a.settingsFocusLabel.Peek() == "" })
	typeInto(t, tt, "Search settings", "zzz-no-match")
	waitUI(t, tt, func() bool { return textsHave(tt, "No settings match this search.") })
}

func TestWorkspaceCloneAndMkdirDialogs(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.cloneRes = protocol.GitCloneResponse{Path: "/home/alpha/cloned", Name: "cloned"}
	m.mkdirRes = protocol.FSMkdirResponse{Path: "/home/alpha/newproj"}
	m.mu.Unlock()

	click(t, tt, "New Workspace")
	waitUI(t, tt, func() bool { return a.wsDialogOpen.Peek() })
	typeInto(t, tt, "Repository URL", "https://example.com/team/cloned.git")
	click(t, tt, "Clone repository")
	waitUI(t, tt, func() bool {
		return !a.wsDialogOpen.Peek() && workspacePathPresent(store.Workspaces(), "/home/alpha/cloned")
	})
	m.mu.Lock()
	reqs := append([]protocol.GitCloneRequest(nil), m.cloneReqs...)
	m.mu.Unlock()
	if len(reqs) != 1 || reqs[0].URL != "https://example.com/team/cloned.git" {
		t.Fatalf("clone requests = %+v", reqs)
	}

	click(t, tt, "New Workspace")
	waitUI(t, tt, func() bool { return a.wsDialogOpen.Peek() })
	typeInto(t, tt, "New folder name", "newproj")
	click(t, tt, "Create folder")
	waitUI(t, tt, func() bool {
		return !a.wsDialogOpen.Peek() && workspacePathPresent(store.Workspaces(), "/home/alpha/newproj")
	})
	m.mu.Lock()
	mk := append([]protocol.FSMkdirRequest(nil), m.mkdirCalls...)
	m.mu.Unlock()
	if len(mk) != 1 || mk[0].Name != "newproj" {
		t.Fatalf("mkdir requests = %+v", mk)
	}
}

func workspacePathPresent(list []config.WorkspaceConfig, path string) bool {
	for _, w := range list {
		if w.Path == path {
			return true
		}
	}
	return false
}

func TestWorkspacePinRenameAndOpenIn(t *testing.T) {
	a, m, store, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.openTargetList = []protocol.OpenTarget{{ID: "vscode", Name: "VS Code"}}
	m.mu.Unlock()

	hover(t, tt, "Workspace: amate")
	click(t, tt, "Workspace actions for amate")
	click(t, tt, "Pin workspace amate")
	waitUI(t, tt, func() bool {
		for _, w := range store.Workspaces() {
			if w.Path == "/repo" && w.Pinned {
				return true
			}
		}
		return false
	})

	hover(t, tt, "Workspace: docs")
	click(t, tt, "Workspace actions for docs")
	click(t, tt, "Rename workspace docs")
	waitUI(t, tt, func() bool { return a.wsRenameOpen.Peek() })
	typeInto(t, tt, "Workspace name", "Documents")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool {
		return !a.wsRenameOpen.Peek() &&
			textsHave(tt, "Workspace: Documents") && !textsHave(tt, "Workspace: docs")
	})

	hover(t, tt, "Workspace: Documents")
	click(t, tt, "Workspace actions for Documents")
	click(t, tt, "Open workspace Documents in external app")
	waitUI(t, tt, func() bool {
		return a.wsOpenInOpen.Peek() && textsHave(tt, "VS Code")
	})
	click(t, tt, "VS Code")
	waitUI(t, tt, func() bool { return !a.wsOpenInOpen.Peek() })
	m.mu.Lock()
	opens := append([]protocol.OpenPathRequest(nil), m.openReqs...)
	m.mu.Unlock()
	if len(opens) != 1 || opens[0].TargetID != "vscode" ||
		opens[0].Path != "/docs" {
		t.Fatalf("open requests = %+v", opens)
	}
}

func TestFileEditorSaveAndConflictRecovery(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.fileTrees[""] = protocol.FileTreeResponse{
			Cwd: "/repo", Entries: []protocol.FileEntry{{Name: "main.go", Path: "main.go", Size: 13}},
		}
		mb.fileReads["main.go"] = protocol.FileReadResponse{
			Path: "main.go", Content: "package main\n", Size: 13,
			LineCount: 1, Version: "v1",
		}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
	click(t, tt, "main.go")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Edit file") && textsHave(tt, "main.go")
	})
	tv := a.views[a.activeID.Peek()]
	if tv == nil || tv.Files.Editor == nil {
		t.Fatalf("editor not initialized: %+v", tv)
	}
	click(t, tt, "Edit file")
	waitUI(t, tt, func() bool { return tv.Files.Editing.Peek() && textsHave(tt, "Save file") })
	tv.Files.Editor.Buffer.Set("package main\n// edited\n")
	tv.Files.Editor.Refresh()
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Unsaved changes") })
	click(t, tt, "Save file")
	waitUI(t, tt, func() bool { return len(m.fileWrites) == 1 })
	write := m.fileWrites[0].req
	if write.Path != "main.go" || write.BaseVersion != "v1" || write.Force ||
		!strings.Contains(write.Content, "// edited") {
		t.Fatalf("save request = %+v", write)
	}
	waitUI(t, tt, func() bool { return !tv.Files.Editing.Peek() })

	click(t, tt, "Edit file")
	waitUI(t, tt, func() bool { return tv.Files.Editing.Peek() })
	tv.Files.Editor.Buffer.Set("package main\n// conflict\n")
	tv.Files.Editor.Refresh()
	tt.Frame()
	m.mu.Lock()
	m.fileWriteErr = errors.New("file changed on disk: reload before saving")
	m.mu.Unlock()
	click(t, tt, "Save file")
	waitUI(t, tt, func() bool {
		return tv.Files.Conflict.Peek() && textsHave(tt, "Overwrite anyway") &&
			textsHave(tt, "Reload from disk")
	})
	m.mu.Lock()
	m.fileWriteErr = nil
	m.mu.Unlock()
	click(t, tt, "Overwrite anyway")
	waitUI(t, tt, func() bool { return len(m.fileWrites) == 3 && !tv.Files.Editing.Peek() })
	if !m.fileWrites[2].req.Force {
		t.Fatalf("overwrite request did not force: %+v", m.fileWrites[2].req)
	}
}

func TestQuitGuardReportsRiskAndConfirms(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	a.sessions.Set(nil)
	if got := a.QuitRiskText(); got != "" {
		t.Fatalf("idle app risk = %q", got)
	}
	a.sessions.Set([]protocol.SessionInfo{{
		ID: "s-run", Name: "Run", Agent: protocol.AgentPi,
		Status: protocol.StatusRunning,
	}})
	if got := a.QuitRiskText(); !strings.Contains(got, "1 session") {
		t.Fatalf("running risk = %q", got)
	}
	a.drafts["s-run"] = "unsent question"
	if got := a.QuitRiskText(); !strings.Contains(got, "draft") {
		t.Fatalf("draft risk = %q", got)
	}
	quitCalls := 0
	a.SetOnQuit(func() { quitCalls++ })
	a.OpenQuitConfirm(a.QuitRiskText())
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Quit Amate?") })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.quitPrompt.Peek() })
	if quitCalls != 0 {
		t.Fatalf("cancel quit triggered callback %d times", quitCalls)
	}
	a.OpenQuitConfirm(a.QuitRiskText())
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Quit anyway") })
	click(t, tt, "Quit anyway")
	waitUI(t, tt, func() bool { return quitCalls == 1 && !a.quitPrompt.Peek() })
}

func TestFilesTreeCreateRenameDeleteAndCopy(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.fileTrees[""] = protocol.FileTreeResponse{Cwd: "/repo", Entries: []protocol.FileEntry{
			{Name: "main.go", Path: "main.go", Size: 13},
		}}
		mb.fileReads["main.go"] = protocol.FileReadResponse{Path: "main.go", Content: "package main\n", Size: 13, LineCount: 1, Version: "v1"}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") && textsHave(tt, "New file") })
	click(t, tt, "New file")
	typeInto(t, tt, "New file name", "notes.txt")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.fileWrites) == 1 && m.fileWrites[0].req.Create && m.fileWrites[0].req.Path == "notes.txt"
	})
	waitUI(t, tt, func() bool { return a.views["s-1"].Files.OpMode.Peek() == "" })
	click(t, tt, "← Back")
	waitUI(t, tt, func() bool { return textsHave(tt, "New folder") })
	click(t, tt, "New folder")
	typeInto(t, tt, "New folder name", "docs")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.fileMutations) == 1 && m.fileMutations[0] == "mkdir:docs"
	})
	click(t, tt, "Rename main.go")
	typeInto(t, tt, "New path", "renamed.go")
	click(t, tt, "Save")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.fileMutations) == 2 && m.fileMutations[1] == "rename:main.go->renamed.go"
	})
	click(t, tt, "Delete main.go")
	waitUI(t, tt, func() bool { return textsHave(tt, "Delete main.go?") })
	click(t, tt, "Delete")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.fileMutations) == 3 && m.fileMutations[2] == "delete:main.go"
	})
	click(t, tt, "Copy path main.go")
}

func TestGitBranchesCheckoutAndCommitDetailUI(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.gitStatus = protocol.GitStatus{Cwd: "/repo", IsRepo: true, Branch: "main"}
		mb.gitLog = protocol.GitLogResponse{Cwd: "/repo", IsRepo: true, Branch: "main", Commits: []protocol.GitLogEntry{
			{Hash: "abc1234", ShortHash: "abc1234", Author: "t", Subject: "fix bug"},
		}}
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Toggle branches"); return ok && !textsHave(tt, "Branch: main") })
	click(t, tt, "Toggle branches")
	waitUI(t, tt, func() bool { return textsHave(tt, "feature") })
	click(t, tt, "Switch to feature")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.gitOps) == 1 && m.gitOps[0].op == "checkout" && m.gitOps[0].paths[0] == "feature"
	})
	click(t, tt, "History")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open commit abc1234") || textsHave(tt, "abc1234 fix bug") })
	click(t, tt, "Open commit abc1234")
	waitUI(t, tt, func() bool {
		tv := a.views["s-1"]
		d := tv.Git.CommitDetail.Peek()
		return d != nil && d.Commit.Hash == "abc1234" && textsHave(tt, "main.go")
	})
}
