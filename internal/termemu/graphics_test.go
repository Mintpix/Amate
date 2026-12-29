package termemu

import (
	"encoding/base64"
	"strings"
	"testing"
)

// tinyPNG is a valid 1x1 PNG used for inline graphics tests.
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestKittyGraphicsTransmitChunkDisplayAndBounds(t *testing.T) {
	e := New(20, 5)
	// Split the payload in two chunks with m=1 then m=0.
	raw, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	first := base64.StdEncoding.EncodeToString(raw[:len(raw)/2])
	second := base64.StdEncoding.EncodeToString(raw[len(raw)/2:])
	write(t, e, "\x1b_Ga=T,f=100,m=1,i=7;"+first+"\x1b\\")
	if g := e.Graphics(); len(g) != 0 {
		t.Fatalf("incomplete upload displayed early: %+v", g)
	}
	write(t, e, "\x1b_Ga=T,f=100,m=0,i=7;"+second+"\x1b\\")
	g := e.Graphics()
	if len(g) != 1 || g[0].ID != 7 || g[0].Mime != "image/png" || g[0].Width != 1 || g[0].Height != 1 {
		t.Fatalf("graphics = %+v", g)
	}
	if string(g[0].Data) != string(raw) {
		t.Fatal("graphics payload mismatch")
	}
	// Delete by id.
	write(t, e, "\x1b_Ga=d,i=7\x1b\\")
	if len(e.Graphics()) != 0 {
		t.Fatal("graphic not deleted")
	}
	// Display on erase display mode 2 clears graphics too.
	write(t, e, "\x1b_Ga=T,f=100;"+tinyPNG+"\x1b\\")
	if len(e.Graphics()) != 1 {
		t.Fatal("graphic not displayed")
	}
	write(t, e, "\x1b[2J")
	if len(e.Graphics()) != 0 {
		t.Fatal("erase display did not clear graphics")
	}
	// Boundary: invalid payloads and oversize payloads are ignored.
	write(t, e, "\x1b_Ga=T,f=100;not-base64!\x1b\\")
	write(t, e, "\x1b_Ga=T,f=100;"+base64.StdEncoding.EncodeToString([]byte("plain"))+"\x1b\\")
	if len(e.Graphics()) != 0 {
		t.Fatal("invalid graphic accepted")
	}
	// Count bound: more than maxGraphics keeps only the newest entries.
	for i := range maxGraphics + 3 {
		write(t, e, "\x1b_Ga=T,f=100,i="+intStr(i+1)+";"+tinyPNG+"\x1b\\")
	}
	if got := e.Graphics(); len(got) != maxGraphics {
		t.Fatalf("graphics count = %d, want %d", len(got), maxGraphics)
	}
	if got := e.Graphics(); got[0].ID != 4 {
		t.Fatalf("oldest kept id = %d, want 4", got[0].ID)
	}
	// Reset clears everything.
	write(t, e, "\x1bc")
	if len(e.Graphics()) != 0 {
		t.Fatal("reset did not clear graphics")
	}
}

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestOSC1337InlineImageAndDeleteAll(t *testing.T) {
	e := New(20, 5)
	write(t, e, "\x1b]1337;File=inline=1;name=dot.png:"+tinyPNG+"\x07")
	g := e.Graphics()
	if len(g) != 1 || g[0].Mime != "image/png" || g[0].Row != 0 || g[0].Col != 0 {
		t.Fatalf("osc graphics = %+v", g)
	}
	write(t, e, "\x1b[2;4H\x1b]1337;File=inline=1:"+tinyPNG+"\x1b\\")
	g = e.Graphics()
	if len(g) != 2 || g[1].Row != 1 || g[1].Col != 3 {
		t.Fatalf("second placement = %+v", g)
	}
	write(t, e, "\x1b_Ga=d\x1b\\")
	if len(e.Graphics()) != 0 {
		t.Fatal("delete all failed")
	}
}

func TestDECMouseModeSwitchAndReports(t *testing.T) {
	e := New(20, 5)
	if mode, sgr := e.MouseMode(); mode != 0 || sgr {
		t.Fatalf("default mouse mode = %d/%v", mode, sgr)
	}
	write(t, e, "\x1b[?1000h\x1b[?1006h")
	if mode, sgr := e.MouseMode(); mode != 1000 || !sgr {
		t.Fatalf("mouse mode = %d/%v", mode, sgr)
	}
	write(t, e, "\x1b[?1002h")
	if mode, _ := e.MouseMode(); mode != 1002 {
		t.Fatalf("drag mouse mode = %d", mode)
	}
	write(t, e, "\x1b[?1002l")
	if mode, _ := e.MouseMode(); mode != 0 {
		t.Fatalf("disabled mode = %d", mode)
	}
	write(t, e, "\x1b[?1003h")
	if mode, _ := e.MouseMode(); mode != 1003 {
		t.Fatalf("any-motion mode = %d", mode)
	}
	write(t, e, "\x1b[?1006l\x1b[?1003l")
	if mode, sgr := e.MouseMode(); mode != 0 || sgr {
		t.Fatalf("cleared mouse mode = %d/%v", mode, sgr)
	}

	if got := MouseReport(0, 5, 2, false, true); got != "\x1b[<0;5;2M" {
		t.Fatalf("sgr press = %q", got)
	}
	if got := MouseReport(0, 5, 2, true, true); got != "\x1b[<0;5;2m" {
		t.Fatalf("sgr release = %q", got)
	}
	if got := MouseReport(64, 3, 4, false, true); got != "\x1b[<64;3;4M" {
		t.Fatalf("sgr wheel = %q", got)
	}
	legacy := MouseReport(1, 10, 8, false, false)
	if !strings.HasPrefix(legacy, "\x1b[M") || len(legacy) != 6 || legacy[3] != byte(32+1) || legacy[4] != byte(32+10) || legacy[5] != byte(32+8) {
		t.Fatalf("legacy press = %q", legacy)
	}
	rel := MouseReport(0, 10, 8, true, false)
	if rel[3] != byte(32+3) {
		t.Fatalf("legacy release button = %d", rel[3]-32)
	}
}

func TestSelectionTextExtractsRange(t *testing.T) {
	e := New(20, 3)
	write(t, e, "hello world\r\nsecond line")
	if got := e.SelectionText(0, 0, 0, 4); got != "hello" {
		t.Fatalf("single row selection = %q", got)
	}
	if got := e.SelectionText(0, 6, 1, 5); got != "world\nsecond" {
		t.Fatalf("multi row selection = %q", got)
	}
	// Reversed endpoints normalize.
	if got := e.SelectionText(0, 6, 1, 5); got != e.SelectionText(1, 5, 0, 6) {
		t.Fatal("reversed selection differs")
	}
	// Out-of-bounds clamps rather than panicking.
	if got := e.SelectionText(-5, -5, 99, 99); !strings.Contains(got, "hello world") || !strings.Contains(got, "second line") {
		t.Fatalf("clamped selection = %q", got)
	}
}

func TestClearGraphicsDropsStoredImages(t *testing.T) {
	e := New(20, 4)
	write(t, e, "\x1b]1337;File=inline=1:"+tinyPNG+"\x1b\\")
	if len(e.Graphics()) != 1 {
		t.Fatalf("graphics = %d", len(e.Graphics()))
	}
	e.ClearGraphics()
	if got := e.Graphics(); len(got) != 0 {
		t.Fatalf("graphics after clear = %d", len(got))
	}
}
