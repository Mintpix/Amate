package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Amate design tokens. Graphite uses #0d1117 as its terminal surface;
// Paper is the light counterpart. See .trellis/research/ui-design-tokens.md
// for derivations.
var (
	darkBg       = s.Hex("#0d1117")
	darkChrome   = s.Hex("#090c10")
	darkPopover  = s.Hex("#1f242c")
	darkRaised   = s.Hex("#161b22")
	darkHover    = s.Hex("#ffffff0e")
	darkSelected = s.Hex("#ffffff17")
	darkBorder   = s.Hex("#ffffff18")
	darkInput    = s.Hex("#ffffff24")
	darkText     = s.Hex("#eeeeef")
	darkMuted    = s.Hex("#9a9c9f") // ≥4.5:1 on bg/chrome/popover/raised
	darkAccent   = s.Hex("#58a6ff")
	darkRing     = s.Hex("#abacae")

	lightBg       = s.Hex("#ffffff")
	lightChrome   = s.Hex("#ffffff")
	lightPopover  = s.Hex("#ffffff")
	lightRaised   = s.Hex("#f6f6f6")
	lightHover    = s.Hex("#0000000c")
	lightSelected = s.Hex("#00000012")
	lightBorder   = s.Hex("#00000017")
	lightInput    = s.Hex("#00000026")
	lightText     = s.Hex("#1b1b1e")
	lightMuted    = s.Hex("#69696b") // ≈5.4:1 on white
	lightAccent   = s.Hex("#0969da")
	lightRing     = s.Hex("#5f5f62")
)

// Theme scheme definitions. Each preset carries a complete surface and
// state set so switching live recolors every chrome, dialog and status
// token.
type themeScheme struct {
	Key           string
	Label         string
	Dark          bool
	Bg            s.Color
	Chrome        s.Color
	Popover       s.Color
	Raised        s.Color
	SegmentTrack  s.Color
	Hover         s.Color
	Selected      s.Color
	Border        s.Color
	Input         s.Color
	Text          s.Color
	Muted         s.Color
	Accent        s.Color
	AccentHover   s.Color
	AccentPressed s.Color
	AccentText    s.Color
	Danger        s.Color
	Warning       s.Color
	Success       s.Color
	Selection     s.Color
	Focus         s.Color
	Scrollbar     s.Color
	TerminalBg    s.Color
	TerminalFg    s.Color
}

func themeSchemeList() []themeScheme {
	return []themeScheme{
		{
			Key: "graphite", Label: "Graphite",
			Dark: true,
			Bg:   darkBg, Chrome: darkChrome, Popover: darkPopover,
			Raised: darkRaised, SegmentTrack: darkChrome, Hover: darkHover, Selected: darkSelected,
			Border: darkBorder, Input: darkInput, Text: darkText,
			Muted: darkMuted, Accent: darkAccent, AccentHover: s.Hex("#72b2ff"),
			AccentPressed: s.Hex("#4f96e0"), AccentText: darkBg,
			Danger: s.Hex("#ff7b72"), Warning: s.Hex("#d29922"), Success: s.Hex("#3fb950"),
			Selection: s.Hex("#58a6ff4d"), Focus: darkRing,
			Scrollbar: s.Hex("#ffffff40"), TerminalBg: darkBg, TerminalFg: s.Hex("#c9d1d9"),
		},
		{
			Key: "midnight", Label: "Midnight",
			Dark: true,
			Bg:   s.Hex("#1a1b26"), Chrome: s.Hex("#16161e"), Popover: s.Hex("#24283b"),
			Raised: s.Hex("#1f2233"), SegmentTrack: s.Hex("#16161e"), Hover: s.Hex("#ffffff0c"), Selected: s.Hex("#ffffff15"),
			Border: s.Hex("#ffffff16"), Input: s.Hex("#ffffff28"), Text: s.Hex("#c0caf5"),
			Muted: s.Hex("#9aa5ce"), Accent: s.Hex("#7aa2f7"), AccentHover: s.Hex("#89b4fa"),
			AccentPressed: s.Hex("#5d7de0"), AccentText: s.Hex("#16161e"),
			Danger: s.Hex("#f7768e"), Warning: s.Hex("#e0af68"), Success: s.Hex("#9ece6a"),
			Selection: s.Hex("#7aa2f74d"), Focus: s.Hex("#c0caf5"),
			Scrollbar: s.Hex("#ffffff40"), TerminalBg: s.Hex("#16161e"), TerminalFg: s.Hex("#c0caf5"),
		},
		{
			Key: "paper", Label: "Paper",
			Dark: false,
			Bg:   lightBg, Chrome: lightChrome, Popover: lightPopover,
			Raised: lightRaised, SegmentTrack: s.Hex("#ededed"), Hover: lightHover, Selected: lightSelected,
			Border: lightBorder, Input: lightInput, Text: lightText,
			Muted: lightMuted, Accent: lightAccent, AccentHover: s.Hex("#218bff"),
			AccentPressed: s.Hex("#0550ae"), AccentText: s.Hex("#ffffff"),
			Danger: s.Hex("#cf222e"), Warning: s.Hex("#8a5c00"), Success: s.Hex("#116329"),
			Selection: s.Hex("#0969da4d"), Focus: lightRing,
			Scrollbar: s.Hex("#00000040"), TerminalBg: s.Hex("#1f2328"), TerminalFg: s.Hex("#c9d1d9"),
		},
		{
			Key: "latte", Label: "Catppuccin Latte",
			Dark: false,
			Bg:   s.Hex("#eff1f5"), Chrome: s.Hex("#e6e9ef"), Popover: s.Hex("#ffffff"),
			Raised: s.Hex("#f5f7fa"), SegmentTrack: s.Hex("#dce0e8"),
			Hover: s.Hex("#4c4f690f"), Selected: s.Hex("#4c4f6917"),
			Border: s.Hex("#4c4f691f"), Input: s.Hex("#4c4f6930"),
			Text: s.Hex("#4c4f69"), Muted: s.Hex("#55586e"),
			Accent: s.Hex("#1758c6"), AccentHover: s.Hex("#1e66f5"),
			AccentPressed: s.Hex("#1348a3"), AccentText: s.Hex("#ffffff"),
			Danger: s.Hex("#c20f39"), Warning: s.Hex("#805000"), Success: s.Hex("#2a6f20"),
			Selection: s.Hex("#1758c64d"), Focus: s.Hex("#55586e"),
			Scrollbar: s.Hex("#4c4f6940"), TerminalBg: s.Hex("#1e2030"), TerminalFg: s.Hex("#cdd6f4"),
		},
	}
}

// Adaptive pairs for surfaces the 20-token palette has no slot for.
// These are reassigned by applyThemeScheme so every theme paints its
// own chrome, popover, raised surface, washes and border.
var (
	chromeColor       = s.LightDark(lightChrome, darkChrome)
	popoverColor      = s.LightDark(lightPopover, darkPopover)
	raisedColor       = s.LightDark(lightRaised, darkRaised)
	segmentTrackColor s.Color
	hoverColor        = s.LightDark(lightHover, darkHover)
	selectedColor     = s.LightDark(lightSelected, darkSelected)
	borderColor       = s.LightDark(lightBorder, darkBorder)
)

// State colors in each mode's range, plus soft tinted washes derived
// from each scheme's semantic hues.
var (
	dangerColor  = s.LightDark(s.Hex("#cf222e"), s.Hex("#ff7b72"))
	warningColor = s.LightDark(s.Hex("#8a5c00"), s.Hex("#d29922"))
	successColor = s.LightDark(s.Hex("#116329"), s.Hex("#3fb950"))

	accentSoftColor  s.Color
	successSoftColor s.Color
	warningSoftColor s.Color
	dangerSoftColor  s.Color

	// inputBorderColor tracks the input border; deepTerminalBg/
	// terminalFg pair the terminal surface under tool output and PTY
	// panes.
	inputBorderColor = s.LightDark(lightInput, darkInput)
	deepTerminalBg   = s.LightDark(s.Hex("#1f2328"), darkBg)
	terminalFg       = s.Hex("#c9d1d9")
)

// Elevation palindrome: quiet shadows shared by cards, lifted pills and
// floating panels. Rebuilt per scheme so dark themes stay soft-black
// and light themes stay light-grey.
var (
	shadowFloating []s.BoxShadow
)

func buildElevation(dark bool) {
	// Inline rows, cards and pills stay flat; only floating panels
	// lift above the page.
	if dark {
		shadowFloating = []s.BoxShadow{
			{Y: 2, Blur: 4, Color: s.RGBA(0, 0, 0, 0.32)},
			{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.30)},
		}
		return
	}
	shadowFloating = []s.BoxShadow{
		{Y: 2, Blur: 4, Color: s.RGBA(0, 0, 0, 0.10)},
		{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.12)},
	}
}

var legacySchemeAliases = map[string]string{
	"dark":             "graphite",
	"github-dark":      "graphite",
	"tokyo-night":      "midnight",
	"dusk":             "midnight",
	"catppuccin-mocha": "midnight",
	"amber":            "graphite",
	"gruvbox-dark":     "graphite",
	"catppuccin-latte": "latte",
	"light":            "paper",
	"github-light":     "paper",
}

func findThemeScheme(key string) (themeScheme, bool) {
	if canonical, ok := legacySchemeAliases[key]; ok {
		key = canonical
	}
	for _, sc := range themeSchemeList() {
		if sc.Key == key {
			return sc, true
		}
	}
	return themeScheme{}, false
}

func (a *App) activeScheme() themeScheme {
	if a != nil {
		if sc, ok := findThemeScheme(a.currentScheme); ok && a.currentScheme != "" {
			return sc
		}
		if a.themeName != nil {
			if sc, ok := findThemeScheme(a.themeName.Peek()); ok {
				return sc
			}
		}
	}
	sc, _ := findThemeScheme("graphite")
	return sc
}

// applyThemeScheme mutates the package-level surface/state colors and
// rebuilds static style variables. The caller bumps themeKey so the
// live view tree re-reads globals and calls Context.SetTheme for
// palette-based controls. Returns false for an unknown key.
func applyThemeScheme(key string) (themeScheme, bool) {
	sc, ok := findThemeScheme(key)
	if !ok {
		sc, _ = findThemeScheme("graphite")
	}
	chromeColor = sc.Chrome
	popoverColor = sc.Popover
	raisedColor = sc.Raised
	segmentTrackColor = sc.SegmentTrack
	hoverColor = sc.Hover
	selectedColor = sc.Selected
	borderColor = sc.Border
	inputBorderColor = sc.Input
	dangerColor = sc.Danger
	warningColor = sc.Warning
	successColor = sc.Success
	deepTerminalBg = sc.TerminalBg
	terminalFg = sc.TerminalFg
	accentSoftColor = sc.Accent.Alpha(0.16)
	successSoftColor = sc.Success.Alpha(0.15)
	warningSoftColor = sc.Warning.Alpha(0.16)
	dangerSoftColor = sc.Danger.Alpha(0.15)
	buildElevation(sc.Dark)
	refreshStaticStyles()
	return sc, ok
}

func themeForScheme(sc themeScheme, density string) *ui.Theme {
	spacing := float32(4)
	switch density {
	case "compact":
		spacing = 3
	case "spacious":
		spacing = 5
	}
	t := ui.Theme{
		Dark:           sc.Dark,
		Background:     sc.Bg,
		Surface:        sc.Raised,
		SurfaceHover:   sc.Hover,
		SurfacePressed: sc.Selected,
		Border:         sc.Border,
		BorderStrong:   sc.Input,
		Text:           sc.Text,
		TextMuted:      sc.Muted,
		Accent:         sc.Accent,
		AccentHover:    sc.AccentHover,
		AccentPressed:  sc.AccentPressed,
		AccentText:     sc.AccentText,
		Danger:         sc.Danger,
		Warning:        sc.Warning,
		Success:        sc.Success,
		Selection:      sc.Selection,
		Focus:          sc.Focus,
		Scrollbar:      sc.Scrollbar,
		ScrollbarWidth: 5,
		Inverse:        sc.Text,
		InverseText:    sc.Bg,
		Radius:         6,
		FontSize:       14,
		Spacing:        spacing,
	}
	return &t
}

// amateDarkTheme is the default Graphite scheme.
func amateDarkTheme() *ui.Theme {
	sc, _ := findThemeScheme("graphite")
	return themeForScheme(sc, "comfortable")
}

// amateLightTheme returns the Paper scheme.
func amateLightTheme() *ui.Theme {
	sc, _ := findThemeScheme("paper")
	return themeForScheme(sc, "comfortable")
}
