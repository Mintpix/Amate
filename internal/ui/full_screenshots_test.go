package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

var fullShotEventsRuntime = []protocol.Event{
	{Seq: 600, SessionID: "s-1", Type: protocol.EventUserMessage,
		Text: "Check why the session exited before the first token."},
	{Seq: 601, SessionID: "s-1", Type: protocol.EventStatusChanged,
		Status: protocol.StatusError, Detail: "pi process exited"},
	{Seq: 602, SessionID: "s-1", Type: protocol.EventTurnError, IsError: true,
		Detail: "pi exited: exit status 7\ncommand: /home/pixel/.local/bin/pi --mode rpc\n" +
			"stderr:\nfatal: missing API key for provider deepseek\n" +
			"  at startSession (/opt/pi/dist/cli.js:1421:11)\n" +
			"  at async runRpc (/opt/pi/dist/cli.js:214:5)\n" +
			"Resolved binary and argv are shown above; fix credentials or the override in Settings → Agents."},
}

// shotWriteTerminal paints deterministic scrollback into the active
// pure-Go terminal emulator for headless screenshot scenes.
func shotWriteTerminal(t *testing.T, tt *ui.Tester, ts *TerminalViewState, text string) {
	t.Helper()
	if ts == nil || ts.Emu == nil {
		t.Fatalf("terminal emulator unavailable")
	}
	if _, err := ts.Emu.Write([]byte(text)); err != nil {
		t.Fatalf("terminal write: %v", err)
	}
	ts.Rev.Set(ts.Rev.Peek() + 1)
	tt.Frame()
}

func fullShotSeed(t *testing.T, w, h float32, mobile bool, tweak func(*shotMock)) (*App, *shotMock, *ui.Tester) {
	t.Helper()
	a, m, tt := seedShotApp(t, w, h, mobile)
	if tweak != nil {
		m.mu.Lock()
		tweak(m)
		m.mu.Unlock()
		tt.Frame()
	}
	return a, m, tt
}

func TestRenderFullShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}

	// 1) Runtime diagnostics: command, argv, exit status and metadata in
	// an actionable error card in the chat timeline.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		applyShotEvents(t, a, tt, "s-1", fullShotEventsRuntime...)
		waitUI(t, tt, func() bool { return textsHave(tt, "Resolved binary and argv") })
		saveShot(t, tt, dir, "01-desktop-runtime-diagnostics.png", 1280, 720)
	}

	// 2) Chatbox: long thread scrolled up with the "Scroll to bottom"
	// control and a multiline composer draft.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		tt.Frame()
		tv := a.threadView("s-1")
		tv.ChatScroll.ScrollTo(0, 0)
		tt.Frame()
		tt.Frame()
		a.composer.Set("Review the tool card spacing\nand capture the updated screenshots.")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Scroll to bottom") })
		saveShot(t, tt, dir, "02-desktop-chat-composer-scroll.png", 1280, 720)
	}

	// 3) Terminal workspace shell: context strip with cwd, Copy/Paste/
	// Clear/Restart and a workspace shell tab.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Terminal")
		waitUI(t, tt, func() bool { return textsHave(tt, "Workspace Shell") })
		shotWriteTerminal(t, tt, a.terminalWorkspace("s-1").active(),
			"repo $ git status -sb\r\n## feat/ui-craft...origin/main [ahead 1]\r\n"+
				" M internal/ui/chat.go\r\n M internal/ui/git.go\r\n\r\n"+
				"repo $ go test ./internal/ui\r\nok  \tamate/internal/ui\t0.82s\r\n\r\nrepo $ ")
		saveShot(t, tt, dir, "03-desktop-terminal-workspace-shell.png", 1280, 720)
	}

	// 4) Files inspector: filter, breadcrumbs, copy path and a code
	// preview with a line-number gutter.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/") })
		click(t, tt, "internal/")
		waitUI(t, tt, func() bool { return textsHave(tt, "ui/") })
		click(t, tt, "ui/")
		waitUI(t, tt, func() bool { return textsHave(tt, "chat.go") })
		click(t, tt, "chat.go")
		waitUI(t, tt, func() bool { return textsHave(tt, "Copy path") })
		tt.Frame()
		saveShot(t, tt, dir, "04-desktop-files-code.png", 1280, 720)
	}

	// 5) Files inspector: Markdown preview with source toggle.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, func(m *shotMock) {
			tree := m.fileTrees[""]
			tree.Entries = append(tree.Entries, protocol.FileEntry{Name: "README.md", Path: "README.md", Size: 210})
			m.fileTrees[""] = tree
			m.fileReads["README.md"] = protocol.FileReadResponse{Path: "README.md", Size: 210, LineCount: 7,
				Content: "# Amate Desk\n\nA native LAN workspace for **pi** and **agy**.\n\n" +
					"- Chat, terminal and inspectors\n- Shared clipboard and previews\n"}
		})
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "README.md") })
		click(t, tt, "README.md")
		waitUI(t, tt, func() bool { return textsHave(tt, "Show source") })
		tt.Frame()
		saveShot(t, tt, dir, "05-desktop-files-markdown.png", 1280, 720)
	}

	// 6) Git inspector: mutation notice, clickable row patch and the
	// dismissible patch area.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "internal/ui/git.go") })
		click(t, tt, "Stage internal/ui/git.go")
		waitUI(t, tt, func() bool { return textsHave(tt, "Staged internal/ui/git.go") })
		click(t, tt, "Open patch internal/ui/git.go")
		waitUI(t, tt, func() bool { return textsHave(tt, "Dismiss patch") })
		tt.Frame()
		saveShot(t, tt, dir, "06-desktop-git-notice-patch.png", 1280, 720)
	}

	// 7) Brief inspector: saved list, read view and rendered plan.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Brief")
		waitUI(t, tt, func() bool { return textsHave(tt, "Saved briefs") })
		tt.Frame()
		saveShot(t, tt, dir, "07-desktop-brief-read.png", 1280, 720)
	}

	// 8) Brief inspector: create/edit form with validation feedback.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Brief")
		waitUI(t, tt, func() bool { return textsHave(tt, "New brief") })
		click(t, tt, "New brief")
		tt.Frame()
		focus(t, tt, "Brief title")
		tt.Type("Flagship module parity")
		focus(t, tt, "Brief goal")
		tt.Type("Finish all eight modules and verify end to end")
		focus(t, tt, "Brief plan")
		tt.Type("## Steps\n- Wire runtime diagnostics\n- Polish terminal, files, git and brief")
		focus(t, tt, "Acceptance criteria")
		tt.Type("lint, test, vet and race pass\nscreenshots reviewed")
		tt.Frame()
		saveShot(t, tt, dir, "08-desktop-brief-editor.png", 1280, 720)
	}

	// 9) Settings → Agents: saved confirmation is visible on the same tab.
	{
		_, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		click(t, tt, "Agents")
		typeInto(t, tt, "pi executable override", "/home/pixel/.local/bin/pi")
		click(t, tt, "Save agent paths")
		waitUI(t, tt, func() bool { return textsHave(tt, "Agent paths saved") })
		saveShot(t, tt, dir, "09-desktop-settings-agents-saved.png", 1280, 720)
	}

	// 10) Multi-host Settings → Connections with saved host and local.
	{
		_, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		tt.Frame()
		saveShot(t, tt, dir, "10-desktop-settings-connections.png", 1280, 720)
	}

	// 11) Needs you: multiple pending items for one session stay distinct.
	{
		a, m, tt := fullShotSeed(t, 1280, 720, false, nil)
		m.mu.Lock()
		m.needsYou = append([]protocol.NeedsYouItem{{
			SessionID: "s-1", SessionName: "pi @ amate — UI polish", Agent: protocol.AgentPi,
			Status: protocol.StatusNeedsYou, Reason: "approve file edit",
		}}, m.needsYou...)
		m.mu.Unlock()
		a.refreshNeedsYou(a.connGen, a.backend)
		waitUI(t, tt, func() bool {
			tt.Frame()
			return textsHave(tt, "approve file edit") && textsHave(tt, "tool approval")
		})
		click(t, tt, "Session: pi @ amate — UI polish")
		tt.Frame()
		saveShot(t, tt, dir, "11-desktop-needs-you-multi.png", 1280, 720)
	}

	// Tablet: workbench with sidebar, chat and files inspector.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
		click(t, tt, "main.go")
		waitUI(t, tt, func() bool {
			f := a.views["s-1"].Files.File.Get()
			return f != nil && f.Size == 214 && textsHave(tt, "Copy path")
		})
		tt.Frame()
		saveShot(t, tt, dir, "12-tablet-workbench-files.png", 1024, 768)
	}

	// Tablet: Brief read view and tab rail.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		click(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
		click(t, tt, "Brief")
		waitUI(t, tt, func() bool { return textsHave(tt, "Saved briefs") })
		tt.Frame()
		saveShot(t, tt, dir, "13-tablet-brief.png", 1024, 768)
	}

	// Tablet: agy PTY terminal with its context strip.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		click(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
		click(t, tt, "Terminal")
		waitUI(t, tt, func() bool { return textsHave(tt, "agy session PTY") })
		shotWriteTerminal(t, tt, a.terminalWorkspace("s-2").active(),
			"Welcome to Antigravity CLI\r\n\r\n> Update the onboarding docs\r\n"+
				"Scanning docs/ and rewriting the quickstart section...\r\n"+
				"  edit docs/quickstart.md  (+18 -4)\r\n"+
				"  edit docs/README.md       (+6 -1)\r\n\r\n"+
				"Updated 2 files. Ready for review.\r\n\r\ndocs $ ")
		saveShot(t, tt, dir, "14-tablet-terminal-agy.png", 1024, 768)
	}

	// Phone: drawer with multiple Needs you items.
	{
		a, m, tt := fullShotSeed(t, 390, 844, true, nil)
		m.mu.Lock()
		m.needsYou = append([]protocol.NeedsYouItem{{
			SessionID: "s-1", SessionName: "pi @ amate — UI polish", Agent: protocol.AgentPi,
			Status: protocol.StatusNeedsYou, Reason: "approve file edit",
		}}, m.needsYou...)
		m.mu.Unlock()
		a.refreshNeedsYou(a.connGen, a.backend)
		waitUI(t, tt, func() bool {
			tt.Frame()
			return len(a.needsYou.Peek()) == 3
		})
		openPhoneDrawer(t, tt)
		waitUI(t, tt, func() bool { return textsHave(tt, "approve file edit") })
		tt.Frame()
		saveShot(t, tt, dir, "15-phone-drawer-needs.png", 390, 844)
	}

	// Phone: chat composer with multiline draft and pending Q&A.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		a.composer.Set("Line one\nLine two (Shift+Enter)")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Message") })
		tt.Frame()
		saveShot(t, tt, dir, "16-phone-chat-composer.png", 390, 844)
	}

	// Phone: terminal workspace with context actions.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Terminal")
		waitUI(t, tt, func() bool { return textsHave(tt, "Workspace Shell") })
		shotWriteTerminal(t, tt, a.terminalWorkspace("s-1").active(),
			"repo $ go test ./internal/ui\r\nok  \tamate/internal/ui\t0.82s\r\n\r\nrepo $ ")
		saveShot(t, tt, dir, "17-phone-terminal.png", 390, 844)
	}

	// Phone: inspector sheet showing the Files tree.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Inspector")
		waitUI(t, tt, func() bool {
			tt.Advance(100 * time.Millisecond)
			_, ok := tt.Find("Files")
			return ok
		})
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
		tt.Frame()
		saveShot(t, tt, dir, "18-phone-inspector-files.png", 390, 844)
	}

	// Phone: inspector sheet showing the Brief read view.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: agy @ workspace-docs")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
		click(t, tt, "Inspector")
		waitUI(t, tt, func() bool {
			tt.Advance(100 * time.Millisecond)
			_, ok := tt.Find("Brief")
			return ok
		})
		click(t, tt, "Brief")
		waitUI(t, tt, func() bool { return textsHave(tt, "Saved briefs") })
		tt.Frame()
		saveShot(t, tt, dir, "19-phone-inspector-brief.png", 390, 844)
	}

	// Phone: Settings horizontal section nav at 390 DIP.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneDrawer(t, tt)
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		for range 3 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
		saveShot(t, tt, dir, "20-phone-settings-nav.png", 390, 844)
		_ = a
	}
}

// renderAboutUpdateShot captures About with an available update, the
// rollback notice and the title-bar update pill.
func renderAboutUpdateShot(t *testing.T, dir string) {
	t.Helper()
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	a.SetUpdater(&fakeUpdater{
		rolledBack: "0.2.11",
		info: &UpdateInfo{Version: "9.9.9", Notes: "Faster startup and smoother streaming.",
			ReleaseURL: "https://example.test/v9.9.9", CanInstall: true},
	})
	tt.Frame()
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
	click(t, tt, "About")
	waitUI(t, tt, func() bool { return textsHave(tt, "Updates") })
	scrollSettingsToLabel(t, tt, "Check for updates")
	click(t, tt, "Check for updates")
	waitUI(t, tt, func() bool {
		return a.updateState.Peek() == "available" && textsHave(tt, "Update available: v9.9.9")
	})
	scrollSettingsToLabel(t, tt, "Download & install")
	tt.Frame()
	saveShot(t, tt, dir, "47-desktop-settings-about-update.png", 1280, 800)
}

// TestRenderSettingsV0210Shots renders the v0.2.10 settings center and
// micro-interaction states across desktop, tablet and phone.
func TestRenderSettingsV0210Shots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	openDesktopSection := func(tt *ui.Tester, tab, expect string) {
		t.Helper()
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		if tab != "Connections" {
			click(t, tt, tab)
		}
		waitUI(t, tt, func() bool { return textsHave(tt, expect) })
	}
	// 21) Connections: active Local plus a saved LAN host with a Test
	// result showing latency.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, func(m *shotMock) {
			m.hostInfo.Warnings = []string{"pi: configured shim detail"}
		})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)
		store := a.cfg()
		h, _ := store.UpsertHost(config.HostConfig{Name: "studio-pc", URL: srv.URL, Token: "tok"})
		_ = store.SetActiveHost(h.ID)
		a.reloadHosts()
		openDesktopSection(tt, "Connections", "studio-pc")
		click(t, tt, "Test studio-pc")
		waitUI(t, tt, func() bool { return textsHave(tt, "studio-pc: Connected") })
		tt.Frame()
		saveShot(t, tt, dir, "21-desktop-settings-connections-saved.png", 1280, 800)
	}
	// 22) Appearance: all five themes with swatches, font, density, code
	// font, and Reduce Motion.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		openDesktopSection(tt, "Appearance", "Theme: GitHub Dark")
		click(t, tt, "Increase code font")
		click(t, tt, "Spacious")
		click(t, tt, "Reduce motion")
		waitUI(t, tt, func() bool {
			return a.codeFontSel.Peek() == 14 && a.density == "spacious" && a.reduceMotion.Peek()
		})
		tt.Frame()
		saveShot(t, tt, dir, "22-desktop-settings-appearance.png", 1280, 800)
	}
	// 23) Agents: detection, overrides, defaults and cwd policy.
	{
		a, _, tt := fullShotSeed(t, 1280, 900, false, nil)
		openDesktopSection(tt, "Agents", "Default working directory")
		if got := a.hostInfo.Peek(); got.PiPath != "/home/pixel/.local/bin/pi" {
			t.Fatalf("agents host info = %+v", got)
		}
		tt.Frame()
		saveShot(t, tt, dir, "23-desktop-settings-agents.png", 1280, 900)
	}
	// 24) Chat & Composer preferences.
	{
		_, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		openDesktopSection(tt, "Chat & Composer", "Send shortcut")
		tt.Frame()
		saveShot(t, tt, dir, "24-desktop-settings-chat.png", 1280, 800)
	}
	// 25) Shortcuts cheat sheet.
	{
		_, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		openDesktopSection(tt, "Shortcuts", "Keyboard shortcuts")
		tt.Frame()
		saveShot(t, tt, dir, "25-desktop-settings-shortcuts.png", 1280, 800)
	}
	// 26) About with the double-confirmation reset prompt visible.
	{
		_, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		openDesktopSection(tt, "About", "Reset preferences")
		click(t, tt, "Restore defaults")
		waitUI(t, tt, func() bool { return textsHave(tt, "Confirm reset") })
		tt.Frame()
		saveShot(t, tt, dir, "26-desktop-settings-about-reset.png", 1280, 800)
	}
	// 47) About with an available update and title-bar update pill.
	renderAboutUpdateShot(t, dir)
	// 27) Chat live status strip with breathing dots and Copied feedback.
	{
		a, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		th := resetShotThread(a, "s-1")
		th.ApplyEvent(protocol.Event{Seq: 700, SessionID: "s-1", Type: protocol.EventUserMessage,
			Text: "Summarize the UI polish for the release notes."})
		th.ApplyEvent(protocol.Event{Seq: 701, SessionID: "s-1", Type: protocol.EventTextDone,
			Text: "The tool card, composer and inspector now share one clean visual language."})
		th.ApplyEvent(protocol.Event{Seq: 702, SessionID: "s-1", Type: protocol.EventStatusChanged,
			Status: protocol.StatusRunning})
		th.ApplyEvent(protocol.Event{Seq: 703, SessionID: "s-1", Type: protocol.EventStatusChanged,
			Detail: "LSP ✓ · index ready · magpie worker"})
		a.syncThreadByID("s-1")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "index ready") })
		click(t, tt, "Copy")
		waitUI(t, tt, func() bool { return textsHave(tt, "Copied") })
		tt.Frame()
		saveShot(t, tt, dir, "27-desktop-chat-running-copied.png", 1280, 720)
	}
	// Tablet settings: Appearance and Chat & Composer.
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "Appearance", "Theme: GitHub Dark")
		tt.Frame()
		saveShot(t, tt, dir, "28-tablet-settings-appearance.png", 1024, 768)
	}
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "Chat & Composer", "Send shortcut")
		tt.Frame()
		saveShot(t, tt, dir, "29-tablet-settings-chat.png", 1024, 768)
	}
	// Phone settings across every new section, navigated by real taps.
	phoneSection := func(tabIndex int, tabLabel, expect, name string) {
		t.Helper()
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneSettings(t, tt)
		if tabIndex != 0 {
			click(t, tt, tabLabel)
		}
		waitUI(t, tt, func() bool {
			tt.Frame()
			return a.settingsTab.Peek() == tabIndex && textsHave(tt, expect)
		})
		for range 3 {
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
		}
		saveShot(t, tt, dir, name, 390, 844)
	}
	phoneSection(0, "Connections", "Saved hosts", "30-phone-settings-connections.png")
	phoneSection(1, "Appearance", "Theme: GitHub Dark", "31-phone-settings-appearance.png")
	phoneSection(2, "Agents", "Default working directory", "32-phone-settings-agents.png")
	phoneSection(3, "Chat & Composer", "Send shortcut", "33-phone-settings-chat.png")
	phoneSection(4, "Sidebar", "Group sessions by Workspace", "34-phone-settings-sidebar.png")
	phoneSection(5, "Shortcuts", "Keyboard shortcuts", "35-phone-settings-shortcuts.png")
	phoneSection(6, "About", "Reset preferences", "36-phone-settings-about.png")
	// 37) Desktop Sidebar settings.
	{
		_, _, tt := fullShotSeed(t, 1280, 720, false, nil)
		openDesktopSection(tt, "Sidebar", "Group sessions by Workspace")
		tt.Frame()
		saveShot(t, tt, dir, "37-desktop-settings-sidebar.png", 1280, 720)
	}
	// 38) Tablet Connections with saved host latency.
	{
		a, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)
		store := a.cfg()
		h, _ := store.UpsertHost(config.HostConfig{Name: "studio-pc", URL: srv.URL, Token: "tok"})
		_ = store.SetActiveHost(h.ID)
		a.reloadHosts()
		openDesktopSection(tt, "Connections", "studio-pc")
		click(t, tt, "Test studio-pc")
		waitUI(t, tt, func() bool { return textsHave(tt, "studio-pc: Connected") })
		tt.Frame()
		saveShot(t, tt, dir, "38-tablet-settings-connections-saved.png", 1024, 768)
	}
	// 39) Tablet Agents.
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "Agents", "Default working directory")
		tt.Frame()
		saveShot(t, tt, dir, "39-tablet-settings-agents.png", 1024, 768)
	}
	// 40) Tablet Sidebar.
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "Sidebar", "Group sessions by Workspace")
		tt.Frame()
		saveShot(t, tt, dir, "40-tablet-settings-sidebar.png", 1024, 768)
	}
	// 41) Tablet Shortcuts.
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "Shortcuts", "Keyboard shortcuts")
		tt.Frame()
		saveShot(t, tt, dir, "41-tablet-settings-shortcuts.png", 1024, 768)
	}
	// 42) Tablet About.
	{
		_, _, tt := fullShotSeed(t, 1024, 768, false, nil)
		openDesktopSection(tt, "About", "Reset preferences")
		tt.Frame()
		saveShot(t, tt, dir, "42-tablet-settings-about.png", 1024, 768)
	}
	// 43) Phone stress: 18 DIP interface font + Spacious density chosen
	// through the real controls, persisted in the config store.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		openPhoneSettings(t, tt)
		click(t, tt, "Appearance")
		waitUI(t, tt, func() bool {
			tt.Frame()
			return a.settingsTab.Peek() == 1 && textsHave(tt, "Theme: GitHub Dark")
		})
		click(t, tt, "Spacious")
		waitUI(t, tt, func() bool {
			return a.densitySel.Peek() == 2 && a.density == "spacious" &&
				a.cfg().Density() == "spacious"
		})
		click(t, tt, "18")
		waitUI(t, tt, func() bool {
			return a.fontSel.Peek() == 6 && a.fontSizeSel.Peek() == 18 &&
				a.cfg().FontSize() == 18
		})
		for range 3 {
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
		}
		saveShot(t, tt, dir, "43-phone-settings-font18-spacious.png", 390, 844)
		scrollSettingsToBottom(t, tt)
		tt.Frame()
		saveShot(t, tt, dir, "44-phone-settings-font18-spacious-lower.png", 390, 844)
	}
	// 45) Light scheme desktop Appearance: verifies paper canvas, white
	// elevated cards, soft semantic tints and shadow restraint.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		openDesktopSection(tt, "Appearance", "Theme: GitHub Dark")
		click(t, tt, "Theme: GitHub Light")
		waitUI(t, tt, func() bool {
			return a.currentScheme == "github-light" && textsHave(tt, "Theme: GitHub Light")
		})
		tt.Frame()
		saveShot(t, tt, dir, "45-desktop-light-settings-appearance.png", 1280, 800)
	}
	// 46) Light scheme phone chat with approval bar and composer.
	{
		a, _, tt := fullShotSeed(t, 390, 844, true, nil)
		a.applyTheme("github-light", "github-light")
		tt.Frame()
		openPhoneDrawer(t, tt)
		clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		tt.Frame()
		saveShot(t, tt, dir, "46-phone-light-chat.png", 390, 844)
	}
}
