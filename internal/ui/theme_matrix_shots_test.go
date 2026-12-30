package ui

import (
	"os"
	"testing"
	"time"
)

func TestRenderThemeMatrixShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for _, scheme := range themeSchemeList() {
		scheme := scheme
		t.Run(scheme.Key, func(t *testing.T) {
			renderThemeDesktopShots(t, dir, scheme)
			renderThemePhoneShots(t, dir, scheme)
		})
	}
}

func renderThemeDesktopShots(t *testing.T, dir string, scheme themeScheme) {
	a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
	a.applyTheme("", scheme.Key)
	tt.Frame()
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Toggle inspector")
	waitUI(t, tt, func() bool { return a.inspector.Peek() == paneGit })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-panels-open.png", 1280, 800)

	click(t, tt, "Toggle sidebar")
	waitUI(t, tt, func() bool { return !a.leftOpen.Peek() })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-sidebar-collapsed.png", 1280, 800)

	click(t, tt, "Toggle inspector")
	waitUI(t, tt, func() bool { return a.inspector.Peek() == paneNone })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-panels-collapsed.png", 1280, 800)

	click(t, tt, "Toggle sidebar")
	waitUI(t, tt, func() bool { return a.leftOpen.Peek() })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-inspector-collapsed.png", 1280, 800)

	click(t, tt, "Toggle inspector")
	waitUI(t, tt, func() bool { return a.inspector.Peek() == paneGit })
	click(t, tt, "Files")
	waitUI(t, tt, func() bool {
		return a.inspector.Peek() == paneFiles && textsHave(tt, "main.go") && textsHave(tt, "Filter files")
	})
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-files.png", 1280, 800)

	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-terminal.png", 1280, 800)

	a.paletteOpen.Set(true)
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Command palette") })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-palette.png", 1280, 800)

	a.paletteOpen.Set(false)
	tt.Frame()
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return textsHave(tt, "Appearance") })
	click(t, tt, "Appearance")
	waitUI(t, tt, func() bool { return textsHave(tt, "Interface font size") })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-desktop-settings-appearance.png", 1280, 800)
}

func renderThemePhoneShots(t *testing.T, dir string, scheme themeScheme) {
	a, _, tt := fullShotSeed(t, 390, 600, true, nil)
	a.applyTheme("", scheme.Key)
	tt.Frame()
	nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-phone-panels-collapsed.png", 390, 600)

	click(t, tt, "☰")
	waitUI(t, tt, func() bool { return a.drawerOpen.Peek() })
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	waitUI(t, tt, func() bool { _, ok := tt.Find("Close"); return ok })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-phone-drawer-open.png", 390, 600)
	click(t, tt, "Close")
	waitUI(t, tt, func() bool { return !a.drawerOpen.Peek() })
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	click(t, tt, "Inspector")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		return a.sheetOpen.Peek()
	})
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-phone-inspector-open.png", 390, 600)
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-phone-files.png", 390, 600)
}
