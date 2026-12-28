package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func seedNode7Phone(t *testing.T, h float32) (*App, *mockBackend, *ui.Tester) {
	t.Helper()
	store := config.OpenPath(t.TempDir() + "/config.json")
	_ = store.SetFontSize(18)
	_ = store.SetDensity("spacious")
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Phone task",
		Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
	m.events["s-1"] = []protocol.Event{
		{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "Run the task"},
		{Seq: 2, SessionID: "s-1", Type: protocol.EventTextDone, Text: "Working on it"},
	}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 390, h)
	tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true})
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 1 })
	return a, m, tt
}

func selectNode7Session(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	a.selectSession("s-1")
	tt.Frame()
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
}

func assertNode7Inside(t *testing.T, tt *ui.Tester, w, h float32, labels ...string) map[string]ui.Rect {
	t.Helper()
	out := make(map[string]ui.Rect, len(labels))
	for _, label := range labels {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s missing (texts %q)", label, tt.Texts())
		}
		if !insideWindow(r, w, h) || r.Y < 48-0.5 {
			t.Fatalf("%s rect %v outside phone window %vx%v", label, r, w, h)
		}
		if r.H < 28 {
			t.Fatalf("%s height %.1f below touch target: %v", label, r.H, r)
		}
		out[label] = r
	}
	return out
}

func TestNode7PhoneRunningProgressAndComposerLargeFont(t *testing.T) {
	for _, h := range []float32{844, 600} {
		t.Run(fmt.Sprintf("h=%.0f", h), func(t *testing.T) {
			a, _, tt := seedNode7Phone(t, h)
			selectNode7Session(t, a, tt)
			a.threads["s-1"].Info.Status = protocol.StatusRunning
			a.threads["s-1"].Progress = "Compiling internal/ui"
			a.syncThreadByID("s-1")
			tt.Frame()
			waitUI(t, tt, func() bool { return textsHave(tt, "Compiling internal/ui") })
			rects := assertNode7Inside(t, tt, 390, h,
				"Message", "New line", "Send", "Stop")
			if rects["New line"].H < 32 || rects["New line"].W < 32 {
				t.Fatalf("New line touch target too small: %+v", rects["New line"])
			}
			progress := findRect(t, tt, "Running…")
			if progress.Y+progress.H > rects["Message"].Y+0.5 {
				t.Fatalf("running progress overlaps composer: progress=%+v message=%+v", progress, rects["Message"])
			}
		})
	}
}

func scrollApprovalIntoView(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	for range 80 {
		content, ok := tt.Find("Pending approvals")
		if !ok {
			t.Fatalf("pending approvals viewport missing: %v", tt.Texts())
		}
		el, found := tt.Find(label)
		if found && el.H > 0 && el.Y >= content.Y-0.5 && el.Y+el.H <= content.Y+content.H+0.5 {
			return el
		}
		dy := float32(24)
		if found && el.Y < content.Y {
			dy = -24
		}
		tt.Scroll(ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2}, 0, dy)
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into pending approvals", label)
	return ui.Rect{}
}

func runNode7MultipleApprovals(t *testing.T, h float32) {
	t.Helper()
	a, m, tt := seedNode7Phone(t, h)
	selectNode7Session(t, a, tt)
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 10, SessionID: "s-1", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-1", SessionID: "s-1",
			Kind: protocol.ApprovalConfirm, Title: "First approval?",
			Message: strings.Repeat("Review the proposed command carefully.\n", 8)}})
	th.ApplyEvent(protocol.Event{Seq: 11, SessionID: "s-1", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{ID: "ap-2", SessionID: "s-1",
			Kind: protocol.ApprovalInput, Title: "Second approval?",
			Message: strings.Repeat("Type the answer after reviewing the details.\n", 8)}})
	a.syncThreadByID("s-1")
	tt.Frame()
	waitUI(t, tt, func() bool {
		return textsHave(tt, "First approval?") && textsHave(tt, "Second approval?")
	})
	assertNode7Inside(t, tt, 390, h, "Yes", "No", "Message", "Send")
	submit := scrollApprovalIntoView(t, tt, "Submit")
	if submit.H < 32 || !insideWindow(submit, 390, h) {
		t.Fatalf("Submit touch target too small/outside: %+v", submit)
	}
	if no := scrollApprovalIntoView(t, tt, "No"); no.H < 32 {
		t.Fatalf("No touch target too small: %+v", no)
	}
	click(t, tt, "No")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1 && m.resolved[0].id == "ap-1" && !m.resolved[0].dec.Allow
	})
	if len(th.Pending) != 1 || th.Pending[0].ID != "ap-2" {
		t.Fatalf("first decision disturbed second approval: %+v", th.Pending)
	}
	answer := scrollApprovalIntoView(t, tt, "Your answer")
	if answer.H < 28 || !insideWindow(answer, 390, h) {
		t.Fatalf("answer input outside viewport: %+v", answer)
	}
	focus(t, tt, "Your answer")
	tt.Type("typed answer")
	submit = scrollApprovalIntoView(t, tt, "Submit")
	if submit.H < 32 || !insideWindow(submit, 390, h) {
		t.Fatalf("Submit touch target too small/outside: %+v", submit)
	}
	click(t, tt, "Submit")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 2 && m.resolved[1].id == "ap-2" &&
			m.resolved[1].dec.Value == "typed answer"
	})
}

func TestNode7PhoneMultipleApprovalsIndependent(t *testing.T) {
	for _, h := range []float32{844, 600} {
		t.Run(fmt.Sprintf("h=%.0f", h), func(t *testing.T) {
			runNode7MultipleApprovals(t, h)
		})
	}
}

func TestNode7PhoneQuestionInputShortViewport(t *testing.T) {
	for _, h := range []float32{844, 600} {
		t.Run(fmt.Sprintf("h=%.0f", h), func(t *testing.T) {
			a, m, tt := seedNode7Phone(t, h)
			selectNode7Session(t, a, tt)
			th := a.threads["s-1"]
			th.ApplyEvent(protocol.Event{Seq: 10, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{ID: "ap-input", SessionID: "s-1",
					Kind: protocol.ApprovalInput, Title: "Release name?", Message: "Use the short name."}})
			a.syncThreadByID("s-1")
			tt.Frame()
			waitUI(t, tt, func() bool { return textsHave(tt, "Release name?") })
			assertNode7Inside(t, tt, 390, h,
				"Your answer", "Submit", "Cancel", "Message", "New line", "Send")
			focus(t, tt, "Your answer")
			tt.Type("v0.3.0")
			click(t, tt, "Submit")
			waitUI(t, tt, func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return len(m.resolved) == 1 && m.resolved[0].id == "ap-input" &&
					m.resolved[0].dec.Value == "v0.3.0"
			})
		})
	}
}

func TestNode7PhoneComposerKeysAndTargets(t *testing.T) {
	for _, h := range []float32{844, 600} {
		t.Run(fmt.Sprintf("h=%.0f", h), func(t *testing.T) {
			a, m, tt := seedNode7Phone(t, h)
			selectNode7Session(t, a, tt)
			focus(t, tt, "Message")
			tt.Type("one")
			tt.Key(ui.Shift, ui.KeyEnter)
			tt.Frame()
			if got := a.composer.Peek(); got != "one\n" {
				t.Fatalf("Shift+Enter composer = %q", got)
			}
			click(t, tt, "New line")
			waitUI(t, tt, func() bool { return a.composer.Peek() == "one\n\n" })
			focus(t, tt, "Message")
			tt.Type("two")
			tt.Frame()
			m.mu.Lock()
			sent := len(m.prompts)
			m.mu.Unlock()
			if sent != 0 {
				t.Fatalf("newline controls sent prompt: %v", m.prompts)
			}
			rect := findRect(t, tt, "New line")
			if rect.H < 32 || !insideWindow(rect, 390, h) {
				t.Fatalf("New line target too small/outside: %+v", rect)
			}
			click(t, tt, "Send")
			waitUI(t, tt, func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return len(m.prompts) == 1 && m.prompts[0] == "s-1:one\n\ntwo"
			})
			focus(t, tt, "Message")
			tt.Type("second")
			tt.Key(0, ui.KeyEnter)
			waitUI(t, tt, func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return len(m.prompts) == 2 && m.prompts[1] == "s-1:second"
			})
		})
	}
}

func TestNode7PhoneNeedsYouOpensSessionAndApproval(t *testing.T) {
	for _, h := range []float32{844, 600} {
		t.Run(fmt.Sprintf("h=%.0f", h), func(t *testing.T) {
			a, m, tt := seedNode7Phone(t, h)
			m.needsYou = []protocol.NeedsYouItem{{SessionID: "s-1", SessionName: "Phone task",
				Agent: protocol.AgentPi, Status: protocol.StatusNeedsYou, Reason: "tool approval"}}
			m.events["s-1"] = append(m.events["s-1"], protocol.Event{
				Seq: 10, SessionID: "s-1", Type: protocol.EventApprovalRequested,
				Approval: &protocol.ApprovalRequest{ID: "ap-needs", SessionID: "s-1",
					Kind: protocol.ApprovalConfirm, Title: "Approve task?"},
			})
			a.needsYou.Set(m.needsYou)
			tt.Frame()
			waitUI(t, tt, func() bool { return textsHave(tt, "Needs you") || textsHave(tt, "需要你") })
			click(t, tt, "Needs you")
			waitUI(t, tt, func() bool { return a.drawerOpen.Peek() })
			for range 3 {
				tt.Advance(300 * time.Millisecond)
				tt.Frame()
			}
			waitUI(t, tt, func() bool { return textsHave(tt, "Needs you (1)") })
			click(t, tt, fmt.Sprintf("Needs you: %s", "Phone task"))
			waitUI(t, tt, func() bool {
				return a.activeID.Peek() == "s-1" && !a.drawerOpen.Peek()
			})
			waitUI(t, tt, func() bool { return textsHave(tt, "Approve task?") })
			assertNode7Inside(t, tt, 390, h, "Yes", "No", "Message", "Send")
		})
	}
}
