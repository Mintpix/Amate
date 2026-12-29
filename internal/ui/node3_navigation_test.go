package ui

import (
	"fmt"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func longChatEvents(id string, pairs int) []protocol.Event {
	out := make([]protocol.Event, 0, pairs*2)
	var seq int64
	for i := 1; i <= pairs; i++ {
		seq++
		out = append(out, protocol.Event{Seq: seq, SessionID: id, Type: protocol.EventUserMessage,
			Text: fmt.Sprintf("Question %03d", i)})
		seq++
		out = append(out, protocol.Event{Seq: seq, SessionID: id, Type: protocol.EventTextDone,
			Text: fmt.Sprintf("Answer %03d", i)})
	}
	return out
}

func seedLongChatApp(t *testing.T, pairs int) (*App, *mockBackend, *config.Store, string, *ui.Tester) {
	t.Helper()
	return seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{
			{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
			{ID: "s-2", Name: "Repo two", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
		}
		mb.events["s-1"] = longChatEvents("s-1", pairs)
		mb.events["s-2"] = []protocol.Event{
			{Seq: 1, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "second session"},
		}
	})
}

func TestLongConversationRendersBoundedWindow(t *testing.T) {
	a, _, _, _, tt := seedLongChatApp(t, 500)
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	waitUI(t, tt, func() bool {
		tv := a.threadView("s-1")
		return len(tv.Rows.Peek()) == 1000 &&
			len(tv.VisibleRows.Peek()) == chatWindowSize &&
			tv.HasEarlier.Peek() && !tv.HasLater.Peek()
	})
	tv := a.threadView("s-1")
	tt.Frame()
	if len(tv.rowEls) > chatWindowSize {
		t.Fatalf("laid out %d rows, want at most %d", len(tv.rowEls), chatWindowSize)
	}
	if textsHave(tt, "Question 001") {
		t.Fatalf("off-window first message was rendered: %v", tt.Texts()[:min(10, len(tt.Texts()))])
	}
	if !textsHave(tt, "Answer 500") {
		t.Fatal("latest message missing from tail window")
	}
	// Loading earlier moves the chunk backward, stays bounded, and
	// exposes the newer chunk control.
	click(t, tt, "Load earlier messages")
	waitUI(t, tt, func() bool {
		return tv.winStart == 1000-2*chatWindowSize &&
			len(tv.VisibleRows.Peek()) == chatWindowSize &&
			tv.HasEarlier.Peek() && tv.HasLater.Peek()
	})
	tt.Frame()
	if tv.winStart == 0 || len(tv.rowEls) > chatWindowSize {
		t.Fatalf("earlier chunk not bounded: start=%d els=%d", tv.winStart, len(tv.rowEls))
	}
	if textsHave(tt, "Answer 500") {
		t.Fatal("tail row still rendered after moving to earlier chunk")
	}
	click(t, tt, "Load newer messages")
	waitUI(t, tt, func() bool {
		return tv.winEnd == 1000 && !tv.HasLater.Peek()
	})
	// Search jumps across the window to an old message.
	click(t, tt, "Find in conversation")
	waitUI(t, tt, func() bool { return tv.FindOpen.Peek() })
	focus(t, tt, "Search this conversation")
	tt.Type("Question 001")
	waitUI(t, tt, func() bool {
		return tv.FindStatus.Peek() == "1 of 1" && tv.winStart == 0 &&
			len(tv.VisibleRows.Peek()) <= chatWindowSize
	})
	waitUI(t, tt, func() bool { return textsHave(tt, "Question 001") })
	// Multiple matches navigate with Next/Previous and wrap.
	tv.FindQuery.Set("Question 500")
	a.updateChatFind("s-1")
	tt.Frame()
	if tv.FindStatus.Peek() != "1 of 1" {
		t.Fatalf("tail search status = %q", tv.FindStatus.Peek())
	}
	tv.FindQuery.Set("Question")
	a.updateChatFind("s-1")
	tt.Frame()
	if tv.FindStatus.Peek() != "1 of 500" {
		t.Fatalf("multi-match status = %q", tv.FindStatus.Peek())
	}
	click(t, tt, "Next")
	waitUI(t, tt, func() bool { return tv.FindStatus.Peek() == "2 of 500" })
	click(t, tt, "Previous")
	waitUI(t, tt, func() bool { return tv.FindStatus.Peek() == "1 of 500" })
	// Wrapping backwards to the last match retargets the bounded
	// window to the tail and renders that row.
	click(t, tt, "Previous")
	waitUI(t, tt, func() bool {
		return tv.FindStatus.Peek() == "500 of 500" &&
			tv.winEnd == 1000 && textsHave(tt, "Question 500")
	})
	tv.FindQuery.Set("zzz-no-match")
	a.updateChatFind("s-1")
	tt.Frame()
	if tv.FindStatus.Peek() != "No matches" {
		t.Fatalf("no-match status = %q", tv.FindStatus.Peek())
	}
	click(t, tt, "Close search")
	waitUI(t, tt, func() bool { return !tv.FindOpen.Peek() && tv.FindStatus.Peek() == "" })
}

func TestReadingPositionPersistsAndRestoresAcrossSwitchAndReopen(t *testing.T) {
	a, m, store, path, tt := seedLongChatApp(t, 100)
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		tv := a.threadView("s-1")
		return a.activeID.Peek() == "s-1" && len(tv.Rows.Peek()) == 200 && tv.HasEarlier.Peek()
	})
	tv := a.threadView("s-1")
	// Jump into older history and simulate the reader scrolled away.
	a.scrollToChatItem(tv, 12, s.End)
	tt.Frame()
	tt.Frame()
	waitUI(t, tt, func() bool {
		return len(tv.VisibleRows.Peek()) > 0 && tv.winStart == 0 && !tv.winTail
	})
	// Switch away saves the highest visible sequence (around item 12).
	click(t, tt, "Session: Repo two")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	saved := store.ReadSeq(a.currentHostKey(), "s-1")
	if saved <= 0 || saved >= 150 {
		t.Fatalf("saved read seq = %d, want an older anchor", saved)
	}
	// Switch back restores the older window and scrolls away from tail.
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-1" && len(tv.VisibleRows.Peek()) == chatWindowSize &&
			tv.winStart == 0
	})
	tt.Frame()
	tt.Frame()
	waitUI(t, tt, func() bool {
		return !chatFollowingNewest(tv) && tv.ChatScroll.MaxY()-tv.ChatScroll.Y() > 12
	})
	if tv.winTail {
		t.Fatal("restored older reading position stayed tail-anchored")
	}
	// Reopen a fresh client on the same config and restore again.
	a.Close()
	a2 := NewApp()
	a2.SetAsync(true)
	a2.SetConfigStore(config.OpenPath(path))
	a2.SetLocalEndpoint("http://127.0.0.1:51234", "loctok")
	a2.SetEndpoint("http://127.0.0.1:7777", "tok")
	a2.SetBackend(m)
	a2.newWorkCtx()
	t.Cleanup(a2.Close)
	tt2 := newTester(t, a2.View, 1280, 800)
	tt2.Frame()
	waitUI(t, tt2, func() bool { return a2.online.Peek() && textsHave(tt2, "Session: Repo one") })
	click(t, tt2, "Session: Repo one")
	waitUI(t, tt2, func() bool { return a2.activeID.Peek() == "s-1" })
	waitUI(t, tt2, func() bool {
		tv2 := a2.threadView("s-1")
		return len(tv2.VisibleRows.Peek()) > 0
	})
	tt2.Frame()
	tt2.Frame()
	tv2 := a2.threadView("s-1")
	waitUI(t, tt2, func() bool {
		return !chatFollowingNewest(tv2) && tv2.ChatScroll.MaxY()-tv2.ChatScroll.Y() > 12
	})
	if tv2.winStart != 0 || tv2.winTail {
		t.Fatalf("reopened reading window start=%d tail=%v", tv2.winStart, tv2.winTail)
	}
}

func TestHostSwitchSavesReadingPositionUnderPreviousHost(t *testing.T) {
	a, _, store, _, tt := seedLongChatApp(t, 100)
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		tv := a.threadView("s-1")
		return a.activeID.Peek() == "s-1" && len(tv.Rows.Peek()) == 200 && tv.HasEarlier.Peek()
	})
	tv := a.threadView("s-1")
	a.scrollToChatItem(tv, 12, s.End)
	tt.Frame()
	tt.Frame()
	oldKey := a.hostKey.Peek()
	if oldKey == "" {
		t.Fatal("no host key before switching")
	}
	newReq := connectReq{url: "http://127.0.0.1:8888", token: "tok"}
	newKey := a.hostKeyForReq(newReq)
	a.beginWith(newMock(), newReq)
	tt.Frame()
	if got := store.ReadSeq(oldKey, "s-1"); got <= 0 || got >= 150 {
		t.Fatalf("old host read seq = %d, want older anchor", got)
	}
	if got := store.ReadSeq(newKey, "s-1"); got != 0 {
		t.Fatalf("new host inherited reading position %d", got)
	}
}

func TestStreamingWhileScrolledUpShowsUnreadAndJumpTargets(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{
			{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
		}
		mb.events["s-1"] = longChatEvents("s-1", 50)
		mb.streamLive["s-1"] = make(chan protocol.Event, 4)
	})
	a.SetAsync(true)
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" && len(a.threadView("s-1").Rows.Peek()) == 100 })
	tv := a.threadView("s-1")
	if tv.ChatScroll.MaxY() <= 12 {
		t.Fatalf("conversation did not overflow: maxY=%v", tv.ChatScroll.MaxY())
	}
	tv.ChatScroll.ScrollTo(0, 0)
	tt.Frame()
	waitUI(t, tt, func() bool { return tv.ChatScroll.Y() < 5 })
	yBefore := tv.ChatScroll.Y()
	m.mu.Lock()
	live := m.streamLive["s-1"]
	m.mu.Unlock()
	live <- protocol.Event{Seq: 101, SessionID: "s-1", Type: protocol.EventTextDone, Text: "Brand new answer"}
	waitUI(t, tt, func() bool {
		return tv.NewBelow.Peek() == 1 && textsHave(tt, "1 new messages")
	})
	if tv.ChatScroll.Y() > yBefore+2 {
		t.Fatalf("streaming yanked scrolled-up reader: before=%v after=%v", yBefore, tv.ChatScroll.Y())
	}
	// Jump to first unread lands on the new content and clears the badge.
	click(t, tt, "1 new messages")
	waitUI(t, tt, func() bool {
		return tv.NewBelow.Peek() == 0 && tv.ChatScroll.Y() > yBefore
	})
	// Scroll up again; jump to latest clears unread and reaches bottom.
	tv.ChatScroll.ScrollTo(0, 0)
	tt.Frame()
	live <- protocol.Event{Seq: 102, SessionID: "s-1", Type: protocol.EventTextDone, Text: "Another answer"}
	waitUI(t, tt, func() bool { return tv.NewBelow.Peek() == 1 })
	click(t, tt, "Scroll to bottom")
	waitUI(t, tt, func() bool {
		return tv.NewBelow.Peek() == 0 && tv.ChatScroll.MaxY()-tv.ChatScroll.Y() <= 12
	})
	if tv.NewBelow.Peek() != 0 {
		t.Fatalf("jump to latest left unread=%d", tv.NewBelow.Peek())
	}
}

func TestDuplicateReconnectEventsDoNotInflateUnread(t *testing.T) {
	a, m, _, _, tt := seedSettingsApp(t, func(_ *config.Store, mb *mockBackend) {
		mb.sessions = []protocol.SessionInfo{
			{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle},
		}
		mb.events["s-1"] = longChatEvents("s-1", 50)
		mb.streamLive["s-1"] = make(chan protocol.Event, 4)
	})
	a.SetAsync(true)
	waitUI(t, tt, func() bool { return textsHave(tt, "Session: Repo one") })
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" && len(a.threadView("s-1").Rows.Peek()) == 100 })
	tv := a.threadView("s-1")
	tv.ChatScroll.ScrollTo(0, 0)
	tt.Frame()
	waitUI(t, tt, func() bool { return tv.ChatScroll.Y() < 5 })
	m.mu.Lock()
	live := m.streamLive["s-1"]
	m.mu.Unlock()
	ev := protocol.Event{Seq: 101, SessionID: "s-1", Type: protocol.EventTextDone, Text: "Catch-up answer"}
	live <- ev
	waitUI(t, tt, func() bool { return tv.NewBelow.Peek() == 1 })
	live <- ev
	tt.Frame()
	if tv.NewBelow.Peek() != 1 {
		t.Fatalf("duplicate catch-up event inflated unread to %d", tv.NewBelow.Peek())
	}
	count := 0
	for _, it := range tv.Thread.Items {
		if it.Text == "Catch-up answer" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicate catch-up created %d items", count)
	}
}
