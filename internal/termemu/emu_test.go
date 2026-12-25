package termemu

import (
	"fmt"
	"strings"
	"testing"
)

func write(t *testing.T, e *Emulator, s string) {
	t.Helper()
	if n, err := e.Write([]byte(s)); err != nil || n != len(s) {
		t.Fatalf("Write(%q) = %d, %v", s, n, err)
	}
}

func TestPlainTextWrapsAndCarriageReturnOverwrites(t *testing.T) {
	e := New(5, 2)
	write(t, e, "abcde")
	write(t, e, "f")
	if got := e.ScreenText(); got != "abcde\nf" {
		t.Fatalf("wrapped screen = %q", got)
	}
	if row, col := e.Cursor(); row != 1 || col != 1 {
		t.Fatalf("cursor = %d,%d", row, col)
	}

	e = New(5, 1)
	write(t, e, "abc\rX")
	if got := e.ScreenText(); got != "Xbc" {
		t.Fatalf("carriage return = %q", got)
	}
}

func TestDelayedWrapAndBackspaceTab(t *testing.T) {
	e := New(4, 1)
	write(t, e, "abcd")
	if row, col := e.Cursor(); row != 0 || col != 3 {
		t.Fatalf("delayed wrap cursor = %d,%d", row, col)
	}
	write(t, e, "\bX")
	if got := e.ScreenText(); got != "abXd" {
		t.Fatalf("backspace = %q", got)
	}

	e = New(20, 1)
	write(t, e, "a\tb")
	if got := e.ScreenText(); got != "a       b" {
		t.Fatalf("tab = %q", got)
	}
}

func TestCSICursorAndClear(t *testing.T) {
	e := New(6, 3)
	write(t, e, "abcdef")
	write(t, e, "\x1b[1;3H\x1b[K")
	if got := e.ScreenText(); got != "ab\n\n" {
		t.Fatalf("erase line = %q", got)
	}
	write(t, e, "\x1b[2;3HX")
	if got := e.ScreenText(); got != "ab\n  X\n" {
		t.Fatalf("cursor position = %q", got)
	}
	write(t, e, "\x1b[2J\x1b[H")
	if got := e.ScreenText(); got != "\n\n" {
		t.Fatalf("erase display = %q", got)
	}
}

func TestSGRIsParsedAndStripped(t *testing.T) {
	e := New(20, 1)
	write(t, e, "\x1b[1;31mred\x1b[0m plain")
	if got := e.ScreenText(); got != "red plain" {
		t.Fatalf("SGR text = %q", got)
	}
	row := e.visibleRows()[0]
	if !row[0].style.Bold || row[0].style.Fg != 1 {
		t.Fatalf("red style = %+v", row[0].style)
	}
	if row[3].style.Bold || row[3].style.Fg != -1 {
		t.Fatalf("reset style = %+v", row[3].style)
	}

	e = New(20, 1)
	write(t, e, "\x1b[38;5;200mX\x1b[0m")
	if got := e.ScreenText(); got != "X" {
		t.Fatalf("extended colour text = %q", got)
	}
	if got := e.visibleRows()[0][0].style.Fg; got != -1 {
		t.Fatalf("extended colour should be consumed, got Fg=%d", got)
	}
}

func TestOSCAndDCSAreSkipped(t *testing.T) {
	e := New(20, 2)
	write(t, e, "\x1b]0;title\x07ok")
	if got := e.ScreenText(); got != "ok\n" {
		t.Fatalf("BEL OSC = %q", got)
	}
	write(t, e, "\x1b]2;another\x1b\\!")
	if got := e.ScreenText(); got != "ok!\n" {
		t.Fatalf("ST OSC = %q", got)
	}
	write(t, e, "\x1bPpayload\x1b\\?")
	if got := e.ScreenText(); got != "ok!?\n" {
		t.Fatalf("DCS = %q", got)
	}
}

func TestOSCBufferIsBounded(t *testing.T) {
	e := New(10, 1)
	write(t, e, "\x1b]"+strings.Repeat("x", maxString*2)+"\x07OK")
	if got := e.ScreenText(); got != "OK" {
		t.Fatalf("long OSC = %q", got)
	}
}

func TestAltScreenSwitchAndResize(t *testing.T) {
	e := New(6, 3)
	write(t, e, "main")
	write(t, e, "\x1b[?1049hALT")
	if got := e.ScreenText(); !strings.Contains(got, "ALT") || strings.Contains(got, "main") {
		t.Fatalf("alt screen = %q", got)
	}
	e.Resize(3, 1)
	if got := e.ScreenText(); got != "ALT" {
		t.Fatalf("alt resize = %q", got)
	}
	write(t, e, "\x1b[?1049l")
	if got := e.ScreenText(); !strings.Contains(got, "main") || strings.Contains(got, "ALT") {
		t.Fatalf("main restored = %q", got)
	}
}

func TestUTF8SplitCJKAndCombining(t *testing.T) {
	e := New(8, 2)
	// Split a three-byte rune across Write calls.
	write(t, e, "a\xe7")
	write(t, e, "\x95")
	write(t, e, "\x8cb")
	if got := e.ScreenText(); got != "a界b\n" {
		t.Fatalf("CJK = %q", got)
	}
	if row, col := e.Cursor(); row != 0 || col != 4 {
		t.Fatalf("CJK cursor = %d,%d", row, col)
	}

	e = New(4, 1)
	write(t, e, "e\u0301x")
	if got := e.ScreenText(); got != "e\u0301x" {
		t.Fatalf("combining = %q", got)
	}

	// A wide rune in a one-column terminal must not overflow.
	e = New(1, 1)
	write(t, e, "界")
	if got := e.ScreenText(); got == "" {
		t.Fatal("wide rune in narrow terminal disappeared")
	}
}

func TestScrollbackIsBounded(t *testing.T) {
	e := New(4, 2)
	for i := 0; i < maxScrollback+20; i++ {
		write(t, e, "x\n")
	}
	if len(e.scrollback) > maxScrollback {
		t.Fatalf("scrollback = %d", len(e.scrollback))
	}
	lines := e.Lines()
	if len(lines) != maxScrollback+e.rows {
		t.Fatalf("Lines len = %d, want %d", len(lines), maxScrollback+e.rows)
	}
}

func TestResizePreservesBottomAndScrollback(t *testing.T) {
	e := New(5, 2)
	write(t, e, "one\r\ntwo\r\nthree")
	if got := e.ScreenText(); got != "two\nthree" {
		t.Fatalf("before resize = %q", got)
	}
	if len(e.scrollback) != 1 || rowText(e.scrollback[0]) != "one" {
		t.Fatalf("scrollback before resize = %v", e.scrollback)
	}
	e.Resize(8, 3)
	if got := e.ScreenText(); got != "one\ntwo\nthree" {
		t.Fatalf("grow resize = %q", got)
	}
	e.Resize(8, 1)
	if got := e.ScreenText(); got != "three" {
		t.Fatalf("shrink resize = %q", got)
	}
}

func TestResizeShrinkBoundsMainScreenAndAnchors(t *testing.T) {
	// A prompt at the top of a mostly-blank screen survives shrinking;
	// the visible row count must equal the new height, never more.
	e := New(10, 40)
	write(t, e, "PROMPT")
	e.Resize(10, 5)
	if len(e.mainRows) != 5 {
		t.Fatalf("shrunk screen has %d rows, want 5", len(e.mainRows))
	}
	if got := rowText(e.mainRows[0]); got != "PROMPT" {
		t.Fatalf("top row after shrink = %q", got)
	}
	if row, _ := e.Cursor(); row != 0 {
		t.Fatalf("cursor row after shrink = %d", row)
	}
	write(t, e, "x\r\ny")
	if got := e.ScreenText(); got != "PROMPTx\ny\n\n\n" {
		t.Fatalf("screen after shrink write = %q", got)
	}
	e.Resize(10, 40)
	if len(e.mainRows) != 40 || rowText(e.mainRows[0]) != "PROMPTx" {
		t.Fatalf("grow lost prompt: %q", e.ScreenText())
	}

	// A full screen anchors at the last line: shrinking keeps the
	// bottom and moves the dropped top into scrollback.
	e = New(4, 40)
	for i := 0; i < 39; i++ {
		write(t, e, fmt.Sprintf("L%02d\r\n", i))
	}
	write(t, e, "L39")
	e.Resize(4, 5)
	if len(e.mainRows) != 5 {
		t.Fatalf("shrunk screen has %d rows, want 5", len(e.mainRows))
	}
	if got := e.ScreenText(); got != "L35\nL36\nL37\nL38\nL39" {
		t.Fatalf("bottom-anchored shrink = %q", got)
	}
	if len(e.scrollback) != 35 {
		t.Fatalf("scrollback = %d, want 35", len(e.scrollback))
	}
	e.Resize(4, 40)
	if len(e.mainRows) != 40 {
		t.Fatalf("grown screen has %d rows", len(e.mainRows))
	}
	if got := e.ScreenText(); !strings.HasPrefix(got, "L00") || !strings.HasSuffix(got, "L39") {
		t.Fatalf("grow restored screen = %q", got)
	}
}

func TestScrollRegionInsertDeleteAndEraseChars(t *testing.T) {
	e := New(5, 4)
	write(t, e, "a\r\nb\r\nc\r\nd")
	write(t, e, "\x1b[2;4r\x1b[2;1H\x1b[L")
	if got := e.ScreenText(); got != "a\n\nb\nc" {
		t.Fatalf("insert line = %q", got)
	}
	write(t, e, "\x1b[M")
	if got := e.ScreenText(); got != "a\nb\nc\n" {
		t.Fatalf("delete line = %q", got)
	}
	write(t, e, "\x1b[1;1H\x1b[2@")
	if got := e.ScreenText(); got != "  a\nb\nc\n" {
		t.Fatalf("insert chars = %q", got)
	}
	write(t, e, "\x1b[1;1H\x1b[2P")
	if got := e.ScreenText(); got != "a\nb\nc\n" {
		t.Fatalf("delete chars = %q", got)
	}
}

func TestMalformedAndHugeSequencesDoNotPanic(t *testing.T) {
	e := New(10, 4)
	write(t, e, "\x1b[999999999;999999999HX")
	if got := e.ScreenText(); !strings.Contains(got, "X") {
		t.Fatalf("huge params = %q", got)
	}
	write(t, e, "\x1b[")
	write(t, e, "31mred")
	if got := e.ScreenText(); !strings.Contains(got, "red") {
		t.Fatalf("split CSI = %q", got)
	}
	write(t, e, "\x1b[?1049h\x1b]unterminated\x07still text")
	if !strings.Contains(e.ScreenText(), "still text") {
		t.Fatalf("unterminated OSC = %q", e.ScreenText())
	}
	// Cancel a malformed CSI with ESC and continue normally.
	write(t, e, "\x1b[12\x1b[1;1Hok")
	if !strings.Contains(e.ScreenText(), "ok") {
		t.Fatalf("ESC in CSI = %q", e.ScreenText())
	}
}

func TestScrollRegionReverseIndexAndTab(t *testing.T) {
	e := New(6, 3)
	write(t, e, "\x1b[2;3r\x1b[2;1H\x1bMZ")
	if got := e.ScreenText(); !strings.Contains(got, "Z") {
		t.Fatalf("reverse index = %q", got)
	}
	e = New(20, 1)
	write(t, e, "\x1b[1;5H\tX")
	if got := e.ScreenText(); !strings.HasSuffix(got, "X") {
		t.Fatalf("tab after cursor = %q", got)
	}
}
