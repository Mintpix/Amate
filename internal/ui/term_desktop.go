//go:build !android && !ios

package ui

import (
	"context"
	"encoding/base64"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
)

// renderTerminalPlatform uses libghostty-vt when a real window exists
// and the library loads; every other case falls back to the shared
// pure-Go emulator (including ui.NewTester and a missing library).
func (a *App) renderTerminalPlatform(ts *TerminalViewState) {
	if !a.liveWindow {
		a.renderPureTerminal(ts)
		return
	}
	if ts.desktopFailed {
		a.renderPureTerminal(ts)
		return
	}
	if ts.desktop == nil {
		if err := terminal.Load(); err != nil {
			ts.desktopFailed = true
			a.renderPureTerminal(ts)
			return
		}
		conn := a.newDesktopConn(ts)
		term, err := terminal.New(terminal.Options{
			Conn:          conn,
			Font:          terminal.Font{Size: a.codeFontDIP(), Family: a.terminalFontFamily()},
			OptionAsAlt:   a.optionAsMeta.Peek(),
			CopyOnSelect:  terminalCopyOnSelect(a.copyOnSelect.Peek()),
			NoExitMessage: false,
			OnExit: func(code int) {
				a.post(func() { ts.Alive.Set(false) })
			},
		})
		if err != nil {
			_ = conn.Close()
			ts.desktopFailed = true
			a.renderPureTerminal(ts)
			return
		}
		ts.desktop = term
		ts.desktopConn = conn
		conn.start()
	}
	if term, ok := ts.desktop.(*terminal.Terminal); ok {
		terminal.View(term).Style(s.Width(s.Fill), s.Height(s.Fill)).Focus()
		return
	}
	a.renderPureTerminal(ts)
}

// applyDesktopTerminalFont updates already-open libghostty terminals so
// a change to the terminal/code font size takes effect immediately.
func terminalCopyOnSelect(enabled bool) terminal.CopyOnSelect {
	if enabled {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

func (a *App) applyDesktopTerminalFont(size float32) {
	for _, ws := range a.termWS {
		for _, ts := range ws.Tabs.Peek() {
			if term, ok := ts.desktop.(*terminal.Terminal); ok {
				term.SetFont(terminal.Font{Size: size, Family: a.terminalFontFamily()})
				if a.copyOnSelect != nil {
					term.SetCopyOnSelect(terminalCopyOnSelect(a.copyOnSelect.Peek()))
				}
			}
		}
	}
}

// desktopPTYConn adapts an amated terminal/session-PTY SSE stream to
// terminal.Options.Conn.
type desktopPTYConn struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	chunks chan []byte

	input    func([]byte) error
	resizeFn func(int, int) error

	app        *App
	gen        int
	b          Backend
	sid, tid   string
	sessionPTY bool
	ts         *TerminalViewState

	once    sync.Once
	closed  atomic.Bool
	lastSeq atomic.Int64
	pending []byte
}

func (a *App) newDesktopConn(ts *TerminalViewState) *desktopPTYConn {
	parent := a.workCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	c := &desktopPTYConn{
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		chunks: make(chan []byte, 64),
	}
	b := a.backend
	sid, tid, sessionPTY := ts.SessionID, ts.TerminalID, ts.SessionPTY
	c.input = func(p []byte) error {
		req := protocol.TerminalInputRequest{Data: base64.StdEncoding.EncodeToString(p)}
		if sessionPTY {
			return b.SessionPTYInput(ctx, sid, req)
		}
		return b.TerminalInput(ctx, tid, req)
	}
	c.resizeFn = func(cols, rows int) error {
		if sessionPTY {
			return b.SessionPTYResize(ctx, sid, cols, rows)
		}
		return b.TerminalResize(ctx, tid, cols, rows)
	}
	c.app, c.gen = a, a.connGen
	c.b, c.sid, c.tid, c.sessionPTY, c.ts = b, sid, tid, sessionPTY, ts
	return c
}

// start begins the single SSE consumer only after terminal.New has
// accepted the Conn; a failed New must not consume the stream before
// the pure-Go fallback attaches.
func (c *desktopPTYConn) start() {
	go c.streamLoop(c.b, c.sid, c.tid, c.sessionPTY, c.ts)
}

func (c *desktopPTYConn) streamLoop(b Backend, sid, tid string, sessionPTY bool, ts *TerminalViewState) {
	backoff := 200 * time.Millisecond
	for {
		if c.ctx.Err() != nil || c.closed.Load() {
			return
		}
		after := c.lastSeq.Load()
		onChunk := func(ch protocol.TerminalChunk) {
			if c.closed.Load() {
				return
			}
			if c.app != nil {
				c.app.post(func() {
					if c.app.live(c.gen) && !ts.closed.Load() {
						clearTerminalErr(ts, "stream")
					}
				})
			}
			if ch.Seq > 0 {
				if ch.Seq <= c.lastSeq.Load() {
					return
				}
				c.lastSeq.Store(ch.Seq)
				ts.afterSeq.Store(ch.Seq)
			}
			if ch.Data != "" {
				data, err := base64.StdEncoding.DecodeString(ch.Data)
				if err == nil && len(data) > 0 {
					select {
					case c.chunks <- data:
					case <-c.done:
						return
					}
				}
			}
			if ch.Closed {
				_ = c.Close()
			}
		}
		var err error
		if sessionPTY {
			_, err = b.StreamSessionPTY(c.ctx, sid, after, onChunk)
		} else {
			_, err = b.StreamTerminal(c.ctx, tid, after, onChunk)
		}
		if c.ctx.Err() != nil || c.closed.Load() {
			return
		}
		if err != nil && c.app != nil {
			msg := err.Error()
			gen := c.gen
			c.app.post(func() {
				if c.app.live(gen) && !ts.closed.Load() {
					setTerminalErr(ts, "stream", msg)
				}
			})
		}
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(backoff):
			if backoff *= 2; backoff > 3*time.Second {
				backoff = 3 * time.Second
			}
		}
	}
}

func (c *desktopPTYConn) Read(p []byte) (int, error) {
	for {
		if len(c.pending) > 0 {
			n := copy(p, c.pending)
			c.pending = c.pending[n:]
			return n, nil
		}
		select {
		case data := <-c.chunks:
			n := copy(p, data)
			if n < len(data) {
				c.pending = data[n:]
			}
			return n, nil
		default:
		}
		select {
		case <-c.done:
			// Close may race with the last queued chunk. Drain the
			// channel once more before reporting EOF.
			select {
			case data := <-c.chunks:
				n := copy(p, data)
				if n < len(data) {
					c.pending = data[n:]
				}
				return n, nil
			default:
				return 0, io.EOF
			}
		case data := <-c.chunks:
			n := copy(p, data)
			if n < len(data) {
				c.pending = data[n:]
			}
			return n, nil
		}
	}
}

func (c *desktopPTYConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	if err := c.write(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *desktopPTYConn) write(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if c.input == nil {
		return io.ErrClosedPipe
	}
	return c.input(p)
}

func (c *desktopPTYConn) Resize(cols, rows int) error {
	if c.closed.Load() {
		return io.ErrClosedPipe
	}
	if c.resizeFn == nil {
		return io.ErrClosedPipe
	}
	return c.resizeFn(cols, rows)
}

func (c *desktopPTYConn) Close() error {
	c.once.Do(func() {
		c.closed.Store(true)
		c.cancel()
		close(c.done)
	})
	return nil
}
