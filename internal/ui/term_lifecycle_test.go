package ui

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
	"amate/internal/termemu"

	"github.com/egoist/mygo/ui"
)

func TestTerminalInputAndResizeAfterCloseAreIgnored(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-1",
		TerminalID: "t-1",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(false),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	ts.closed.Store(true)
	a.sendTerminalInput(ts, []byte("x"))
	a.resizeTerminal(ts, 80, 20)
	m.mu.Lock()
	inputs := len(m.termInputs["t-1"])
	resizes := len(m.termResizes["t-1"])
	m.mu.Unlock()
	if inputs != 0 || resizes != 0 {
		t.Fatalf("closed tab received input/resize = %d/%d", inputs, resizes)
	}
}

func newAsyncTerminalHarness(t *testing.T) (*App, *mockBackend, *ui.Tester, *TerminalViewState) {
	t.Helper()
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.SetAsync(true)
	a.newWorkCtx()
	tt := newTester(t, a.View, 640, 480)
	tt.Frame()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-async",
		TerminalID: "t-async",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	t.Cleanup(func() {
		a.cancelTerminal(ts)
		ts.workerWG.Wait()
	})
	return a, m, tt, ts
}

func TestTerminalAsyncInputKeepsOrder(t *testing.T) {
	a, m, tt, ts := newAsyncTerminalHarness(t)
	for _, s := range []string{"a", "b", "c"} {
		a.sendTerminalInput(ts, []byte(s))
	}
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.termInputs["t-async"]) == 3
	})
	m.mu.Lock()
	reqs := append([]protocol.TerminalInputRequest(nil), m.termInputs["t-async"]...)
	m.mu.Unlock()
	if len(reqs) != 3 {
		t.Fatalf("inputs = %d, want 3", len(reqs))
	}
	var got string
	for _, req := range reqs {
		raw, err := base64.StdEncoding.DecodeString(req.Data)
		if err != nil {
			t.Fatal(err)
		}
		got += string(raw)
	}
	if got != "abc" {
		t.Fatalf("input order = %q", got)
	}
}

func TestTerminalAsyncResizeCoalescesToLatest(t *testing.T) {
	a, m, tt, ts := newAsyncTerminalHarness(t)
	gate := make(chan struct{})
	m.mu.Lock()
	m.resizeGate = gate
	m.mu.Unlock()
	a.resizeTerminal(ts, 80, 20)
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.termResizes["t-async"]) >= 1
	})
	a.resizeTerminal(ts, 90, 20)
	a.resizeTerminal(ts, 100, 20)
	close(gate)
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		got := append([][2]int(nil), m.termResizes["t-async"]...)
		m.mu.Unlock()
		if len(got) < 2 {
			return false
		}
		if got[len(got)-1] != [2]int{100, 20} {
			t.Fatalf("resizes = %v, want latest 100", got)
		}
		for _, sz := range got {
			if sz == [2]int{90, 20} {
				t.Fatalf("obsolete resize delivered: %v", got)
			}
		}
		return true
	})
}

func TestTerminalErrorsScopedAndClearedOnRecovery(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	ts := &TerminalViewState{
		Key:        "terminal:t-err",
		TerminalID: "t-err",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	// Input failure persists in the input scope and unrelated output
	// must not erase it.
	m.mu.Lock()
	m.termInputErr = errors.New("input failed")
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("x"))
	if ts.Err.Peek() != "input failed" || terminalError(ts, "input") != "input failed" {
		t.Fatalf("input failure = %q/%q", ts.Err.Peek(), terminalError(ts, "input"))
	}
	ts.streamSeq = 1
	ts.streamGen.Store(int64(a.connGen))
	ts.streamSeqA.Store(1)
	a.applyTerminalChunk(a.connGen, ts, 1, protocol.TerminalChunk{
		Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("output")),
	})
	if ts.Err.Peek() != "input failed" {
		t.Fatalf("unrelated output cleared input error: %q", ts.Err.Peek())
	}
	// An overlapping resize failure must not replace the unresolved
	// input error, and resize recovery must leave the input error open.
	m.mu.Lock()
	m.termResizeErr = errors.New("resize failed")
	m.mu.Unlock()
	a.resizeTerminal(ts, 100, 30)
	if terminalError(ts, "resize") != "resize failed" || terminalError(ts, "input") != "input failed" {
		t.Fatalf("overlap errors: input=%q resize=%q", terminalError(ts, "input"), terminalError(ts, "resize"))
	}
	m.mu.Lock()
	m.termResizeErr = nil
	m.mu.Unlock()
	a.resizeTerminal(ts, 110, 30)
	if terminalError(ts, "resize") != "" || ts.Err.Peek() != "input failed" {
		t.Fatalf("resize recovery lost input error: err=%q resize=%q", ts.Err.Peek(), terminalError(ts, "resize"))
	}
	// Input recovery clears only the input error.
	m.mu.Lock()
	m.termInputErr = nil
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("ok"))
	if ts.Err.Peek() != "" || terminalError(ts, "input") != "" {
		t.Fatalf("input recovery = %q/%q", ts.Err.Peek(), terminalError(ts, "input"))
	}
	// Resize failure survives an input success and clears only when a
	// resize succeeds.
	m.mu.Lock()
	m.termResizeErr = errors.New("resize failed")
	m.mu.Unlock()
	a.resizeTerminal(ts, 120, 30)
	m.mu.Lock()
	m.termResizeErr = nil
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("still"))
	if ts.Err.Peek() != "resize failed" {
		t.Fatalf("input success cleared resize error: %q", ts.Err.Peek())
	}
	a.resizeTerminal(ts, 130, 30)
	if ts.Err.Peek() != "" {
		t.Fatalf("resize recovery kept error: %q", ts.Err.Peek())
	}
}

func TestTerminalAsyncErrorsSurviveUnrelatedSuccess(t *testing.T) {
	a, m, tt, ts := newAsyncTerminalHarness(t)
	m.mu.Lock()
	m.termInputErr = errors.New("input failed")
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("x"))
	waitUI(t, tt, func() bool { return terminalError(ts, "input") == "input failed" })
	// Fail a resize while input is outstanding, then recover the resize;
	// the state transition from failed -> recovered is the barrier.
	m.mu.Lock()
	m.termResizeErr = errors.New("resize failed")
	m.mu.Unlock()
	a.resizeTerminal(ts, 100, 30)
	waitUI(t, tt, func() bool { return terminalError(ts, "resize") == "resize failed" })
	m.mu.Lock()
	m.termResizeErr = nil
	m.mu.Unlock()
	a.resizeTerminal(ts, 110, 30)
	waitUI(t, tt, func() bool { return terminalError(ts, "resize") == "" })
	if terminalError(ts, "input") != "input failed" || ts.Err.Peek() != "input failed" {
		t.Fatalf("resize recovery lost input error: err=%q input=%q", ts.Err.Peek(), terminalError(ts, "input"))
	}
	m.mu.Lock()
	m.termInputErr = nil
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("ok"))
	waitUI(t, tt, func() bool { return ts.Err.Peek() == "" && terminalError(ts, "input") == "" })
}

func TestTerminalAsyncCloseDiscardsPendingCallbacks(t *testing.T) {
	a, m, tt, ts := newAsyncTerminalHarness(t)
	gate := make(chan struct{})
	m.mu.Lock()
	m.inputGate = gate
	m.mu.Unlock()
	a.sendTerminalInput(ts, []byte("pending"))
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.termInputs["t-async"]) == 1
	})
	a.cancelTerminal(ts)
	close(gate)
	ts.workerWG.Wait()
	tt.Frame()
	if ts.Err.Peek() != "" {
		t.Fatalf("pending callback mutated closed terminal error: %q", ts.Err.Peek())
	}
}

func TestCloseTerminalTabRejectsLateOutputInputAndResize(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-close",
		TerminalID: "t-close",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	ts.streamSeq = 3
	ts.streamGen.Store(1)
	ts.streamSeqA.Store(3)
	ws := newTerminalWorkspace()
	ws.Tabs.Set([]*TerminalViewState{ts})
	ws.Active.Set(ts.Key)
	a.termWS["s-1"] = ws
	a.closeTerminalTab("s-1", ts.Key)
	if !ts.closed.Load() || ts.streamSeqA.Load() != 0 {
		t.Fatalf("closed=%v streamSeqA=%d", ts.closed.Load(), ts.streamSeqA.Load())
	}
	late := base64.StdEncoding.EncodeToString([]byte("late"))
	a.applyTerminalChunk(1, ts, 3, protocol.TerminalChunk{Seq: 4, Data: late})
	if got := strings.TrimSpace(ts.Emu.ScreenText()); got != "" {
		t.Fatalf("late chunk mutated closed tab: %q", got)
	}
	a.sendTerminalInput(ts, []byte("x"))
	a.resizeTerminal(ts, 80, 20)
	m.mu.Lock()
	inputs := len(m.termInputs["t-close"])
	resizes := len(m.termResizes["t-close"])
	m.mu.Unlock()
	if inputs != 0 || resizes != 0 {
		t.Fatalf("closed tab received input/resize = %d/%d", inputs, resizes)
	}
}

func TestTerminalFinalCloseRejectsLaterChunks(t *testing.T) {
	a := NewApp()
	a.connGen = 1
	ts := &TerminalViewState{
		Emu:       termemu.New(20, 4),
		InputLine: ui.NewSignal(""),
		Err:       ui.NewSignal(""),
		Alive:     ui.NewSignal(true),
		Rev:       ui.NewSignal(0),
		Cols:      20,
		Rows:      4,
	}
	ts.streamSeq = 1
	ts.streamGen.Store(1)
	ts.streamSeqA.Store(1)
	a.applyTerminalChunk(1, ts, 1, protocol.TerminalChunk{Seq: 1, Closed: true})
	if !ts.closed.Load() || ts.streamSeqA.Load() != 0 {
		t.Fatalf("final close state closed=%v seq=%d", ts.closed.Load(), ts.streamSeqA.Load())
	}
	late := base64.StdEncoding.EncodeToString([]byte("after-close"))
	a.applyTerminalChunk(1, ts, 1, protocol.TerminalChunk{Seq: 2, Data: late})
	if got := strings.TrimSpace(ts.Emu.ScreenText()); got != "" {
		t.Fatalf("chunk after final close mutated emulator: %q", got)
	}
}

func TestTerminalFinalCloseStopsStreamLoop(t *testing.T) {
	a := NewApp()
	m := newMock()
	m.ptyChunks["s-1"] = []protocol.TerminalChunk{{Seq: 1, Closed: true}}
	a.SetBackend(m)
	a.SetAsync(true)
	// A Tester owns a.ctx so stream posts serialize on Frame instead
	// of racing signal writes inside the worker goroutine.
	tt := newTester(t, a.View, 640, 480)
	tt.Frame()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "session:s-1",
		SessionID:  "s-1",
		SessionPTY: true,
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	ws := a.terminalWorkspace("s-1")
	ws.Tabs.Set(append(ws.Tabs.Peek(), ts))
	a.startPureTerminalStream(ts)
	waitUI(t, tt, func() bool {
		tt.Frame()
		return ts.closed.Load() && !ts.streaming && !ts.Alive.Peek()
	})
	time.Sleep(300 * time.Millisecond)
	if got := m.streamPTYCalls.Load(); got != 1 {
		t.Fatalf("stream calls after final close = %d, want 1", got)
	}
	if ts.streamSeqA.Load() != 0 {
		t.Fatalf("stream ownership still active: %d", ts.streamSeqA.Load())
	}
}

func TestTerminalQueuedChunkCannotMutateClosedTab(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.SetAsync(true)
	tt := newTester(t, a.View, 640, 480)
	tt.Frame()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-1",
		TerminalID: "t-1",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	ws := a.terminalWorkspace("s-1")
	ws.Tabs.Set(append(ws.Tabs.Peek(), ts))
	gen := a.connGen
	if !a.live(gen) {
		t.Fatal("app not live for recorded connection generation")
	}
	ts.streamGen.Store(int64(gen))
	ts.streamSeq = 1
	ts.streamSeqA.Store(1)
	// A final Closed chunk mutates the tab and queues its Alive/Rev
	// post. Closing the tab before Frame must invalidate that queued
	// callback so it cannot touch the closed tab's signals.
	a.applyTerminalChunk(gen, ts, 1, protocol.TerminalChunk{Seq: 1, Closed: true})
	if !ts.closed.Load() || ts.afterSeq.Load() != 1 || ts.streamSeqA.Load() != 0 {
		t.Fatalf("closed chunk mutation missing: closed=%v afterSeq=%d seqA=%d",
			ts.closed.Load(), ts.afterSeq.Load(), ts.streamSeqA.Load())
	}
	if ts.Rev.Peek() != 0 || !ts.Alive.Peek() {
		t.Fatalf("queued callback ran before Frame: rev=%d alive=%v", ts.Rev.Peek(), ts.Alive.Peek())
	}
	a.closeTerminalTab("s-1", "terminal:t-1")
	tt.Frame()
	if got := ts.Rev.Peek(); got != 0 {
		t.Fatalf("queued close callback mutated closed tab: rev=%d", got)
	}
	if ts.Alive.Peek() != true {
		t.Fatal("queued close callback flipped Alive on closed tab")
	}
}

func TestTerminalLiveInputAndResizeAreDelivered(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-2",
		TerminalID: "t-2",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	a.sendTerminalInput(ts, []byte("a"))
	a.sendTerminalInput(ts, []byte("b"))
	a.resizeTerminal(ts, 80, 20)
	m.mu.Lock()
	inputs := len(m.termInputs["t-2"])
	resizes := len(m.termResizes["t-2"])
	m.mu.Unlock()
	if inputs != 2 || resizes != 1 {
		t.Fatalf("live tab input/resize = %d/%d", inputs, resizes)
	}
}

func TestTerminalChunkRejectsStaleBeforeMutation(t *testing.T) {
	a := NewApp()
	a.connGen = 1
	ts := &TerminalViewState{
		Emu:       termemu.New(20, 4),
		InputLine: ui.NewSignal(""),
		Err:       ui.NewSignal(""),
		Alive:     ui.NewSignal(true),
		Rev:       ui.NewSignal(0),
		Cols:      20,
		Rows:      4,
	}
	ts.streamSeq = 2
	ts.streamGen.Store(1)
	ts.streamSeqA.Store(2)
	old := base64.StdEncoding.EncodeToString([]byte("stale"))
	a.applyTerminalChunk(1, ts, 1, protocol.TerminalChunk{Seq: 1, Data: old})
	if got := strings.TrimSpace(ts.Emu.ScreenText()); got != "" {
		t.Fatalf("stale chunk mutated screen: %q", got)
	}
	if ts.afterSeq.Load() != 0 {
		t.Fatalf("stale chunk advanced cursor to %d", ts.afterSeq.Load())
	}
	fresh := base64.StdEncoding.EncodeToString([]byte("ok"))
	a.applyTerminalChunk(1, ts, 2, protocol.TerminalChunk{Seq: 2, Data: fresh})
	if got := strings.TrimSpace(ts.Emu.ScreenText()); got != "ok" {
		t.Fatalf("fresh chunk screen = %q", got)
	}
	// A duplicate sequence must not be written twice.
	a.applyTerminalChunk(1, ts, 2, protocol.TerminalChunk{Seq: 2, Data: fresh})
	if got := strings.TrimSpace(ts.Emu.ScreenText()); got != "ok" {
		t.Fatalf("duplicate chunk screen = %q", got)
	}
}

func TestTerminalActionsCwdCopyPasteClearRestart(t *testing.T) {
	a, m := seedApp(t)
	m.sessions[0].Cwd = "/work/repo"
	a.threads["s-1"].Info.Cwd = "/work/repo"
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-1")
	ts := ws.active()
	if ts == nil || ts.TerminalID != "t-1" {
		t.Fatalf("active terminal = %+v", ts)
	}
	m.mu.Lock()
	if len(m.createTerms) != 1 || m.createTerms[0].Cwd != "/work/repo" || m.createTerms[0].SessionID != "s-1" || m.createTerms[0].Kind != protocol.TerminalKindPi {
		t.Fatalf("terminal create requests = %+v", m.createTerms)
	}
	m.mu.Unlock()
	if !textsHave(tt, "Pi") {
		t.Fatalf("Pi terminal context missing, texts %q", tt.Texts())
	}
	_, _ = ts.Emu.Write([]byte("shell output\r\n"))
	ts.Rev.Set(ts.Rev.Peek() + 1)
	tt.Frame()
	click(t, tt, "Terminal actions")
	click(t, tt, "Copy")
	if got := tt.Clipboard(); !strings.Contains(got, "shell output") {
		t.Fatalf("clipboard = %q", got)
	}
	tt.SetClipboard("echo hi\nls")
	click(t, tt, "Terminal actions")
	click(t, tt, "Paste")
	m.mu.Lock()
	raw, _ := base64.StdEncoding.DecodeString(m.termInputs["t-1"][len(m.termInputs["t-1"])-1].Data)
	m.mu.Unlock()
	if string(raw) != "echo hi\rls" {
		t.Fatalf("paste input = %q", raw)
	}
	click(t, tt, "Terminal actions")
	click(t, tt, "Clear")
	tt.Frame()
	if got := ts.Emu.ScreenText(); strings.Contains(got, "shell output") {
		t.Fatalf("clear did not empty screen: %q", got)
	}
	click(t, tt, "Terminal actions")
	click(t, tt, "Restart")
	tt.Frame()
	ws = a.terminalWorkspace("s-1")
	if len(ws.Tabs.Peek()) != 1 || ws.Tabs.Peek()[0].TerminalID != "t-2" || ws.Active.Peek() != termKeyTerminal("t-2") {
		t.Fatalf("restart tabs=%+v active=%q", ws.Tabs.Peek(), ws.Active.Peek())
	}
	m.mu.Lock()
	lastCreate := m.createTerms[len(m.createTerms)-1]
	deleted := append([]string(nil), m.deletedTerms...)
	m.mu.Unlock()
	if lastCreate.Cwd != "/work/repo" || lastCreate.Kind != protocol.TerminalKindPi {
		t.Fatalf("restart request = %+v", lastCreate)
	}
	if len(deleted) != 1 || deleted[0] != "t-1" {
		t.Fatalf("restart deletes = %v", deleted)
	}
	if !textsHave(tt, "Pi") {
		t.Fatalf("restarted Pi tab labels missing, texts %q", tt.Texts())
	}
}

func TestTerminalAgyContextDistinguishesSessionPTY(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Terminal")
	tt.Frame()
	if !textsHave(tt, "agy session PTY") {
		t.Fatalf("agy context missing, texts %q", tt.Texts())
	}
	click(t, tt, "Terminal actions")
	if _, ok := tt.Find("Restart"); ok {
		t.Fatalf("agy session PTY must not expose shell restart")
	}
}

// Mobile terminal chrome keeps essential tap targets comfortable while
// long key rows remain horizontally scrollable.
func TestPhoneTerminalControlsHaveComfortableTargets(t *testing.T) {
	_, _, tt := seedShotApp(t, 390, 844, true)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	click(t, tt, "Terminal actions")
	for _, label := range []string{"Copy", "Paste", "Clear", "Restart", "Close Pi", "+ Shell", "Esc", "Tab", "Ctrl-C", "Enter", "Ctrl-L"} {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("terminal control %q missing, texts %q", label, tt.Texts())
		}
		if el.H < 32 {
			t.Fatalf("terminal control %q height %.1f < 32 DIP", label, el.H)
		}
	}
}

// Markdown code blocks wrap instead of clipping long lines, and the file
// viewer soft-wraps read-only source at every pane width.
func TestCodeSurfacesWrapLongLines(t *testing.T) {
	a := NewApp()
	if !a.md.WrapCode {
		t.Fatal("markdown code blocks must wrap long lines")
	}
	st := fileEditorState(&protocol.FileReadResponse{Path: "main.go", Content: "package main"})
	if !st.SoftWrap {
		t.Fatal("file viewer must soft-wrap long lines")
	}
}

func TestTerminalContextMoreAndActionTargetsAtWideAndNarrowWidths(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  float32
		height float32
		mobile bool
	}{
		{name: "desktop", width: 1280, height: 800},
		{name: "phone", width: 390, height: 600, mobile: true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			a, _, tt := fullShotSeed(t, tc.width, tc.height, tc.mobile, nil)
			openTerminalChromeSession(t, a, tt, tc.mobile)
			assertTerminalTargetBounds(t, tt, "Terminal actions", tc.width, tc.height, true)
			click(t, tt, "+ Shell")
			waitUI(t, tt, func() bool { return len(a.terminalWorkspace("s-1").Tabs.Peek()) == 2 })
			ws := a.terminalWorkspace("s-1")
			ws.MenuOpen.Set(true)
			tt.Frame()
			assertTerminalMenuTargets(t, tt, tc.width, tc.height)
			assertTerminalMenuStateActions(t, tt, ws)
		})
	}
}

func openTerminalChromeSession(t *testing.T, a *App, tt *ui.Tester, mobile bool) {
	t.Helper()
	if mobile {
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	} else {
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	}
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
}

func assertTerminalTargetBounds(t *testing.T, tt *ui.Tester, label string, width, height float32, rightAligned bool) {
	t.Helper()
	el, ok := tt.Find(label)
	if !ok {
		t.Fatalf("terminal control %q missing, texts %q", label, tt.Texts())
	}
	if el.H < 32 || el.X < 0 || el.X+el.W > width || el.Y < 0 || el.Y+el.H > height {
		t.Fatalf("terminal control %q bounds = (%.1f, %.1f, %.1f, %.1f) outside %.0fx%.0f or below 32 DIP",
			label, el.X, el.Y, el.W, el.H, width, height)
	}
	if rightAligned && el.X+el.W < width-100 {
		t.Fatalf("terminal control %q right edge %.1f is not aligned to %.0f DIP window", label, el.X+el.W, width)
	}
}

func assertTerminalMenuTargets(t *testing.T, tt *ui.Tester, width, height float32) {
	t.Helper()
	for _, label := range []string{"Copy", "Paste", "Find", "Hand off to chat", "Split", "Clear", "Restart"} {
		assertTerminalTargetBounds(t, tt, label, width, height, false)
	}
}

func assertTerminalMenuStateActions(t *testing.T, tt *ui.Tester, ws *TerminalWorkspace) {
	t.Helper()
	active := ws.active()
	click(t, tt, "Find")
	if !active.FindOpen.Peek() || ws.MenuOpen.Peek() {
		t.Fatalf("Find action state: open=%v menu=%v", active.FindOpen.Peek(), ws.MenuOpen.Peek())
	}
	click(t, tt, "Terminal actions")
	click(t, tt, "Split")
	if !ws.Split.Peek() || ws.MenuOpen.Peek() {
		t.Fatalf("Split action state: split=%v menu=%v", ws.Split.Peek(), ws.MenuOpen.Peek())
	}
}

func TestPhoneTerminalStickyCtrlAndComposerTargets(t *testing.T) {
	a, _, tt := fullShotSeed(t, 390, 600, true, nil)
	nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	ctrl, ok := tt.Find("Ctrl")
	if !ok || ctrl.H < 32 || ctrl.X < 0 || ctrl.X+ctrl.W > 390 || ctrl.Y+ctrl.H > 600 {
		t.Fatalf("Ctrl target missing or out of bounds: %+v", ctrl)
	}
	click(t, tt, "Ctrl")
	ts := a.terminalWorkspace("s-1").active()
	if !ts.CtrlSticky.Peek() {
		t.Fatal("Ctrl sticky state did not activate")
	}
	tt.Frame()
	if _, ok := tt.Find("Terminal input"); !ok {
		t.Fatalf("terminal composer obscured, texts %q", tt.Texts())
	}
	click(t, tt, "Ctrl")
	if ts.CtrlSticky.Peek() {
		t.Fatal("Ctrl sticky state did not toggle off")
	}
}

func TestPhoneTerminalSoftKeyRowScrollsToTrailingKeys(t *testing.T) {
	a, _, tt := fullShotSeed(t, 390, 600, true, nil)
	nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	click(t, tt, "Terminal")
	waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
	ctrl, ok := tt.Find("Ctrl")
	if !ok {
		t.Fatal("Ctrl soft key missing")
	}
	tt.Scroll(ui.Point{X: 380, Y: ctrl.Y + ctrl.H/2}, 900, 0)
	tt.Frame()
	assertTerminalTargetBounds(t, tt, "Backspace", 390, 600, false)
}
