// Package termemu implements a small, dependency-free VT100/ANSI
// terminal emulator. It is shared by every MyGo target: the desktop
// terminal plugin uses it as a headless fallback, while Android and
// iOS render it directly.
//
// The emulator is deliberately UI-owned but mutex-protected so stream
// callbacks may write while a frame reads the grid. It keeps only the
// visible screen plus a bounded scrollback; arbitrary control input
// cannot grow memory without bound.
package termemu

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	defaultCols = 80
	defaultRows = 24
	minCols     = 1
	maxCols     = 500
	minRows     = 1
	maxRows     = 300

	// maxScrollback bounds history so a long-running shell cannot grow
	// memory forever. Lines() includes this history, oldest first.
	maxScrollback = 1000

	// maxCSI and maxString bound parser buffers for malformed input.
	maxCSI    = 64
	maxString = 4096

	// Graphics stored by inline terminal graphics protocols are bounded
	// by count and bytes so a remote program cannot grow memory without
	// bound.
	maxGraphics      = 16
	maxGraphicBytes  = 4 << 20
	maxGraphicsBytes = 16 << 20
)

// Style is the subset of SGR attributes the emulator records. The
// pure terminal view currently renders text; the fields are retained
// for callers that want to draw colours themselves.
type Style struct {
	Bold      bool
	Faint     bool
	Italic    bool
	Underline bool
	Reverse   bool
	Fg        int // -1 = default
	Bg        int // -1 = default
}

var defaultStyle = Style{Fg: -1, Bg: -1}

// cell is one screen position. A wide rune occupies a base cell and
// a continuation cell; combining marks live on the base.
type cell struct {
	r     rune
	comb  []rune
	cont  bool
	style Style
}

type parserState int

const (
	stateGround parserState = iota
	stateEsc
	stateCSI
	stateOSC
	stateString
	stateStringEsc
	stateOSCEsc
	stateCharset
)

type savedCursor struct {
	valid       bool
	row, col    int
	style       Style
	wrapPending bool
}

// Graphic is one inline terminal image placement (Kitty graphics or
// iTerm2 OSC 1337). Data is the encoded image payload copied at parse
// time; Row/Col anchor the placement at the cursor when displayed.
type Graphic struct {
	ID     uint32
	Row    int
	Col    int
	Mime   string
	Width  int
	Height int
	Data   []byte
}

// Emulator is a VT100/ANSI screen. Write, Resize, Lines and the
// read-only accessors are safe for concurrent use.
type Emulator struct {
	mu sync.Mutex

	cols, rows int
	mainRows   [][]cell
	altRows    [][]cell
	alt        bool
	scrollback [][]cell

	mouseMode     int
	mouseEncoding int
	graphics      []Graphic
	graphicBytes  int
	pendingG      *graphicUpload

	row, col     int
	style        Style
	scrollTop    int
	scrollBot    int
	wrapPending  bool
	autowrap     bool
	cursorShown  bool
	saved        savedCursor
	lastBaseRow  int
	lastBaseCol  int
	hasLastBase  bool
	lastBaseRune rune

	state       parserState
	utf         []byte
	csi         []byte
	csiOverflow bool
	str         []byte
}

type graphicUpload struct {
	id   uint32
	data []byte
}

// New returns an emulator with the requested size. Non-positive
// dimensions use the 80x24 default; all sizes are clamped to sane
// bounds.
func New(cols, rows int) *Emulator {
	cols, rows = normalizeSize(cols, rows)
	e := &Emulator{
		cols:        cols,
		rows:        rows,
		autowrap:    true,
		cursorShown: true,
		style:       defaultStyle,
	}
	e.mainRows = newScreen(cols, rows)
	e.resetScrollRegion()
	return e
}

func normalizeSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = defaultCols
	}
	if rows <= 0 {
		rows = defaultRows
	}
	if cols < minCols {
		cols = minCols
	}
	if cols > maxCols {
		cols = maxCols
	}
	if rows < minRows {
		rows = minRows
	}
	if rows > maxRows {
		rows = maxRows
	}
	return cols, rows
}

func newScreen(cols, rows int) [][]cell {
	out := make([][]cell, rows)
	for i := range out {
		out[i] = blankRow(cols)
	}
	return out
}

func blankRow(cols int) []cell {
	row := make([]cell, cols)
	for i := range row {
		row[i] = blankCell(defaultStyle)
	}
	return row
}

func blankCell(style Style) cell { return cell{style: style} }

func rowBlank(row []cell) bool {
	for _, c := range row {
		if c.r != 0 && c.r != ' ' {
			return false
		}
	}
	return true
}

// Size returns the current screen size in cells.
func (e *Emulator) Size() (cols, rows int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cols, e.rows
}

// Cursor returns the cursor position, zero-based, with row 0 at the
// top of the visible screen.
func (e *Emulator) Cursor() (row, col int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.row, e.col
}

// Lines returns the scrollback followed by the visible screen. Lines
// are right-trimmed; a blank line is an empty string. The alternate
// screen has no scrollback, so only its visible rows are returned.
func (e *Emulator) Lines() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	if !e.alt {
		for _, row := range e.scrollback {
			out = append(out, rowText(row))
		}
	}
	for _, row := range e.visibleRows() {
		out = append(out, rowText(row))
	}
	return out
}

// ScreenText returns the visible screen, top to bottom, joined with
// newlines. It does not include scrollback.
func (e *Emulator) ScreenText() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	rows := e.visibleRows()
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = rowText(row)
	}
	return strings.Join(lines, "\n")
}

// Write consumes terminal output. It never returns an error; a
// malformed sequence is skipped rather than failing the stream.
func (e *Emulator) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, b := range p {
		switch e.state {
		case stateGround:
			e.feedGround(b)
		case stateEsc:
			e.feedEsc(b)
		case stateCSI:
			e.feedCSI(b)
		case stateOSC:
			e.feedOSC(b)
		case stateOSCEsc:
			e.feedOSCEsc(b)
		case stateString:
			e.feedString(b)
		case stateStringEsc:
			e.feedStringEsc(b)
		case stateCharset:
			e.state = stateGround
		}
	}
	return len(p), nil
}

// Resize changes the screen size. The main screen is anchored at the
// last meaningful row (the cursor or last non-blank visible line), so
// a prompt near the top survives shrinking while output near the
// bottom still moves into scrollback. The alternate screen keeps its
// top rows and discards overflow.
func (e *Emulator) Resize(cols, rows int) {
	cols, rows = normalizeSize(cols, rows)
	e.mu.Lock()
	defer e.mu.Unlock()
	if cols == e.cols && rows == e.rows {
		return
	}
	if e.alt {
		e.altRows = resizeScreen(e.altRows, cols, rows)
		e.cols, e.rows = cols, rows
		e.clampCursor()
		e.resetScrollRegion()
		return
	}

	all := make([][]cell, 0, len(e.scrollback)+len(e.mainRows))
	all = append(all, e.scrollback...)
	all = append(all, e.mainRows...)
	oldCursorAbs := len(e.scrollback) + e.row
	anchor := oldCursorAbs
	for i := len(e.mainRows) - 1; i >= 0; i-- {
		if !rowBlank(e.mainRows[i]) {
			if abs := len(e.scrollback) + i; abs > anchor {
				anchor = abs
			}
			break
		}
	}
	if rows > len(all) {
		// Growing pulls no blank rows above existing content: keep
		// the visible lines at the top and add empty rows below.
		for len(all) < rows {
			all = append(all, blankRow(cols))
		}
	}
	start := anchor + 1 - rows
	if start < 0 {
		start = 0
	}
	end := start + rows
	if end > len(all) {
		end = len(all)
	}
	newRows := make([][]cell, 0, rows)
	for _, row := range all[start:end] {
		newRows = append(newRows, resizeRow(row, cols))
	}
	for len(newRows) < rows {
		newRows = append(newRows, blankRow(cols))
	}
	e.mainRows = newRows
	e.scrollback = cloneRows(all[:start])
	if len(e.scrollback) > maxScrollback {
		e.scrollback = cloneRows(e.scrollback[len(e.scrollback)-maxScrollback:])
	}
	e.cols, e.rows = cols, rows
	e.row = oldCursorAbs - start
	e.clampCursor()
	e.resetScrollRegion()
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) visibleRows() [][]cell {
	if e.alt {
		return e.altRows
	}
	return e.mainRows
}

func (e *Emulator) currentRows() *[][]cell {
	if e.alt {
		return &e.altRows
	}
	return &e.mainRows
}

func (e *Emulator) resetScrollRegion() {
	e.scrollTop, e.scrollBot = 0, e.rows-1
}

func (e *Emulator) clampCursor() {
	if e.row < 0 {
		e.row = 0
	}
	if e.row >= e.rows {
		e.row = e.rows - 1
	}
	if e.col < 0 {
		e.col = 0
	}
	if e.col >= e.cols {
		e.col = e.cols - 1
	}
}

func (e *Emulator) feedGround(b byte) {
	switch {
	case b == 0x1b:
		e.flushUTF8()
		e.state = stateEsc
	case b < 0x20 || b == 0x7f:
		e.flushUTF8()
		e.control(b)
	case b < 0x80:
		e.flushUTF8()
		e.putRune(rune(b))
	default:
		e.utf = append(e.utf, b)
		if utf8.FullRune(e.utf) {
			r, _ := utf8.DecodeRune(e.utf)
			e.utf = e.utf[:0]
			e.putRune(r)
		} else if len(e.utf) >= utf8.UTFMax {
			e.utf = e.utf[:0]
			e.putRune(utf8.RuneError)
		}
	}
}

func (e *Emulator) flushUTF8() {
	if len(e.utf) == 0 {
		return
	}
	r, _ := utf8.DecodeRune(e.utf)
	e.utf = e.utf[:0]
	e.putRune(r)
}

func (e *Emulator) control(b byte) {
	switch b {
	case '\b':
		if e.col > 0 {
			e.col--
		}
		e.wrapPending = false
		e.hasLastBase = false
	case '\t':
		next := ((e.col / 8) + 1) * 8
		if next >= e.cols {
			next = e.cols - 1
		}
		e.col = next
		e.wrapPending = false
		e.hasLastBase = false
	case '\n', '\v', '\f':
		e.linefeed()
	case '\r':
		e.col = 0
		e.wrapPending = false
		e.hasLastBase = false
	case 0x07:
		// BEL: no audible bell in a shared client UI.
	default:
		// Other C0 controls are ignored.
	}
}

func (e *Emulator) feedEsc(b byte) {
	e.state = stateGround
	switch b {
	case '[':
		e.csi = e.csi[:0]
		e.csiOverflow = false
		e.state = stateCSI
	case ']':
		e.str = e.str[:0]
		e.state = stateOSC
	case 'P', '^', '_':
		e.str = e.str[:0]
		e.state = stateString
	case '(', ')', '*', '+':
		e.state = stateCharset
	case '7':
		e.saveCursor()
	case '8':
		e.restoreCursor()
	case 'D':
		e.linefeed()
	case 'E':
		e.linefeed()
		e.col = 0
	case 'M':
		e.reverseIndex()
	case 'c':
		e.resetLocked()
	default:
		// Unknown two-byte escape: ignored.
	}
}

func (e *Emulator) feedCSI(b byte) {
	if b >= 0x40 && b <= 0x7e {
		e.finishCSI(b)
		e.state = stateGround
		return
	}
	if b == 0x1b {
		// Malformed CSI: drop it and start a fresh escape.
		e.csi = e.csi[:0]
		e.csiOverflow = false
		e.state = stateEsc
		return
	}
	if len(e.csi) >= maxCSI {
		e.csiOverflow = true
		return
	}
	e.csi = append(e.csi, b)
}

func (e *Emulator) finishCSI(final byte) {
	raw := string(e.csi)
	overflow := e.csiOverflow
	e.csi = e.csi[:0]
	e.csiOverflow = false
	if overflow {
		return
	}
	prefix := byte(0)
	if len(raw) > 0 && (raw[0] == '?' || raw[0] == '>' || raw[0] == '=' || raw[0] == '<') {
		prefix = raw[0]
		raw = raw[1:]
	}
	params := parseCSIParams(raw)
	e.dispatchCSI(prefix, params, final)
}

func parseCSIParams(raw string) []int {
	if raw == "" {
		return nil
	}
	var out []int
	cur := 0
	have := false
	flush := func() {
		if have {
			out = append(out, cur)
		} else {
			out = append(out, 0)
		}
		cur, have = 0, false
	}
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case c >= '0' && c <= '9':
			cur = cur*10 + int(c-'0')
			have = true
			if cur > 1_000_000 {
				cur = 1_000_000
			}
		case c == ';' || c == ':':
			flush()
		default:
			// Intermediate bytes (spaces, !, etc.) do not belong in
			// numeric parameters.
			have = false
		}
	}
	flush()
	return out
}

func param(params []int, i, def int) int {
	if i < len(params) {
		return params[i]
	}
	return def
}

func (e *Emulator) dispatchCSI(prefix byte, p []int, final byte) {
	switch final {
	case 'A':
		e.moveBy(-max1(param(p, 0, 1)), 0)
	case 'B':
		e.moveBy(max1(param(p, 0, 1)), 0)
	case 'C':
		e.moveBy(0, max1(param(p, 0, 1)))
	case 'D':
		e.moveBy(0, -max1(param(p, 0, 1)))
	case 'E':
		e.moveBy(max1(param(p, 0, 1)), 0)
		e.col = 0
	case 'F':
		e.moveBy(-max1(param(p, 0, 1)), 0)
		e.col = 0
	case 'G':
		e.moveTo(e.row, max1(param(p, 0, 1))-1)
	case 'd':
		e.moveTo(max1(param(p, 0, 1))-1, e.col)
	case 'H', 'f':
		e.moveTo(max1(param(p, 0, 1))-1, max1(param(p, 1, 1))-1)
	case 'J':
		e.eraseDisplay(param(p, 0, 0))
	case 'K':
		e.eraseLine(param(p, 0, 0))
	case 'L':
		e.insertLines(max1(param(p, 0, 1)))
	case 'M':
		e.deleteLines(max1(param(p, 0, 1)))
	case 'P':
		e.deleteChars(max1(param(p, 0, 1)))
	case '@':
		e.insertChars(max1(param(p, 0, 1)))
	case 'X':
		e.eraseChars(max1(param(p, 0, 1)))
	case 'S':
		e.scrollUp(max1(param(p, 0, 1)))
	case 'T':
		e.scrollDown(max1(param(p, 0, 1)))
	case 'r':
		e.setScrollRegion(param(p, 0, 1), param(p, 1, e.rows))
	case 's':
		e.saveCursor()
	case 'u':
		e.restoreCursor()
	case 'm':
		e.applySGR(p)
	case 'h', 'l':
		if prefix == '?' {
			e.setModes(p, final == 'h')
		}
	}
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func (e *Emulator) moveTo(row, col int) {
	e.row, e.col = row, col
	e.clampCursor()
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) moveBy(dr, dc int) {
	e.moveTo(e.row+dr, e.col+dc)
}

func (e *Emulator) linefeed() {
	e.wrapPending = false
	e.hasLastBase = false
	if e.row == e.scrollBot {
		e.scrollUp(1)
		return
	}
	if e.row < e.rows-1 {
		e.row++
	}
}

func (e *Emulator) reverseIndex() {
	e.wrapPending = false
	e.hasLastBase = false
	if e.row == e.scrollTop {
		e.scrollDown(1)
		return
	}
	if e.row > 0 {
		e.row--
	}
}

func (e *Emulator) scrollUp(n int) {
	rows := e.currentRows()
	top, bot := e.scrollTop, e.scrollBot
	if top < 0 {
		top = 0
	}
	if bot >= len(*rows) {
		bot = len(*rows) - 1
	}
	if top > bot || n <= 0 {
		return
	}
	if n > bot-top+1 {
		n = bot - top + 1
	}
	removed := (*rows)[top : top+n]
	if !e.alt && top == 0 {
		e.scrollback = append(e.scrollback, removed...)
		if len(e.scrollback) > maxScrollback {
			e.scrollback = append([][]cell(nil), e.scrollback[len(e.scrollback)-maxScrollback:]...)
		}
	}
	copy((*rows)[top:], (*rows)[top+n:bot+1])
	for i := bot - n + 1; i <= bot; i++ {
		(*rows)[i] = blankRow(e.cols)
	}
}

func (e *Emulator) scrollDown(n int) {
	rows := e.currentRows()
	top, bot := e.scrollTop, e.scrollBot
	if top < 0 {
		top = 0
	}
	if bot >= len(*rows) {
		bot = len(*rows) - 1
	}
	if top > bot || n <= 0 {
		return
	}
	if n > bot-top+1 {
		n = bot - top + 1
	}
	copy((*rows)[top+n:bot+1], (*rows)[top:bot+1-n])
	for i := top; i < top+n; i++ {
		(*rows)[i] = blankRow(e.cols)
	}
}

func (e *Emulator) insertLines(n int) {
	if e.row < e.scrollTop || e.row > e.scrollBot {
		return
	}
	rows := e.currentRows()
	bot := e.scrollBot
	if n > bot-e.row+1 {
		n = bot - e.row + 1
	}
	copy((*rows)[e.row+n:bot+1], (*rows)[e.row:bot+1-n])
	for i := e.row; i < e.row+n; i++ {
		(*rows)[i] = blankRow(e.cols)
	}
	e.col = 0
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) deleteLines(n int) {
	if e.row < e.scrollTop || e.row > e.scrollBot {
		return
	}
	rows := e.currentRows()
	bot := e.scrollBot
	if n > bot-e.row+1 {
		n = bot - e.row + 1
	}
	copy((*rows)[e.row:bot+1-n], (*rows)[e.row+n:bot+1])
	for i := bot - n + 1; i <= bot; i++ {
		(*rows)[i] = blankRow(e.cols)
	}
	e.col = 0
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) deleteChars(n int) {
	rows := e.currentRows()
	row := (*rows)[e.row]
	if n > e.cols-e.col {
		n = e.cols - e.col
	}
	copy(row[e.col:], row[e.col+n:])
	for i := e.cols - n; i < e.cols; i++ {
		row[i] = blankCell(e.style)
	}
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) insertChars(n int) {
	rows := e.currentRows()
	row := (*rows)[e.row]
	if n > e.cols-e.col {
		n = e.cols - e.col
	}
	copy(row[e.col+n:], row[e.col:])
	for i := e.col; i < e.col+n; i++ {
		row[i] = blankCell(e.style)
	}
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) eraseChars(n int) {
	rows := e.currentRows()
	row := (*rows)[e.row]
	end := e.col + n
	if end > e.cols {
		end = e.cols
	}
	for i := e.col; i < end; i++ {
		e.clearCell(row, i)
		row[i] = blankCell(e.style)
	}
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) eraseLine(mode int) {
	rows := e.currentRows()
	row := (*rows)[e.row]
	switch mode {
	case 1:
		for i := 0; i <= e.col && i < e.cols; i++ {
			e.clearCell(row, i)
			row[i] = blankCell(e.style)
		}
	case 2:
		for i := 0; i < e.cols; i++ {
			row[i] = blankCell(e.style)
		}
	default:
		for i := e.col; i < e.cols; i++ {
			e.clearCell(row, i)
			row[i] = blankCell(e.style)
		}
	}
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) eraseDisplay(mode int) {
	rows := e.currentRows()
	switch mode {
	case 1:
		for r := 0; r < e.row; r++ {
			e.clearRow((*rows)[r])
		}
		e.clearRange((*rows)[e.row], 0, e.col+1)
	case 2:
		for r := range *rows {
			e.clearRow((*rows)[r])
		}
	case 3:
		e.scrollback = nil
	default:
		e.clearRange((*rows)[e.row], e.col, e.cols)
		for r := e.row + 1; r < len(*rows); r++ {
			e.clearRow((*rows)[r])
		}
	}
	if mode == 2 || mode == 3 {
		e.clearGraphicsLocked()
	}
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) clearRow(row []cell) {
	for i := range row {
		row[i] = blankCell(e.style)
	}
}

func (e *Emulator) clearRange(row []cell, start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(row) {
		end = len(row)
	}
	for i := start; i < end; i++ {
		e.clearCell(row, i)
		row[i] = blankCell(e.style)
	}
}

func (e *Emulator) setScrollRegion(top, bot int) {
	if top < 1 {
		top = 1
	}
	if bot < 1 || bot > e.rows {
		bot = e.rows
	}
	top--
	bot--
	if top >= bot {
		e.resetScrollRegion()
	} else {
		e.scrollTop, e.scrollBot = top, bot
	}
	e.row, e.col = 0, 0
	e.wrapPending = false
	e.hasLastBase = false
}

func (e *Emulator) setModes(p []int, on bool) {
	for _, m := range p {
		switch m {
		case 7:
			e.autowrap = on
		case 25:
			e.cursorShown = on
		case 47, 1047:
			if on {
				e.enterAlt(false)
			} else {
				e.leaveAlt(false)
			}
		case 1048:
			if on {
				e.saveCursor()
			} else {
				e.restoreCursor()
			}
		case 1049:
			if on {
				e.enterAlt(true)
			} else {
				e.leaveAlt(true)
			}
		case 1000, 1002, 1003:
			if on {
				e.mouseMode = m
			} else if e.mouseMode == m {
				e.mouseMode = 0
			}
		case 1006:
			if on {
				e.mouseEncoding = 1006
			} else if e.mouseEncoding == 1006 {
				e.mouseEncoding = 0
			}
		}
	}
}

func (e *Emulator) enterAlt(save bool) {
	if e.alt {
		return
	}
	if save {
		e.saved = savedCursor{valid: true, row: e.row, col: e.col,
			style: e.style, wrapPending: e.wrapPending}
	}
	e.alt = true
	e.altRows = newScreen(e.cols, e.rows)
	e.row, e.col = 0, 0
	e.wrapPending = false
	e.hasLastBase = false
	e.resetScrollRegion()
}

func (e *Emulator) leaveAlt(restore bool) {
	if !e.alt {
		return
	}
	e.alt = false
	e.altRows = nil
	if restore && e.saved.valid {
		e.restoreCursor()
	} else {
		e.clampCursor()
	}
	e.wrapPending = false
	e.hasLastBase = false
	e.resetScrollRegion()
}

func (e *Emulator) saveCursor() {
	e.saved = savedCursor{valid: true, row: e.row, col: e.col,
		style: e.style, wrapPending: e.wrapPending}
}

func (e *Emulator) restoreCursor() {
	if !e.saved.valid {
		return
	}
	e.row, e.col = e.saved.row, e.saved.col
	e.style = e.saved.style
	e.wrapPending = e.saved.wrapPending
	e.clampCursor()
	e.hasLastBase = false
}

func (e *Emulator) resetLocked() {
	e.mainRows = newScreen(e.cols, e.rows)
	e.altRows = nil
	e.alt = false
	e.scrollback = nil
	e.row, e.col = 0, 0
	e.style = defaultStyle
	e.wrapPending = false
	e.autowrap = true
	e.cursorShown = true
	e.saved = savedCursor{}
	e.hasLastBase = false
	e.mouseMode = 0
	e.mouseEncoding = 0
	e.clearGraphicsLocked()
	e.resetScrollRegion()
}

func (e *Emulator) applySGR(p []int) {
	if len(p) == 0 {
		p = []int{0}
	}
	for i := 0; i < len(p); i++ {
		n := p[i]
		switch {
		case n == 0:
			e.style = defaultStyle
		case n == 1:
			e.style.Bold = true
		case n == 2:
			e.style.Faint = true
		case n == 3:
			e.style.Italic = true
		case n == 4:
			e.style.Underline = true
		case n == 7:
			e.style.Reverse = true
		case n == 22:
			e.style.Bold, e.style.Faint = false, false
		case n == 23:
			e.style.Italic = false
		case n == 24:
			e.style.Underline = false
		case n == 27:
			e.style.Reverse = false
		case n >= 30 && n <= 37:
			e.style.Fg = n - 30
		case n == 39:
			e.style.Fg = -1
		case n >= 40 && n <= 47:
			e.style.Bg = n - 40
		case n == 49:
			e.style.Bg = -1
		case n >= 90 && n <= 97:
			e.style.Fg = n - 90 + 8
		case n >= 100 && n <= 107:
			e.style.Bg = n - 100 + 8
		case n == 38 || n == 48:
			// Extended colour: consume 5;n or 2;r;g;b. The text
			// renderer does not use colours, but consuming the
			// parameters keeps them from being read as attributes.
			if i+1 < len(p) && p[i+1] == 5 {
				i += 2
			} else if i+1 < len(p) && p[i+1] == 2 {
				i += 4
			}
		}
	}
}

func (e *Emulator) feedOSC(b byte) {
	switch b {
	case 0x07:
		s := string(e.str)
		e.str = e.str[:0]
		e.state = stateGround
		e.handleOSC(s)
	case 0x1b:
		e.state = stateOSCEsc
	default:
		if len(e.str) < maxString {
			e.str = append(e.str, b)
		}
	}
}

func (e *Emulator) feedOSCEsc(b byte) {
	if b == '\\' {
		s := string(e.str)
		e.str = e.str[:0]
		e.state = stateGround
		e.handleOSC(s)
		return
	}
	if b == 0x1b {
		return
	}
	if len(e.str)+2 <= maxString {
		e.str = append(e.str, 0x1b, b)
	}
	e.state = stateOSC
}

func (e *Emulator) feedString(b byte) {
	switch b {
	case 0x07:
		s := string(e.str)
		e.str = e.str[:0]
		e.state = stateGround
		e.handleString(s)
	case 0x1b:
		e.state = stateStringEsc
	default:
		if len(e.str) < maxString {
			e.str = append(e.str, b)
		}
	}
}

func (e *Emulator) feedStringEsc(b byte) {
	if b == '\\' {
		s := string(e.str)
		e.str = e.str[:0]
		e.state = stateGround
		e.handleString(s)
		return
	}
	if b == 0x1b {
		return
	}
	if len(e.str)+2 <= maxString {
		e.str = append(e.str, 0x1b, b)
	}
	e.state = stateString
}

func (e *Emulator) clearGraphicsLocked() {
	e.graphics = nil
	e.graphicBytes = 0
	e.pendingG = nil
}

// Graphics returns a copy of inline terminal graphics currently stored.
func (e *Emulator) Graphics() []Graphic {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Graphic, len(e.graphics))
	for i, g := range e.graphics {
		out[i] = g
		out[i].Data = append([]byte(nil), g.Data...)
	}
	return out
}

// ClearGraphics removes every stored inline graphic.
func (e *Emulator) ClearGraphics() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearGraphicsLocked()
}

// MouseMode reports the active DEC mouse tracking mode (0, 1000, 1002 or
// 1003) and whether SGR extended encoding (1006) is enabled.
func (e *Emulator) MouseMode() (mode int, sgr bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mouseMode, e.mouseEncoding == 1006
}

// MouseReport encodes one mouse event for a terminal program that
// requested mouse tracking. col and row are 1-based screen cells;
// release is true for SGR release reports and legacy button releases.
func MouseReport(button, col, row int, release, sgr bool) string {
	if col < 1 {
		col = 1
	}
	if row < 1 {
		row = 1
	}
	if sgr {
		final := "M"
		if release {
			final = "m"
		}
		return "\x1b[<" + strconv.Itoa(button) + ";" + strconv.Itoa(col) +
			";" + strconv.Itoa(row) + final
	}
	if release {
		button = 3
	}
	return string([]byte{0x1b, '[', 'M', byte(32 + button), byte(32 + col), byte(32 + row)})
}

// SelectionText returns the visible text between two screen cells
// (zero-based, inclusive). Used by the pure-Go terminal selection layer.
func (e *Emulator) SelectionText(r0, c0, r1, c1 int) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	rows := e.visibleRows()
	n := len(rows)
	if n == 0 {
		return ""
	}
	if r0 > r1 || (r0 == r1 && c0 > c1) {
		r0, c0, r1, c1 = r1, c1, r0, c0
	}
	if r0 < 0 {
		r0 = 0
	}
	if r1 >= n {
		r1 = n - 1
	}
	if r0 >= n || r1 < 0 {
		return ""
	}
	var b strings.Builder
	for r := r0; r <= r1; r++ {
		row := rows[r]
		start, end := 0, len(row)
		if r == r0 {
			start = c0
		}
		if r == r1 {
			end = c1 + 1
		}
		if start < 0 {
			start = 0
		}
		if end > len(row) {
			end = len(row)
		}
		if start > end {
			start = end
		}
		line := rowText(row[start:end])
		if r > r0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String()
}

func (e *Emulator) handleOSC(s string) {
	// iTerm2 inline image: OSC 1337;File=<args>:<base64>
	if !strings.HasPrefix(s, "1337;File=") {
		return
	}
	rest := strings.TrimPrefix(s, "1337;File=")
	_, payload, ok := strings.Cut(rest, ":")
	if !ok || payload == "" {
		return
	}
	if len(payload) > (maxGraphicBytes*4/3)+16 {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return
	}
	mime, w, h, ok := inspectGraphic(raw)
	if !ok {
		return
	}
	e.addGraphicLocked(Graphic{Row: e.row, Col: e.col, Mime: mime, Width: w, Height: h, Data: raw})
}

func (e *Emulator) handleString(s string) {
	// Kitty graphics protocol uses APC (ESC _ G ... ESC \).
	var body string
	switch {
	case strings.HasPrefix(s, "G"):
		body = s[1:]
	case strings.HasPrefix(s, "_G"):
		body = s[2:]
	default:
		return
	}
	e.handleKittyGraphics(body)
}

func (e *Emulator) handleKittyGraphics(body string) {
	control, payload, _ := strings.Cut(body, ";")
	kv := map[string]string{}
	for _, part := range strings.Split(control, ",") {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			kv[k] = v
		}
	}
	action := kv["a"]
	if action == "d" {
		if target := kv["i"]; target != "" {
			id, _ := strconv.ParseUint(target, 10, 32)
			e.deleteGraphicLocked(uint32(id))
		} else {
			e.clearGraphicsLocked()
		}
		return
	}
	more := kv["m"] == "1"
	id64, _ := strconv.ParseUint(kv["i"], 10, 32)
	id := uint32(id64)
	if payload != "" {
		if len(payload) > (maxGraphicBytes*4/3)+16 {
			return
		}
		raw, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return
		}
		if e.pendingG == nil {
			e.pendingG = &graphicUpload{id: id}
		}
		if len(e.pendingG.data)+len(raw) > maxGraphicBytes {
			e.pendingG = nil
			return
		}
		e.pendingG.data = append(e.pendingG.data, raw...)
	}
	if more {
		return
	}
	if e.pendingG == nil {
		return
	}
	up := e.pendingG
	e.pendingG = nil
	if action == "p" && len(up.data) == 0 {
		return
	}
	mime, w, h, ok := inspectGraphic(up.data)
	if !ok {
		return
	}
	if id == 0 {
		id = up.id
	}
	e.addGraphicLocked(Graphic{ID: id, Row: e.row, Col: e.col, Mime: mime, Width: w, Height: h, Data: up.data})
}

func (e *Emulator) deleteGraphicLocked(id uint32) {
	kept := e.graphics[:0]
	bytes := 0
	for _, g := range e.graphics {
		if g.ID == id {
			continue
		}
		kept = append(kept, g)
		bytes += len(g.Data)
	}
	e.graphics = kept
	e.graphicBytes = bytes
}

func (e *Emulator) addGraphicLocked(g Graphic) {
	if len(g.Data) == 0 || len(g.Data) > maxGraphicBytes {
		return
	}
	for len(e.graphics) >= maxGraphics || e.graphicBytes+len(g.Data) > maxGraphicsBytes {
		if len(e.graphics) == 0 {
			return
		}
		e.graphicBytes -= len(e.graphics[0].Data)
		e.graphics = e.graphics[1:]
	}
	e.graphics = append(e.graphics, g)
	e.graphicBytes += len(g.Data)
}

func inspectGraphic(raw []byte) (mime string, w, h int, ok bool) {
	if len(raw) < 12 {
		return "", 0, 0, false
	}
	switch {
	case raw[0] == 0x89 && string(raw[1:4]) == "PNG":
		mime = "image/png"
	case raw[0] == 0xff && raw[1] == 0xd8:
		mime = "image/jpeg"
	case string(raw[:4]) == "GIF8":
		mime = "image/gif"
	case string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		mime = "image/webp"
	default:
		return "", 0, 0, false
	}
	if mime == "image/webp" {
		// WebP dimensions need not be decoded here; keep zero and rely
		// on the payload size cap.
		return mime, 0, 0, true
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return "", 0, 0, false
	}
	return mime, cfg.Width, cfg.Height, true
}

func (e *Emulator) putRune(r rune) {
	if r == 0 {
		return
	}
	w := runeWidth(r)
	if w == 0 {
		e.combineRune(r)
		return
	}
	if w > e.cols {
		w = 1
	}
	if e.wrapPending && e.autowrap {
		e.linefeed()
		e.col = 0
		e.wrapPending = false
	}
	if w == 2 && e.col >= e.cols-1 {
		if e.autowrap {
			e.linefeed()
			e.col = 0
		} else {
			e.col = e.cols - 1
		}
	}
	rows := e.currentRows()
	row := (*rows)[e.row]
	for i := 0; i < w && e.col+i < e.cols; i++ {
		e.clearCell(row, e.col+i)
	}
	row[e.col] = cell{r: r, style: e.style}
	if w == 2 && e.col+1 < e.cols {
		row[e.col+1] = cell{cont: true, style: e.style}
	}
	e.lastBaseRow, e.lastBaseCol = e.row, e.col
	e.lastBaseRune = r
	e.hasLastBase = true
	e.col += w
	if e.col >= e.cols {
		e.col = e.cols - 1
		e.wrapPending = e.autowrap
	} else {
		e.wrapPending = false
	}
}

func (e *Emulator) combineRune(r rune) {
	if e.hasLastBase && e.lastBaseRow == e.row && e.lastBaseCol < e.cols {
		row := e.visibleRows()[e.row]
		if row[e.lastBaseCol].r == e.lastBaseRune {
			row[e.lastBaseCol].comb = append(row[e.lastBaseCol].comb, r)
			return
		}
	}
	// No base from this write: attach to the cell before the cursor
	// when it is not a wide continuation.
	if e.col > 0 {
		col := e.col - 1
		row := e.visibleRows()[e.row]
		if row[col].cont && col > 0 {
			col--
		}
		if row[col].r != 0 {
			row[col].comb = append(row[col].comb, r)
			return
		}
	}
	// A lone combining mark is still text; draw it in a cell.
	e.putRune(unicode.ReplacementChar)
}

func (e *Emulator) clearCell(row []cell, col int) {
	if col < 0 || col >= len(row) {
		return
	}
	c := row[col]
	if c.cont {
		if col > 0 {
			row[col-1] = blankCell(defaultStyle)
		}
		row[col] = blankCell(defaultStyle)
		return
	}
	if c.r != 0 && runeWidth(c.r) == 2 && col+1 < len(row) && row[col+1].cont {
		row[col+1] = blankCell(defaultStyle)
	}
	row[col] = blankCell(defaultStyle)
}

func rowText(row []cell) string {
	var b strings.Builder
	for i := 0; i < len(row); i++ {
		c := row[i]
		if c.cont {
			continue
		}
		if c.r == 0 {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(c.r)
		for _, r := range c.comb {
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func resizeScreen(old [][]cell, cols, rows int) [][]cell {
	out := newScreen(cols, rows)
	for i := 0; i < rows && i < len(old); i++ {
		out[i] = resizeRow(old[i], cols)
	}
	return out
}

func resizeRow(old []cell, cols int) []cell {
	out := blankRow(cols)
	oc := 0
	for i := 0; i < len(old); i++ {
		c := old[i]
		if c.cont {
			continue
		}
		w := 1
		if c.r != 0 {
			w = runeWidth(c.r)
			if w < 1 {
				w = 1
			}
		}
		if oc+w > cols {
			break
		}
		out[oc] = c
		if w == 2 && oc+1 < cols {
			out[oc+1] = cell{cont: true, style: c.style}
		}
		oc += w
	}
	return out
}

func cloneRows(rows [][]cell) [][]cell {
	out := make([][]cell, len(rows))
	for i, row := range rows {
		out[i] = append([]cell(nil), row...)
	}
	return out
}

// runeWidth is a compact East Asian width approximation. It covers
// CJK, Hangul, fullwidth forms and the common emoji blocks without a
// dependency outside the standard library.
func runeWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) ||
		unicode.Is(unicode.Cf, r) || r == 0x200B {
		return 0
	}
	switch {
	case r >= 0x1100 && r <= 0x115F:
		return 2
	case r == 0x2329 || r == 0x232A:
		return 2
	case r >= 0x2E80 && r <= 0xA4CF && r != 0x303F:
		return 2
	case r >= 0xAC00 && r <= 0xD7A3:
		return 2
	case r >= 0xF900 && r <= 0xFAFF:
		return 2
	case r >= 0xFE10 && r <= 0xFE19:
		return 2
	case r >= 0xFE30 && r <= 0xFE6F:
		return 2
	case r >= 0xFF00 && r <= 0xFF60:
		return 2
	case r >= 0xFFE0 && r <= 0xFFE6:
		return 2
	case r >= 0x1F300 && r <= 0x1FAFF:
		return 2
	case r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}
