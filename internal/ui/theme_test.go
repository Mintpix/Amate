package ui

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	mygoui "github.com/egoist/mygo/ui"
)

// relLum is WCAG relative luminance of an opaque sRGB color.
func relLum(c s.Color) float64 {
	f := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
}

func contrast(fg, bg s.Color) float64 {
	l1 := relLum(fg)
	l2 := relLum(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// TestAmateTokenContrast checks the actual theme structs keep WCAG
// ≥4.5:1 for text/muted on the surfaces they draw on, the legible()
// contract the mix+legible derivation promises.
func TestAmateTokenContrast(t *testing.T) {
	dk := amateDarkTheme()
	lt := amateLightTheme()
	for name, surface := range map[string]s.Color{
		"bg": dk.Background, "chrome": darkChrome,
		"popover": darkPopover, "raised": darkRaised,
	} {
		if c := contrast(dk.Text, surface); c < 4.5 {
			t.Fatalf("dark text on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	for name, surface := range map[string]s.Color{
		"bg": dk.Background, "chrome": darkChrome, "popover": darkPopover,
	} {
		if c := contrast(dk.TextMuted, surface); c < 4.5 {
			t.Fatalf("dark muted on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	for name, surface := range map[string]s.Color{
		"bg": lt.Background, "chrome": lightChrome, "raised": lightRaised,
	} {
		if c := contrast(lt.Text, surface); c < 4.5 {
			t.Fatalf("light text on %s: %.2f:1 < 4.5:1", name, c)
		}
		if c := contrast(lt.TextMuted, surface); c < 4.5 {
			t.Fatalf("light muted on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	// State colors read on the surfaces they badge.
	if c := contrast(dk.Danger, darkRaised); c < 4.5 {
		t.Fatalf("dark danger on raised: %.2f:1", c)
	}
	if c := contrast(dk.Success, darkRaised); c < 4.5 {
		t.Fatalf("dark success on raised: %.2f:1", c)
	}
	if c := contrast(dk.Accent, dk.Background); c < 4.5 {
		t.Fatalf("dark accent on bg: %.2f:1", c)
	}
	for name, c := range map[string]s.Color{
		"danger":  lt.Danger,
		"warning": lt.Warning,
		"success": lt.Success,
		"accent":  lt.Accent,
	} {
		if x := contrast(c, lt.Background); x < 4.5 {
			t.Fatalf("light %s on white: %.2f:1 < 4.5:1", name, x)
		}
	}
	// Terminal foreground on the terminal surface (dark pane).
	if c := contrast(terminalFg, darkBg); c < 4.5 {
		t.Fatalf("terminal fg on bg: %.2f:1", c)
	}
}

// Every selectable scheme keeps readable text/muted text on all four
// main surfaces, and accent/state colors on the page background.
func TestAllThemeSchemesContrast(t *testing.T) {
	for _, sc := range themeSchemeList() {
		for name, surface := range map[string]s.Color{
			"bg": sc.Bg, "chrome": sc.Chrome, "popover": sc.Popover,
			"raised": sc.Raised, "segment track": sc.SegmentTrack,
		} {
			if c := contrast(sc.Text, surface); c < 4.5 {
				t.Errorf("%s text on %s: %.2f:1", sc.Key, name, c)
			}
			if c := contrast(sc.Muted, surface); c < 4.5 {
				t.Errorf("%s muted on %s: %.2f:1", sc.Key, name, c)
			}
		}
		for surfaceName, surface := range map[string]s.Color{
			"bg": sc.Bg, "raised": sc.Raised, "popover": sc.Popover,
		} {
			for name, c := range map[string]s.Color{
				"accent": sc.Accent, "danger": sc.Danger, "warning": sc.Warning, "success": sc.Success,
			} {
				if x := contrast(c, surface); x < 3 {
					t.Errorf("%s %s on %s: %.2f:1", sc.Key, name, surfaceName, x)
				}
			}
		}
		if sc.Dark {
			surfaces := []struct {
				name  string
				color s.Color
			}{
				{"chrome", sc.Chrome}, {"background", sc.Bg},
				{"raised", sc.Raised}, {"popover", sc.Popover},
			}
			for i := 1; i < len(surfaces); i++ {
				if relLum(surfaces[i-1].color) >= relLum(surfaces[i].color) {
					t.Errorf("%s surface ladder is not rising from %s to %s", sc.Key, surfaces[i-1].name, surfaces[i].name)
				}
			}
		} else if relLum(sc.SegmentTrack) >= relLum(sc.Raised) {
			t.Errorf("%s segment track should recede below raised surfaces", sc.Key)
		}
		if c := contrast(sc.AccentText, sc.Danger); c < 4.5 {
			t.Errorf("%s danger button text on fill: %.2f:1 < 4.5:1", sc.Key, c)
		}
		if c := contrast(sc.TerminalFg, sc.TerminalBg); c < 4.5 {
			t.Errorf("%s terminal fg on bg: %.2f:1", sc.Key, c)
		}
		if sc.Key == "latte" {
			assertLatteTextAndButtonContrast(t, sc)
		}
	}
}

func assertLatteTextAndButtonContrast(t *testing.T, sc themeScheme) {
	t.Helper()
	for name, foreground := range map[string]s.Color{
		"text": sc.Text, "muted": sc.Muted, "accent": sc.Accent,
		"danger": sc.Danger, "warning": sc.Warning, "success": sc.Success,
	} {
		for surfaceName, surface := range map[string]s.Color{
			"background": sc.Bg, "chrome": sc.Chrome, "raised": sc.Raised,
			"popover": sc.Popover, "segment track": sc.SegmentTrack,
		} {
			if c := contrast(foreground, surface); c < 4.5 {
				t.Errorf("latte %s on %s: %.2f:1 < 4.5:1", name, surfaceName, c)
			}
		}
	}
	for name, fill := range map[string]s.Color{
		"accent": sc.Accent, "accent hover": sc.AccentHover,
		"accent pressed": sc.AccentPressed, "danger": sc.Danger,
	} {
		if c := contrast(sc.AccentText, fill); c < 4.5 {
			t.Errorf("latte button text on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
}

func TestThemeNamesAndLegacyAliases(t *testing.T) {
	if amateLightTheme().Dark || !amateDarkTheme().Dark {
		t.Fatal("legacy theme defeated")
	}
	wantSchemes := []string{"graphite", "midnight", "paper", "latte"}
	gotSchemes := themeSchemeList()
	if len(gotSchemes) != len(wantSchemes) {
		t.Fatalf("selectable theme count = %d, want %d", len(gotSchemes), len(wantSchemes))
	}
	for i, want := range wantSchemes {
		if gotSchemes[i].Key != want {
			t.Fatalf("theme[%d] = %q, want %q", i, gotSchemes[i].Key, want)
		}
	}
	aliases := map[string]string{
		"dark": "graphite", "github-dark": "graphite", "amber": "graphite", "gruvbox-dark": "graphite",
		"tokyo-night": "midnight", "dusk": "midnight", "catppuccin-mocha": "midnight",
		"light": "paper", "github-light": "paper", "catppuccin-latte": "latte",
	}
	for key, want := range aliases {
		scheme, ok := findThemeScheme(key)
		if !ok || scheme.Key != want {
			t.Fatalf("legacy key %q resolved to %q ok=%v, want %q", key, scheme.Key, ok, want)
		}
	}
}

func TestCatppuccinLattePalette(t *testing.T) {
	sc, ok := findThemeScheme("latte")
	if !ok {
		t.Fatal("latte scheme missing")
	}
	if sc.Label != "Catppuccin Latte" || sc.Dark ||
		sc.Bg != s.Hex("#eff1f5") || sc.Chrome != s.Hex("#e6e9ef") ||
		sc.SegmentTrack != s.Hex("#dce0e8") || sc.Text != s.Hex("#4c4f69") ||
		sc.Accent != s.Hex("#1758c6") || sc.Danger != s.Hex("#c20f39") {
		t.Fatalf("Latte palette mismatch: %+v", sc)
	}
}

func TestActiveSchemeResolution(t *testing.T) {
	if got := (*App)(nil).activeScheme(); got.Key != "graphite" {
		t.Fatalf("nil App scheme = %q, want graphite", got.Key)
	}
	a := &App{currentScheme: "paper", themeName: mygoui.NewSignal("amber")}
	if got := a.activeScheme(); got.Key != "paper" {
		t.Fatalf("current scheme = %q, want paper", got.Key)
	}
	a.currentScheme = ""
	if got := a.activeScheme(); got.Key != "graphite" {
		t.Fatalf("legacy signal scheme = %q, want graphite", got.Key)
	}
	a.themeName.Set("unknown")
	if got := a.activeScheme(); got.Key != "graphite" {
		t.Fatalf("unknown scheme fallback = %q, want graphite", got.Key)
	}
}

func TestMarkdownThemeUsesActiveScheme(t *testing.T) {
	for _, sc := range themeSchemeList() {
		th := (&App{currentScheme: sc.Key}).buildMarkdownTheme()
		if th.Text != sc.Text || th.Muted != sc.Muted || th.Link != sc.Accent ||
			th.CodeBlockBackground != sc.Raised || th.CodeBlockBorder != sc.Border {
			t.Errorf("%s Markdown theme did not use active scheme: %+v", sc.Key, th)
		}
	}
}
