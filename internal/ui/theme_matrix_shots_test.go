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
	click(t, tt, "Files")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "main.go") && textsHave(tt, "Filter files")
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
	click(t, tt, "Inspector")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		_, ok := tt.Find("Files")
		return ok
	})
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
	saveShot(t, tt, dir, "theme-"+scheme.Key+"-phone-files.png", 390, 600)
}
