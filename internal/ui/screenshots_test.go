// screenshots_test.go renders the real App view to PNG via
// ui.Tester.Image for visual review. It runs ONLY when
// AMATE_SCREENSHOT_DIR is set, so `just test` skips it in seconds.
package ui

import (
	"context"
	"encoding/base64"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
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
			Status: protocol.StatusIdle, Branch: "feat/ui-craft", BriefID: "b-1"},
		{ID: "s-2", Name: "agy @ workspace-docs", Agent: protocol.AgentAgy,
			Status: protocol.StatusNeedsYou, NeedsYouReason: "tool approval",
			Branch: "fix/sidebar", BriefID: "b-2"},
		{ID: "s-3", Name: "pi @ research", Agent: protocol.AgentPi,
			Status: protocol.StatusRunning, Branch: "main"},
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
		{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "Polish the chat UI to match Condr — remove the default button boxes and tighten spacing."},
		{Seq: 2, SessionID: "s-1", Type: protocol.EventThinkingDone, Thinking: "The user wants Condr-quality visuals. Default ui.Button chrome leaks into icon buttons, tool cards and the composer. I should wrap each control in a clean ghost style and check the diff panel too."},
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
	m.events["s-1"] = shotEvents()
	m.events["s-2"] = shotEventsS2()
	m.needsYou = []protocol.NeedsYouItem{
		{SessionID: "s-2", SessionName: "agy @ workspace-docs", Agent: protocol.AgentAgy,
			Status: protocol.StatusNeedsYou, Reason: "tool approval"},
	}
	m.briefs["b-1"] = protocol.Brief{ID: "b-1", Title: "M4-B UI craft",
		Goal:               "Pixel-perfect Condr-style client",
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
		{Hash: "06298ba5678", ShortHash: "06298ba", Subject: "refactor(ui): decompose oversized files", Author: "mp", Date: time.Now().Add(-5 * time.Hour)},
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
		h, _ := store.UpsertHost(config.HostConfig{Name: "studio-pc", URL: "http://192.168.1.20:7777", Token: "tok-lan"})
		_ = store.SetActiveHost(h.ID)
		a.SetConfigStore(store)
		a.SetEndpoint("http://192.168.1.20:7777", "tok-lan")
	} else {
		// Desktop: built-in Local is the zero-config default and is
		// never written to the saved-host list.
		const localURL = "http://127.0.0.1:51234"
		a.SetConfigStore(store)
		a.SetLocalEndpoint(localURL, "loctok")
		a.SetEndpoint(localURL, "loctok")
	}
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, w, h)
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
	if img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
		t.Fatalf("%s: empty image %v", name, img.Bounds())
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

// shotDaemon is a minimal healthy daemon for the authentic scenes:
// /healthz and the protected routes require the generated bearer.
func shotDaemon(t *testing.T, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz", "/api/v1/sessions", "/api/v1/needs-you":
		default:
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/api/v1/needs-you":
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// openPhoneDrawer clicks the narrow top-bar menu and advances the
// drawer animation so its session rows become clickable.
func openPhoneDrawer(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "☰")
	for i := 0; i < 3; i++ {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Sessions (3)") })
}

// clickPhoneSession picks a session row from the open phone drawer.
func clickPhoneSession(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	click(t, tt, label)
	tt.Frame()
	for i := 0; i < 4; i++ {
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

	// 1) Desktop first run = built-in Local (This Machine), real
	// NewApp + temp config + real HTTP daemon → online empty workspace.
	{
		local := shotDaemon(t, "loc-shot-1")
		a := NewApp()
		a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
		a.SetLocalEndpoint(local.URL, "loc-shot-1")
		a.SetAsync(true)
		a.newWorkCtx()
		t.Cleanup(a.Close)
		tt := newTester(t, a.View, 1280, 720)
		tt.Frame()
		waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
		waitUI(t, tt, func() bool { return textsHave(tt, "Sessions (0)") })
		saveShot(t, tt, dir, "01-desktop-local-online.png", 1280, 720)
	}

	// 2) main workbench: chat + Git inspector + staged patch, reached
	// through real session selection and rail/patch clicks.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/chat.go") })
		click(t, tt, "Patch internal/ui/chat.go staged")
		waitUI(t, tt, func() bool {
			tv := a.threadView("s-1")
			return tv != nil && tv.Git.Patch.Peek() != nil
		})
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		saveShot(t, tt, dir, "02-desktop-chat-git.png", 1280, 720)
	}

	// 3) terminal workspace + Files inspector: select the agy session,
	// enter Terminal, then navigate the tree to an open code file.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return textsHave(tt, "Update the onboarding docs") })
		// The queued stream path alone feeds the PTY emulator; enable it
		// only for this scene so the others stay synchronous.
		a.SetAsync(true)
		click(t, tt, "Terminal")
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/") })
		click(t, tt, "internal/")
		waitUI(t, tt, func() bool { return textsHave(tt, "ui/") })
		click(t, tt, "ui/")
		waitUI(t, tt, func() bool { return textsHave(tt, "chat.go") })
		click(t, tt, "chat.go")
		waitUI(t, tt, func() bool {
			tv := a.threadView("s-2")
			_, hasEditor := tt.Find("Code editor")
			return tv != nil && tv.Files.File.Peek() != nil && hasEditor &&
				textsHave(tt, "resuming approval")
		})
		saveShot(t, tt, dir, "03-desktop-terminal-files.png", 1280, 720)
	}

	// 4) Settings → Connections: real online Local app with one saved
	// LAN host, opened by clicking the sidebar Settings button.
	{
		local := shotDaemon(t, "loc-shot-4")
		store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
		_, _ = store.UpsertHost(config.HostConfig{Name: "nixos-box", URL: "http://192.168.1.10:7777", Token: "tok"})
		a := NewApp()
		a.SetConfigStore(store)
		a.SetLocalEndpoint(local.URL, "loc-shot-4")
		a.SetAsync(true)
		a.newWorkCtx()
		t.Cleanup(a.Close)
		tt := newTester(t, a.View, 1280, 720)
		tt.Frame()
		waitUI(t, tt, func() bool { return a.connState.Peek() == "online" })
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "nixos-box") && textsHave(tt, "Built-in") })
		saveShot(t, tt, dir, "04-desktop-settings.png", 1280, 720)
	}

	// 5) Remote unreachable (saved active host returns 503) → real
	// Offline card with Retry / Open Settings / Switch to Local.
	{
		var deadCalls atomic.Int64
		var deadOK atomic.Bool // false: saves a real 503 failure
		dead := healthServer(t, &deadCalls, &deadOK, 0)
		defer dead.Close()
		local := shotDaemon(t, "loc-shot-5")
		store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
		h, _ := store.UpsertHost(config.HostConfig{Name: "nixos-box", URL: dead.URL, Token: "tok"})
		_ = store.SetActiveHost(h.ID)
		a := NewApp()
		a.SetConfigStore(store)
		a.SetLocalEndpoint(local.URL, "loc-shot-5")
		a.SetAsync(true)
		a.newWorkCtx()
		t.Cleanup(a.Close)
		tt := newTester(t, a.View, 1280, 720)
		tt.Frame()
		waitUI(t, tt, func() bool { return a.connState.Peek() == "offline" })
		waitUI(t, tt, func() bool { return textsHave(tt, "Switch to Local") })
		saveShot(t, tt, dir, "05-desktop-offline-local.png", 1280, 720)
	}

	// 6) light theme workbench: toggle via the real footer control.
	{
		a, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Toggle theme")
		waitUI(t, tt, func() bool { return !a.darkMode.Peek() })
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/chat.go") })
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		saveShot(t, tt, dir, "06-desktop-light.png", 1280, 720)
	}

	// 7) Appearance & About tab — clicked through from Settings on the
	// authentic Local lifecycle.
	{
		_, _, tt := seedShotApp(t, 1280, 720, false)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Built-in") })
		click(t, tt, "Appearance & About")
		waitUI(t, tt, func() bool { return textsHave(tt, "Font size") })
		saveShot(t, tt, dir, "07-desktop-appearance.png", 1280, 720)
	}

	// 8) Android tablet portrait (wide split, saved LAN host — no Local).
	{
		_, _, tt := seedShotApp(t, 820, 1180, true)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/chat.go") })
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		saveShot(t, tt, dir, "08-tablet-820.png", 820, 1180)
	}

	// 9) Android phone narrow top bar + chat: open the drawer, pick the
	// session through a real click (no Local endpoint on mobile).
	{
		_, _, tt := seedShotApp(t, 390, 844, true)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		saveShot(t, tt, dir, "09-phone-390.png", 390, 844)
	}

	// 10) Android phone real first run — no Local endpoint, View→Start
	// lands in setup and shows the LAN onboarding card.
	{
		a := NewApp()
		a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
		a.SetAsync(true)
		a.newWorkCtx()
		t.Cleanup(a.Close)
		tt := newTester(t, a.View, 390, 844)
		tt.Frame()
		waitUI(t, tt, func() bool { return a.connState.Peek() == "setup" && textsHave(tt, "Connect to amated") })
		saveShot(t, tt, dir, "10-phone-first-run.png", 390, 844)
	}
}
