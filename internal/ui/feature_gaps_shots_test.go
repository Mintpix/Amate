package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// TestRenderFeatureGapShots renders the past-conversation picker,
// command palette, read-only history composer and worktree cleanup
// card on desktop and phone for visual review.
func TestRenderFeatureGapShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	stoppedAt := time.Date(2026, 12, 20, 10, 30, 0, 0, time.Local)
	history := []protocol.SessionInfo{
		{ID: "h-1", Name: "Old login bug", Agent: protocol.AgentAgy,
			Cwd: "/repo/legacy", Branch: "fix/login", Status: protocol.StatusStopped,
			UpdatedAt: stoppedAt},
		{ID: "h-2", Name: "Worktree refactor", Agent: protocol.AgentPi,
			Cwd:          "/repo/.amate-worktrees/feat-cleanup",
			WorktreePath: "/repo/.amate-worktrees/feat-cleanup",
			Branch:       "feat/cleanup", Status: protocol.StatusStopped, UpdatedAt: stoppedAt},
	}

	// Desktop command palette with a filtered query.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		tt.Key(ui.Cmd, ui.KeyK)
		waitUI(t, tt, func() bool { return a.paletteOpen.Peek() && textsHave(tt, "Command palette") })
		focus(t, tt, "Search commands and settings")
		tt.Type("settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Settings: Appearance") })
		saveShot(t, tt, dir, "48-desktop-command-palette.png", 1280, 800)
	}

	// Desktop past conversations with search and status badges.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
			m.history = append([]protocol.SessionInfo(nil), history...)
		})
		click(t, tt, "Past conversations")
		waitUI(t, tt, func() bool {
			return a.historyOpen.Peek() && textsHave(tt, "Old login bug") &&
				textsHave(tt, "Worktree refactor")
		})
		saveShot(t, tt, dir, "49-desktop-past-conversations.png", 1280, 800)
	}

	// Read-only history conversation: stored events + footer.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
			m.history = append([]protocol.SessionInfo(nil), history...)
			m.events["h-1"] = []protocol.Event{
				{Seq: 1, SessionID: "h-1", Type: protocol.EventUserMessage,
					Text: "Why did login redirect loop after the cookie change?"},
				{Seq: 2, SessionID: "h-1", Type: protocol.EventTextDone,
					Text: "The session cookie lost its `SameSite=Lax` flag in the proxy rewrite. Restating it in the upstream response fixed the loop."},
			}
		})
		click(t, tt, "Past conversations")
		waitUI(t, tt, func() bool { return textsHave(tt, "Old login bug") })
		click(t, tt, "Open conversation: Old login bug")
		waitUI(t, tt, func() bool {
			return a.activeID.Peek() == "h-1" && textsHave(tt, "Read-only history")
		})
		waitUI(t, tt, func() bool { return textsHave(tt, "SameSite=Lax") })
		saveShot(t, tt, dir, "50-desktop-history-readonly.png", 1280, 800)
	}

	// Worktree cleanup card with confirmation armed.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
			m.history = append([]protocol.SessionInfo(nil), history...)
			m.gitStatus = protocol.GitStatus{IsRepo: true, Branch: "feat/cleanup",
				Cwd: "/repo/.amate-worktrees/feat-cleanup"}
		})
		click(t, tt, "Past conversations")
		waitUI(t, tt, func() bool { return textsHave(tt, "Worktree refactor") })
		click(t, tt, "Open conversation: Worktree refactor")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "h-2" })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "Managed worktree") })
		click(t, tt, "Remove worktree")
		waitUI(t, tt, func() bool { return textsHave(tt, "Confirm removal") })
		saveShot(t, tt, dir, "51-desktop-worktree-cleanup.png", 1280, 800)
	}

	// Phone command palette opened from the drawer footer.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		click(t, tt, "Open command palette")
		for range 4 {
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
		}
		waitUI(t, tt, func() bool {
			return a.paletteOpen.Peek() && textsHave(tt, "Command palette")
		})
		focus(t, tt, "Search commands and settings")
		tt.Type("theme")
		waitUI(t, tt, func() bool { return textsHave(tt, "Toggle light and dark theme") })
		saveShot(t, tt, dir, "52-phone-command-palette.png", 390, 844)
	}

	// Phone past conversations dialog.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, func(m *shotMock) {
			m.history = append([]protocol.SessionInfo(nil), history...)
		})
		openPhoneDrawer(t, tt)
		click(t, tt, "Past conversations")
		for range 4 {
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
		}
		waitUI(t, tt, func() bool {
			return a.historyOpen.Peek() && textsHave(tt, "Old login bug")
		})
		saveShot(t, tt, dir, "53-phone-past-conversations.png", 390, 844)
	}

	// Desktop new-session dialog with worktree isolation fields.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		click(t, tt, "New session")
		waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
		click(t, tt, "Create in new git worktree")
		waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
		focus(t, tt, "Session name")
		tt.Type("Isolate login fix")
		focus(t, tt, "Worktree branch")
		tt.Type("feat/cleanup")
		waitUI(t, tt, func() bool {
			return textsHave(tt, "feat/cleanup") && textsHave(tt, "Worktree base ref")
		})
		saveShot(t, tt, dir, "54-desktop-new-session-worktree.png", 1280, 800)
	}

	// Tablet command palette.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		tt.Key(ui.Cmd, ui.KeyK)
		waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
		focus(t, tt, "Search commands and settings")
		tt.Type("settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Settings: Appearance") })
		saveShot(t, tt, dir, "55-tablet-command-palette.png", 1024, 768)
	}

	// Tablet new-session worktree form.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		click(t, tt, "New session")
		waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
		click(t, tt, "Create in new git worktree")
		waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
		focus(t, tt, "Worktree branch")
		tt.Type("feat/tablet")
		saveShot(t, tt, dir, "56-tablet-new-session-worktree.png", 1024, 768)
	}

	// Phone new-session form with worktree options expanded.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		click(t, tt, "New session")
		waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
		focus(t, tt, "Working directory")
		tt.Type("/home/pixel/code/Amate/internal/ui/feature-demo-long-directory-name")
		click(t, tt, "Create in new git worktree")
		waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
		focus(t, tt, "Worktree branch")
		tt.Type("feat/phone-worktree-layout")
		focus(t, tt, "Worktree base ref")
		tt.Type("origin/main")
		saveShot(t, tt, dir, "57-phone-new-session-worktree.png", 390, 844)
	}
	renderPhoneDirectoryPickerShots(t, dir)
	renderPhoneShortSessionErrorShot(t, dir)
	renderPhoneSettingsCustomDirShot(t, dir)
	renderPhoneShortDirPickerShots(t, dir)
	renderPhoneShortBackendErrorShot(t, dir)
	renderNode5FeatureShots(t, dir)
}

func renderNode5FeatureShots(t *testing.T, dir string) {
	t.Helper()
	renderChineseSettingsShot(t, dir)
	renderNewWorkspaceShot(t, dir)
	renderSettingsSearchShot(t, dir)
	renderFilesTreeOpsShot(t, dir)
	renderGitBranchesAndCommitShots(t, dir)
	renderWorktreeSettingsShot(t, dir)
	renderTerminalFindSplitShot(t, dir)
	renderChatFeatureShots(t, dir)
	renderServerAdminShot(t, dir)
}

func renderChineseSettingsShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	a.languageSel.Set(1)
	waitUI(t, tt, func() bool { return textsHave(tt, "设置") || textsHave(tt, "界面语言") })
	saveShot(t, tt, dir, "65-desktop-zh-cn-settings.png", 1280, 800)
	a.languageSel.Set(0)
}

func renderNewWorkspaceShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "New Workspace")
	waitUI(t, tt, func() bool { return a.wsDialogOpen.Peek() })
	saveShot(t, tt, dir, "66-desktop-new-workspace.png", 1280, 800)
}

func renderSettingsSearchShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	typeInto(t, tt, "Search settings", "spacious")
	waitUI(t, tt, func() bool { return textsHave(tt, "Interface density") })
	saveShot(t, tt, dir, "67-desktop-settings-search.png", 1280, 800)
}

func renderFilesTreeOpsShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "internal/") })
	click(t, tt, "internal/")
	waitUI(t, tt, func() bool { return textsHave(tt, "ui/") })
	click(t, tt, "ui/")
	waitUI(t, tt, func() bool { return textsHave(tt, "chat.go") })
	click(t, tt, "New file")
	waitUI(t, tt, func() bool { return textsHave(tt, "New file name") })
	typeInto(t, tt, "New file name", "notes.md")
	saveShot(t, tt, dir, "68-desktop-files-tree-ops.png", 1280, 800)
}

func renderGitBranchesAndCommitShots(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
		m.gitStatus = protocol.GitStatus{Cwd: "/repo", IsRepo: true, Branch: "main"}
		m.gitLog = protocol.GitLogResponse{Cwd: "/repo", IsRepo: true, Branch: "main",
			Commits: []protocol.GitLogEntry{
				{Hash: "abc1234", ShortHash: "abc1234", Author: "Ada", Subject: "Refine workspace search"},
				{Hash: "def5678", ShortHash: "def5678", Author: "Lin", Subject: "Persist worktree settings"},
			}}
	})
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Toggle branches"); return ok })
	click(t, tt, "Toggle branches")
	waitUI(t, tt, func() bool { return textsHave(tt, "feature") })
	saveShot(t, tt, dir, "69-desktop-git-branches.png", 1280, 800)
	click(t, tt, "History")
	waitUI(t, tt, func() bool { return textsHave(tt, "Open commit abc1234") })
	click(t, tt, "Open commit abc1234")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
	saveShot(t, tt, dir, "70-desktop-git-commit-detail.png", 1280, 800)
}

func renderWorktreeSettingsShot(t *testing.T, dir string) {
	t.Helper()
	stoppedAt := time.Date(2026, 12, 20, 10, 30, 0, 0, time.Local)
	h := protocol.SessionInfo{ID: "h-wt", Name: "Worktree settings demo", Agent: protocol.AgentPi,
		Cwd: "/repo/.amate-worktrees/feat-demo", WorktreePath: "/repo/.amate-worktrees/feat-demo",
		Branch: "feat/demo", Status: protocol.StatusStopped, UpdatedAt: stoppedAt}
	a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
		m.history = []protocol.SessionInfo{h}
		m.gitStatus = protocol.GitStatus{Cwd: h.Cwd, IsRepo: true, Branch: h.Branch}
		m.worktreeSettings = protocol.WorktreeSettings{
			Include: []string{".env.local", "config/dev.yaml"}, Setup: "go install ./cmd/amated", Teardown: "./scripts/cleanup.sh"}
	})
	click(t, tt, "Past conversations")
	waitUI(t, tt, func() bool { return textsHave(tt, h.Name) })
	click(t, tt, "Open conversation: "+h.Name)
	waitUI(t, tt, func() bool { return a.activeID.Peek() == h.ID })
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { return textsHave(tt, "Managed worktree") })
	click(t, tt, "Worktree settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Setup command") })
	saveShot(t, tt, dir, "71-desktop-worktree-settings.png", 1280, 800)
}

func renderTerminalFindSplitShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	ts := a.terminalWorkspace("s-1").active()
	shotWriteTerminal(t, tt, ts, "repo $ go test ./...\r\nerror: one failure\r\nerror: second failure\r\nrepo $ ")
	click(t, tt, "+ Shell")
	waitUI(t, tt, func() bool { return len(a.terminalWorkspace("s-1").Tabs.Peek()) >= 2 })
	ts2 := a.terminalWorkspace("s-1").active()
	shotWriteTerminal(t, tt, ts2, "sibling $ ls\r\nREADME.md  go.mod\r\nsibling $ ")
	click(t, tt, "Terminal actions")
	click(t, tt, "Split")
	waitUI(t, tt, func() bool { return a.terminalWorkspace("s-1").Split.Peek() })
	tabs := a.terminalWorkspace("s-1").Tabs.Peek()
	a.terminalWorkspace("s-1").Active.Set(tabs[0].Key)
	tt.Frame()
	ts = a.terminalWorkspace("s-1").active()
	click(t, tt, "Terminal actions")
	click(t, tt, "Find")
	ts.FindQuery.Set("error")
	a.terminalFindStep(ts, 1)
	tt.Frame()
	waitUI(t, tt, func() bool { return ts.FindStatus.Peek() != "" })
	saveShot(t, tt, dir, "72-desktop-terminal-find-split.png", 1280, 800)
}

func renderChatFeatureShots(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
		m.images = map[string][]byte{"img-shot": decodedShotPNG(t)}
	})
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	a.composer.Set("/")
	a.refreshCompletion()
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Slash commands") })
	saveShot(t, tt, dir, "73-desktop-chat-completion.png", 1280, 800)
	a.composer.Set("")
	a.SetOnPickImages(func() ([]PickedImage, error) {
		return []PickedImage{{Name: "trace.png", MimeType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}}, nil
	})
	a.threads["s-1"].ApplyEvent(protocol.Event{Seq: 999, SessionID: "s-1", Type: protocol.EventUserMessage,
		Text: "Inspect this screenshot", Images: []protocol.ImageAttachment{{ID: "img-shot", Name: "trace.png", MimeType: "image/png"}}})
	a.syncThreadByID("s-1")
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Preview image") })
	saveShot(t, tt, dir, "74-desktop-chat-image-thumbnail.png", 1280, 800)
	click(t, tt, "Preview image")
	waitUI(t, tt, func() bool { return textsHave(tt, "Image preview") })
	saveShot(t, tt, dir, "75-desktop-chat-image-preview.png", 1280, 800)
}

func renderServerAdminShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	scrollSettingsToLabel(t, tt, "Advanced")
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	scrollSettingsToLabel(t, tt, "Copy amated command")
	saveShot(t, tt, dir, "76-desktop-server-administration.png", 1280, 800)
}

func decodedShotPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			c := color.RGBA{R: 45, G: 125, B: 210, A: 255}
			if (x/12+y/8)%2 == 0 {
				c = color.RGBA{R: 240, G: 170, B: 55, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func renderPhoneDirectoryPickerShots(t *testing.T, dir string) {
	t.Helper()
	a, m, tt := seedStyledPhoneNewSessionApp(t, 844)
	longPath := "/home/pixel/code/Amate-internal-ui-feature-demo-long-directory-name"
	home := protocol.FSDirsResponse{Path: "/home", Parent: "/",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "pixel", Path: "/home/pixel"}}}
	listing := protocol.FSDirsResponse{Path: longPath, Parent: "/home/pixel/code",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{
			{Name: "internal", Path: longPath + "/internal"},
			{Name: "docs", Path: longPath + "/docs", IsGit: true},
		}}
	missing := "/home/pixel/code/missing-feature-demo-folder"
	m.mu.Lock()
	m.dirs[""] = home
	m.dirs["/home"] = home
	m.dirs[longPath] = listing
	m.dirErrs[missing] = errors.New("no such directory on this host; check the path or return to the home folder")
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", longPath)
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirPath.Peek() == longPath &&
			a.dirReady.Peek() && textsHave(tt, "Directory: internal")
	})
	saveShot(t, tt, dir, "58-phone-dir-picker-large-font.png", 390, 844)
	typeInto(t, tt, "Folder path", missing)
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool { return strings.Contains(a.dirErr.Peek(), "no such directory") })
	saveShot(t, tt, dir, "59-phone-dir-picker-error.png", 390, 844)
}

func renderPhoneShortSessionErrorShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := seedStyledPhoneNewSessionApp(t, 600)
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory",
		"/home/pixel/code/Amate-internal-ui-feature-demo-long-directory-name")
	click(t, tt, "Create in new git worktree")
	waitUI(t, tt, func() bool { return textsHave(tt, "Worktree branch") })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.newSessErr.Peek(), "Enter a branch name")
	})
	saveShot(t, tt, dir, "60-phone-new-session-short-error.png", 390, 600)
}

func renderPhoneShortDirPickerShots(t *testing.T, dir string) {
	t.Helper()
	a, m, tt := seedStyledPhoneNewSessionApp(t, 600)
	homePath := "/home/pixel/code/Amate-internal-ui-feature-demo-long-directory-name"
	home := protocol.FSDirsResponse{Path: "/home", Parent: "/",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "pixel", Path: "/home/pixel"}}}
	listing := protocol.FSDirsResponse{Path: homePath, Parent: "/home/pixel/code",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{
			{Name: "internal", Path: homePath + "/internal"},
			{Name: "docs", Path: homePath + "/docs", IsGit: true},
		}}
	missing := "/home/pixel/code/missing-feature-demo-folder"
	m.mu.Lock()
	m.dirs[""] = home
	m.dirs["/home"] = home
	m.dirs[homePath] = listing
	m.dirErrs[missing] = errors.New("no such directory on this host; check the path or return to the home folder")
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	typeInto(t, tt, "Working directory", homePath)
	click(t, tt, "Browse working directory")
	waitUI(t, tt, func() bool {
		return a.dirOpen.Peek() && a.dirPath.Peek() == homePath && a.dirReady.Peek()
	})
	typeInto(t, tt, "Folder path", missing)
	click(t, tt, "Open folder path")
	waitUI(t, tt, func() bool { return strings.Contains(a.dirErr.Peek(), "no such directory") })
	saveShot(t, tt, dir, "62-phone-dir-picker-short-error.png", 390, 600)
	click(t, tt, "Go to home folder")
	waitUI(t, tt, func() bool {
		return a.dirPath.Peek() == "/home" && a.dirReady.Peek() && a.dirErr.Peek() == ""
	})
	saveShot(t, tt, dir, "63-phone-dir-picker-short-recovered.png", 390, 600)
}

func renderPhoneShortBackendErrorShot(t *testing.T, dir string) {
	t.Helper()
	a, m, tt := seedStyledPhoneNewSessionApp(t, 600)
	m.mu.Lock()
	m.createErr = errors.New("agy start failed: " + strings.Repeat("ConPTY shell handshake did not complete; ", 8))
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
	saveShot(t, tt, dir, "64-phone-new-session-backend-error.png", 390, 600)
}

func renderPhoneSettingsCustomDirShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := seedStyledPhoneNewSessionApp(t, 844)
	openPhoneSettings(t, tt)
	if !a.settingsOpen.Peek() {
		t.Fatalf("settings did not open")
	}
	click(t, tt, "Agents")
	scrollSettingsToLabel(t, tt, "Custom")
	click(t, tt, "Custom")
	waitUI(t, tt, func() bool { return textsHave(tt, "Custom working directory") })
	scrollSettingsToBottom(t, tt)
	typeInto(t, tt, "Custom working directory",
		"/home/pixel/code/Amate-internal-ui-feature-demo-long-directory-name")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Custom working directory full path")
	})
	scrollSettingsToLabel(t, tt, "Custom working directory full path")
	saveShot(t, tt, dir, "61-phone-settings-custom-dir.png", 390, 844)
}
