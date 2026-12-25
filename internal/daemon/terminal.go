//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"amate/internal/protocol"
)

// configurePTYMaster puts the PTY master in nonblocking mode using
// SyscallConn, avoiding os.File.Fd which switches Go files back to
// blocking mode. It then verifies that Go's runtime poller supports
// read/write deadlines so cancellation can interrupt blocked drain
// reads and input writes without relying on descriptor closure.
func configurePTYMaster(f *os.File) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var nonblockErr error
	if err := raw.Control(func(fd uintptr) {
		nonblockErr = unix.SetNonblock(int(fd), true)
	}); err != nil {
		return err
	}
	if nonblockErr != nil {
		return nonblockErr
	}
	if err := f.SetReadDeadline(time.Time{}); err != nil {
		return fmt.Errorf("PTY read deadlines unsupported: %w", err)
	}
	if err := f.SetWriteDeadline(time.Time{}); err != nil {
		return fmt.Errorf("PTY write deadlines unsupported: %w", err)
	}
	return nil
}

// ptySetSize resizes a PTY through SyscallConn.Control so it never
// calls File.Fd() and therefore never clears O_NONBLOCK on the master.
func ptySetSize(f *os.File, cols, rows int) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	}); err != nil {
		return err
	}
	return ioctlErr
}

// ptyGetSize reads a PTY's window size without calling File.Fd().
func ptyGetSize(f *os.File) (cols, rows int, err error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var ws *unix.Winsize
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		ws, ioctlErr = unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	}); err != nil {
		return 0, 0, err
	}
	if ioctlErr != nil {
		return 0, 0, ioctlErr
	}
	return int(ws.Col), int(ws.Row), nil
}

// ptyReplayBytes bounds a ptyStream's replay buffer: switching Chat ↔
// Terminal or reconnecting replays the recent screen without unbounded
// memory growth.
const ptyReplayBytes = 256 << 10

// Default terminal dimensions when a request leaves them zero.
const (
	defaultTermCols = 120
	defaultTermRows = 40
)

// validTermSize enforces sane PTY window bounds.
func validTermSize(cols, rows int) error {
	if cols < 20 || cols > 500 || rows < 5 || rows > 300 {
		return fmt.Errorf("invalid terminal size %dx%d", cols, rows)
	}
	return nil
}

// decodeTerminalInput turns TerminalInputRequest into raw bytes
// (base64 Data wins over UTF-8 Text).
func decodeTerminalInput(req protocol.TerminalInputRequest) ([]byte, error) {
	switch {
	case req.Data != "":
		b, err := base64.StdEncoding.DecodeString(req.Data)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 data: %w", err)
		}
		return b, nil
	case req.Text != "":
		return []byte(req.Text), nil
	default:
		return nil, errors.New("empty terminal input")
	}
}

// ptyStream buffers sequenced, base64-encoded PTY output for replay
// and fans out wakeup notifications to live SSE consumers. Both
// standalone shell terminals and an agy session's live PTY share it.
type ptyStream struct {
	mu       sync.Mutex
	chunks   []protocol.TerminalChunk
	bytes    int
	maxBytes int
	seq      int64
	closed   bool
	notifyCh chan struct{}
	done     chan struct{}
}

func newPTYStream(maxBytes int) *ptyStream {
	if maxBytes <= 0 {
		maxBytes = ptyReplayBytes
	}
	return &ptyStream{
		maxBytes: maxBytes,
		notifyCh: make(chan struct{}),
		done:     make(chan struct{}),
	}
}

func (s *ptyStream) signalLocked() {
	close(s.notifyCh)
	s.notifyCh = make(chan struct{})
}

// Append records one read of terminal output as the next sequenced
// chunk, evicting whole oldest chunks past the replay bound.
func (s *ptyStream) Append(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.seq++
	s.chunks = append(s.chunks, protocol.TerminalChunk{
		Seq:  s.seq,
		Data: base64.StdEncoding.EncodeToString(p),
	})
	s.bytes += len(s.chunks[len(s.chunks)-1].Data)
	for s.bytes > s.maxBytes && len(s.chunks) > 1 {
		s.bytes -= len(s.chunks[0].Data)
		s.chunks = s.chunks[1:]
	}
	s.signalLocked()
}

// Close marks the stream ended with one final Closed chunk (empty
// data) and wakes every consumer. Idempotent.
func (s *ptyStream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.seq++
	s.chunks = append(s.chunks, protocol.TerminalChunk{Seq: s.seq, Closed: true})
	s.signalLocked()
	close(s.done)
}

// ReadSince returns the buffered chunks with Seq > seq (oldest first).
func (s *ptyStream) ReadSince(seq int64) []protocol.TerminalChunk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.TerminalChunk
	for _, c := range s.chunks {
		if c.Seq > seq {
			out = append(out, c)
		}
	}
	return out
}

// Notify returns a channel closed on the next Append/Close. Capture
// it BEFORE ReadSince so nothing between drain and wait is missed.
func (s *ptyStream) Notify() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notifyCh
}

// Done closes when the stream has ended.
func (s *ptyStream) Done() <-chan struct{} { return s.done }

// IsClosed reports whether the stream has ended.
func (s *ptyStream) IsClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// LastSeq returns the highest chunk sequence assigned so far.
func (s *ptyStream) LastSeq() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// terminal is one standalone shell PTY owned by a TerminalHub.
type terminal struct {
	mu             sync.Mutex
	writeMu        sync.Mutex // serialises writes without blocking lifecycle ops
	fdMu           sync.Mutex // guards resize/deadlines vs. closePTY descriptor safety
	id             string
	sessionID      string
	name           string
	cwd            string
	cols           int
	rows           int
	alive          bool
	createdAt      time.Time
	closed         bool
	cmd            *exec.Cmd
	ptmx           *os.File
	stream         *ptyStream
	drainDone      chan struct{}
	done           chan struct{}
	doneOnce       sync.Once
	readCancelOnce sync.Once
	waitErr        error
}

func (t *terminal) info() protocol.TerminalInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return protocol.TerminalInfo{
		ID:        t.id,
		SessionID: t.sessionID,
		Name:      t.name,
		Cwd:       t.cwd,
		Cols:      t.cols,
		Rows:      t.rows,
		Alive:     t.alive,
		CreatedAt: t.createdAt,
	}
}

// closePTY closes the PTY master under fdMu so resize cannot race a
// descriptor close/reuse. Safe to call multiple times.
func (t *terminal) closePTY() {
	t.fdMu.Lock()
	defer t.fdMu.Unlock()
	if t.ptmx != nil {
		_ = t.ptmx.Close()
	}
}

// cancelRead expires the master's read deadline exactly once, waking
// a blocked drain even when a descendant still holds the slave open.
func (t *terminal) cancelRead() {
	t.readCancelOnce.Do(func() {
		t.fdMu.Lock()
		defer t.fdMu.Unlock()
		if t.ptmx != nil {
			_ = t.ptmx.SetReadDeadline(time.Now())
		}
	})
}

// cancelWrite expires the master's write deadline so a blocked input
// write returns without waiting for descriptor closure.
func (t *terminal) cancelWrite() {
	t.fdMu.Lock()
	f := t.ptmx
	t.fdMu.Unlock()
	if f != nil {
		_ = f.SetWriteDeadline(time.Now())
	}
}

func (t *terminal) closeDone() {
	t.doneOnce.Do(func() { close(t.done) })
}

// drain reads the PTY continuously so the child never stalls,
// appending every read to the replay stream. It is the ONLY place
// that ends the output stream: the final Closed chunk is written
// strictly after the last successful read, and the PTY descriptor is
// released when reading finishes (natural exit or termination).
func (t *terminal) drain(f *os.File) {
	defer close(t.drainDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			t.stream.Append(buf[:n])
		}
		if err != nil || n == 0 {
			break
		}
	}
	t.stream.Close()
	t.closePTY()
}

// wait reaps the child. It does not close the output stream — drain
// owns that, guaranteeing all output precedes the Closed marker. The
// PTY descriptor is closed by drain; if a descendant still holds the
// slave after process exit so Read remains blocked, cancelRead expires
// the read deadline and wakes drain promptly.
func (t *terminal) wait() {
	err := t.cmd.Wait()
	t.mu.Lock()
	t.waitErr = err
	t.alive = false
	t.mu.Unlock()
	t.cancelWrite()
	select {
	case <-t.drainDone:
	case <-time.After(2 * time.Second):
		// A descendant may still hold the PTY slave after the child
		// exits; expire the read deadline to wake drain without
		// relying on descriptor close semantics.
		t.cancelRead()
		<-t.drainDone
	}
	t.closeDone()
}

func (t *terminal) write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.Lock()
	if t.closed || !t.alive || t.ptmx == nil {
		t.mu.Unlock()
		return errors.New("terminal closed")
	}
	f := t.ptmx
	t.mu.Unlock()
	n, err := f.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	// A close racing the write makes the result explicit.
	t.mu.Lock()
	stopped := t.closed || !t.alive
	t.mu.Unlock()
	if stopped {
		return errors.New("terminal closed")
	}
	return nil
}

func (t *terminal) resize(cols, rows int) error {
	if err := validTermSize(cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	if t.closed || !t.alive || t.ptmx == nil {
		t.mu.Unlock()
		return errors.New("terminal closed")
	}
	f := t.ptmx
	t.mu.Unlock()
	t.fdMu.Lock()
	err := ptySetSize(f, cols, rows)
	t.fdMu.Unlock()
	if err != nil {
		return err
	}
	t.mu.Lock()
	if !t.closed && t.alive {
		t.cols, t.rows = cols, rows
	}
	t.mu.Unlock()
	return nil
}

// terminate signals the child, waits up to grace for exit, then kills.
// The PTY descriptor and final Closed chunk are driven by drain (which
// runs after the child exits); the output stream is always closed even
// if no child was started. Waiting for done is reliable: wait() either
// sees natural EOF or expires the read deadline after reaping the
// child, so duplicate termination also waits for real completion.
func (t *terminal) terminate(ctx context.Context) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		<-t.done
		return
	}
	t.closed = true
	cmd := t.cmd
	t.mu.Unlock()
	t.cancelWrite()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		grace := 3 * time.Second
		if d, ok := ctx.Deadline(); ok {
			if rem := time.Until(d); rem < grace {
				grace = rem
			}
		}
		if grace < 0 {
			grace = 0
		}
		timer := time.NewTimer(grace)
		select {
		case <-t.done:
			timer.Stop()
		case <-timer.C:
			_ = cmd.Process.Kill()
			// wait() reaps the child and guarantees drain exits
			// (natural EOF or read-deadline cancellation) before
			// closing done.
			<-t.done
		}
	} else {
		// Only when no process/drain goroutine was started does the
		// caller end the stream directly.
		t.stream.Close()
		t.closeDone()
	}
}

// TerminalHub owns all standalone interactive terminals.
type TerminalHub struct {
	// Shell/ShellArgs/ExtraEnv override the shell launch (tests). Empty
	// Shell means $SHELL, else /bin/sh.
	Shell     string
	ShellArgs []string
	ExtraEnv  []string

	mu       sync.Mutex
	cond     *sync.Cond
	terms    map[string]*terminal
	seq      int
	creating int
	closed   bool
}

func NewTerminalHub() *TerminalHub {
	h := &TerminalHub{terms: map[string]*terminal{}}
	h.cond = sync.NewCond(&h.mu)
	return h
}

// Create spawns a shell PTY. cwd falls back to defaultCwd, then the
// daemon's working directory.
func (h *TerminalHub) Create(ctx context.Context, req protocol.CreateTerminalRequest, defaultCwd string) (protocol.TerminalInfo, error) {
	cols, rows := req.Cols, req.Rows
	if cols == 0 {
		cols = defaultTermCols
	}
	if rows == 0 {
		rows = defaultTermRows
	}
	if err := validTermSize(cols, rows); err != nil {
		return protocol.TerminalInfo{}, err
	}
	cwd := req.Cwd
	if cwd == "" {
		cwd = defaultCwd
	}
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return protocol.TerminalInfo{}, err
		}
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return protocol.TerminalInfo{}, fmt.Errorf("cwd %q is not a directory", cwd)
	}

	shell := h.Shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	if _, err := os.Stat(shell); err != nil {
		if shell == "/bin/sh" {
			return protocol.TerminalInfo{}, fmt.Errorf("shell %q: %w", shell, err)
		}
		shell = "/bin/sh"
	}

	// Register an in-flight creation before spawning so CloseAll
	// cannot return while a child is being started, and check closed
	// before spawning so a closed hub never starts a child process.
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return protocol.TerminalInfo{}, errors.New("terminal hub closed")
	}
	h.creating++
	h.mu.Unlock()
	registered := false
	defer func() {
		if !registered {
			h.mu.Lock()
			h.creating--
			h.cond.Broadcast()
			h.mu.Unlock()
		}
	}()

	// The configured shell is spawned under a PTY on the host; argv
	// never passes through a shell.
	cmd := exec.Command(shell, h.ShellArgs...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = append(cmd.Env, h.ExtraEnv...)

	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return protocol.TerminalInfo{}, fmt.Errorf("start terminal: %w", err)
	}
	if err := configurePTYMaster(f); err != nil {
		_ = f.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return protocol.TerminalInfo{}, fmt.Errorf("configure PTY master: %w", err)
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = f.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return protocol.TerminalInfo{}, errors.New("terminal hub closed")
	}
	h.seq++
	id := fmt.Sprintf("t-%d-%d", time.Now().Unix(), h.seq)
	name := req.Name
	if name == "" {
		name = filepath.Base(shell)
	}
	t := &terminal{
		id: id, sessionID: req.SessionID, name: name, cwd: cwd,
		cols: cols, rows: rows, alive: true, createdAt: time.Now(),
		cmd: cmd, ptmx: f, stream: newPTYStream(ptyReplayBytes),
		drainDone: make(chan struct{}),
		done:      make(chan struct{}),
	}
	h.terms[id] = t
	registered = true
	h.creating--
	h.cond.Broadcast()
	h.mu.Unlock()

	go t.drain(f)
	go t.wait()
	return t.info(), nil
}

// List returns all live and exited terminals.
func (h *TerminalHub) List() []protocol.TerminalInfo {
	h.mu.Lock()
	terms := make([]*terminal, 0, len(h.terms))
	for _, t := range h.terms {
		terms = append(terms, t)
	}
	h.mu.Unlock()
	out := make([]protocol.TerminalInfo, 0, len(terms))
	for _, t := range terms {
		out = append(out, t.info())
	}
	return out
}

func (h *TerminalHub) lookup(id string) *terminal {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.terms[id]
}

// Get returns one terminal's info.
func (h *TerminalHub) Get(id string) (protocol.TerminalInfo, bool) {
	t := h.lookup(id)
	if t == nil {
		return protocol.TerminalInfo{}, false
	}
	return t.info(), true
}

// Delete terminates the terminal and then drops it from the hub.
// Keeping the entry registered until termination completes means a
// concurrent CloseAll snapshot still includes this terminal (and waits
// for its reaping); duplicate Delete calls are safe because terminate
// reliably waits for done.
func (h *TerminalHub) Delete(ctx context.Context, id string) error {
	t := h.lookup(id)
	if t == nil {
		return os.ErrNotExist
	}
	t.terminate(ctx)
	h.mu.Lock()
	if h.terms[id] == t {
		delete(h.terms, id)
	}
	h.mu.Unlock()
	return nil
}

// Stream returns the terminal's sequenced output stream.
func (h *TerminalHub) Stream(id string) (*ptyStream, bool) {
	t := h.lookup(id)
	if t == nil {
		return nil, false
	}
	return t.stream, true
}

// Input decodes and writes raw input to the terminal.
func (h *TerminalHub) Input(id string, req protocol.TerminalInputRequest) error {
	t := h.lookup(id)
	if t == nil {
		return os.ErrNotExist
	}
	data, err := decodeTerminalInput(req)
	if err != nil {
		return err
	}
	return t.write(data)
}

// Resize changes the terminal's PTY window size.
func (h *TerminalHub) Resize(id string, cols, rows int) error {
	t := h.lookup(id)
	if t == nil {
		return os.ErrNotExist
	}
	return t.resize(cols, rows)
}

// CloseAll terminates every terminal and marks the hub closed.
func (h *TerminalHub) CloseAll(ctx context.Context) {
	h.mu.Lock()
	h.closed = true
	// Wait for in-flight creations to either register or abort/reap;
	// no child started before CloseAll can outlive its return.
	for h.creating > 0 {
		h.cond.Wait()
	}
	terms := make([]*terminal, 0, len(h.terms))
	for _, t := range h.terms {
		terms = append(terms, t)
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range terms {
		wg.Add(1)
		go func(t *terminal) {
			defer wg.Done()
			t.terminate(ctx)
		}(t)
	}
	wg.Wait()
}

// ptyAttachable is implemented by runtimes with a live PTY (agy).
type ptyAttachable interface {
	WriteRawPTY(data []byte) error
	ResizePTY(cols, rows int) error
	PTYStream() *ptyStream
}
