//go:build !android && !ios && !windows

package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"amate/internal/protocol"
)

type pollOutput struct {
	chunks <-chan []byte
	errs   <-chan error
	seen   strings.Builder
}

func startPollReadLoop(p *unixPTY) *pollOutput {
	chunks := make(chan []byte, 128)
	errs := make(chan error, 1)
	go func() {
		defer close(chunks)
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				chunks <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				errs <- err
				return
			}
		}
	}()
	return &pollOutput{chunks: chunks, errs: errs}
}

func (o *pollOutput) waitFor(t *testing.T, want string) {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for !strings.Contains(o.seen.String(), want) {
		select {
		case b, ok := <-o.chunks:
			if !ok {
				t.Fatalf("poll read ended before %q; saw %q", want, o.seen.String())
			}
			o.seen.Write(b)
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; saw %q", want, o.seen.String())
		}
	}
}

func (o *pollOutput) waitErr(t *testing.T) error {
	t.Helper()
	select {
	case err := <-o.errs:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("poll read did not wake after cancellation")
		return nil
	}
}

func startPollTestShell(t *testing.T, mode string, extraEnv ...string) (*unixPTY, *os.File, *exec.Cmd) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "TestHelperTerminalShell")
	cmd.Env = append(os.Environ(), "GO_AMATE_FAKE_SHELL=1")
	if mode != "" {
		cmd.Env = append(cmd.Env, "GO_AMATE_FAKE_MODE="+mode)
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPollUnixPTY(f)
	if err != nil {
		_ = f.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return p, f, cmd
}

func waitPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("lingering child PID file never appeared")
	return 0
}

func cleanupPID(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// assertPTYNonblock checks F_GETFL on the PTY master through
// SyscallConn so the probe itself never calls File.Fd().
func assertPTYNonblock(t *testing.T, f *os.File) {
	t.Helper()
	raw, err := f.SyscallConn()
	if err != nil {
		t.Fatalf("SyscallConn: %v", err)
	}
	var flags int
	var ferr error
	if err := raw.Control(func(fd uintptr) {
		flags, ferr = unix.FcntlInt(fd, unix.F_GETFL, 0)
	}); err != nil {
		t.Fatalf("Control: %v", err)
	}
	if ferr != nil {
		t.Fatalf("F_GETFL: %v", ferr)
	}
	if flags&unix.O_NONBLOCK == 0 {
		t.Fatalf("PTY master missing O_NONBLOCK: flags=%#x", flags)
	}
}

// blockedPTYPayload fills the slave input queue deterministically on
// both Linux and Darwin: complete canonical lines accumulate in a
// process that never reads stdin. A single newline-free line can be
// discarded by the Darwin line discipline instead of blocking.
func blockedPTYPayload(size int) []byte {
	line := append(bytes.Repeat([]byte("x"), 63), '\n')
	count := size / len(line)
	return bytes.Repeat(line, count)
}

func testHub(t *testing.T) *TerminalHub {
	t.Helper()
	h := NewTerminalHub()
	setFakeShell(h, "")
	t.Cleanup(func() { h.CloseAll(context.Background()) })
	return h
}

func setFakeShell(h *TerminalHub, mode string) {
	h.Shell = os.Args[0]
	h.ShellArgs = []string{"-test.run", "TestHelperTerminalShell"}
	env := []string{"GO_AMATE_FAKE_SHELL=1"}
	if mode != "" {
		env = append(env, "GO_AMATE_FAKE_MODE="+mode)
	}
	h.ExtraEnv = env
}

func testHubMode(t *testing.T, mode string) *TerminalHub {
	t.Helper()
	h := NewTerminalHub()
	setFakeShell(h, mode)
	t.Cleanup(func() { h.CloseAll(context.Background()) })
	return h
}

func waitTerminalDead(t *testing.T, h *TerminalHub, id string) protocol.TerminalInfo {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Get(id); ok && !info.Alive {
			return info
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("terminal %s still alive", id)
	return protocol.TerminalInfo{}
}

// streamText decodes all non-closed chunks after seq in order.
func streamText(s *ptyStream, seq int64) (string, int64, bool) {
	var sb strings.Builder
	last := seq
	closed := false
	for _, c := range s.ReadSince(seq) {
		if c.Seq <= last {
			continue
		}
		last = c.Seq
		if c.Closed {
			closed = true
			continue
		}
		b, err := base64.StdEncoding.DecodeString(c.Data)
		if err != nil {
			return sb.String(), last, closed
		}
		sb.Write(b)
	}
	return sb.String(), last, closed
}

// waitStreamText polls the stream until decoded output after since
// contains want, returning the full decoded text and last seq seen.
func waitStreamText(t *testing.T, s *ptyStream, since int64, want string) (string, int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var text string
	last := since
	for time.Now().Before(deadline) {
		text, last, _ = streamText(s, since)
		if strings.Contains(text, want) {
			return text, last
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("stream text %q never contained %q", text, want)
	return "", last
}

func waitStreamClosed(t *testing.T, s *ptyStream) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range s.ReadSince(0) {
			if c.Closed {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("terminal stream never closed")
}

// The macOS PTY transport is exercised on Linux too by constructing the
// poll(2) path directly: round-trip I/O, resize and descriptor flags.
func TestPollPTYPipeRoundTripAndResize(t *testing.T) {
	p, f, _ := startPollTestShell(t, "")
	assertPTYNonblock(t, f)
	out := startPollReadLoop(p)
	out.waitFor(t, "shell ready")
	n, err := p.Write([]byte("hello\r"))
	if err != nil || n != 6 {
		t.Fatalf("poll write = %d, %v; want 6, nil", n, err)
	}
	out.waitFor(t, "echo: hello")
	if err := p.setSize(110, 33); err != nil {
		t.Fatal(err)
	}
	cols, rows, err := ptyGetSize(f)
	if err != nil || cols != 110 || rows != 33 {
		t.Fatalf("poll pty size = %dx%d, %v; want 110x33", cols, rows, err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("poll close: %v", err)
	}
	if _, err := p.Read(make([]byte, 1)); err == nil {
		t.Fatal("read after close succeeded")
	}
}

// A descendant holding the slave open must not stop cancelRead from
// waking the blocked poll reader with a deadline error (macOS close path).
// The parent stays alive too: on Darwin a session leader exit can close
// the PTY before the descendant is consulted.
func TestPollPTYPipeCancelReadWithLingeringSlave(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	p, _, _ := startPollTestShell(t, "lingerhold", "GO_AMATE_FAKE_PIDFILE="+pidFile)
	out := startPollReadLoop(p)
	out.waitFor(t, "linger-hold")
	pid := waitPIDFile(t, pidFile)
	t.Cleanup(func() { cleanupPID(pid) })
	time.Sleep(50 * time.Millisecond)
	p.cancelRead()
	err := out.waitErr(t)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("cancelRead error = %v, want deadline exceeded", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("close after cancelRead: %v", err)
	}
}

// A full write buffer must block in poll(POLLOUT) and unblock on
// cancelWrite with a deadline error. A pipe gives deterministic
// backpressure on every Unix host without depending on PTY discard
// behavior.
func TestPollPTYPipeCancelWriteWhenBlocked(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	readFile := os.NewFile(uintptr(fds[0]), "poll-wake-read")
	writeFile := os.NewFile(uintptr(fds[1]), "poll-wake-write")
	t.Cleanup(func() {
		_ = readFile.Close()
		_ = writeFile.Close()
	})
	p, err := newPollUnixPTY(writeFile)
	if err != nil {
		t.Fatal(err)
	}

	writeDone := make(chan error, 1)
	go func() {
		_, werr := p.Write(bytes.Repeat([]byte("x"), 1<<20))
		writeDone <- werr
	}()
	select {
	case werr := <-writeDone:
		t.Fatalf("large poll write returned before cancel: %v", werr)
	case <-time.After(150 * time.Millisecond):
	}
	p.cancelWrite()
	select {
	case werr := <-writeDone:
		if !errors.Is(werr, os.ErrDeadlineExceeded) {
			t.Fatalf("cancelWrite error = %v, want deadline exceeded", werr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked poll write did not wake after cancelWrite")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("close after cancelWrite: %v", err)
	}
}

func TestTerminalHubLifecycle(t *testing.T) {
	h := testHub(t)
	ctx := context.Background()
	cwd := t.TempDir()

	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cols: 100, Rows: 30, Cwd: cwd}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Alive || info.Cols != 100 || info.Rows != 30 || info.Cwd != cwd ||
		!strings.HasPrefix(info.ID, "t-") || info.CreatedAt.IsZero() {
		t.Fatalf("info: %+v", info)
	}
	s, ok := h.Stream(info.ID)
	if !ok {
		t.Fatal("stream missing")
	}

	// Initial banner arrives on the sequenced stream.
	_, last := waitStreamText(t, s, 0, "shell ready")
	if last == 0 {
		t.Fatal("no chunk seq assigned")
	}

	// Plain text input echoes back; only chunks after the cursor.
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "hello\r"}); err != nil {
		t.Fatal(err)
	}
	text, last := waitStreamText(t, s, last, "echo: hello")
	if strings.Contains(text, "shell ready") {
		t.Fatalf("cursor replay included old banner: %q", text)
	}

	// Base64 raw input also works.
	if err := h.Input(info.ID, protocol.TerminalInputRequest{
		Data: base64.StdEncoding.EncodeToString([]byte("world\r")),
	}); err != nil {
		t.Fatal(err)
	}
	_, last = waitStreamText(t, s, last, "echo: world")

	// Input validation happens before writing.
	if err := h.Input(info.ID, protocol.TerminalInputRequest{}); err == nil {
		t.Error("empty input accepted")
	}
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Data: "!!!"}); err == nil {
		t.Error("bad base64 accepted")
	}

	// Resize updates both the info and the real PTY window while the
	// master stays O_NONBLOCK before and after the resize probe.
	term := h.lookup(info.ID)
	term.fdMu.Lock()
	f := term.pipe.(*ptyPipe).f
	term.fdMu.Unlock()
	assertPTYNonblock(t, f)
	if err := h.Resize(info.ID, 120, 45); err != nil {
		t.Fatal(err)
	}
	assertPTYNonblock(t, f)
	if got, _ := h.Get(info.ID); got.Cols != 120 || got.Rows != 45 {
		t.Fatalf("resized info: %+v", got)
	}
	cols, rows, err := ptyGetSize(f)
	if err != nil || cols != 120 || rows != 45 {
		t.Fatalf("pty size = %dx%d (%v), want 120x45", cols, rows, err)
	}
	assertPTYNonblock(t, f)
	if err := h.Resize(info.ID, 5, 5); err == nil {
		t.Error("invalid size accepted")
	}
	if err := h.Resize("nope", 100, 30); err == nil {
		t.Error("resize unknown accepted")
	}

	// List/get report the terminal.
	list := h.List()
	if len(list) != 1 || list[0].ID != info.ID {
		t.Fatalf("list: %+v", list)
	}
	if _, ok := h.Get("missing"); ok {
		t.Error("Get missing ok")
	}

	// Stream chunks are strictly increasing and contiguous.
	var prev int64
	for _, c := range s.ReadSince(0) {
		if c.Seq <= prev {
			t.Fatalf("non-increasing chunk seq: %d after %d", c.Seq, prev)
		}
		if prev != 0 && c.Seq != prev+1 {
			t.Fatalf("seq gap: %d after %d", c.Seq, prev)
		}
		prev = c.Seq
	}
	// last chunk cursor seen was never behind the stream.
	if s.LastSeq() < last {
		t.Fatalf("LastSeq %d < cursor %d", s.LastSeq(), last)
	}

	// Delete terminates and removes the terminal; stream ends closed.
	if err := h.Delete(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.Get(info.ID); ok {
		t.Error("deleted terminal still listed")
	}
	waitStreamClosed(t, s)
	select {
	case <-s.Done():
	default:
		t.Error("stream Done not closed")
	}
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "x\r"}); err == nil {
		t.Error("input to deleted terminal accepted")
	}
	if err := h.Delete(ctx, info.ID); err == nil {
		t.Error("double delete accepted")
	}
}

// Output replay after a "reconnect" (new cursor) contains only newer
// chunks, preserving sequence and order.
func TestTerminalReplayAfterDisconnect(t *testing.T) {
	h := testHub(t)
	info, err := h.Create(context.Background(), protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	_, cur := waitStreamText(t, s, 0, "shell ready")

	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "one\r"}); err != nil {
		t.Fatal(err)
	}
	_, cur = waitStreamText(t, s, cur, "echo: one")
	reconnectAt := cur

	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "two\r"}); err != nil {
		t.Fatal(err)
	}
	waitStreamText(t, s, cur, "echo: two")

	replay, _, _ := streamText(s, 0)
	if !strings.Contains(replay, "shell ready") || !strings.Contains(replay, "echo: one") ||
		!strings.Contains(replay, "echo: two") {
		t.Fatalf("full replay %q", replay)
	}
	fresh, _, _ := streamText(s, reconnectAt)
	if strings.Contains(fresh, "echo: one") || !strings.Contains(fresh, "echo: two") {
		t.Fatalf("post-cursor replay %q", fresh)
	}
	for _, c := range s.ReadSince(reconnectAt) {
		if c.Seq <= reconnectAt {
			t.Fatalf("replayed chunk seq %d <= cursor %d", c.Seq, reconnectAt)
		}
	}

	// Shell exit closes the stream; the terminal stays listable but
	// is no longer alive.
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "exit\r"}); err != nil {
		t.Fatal(err)
	}
	waitStreamClosed(t, s)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := h.Get(info.ID); !got.Alive {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got, _ := h.Get(info.ID); got.Alive {
		t.Fatalf("terminal still alive after shell exit: %+v", got)
	}
}

// Hub rings bound the replay buffer to whole chunks.
func TestPTYStreamReplayBound(t *testing.T) {
	s := newPTYStream(64)
	for i := range 10 {
		s.Append(fmt.Appendf(nil, "chunk-%d-payload", i))
	}
	chunks := s.ReadSince(0)
	if len(chunks) == 0 || len(chunks) == 10 {
		t.Fatalf("eviction did not happen or dropped everything: %d chunks", len(chunks))
	}
	total := 0
	for _, c := range chunks {
		total += len(c.Data)
	}
	if total > 64+len(chunks[0].Data) {
		t.Fatalf("replay bound exceeded: %d bytes", total)
	}
	// Sequence keeps monotonically increasing across eviction.
	for i := 1; i < len(chunks); i++ {
		if chunks[i].Seq != chunks[i-1].Seq+1 {
			t.Fatalf("seq after eviction: %v", chunks)
		}
	}
	s.Close()
	s.Close() // idempotent
	all := s.ReadSince(0)
	if !s.IsClosed() || len(all) != len(chunks)+1 || !all[len(all)-1].Closed {
		t.Fatalf("close marker missing: %+v", all)
	}
}

// agy's live PTY is attachable through the same sequenced stream.
func TestAgySessionPTYAttach(t *testing.T) {
	cs := &collectSink{}
	a := NewAgyAdapter("agy-t", fakeAgyConfig(t, protocol.ApprovalAuto), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	adapter := a.(*agyAdapter)
	s := adapter.PTYStream()
	if s == nil {
		t.Fatal("agy PTY stream nil")
	}
	_, cur := waitStreamText(t, s, 0, "agy ready")

	if err := adapter.WriteRawPTY([]byte("hi there\r")); err != nil {
		t.Fatal(err)
	}
	waitStreamText(t, s, cur, "echo: hi there")

	adapter.fdMu.Lock()
	f := adapter.proc.(*unixAgyProcess).ptmx
	adapter.fdMu.Unlock()
	assertPTYNonblock(t, f)
	if err := adapter.ResizePTY(90, 30); err != nil {
		t.Fatal(err)
	}
	assertPTYNonblock(t, f)
	cols, rows, err := ptyGetSize(f)
	if err != nil || cols != 90 || rows != 30 {
		t.Fatalf("agy pty size = %dx%d (%v)", cols, rows, err)
	}
	assertPTYNonblock(t, f)
	if err := adapter.ResizePTY(0, 0); err == nil {
		t.Error("invalid agy resize accepted")
	}

	// Close ends the stream so attached clients see the closed chunk.
	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
	waitStreamClosed(t, s)
	if err := adapter.WriteRawPTY([]byte("x")); err == nil {
		t.Error("write after close accepted")
	}
}

// Concurrent ResizePTY and Close must never race descriptor close/reuse
// or deadlock; repeated under -race.
func TestAgyConcurrentResizeClose(t *testing.T) {
	for range 8 {
		cs := &collectSink{}
		a := NewAgyAdapter("agy-r", fakeAgyConfig(t, protocol.ApprovalAuto), cs.sink)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := a.Start(ctx); err != nil {
			cancel()
			t.Fatal(err)
		}
		ad := a.(*agyAdapter)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := range 100 {
				_ = ad.ResizePTY(80+(j%20), 24)
			}
		}()
		go func() {
			defer wg.Done()
			_ = a.Close(ctx)
		}()
		wg.Wait()
		// Duplicate close after concurrent resize must stay safe.
		_ = a.Close(ctx)
		cancel()
	}
}

// Manager routes session PTY attach to agy and rejects non-PTY agents;
// Close shuts standalone terminals down cleanly.
func TestManagerSessionPTYAndTerminalClose(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, ManagerOptions{
		DaemonURL: "http://d.test",
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &stubRuntime{sink: sink}
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			return NewAgyAdapter(sid, fakeAgyConfig(t, protocol.ApprovalAuto), sink)
		},
	})
	ctx := context.Background()
	defer m.Close(ctx)

	agyInfo, err := m.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentAgy, Cwd: t.TempDir(), ApprovalMode: protocol.ApprovalAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.SessionPTYStream(agyInfo.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, cur := waitStreamText(t, s, 0, "agy ready")
	if err := m.SessionPTYInput(agyInfo.ID, []byte("via manager\r")); err != nil {
		t.Fatal(err)
	}
	waitStreamText(t, s, cur, "echo: via manager")
	if err := m.SessionPTYResize(agyInfo.ID, 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := m.SessionPTYResize(agyInfo.ID, 0, 0); err == nil {
		t.Error("invalid manager resize accepted")
	}

	// pi session has no PTY.
	piInfo := createStub(t, m)
	if _, err := m.SessionPTYStream(piInfo.ID); err != ErrUnsupported {
		t.Fatalf("pi SessionPTYStream err = %v, want ErrUnsupported", err)
	}
	if err := m.SessionPTYInput(piInfo.ID, []byte("x")); err != ErrUnsupported {
		t.Fatalf("pi PTYInput err = %v", err)
	}
	if err := m.SessionPTYResize(piInfo.ID, 100, 30); err != ErrUnsupported {
		t.Fatalf("pi PTYResize err = %v", err)
	}
	if _, err := m.SessionPTYStream("missing"); err != os.ErrNotExist {
		t.Fatalf("missing session err = %v", err)
	}

	// Standalone terminal via manager hub; session-linked cwd defaults.
	hub := m.Terminals()
	hub.Shell = os.Args[0]
	hub.ShellArgs = []string{"-test.run", "TestHelperTerminalShell"}
	hub.ExtraEnv = []string{"GO_AMATE_FAKE_SHELL=1"}
	ti, err := hub.Create(ctx, protocol.CreateTerminalRequest{SessionID: piInfo.ID, Cwd: piInfo.Cwd}, "")
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := hub.Stream(ti.ID)
	waitStreamText(t, ts, 0, "shell ready")
	if ti.Cwd != piInfo.Cwd || ti.SessionID != piInfo.ID {
		t.Fatalf("terminal link: %+v", ti)
	}

	// Closing the manager terminates the standalone terminal and ends
	// its stream.
	m.Close(ctx)
	waitStreamClosed(t, ts)
	if got, ok := hub.Get(ti.ID); ok && got.Alive {
		t.Fatalf("terminal still alive after manager close: %+v", got)
	}
	if _, err := hub.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, ""); err == nil {
		t.Error("create on closed hub accepted")
	}
}

// Rapid output followed by natural exit: every chunk is ordered before
// the single final Closed chunk, the PTY descriptor is released, and
// input/resize are rejected after exit.
func TestTerminalKindPiUsesConfiguredExecutable(t *testing.T) {
	hub := NewTerminalHub()
	hub.ExtraEnv = []string{"GO_AMATE_FAKE_SHELL=1"}
	hub.piResolve = func() resolvedExec {
		return resolvedExec{
			Path:        os.Args[0],
			CommandPath: os.Args[0],
			Found:       true,
			PrefixArgs:  []string{"-test.run", "TestHelperTerminalShell"},
		}
	}
	t.Cleanup(func() { hub.CloseAll(context.Background()) })
	info, err := hub.Create(context.Background(), protocol.CreateTerminalRequest{
		Kind: protocol.TerminalKindPi, Shell: "should-not-be-used", Cwd: t.TempDir(), Cols: 80, Rows: 24,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != protocol.TerminalKindPi || info.Name != "Pi" {
		t.Fatalf("pi terminal info = %+v", info)
	}
	s, _ := hub.Stream(info.ID)
	waitStreamText(t, s, 0, "shell ready")
	if _, err := hub.Create(context.Background(), protocol.CreateTerminalRequest{
		Kind: "bogus", Cwd: t.TempDir(),
	}, ""); err == nil {
		t.Fatal("invalid terminal kind accepted")
	}
}

func TestTerminalBurstExitFinalChunk(t *testing.T) {
	h := testHubMode(t, "burst")
	info, err := h.Create(context.Background(), protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitStreamClosed(t, s)
	waitTerminalDead(t, h, info.ID)

	chunks := s.ReadSince(0)
	if len(chunks) < 2 {
		t.Fatalf("too few chunks: %+v", chunks)
	}
	closedCount := 0
	var text strings.Builder
	for i, c := range chunks {
		if i > 0 && c.Seq != chunks[i-1].Seq+1 {
			t.Fatalf("seq gap at %d: %+v", i, chunks)
		}
		if c.Closed {
			closedCount++
			if i != len(chunks)-1 {
				t.Fatalf("Closed chunk not last: %+v", chunks)
			}
			if c.Data != "" {
				t.Fatalf("Closed chunk carried data: %+v", c)
			}
			continue
		}
		b, _ := base64.StdEncoding.DecodeString(c.Data)
		text.Write(b)
	}
	if closedCount != 1 {
		t.Fatalf("Closed chunk count = %d: %+v", closedCount, chunks)
	}
	got := text.String()
	if !strings.Contains(got, "burst-start") || !strings.Contains(got, "burst-end") ||
		!strings.Contains(got, "burst-line-399") {
		t.Fatalf("burst output truncated before Closed marker (len %d, tail %q)", len(got), tailString(got, 80))
	}

	// PTY descriptor was released by natural exit.
	term := h.lookup(info.ID)
	if err := term.pipe.(*ptyPipe).f.Close(); err == nil {
		t.Fatal("PTY descriptor still open after natural exit")
	}
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "x\r"}); err == nil {
		t.Error("input after exit accepted")
	}
	if err := h.Resize(info.ID, 100, 30); err == nil {
		t.Error("resize after exit accepted")
	}
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// A write blocked on a full PTY input buffer must not block terminate:
// Delete signals/kills the child, drain closes the PTY, and the blocked
// writer returns an error.
func TestTerminalDeleteUnblocksBlockedInput(t *testing.T) {
	h := testHubMode(t, "block")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitStreamText(t, s, 0, "block-ready")

	writeErr := make(chan error, 1)
	go func() {
		writeErr <- h.Input(info.ID, protocol.TerminalInputRequest{
			Text: string(blockedPTYPayload(1 << 20)),
		})
	}()
	select {
	case err := <-writeErr:
		t.Fatalf("large write returned before delete: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	delDone := make(chan error, 1)
	go func() { delDone <- h.Delete(ctx, info.ID) }()
	select {
	case err := <-delDone:
		if err != nil {
			t.Fatalf("delete: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete blocked behind a blocked PTY write")
	}
	select {
	case err := <-writeErr:
		if err == nil {
			t.Fatal("blocked write unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked writer never unblocked after delete")
	}
	waitStreamClosed(t, s)
}

func TestTerminalDuplicateTerminate(t *testing.T) {
	h := testHub(t)
	ctx := context.Background()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitStreamText(t, s, 0, "shell ready")
	term := h.lookup(info.ID)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { term.terminate(ctx) })
	}
	wg.Wait()
	select {
	case <-term.done:
	default:
		t.Fatal("done not closed after terminate")
	}
	chunks := s.ReadSince(0)
	closedCount := 0
	for _, c := range chunks {
		if c.Closed {
			closedCount++
		}
	}
	if closedCount != 1 || !chunks[len(chunks)-1].Closed {
		t.Fatalf("Closed chunks after duplicate terminate: %+v", chunks)
	}
}

// Concurrent resize and delete must not panic or race, and operations
// after delete fail cleanly.
func TestTerminalConcurrentResizeDelete(t *testing.T) {
	h := testHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitStreamText(t, s, 0, "shell ready")
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := range 50 {
				_ = h.Resize(info.ID, 80+(i%3)*10, 24+(j%2)*4)
			}
		}(i)
	}
	delErr := make(chan error, 1)
	go func() { delErr <- h.Delete(ctx, info.ID) }()
	wg.Wait()
	if err := <-delErr; err != nil {
		t.Fatal(err)
	}
	waitStreamClosed(t, s)
	if err := h.Resize(info.ID, 100, 30); err == nil {
		t.Error("resize after delete accepted")
	}
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "x"}); err == nil {
		t.Error("input after delete accepted")
	}
}

// Concurrent Create/CloseAll leaves no live or unreaped terminal.
func TestTerminalConcurrentCreateCloseAll(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for iter := range 5 {
		h := NewTerminalHub()
		setFakeShell(h, "")
		var mu sync.Mutex
		var ids []string
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				info, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir())
				if err == nil {
					mu.Lock()
					ids = append(ids, info.ID)
					mu.Unlock()
				}
			})
		}
		closeDone := make(chan struct{})
		go func() { h.CloseAll(ctx); close(closeDone) }()
		wg.Wait()
		<-closeDone
		for _, id := range ids {
			term := h.lookup(id)
			if term == nil {
				t.Fatalf("iter %d: created terminal %s missing", iter, id)
			}
			select {
			case <-term.done:
			case <-time.After(5 * time.Second):
				t.Fatalf("iter %d: terminal %s not reaped after CloseAll", iter, id)
			}
			if got, _ := h.Get(id); got.Alive {
				t.Fatalf("iter %d: terminal %s still alive", iter, id)
			}
		}
		if _, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir()); err == nil {
			t.Fatalf("iter %d: create after CloseAll accepted", iter)
		}
	}
}

// A terminal created after CloseAll must never spawn a child process;
// the fake shell writes a marker at startup so this is observable.
func TestTerminalCreateAfterCloseAllNeverSpawns(t *testing.T) {
	ctx := context.Background()
	h := NewTerminalHub()
	setFakeShell(h, "")
	marker := filepath.Join(t.TempDir(), "started")
	h.ExtraEnv = append(h.ExtraEnv, "GO_AMATE_FAKE_MARKER="+marker)
	h.CloseAll(ctx)
	if _, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir()); err == nil {
		t.Fatal("create after CloseAll succeeded")
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("child process started after CloseAll (marker err=%v)", err)
	}
}

// A child that exits while a descendant still holds the PTY slave open
// must not leave drain blocked or termination silently timing out:
// wait() reaps the child, then expires the read deadline, appends the
// final Closed chunk, and Delete returns promptly. The test kills its
// lingering descendant in cleanup.
func TestTerminalDescendantHoldingSlaveCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h := NewTerminalHub()
	setFakeShell(h, "linger")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	h.ExtraEnv = append(h.ExtraEnv, "GO_AMATE_FAKE_PIDFILE="+pidFile)
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := waitPIDFile(t, pidFile)
	t.Cleanup(func() { cleanupPID(pid) })
	s, ok := h.Stream(info.ID)
	if !ok {
		t.Fatal("stream missing")
	}

	start := time.Now()
	waitStreamClosed(t, s)
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("stream closed too slowly with lingering descendant: %v", elapsed)
	}
	waitTerminalDead(t, h, info.ID)
	delCtx, delCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer delCancel()
	if err := h.Delete(delCtx, info.ID); err != nil {
		t.Fatalf("delete after lingering descendant: %v", err)
	}
}

// Delete and CloseAll racing must both wait for full termination and
// reaping; the terminal is kept registered until Delete finishes.
func TestTerminalDeleteConcurrentCloseAll(t *testing.T) {
	for iter := range 8 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		h := NewTerminalHub()
		setFakeShell(h, "block")
		info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		term := h.lookup(info.ID)
		var wg sync.WaitGroup
		wg.Add(2)
		var delErr error
		go func() {
			defer wg.Done()
			delErr = h.Delete(ctx, info.ID)
		}()
		go func() {
			defer wg.Done()
			h.CloseAll(ctx)
		}()
		wg.Wait()
		cancel()
		if delErr != nil {
			t.Fatalf("iter %d: delete: %v", iter, delErr)
		}
		select {
		case <-term.done:
		case <-time.After(2 * time.Second):
			t.Fatalf("iter %d: terminal not reaped after Delete/CloseAll", iter)
		}
	}
}

// Agy Close with a descendant still holding the PTY slave must expire
// the blocked drain read and close the stream boundedly; cleanup kills
// the descendant. Close runs in a goroutine with an explicit timeout
// so a regression cannot hang before the elapsed-time assertion.
func TestAgyDescendantHoldingSlaveCloseCancellation(t *testing.T) {
	cs := &collectSink{}
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_LINGER=1", "GO_AMATE_FAKE_PIDFILE="+pidFile)
	a := NewAgyAdapter("agy-linger", cfg, cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = a.Close(cctx)
	})
	ad := a.(*agyAdapter)
	s := ad.PTYStream()
	waitStreamText(t, s, 0, "agy linger ready")
	pid := waitPIDFile(t, pidFile)
	t.Cleanup(func() { cleanupPID(pid) })

	start := time.Now()
	closeDone := make(chan error, 1)
	go func() { closeDone <- a.Close(ctx) }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed > 8*time.Second {
			t.Fatalf("agy close too slow with lingering descendant: %v", elapsed)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("agy Close did not return within 8s with lingering descendant")
	}
	waitStreamClosed(t, s)
}

// A lingering descendant plus a blocked large input write must both
// unwind within bounds on standalone terminal shutdown.
func TestTerminalLingeringDescendantBlockedWriteCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h := NewTerminalHub()
	setFakeShell(h, "lingerhold")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	h.ExtraEnv = append(h.ExtraEnv, "GO_AMATE_FAKE_PIDFILE="+pidFile)
	t.Cleanup(func() { h.CloseAll(context.Background()) })
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, ok := h.Stream(info.ID)
	if !ok {
		t.Fatal("stream missing")
	}
	waitStreamText(t, s, 0, "linger-hold")
	pid := waitPIDFile(t, pidFile)
	t.Cleanup(func() { cleanupPID(pid) })
	term := h.lookup(info.ID)

	payload := base64.StdEncoding.EncodeToString(blockedPTYPayload(1 << 20))
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- h.Input(info.ID, protocol.TerminalInputRequest{Data: payload})
	}()
	select {
	case err := <-writeDone:
		t.Fatalf("large write returned before termination: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	delDone := make(chan error, 1)
	go func() { delDone <- h.Delete(ctx, info.ID) }()
	select {
	case err := <-writeDone:
		if err == nil {
			t.Error("blocked write succeeded after termination")
		}
	case <-time.After(3 * time.Second):
		t.Error("blocked write did not return within 3s of termination")
	}
	select {
	case err := <-delDone:
		if err != nil {
			t.Fatalf("delete: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("delete did not return within 8s with lingering descendant")
	}
	waitStreamClosed(t, s)
	select {
	case <-term.done:
	default:
		t.Fatal("terminal done not closed after delete")
	}
}

// Agy Close with a lingering descendant and a blocked large input
// write must return both within bounds.
func TestAgyLingeringDescendantBlockedWriteCancellation(t *testing.T) {
	cs := &collectSink{}
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_LINGER=hold", "GO_AMATE_FAKE_PIDFILE="+pidFile)
	a := NewAgyAdapter("agy-linger-hold", cfg, cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = a.Close(cctx)
	})
	ad := a.(*agyAdapter)
	s := ad.PTYStream()
	waitStreamText(t, s, 0, "agy linger ready")
	pid := waitPIDFile(t, pidFile)
	t.Cleanup(func() { cleanupPID(pid) })

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- ad.WriteRawPTY(blockedPTYPayload(1 << 20))
	}()
	select {
	case err := <-writeDone:
		t.Fatalf("large agy write returned before Close: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	start := time.Now()
	closeDone := make(chan error, 1)
	go func() { closeDone <- a.Close(ctx) }()
	select {
	case err := <-writeDone:
		if err == nil {
			t.Error("blocked agy write succeeded after Close")
		}
	case <-time.After(3 * time.Second):
		t.Error("blocked agy write did not return within 3s of Close")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 8*time.Second {
			t.Fatalf("agy close too slow with lingering descendant and blocked write: %v", elapsed)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("agy Close did not return within 8s with lingering descendant")
	}
	waitStreamClosed(t, s)
}

func TestTerminalCreateValidation(t *testing.T) {
	h := testHub(t)
	ctx := context.Background()
	if _, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: filepath.Join(t.TempDir(), "nope")}, ""); err == nil {
		t.Error("missing cwd accepted")
	}
	if _, err := h.Create(ctx, protocol.CreateTerminalRequest{Cols: 5}, t.TempDir()); err == nil {
		t.Error("invalid cols accepted")
	}
	// Defaults resolve from the supplied default cwd.
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if info.Cols != defaultTermCols || info.Rows != defaultTermRows {
		t.Fatalf("defaults: %+v", info)
	}
}
