package ui

import (
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func TestComposerMultilineShiftEnterAndEnterSend(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	focus(t, tt, "Message")
	tt.Type("line one")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("line two")
	tt.Frame()
	if got := a.composer.Peek(); got != "line one\nline two" {
		t.Fatalf("Shift+Enter composer = %q", got)
	}
	if len(m.prompts) != 0 {
		t.Fatalf("Shift+Enter sent early: %+v", m.prompts)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(m.prompts) != 1 || !strings.HasSuffix(m.prompts[0], "line one\nline two") {
		t.Fatalf("Enter send = %+v", m.prompts)
	}
	if a.composer.Peek() != "" {
		t.Fatalf("composer not cleared after send: %q", a.composer.Peek())
	}
	// Shift+Enter on an empty draft starts a second line without sending.
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("next")
	tt.Frame()
	if got := a.composer.Peek(); got != "\nnext" {
		t.Fatalf("empty Shift+Enter draft = %q", got)
	}
	if len(m.prompts) != 1 {
		t.Fatalf("empty Shift+Enter sent: %+v", m.prompts)
	}
}

func TestChatScrollToBottomButtonAppearsWhenScrolledUp(t *testing.T) {
	a, _ := seedApp(t)
	// Make a long conversation that overflows the viewport.
	th := a.threads["s-1"]
	for i := range 40 {
		th.ApplyEvent(protocol.Event{Seq: int64(10 + i*2), SessionID: "s-1",
			Type: protocol.EventUserMessage, Text: "question message"})
		th.ApplyEvent(protocol.Event{Seq: int64(11 + i*2), SessionID: "s-1",
			Type: protocol.EventTextDone, Text: "answer message"})
	}
	a.syncThreadByID("s-1")
	tt := newTester(t, a.View, 1280, 600)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	tt.Frame()
	tv := a.threadView("s-1")
	if tv.ChatScroll.MaxY() <= 12 {
		t.Fatalf("conversation did not overflow: maxY=%v", tv.ChatScroll.MaxY())
	}
	if _, ok := tt.Find("Scroll to bottom"); ok {
		t.Fatalf("button shown at the end of the thread")
	}
	tv.ChatScroll.ScrollTo(0, 0)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Scroll to bottom"); !ok {
		t.Fatalf("scroll-to-bottom button missing when scrolled up, texts %q", tt.Texts())
	}
	click(t, tt, "Scroll to bottom")
	waitUI(t, tt, func() bool {
		tt.Advance(50 * time.Millisecond)
		_, visible := tt.Find("Scroll to bottom")
		return !visible
	})
	if tv.ChatScroll.MaxY()-tv.ChatScroll.Y() > 12 {
		t.Fatalf("scroll-to-bottom did not reach end: y=%v max=%v", tv.ChatScroll.Y(), tv.ChatScroll.MaxY())
	}
}
