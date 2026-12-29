package ui

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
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
			"bg": sc.Bg, "chrome": sc.Chrome, "popover": sc.Popover, "raised": sc.Raised,
		} {
			if c := contrast(sc.Text, surface); c < 4.5 {
				t.Errorf("%s text on %s: %.2f:1", sc.Key, name, c)
			}
			if c := contrast(sc.Muted, surface); c < 4.5 {
				t.Errorf("%s muted on %s: %.2f:1", sc.Key, name, c)
			}
		}
		for name, c := range map[string]s.Color{
			"accent": sc.Accent, "danger": sc.Danger, "warning": sc.Warning, "success": sc.Success,
		} {
			if x := contrast(c, sc.Bg); x < 3 {
				t.Errorf("%s %s on bg: %.2f:1", sc.Key, name, x)
			}
		}
		if c := contrast(sc.TerminalFg, sc.TerminalBg); c < 4.5 {
			t.Errorf("%s terminal fg on bg: %.2f:1", sc.Key, c)
		}
	}
}

func TestThemeNamesAndLegacyAliases(t *testing.T) {
	if amateLightTheme().Dark || !amateDarkTheme().Dark {
		t.Fatal("legacy theme defeated")
	}
	for _, key := range []string{"graphite", "midnight", "dusk", "amber", "paper"} {
		if _, ok := findThemeScheme(key); !ok {
			t.Fatalf("missing scheme %s", key)
		}
	}
	for _, legacy := range []string{"dark", "light", "github-dark", "github-light"} {
		if _, ok := findThemeScheme(legacy); !ok {
			t.Fatalf("missing legacy alias %s", legacy)
		}
	}
}
