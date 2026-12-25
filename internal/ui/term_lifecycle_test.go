package ui

import (
	"encoding/base64"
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

func TestTerminalAsyncInputKeepsOrder(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-order",
		TerminalID: "t-order",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	for _, s := range []string{"a", "b", "c"} {
		a.sendTerminalInput(ts, []byte(s))
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.termInputs["t-order"])
		m.mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	m.mu.Lock()
	reqs := append([]protocol.TerminalInputRequest(nil), m.termInputs["t-order"]...)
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
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.SetAsync(true)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	ts := &TerminalViewState{
		Key:        "terminal:t-resize",
		TerminalID: "t-resize",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Cols:       20,
		Rows:       4,
	}
	gate := make(chan struct{})
	m.mu.Lock()
	m.resizeGate = gate
	m.mu.Unlock()
	a.resizeTerminal(ts, 80, 20)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.termResizes["t-resize"])
		m.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	a.resizeTerminal(ts, 90, 20)
	a.resizeTerminal(ts, 100, 20)
	close(gate)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		got := append([][2]int(nil), m.termResizes["t-resize"]...)
		m.mu.Unlock()
		if len(got) >= 2 {
			if got[len(got)-1] != [2]int{100, 20} {
				t.Fatalf("resizes = %v, want latest 100", got)
			}
			for _, sz := range got {
				if sz == [2]int{90, 20} {
					t.Fatalf("obsolete resize delivered: %v", got)
				}
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("resizes did not complete")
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
