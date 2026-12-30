package ui

import (
	"context"
	"encoding/base64"
	"fmt"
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

// TerminalViewState is one attached terminal: a live agent session PTY
// or a standalone shell terminal linked to a session.
type TerminalViewState struct {
	Key        string
	TerminalID string
	SessionID  string
	SessionPTY bool
	Kind       string
	Cwd        string

	Emu *termemu.Emulator

	InputLine  *ui.Signal[string]
	Err        *ui.Signal[string]
	Alive      *ui.Signal[bool]
	Rev        *ui.Signal[int]
	Copied     *ui.Signal[bool]
	Preedit    *ui.Signal[string]
	CtrlSticky *ui.Signal[bool]
	Selection  *ui.Signal[string]
	FindOpen   *ui.Signal[bool]
	FindQuery  *ui.Signal[string]
	FindStatus *ui.Signal[string]
	Scroll     *ui.ScrollState

	copyCancel   func()
	findLines    []int
	findPos      int
	findQuery    string
	selAnchorRow int
	selAnchorCol int
	selActive    bool
	graphicCache map[string]*ui.Bitmap
	imeBase      string
	imeBaseSet   bool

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
	Split    *ui.Signal[bool]
	MenuOpen *ui.Signal[bool]
}

func newTerminalWorkspace() *TerminalWorkspace {
	return &TerminalWorkspace{
		Mode:     ui.NewSignal(0),
		Tabs:     ui.NewSignalFunc([]*TerminalViewState(nil), nil),
		Active:   ui.NewSignal(""),
		Creating: ui.NewSignal(false),
		Err:      ui.NewSignal(""),
		Split:    ui.NewSignal(false),
		MenuOpen: ui.NewSignal(false),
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
	if mode != 0 && a.sessionReadOnly(sid) {
		return
	}
	ws := a.terminalWorkspace(sid)
	ws.Mode.Set(mode)
	if mode == 1 {
		a.closeChatFind(sid)
		a.ensureTerminalForSession(sid)
		return
	}
	a.closeWorkspaceTerminalFind(sid)
}

func (a *App) ensureTerminalForSession(sid string) {
	th := a.threads[sid]
	if th == nil || a.backend == nil || a.sessionReadOnly(sid) {
		return
	}
	ws := a.terminalWorkspace(sid)
	if a.seedAgentSessionPTY(ws, sid, th.Info) {
		return
	}
	if len(ws.Tabs.Peek()) > 0 {
		return
	}
	if ws.Creating.Peek() {
		return
	}
	desiredKind := protocol.TerminalKindShell
	ws.Creating.Set(true)
	ws.Err.Set("")
	gen := a.connGen
	b := a.backend
	cwd := th.Info.Cwd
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
				kind := t.Kind
				if kind == "" {
					kind = protocol.TerminalKindShell
				}
				if t.SessionID == sid && t.Alive && kind == desiredKind {
					info = t
					break
				}
			}
		}
		if info.ID == "" {
			req := protocol.CreateTerminalRequest{
				SessionID: sid, Kind: desiredKind, Cwd: cwd, Cols: 120, Rows: 40,
			}
			if desiredKind == protocol.TerminalKindShell {
				req.Shell = a.terminalShell()
			}
			info, err = b.CreateTerminal(ctx, req)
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

func (a *App) seedAgentSessionPTY(ws *TerminalWorkspace, sid string, info protocol.SessionInfo) bool {
	if info.Agent != protocol.AgentAgy && info.Agent != protocol.AgentPi {
		return false
	}
	a.seedSessionPTY(ws, sid, info.Cwd, info.Agent)
	return true
}

func (a *App) seedSessionPTY(ws *TerminalWorkspace, sid, cwd string, agent protocol.AgentKind) {
	key := termKeySession(sid)
	if ws.find(key) != nil {
		ws.Active.Set(key)
		return
	}
	kind := ""
	if agent == protocol.AgentPi {
		kind = string(protocol.TerminalKindPi)
	}
	ts := &TerminalViewState{
		Key:        key,
		SessionID:  sid,
		SessionPTY: true,
		Kind:       kind,
		Cwd:        cwd,
		Emu:        termemu.New(120, 40),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Copied:     ui.NewSignal(false),
		Preedit:    ui.NewSignal(""),
		CtrlSticky: ui.NewSignal(false),
		Selection:  ui.NewSignal(""),
		FindOpen:   ui.NewSignal(false),
		FindQuery:  ui.NewSignal(""),
		FindStatus: ui.NewSignal(""),
		Scroll:     ui.NewScrollState(),
		Cols:       120,
		Rows:       40,
	}
	tabs := ws.Tabs.Peek()
	next := make([]*TerminalViewState, 0, len(tabs)+1)
	next = append(next, ts)
	next = append(next, tabs...)
	ws.Tabs.Set(next)
	ws.Active.Set(ts.Key)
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
	cwd := th.Info.Cwd
	a.run(func() {
		info, err := b.CreateTerminal(ctx, protocol.CreateTerminalRequest{
			SessionID: sid, Kind: protocol.TerminalKindShell, Cwd: cwd, Shell: a.terminalShell(), Cols: 120, Rows: 40,
		})
		a.post(func() {
			if !a.live(gen) || a.termWS[sid] != ws {
				return
			}
			if err != nil {
				ws.Err.Set("Could not start workspace shell: " + err.Error())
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
	kind := string(info.Kind)
	if kind == "" {
		kind = string(protocol.TerminalKindShell)
	}
	ts := &TerminalViewState{
		Key:        termKeyTerminal(info.ID),
		TerminalID: info.ID,
		SessionID:  sid,
		Kind:       kind,
		Cwd:        info.Cwd,
		Emu:        termemu.New(cols, rows),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(info.Alive),
		Rev:        ui.NewSignal(0),
		Copied:     ui.NewSignal(false),
		Preedit:    ui.NewSignal(""),
		CtrlSticky: ui.NewSignal(false),
		Selection:  ui.NewSignal(""),
		FindOpen:   ui.NewSignal(false),
		FindQuery:  ui.NewSignal(""),
		FindStatus: ui.NewSignal(""),
		Scroll:     ui.NewScrollState(),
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
	if ts.CtrlSticky != nil && ts.CtrlSticky.Peek() {
		ts.CtrlSticky.Set(false)
		if r := []rune(text); len(r) == 1 && r[0] < 128 {
			c := r[0] | 0x20
			if c >= 'a' && c <= 'z' {
				a.sendTerminalInput(ts, []byte{byte(c - 'a' + 1)})
				return
			}
		}
	}
	a.sendTerminalInput(ts, []byte(text+"\r"))
}

var terminalKeyBytesMap = map[string]string{
	"Esc": "\x1b", "Tab": "\t", "Enter": "\r", "Backspace": "\x7f",
	"↑": "\x1b[A", "↓": "\x1b[B", "←": "\x1b[D", "→": "\x1b[C",
	"Home": "\x1b[H", "End": "\x1b[F", "PgUp": "\x1b[5~", "PgDn": "\x1b[6~",
	"Clear": "\x0c", "Ctrl-L": "\x0c",
}

func terminalKeyBytes(key string) string {
	if b, ok := terminalKeyBytesMap[key]; ok {
		return b
	}
	if len(key) == 6 && strings.HasPrefix(key, "Ctrl-") && key[5] >= 'A' && key[5] <= 'Z' {
		return string([]byte{key[5] - 'A' + 1})
	}
	return key
}

func (a *App) sendTerminalKey(ts *TerminalViewState, key string) {
	a.sendTerminalInput(ts, []byte(terminalKeyBytes(key)))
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

// restartTerminalTab replaces a workspace shell with a fresh one in the
// same slot, keeping the session's working directory. An agy session PTY
// belongs to the agent process and cannot be restarted independently.
func (a *App) restartTerminalTab(sid, key string) {
	th := a.threads[sid]
	ws := a.terminalWorkspace(sid)
	old := ws.find(key)
	if th == nil || ws == nil || old == nil || old.SessionPTY || a.backend == nil {
		return
	}
	gen := a.connGen
	b := a.backend
	ctx := a.workCtxOrBG()
	cwd := th.Info.Cwd
	if cwd == "" {
		cwd = old.Cwd
	}
	a.cancelTerminal(old)
	if old.TerminalID != "" {
		a.deleteTerminalAsync(gen, b, old.TerminalID)
	}
	ws.Err.Set("")
	a.run(func() {
		kind := old.Kind
		if kind == "" {
			kind = string(protocol.TerminalKindShell)
		}
		req := protocol.CreateTerminalRequest{
			SessionID: sid, Kind: protocol.TerminalKind(kind), Cwd: cwd, Cols: 120, Rows: 40,
		}
		if req.Kind == protocol.TerminalKindShell {
			req.Shell = a.terminalShell()
		}
		info, err := b.CreateTerminal(ctx, req)
		a.post(func() {
			if !a.live(gen) || a.termWS[sid] != ws {
				return
			}
			if err != nil {
				ws.Err.Set("Could not restart workspace shell: " + err.Error())
				return
			}
			if ws.find(termKeyTerminal(info.ID)) != nil {
				ws.Active.Set(termKeyTerminal(info.ID))
				return
			}
			tabs := ws.Tabs.Peek()
			out := make([]*TerminalViewState, 0, len(tabs))
			at := -1
			for _, t := range tabs {
				if t.Key == key {
					at = len(out)
					continue
				}
				out = append(out, t)
			}
			ws.Tabs.Set(out)
			a.addTerminalTabAt(ws, sid, info, at)
			ws.Active.Set(termKeyTerminal(info.ID))
		})
	})
}

func (a *App) addTerminalTabAt(ws *TerminalWorkspace, sid string, info protocol.TerminalInfo, at int) {
	before := append([]*TerminalViewState(nil), ws.Tabs.Peek()...)
	a.addTerminalTab(ws, sid, info)
	after := ws.Tabs.Peek()
	if at < 0 || at >= len(after)-1 {
		return
	}
	last := after[len(after)-1]
	out := make([]*TerminalViewState, 0, len(after))
	out = append(out, after[:at]...)
	out = append(out, last)
	for _, t := range before[at:] {
		if t.Key != last.Key {
			out = append(out, t)
		}
	}
	ws.Tabs.Set(out)
}

func terminalScreenText(ts *TerminalViewState) string {
	if ts == nil {
		return ""
	}
	if t, ok := ts.desktop.(interface{ Text() string }); ok {
		if s := t.Text(); s != "" {
			return s
		}
	}
	if ts.Emu != nil {
		return ts.Emu.ScreenText()
	}
	return ""
}

func (a *App) copyTerminal(ts *TerminalViewState) {
	text := terminalScreenText(ts)
	if text == "" || a.ctx == nil {
		return
	}
	a.ctx.WriteClipboard(text)
	if ts.Copied != nil {
		ts.Copied.Set(true)
		if ts.copyCancel != nil {
			ts.copyCancel()
		}
		ts.copyCancel = a.ctx.After(1500*time.Millisecond, func() {
			ts.Copied.Set(false)
			ts.copyCancel = nil
		})
	}
}

func (a *App) pasteTerminal(ts *TerminalViewState) {
	if ts == nil || a.ctx == nil {
		return
	}
	text := a.ctx.Clipboard().Text()
	if text == "" {
		return
	}
	if t, ok := ts.desktop.(interface{ Paste(string) }); ok {
		t.Paste(text)
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r")
	a.sendTerminalInput(ts, []byte(text))
}

func terminalFindLines(text, query string) []int {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	var out []int
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(strings.ToLower(line), query) {
			out = append(out, i)
		}
	}
	return out
}

func (a *App) terminalFindStep(ts *TerminalViewState, delta int) {
	if ts == nil || ts.Emu == nil {
		return
	}
	query := ts.FindQuery.Peek()
	fresh := query != ts.findQuery
	if fresh {
		ts.findQuery = query
		ts.findPos = 0
	}
	ts.findLines = terminalFindLines(ts.Emu.ScreenText(), query)
	if len(ts.findLines) == 0 {
		ts.FindStatus.Set(T("No matches"))
		return
	}
	if !fresh {
		ts.findPos = (ts.findPos + delta + len(ts.findLines)) % len(ts.findLines)
	} else if delta < 0 {
		ts.findPos = len(ts.findLines) - 1
	}
	ts.FindStatus.Set(Tf("%d of %d", ts.findPos+1, len(ts.findLines)))
	lineH := a.codeFontDIP() * 1.45
	if ts.Scroll != nil {
		ts.Scroll.ScrollTo(0, float32(ts.findLines[ts.findPos])*lineH)
	}
}

func (a *App) terminalFindBar(ts *TerminalViewState) {
	ui.Show(ts.FindOpen, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true),
			s.Padding(4, 8), s.Background(raisedColor),
			s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
			in := ui.TextInput(ts.FindQuery).Placeholder(T("Find in terminal"))
			in.OnSubmit(func() { a.terminalFindStep(ts, 1) })
			in.Label(T("Find in terminal"))
			in.Style(s.Grow(1), s.MinWidth(80))
			ghostPillButton("Previous").Label(T("Previous match")).
				Style(s.Of(ghostPillStyle, s.MinHeight(32), s.NoShrink(true))).
				OnClick(func() { a.terminalFindStep(ts, -1) })
			ghostPillButton("Next").Label(T("Next match")).
				Style(s.Of(ghostPillStyle, s.MinHeight(32), s.NoShrink(true))).
				OnClick(func() { a.terminalFindStep(ts, 1) })
			ui.Show(func() bool { return ts.FindStatus.Get() != "" }, func() {
				ui.Text(ts.FindStatus).Style(smallMuted, s.NoShrink(true))
			})
			ghostIconButton(iconClose, T("Close terminal find")).
				Style(s.Of(ghostIconStyle, s.MinHeight(32), s.NoShrink(true))).
				OnClick(func() { a.closeTerminalFind(ts) })
		})
	})
}

func (a *App) clearTerminal(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	if ts.Emu != nil {
		_, _ = ts.Emu.Write([]byte("\x1b[2J\x1b[H"))
		ts.Rev.Set(ts.Rev.Peek() + 1)
	}
	a.sendTerminalInput(ts, []byte("\x0c"))
}

// observeTerminalInput handles input-method composition for the pure
// terminal composer. Composed text stays in Preedit and never reaches
// the PTY; commits clear the pre-edit and let the focused TextInput
// deliver the committed text, while Escape cancels a pending pre-edit.
func (a *App) observeTerminalInput(ts *TerminalViewState, ev ui.InputEvent) {
	if ts == nil {
		return
	}
	switch ev.Kind {
	case ui.InputCompose:
		if ev.Text == "" {
			if ts.Preedit != nil {
				ts.Preedit.Set("")
			}
			return
		}
		if ts.Preedit == nil || ts.Preedit.Peek() == "" {
			ts.imeBase = ts.InputLine.Peek()
			ts.imeBaseSet = true
		}
		ts.Preedit.Set(ev.Text)
	case ui.InputText:
		if ts.Preedit != nil && ts.Preedit.Peek() != "" {
			ts.Preedit.Set("")
		}
	case ui.InputKeyDown:
		if ev.Key == ui.KeyEscape && ts.Preedit != nil && ts.Preedit.Peek() != "" {
			a.cancelTerminalPreedit(ts)
		}
	}
}

func (a *App) cancelTerminalPreedit(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	if ts.imeBaseSet && ts.InputLine != nil {
		ts.InputLine.Set(ts.imeBase)
	}
	ts.imeBaseSet = false
	if ts.Preedit != nil {
		ts.Preedit.Set("")
	}
}

func terminalCellAt(a *App, ts *TerminalViewState, x, y float32) (int, int) {
	charW := a.codeFontDIP() * 0.62
	lineH := a.codeFontDIP() * 1.45
	col := int((x - 6) / charW)
	row := int((y - 6) / lineH)
	if col < 0 {
		col = 0
	}
	if row < 0 {
		row = 0
	}
	if ts.Cols > 0 && col >= ts.Cols {
		col = ts.Cols - 1
	}
	if ts.Rows > 0 && row >= ts.Rows {
		row = ts.Rows - 1
	}
	return row, col
}

// observeTerminalPointer selects terminal cells between pointer press and
// release, copies the selected text, and leaves no PTY input behind.
func (a *App) observeTerminalPointer(ts *TerminalViewState, ev ui.InputEvent) {
	if ts == nil || ts.Emu == nil {
		return
	}
	row, col := terminalCellAt(a, ts, ev.X, ev.Y)
	if mode, sgr := ts.Emu.MouseMode(); mode != 0 {
		if ev.Kind != ui.InputPointerDown && ev.Kind != ui.InputPointerUp {
			return
		}
		if ev.Kind == ui.InputPointerUp && ev.Canceled {
			return
		}
		report := termemu.MouseReport(ev.Button, col+1, row+1, ev.Kind == ui.InputPointerUp, sgr)
		if report != "" {
			a.sendTerminalInput(ts, []byte(report))
		}
		return
	}
	if ev.Kind == ui.InputPointerDown {
		if ev.Button == 0 {
			ts.selAnchorRow, ts.selAnchorCol, ts.selActive = row, col, true
		}
		return
	}
	if ev.Kind != ui.InputPointerUp {
		return
	}
	if !ts.selActive || ev.Canceled {
		ts.selActive = false
		return
	}
	ts.selActive = false
	text := strings.TrimRight(strings.TrimSpace(ts.Emu.SelectionText(ts.selAnchorRow, ts.selAnchorCol, row, col)), " ")
	if text == "" || a.ctx == nil {
		return
	}
	a.ctx.WriteClipboard(text)
	if ts.Selection != nil {
		ts.Selection.Set(text)
	}
	if ts.Copied != nil {
		ts.Copied.Set(true)
	}
}

func terminalGraphicBitmap(ts *TerminalViewState, g termemu.Graphic) *ui.Bitmap {
	if len(g.Data) == 0 {
		return nil
	}
	head := g.Data
	if len(head) > 8 {
		head = head[:8]
	}
	key := fmt.Sprintf("%d:%d:%x", g.ID, len(g.Data), head)
	if bm, ok := ts.graphicCache[key]; ok {
		return bm
	}
	bm, err := ui.DecodeBitmapScaled(g.Data, 512)
	if err != nil {
		return nil
	}
	if ts.graphicCache == nil || len(ts.graphicCache) >= 8 {
		ts.graphicCache = map[string]*ui.Bitmap{}
	}
	ts.graphicCache[key] = bm
	return bm
}

func (a *App) terminalGraphicsStrip(ts *TerminalViewState) {
	if ts == nil || ts.Emu == nil || ts.Rev == nil {
		return
	}
	ui.DynamicOn(ts.Rev.Get, func(_ int) {
		gs := ts.Emu.Graphics()
		if len(gs) == 0 {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Overflow(s.ScrollX),
			s.Padding(6, 10), s.Background(chromeColor),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			for _, g := range gs {
				g := g
				if bm := terminalGraphicBitmap(ts, g); bm != nil {
					ui.Box().Style(s.MaxWidth(140), s.MaxHeight(90), s.Radius(6),
						s.BorderWidth(1), s.BorderColor(borderColor), s.Overflow(s.Clip)).Children(func() {
						ui.Image(bm).Style(s.MaxWidth(138), s.MaxHeight(88), s.Overflow(s.Clip))
					})
				} else {
					ui.Text(fmt.Sprintf(T("Image %dx%d"), g.Width, g.Height)).Style(smallMuted)
				}
			}
			ghostPillButton("Clear images").Style(borderedPillStyle()).
				OnClick(func() {
					ts.Emu.ClearGraphics()
					ts.Rev.Set(ts.Rev.Peek() + 1)
				})
		})
	})
}

// renderPureTerminal is the Android/iOS terminal and the desktop fallback.
func (a *App) renderPureTerminal(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	a.startPureTerminalStream(ts)
	root := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).ObserveInput(func(ev ui.InputEvent) {
		a.observeTerminalInput(ts, ev)
	}).Children(func() {
		ui.Show(func() bool { return ts.Err.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center),
				s.Padding(5, 10), s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
				ui.Text(ts.Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Show(func() bool { return !ts.Alive.Get() }, func() {
			ui.Text(T("Terminal closed")).Style(smallMuted)
		})
		ui.ScrollView().TrackScroll(ts.Scroll).Style(s.Grow(1), s.Padding(6), s.Background(deepTerminalBg)).Children(func() {
			ui.Text(func() string {
				ts.Rev.Get()
				screen := ts.Emu.ScreenText()
				if screen == "" {
					return T("Starting terminal…")
				}
				return screen
			}).Selectable().Style(s.Font(a.terminalFontFamily()), s.FontSize(a.codeFontDIP()), s.TextColor(terminalFg)).
				ObserveInput(func(ev ui.InputEvent) { a.observeTerminalPointer(ts, ev) })
		})
		a.terminalGraphicsStrip(ts)
		a.terminalSoftKeys(ts)
		a.terminalPreeditBar(ts)
		// Single rounded composer, same family as the chat one: the
		// borderless input and icon send sit inside one bordered shell.
		ui.Row().Style(
			s.Padding(4, 6, 4, 4),
			s.BorderWidth(1), s.BorderColor(inputBorderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus)),
			s.Radius(10), s.Background(raisedColor),
			s.Align(s.Center), s.Margin(0, 6, 8, 6),
		).Children(func() {
			in := ui.TextInput(ts.InputLine).Placeholder(T("Type a command, Enter to send"))
			in.OnSubmit(func() { a.sendTerminalText(ts) })
			in.Label(T("Terminal input"))
			in.Style(s.Of(borderlessInputStyle(), s.Grow(1)))
			ui.ButtonBase().Label(T("Send")).Style(s.Of(ghostIconStyle, s.Width(32), s.Height(32))).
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
		charW := a.codeFontDIP() * 0.62
		lineH := a.codeFontDIP() * 1.45
		cols := int((sz.Width - 24) / charW)
		rows := int((sz.Height - 110) / lineH)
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
		a.handoffStatusBar()
		// The terminal tab and context strips use separate 36 DIP chrome rows.
		a.terminalTabStrip(id, ws)
		a.terminalContextStrip(id, ws)
		ui.DynamicOn(ws.Active.Get, func(key string) {
			ts := ws.find(key)
			if ts == nil {
				ts = ws.active()
			}
			ui.Show(func() bool { return ts != nil && ws.MenuOpen.Get() }, func() {
				a.terminalActionMenu(id, ws, ts)
			})
		})
		ui.Show(func() bool { return ws.Err.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(5, 10),
				s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
				ui.Text(ws.Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Show(func() bool { return ws.Creating.Get() }, func() {
			ui.Text(T("Starting terminal…")).Style(muted)
		})
		ui.DynamicOn(ws.Active.Get, func(key string) {
			if ts := ws.find(key); ts != nil {
				a.terminalFindBar(ts)
			}
		})
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
			ui.Dynamic(func() {
				tabs := ws.Tabs.Get()
				activeKey := ws.Active.Get()
				if ws.Split.Get() && len(tabs) >= 2 {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
						for i, t := range tabs[:2] {
							if i == 1 {
								ui.Box().Style(s.Width(1), s.Height(s.Fill), s.NoShrink(true),
									s.Background(borderColor))
							}
							ts := t
							ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
								a.renderTerminalPlatform(ts)
							})
						}
					})
					return
				}
				ts := ws.find(activeKey)
				if ts == nil {
					ts = ws.active()
				}
				if ts == nil {
					ui.Text(T("No terminal yet.")).Style(muted)
					return
				}
				a.renderTerminalPlatform(ts)
			})
		})
	})
}

func (a *App) terminalTabStrip(id string, ws *TerminalWorkspace) {
	ui.Row().Style(paneHeaderStyle, s.Height(36), s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
		ui.For(ws.Tabs, func(ts *TerminalViewState) string { return ts.Key }, func(ts *TerminalViewState) {
			active := ui.NewMemo(func() bool { return ws.Active.Get() == ts.Key })
			ui.Row().Style(s.Dynamic(func() s.Attr {
				base := s.Of(s.Gap(0), s.Align(s.Center), s.Radius(6))
				if active.Get() {
					return s.Of(base, s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor))
				}
				return s.Of(base, s.Hover(s.Background(hoverColor)))
			})).Children(func() {
				ui.ButtonBase().Label(func() string { return terminalTabName(ws, ts) }).
					Style(s.Of(s.Padding(4, 2, 4, 8), s.MinHeight(32), s.Gap(5), s.Align(s.Center),
						s.Hover(s.Background(hoverColor)))).
					OnClick(func() { ws.Active.Set(ts.Key) }).Children(func() {
					ui.Icon(iconDot).Style(s.Width(7), s.Height(7), s.Dynamic(func() s.Attr {
						if ts.Alive.Get() {
							return s.TextColor(successColor)
						}
						return s.TextColor(s.Palette.TextMuted)
					}))
					ui.Text(func() string { return terminalTabName(ws, ts) }).Style(
						s.FontSize(12), s.SingleLine(true), s.Dynamic(func() s.Attr {
							if active.Get() {
								return s.Of(s.TextColor(s.Palette.Text), s.FontWeight(s.Medium))
							}
							return s.TextColor(s.Palette.TextMuted)
						}))
				})
				ui.ButtonBase().Label(func() string { return "Close " + terminalTabName(ws, ts) }).
					Style(s.Of(s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
						s.Radius(4), s.TextColor(s.Palette.TextMuted),
						s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))).
					OnClick(func() { a.closeTerminalTab(id, ts.Key) }).Children(func() {
					ui.Icon(iconClose).Style(s.Width(12), s.Height(12))
				})
			})
		})
		ui.ButtonBase().Label(T("+ Shell")).Style(s.Of(s.Padding(4, 8), s.MinHeight(32), s.Gap(4),
			s.Radius(6), s.Align(s.Center), s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))).
			OnClick(func() { a.addShellTerminal(id) }).Children(func() {
			ui.Icon(iconPlus).Style(s.Width(12), s.Height(12))
			ui.Text(T("Shell")).Style(s.FontSize(12), s.SingleLine(true))
		})
	})
}

func (a *App) terminalContextStrip(id string, ws *TerminalWorkspace) {
	ui.DynamicOn(ws.Active.Get, func(key string) {
		ts := ws.find(key)
		if ts == nil {
			ts = ws.active()
		}
		ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Align(s.Center), s.Gap(8),
			s.Padding(0, 10), s.Background(chromeColor),
			s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
			kind := T("Workspace Shell")
			if ts != nil && ts.SessionPTY && ts.Kind == string(protocol.TerminalKindPi) {
				kind = T("Pi session PTY")
			} else if ts != nil && ts.SessionPTY {
				kind = T("agy session PTY")
			} else if ts != nil && ts.Kind == string(protocol.TerminalKindPi) {
				kind = T("Pi")
			}
			ui.Text(kind).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.NoShrink(true), s.SingleLine(true))
			cwd := ""
			if ts != nil {
				cwd = ts.Cwd
			}
			if cwd == "" {
				if th := a.threads[id]; th != nil {
					cwd = th.Info.Cwd
				}
			}
			ui.Text(cwd).Style(s.Font("monospace"), s.FontSize(10), muted,
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			ui.Show(func() bool { return ts != nil }, func() {
				ghostPillButton("More").Label(T("Terminal actions")).
					Style(s.Dynamic(func() s.Attr {
						base := s.Of(borderedPillStyle(), s.NoShrink(true))
						if ws.MenuOpen.Get() {
							return s.Of(base, s.Background(accentSoftColor),
								s.BorderColor(s.Palette.Accent), s.TextColor(s.Palette.Accent))
						}
						return base
					})).Tooltip(T("Terminal actions")).
					OnClick(func() { ws.MenuOpen.Set(!ws.MenuOpen.Peek()) })
			})
		})
	})
}

func (a *App) terminalSoftKeys(ts *TerminalViewState) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Overflow(s.ScrollX), s.Padding(4, 6),
		s.Background(chromeColor), s.BorderWidth(s.Pad(1, 0, 0, 0)),
		s.BorderColor(borderColor)).Children(func() {
		for _, key := range []string{"Esc", "Tab", "Ctrl", "↑", "↓", "←", "→", "Home", "End", "PgUp", "PgDn", "Ctrl-C", "Ctrl-D", "Ctrl-L", "Ctrl-U", "Ctrl-W", "Ctrl-Z", "Enter", "Backspace"} {
			k := key
			if k == "Ctrl" {
				ui.ButtonBase().Label("Ctrl").Tooltip(T("Toggle Ctrl modifier")).Style(s.Dynamic(func() s.Attr {
					base := s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10), s.NoShrink(true), s.FontSize(12))
					if ts.CtrlSticky != nil && ts.CtrlSticky.Get() {
						return s.Of(base, s.Background(s.Palette.Accent),
							s.TextColor(s.Palette.AccentText), s.FontWeight(s.Semibold))
					}
					return base
				})).OnClick(func() {
					if ts.CtrlSticky != nil {
						ts.CtrlSticky.Set(!ts.CtrlSticky.Peek())
					}
				}).Children(func() {
					ui.Text("Ctrl").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
				})
				continue
			}
			ghostPillButton(k).Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10),
				s.NoShrink(true), s.FontSize(12))).OnClick(func() { a.sendTerminalKey(ts, k) })
		}
	})
}

func (a *App) terminalPreeditBar(ts *TerminalViewState) {
	ui.Show(func() bool { return ts.Preedit != nil && ts.Preedit.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true),
			s.Padding(6, 10), s.Background(chromeColor),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			ui.Text(T("Composition")).Style(smallMuted, s.NoShrink(true))
			ui.Text(ts.Preedit).Style(s.Grow(1), s.MinWidth(0), s.Padding(3, 8), s.Radius(6),
				s.Background(accentSoftColor), s.FontSize(12), s.TextColor(s.Palette.Text), s.Wrap(true))
			ghostPillButton("Cancel composition").Style(s.Of(borderedPillStyle(), s.NoShrink(true))).
				OnClick(func() { a.cancelTerminalPreedit(ts) })
		})
	})
}

// terminalActionMenu is the on-demand overflow layer for terminal
// actions that would otherwise crowd the context strip.
func (a *App) terminalActionMenu(sid string, ws *TerminalWorkspace, ts *TerminalViewState) {
	if ts == nil || ws == nil {
		return
	}
	closeMenu := func() { ws.MenuOpen.Set(false) }
	button := func(label, tip string, active func() bool, run func()) ui.Element {
		return ghostPillButton(label).Style(s.Dynamic(func() s.Attr {
			base := s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(2, 10), s.NoShrink(true))
			if active != nil && active() {
				return s.Of(base, s.Background(accentSoftColor), s.TextColor(s.Palette.Accent),
					s.BorderWidth(1), s.BorderColor(s.Palette.Accent))
			}
			return base
		})).Tooltip(T(tip)).OnClick(func() {
			run()
			closeMenu()
		})
	}
	divider := func() {
		ui.Show(func() bool { return !a.narrowViewport() }, func() {
			ui.Box().Style(s.Width(1), s.Height(16), s.NoShrink(true), s.Background(borderColor))
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 10), s.Background(raisedColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(4)).Children(func() {
				copyLabel := T("Copy")
				if ts.Copied != nil && ts.Copied.Get() {
					copyLabel = T("Copied")
				}
				button(copyLabel, "Copy terminal screen", nil, func() { a.copyTerminal(ts) })
				button("Paste", "Paste from clipboard", nil, func() { a.pasteTerminal(ts) })
				button("Find", "Find in terminal", func() bool { return ts.FindOpen.Get() }, func() {
					if ts.FindOpen.Peek() {
						a.closeTerminalFind(ts)
						return
					}
					ts.FindOpen.Set(true)
					ts.FindStatus.Set("")
				})
			})
			divider()
			ui.Row().Style(s.Gap(4)).Children(func() {
				button("Hand off to chat", "Hand off to chat", nil, func() { a.HandOffToChat(sid) })
				button("Split", "Toggle split terminal view", func() bool { return ws.Split.Get() },
					func() { ws.Split.Set(!ws.Split.Peek()) })
			})
			divider()
			ui.Row().Style(s.Gap(4)).Children(func() {
				button("Clear", "Clear the terminal screen", nil, func() { a.clearTerminal(ts) })
				ui.Show(func() bool { return !ts.SessionPTY }, func() {
					button("Restart", "Start a fresh workspace shell in the same directory", nil,
						func() { a.restartTerminalTab(sid, ts.Key) })
				})
			})
		})
	})
}

// shellName numbers a shell tab among the workspace's shell tabs,
// "Shell #N" convention (the first is simply "Shell").
func terminalTabName(ws *TerminalWorkspace, ts *TerminalViewState) string {
	if ts == nil {
		return "Shell"
	}
	if ts.SessionPTY {
		if ts.Kind == string(protocol.TerminalKindPi) {
			return T("Pi PTY")
		}
		return "agy PTY"
	}
	if ts.Kind == string(protocol.TerminalKindPi) {
		return T("Pi")
	}
	return shellName(ws, ts)
}

func shellName(ws *TerminalWorkspace, ts *TerminalViewState) string {
	n := 0
	for _, t := range ws.Tabs.Get() {
		if t.SessionPTY || t.Kind == string(protocol.TerminalKindPi) {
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
