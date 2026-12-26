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

// TestCondrTokenContrast checks the actual theme structs keep WCAG
// ≥4.5:1 for text/muted on the surfaces they draw on, the legible()
// contract Condr's mix+legible derivation promises.
func TestCondrTokenContrast(t *testing.T) {
	dk := condrDarkTheme()
	lt := condrLightTheme()
	for name, surface := range map[string]s.Color{
		"bg": dk.Background, "chrome": condrChromeDark,
		"popover": condrPopoverDark, "raised": condrRaisedDark,
	} {
		if c := contrast(dk.Text, surface); c < 4.5 {
			t.Fatalf("dark text on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	for name, surface := range map[string]s.Color{
		"bg": dk.Background, "chrome": condrChromeDark, "popover": condrPopoverDark,
	} {
		if c := contrast(dk.TextMuted, surface); c < 4.5 {
			t.Fatalf("dark muted on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	for name, surface := range map[string]s.Color{
		"bg": lt.Background, "chrome": condrChromeLight, "raised": condrRaisedLight,
	} {
		if c := contrast(lt.Text, surface); c < 4.5 {
			t.Fatalf("light text on %s: %.2f:1 < 4.5:1", name, c)
		}
		if c := contrast(lt.TextMuted, surface); c < 4.5 {
			t.Fatalf("light muted on %s: %.2f:1 < 4.5:1", name, c)
		}
	}
	// State colors read on the surfaces they badge.
	if c := contrast(dk.Danger, condrRaisedDark); c < 4.5 {
		t.Fatalf("dark danger on raised: %.2f:1", c)
	}
	if c := contrast(dk.Success, condrRaisedDark); c < 4.5 {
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
	// Terminal foreground on the Condr terminal surface (dark pane).
	if c := contrast(terminalFg, condrBgDark); c < 4.5 {
		t.Fatalf("terminal fg on bg: %.2f:1", c)
	}
}
