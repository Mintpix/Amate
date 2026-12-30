//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// termPipe is the platform's interactive channel to a shell child:
// a real PTY on unix and a real ConPTY on Windows. All methods must be
// safe against a racing close.
type termPipe interface {
	io.Reader
	io.Writer
	io.Closer
	// cancelRead wakes a blocked drain without closing the pipe.
	cancelRead()
	// cancelWrite wakes a blocked input write.
	cancelWrite()
	// setSize resizes the terminal window.
	setSize(cols, rows int) error
}

// termProcess is implemented by transports that own a non-exec.Cmd
// process (Windows ConPTY) and can reap/terminate it directly.
type termProcess interface {
	Wait() error
	Terminate()
	Kill()
	// ProcessExited closes the pseudoconsole after child exit so
	// buffered output flushes and the drain reaches EOF.
	ProcessExited()
}

// newTermPipe spawns cmd interactively at cols×rows on the platform
// PTY/ConPTY transport.
func newTermPipe(cmd *exec.Cmd, cols, rows int) (termPipe, error) {
	return spawnTermPipe(cmd, cols, rows)
}

// terminal is one standalone shell channel owned by a TerminalHub.
type terminal struct {
	mu             sync.Mutex
	writeMu        sync.Mutex // serialises writes without blocking lifecycle ops
	fdMu           sync.Mutex // guards resize/cancel vs. closePipe safety
	id             string
	sessionID      string
	name           string
	kind           protocol.TerminalKind
	cwd            string
	cols           int
	rows           int
	alive          bool
	createdAt      time.Time
	closed         bool
	cmd            *exec.Cmd
	pipe           termPipe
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
		Kind:      t.kind,
		Cwd:       t.cwd,
		Cols:      t.cols,
		Rows:      t.rows,
		Alive:     t.alive,
		CreatedAt: t.createdAt,
	}
}

// closePipe closes the channel under fdMu so resize cannot race a
// descriptor close/reuse. Safe to call multiple times.
func (t *terminal) closePipe() {
	t.fdMu.Lock()
	defer t.fdMu.Unlock()
	if t.pipe != nil {
		_ = t.pipe.Close()
	}
}

// cancelRead wakes a blocked drain exactly once, even when a
// descendant still holds the far end open.
func (t *terminal) cancelRead() {
	t.readCancelOnce.Do(func() {
		t.fdMu.Lock()
		defer t.fdMu.Unlock()
		if t.pipe != nil {
			t.pipe.cancelRead()
		}
	})
}

// cancelWrite wakes a blocked input write.
func (t *terminal) cancelWrite() {
	t.fdMu.Lock()
	p := t.pipe
	t.fdMu.Unlock()
	if p != nil {
		p.cancelWrite()
	}
}

func (t *terminal) closeDone() {
	t.doneOnce.Do(func() { close(t.done) })
}

// drain reads the channel continuously so the child never stalls,
// appending every read to the replay stream. It is the ONLY place
// that ends the output stream: the final Closed chunk is written
// strictly after the last successful read, and the descriptor is
// released when reading finishes (natural exit or termination).
func (t *terminal) drain(f termPipe) {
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
	t.closePipe()
}

// wait reaps the child. It does not close the output stream — drain
// owns that, guaranteeing all output precedes the Closed marker. If a
// descendant still holds the far end after process exit so Read
// remains blocked, cancelRead wakes drain promptly.
func (t *terminal) wait() {
	var err error
	if p, ok := t.pipe.(termProcess); ok {
		err = p.Wait()
		p.ProcessExited()
	} else {
		err = t.cmd.Wait()
	}
	t.mu.Lock()
	t.waitErr = err
	t.alive = false
	t.mu.Unlock()
	t.cancelWrite()
	select {
	case <-t.drainDone:
	case <-time.After(2 * time.Second):
		// A descendant may still hold the far end after the child
		// exits; wake drain without relying on close semantics.
		t.cancelRead()
		<-t.drainDone
	}
	t.closeDone()
}

// reapClosedHubPipe tears down a child created while such a call was
// racing CloseAll. Output is drained concurrently so a chatty child
// cannot block on its pipe, and teardown stays bounded.
func reapClosedHubPipe(pipe termPipe, cmd *exec.Cmd) {
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, 32<<10)
		for {
			n, err := pipe.Read(buf)
			if n == 0 || err != nil {
				return
			}
		}
	}()
	if tp, ok := pipe.(termProcess); ok {
		tp.Terminate()
		_ = tp.Wait()
		tp.ProcessExited()
	} else if cmd != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}
	select {
	case <-drained:
	case <-time.After(2 * time.Second):
		pipe.cancelRead()
		<-drained
	}
	_ = pipe.Close()
}

func (t *terminal) write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.Lock()
	if t.closed || !t.alive || t.pipe == nil {
		t.mu.Unlock()
		return errors.New("terminal closed")
	}
	f := t.pipe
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
	if t.closed || !t.alive || t.pipe == nil {
		t.mu.Unlock()
		return errors.New("terminal closed")
	}
	f := t.pipe
	t.mu.Unlock()
	t.fdMu.Lock()
	err := f.setSize(cols, rows)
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
// The descriptor and final Closed chunk are driven by drain; the
// output stream is always closed even if no child was started.
func (t *terminal) terminate(ctx context.Context) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		<-t.done
		return
	}
	t.closed = true
	cmd := t.cmd
	pipe := t.pipe
	tp, isTermProc := pipe.(termProcess)
	t.mu.Unlock()
	// Terminate before closing the input side: on Windows closing a
	// synchronously blocked pipe write may wait on the blocked write.
	if isTermProc {
		tp.Terminate()
	} else if cmd != nil && cmd.Process != nil {
		_ = procTerminate(cmd.Process)
	}
	t.cancelWrite()

	if isTermProc || (cmd != nil && cmd.Process != nil) {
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
			if isTermProc {
				tp.Kill()
			} else {
				_ = cmd.Process.Kill()
			}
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
	// Shell means the platform default ($SHELL→/bin/sh, %COMSPEC%→cmd).
	Shell     string
	ShellArgs []string
	ExtraEnv  []string

	// piResolve returns the daemon-configured Pi executable for Kind=pi
	// terminals. Tests may inject a helper binary here.
	piResolve func() resolvedExec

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

// Create spawns a shell terminal. cwd falls back to defaultCwd, then
// the daemon's working directory.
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
	if strings.ContainsAny(req.Shell, "\x00\r\n") {
		return protocol.TerminalInfo{}, errors.New("invalid shell path")
	}
	cwd := req.Cwd
	if cwd == "" {
		cwd = defaultCwd
	}
	if cwd == "" {
		var err error
		cwd, err = defaultWorkingDir()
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

	kind := req.Kind
	if kind == "" {
		kind = protocol.TerminalKindShell
	}
	if kind != protocol.TerminalKindShell && kind != protocol.TerminalKindPi {
		return protocol.TerminalInfo{}, errors.New("invalid terminal kind")
	}
	if kind == protocol.TerminalKindPi && req.SessionID != "" {
		return protocol.TerminalInfo{}, ErrUnsupported
	}

	shell := h.Shell
	if shell == "" {
		shell = strings.TrimSpace(req.Shell)
	}
	if shell == "" {
		shell = defaultShell()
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

	var cmd *exec.Cmd
	if kind == protocol.TerminalKindPi {
		resolve := h.piResolve
		if resolve == nil {
			resolve = func() resolvedExec { return resolveAgentExecutable("pi", "") }
		}
		resolved := resolve()
		if !resolved.Found {
			return protocol.TerminalInfo{}, fmt.Errorf("pi executable unavailable: %s", resolved.Warning)
		}
		var err error
		cmd, err = buildAgentCommand(resolved, nil)
		if err != nil {
			return protocol.TerminalInfo{}, fmt.Errorf("start pi terminal: %w", err)
		}
		withAgentEnv(cmd, resolved)
		cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
		cmd.Env = append(cmd.Env, h.ExtraEnv...)
		shell = resolved.Path
	} else {
		// The configured shell is spawned interactively on the host;
		// argv never passes through a shell.
		cmd = exec.Command(shell, h.ShellArgs...)
		cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
		cmd.Env = append(cmd.Env, h.ExtraEnv...)
	}
	cmd.Dir = cwd

	pipe, err := newTermPipe(cmd, cols, rows)
	if err != nil {
		return protocol.TerminalInfo{}, fmt.Errorf("start terminal: %w", err)
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		reapClosedHubPipe(pipe, cmd)
		return protocol.TerminalInfo{}, errors.New("terminal hub closed")
	}
	h.seq++
	id := fmt.Sprintf("t-%d-%d", time.Now().Unix(), h.seq)
	name := req.Name
	if name == "" {
		if kind == protocol.TerminalKindPi {
			name = "Pi"
		} else {
			name = filepath.Base(shell)
		}
	}
	t := &terminal{
		id: id, sessionID: req.SessionID, name: name, kind: kind, cwd: cwd,
		cols: cols, rows: rows, alive: true, createdAt: time.Now(),
		cmd: cmd, pipe: pipe, stream: newPTYStream(ptyReplayBytes),
		drainDone: make(chan struct{}),
		done:      make(chan struct{}),
	}
	h.terms[id] = t
	registered = true
	h.creating--
	h.cond.Broadcast()
	h.mu.Unlock()

	go t.drain(pipe)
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

// Resize changes the terminal's window size.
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

// ptyAttachable is implemented by runtimes with a live session PTY (agy or Pi).
type ptyAttachable interface {
	WriteRawPTY(data []byte) error
	ResizePTY(cols, rows int) error
	PTYStream() *ptyStream
}
