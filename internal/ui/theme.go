package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Condr design tokens. Values come from crates/condr-gui
// interface_colors.rs over the default GitHub Dark terminal palette
// (#0d1117), and the GitHub Light Default scheme for the light theme.
// See .trellis/research/condr-ui-tokens.md for derivations.
var (
	condrBgDark       = s.Hex("#0d1117")
	condrChromeDark   = s.Hex("#090c10") // bg mixed 32% toward black
	condrPopoverDark  = s.Hex("#25292e") // bg mixed 10% toward white
	condrRaisedDark   = s.Hex("#2c3035") // bg mixed 13% toward white
	condrHoverDark    = s.Hex("#ffffff0e")
	condrSelectedDark = s.Hex("#ffffff17")
	condrBorderDark   = s.Hex("#ffffff18")
	condrInputDark    = s.Hex("#ffffff24")
	condrOverlayDark  = s.Hex("#0000008c")
	condrTextDark     = s.Hex("#eeeeef")
	condrMutedDark    = s.Hex("#949699") // mix(bg, text, 0.60): ≈6.4:1 on bg, ≈4.9:1 on popover
	condrAccentDark   = s.Hex("#58a6ff")
	condrRingDark     = s.Hex("#abacae") // mix(bg, text, 0.70)

	condrBgLight       = s.Hex("#ffffff")
	condrChromeLight   = s.Hex("#ffffff")
	condrPopoverLight  = s.Hex("#ffffff")
	condrRaisedLight   = s.Hex("#f6f6f6") // bg mixed 3.5% toward black
	condrHoverLight    = s.Hex("#0000000c")
	condrSelectedLight = s.Hex("#00000012")
	condrBorderLight   = s.Hex("#00000017")
	condrInputLight    = s.Hex("#00000026")
	condrOverlayLight  = s.Hex("#0000004d")
	condrTextLight     = s.Hex("#1b1b1e")
	condrMutedLight    = s.Hex("#69696b") // mix(bg, text, 0.66): ≈5.4:1 on white
	condrAccentLight   = s.Hex("#0969da")
	condrRingLight     = s.Hex("#5f5f62") // mix(bg, text, 0.70)
)

// Adaptive pairs for surfaces the 20-token palette has no slot for:
// the chrome of sidebars and the title bar, the popover of dialogs,
// the translucent hover/selected washes, the input border, and the
// modal scrim. Elements use these directly with s.Background et al.
var (
	chromeColor   = s.LightDark(condrChromeLight, condrChromeDark)
	popoverColor  = s.LightDark(condrPopoverLight, condrPopoverDark)
	raisedColor   = s.LightDark(condrRaisedLight, condrRaisedDark)
	hoverColor    = s.LightDark(condrHoverLight, condrHoverDark)
	selectedColor = s.LightDark(condrSelectedLight, condrSelectedDark)
	borderColor   = s.LightDark(condrBorderLight, condrBorderDark)
	inputBorder   = s.LightDark(condrInputLight, condrInputDark)
	overlayColor  = s.LightDark(condrOverlayLight, condrOverlayDark)
	ringColor     = s.LightDark(condrRingLight, condrRingDark)
)

// Condr-derived state colors in each mode's range.
var (
	dangerColor  = s.LightDark(s.Hex("#cf222e"), s.Hex("#ff7b72"))
	warningColor = s.LightDark(s.Hex("#8a5c00"), s.Hex("#d29922"))
	successColor = s.LightDark(s.Hex("#116329"), s.Hex("#3fb950"))
	accentColor  = s.LightDark(condrAccentLight, condrAccentDark)

	// inputBorderColor tracks Condr's input.border (#ffffff24 /
	// #00000026); deepTerminalBg/terminalFg pair the Condr terminal
	// surface under tool output and PTY panes (dark in both modes).
	inputBorderColor = s.LightDark(condrInputLight, condrInputDark)
	deepTerminalBg   = s.LightDark(s.Hex("#1f2328"), condrBgDark)
	terminalFg       = s.Hex("#c9d1d9")
)

// condrDarkTheme is the default: the interface framed a shade darker
// than the panes, as Condr draws dark terminal schemes.
func condrDarkTheme() *ui.Theme {
	t := ui.Theme{
		Dark:           true,
		Background:     condrBgDark,
		Surface:        condrRaisedDark,
		SurfaceHover:   condrHoverDark,
		SurfacePressed: condrSelectedDark,
		Border:         condrBorderDark,
		BorderStrong:   condrInputDark,
		Text:           condrTextDark,
		TextMuted:      condrMutedDark, // ≈6.4:1 on bg/chrome, ≈4.9:1 on popover
		Accent:         condrAccentDark,
		AccentHover:    s.Hex("#72b2ff"),
		AccentPressed:  s.Hex("#4f96e0"),
		AccentText:     condrBgDark, // reads better on #58a6ff than the fg
		Danger:         s.Hex("#ff7b72"),
		Warning:        s.Hex("#d29922"),
		Success:        s.Hex("#3fb950"),
		Selection:      s.Hex("#58a6ff4d"), // accent at 30%
		Focus:          condrRingDark,
		Scrollbar:      s.Hex("#ffffff40"),
		ScrollbarWidth: 5,
		Inverse:        condrTextDark,
		InverseText:    condrBgDark,
		Radius:         6,
		FontSize:       14,
	}
	return &t
}

// condrLightTheme mirrors Condr's light derivation: bars of the page's
// own white, faint black washes for hover and borders.
func condrLightTheme() *ui.Theme {
	t := ui.Theme{
		Dark:           false,
		Background:     condrBgLight,
		Surface:        condrRaisedLight,
		SurfaceHover:   condrHoverLight,
		SurfacePressed: condrSelectedLight,
		Border:         condrBorderLight,
		BorderStrong:   condrInputLight,
		Text:           condrTextLight,
		TextMuted:      condrMutedLight, // ≈5.4:1 on white
		Accent:         condrAccentLight,
		AccentHover:    s.Hex("#218bff"),
		AccentPressed:  s.Hex("#0550ae"),
		AccentText:     s.Hex("#ffffff"),
		Danger:         s.Hex("#cf222e"),
		Warning:        s.Hex("#8a5c00"), // GitHub Primer attention dark; ≥4.5:1 on white
		Success:        s.Hex("#116329"),
		Selection:      s.Hex("#0969da4d"),
		Focus:          condrRingLight,
		Scrollbar:      s.Hex("#00000040"),
		ScrollbarWidth: 5,
		Inverse:        condrTextLight,
		InverseText:    condrBgLight,
		Radius:         6,
		FontSize:       14,
	}
	return &t
}
