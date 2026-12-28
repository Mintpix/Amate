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
		s.Padding(4, 9), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(5), s.FontSize(13), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	// ghostPillStyle is the quieter inline-action variant used for
	// one-word controls (Show/Hide, Raw, Yes/No, breadcrumbs, soft
	// keys): smaller type, tighter padding.
	ghostPillStyle = s.Of(
		s.Padding(3, 8), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(4), s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	// ghostIconStyle is the 28×28 icon-only target.
	ghostIconStyle = s.Of(
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(7), s.TextColor(s.Palette.TextMuted),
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
		s.Radius(7), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
)

// refreshGhostStyles rebuilds static ghost control styles after a
// theme switch so hover/pressed washes follow the new scheme.
func refreshGhostStyles() {
	ghostStyle = s.Of(
		s.Padding(4, 9), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(5), s.FontSize(13), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostPillStyle = s.Of(
		s.Padding(3, 8), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(4), s.FontSize(12), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostIconStyle = s.Of(
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(7), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text), s.Opacity(0.84)),
		microMotion(),
	)
	ghostIconActive = s.Of(ghostIconStyle,
		s.Background(selectedColor), s.TextColor(s.Palette.Text))
	ghostIconNarrow = s.Of(
		s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(7), s.TextColor(s.Palette.TextMuted),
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
	ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Medium),
		s.LetterSpacing(0.2), s.TextColor(s.Palette.TextMuted),
		s.Padding(0, 0, 3, 0))
}

// surfaceCard is the shared elevated card: subtle fill, hairline
// border and a quiet shadow. Build it at view time so live theme
// switches pick up the current tokens and elevation.
func surfaceCard(py, px float32) s.Attr {
	return s.Of(
		s.Padding(py, px), s.Radius(12), s.Gap(8),
		s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor),
		s.Shadow(shadowCard),
	)
}

// softBadge styles a compact semantic pill using a tinted wash of its
// own hue, keeping the label readable without a loud solid block.
func softBadge(c s.Color) s.Attr {
	return s.Of(
		s.Padding(1, 6), s.Radius(999), s.SingleLine(true),
		s.Background(c.Alpha(0.15)), s.TextColor(c),
		s.FontSize(10), s.FontWeight(s.Semibold), s.LetterSpacing(0.2),
	)
}

// neutralBadge is the quiet counterpart for metadata such as agent
// names and counts.
func neutralBadge() s.Attr {
	return s.Of(
		s.Padding(1, 6), s.Radius(999), s.SingleLine(true),
		s.Background(selectedColor), s.TextColor(s.Palette.TextMuted),
		s.FontSize(10), s.FontWeight(s.Medium),
	)
}

// iconTile wraps a feature icon in the soft tinted rounded square
// used by empty states, onboarding cards and inspector headers.
func iconTile(ic *ui.SVG, color s.Color, box, glyph float32) ui.Element {
	return ui.Box().Style(s.Width(box), s.Height(box), s.Radius(box*0.28),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(color.Alpha(0.15))).Children(func() {
		ui.Icon(ic).Style(s.Width(glyph), s.Height(glyph), s.TextColor(color))
	})
}

// segmentControl is the shared recessed-track segmented control: a
// quiet inset track with a lifted active pill. visible are the labels
// shown in the UI, accessible the spoken choice names (defaults to
// visible when nil), and fill stretches every segment across the row.
func segmentControl(selected *ui.Signal[int], visible, accessible []string, group string, fill bool) ui.Element {
	parts := ui.SegmentedBase(selected)
	track := s.Of(s.Gap(2), s.Padding(3), s.Radius(10), s.Align(s.Center),
		s.Background(chromeColor), s.BorderWidth(1), s.BorderColor(borderColor))
	if fill {
		track = s.Of(track, s.Width(s.Fill))
	} else {
		track = s.Of(track, s.AlignSelf(s.Start))
	}
	parts.Group.Label(group).Style(track).Children(func() {
		for i, label := range visible {
			name := label
			if i < len(accessible) && accessible[i] != "" {
				name = accessible[i]
			}
			itemStyle := s.Of(
				s.MinHeight(32), s.Padding(4, 12), s.Radius(7), s.FontSize(12),
				s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(s.Palette.TextMuted),
				s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
				s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text)),
				s.Checked(s.Background(popoverColor), s.TextColor(s.Palette.Text),
					s.FontWeight(s.Medium), s.Shadow(shadowSoft)),
				microMotion(),
			)
			if fill {
				itemStyle = s.Of(itemStyle, s.Grow(1), s.MinWidth(0))
			}
			item := parts.Segment().Label(name).Style(itemStyle)
			item.Children(func() {
				ui.Text(label).Style(s.SingleLine(true))
			})
		}
	})
	return parts.Group
}
