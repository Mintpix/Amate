package ui

import "github.com/egoist/mygo/ui"

// 16x16 Lucide-style line icons, stroke-width 1.5, currentColor: shown
// at 16 DIP they draw 1.5 DIP strokes. Parsed once at package
// init; ui.Icon inherits the surrounding text color.
const iconPrefix = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">`
const iconSuffix = `</svg>`

func iconSVG(body string) *ui.SVG { return ui.MustParseSVG([]byte(iconPrefix + body + iconSuffix)) }

// 12x12 chevrons for workspace rows: a tighter viewBox keeps the glyph
// centered and crisp inside the 12 DIP box.
const iconPrefix12 = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">`

func iconSVG12(body string) *ui.SVG { return ui.MustParseSVG([]byte(iconPrefix12 + body + iconSuffix)) }

var (
	iconPanelLeftClose = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><line x1="6" y1="2" x2="6" y2="14"/><path d="m11 10-2-2 2-2"/>`)
	iconPanelLeftOpen  = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><line x1="6" y1="2" x2="6" y2="14"/><path d="m9 6 2 2-2 2"/>`)
	iconPanelRight     = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><line x1="10" y1="2" x2="10" y2="14"/>`)
	iconPlus           = iconSVG(`<path d="M8 3.5v9M3.5 8h9"/>`)
	iconPlug           = iconSVG(`<path d="M8 14.5v-3.5"/><path d="M5.5 5V1.5"/><path d="M10.5 5V1.5"/><path d="M12.5 5v3.5a3 3 0 0 1-3 3h-3a3 3 0 0 1-3-3V5Z"/>`)
	iconBell           = iconSVG(`<path d="M4 5.5a4 4 0 0 1 8 0c0 4.5 2 6 2 6H2s2-1.5 2-6"/><path d="M6.9 14a1.3 1.3 0 0 0 2.2 0"/>`)
	iconFiles          = iconSVG(`<path d="M13 13.5a1.5 1.5 0 0 0 1.5-1.5V5.5A1.5 1.5 0 0 0 13 4H8.2a1.5 1.5 0 0 1-1.27-.7l-.6-.9A1.5 1.5 0 0 0 5.07 1.7H3A1.5 1.5 0 0 0 1.5 3.2V12A1.5 1.5 0 0 0 3 13.5Z"/>`)
	iconFolder         = iconFiles
	iconFile           = iconSVG(`<path d="M9.7 1.5H4A1.5 1.5 0 0 0 2.5 3v10A1.5 1.5 0 0 0 4 14.5h8A1.5 1.5 0 0 0 13.5 13V5.2L9.7 1.5Z"/><path d="M9.5 1.5V5h4"/>`)
	iconGitCommit      = iconSVG(`<circle cx="4" cy="8" r="1.8"/><circle cx="12" cy="8" r="1.8"/><path d="M5.8 8h4.4"/>`)
	iconDiff           = iconSVG(`<path d="M8 2v12"/><path d="M5.5 14h5"/><path d="M4 2H3a1.5 1.5 0 0 0-1.5 1.5v9A1.5 1.5 0 0 0 3 14h1"/><path d="M12 2h1a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 13 14h-1"/>`)
	iconBrief          = iconSVG(`<path d="M9.7 1.5H4A1.5 1.5 0 0 0 2.5 3v10A1.5 1.5 0 0 0 4 14.5h8A1.5 1.5 0 0 0 13.5 13V5.2L9.7 1.5Z"/><path d="M9.5 1.5V5h4"/><path d="M11 8.5H5"/><path d="M11 11H5"/><path d="M6.5 6H5"/>`)
	iconRefresh        = iconSVG(`<path d="M14 8a6 6 0 0 0-6-6 6.5 6.5 0 0 0-4.5 1.8L2 5"/><path d="M2 2v3h3"/><path d="M2 8a6 6 0 0 0 6 6 6.5 6.5 0 0 0 4.5-1.8L14 11"/><path d="M11 14h3v-3"/>`)
	iconChevronRight   = iconSVG(`<path d="m6 12 4-4-4-4"/>`)
	iconChevronDown    = iconSVG(`<path d="m4 6 4 4 4-4"/>`)
	iconChevronRight12 = iconSVG12(`<path d="M4.5 2.5 8 6l-3.5 3.5"/>`)
	iconChevronDown12  = iconSVG12(`<path d="M2.5 4.5 6 8l3.5-3.5"/>`)
	iconClose          = iconSVG(`<path d="M12 4 4 12M4 4l8 8"/>`)
	iconSun            = iconSVG(`<circle cx="8" cy="8" r="2.7"/><path d="M8 1.5V3"/><path d="M8 13v1.5"/><path d="m3.3 3.3 1 1"/><path d="m11.7 11.7 1 1"/><path d="M1.5 8H3"/><path d="M13 8h1.5"/><path d="m4.3 11.7-1 1"/><path d="m12.7 3.3-1 1"/>`)
	iconMoon           = iconSVG(`<path d="M8 2a4 4 0 0 0 6 6 6 6 0 1 1-6-6Z"/>`)
	iconMenu           = iconSVG(`<line x1="2.5" y1="4.5" x2="13.5" y2="4.5"/><line x1="2.5" y1="8" x2="13.5" y2="8"/><line x1="2.5" y1="11.5" x2="13.5" y2="11.5"/>`)
	iconSend           = iconSVG(`<path d="M9.7 14.5a.4.4 0 0 0 .63 0l4.35-12.7a.34.34 0 0 0-.42-.42L1.5 5.7a.4.4 0 0 0 0 .63l5.3 2.1a1.3 1.3 0 0 1 .74.74Z"/><path d="m14.6 1.4-7.3 7.3"/>`)
	iconSquare         = iconSVG(`<rect x="4" y="4" width="8" height="8" rx="1"/>`)
	iconArrowUp        = iconSVG(`<path d="M8 13V3"/><path d="m3.5 7.5 4.5-4.5 4.5 4.5"/>`)

	// Git change marks: a square with a plus, a dot or a minus,
	// colored by status at use.
	iconSquarePlus  = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><path d="M5.5 8h5"/><path d="M8 5.5v5"/>`)
	iconSquareDot   = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><circle cx="8" cy="8" r="1.2" fill="currentColor"/>`)
	iconSquareMinus = iconSVG(`<rect x="2" y="2" width="12" height="12" rx="1.5"/><path d="M5.5 8h5"/>`)
	iconAlert       = iconSVG(`<path d="m14.5 12-5.3-9.3a1.3 1.3 0 0 0-2.4 0L1.5 12A1.3 1.3 0 0 0 2.7 14h10.6a1.3 1.3 0 0 0 1.2-2Z"/><path d="M8 6v2.7"/><path d="M8 11.3h.01"/>`)
	// iconDot's circle fills the viewBox edge-to-edge so an element
	// sized 8 DIP draws a real 8 DIP dot.
	iconDot   = iconSVG(`<circle cx="8" cy="8" r="7" fill="currentColor" stroke="none"/>`)
	iconCheck = iconSVG(`<path d="M13 4 6 11l-3-3"/>`)
	iconPty   = iconSVG(`<rect x="1.5" y="2.5" width="13" height="11" rx="1.5"/><path d="m4 6 2 2-2 2"/><path d="M8 10h4"/>`)
	// Lucide sliders-horizontal: two rails with offset knobs, clearly
	// distinct from iconSun's radial rays.
	iconSettings    = iconSVG(`<path d="M2.5 4.5h11M2.5 11.5h11"/><path d="M5.5 2.5v4M10.5 9.5v4"/>`)
	iconEdit        = iconSVG(`<path d="M11.3 2.3a1.8 1.8 0 0 1 2.4 2.4L5 13.4l-3 .6.6-3Z"/>`)
	iconChevronLeft = iconSVG(`<path d="m10 12-4-4 4-4"/>`)
	iconQuestion    = iconSVG(`<circle cx="8" cy="8" r="6.2"/><path d="M6.2 6.2a1.8 1.8 0 1 1 2.8 1.5c-.6.4-1 .8-1 1.5"/><circle cx="8" cy="11.6" r="0.45" fill="currentColor" stroke="none"/>`)
	iconCopy        = iconSVG(`<rect x="5" y="5" width="8.5" height="8.5" rx="1.2"/><path d="M3 10.5V3.8A1.3 1.3 0 0 1 4.3 2.5h6.2"/>`)
	iconHistory     = iconSVG(`<path d="M2.5 8a5.5 5.5 0 1 0 1.7-3.9L2.5 5.5"/><path d="M2.5 2.5v3h3"/><path d="M8 4.8V8l2.2 1.4"/>`)
	iconSearch      = iconSVG(`<circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3 3"/>`)
)
