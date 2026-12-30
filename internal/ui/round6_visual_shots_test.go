package ui

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

type round6Viewport struct {
	name   string
	width  float32
	height float32
	mobile bool
}

var round6Desktop = round6Viewport{name: "desktop", width: 1280, height: 800}
var round6Phone = round6Viewport{name: "phone", width: 390, height: 600, mobile: true}

func TestRenderRound6TerminalShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for _, theme := range []string{"graphite", "paper"} {
		theme := theme
		t.Run(theme, func(t *testing.T) {
			round6RenderDesktopActions(t, dir, theme)
			round6RenderDesktopSplitFind(t, dir, theme)
			round6RenderDesktopGraphicsIME(t, dir, theme)
			round6RenderPhoneActions(t, dir, theme)
			round6RenderPhoneCtrlIME(t, dir, theme)
		})
	}
	round6RenderDesktopHandoff(t, dir)
	round6RenderPhoneHandoffFailure(t, dir)
	round6RenderChatHandoff(t, dir, round6Desktop, "graphite")
	round6RenderChatHandoff(t, dir, round6Phone, "paper")
}

func round6OpenSession(t *testing.T, theme string, viewport round6Viewport) (*App, *ui.Tester) {
	t.Helper()
	a, _, tt := seedShotApp(t, viewport.width, viewport.height, viewport.mobile)
	if theme != a.currentScheme {
		a.applyTheme("", theme)
		tt.Frame()
	}
	if viewport.mobile {
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	} else {
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	}
	return a, tt
}

func round6OpenTerminal(t *testing.T, theme string, viewport round6Viewport, addShell bool) (*App, *ui.Tester) {
	t.Helper()
	a, tt := round6OpenSession(t, theme, viewport)
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	if addShell {
		click(t, tt, "+ Shell")
		waitUI(t, tt, func() bool { return len(a.terminalWorkspace("s-1").Tabs.Peek()) == 2 })
	}
	return a, tt
}

func round6RenderDesktopActions(t *testing.T, dir, theme string) {
	a, tt := round6OpenTerminal(t, theme, round6Desktop, true)
	a.terminalWorkspace("s-1").MenuOpen.Set(true)
	tt.Frame()
	saveShot(t, tt, dir, "round6-"+theme+"-desktop-terminal-actions.png", 1280, 800)
}

func round6RenderDesktopSplitFind(t *testing.T, dir, theme string) {
	a, tt := round6OpenTerminal(t, theme, round6Desktop, true)
	ws := a.terminalWorkspace("s-1")
	ws.Split.Set(true)
	ts := ws.active()
	shotWriteTerminal(t, tt, ts, "repo $ go test ./internal/ui\r\nok  amate/internal/ui  0.82s\r\nrepo $ ")
	ts.FindQuery.Set("go")
	ts.FindOpen.Set(true)
	a.terminalFindStep(ts, 1)
	ws.MenuOpen.Set(true)
	tt.Frame()
	saveShot(t, tt, dir, "round6-"+theme+"-desktop-terminal-split-find.png", 1280, 800)
}

func round6RenderDesktopGraphicsIME(t *testing.T, dir, theme string) {
	a, tt := round6OpenTerminal(t, theme, round6Desktop, false)
	ts := a.terminalWorkspace("s-1").active()
	shotWriteTerminal(t, tt, ts, "repo $ printf 'terminal graphics and IME'\r\n")
	seq := "\x1b]1337;File=inline=1:" + nodeShotPNG(t) + "\x1b\\"
	shotWriteTerminal(t, tt, ts, seq)
	ts.Preedit.Set("henkan: 你好")
	tt.Frame()
	saveShot(t, tt, dir, "round6-"+theme+"-desktop-terminal-graphics-ime.png", 1280, 800)
}

func round6RenderPhoneActions(t *testing.T, dir, theme string) {
	a, tt := round6OpenTerminal(t, theme, round6Phone, true)
	a.terminalWorkspace("s-1").MenuOpen.Set(true)
	tt.Frame()
	saveShot(t, tt, dir, "round6-"+theme+"-phone-terminal-actions.png", 390, 600)
}

func round6RenderPhoneCtrlIME(t *testing.T, dir, theme string) {
	a, tt := round6OpenTerminal(t, theme, round6Phone, false)
	ts := a.terminalWorkspace("s-1").active()
	shotWriteTerminal(t, tt, ts, "pi $ git status --short\r\n M internal/ui/term.go\r\npi $ ")
	ts.CtrlSticky.Set(true)
	ts.Preedit.Set("henkan: 你好")
	tt.Frame()
	saveShot(t, tt, dir, "round6-"+theme+"-phone-terminal-ctrl-ime.png", 390, 600)
	ctrl, ok := tt.Find("Ctrl")
	if !ok {
		t.Fatal("Ctrl soft key missing before horizontal scroll")
	}
	tt.Scroll(ui.Point{X: 380, Y: ctrl.Y + ctrl.H/2}, 900, 0)
	tt.Frame()
	assertTerminalTargetBounds(t, tt, "Backspace", 390, 600, false)
	saveShot(t, tt, dir, "round6-"+theme+"-phone-terminal-softkeys-end.png", 390, 600)
}

func round6RenderDesktopHandoff(t *testing.T, dir string) {
	a, tt := round6OpenTerminal(t, "graphite", round6Desktop, false)
	a.handoff.Set(handoffStatus{Active: true, Direction: HandoffToChat, Phase: "negotiating"})
	tt.Frame()
	saveShot(t, tt, dir, "round6-graphite-desktop-terminal-handoff-negotiating.png", 1280, 800)
}

func round6RenderPhoneHandoffFailure(t *testing.T, dir string) {
	a, tt := round6OpenTerminal(t, "paper", round6Phone, false)
	a.handoff.Set(handoffStatus{Direction: HandoffToTerminal, Phase: "failed", Err: "could not start terminal"})
	tt.Frame()
	saveShot(t, tt, dir, "round6-paper-phone-terminal-handoff-failed.png", 390, 600)
}

func round6RenderChatHandoff(t *testing.T, dir string, viewport round6Viewport, theme string) {
	_, tt := round6OpenSession(t, theme, viewport)
	waitUI(t, tt, func() bool { return textsHave(tt, "Hand off to terminal") })
	name := "round6-" + theme + "-" + viewport.name + "-chat-handoff.png"
	saveShot(t, tt, dir, name, int(viewport.width), int(viewport.height))
}
