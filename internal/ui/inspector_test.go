package ui

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// --- terminal / inspector panes -------------------------------------

func TestTerminalAgyLivePTYAndSoftKeys(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	m.ptyChunks["s-2"] = []protocol.TerminalChunk{{
		Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("agy ready> ")),
	}}
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-2")
	if ws.Mode.Peek() != 1 || ws.Active.Peek() != termKeySession("s-2") {
		t.Fatalf("mode=%v active=%q", ws.Mode.Peek(), ws.Active.Peek())
	}
	ts := ws.active()
	if ts == nil || !ts.SessionPTY {
		t.Fatalf("active terminal = %+v", ts)
	}
	waitUI(t, tt, func() bool { return textsHave(tt, "agy ready>") })
	click(t, tt, "Ctrl-C")
	var inputs []protocol.TerminalInputRequest
	waitUI(t, tt, func() bool {
		inputs = m.ptyInputsSnapshot("s-2")
		return len(inputs) == 1
	})
	raw, _ := base64.StdEncoding.DecodeString(inputs[0].Data)
	if string(raw) != "\x03" {
		t.Fatalf("pty input = %q", raw)
	}
	click(t, tt, "Chat")
	tt.Frame()
	if ws.Mode.Peek() != 0 || !textsHave(tt, "run tests") {
		t.Fatalf("chat state not preserved, mode=%v texts=%q", ws.Mode.Peek(), tt.Texts())
	}
}

func TestPiSessionPTYAndShellTabsAndInput(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-1")
	pi := ws.active()
	if pi == nil || !pi.SessionPTY || pi.TerminalID != "" || pi.Kind != string(protocol.TerminalKindPi) {
		t.Fatalf("active Pi session PTY = %+v", pi)
	}
	if !textsHave(tt, "Pi session PTY") {
		t.Fatalf("Pi session PTY context missing, texts %q", tt.Texts())
	}
	if len(m.createTerms) != 0 {
		t.Fatalf("opening the Pi session PTY created terminals: %+v", m.createTerms)
	}
	click(t, tt, "+ Shell")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 2 || ws.Active.Peek() != termKeyTerminal("t-1") {
		t.Fatalf("tabs = %d active=%q", len(ws.Tabs.Peek()), ws.Active.Peek())
	}
	m.mu.Lock()
	if len(m.createTerms) != 1 || m.createTerms[0].Kind != protocol.TerminalKindShell || m.createTerms[0].SessionID != "s-1" {
		t.Fatalf("independent shell create requests = %+v", m.createTerms)
	}
	m.mu.Unlock()
	focus(t, tt, "Terminal input")
	tt.Type("ls")
	click(t, tt, "Send")
	if len(m.termInputs["t-1"]) != 1 {
		t.Fatalf("term inputs = %+v", m.termInputs)
	}
	raw, _ := base64.StdEncoding.DecodeString(m.termInputs["t-1"][0].Data)
	if string(raw) != "ls\r" {
		t.Fatalf("term input = %q", raw)
	}
	if !textsHave(tt, "Shell") {
		t.Fatalf("shell tab unlabeled, texts %q", tt.Texts())
	}
	click(t, tt, "Close Shell")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 1 || ws.Tabs.Peek()[0] != pi || ws.Active.Peek() != termKeySession("s-1") {
		t.Fatalf("tabs after shell close = %+v active=%q", ws.Tabs.Peek(), ws.Active.Peek())
	}
	tab := find(t, tt, "Pi PTY")
	tt.ClickAt(tab.Center())
	tt.Frame()
	if ws.Active.Peek() != termKeySession("s-1") {
		t.Fatalf("Pi PTY tab not selectable, active=%q", ws.Active.Peek())
	}
}

func TestStaleSnapshotResultDoesNotOverwriteNewerEvent(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	m.snapGate = make(chan struct{})
	m.snapCalled = make(chan struct{})
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	done := a.openPane(panePTY)
	select {
	case <-m.snapCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("snapshot load never reached the backend")
	}
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 5, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy live> "})
	a.syncThreadByID("s-2")
	close(m.snapGate)
	// The done channel closes after the load queued its result post;
	// Frame then runs it, proving the stale REST result was rejected
	// rather than merely not yet drained.
	waitDone(t, "stale snapshot load", done)
	tt.Frame()
	if !textsHave(tt, "agy live>") {
		t.Fatalf("stale REST snapshot overwrote newer event, texts %q", tt.Texts())
	}
	a.openPane(panePTY) // close the pane, then reopen for a fresh load
	tt.Frame()
	a.openPane(panePTY)
	waitUI(t, tt, func() bool { return textsHave(tt, "agy ready>") })
}

func TestPtySnapshotEventUpdatesVisiblePane(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "PTY")
	tt.Frame()
	if !textsHave(tt, "agy ready>") {
		t.Fatalf("pane snapshot missing, texts %q", tt.Texts())
	}
	th := a.threads["s-2"]
	th.ApplyEvent(protocol.Event{Seq: 5, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy new> "})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "agy new>") {
		t.Fatalf("new pty.snapshot did not update pane, texts %q", tt.Texts())
	}
	// A pane refresh beats the same event stream position: replaying
	// the older snapshot must not roll back the refreshed pane, and
	// the next real event still wins.
	tv := a.views["s-2"]
	tv.SnapshotSeq = th.SnapshotSeq
	tv.Snapshot.Set("pane fresh")
	th.ApplyEvent(protocol.Event{Seq: 6, SessionID: "s-2", Type: protocol.EventUserMessage, Text: "tick"})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "pane fresh") {
		t.Fatalf("stale snapshot overwrote pane refresh, texts %q", tt.Texts())
	}
	th.ApplyEvent(protocol.Event{Seq: 7, SessionID: "s-2", Type: protocol.EventPtySnapshot, Text: "agy newest> "})
	a.syncThreadByID("s-2")
	tt.Frame()
	if !textsHave(tt, "agy newest>") {
		t.Fatalf("latest snapshot lost, texts %q", tt.Texts())
	}
}

func TestTabletAndPhoneTerminalGitFilesParity(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{{"tablet", 960, 640}, {"phone", 390, 844}} {
		t.Run(size.name, func(t *testing.T) {
			a, _ := seedApp(t)
			tt := newTester(t, a.View, size.w, size.h)
			tt.Frame()
			selectSession(t, tt, a, "s-1")
			if _, ok := tt.Find("Terminal"); !ok {
				t.Fatalf("%s: Terminal missing, texts %q", size.name, tt.Texts())
			}
			click(t, tt, "Terminal")
			tt.Frame()
			if a.terminalWorkspace("s-1").Mode.Peek() != 1 {
				t.Fatalf("%s: terminal mode not active", size.name)
			}
			if size.name == "phone" {
				// The phone rail lives behind the Inspector entry.
				click(t, tt, "Inspector")
				waitUI(t, tt, func() bool {
					tt.Advance(100 * time.Millisecond)
					_, ok := tt.Find("Git")
					return ok
				})
			}
			for _, label := range []string{"Git", "Files"} {
				if _, ok := tt.Find(label); !ok {
					t.Fatalf("%s: %s button missing, texts %q", size.name, label, tt.Texts())
				}
			}
			click(t, tt, "Git")
			tt.Frame()
			if !textsHave(tt, "staged.go") {
				t.Fatalf("%s: Git inspector missing, texts %q", size.name, tt.Texts())
			}
			if size.name == "phone" && !a.sheetOpen.Peek() {
				t.Fatalf("phone: Git did not open a sheet")
			}
			if a.sheetOpen.Peek() {
				for range 4 {
					tt.Advance(300 * time.Millisecond)
					tt.Frame()
				}
				click(t, tt, "Close")
				tt.Frame()
				for range 4 {
					tt.Advance(300 * time.Millisecond)
					tt.Frame()
				}
			}
			if size.name == "phone" {
				click(t, tt, "Inspector")
				waitUI(t, tt, func() bool {
					tt.Advance(100 * time.Millisecond)
					_, ok := tt.Find("Files")
					return ok
				})
			}
			click(t, tt, "Files")
			tt.Frame()
			if !textsHave(tt, "main.go") {
				t.Fatalf("%s: Files inspector missing, texts %q", size.name, tt.Texts())
			}
		})
	}
}

func TestInspectorsDiffBriefPTY(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Diff")
	tt.Frame()
	if !textsHave(tt, "main.go") || !textsHave(tt, "Workspace diff") {
		t.Fatalf("diff inspector missing, texts %q", tt.Texts())
	}
	click(t, tt, "Brief")
	tt.Frame()
	if !textsHave(tt, "M2 plan") {
		t.Fatalf("brief inspector stale, texts %q", tt.Texts())
	}
	click(t, tt, "PTY")
	tt.Frame()
	if !textsHave(tt, "agy ready>") {
		t.Fatalf("pty inspector missing, texts %q", tt.Texts())
	}
}

func TestInspectorSurvivesChatEvent(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Diff")
	tt.Frame()
	tv := a.threadView("s-1")
	if tv.Diff.Peek() == nil {
		t.Fatal("diff not loaded")
	}
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{Seq: 99, SessionID: "s-1", Type: protocol.EventTextDelta, Text: "more"})
	a.syncThread(tv)
	tt.Frame()
	if tv.Diff.Peek() == nil {
		t.Fatal("chat event cleared an open diff inspector")
	}
}

func TestStaleDiffLoadDoesNotOverwriteNewSession(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	gate := &paneGate{
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
		done:      make(chan struct{}),
		staleDiff: protocol.WorkspaceDiff{Cwd: "/stale"},
	}
	m.diffGate = gate
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Diff")
	select {
	case <-gate.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("diff load did not start")
	}
	selectSession(t, tt, a, "s-2")
	// The pane survives the session switch and reloads for s-2; its
	// sequence bump retires the gated stale load.
	waitUI(t, tt, func() bool { return a.threadView("s-2").Diff.Peek() != nil })
	close(gate.release)
	select {
	case <-gate.done:
	case <-time.After(3 * time.Second):
		t.Fatal("stale diff callback did not run")
	}
	tt.Frame()
	got := a.threadView("s-2").Diff.Peek()
	if got == nil || got.Cwd != m.diff.Cwd {
		t.Fatalf("stale diff overwrote new session: %+v", got)
	}
	// The UI itself shows s-2's reloaded diff content.
	if !textsHave(tt, "Workspace diff") {
		t.Fatalf("diff pane missing after switch, texts %q", tt.Texts())
	}
	for _, f := range m.diff.Files {
		if !textsHave(tt, f.Path) {
			t.Fatalf("new session's %q not shown after switch, texts %q", f.Path, tt.Texts())
		}
	}
	if old := a.threadView("s-1").Diff.Peek(); old != nil {
		t.Fatalf("stale diff applied to old session: %+v", old)
	}
}

func TestWide720BothPanesReachable(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 720, 720)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	// With sidebar and inspector open at the 720 DIP breakpoint, the
	// composer, send, rail and pending approval stay reachable.
	click(t, tt, "Git")
	tt.Frame()
	// Drag the inspector divider right toward the 220 DIP minimum,
	// then back left; the pane never overflows under 220 nor hides
	// the rail, and the composer stays usable.
	split := find(t, tt, "Inspector width")
	c := split.Center()
	w0 := a.inspWidth.Peek()
	tt.Drag(c, ui.Point{X: c.X + 120, Y: c.Y})
	tt.Frame()
	if a.inspWidth.Peek() < 200 || a.inspWidth.Peek() >= w0 {
		t.Fatalf("drag toward min: inspWidth %v -> %v", w0, a.inspWidth.Peek())
	}
	c = find(t, tt, "Inspector width").Center()
	tt.Drag(c, ui.Point{X: c.X - 100, Y: c.Y})
	tt.Frame()
	if a.inspWidth.Peek() > w0 {
		t.Fatalf("drag back: inspWidth %v > %v", a.inspWidth.Peek(), w0)
	}
	rail := find(t, tt, "Inspector rail")
	if rail.X+rail.W > 720 {
		t.Fatalf("rail outside window: %+v", rail)
	}
	for _, label := range []string{"Message", "Git", "Files"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("720 DIP: %q missing, texts %q", label, tt.Texts())
		}
		if r.X < 0 || r.X+r.W > 720 {
			t.Fatalf("720 DIP: %q outside window %+v", label, r)
		}
	}
	th := a.threads["s-2"]
	th.Pending = []*protocol.ApprovalRequest{{
		ID: "ap-720", SessionID: "s-2", Kind: protocol.ApprovalSelect,
		Title: "Pick", Options: []string{"yes", "no"},
	}}
	a.syncThreadByID("s-2")
	tt.Frame()
	click(t, tt, "yes")
	waitUI(t, tt, func() bool { return len(m.resolved) == 1 })
	if m.resolved[0].dec.Value != "yes" {
		t.Fatalf("approval = %+v", m.resolved)
	}
	tt.Frame()
	focus(t, tt, "Message")
	tt.Type("ship it")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool { return len(m.prompts) == 1 })
	if len(m.prompts) != 1 || !strings.HasSuffix(m.prompts[0], ":ship it") {
		t.Fatalf("prompts = %+v", m.prompts)
	}
}

func TestNarrowBarControlsReachable(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 390, 600)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	for _, label := range []string{"☰", "Chat", "Terminal", "Inspector", "Daemon connection", "✕"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("390 DIP: %q missing, texts %q", label, tt.Texts())
		}
		if r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 600 {
			t.Fatalf("390×600: %q outside window %+v", label, r)
		}
	}
	click(t, tt, "Inspector")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		return a.sheetOpen.Peek()
	})
}

func TestNarrowTopBarKeepsSessionTitleWidth(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 600, true)
	nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	for _, label := range []string{"☰", "Needs you", "Chat", "Terminal", "Daemon connection", "Find in conversation", "Inspector", "✕"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.X+r.W > 390 || r.Y < 0 || r.Y+r.H > 600 {
			t.Fatalf("390×600 top bar control %q is missing or clipped: %+v; texts %v", label, r, tt.Texts())
		}
	}
	title := findRect(t, tt, a.activeTitle())
	if title.W < 76 {
		t.Fatalf("active phone title width = %.1f DIP, want at least 76", title.W)
	}
}

func TestPaneSelectionPrunedAcrossSessions(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "PTY")
	tt.Frame()
	if a.inspector.Peek() != panePTY {
		t.Fatalf("inspector = %v", a.inspector.Peek())
	}
	// agy -> pi: the PTY pane downgrades to Git and reloads; its
	// content is visible without clicking Git again.
	selectSession(t, tt, a, "s-1")
	tt.Frame()
	if a.inspector.Peek() != paneGit {
		t.Fatalf("PTY pane did not downgrade, inspector = %v", a.inspector.Peek())
	}
	if !textsHave(tt, "staged.go") {
		t.Fatalf("downgraded Git pane shows no data, texts %q", tt.Texts())
	}
	// Regular panes survive the switch and reload for the new session:
	// the downgraded Git pane stays open for agy, then back for pi.
	selectSession(t, tt, a, "s-2")
	tt.Frame()
	if a.inspector.Peek() != paneGit {
		t.Fatalf("Git pane lost on pi->agy switch, inspector = %v", a.inspector.Peek())
	}
	if !textsHave(tt, "staged.go") {
		t.Fatalf("Git pane not reloaded for agy, texts %q", tt.Texts())
	}
	selectSession(t, tt, a, "s-1")
	tt.Frame()
	if a.inspector.Peek() != paneGit {
		t.Fatalf("Git pane lost on switch, inspector = %v", a.inspector.Peek())
	}
}
