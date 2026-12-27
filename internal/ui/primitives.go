// Ghost control primitives. Every interactive element in the shell
// that once borrowed ui.Button's default grey box now shares these
// clean, borderless primitives over ui.ButtonBase: zero stray fills,
// zero double borders, one consistent hover / pressed / focus
// behavior, and the theme's disabled dimming.
package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// microMotion is the shared restrained transition for hover, selected
// and press feedback; MyGo's motion setting shortens it when Reduce
// Motion is on.
func microMotion() s.Attr {
	return ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 120 * time.Millisecond},
		Colors:    true,
		Opacity:   true,
	})
}

var (
	// ghostStyle is the default secondary text button: muted label,
	// transparent at rest, a subtle hover wash and pressed sink, the
	// theme's focus ring on keyboard focus.
	ghostStyle = s.Of(
		s.Padding(3, 8), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(5), s.FontSize(13), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	// ghostPillStyle is the quieter inline-action variant used for
	// one-word controls (Show/Hide, Raw, Yes/No, breadcrumbs, soft
	// keys): smaller type, tighter padding.
	ghostPillStyle = s.Of(
		s.Padding(2, 7), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	// ghostIconStyle is the 28×28 icon-only target.
	ghostIconStyle = s.Of(
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	// ghostIconActive is the active-state variant of ghostIconStyle:
	// a soft selected fill, used by the inspector rail, the mode
	// segment and the mobile sheet chooser.
	ghostIconActive = s.Of(ghostIconStyle,
		s.Background(selectedColor), s.TextColor(s.Palette.Text))
	// ghostIconNarrow is the phone top bar's touch target (32 DIP).
	ghostIconNarrow = s.Of(
		s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
)

// refreshGhostStyles rebuilds static ghost control styles after a
// theme switch so hover/pressed washes follow the new scheme.
func refreshGhostStyles() {
	ghostStyle = s.Of(
		s.Padding(3, 8), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(5), s.FontSize(13), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostPillStyle = s.Of(
		s.Padding(2, 7), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostIconStyle = s.Of(
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostIconActive = s.Of(ghostIconStyle,
		s.Background(selectedColor), s.TextColor(s.Palette.Text))
	ghostIconNarrow = s.Of(
		s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
}

// refreshStaticStyles rebuilds every package-level style that captured
// theme colors at init.
func refreshStaticStyles() {
	refreshChromeStyles()
	refreshGhostStyles()
}

// ghostButton is the borderless text button that replaces every
// secondary ui.Button: no default fill, no border, transparent at
// rest, label from the accessible name. The caller chains OnClick,
// Disabled, Tooltip and Style for state variants.
func ghostButton(label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(ghostStyle).Children(func() {
		ui.Text(label).Style(s.SingleLine(true))
	})
}

// ghostPillButton is the tighter inline variant for one-word row
// actions and confirm/cancel pairs.
func ghostPillButton(label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(ghostPillStyle).Children(func() {
		ui.Text(label).Style(s.SingleLine(true))
	})
}

// ghostPillButtonNamed keeps a short visible label while giving the
// control a unique accessible name (e.g. "Connect" / "Connect box").
func ghostPillButtonNamed(label, display string) ui.Element {
	return ui.ButtonBase().Label(label).Style(ghostPillStyle).Children(func() {
		ui.Text(display).Style(s.SingleLine(true))
	})
}

// ghostIconButton is the clean 28×28 icon-only button: transparent
// at rest, hover wash, pressed sink, focus ring. Replaces the old
// ui.Button + iconBtnStyle combo that leaked the default grey box.
func ghostIconButton(ic *ui.SVG, label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(ghostIconStyle).Children(func() {
		ui.Icon(ic).Style(s.Width(16), s.Height(16))
	})
}

// ghostIconButtonNarrow is the 32 DIP phone-bar variant.
func ghostIconButtonNarrow(ic *ui.SVG, label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(ghostIconNarrow).Children(func() {
		ui.Icon(ic).Style(s.Width(15), s.Height(15))
	})
}

// iconButton keeps the existing call sites working: the clean
// ButtonBase-based 28×28 icon button.
func iconButton(ic *ui.SVG, label string) ui.Element {
	return ghostIconButton(ic, label)
}

// borderlessInputStyle strips the theme's own input chrome so the field
// sits inside an already-bordered container (the composer, the
// commit row): transparent background, no border, no radius — the
// container's FocusWithin draws the ring (callers may also chain
// .FocusRing(false) on the element).
func borderlessInputStyle() s.Attr {
	return s.Of(
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Radius(0),
		s.Padding(5, 6),
	)
}

// fieldLabel draws the 11px muted caption dialogs put above each
// input: "Daemon URL", "Token (optional)"…
func fieldLabel(text string) {
	ui.Text(text).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
		s.Padding(0, 0, 2, 0))
}
