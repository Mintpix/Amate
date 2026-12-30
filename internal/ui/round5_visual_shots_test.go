package ui

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

type round5Viewport struct {
	name   string
	width  float32
	height float32
	mobile bool
}

var round5Desktop = round5Viewport{name: "desktop", width: 1280, height: 800}
var round5Phone = round5Viewport{name: "phone", width: 390, height: 600, mobile: true}

func TestRenderRound5NavigationShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for _, theme := range []string{"graphite", "paper"} {
		round5RenderSidebarShot(t, dir, theme, round5Desktop)
		round5RenderSidebarShot(t, dir, theme, round5Phone)
		round5RenderPaletteShot(t, dir, theme, round5Desktop)
		round5RenderPaletteShot(t, dir, theme, round5Phone)
		round5RenderPhoneTopBarShot(t, dir, theme)
	}
}

func round5OpenSession(t *testing.T, theme string, viewport round5Viewport) (*App, *ui.Tester) {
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

func round5RenderSidebarShot(t *testing.T, dir, theme string, viewport round5Viewport) {
	_, tt := round5OpenSession(t, theme, viewport)
	if viewport.mobile {
		openPhoneDrawer(t, tt)
	}
	if viewport.mobile || viewport.width >= 720 {
		if textsHave(tt, "Workspace: Docs") {
			click(t, tt, "Workspace: Docs")
			waitUI(t, tt, func() bool { return !textsHave(tt, "Session: Docs refresh") })
		}
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "Needs you (2)") })
	saveShot(t, tt, dir, "round5-"+theme+"-"+viewport.name+"-sidebar.png", int(viewport.width), int(viewport.height))
}

func round5RenderPaletteShot(t *testing.T, dir, theme string, viewport round5Viewport) {
	_, tt := round5OpenSession(t, theme, viewport)
	tt.Key(ui.Cmd, ui.KeyK)
	waitUI(t, tt, func() bool { return textsHave(tt, "Command palette") })
	focus(t, tt, "Search commands and settings")
	tt.Type("settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Settings: Connections") })
	saveShot(t, tt, dir, "round5-"+theme+"-"+viewport.name+"-palette.png", int(viewport.width), int(viewport.height))
}

func round5RenderPhoneTopBarShot(t *testing.T, dir, theme string) {
	_, tt := round5OpenSession(t, theme, round5Phone)
	for _, label := range []string{"☰", "Chat", "Terminal", "Needs you", "Daemon connection", "Find in conversation", "Inspector"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("390×600 top bar missing %q; texts %q", label, tt.Texts())
		}
	}
	saveShot(t, tt, dir, "round5-"+theme+"-phone-topbar.png", int(round5Phone.width), int(round5Phone.height))
}
