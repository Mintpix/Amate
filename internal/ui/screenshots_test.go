// screenshots_test.go renders the real App view to PNG via
// ui.Tester.Image for visual review. It runs ONLY when
// AMATE_SCREENSHOT_DIR is set, so `just test` skips it in seconds.
package ui

import (
	"context"
	"encoding/base64"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

const shotEnv = "AMATE_SCREENSHOT_DIR"

// shotMock wraps the shared mockBackend with the rich, deterministic
// demo data the screenshots need — including real unified diffs the
// shared mock's placeholder patches cannot show. DiffScoped returns
// only the requested file so the patch area shows one file.
type shotMock struct {
	*mockBackend
}

func (m *shotMock) DiffScoped(ctx context.Context, sessionID string, staged bool, path string) (protocol.WorkspaceDiff, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gitDiffs = append(m.gitDiffs, gitDiffCall{sid: sessionID, staged: staged, path: path})
	d := m.diff
	var keep []protocol.DiffFile
	for _, f := range d.Files {
		if f.Path == path {
			keep = append(keep, f)
		}
	}
	d.Files = keep
	return d, nil
}

var demoPatch = `diff --git a/internal/ui/chat.go b/internal/ui/chat.go
index 3f4a1b2..9c7d8e1 100644
--- a/internal/ui/chat.go
+++ b/internal/ui/chat.go
@@ -38,6 +38,10 @@ func (a *App) chatRow(r *ChatRow) {
 	switch r.Kind {
 	case KindUser:
-		ui.Text(r.Text).Style(s.Padding(4))
+		ui.Row().Style(s.Justify(s.End)).Children(func() {
+			ui.Text(r.Text).Style(s.Padding(7, 12), s.Radius(10),
+				s.Background(raisedColor),
+				s.BorderWidth(1), s.BorderColor(borderColor))
+		})
 	case KindAssistant:
 		markdown.Stream(r.Text, done, &a.md)
 }
`

var demoPatch2 = `diff --git a/internal/ui/git.go b/internal/ui/git.go
index 8a1f2c3..b4e5d67 100644
--- a/internal/ui/git.go
+++ b/internal/ui/git.go
@@ -94,5 +94,9 @@ func (a *App) loadGitDiff(sid string, staged bool, path string) {
 		return
 	}
-	d, derr := b.DiffScoped(ctx, sid, staged, path)
+	var d protocol.WorkspaceDiff
+	var derr error
+	a.guarded(gen, func() {
+		d, derr = b.DiffScoped(ctx, sid, staged, path)
+	})
 	if derr != nil {
 		tv.Git.Err.Set(derr.Error())
 }
`

func newShotMock() *shotMock {
	m := newMock()
	m.diff = protocol.WorkspaceDiff{Cwd: "/repo", Branch: "feat/ui-craft", IsRepo: true,
		Files: []protocol.DiffFile{
			{Path: "internal/ui/chat.go", Status: "M", Added: 6, Removed: 2, Patch: demoPatch},
			{Path: "internal/ui/git.go", Status: "M", Added: 12, Removed: 4, Patch: demoPatch2},
		}}
	return &shotMock{mockBackend: m}
}

// shotSessionInfo mirrors seedApp's deterministic session set.
func shotSessions() []protocol.SessionInfo {
	return []protocol.SessionInfo{
		{ID: "s-1", Name: "pi @ amate — UI polish", Agent: protocol.AgentPi,
			Cwd: "/repo", Status: protocol.StatusNeedsYou, NeedsYouReason: "tool approval",
			Branch: "feat/ui-craft", BriefID: "b-1"},
		{ID: "s-2", Name: "agy @ workspace-docs", Agent: protocol.AgentAgy,
			Cwd: "/repo", Status: protocol.StatusNeedsYou, NeedsYouReason: "tool approval",
			Branch: "fix/sidebar", BriefID: "b-2"},
		{ID: "s-3", Name: "pi @ research", Agent: protocol.AgentPi,
			Cwd: "/docs", Status: protocol.StatusRunning, Branch: "main"},
	}
}

// shotEvents seeds s-1 with a rich conversation: a markdown answer
// with a heading, list, code block and table; one expanded and one
// folded thinking block; one done, one failed and one running tool
// card; and a live approval bar.
func shotEvents() []protocol.Event {
	md := "I refactored the tool card into a cleaner ghost style.\n\n" +
		"## What changed\n\n" +
		"- Buttons now use `ui.ButtonBase` — no default grey box\n" +
		"- Composer is a single rounded container\n" +
		"- Inspector rows got inline hover actions\n\n" +
		"| Control | Before | After |\n" +
		"| --- | --- | --- |\n" +
		"| Show/Hide | grey button | ghost pill |\n" +
		"| Submit | default | icon only |\n\n" +
		"```go\n" +
		"ui.ButtonBase().Label(\"Send\").OnClick(a.sendPrompt).\n" +
		"\tStyle(s.Padding(6), s.Radius(6))\n" +
		"```\n\n" +
		"The diff panel now mounts `editor.DiffView` per file."
	return []protocol.Event{
		{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "Polish the chat UI — remove the default button boxes and tighten spacing."},
		{Seq: 2, SessionID: "s-1", Type: protocol.EventThinkingDone, Thinking: "The user wants polished visuals. Default ui.Button chrome leaks into icon buttons, tool cards and the composer. I should wrap each control in a clean ghost style and check the diff panel too."},
		{Seq: 3, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "t-read", ToolName: "read", ToolArgs: []byte(`{"path":"internal/ui/chat.go"}`)},
		{Seq: 4, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "t-read", ToolName: "read", ToolResult: `{"lines":214}`},
		{Seq: 5, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "t-edit", ToolName: "edit", ToolArgs: []byte(`{"path":"internal/ui/chat.go","edits":3}`)},
		{Seq: 6, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "t-edit", ToolName: "edit", ToolResult: `{"applied":true}`},
		{Seq: 7, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "t-bash", ToolName: "bash", ToolArgs: []byte(`{"command":"go test ./internal/ui"}`)},
		{Seq: 8, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "t-bash", ToolName: "bash", ToolResult: `{"exit":1,"error":"FAIL"}`},
		{Seq: 9, SessionID: "s-1", Type: protocol.EventTextDone, Text: md},
		{Seq: 10, SessionID: "s-1", Type: protocol.EventApprovalRequested,
			Approval: &protocol.ApprovalRequest{
				ID:        "ap-1",
				SessionID: "s-1",
				Kind:      protocol.ApprovalConfirm,
				Title:     "Run `git commit`?",
				Message:   "The agent wants to run `git commit -m \"ui polish\"` in /repo.",
			}},
	}
}

func shotEventsS2() []protocol.Event {
	return []protocol.Event{
		{Seq: 1, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "Update the onboarding docs"},
		{Seq: 2, SessionID: "s-2", Type: protocol.EventThinkingDone, Thinking: "Scanning docs/, will rewrite the quickstart section."},
		{Seq: 3, SessionID: "s-2", Type: protocol.EventToolStart, ToolCallID: "t2", ToolName: "grep", ToolArgs: []byte(`{"pattern":"quickstart"}`)},
		{Seq: 4, SessionID: "s-2", Type: protocol.EventToolEnd, ToolCallID: "t2", ToolName: "grep", ToolResult: `{"matches":4}`},
	}
}

// seedShotApp builds an app through the real startup lifecycle:
// SetConfigStore + SetLocalEndpoint (desktop only) + SetEndpoint +
// SetBackend, then View→Start. Sessions, needs-you and the session
// thread arrive from the production refresh/stream paths; selection
// and pane opening happen through real UI clicks in each scene.
func seedShotApp(t *testing.T, w, h float32, mobile bool) (*App, *shotMock, *ui.Tester) {
	t.Helper()
	m := newShotMock()
	m.sessions = shotSessions()
	m.hostInfo = protocol.HostInfo{
		OS: "linux", Arch: "amd64", HomeDir: "/home/pixel", DefaultRoot: "/home/pixel",
		PiPath: "/home/pixel/.local/bin/pi", PiFound: true,
		AgyPath: "/usr/local/bin/agy", AgyFound: true,
	}
	m.skillStatus = protocol.SkillStatus{Status: "installed",
		Path: "/home/pixel/.agents/skills/amate/SKILL.md"}
	m.dirs[""] = protocol.FSDirsResponse{
		Path: "/home/pixel", Parent: "/home",
		Roots: []protocol.DirRoot{{Name: "Home", Path: "/home/pixel"}},
		Entries: []protocol.DirEntry{
			{Name: "Amate", Path: "/home/pixel/Amate", IsGit: true},
			{Name: "docs", Path: "/home/pixel/docs"},
			{Name: "scratch", Path: "/home/pixel/scratch"},
		},
	}
	m.dirs["/home/pixel"] = m.dirs[""]
	m.events["s-1"] = shotEvents()
	m.events["s-2"] = shotEventsS2()
	m.needsYou = []protocol.NeedsYouItem{
		{SessionID: "s-1", SessionName: "pi @ amate — UI polish", Agent: protocol.AgentPi,
			Status: protocol.StatusNeedsYou, Reason: "tool approval"},
		{SessionID: "s-2", SessionName: "agy @ workspace-docs", Agent: protocol.AgentAgy,
			Status: protocol.StatusNeedsYou, Reason: "tool approval"},
	}
	m.briefs["b-1"] = protocol.Brief{ID: "b-1", Title: "M4-B UI craft",
		Goal:               "Pixel-perfect native client",
		PlanMarkdown:       "## Plan\n- Ghost every default button\n- Single composer frame\n- Tighten spacing",
		AcceptanceCriteria: []string{"8 screenshots pass visual review", "lint/test/vet/race green"}}
	m.briefs["b-2"] = protocol.Brief{ID: "b-2", Title: "Docs refresh", Goal: "ship it", PlanMarkdown: "- rewrite"}
	m.gitStatus = protocol.GitStatus{
		Cwd: "/repo", Branch: "feat/ui-craft", IsRepo: true, Ahead: 1, Behind: 2,
		Staged: []protocol.GitFileEntry{
			{Path: "internal/ui/chat.go", Status: "M", Added: 6, Removed: 2},
			{Path: "internal/ui/icons.go", Status: "A", Added: 34, Removed: 0},
		},
		Unstaged: []protocol.GitFileEntry{
			{Path: "internal/ui/git.go", Status: "M", Added: 12, Removed: 4},
			{Path: "internal/ui/files.go", Status: "D", Added: 0, Removed: 18},
		},
		Untracked: []protocol.GitFileEntry{
			{Path: "internal/ui/screenshots_test.go", Status: "??", Added: 96, Removed: 0},
		},
		Conflicted: []protocol.GitFileEntry{
			{Path: "internal/ui/app.go", Status: "U", Added: 2, Removed: 2},
		},
	}
	m.gitLog = protocol.GitLogResponse{IsRepo: true, Commits: []protocol.GitLogEntry{
		{Hash: "a37a77d1234", ShortHash: "a37a77d", Subject: "refactor(quality): zero production lint findings", Author: "mp", Date: time.Now().Add(-2 * time.Hour)},
		{Hash: "06298ca5678", ShortHash: "06298ca", Subject: "refactor(ui): decompose oversized files", Author: "mp", Date: time.Now().Add(-5 * time.Hour)},
	}}
	m.fileTrees[""] = protocol.FileTreeResponse{Path: "", Entries: []protocol.FileEntry{
		{Name: "cmd", Path: "cmd", IsDir: true},
		{Name: "internal", Path: "internal", IsDir: true},
		{Name: "go.mod", Path: "go.mod", Size: 512},
		{Name: "main.go", Path: "main.go", Size: 1234},
	}}
	m.fileTrees["internal"] = protocol.FileTreeResponse{Path: "internal", Entries: []protocol.FileEntry{
		{Name: "ui", Path: "internal/ui", IsDir: true},
		{Name: "client", Path: "internal/client", IsDir: true},
	}}
	m.fileTrees["internal/ui"] = protocol.FileTreeResponse{Path: "internal/ui", Entries: []protocol.FileEntry{
		{Name: "chat.go", Path: "internal/ui/chat.go", Size: 6100},
		{Name: "theme.go", Path: "internal/ui/theme.go", Size: 4200},
	}}
	m.fileReads["internal/ui/chat.go"] = protocol.FileReadResponse{
		Path: "internal/ui/chat.go", Size: 6100, LineCount: 5,
		Content: "package ui\n\nimport \"github.com/egoist/mygo/ui\"\n\nfunc (a *App) chatBody() {\n\tui.DynamicOn(a.activeID.Get, func(id string) { /* … */ })\n}\n"}
	m.fileReads["main.go"] = protocol.FileReadResponse{
		Path: "main.go", Size: 214, LineCount: 5,
		Content: "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Amate\")\n}\n"}
	m.termChunks["t-1"] = []protocol.TerminalChunk{}
	m.ptyChunks["s-2"] = []protocol.TerminalChunk{{
		Seq: 1,
		Data: base64.StdEncoding.EncodeToString([]byte(
			"docs $ agy --continue\r\n" +
				"  resuming approval…\r\n\r\n" +
				"docs $ git status -s\r\n" +
				" M app.go\r\n" +
				"?? ui.md\r\n\r\n" +
				"docs $ ")),
	}}

	a := NewApp()
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if mobile {
		// Mobile has no built-in Local daemon: connect to a saved LAN
		// host through the transient startup endpoint.
		const mobileURL = "http://192.168.1.20:7777"
		h, _ := store.UpsertHost(config.HostConfig{Name: "studio-pc", URL: mobileURL, Token: "tok-lan"})
		_ = store.SetActiveHost(h.ID)
		_ = store.AddWorkspace(config.WorkspaceConfig{Host: endpointIdentity(mobileURL), Path: "/repo", Name: "Amate"})
		_ = store.AddWorkspace(config.WorkspaceConfig{Host: endpointIdentity(mobileURL), Path: "/docs", Name: "Docs"})
		a.SetConfigStore(store)
		a.SetEndpoint(mobileURL, "tok-lan")
	} else {
		// Desktop: built-in Local is the zero-config default and is
		// never written to the saved-host list.
		const localURL = "http://127.0.0.1:51234"
		_ = store.AddWorkspace(config.WorkspaceConfig{Host: "local", Path: "/repo", Name: "Amate"})
		_ = store.AddWorkspace(config.WorkspaceConfig{Host: "local", Path: "/docs", Name: "Docs"})
		a.SetConfigStore(store)
		a.SetLocalEndpoint(localURL, "loctok")
		a.SetEndpoint(localURL, "loctok")
	}
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, w, h)
	if mobile {
		// Emulate a touch screen (no hover pointer): touch-visible row
		// actions must stay revealed in every phone/tablet layout.
		tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true})
	}
	tt.Frame()
	waitUI(t, tt, func() bool {
		return a.connState.Peek() == "online" &&
			len(a.sessions.Peek()) == len(m.sessions) &&
			len(a.needsYou.Peek()) == len(m.needsYou)
	})
	if mobile {
		if a.hostName.Peek() != "studio-pc" {
			t.Fatalf("mobile hostName = %q, want studio-pc", a.hostName.Peek())
		}
	} else if a.hostName.Peek() != localHostName {
		t.Fatalf("desktop hostName = %q, want Local", a.hostName.Peek())
	}
	return a, m, tt
}

func saveShot(t *testing.T, tt *ui.Tester, dir, name string, wantW, wantH int) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatalf("%s: tt.Image() returned nil", name)
	}
	if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
		t.Fatalf("%s: image %v, want %d×%d", name, img.Bounds(), wantW, wantH)
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("%s: create: %v", name, err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("%s: encode: %v", name, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("%s: close: %v", name, err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		t.Fatalf("%s: png not written (%v)", name, err)
	}
	t.Logf("%s → %s (%d×%d, %d bytes)", name, path, img.Bounds().Dx(), img.Bounds().Dy(), st.Size())
}

// openPhoneDrawer clicks the narrow top-bar menu and advances the
// drawer animation so its session rows become clickable.
func openPhoneDrawer(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "☰")
	for range 3 {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Workspaces") })
}

// openPhoneSettings opens the drawer, taps Settings and advances
// past the drawer close transition so the section nav is clickable.
func openPhoneSettings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	openPhoneDrawer(t, tt)
	click(t, tt, "Settings")
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
}

// scrollSettingsToLabel scrolls the settings body until label is fully
// inside the settings viewport.
func scrollSettingsToLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for range 120 {
		content, ok := tt.Find("Settings content")
		if !ok {
			t.Fatalf("settings scroll viewport missing: %v", tt.Texts())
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
	t.Fatalf("could not scroll %q into the settings viewport", label)
}

// scrollSettingsToBottom scrolls the settings body to its end.
func scrollSettingsToBottom(t *testing.T, tt *ui.Tester) {
	t.Helper()
	content, ok := tt.Find("Settings content")
	if !ok {
		t.Fatalf("settings scroll viewport missing: %v", tt.Texts())
	}
	p := ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2}
	for range 12 {
		tt.Scroll(p, 0, 500)
		tt.Frame()
	}
}

// clickPhoneSession scrolls the open phone drawer until the target row is
// inside its viewport, then advances past the drawer close animation.
func clickPhoneSession(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var target ui.Rect
	visible := false
	for range 120 {
		var ok bool
		target, ok = tt.Find(label)
		if !ok {
			t.Fatalf("phone drawer session %q not found: %v", label, tt.Texts())
		}
		header, ok := tt.Find("Close")
		if !ok {
			t.Fatalf("phone drawer header missing: %v", tt.Texts())
		}
		footer, ok := tt.Find("Settings")
		if !ok {
			t.Fatalf("phone drawer footer missing: %v", tt.Texts())
		}
		top, bottom := header.Y+header.H, footer.Y
		if target.H > 0 && target.Y >= top && target.Y+target.H <= bottom {
			visible = true
			break
		}
		delta := float32(24)
		if target.Y+target.H < top {
			delta = -24
		}
		tt.Scroll(ui.Point{X: (header.X + header.W) / 2, Y: (top + bottom) / 2}, 0, delta)
		tt.Frame()
	}
	if !visible {
		t.Fatalf("phone drawer session %q did not reach the visible drawer area: rect=%+v texts=%v", label, target, tt.Texts())
	}
	click(t, tt, label)
	tt.Frame()
	for range 4 {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
}

func TestRenderScreenshots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}

	// 1) Workspace folder tree + Needs You + Chat + Git, with the
	// workspace +/× controls visible and the active session row hovered
	// to reveal its × close button.
	{
		_, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/chat.go") })
		waitUI(t, tt, func() bool { return textsHave(tt, "Workspace: Amate") })
		if err := tt.Hover("Session: pi @ amate — UI polish"); err != nil {
			t.Fatalf("hover active session: %v", err)
		}
		for range 3 {
			tt.Frame()
		}
		saveShot(t, tt, dir, "01-desktop-workspaces.png", 1280, 720)
	}

	// 2) Directory Browser modal opened through + New Workspace.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		openWorkspaceFolderPicker(t, tt)
		waitUI(t, tt, func() bool {
			return a.dirOpen.Peek() && textsHave(tt, "Directory: Amate") && a.dirReady.Peek()
		})
		saveShot(t, tt, dir, "02-dir-browser.png", 1280, 720)
	}

	// 3) Settings → Agents: host-detected paths, badges, path
	// overrides, defaults and the top-right × close button.
	{
		_, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		click(t, tt, "Agents")
		waitUI(t, tt, func() bool {
			return textsHave(tt, "/home/pixel/.local/bin/pi") &&
				textsHave(tt, "/usr/local/bin/agy") && textsHave(tt, "Save agent paths")
		})
		saveShot(t, tt, dir, "03-settings-agents.png", 1280, 720)
	}

	// 4) Settings → Appearance: five schemes, density and font size.
	{
		_, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		click(t, tt, "Appearance")
		waitUI(t, tt, func() bool {
			return textsHave(tt, "Theme: Midnight") && textsHave(tt, "Density") && textsHave(tt, "Font size")
		})
		saveShot(t, tt, dir, "04-settings-appearance.png", 1280, 720)
	}

	// 5) Midnight applied live through Settings → Appearance, then
	// the real workbench shown with the reskinned palette.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		click(t, tt, "Appearance")
		waitUI(t, tt, func() bool { return textsHave(tt, "Theme: Midnight") })
		click(t, tt, "Theme: Midnight")
		waitUI(t, tt, func() bool { return a.themeName.Peek() == "midnight" })
		click(t, tt, "Close settings")
		waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/chat.go") })
		for range 3 {
			tt.Frame()
		}
		saveShot(t, tt, dir, "05-theme-tokyonight.png", 1280, 720)
	}

	// 6) Phone workspace drawer (mobile saved LAN host, no Local).
	{
		a, _, tt := seedShotApp(t, 390, 844, true)
		openPhoneDrawer(t, tt)
		waitUI(t, tt, func() bool {
			return a.drawerOpen.Peek() && textsHave(tt, "Workspace: Amate") && textsHave(tt, "Workspace: Docs")
		})
		for range 3 {
			tt.Frame()
		}
		saveShot(t, tt, dir, "06-phone-workspaces.png", 390, 844)
	}
}
