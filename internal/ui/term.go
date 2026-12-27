package ui

import (
	"context"
	"encoding/base64"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"amate/internal/protocol"
	"amate/internal/termemu"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TerminalViewState is one attached terminal: an agy session's live PTY
// or a standalone shell terminal linked to a session.
type TerminalViewState struct {
	Key        string
	TerminalID string
	SessionID  string
	SessionPTY bool

	Emu *termemu.Emulator

	InputLine *ui.Signal[string]
	Err       *ui.Signal[string]
	Alive     *ui.Signal[bool]
	Rev       *ui.Signal[int]

	Cols int
	Rows int

	afterSeq atomic.Int64
	closed   atomic.Bool

	streamMu   sync.Mutex
	streamGen  atomic.Int64
	streamSeqA atomic.Int64
	inputMu    sync.Mutex
	resizeMu   sync.Mutex

	workersOnce  sync.Once
	workerCtx    context.Context
	workerCancel context.CancelFunc
	workerWG     sync.WaitGroup
	inputCh      chan []byte
	resizeCh     chan termSize
	errByKind    map[string]string // operation kind -> latest message (UI thread only)

	streamCancel  context.CancelFunc
	streamSeq     int
	streaming     bool
	desktopFailed bool
	desktop       any
	desktopConn   io.Closer
}

func (t *TerminalViewState) LastSeq() int64 { return t.afterSeq.Load() }

type termSize struct {
	cols, rows int
}

// setTerminalErr records an error tagged with the operation that caused
// it; clearTerminalErr removes only that operation's entry when it later
// succeeds, so unresolved failures of different kinds survive each other
// and neither unrelated output nor another success can hide them.
func setTerminalErr(ts *TerminalViewState, kind, msg string) {
	if ts == nil || ts.Err == nil {
		return
	}
	if ts.errByKind == nil {
		ts.errByKind = map[string]string{}
	}
	ts.errByKind[kind] = msg
	syncTerminalErr(ts)
}

func clearTerminalErr(ts *TerminalViewState, kind string) {
	if ts == nil || ts.Err == nil {
		return
	}
	if _, ok := ts.errByKind[kind]; !ok {
		return
	}
	delete(ts.errByKind, kind)
	syncTerminalErr(ts)
}

func terminalError(ts *TerminalViewState, kind string) string {
	if ts == nil {
		return ""
	}
	return ts.errByKind[kind]
}

func syncTerminalErr(ts *TerminalViewState) {
	for _, kind := range []string{"stream", "input", "resize"} {
		if msg := ts.errByKind[kind]; msg != "" {
			ts.Err.Set(msg)
			return
		}
	}
	ts.Err.Set("")
}

// TerminalWorkspace keeps one session's Chat/Terminal mode and tabs.
type TerminalWorkspace struct {
	Mode     *ui.Signal[int]
	Tabs     *ui.Signal[[]*TerminalViewState]
	Active   *ui.Signal[string]
	Creating *ui.Signal[bool]
	Err      *ui.Signal[string]
}

func newTerminalWorkspace() *TerminalWorkspace {
	return &TerminalWorkspace{
		Mode:     ui.NewSignal(0),
		Tabs:     ui.NewSignalFunc([]*TerminalViewState(nil), nil),
		Active:   ui.NewSignal(""),
		Creating: ui.NewSignal(false),
		Err:      ui.NewSignal(""),
	}
}

func termKeySession(sid string) string { return "session:" + sid }
func termKeyTerminal(id string) string { return "terminal:" + id }

func (a *App) terminalWorkspace(sid string) *TerminalWorkspace {
	ws := a.termWS[sid]
	if ws == nil {
		ws = newTerminalWorkspace()
		a.termWS[sid] = ws
	}
	return ws
}

func (ws *TerminalWorkspace) find(key string) *TerminalViewState {
	for _, ts := range ws.Tabs.Peek() {
		if ts.Key == key {
			return ts
		}
	}
	return nil
}

func (ws *TerminalWorkspace) active() *TerminalViewState {
	if ts := ws.find(ws.Active.Peek()); ts != nil {
		return ts
	}
	tabs := ws.Tabs.Peek()
	if len(tabs) > 0 {
		return tabs[0]
	}
	return nil
}

func (a *App) SetTerminalMode(sid string, mode int) {
	if mode != 0 {
		mode = 1
	}
	ws := a.terminalWorkspace(sid)
	ws.Mode.Set(mode)
	if mode == 1 {
		a.ensureTerminalForSession(sid)
	}
}

func (a *App) ensureTerminalForSession(sid string) {
	th := a.threads[sid]
	if th == nil || a.backend == nil {
		return
	}
	ws := a.terminalWorkspace(sid)
	if len(ws.Tabs.Peek()) > 0 {
		return
	}
	if th.Info.Agent == protocol.AgentAgy {
		ts := &TerminalViewState{
			Key:        termKeySession(sid),
			SessionID:  sid,
			SessionPTY: true,
			Emu:        termemu.New(120, 40),
			InputLine:  ui.NewSignal(""),
			Err:        ui.NewSignal(""),
			Alive:      ui.NewSignal(true),
			Rev:        ui.NewSignal(0),
			Cols:       120,
			Rows:       40,
		}
		ws.Tabs.Set([]*TerminalViewState{ts})
		ws.Active.Set(ts.Key)
		return
	}
	if ws.Creating.Peek() {
		return
	}
	ws.Creating.Set(true)
	ws.Err.Set("")
	gen := a.connGen
	b := a.backend
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		var info protocol.TerminalInfo
		var err error
		list, lerr := b.ListTerminals(ctx)
		if lerr == nil {
			for _, t := range list {
				if t.SessionID == sid && t.Alive {
					info = t
					break
				}
			}
		}
		if info.ID == "" {
			info, err = b.CreateTerminal(ctx, protocol.CreateTerminalRequest{SessionID: sid, Cols: 120, Rows: 40})
		}
		a.post(func() {
			if !a.live(gen) || a.termWS[sid] != ws {
				return
			}
			ws.Creating.Set(false)
			if err != nil {
				ws.Err.Set(err.Error())
				return
			}
			a.addTerminalTab(ws, sid, info)
		})
	})
}

func (a *App) addShellTerminal(sid string) {
	th := a.threads[sid]
	if th == nil || a.backend == nil {
		return
	}
	ws := a.terminalWorkspace(sid)
	ws.Mode.Set(1)
	ws.Err.Set("")
	gen := a.connGen
	b := a.backend
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	a.run(func() {
		info, err := b.CreateTerminal(ctx, protocol.CreateTerminalRequest{SessionID: sid, Cols: 120, Rows: 40})
		a.post(func() {
			if !a.live(gen) || a.termWS[sid] != ws {
				return
			}
			if err != nil {
				ws.Err.Set(err.Error())
				return
			}
			ws.Err.Set("")
			a.addTerminalTab(ws, sid, info)
		})
	})
}

func (a *App) addTerminalTab(ws *TerminalWorkspace, sid string, info protocol.TerminalInfo) {
	if ws.find(termKeyTerminal(info.ID)) != nil {
		ws.Active.Set(termKeyTerminal(info.ID))
		return
	}
	cols, rows := info.Cols, info.Rows
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 40
	}
	ts := &TerminalViewState{
		Key:        termKeyTerminal(info.ID),
		TerminalID: info.ID,
		SessionID:  sid,
		Emu:        termemu.New(cols, rows),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(info.Alive),
		Rev:        ui.NewSignal(0),
		Cols:       cols,
		Rows:       rows,
	}
	tabs := append([]*TerminalViewState(nil), ws.Tabs.Peek()...)
	tabs = append(tabs, ts)
	ws.Tabs.Set(tabs)
	ws.Active.Set(ts.Key)
}

func (a *App) closeTerminalTab(sid, key string) {
	ws := a.terminalWorkspace(sid)
	tabs := ws.Tabs.Peek()
	for i, ts := range tabs {
		if ts.Key != key {
			continue
		}
		out := append([]*TerminalViewState(nil), tabs[:i]...)
		out = append(out, tabs[i+1:]...)
		ws.Tabs.Set(out)
		if ws.Active.Peek() == key {
			if len(out) > 0 {
				ws.Active.Set(out[0].Key)
			} else {
				ws.Active.Set("")
			}
		}
		a.cancelTerminal(ts)
		if !ts.SessionPTY && ts.TerminalID != "" && a.backend != nil {
			a.deleteTerminalAsync(a.connGen, a.backend, ts.TerminalID)
		}
		return
	}
}

func (a *App) cancelTerminal(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	ts.streamMu.Lock()
	ts.closed.Store(true)
	ts.streamGen.Store(0)
	ts.streamSeqA.Store(0)
	// Invalidate queued callbacks from the stream being torn down.
	ts.streamSeq++
	if ts.streamCancel != nil {
		ts.streamCancel()
		ts.streamCancel = nil
	}
	ts.streaming = false
	ts.streamMu.Unlock()
	if ts.workerCancel != nil {
		ts.workerCancel()
		ts.workerCancel = nil
	}
	if ts.desktopConn != nil {
		_ = ts.desktopConn.Close()
		ts.desktopConn = nil
	}
	if c, ok := ts.desktop.(interface{ Close() error }); ok {
		_ = c.Close()
	}
	ts.desktop = nil
}

func (a *App) closeAllTerminals() {
	for _, ws := range a.termWS {
		for _, ts := range ws.Tabs.Peek() {
			a.cancelTerminal(ts)
		}
	}
	a.termWS = map[string]*TerminalWorkspace{}
}

func (a *App) closeSessionTerminals(sid string) {
	ws := a.termWS[sid]
	if ws == nil {
		return
	}
	for _, ts := range ws.Tabs.Peek() {
		a.cancelTerminal(ts)
		if !ts.SessionPTY && ts.TerminalID != "" && a.backend != nil {
			a.deleteTerminalAsync(a.connGen, a.backend, ts.TerminalID)
		}
	}
	delete(a.termWS, sid)
}

func (a *App) deleteTerminalAsync(gen int, b Backend, id string) {
	if b == nil || id == "" {
		return
	}
	scope := "terminal-delete:" + id
	retry := func() {
		if a.live(gen) {
			a.deleteTerminalAsync(gen, b, id)
		}
	}
	a.callError(gen, "Could not delete terminal", scope, nil, func(ctx context.Context) error {
		return b.DeleteTerminal(ctx, id)
	}, retry, nil, nil)
}

func (a *App) startTerminalWorkers(ts *TerminalViewState, b Backend, gen int) {
	ts.workersOnce.Do(func() {
		parent := a.workCtx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithCancel(parent)
		ts.workerCtx, ts.workerCancel = ctx, cancel
		ts.inputCh = make(chan []byte, 64)
		ts.resizeCh = make(chan termSize, 1)
		sessionPTY, sid, tid := ts.SessionPTY, ts.SessionID, ts.TerminalID
		ts.workerWG.Add(2)
		go func() {
			defer ts.workerWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case data := <-ts.inputCh:
					if ctx.Err() != nil || ts.closed.Load() {
						return
					}
					req := protocol.TerminalInputRequest{Data: base64.StdEncoding.EncodeToString(data)}
					var err error
					if sessionPTY {
						err = b.SessionPTYInput(ctx, sid, req)
					} else {
						err = b.TerminalInput(ctx, tid, req)
					}
					callErr := err
					a.post(func() {
						if !a.live(gen) || ts.closed.Load() {
							return
						}
						if callErr != nil {
							setTerminalErr(ts, "input", callErr.Error())
						} else {
							clearTerminalErr(ts, "input")
						}
					})
				}
			}
		}()
		go func() {
			defer ts.workerWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case sz := <-ts.resizeCh:
					if ctx.Err() != nil || ts.closed.Load() {
						return
					}
					var err error
					if sessionPTY {
						err = b.SessionPTYResize(ctx, sid, sz.cols, sz.rows)
					} else {
						err = b.TerminalResize(ctx, tid, sz.cols, sz.rows)
					}
					callErr := err
					a.post(func() {
						if !a.live(gen) || ts.closed.Load() {
							return
						}
						if callErr != nil {
							setTerminalErr(ts, "resize", callErr.Error())
						} else {
							clearTerminalErr(ts, "resize")
						}
					})
				}
			}
		}()
	})
}

func (a *App) sendTerminalInput(ts *TerminalViewState, data []byte) {
	if ts == nil || len(data) == 0 || a.backend == nil || ts.closed.Load() {
		return
	}
	b := a.backend
	gen := a.connGen
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if !a.async {
		req := protocol.TerminalInputRequest{Data: base64.StdEncoding.EncodeToString(data)}
		sessionPTY, sid, tid := ts.SessionPTY, ts.SessionID, ts.TerminalID
		ts.inputMu.Lock()
		defer ts.inputMu.Unlock()
		var err error
		if sessionPTY {
			err = b.SessionPTYInput(ctx, sid, req)
		} else {
			err = b.TerminalInput(ctx, tid, req)
		}
		if err != nil {
			setTerminalErr(ts, "input", err.Error())
		} else {
			clearTerminalErr(ts, "input")
		}
		return
	}
	a.startTerminalWorkers(ts, b, gen)
	select {
	case <-ts.workerCtx.Done():
		return
	case ts.inputCh <- append([]byte(nil), data...):
	default:
		setTerminalErr(ts, "input", "terminal input queue is full")
	}
}

func (a *App) sendTerminalText(ts *TerminalViewState) {
	if ts == nil || strings.TrimSpace(ts.InputLine.Peek()) == "" {
		return
	}
	text := ts.InputLine.Peek()
	ts.InputLine.Set("")
	a.sendTerminalInput(ts, []byte(text+"\r"))
}

func (a *App) sendTerminalKey(ts *TerminalViewState, key string) {
	var data string
	switch key {
	case "Esc":
		data = "\x1b"
	case "Tab":
		data = "\t"
	case "Ctrl-C":
		data = "\x03"
	case "↑":
		data = "\x1b[A"
	case "↓":
		data = "\x1b[B"
	case "←":
		data = "\x1b[D"
	case "→":
		data = "\x1b[C"
	case "Enter":
		data = "\r"
	case "Clear":
		data = "\x0c"
	default:
		data = key
	}
	a.sendTerminalInput(ts, []byte(data))
}

func (a *App) resizeTerminal(ts *TerminalViewState, cols, rows int) {
	if ts == nil || cols <= 0 || rows <= 0 || (ts.Cols == cols && ts.Rows == rows) || ts.closed.Load() {
		return
	}
	ts.Cols, ts.Rows = cols, rows
	ts.Emu.Resize(cols, rows)
	ts.Rev.Set(ts.Rev.Peek() + 1)
	if a.backend == nil {
		return
	}
	b := a.backend
	gen := a.connGen
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if !a.async {
		sessionPTY, sid, tid := ts.SessionPTY, ts.SessionID, ts.TerminalID
		ts.resizeMu.Lock()
		defer ts.resizeMu.Unlock()
		var err error
		if sessionPTY {
			err = b.SessionPTYResize(ctx, sid, cols, rows)
		} else {
			err = b.TerminalResize(ctx, tid, cols, rows)
		}
		if err != nil {
			setTerminalErr(ts, "resize", err.Error())
		} else {
			clearTerminalErr(ts, "resize")
		}
		return
	}
	a.startTerminalWorkers(ts, b, gen)
	sz := termSize{cols: cols, rows: rows}
	select {
	case <-ts.workerCtx.Done():
		return
	default:
	}
	// Keep only the newest size; a slow daemon must not see a queue of
	// obsolete resizes.
	select {
	case ts.resizeCh <- sz:
		return
	default:
	}
	select {
	case <-ts.resizeCh:
	default:
	}
	select {
	case ts.resizeCh <- sz:
	default:
	}
}

func (a *App) startPureTerminalStream(ts *TerminalViewState) {
	if ts == nil || a.backend == nil || !a.async || ts.streaming || ts.closed.Load() {
		return
	}
	parent := a.workCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	ts.streamCancel = cancel
	ts.streamSeq++
	sseq := ts.streamSeq
	ts.streamGen.Store(int64(a.connGen))
	ts.streamSeqA.Store(int64(sseq))
	ts.streaming = true
	gen := a.connGen
	b := a.backend
	sid, tid, sessionPTY := ts.SessionID, ts.TerminalID, ts.SessionPTY
	a.run(func() {
		backoff := 200 * time.Millisecond
		for {
			after := ts.afterSeq.Load()
			var err error
			if sessionPTY {
				_, err = b.StreamSessionPTY(ctx, sid, after, func(ch protocol.TerminalChunk) {
					a.applyTerminalChunk(gen, ts, sseq, ch)
				})
			} else {
				_, err = b.StreamTerminal(ctx, tid, after, func(ch protocol.TerminalChunk) {
					a.applyTerminalChunk(gen, ts, sseq, ch)
				})
			}
			if ctx.Err() != nil || ts.closed.Load() {
				return
			}
			a.post(func() {
				if a.live(gen) && !ts.closed.Load() && ts.streamSeq == sseq && err != nil {
					setTerminalErr(ts, "stream", err.Error())
				}
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff *= 2; backoff > 3*time.Second {
					backoff = 3 * time.Second
				}
			}
		}
	})
}

func (a *App) applyTerminalChunk(gen int, ts *TerminalViewState, sseq int, ch protocol.TerminalChunk) {
	if ts == nil {
		return
	}
	// Ownership check and mutation share streamMu, so closeTerminalTab
	// cannot win between the check and the emulator write.
	ts.streamMu.Lock()
	if sseq <= 0 || ts.closed.Load() || ts.streamGen.Load() != int64(gen) || ts.streamSeqA.Load() != int64(sseq) {
		ts.streamMu.Unlock()
		return
	}
	if ch.Seq > 0 && ch.Seq <= ts.afterSeq.Load() {
		ts.streamMu.Unlock()
		return
	}
	if ch.Seq > 0 {
		ts.afterSeq.Store(ch.Seq)
	}
	if ch.Data != "" {
		if data, err := base64.StdEncoding.DecodeString(ch.Data); err == nil {
			_, _ = ts.Emu.Write(data)
		}
	}
	var cancel context.CancelFunc
	if ch.Closed {
		ts.closed.Store(true)
		ts.streamSeqA.Store(0)
		cancel = ts.streamCancel
		ts.streamCancel = nil
	}
	ts.streamMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.post(func() {
		if !a.live(gen) || ts.streamSeq != sseq {
			return
		}
		if ts.closed.Load() && !ch.Closed {
			return
		}
		if ch.Closed {
			if ts.workerCancel != nil {
				ts.workerCancel()
				ts.workerCancel = nil
			}
			ts.Alive.Set(false)
			ts.streaming = false
		} else {
			clearTerminalErr(ts, "stream")
		}
		ts.Rev.Set(ts.Rev.Peek() + 1)
	})
}

// renderPureTerminal is the Android/iOS terminal and the desktop fallback.
func (a *App) renderPureTerminal(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	a.startPureTerminalStream(ts)
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return ts.Err.Get() != "" }, func() {
			ui.Text(ts.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Show(func() bool { return !ts.Alive.Get() }, func() {
			ui.Text("Terminal closed").Style(smallMuted)
		})
		ui.ScrollView().Style(s.Grow(1), s.Padding(6), s.Background(deepTerminalBg)).Children(func() {
			ui.Text(func() string {
				ts.Rev.Get()
				screen := ts.Emu.ScreenText()
				if screen == "" {
					return "Starting terminal…"
				}
				return screen
			}).Selectable().Style(s.Font("monospace"), s.FontSize(12), s.TextColor(terminalFg))
		})
		// A soft top border separates the scrollable terminal surface
		// from the control strip below it.
		ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX), s.Padding(4, 4, 0, 4),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			for _, key := range []string{"Esc", "Tab", "Ctrl-C", "↑", "↓", "←", "→", "Enter", "Clear"} {
				k := key
				ghostPillButton(k).OnClick(func() { a.sendTerminalKey(ts, k) })
			}
		})
		// Single rounded composer, same family as the chat one: the
		// borderless input and icon send sit inside one bordered shell.
		ui.Row().Style(
			s.Padding(4, 6, 4, 4),
			s.BorderWidth(1), s.BorderColor(inputBorderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus)),
			s.Radius(10), s.Background(raisedColor),
			s.Align(s.Center), s.Margin(0, 6, 8, 6),
		).Children(func() {
			in := ui.TextInput(ts.InputLine).Placeholder("Type a command, Enter to send")
			in.OnSubmit(func() { a.sendTerminalText(ts) })
			in.Label("Terminal input")
			in.Style(s.Of(borderlessInputStyle(), s.Grow(1)))
			ui.ButtonBase().Label("Send").Style(ghostIconStyle).
				OnClick(func() { a.sendTerminalText(ts) }).Children(func() {
				ui.Icon(iconSend).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
					if strings.TrimSpace(ts.InputLine.Get()) == "" {
						return s.TextColor(s.Palette.TextMuted)
					}
					return s.TextColor(s.Palette.Accent)
				}))
			})
		})
	})
	ui.Watch(func() ui.Size { return root.Size().Get() }, func(sz, _ ui.Size) {
		cols := int((sz.Width - 24) / 8)
		rows := int((sz.Height - 110) / 16)
		if cols < 20 {
			cols = 20
		}
		if rows < 5 {
			rows = 5
		}
		ui.AfterFrame(func() { a.resizeTerminal(ts, cols, rows) })
	})
}

func (a *App) terminalBody() {
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	ws := a.terminalWorkspace(id)
	ui.Column().Style(fillStyle).Children(func() {
		a.actionErrorStrip()
		// pane_header_bar: 28 DIP tab strip on the chrome surface.
		ui.Row().Style(paneHeaderStyle, s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
			ui.For(ws.Tabs, func(ts *TerminalViewState) string { return ts.Key }, func(ts *TerminalViewState) {
				active := ui.NewMemo(func() bool { return ws.Active.Get() == ts.Key })
				// A tab: status dot + name + close ×; the active one
				// rests on a raised chip, others are ghosts.
				ui.Row().Style(s.Dynamic(func() s.Attr {
					base := s.Of(s.Gap(0), s.Align(s.Center), s.Radius(6))
					if active.Get() {
						return s.Of(base, s.Background(raisedColor),
							s.BorderWidth(1), s.BorderColor(borderColor))
					}
					return s.Of(base, s.Hover(s.Background(hoverColor)))
				})).Children(func() {
					ui.ButtonBase().Label(func() string {
						if ts.SessionPTY {
							return "agy PTY"
						}
						return "Shell"
					}).Style(s.Of(s.Padding(3, 2, 3, 8), s.Gap(5), s.Align(s.Center),
						s.Hover(s.Background(hoverColor)))).
						OnClick(func() { ws.Active.Set(ts.Key) }).Children(func() {
						ui.Icon(iconDot).Style(s.Width(7), s.Height(7), s.Dynamic(func() s.Attr {
							if ts.Alive.Get() {
								return s.TextColor(successColor)
							}
							return s.TextColor(s.Palette.TextMuted)
						}))
						ui.Text(func() string {
							if ts.SessionPTY {
								return "agy PTY"
							}
							return shellName(ws, ts)
						}).Style(s.FontSize(12), s.SingleLine(true))
					})
					ui.ButtonBase().Label(func() string {
						name := "Shell"
						if ts.SessionPTY {
							name = "agy PTY"
						} else if n := shellName(ws, ts); n != "Shell" {
							name = n
						}
						return "Close " + name
					}).Style(s.Of(s.Width(18), s.Height(18),
						s.Align(s.Center), s.Justify(s.Center), s.Radius(4),
						s.TextColor(s.Palette.TextMuted),
						s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))).
						OnClick(func() { a.closeTerminalTab(id, ts.Key) }).Children(func() {
						ui.Text("×").Style(s.FontSize(11), s.SingleLine(true))
					})
				})
			})
			ui.ButtonBase().Label("+ Shell").Style(s.Of(s.Padding(3, 6), s.Gap(4), s.Radius(6),
				s.Align(s.Center), s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
				s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))).
				OnClick(func() { a.addShellTerminal(id) }).Children(func() {
				ui.Icon(iconPlus).Style(s.Width(12), s.Height(12))
				ui.Text("Shell").Style(s.FontSize(12), s.SingleLine(true))
			})
		})
		ui.Show(func() bool { return ws.Err.Get() != "" }, func() {
			ui.Text(ws.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Show(func() bool { return ws.Creating.Get() }, func() {
			ui.Text("Starting terminal…").Style(muted)
		})
		ui.DynamicOn(ws.Active.Get, func(key string) {
			ts := ws.find(key)
			if ts == nil {
				ts = ws.active()
			}
			if ts == nil {
				ui.Text("No terminal yet — open + Shell.").Style(muted)
				return
			}
			a.renderTerminalPlatform(ts)
		})
	})
}

// shellName numbers a shell tab among the workspace's shell tabs,
// "Shell #N" convention (the first is simply "Shell").
func shellName(ws *TerminalWorkspace, ts *TerminalViewState) string {
	n := 0
	for _, t := range ws.Tabs.Get() {
		if t.SessionPTY {
			continue
		}
		n++
		if t == ts {
			if n > 1 {
				return "Shell #" + strconv.Itoa(n)
			}
			return "Shell"
		}
	}
	return "Shell"
}
