//go:build !android && !ios && !windows

package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// defaultShell prefers $SHELL, then /bin/sh.
func defaultShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// unixPTY adapts a PTY master to termPipe. Linux registers the master
// with Go's runtime poller, so deadline cancellation works directly.
// macOS PTYs cannot use deadlines (os.ErrNoDeadline), so that path uses
// nonblocking I/O plus unix.Poll with dedicated wakeup pipes.
type unixPTY struct {
	f            *os.File
	fd           int
	useDeadlines bool

	opMu   sync.RWMutex
	wakeMu sync.Mutex
	closed bool

	readWakeR, readWakeW   int
	writeWakeR, writeWakeW int
	readCanceled           atomic.Bool
	writeCanceled          atomic.Bool
}

const noWakeFD = -1

// configurePTYMaster puts the PTY master in nonblocking mode using
// SyscallConn, avoiding os.File.Fd which switches Go files back to
// blocking mode. It prefers runtime-poller deadlines when available and
// falls back to poll(2) wakeup pipes on macOS.
func configurePTYMaster(f *os.File) (*unixPTY, error) {
	if err := setPTYNonblock(f); err != nil {
		return nil, err
	}
	readErr := f.SetReadDeadline(time.Time{})
	writeErr := readErr
	if readErr == nil {
		writeErr = f.SetWriteDeadline(time.Time{})
	}
	if readErr == nil && writeErr == nil {
		return &unixPTY{
			f: f, useDeadlines: true,
			readWakeR: noWakeFD, readWakeW: noWakeFD,
			writeWakeR: noWakeFD, writeWakeW: noWakeFD,
		}, nil
	}
	if !deadlineUnsupported(readErr) || !deadlineUnsupported(writeErr) {
		return nil, fmt.Errorf("PTY deadlines failed: read=%v write=%v", readErr, writeErr)
	}
	return newPollUnixPTY(f)
}

// deadlineUnsupported reports whether err is the platform saying this
// file type has no deadline support. A nil probe succeeds.
func deadlineUnsupported(err error) bool {
	return err == nil || errors.Is(err, os.ErrNoDeadline) ||
		errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP)
}

func setPTYNonblock(f *os.File) error {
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
	return nonblockErr
}

// newPollUnixPTY builds the portable nonblocking polling transport.
// Tests use it on Linux too, so the macOS path is exercised locally.
func newPollUnixPTY(f *os.File) (*unixPTY, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var fd int
	var setupErr error
	if err := raw.Control(func(h uintptr) {
		fd = int(h)
		setupErr = unix.SetNonblock(fd, true)
	}); err != nil {
		return nil, err
	}
	if setupErr != nil {
		return nil, setupErr
	}
	rr, rw, err := makeWakePipe()
	if err != nil {
		return nil, err
	}
	wr, ww, err := makeWakePipe()
	if err != nil {
		closeWakePair(rr, rw)
		return nil, err
	}
	return &unixPTY{
		f: f, fd: fd, useDeadlines: false,
		readWakeR: rr, readWakeW: rw,
		writeWakeR: wr, writeWakeW: ww,
	}, nil
}

func makeWakePipe() (r, w int, err error) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		return 0, 0, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	_ = unix.SetNonblock(fds[0], true)
	_ = unix.SetNonblock(fds[1], true)
	return fds[0], fds[1], nil
}

func closeWakePair(r, w int) {
	if r >= 0 {
		_ = unix.Close(r)
	}
	if w >= 0 {
		_ = unix.Close(w)
	}
}

func (p *unixPTY) wakeRead() {
	p.wakeMu.Lock()
	if p.readWakeW >= 0 {
		_ = unix.Close(p.readWakeW)
		p.readWakeW = noWakeFD
	}
	p.wakeMu.Unlock()
}

func (p *unixPTY) wakeWrite() {
	p.wakeMu.Lock()
	if p.writeWakeW >= 0 {
		_ = unix.Close(p.writeWakeW)
		p.writeWakeW = noWakeFD
	}
	p.wakeMu.Unlock()
}

func (p *unixPTY) cancelRead() {
	p.readCanceled.Store(true)
	if p.useDeadlines {
		_ = p.f.SetReadDeadline(time.Now())
		return
	}
	p.wakeRead()
}

func (p *unixPTY) cancelWrite() {
	p.writeCanceled.Store(true)
	if p.useDeadlines {
		_ = p.f.SetWriteDeadline(time.Now())
		return
	}
	p.wakeWrite()
}

func (p *unixPTY) pollReady(event int16, wakeR int, canceled *atomic.Bool) error {
	fds := []unix.PollFd{
		{Fd: int32(p.fd), Events: event},
		{Fd: int32(wakeR), Events: unix.POLLIN},
	}
	for {
		fds[0].Revents = 0
		fds[1].Revents = 0
		_, err := unix.Poll(fds, -1)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return err
		}
		if fds[0].Revents&unix.POLLNVAL != 0 || fds[1].Revents&unix.POLLNVAL != 0 {
			return os.ErrClosed
		}
		if canceled.Load() || fds[1].Revents != 0 {
			return os.ErrDeadlineExceeded
		}
		if fds[0].Revents != 0 {
			return nil
		}
	}
}

func (p *unixPTY) Read(b []byte) (int, error) {
	if p.useDeadlines {
		if p.readCanceled.Load() {
			return 0, os.ErrDeadlineExceeded
		}
		return p.f.Read(b)
	}
	if len(b) == 0 {
		return 0, nil
	}
	p.opMu.RLock()
	defer p.opMu.RUnlock()
	if p.closed {
		return 0, os.ErrClosed
	}
	if p.readCanceled.Load() {
		return 0, os.ErrDeadlineExceeded
	}
	for {
		n, err := unix.Read(p.fd, b)
		if err == nil {
			if n == 0 {
				return 0, io.EOF
			}
			return n, nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			if perr := p.pollReady(unix.POLLIN, p.readWakeR, &p.readCanceled); perr != nil {
				return 0, perr
			}
			continue
		}
		if errors.Is(err, unix.EIO) {
			// macOS reports EIO when the last slave closes.
			return 0, io.EOF
		}
		return 0, err
	}
}

func (p *unixPTY) Write(b []byte) (int, error) {
	if p.useDeadlines {
		if p.writeCanceled.Load() {
			return 0, os.ErrDeadlineExceeded
		}
		return p.f.Write(b)
	}
	if len(b) == 0 {
		return 0, nil
	}
	p.opMu.RLock()
	defer p.opMu.RUnlock()
	if p.closed {
		return 0, os.ErrClosed
	}
	if p.writeCanceled.Load() {
		return 0, os.ErrDeadlineExceeded
	}
	return p.writePolled(b)
}

func (p *unixPTY) writePolled(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		if p.writeCanceled.Load() {
			return total, os.ErrDeadlineExceeded
		}
		n, err := unix.Write(p.fd, b[total:])
		if n > 0 {
			total += n
		}
		if err == nil && n == 0 {
			return total, io.ErrShortWrite
		}
		if err == nil || errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			if perr := p.pollReady(unix.POLLOUT, p.writeWakeR, &p.writeCanceled); perr != nil {
				return total, perr
			}
			continue
		}
		return total, err
	}
	return total, nil
}

func (p *unixPTY) Close() error {
	if p.useDeadlines {
		return p.f.Close()
	}
	p.cancelRead()
	p.cancelWrite()
	p.opMu.Lock()
	defer p.opMu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	p.closed = true
	closeErr := p.f.Close()
	p.wakeMu.Lock()
	closeWakePair(p.readWakeR, noWakeFD)
	closeWakePair(p.writeWakeR, noWakeFD)
	p.readWakeR, p.writeWakeR = noWakeFD, noWakeFD
	p.wakeMu.Unlock()
	if errors.Is(closeErr, os.ErrClosed) {
		return nil
	}
	return closeErr
}

func (p *unixPTY) setSize(cols, rows int) error {
	if p.useDeadlines {
		return ptySetSize(p.f, cols, rows)
	}
	p.opMu.RLock()
	defer p.opMu.RUnlock()
	if p.closed {
		return os.ErrClosed
	}
	return unix.IoctlSetWinsize(p.fd, unix.TIOCSWINSZ,
		&unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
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

// ptyPipe adapts the PTY master to termPipe through the shared unixPTY
// transport so shell terminals and agy sessions use identical
// cross-platform cancellation.
type ptyPipe struct {
	pty *unixPTY
	f   *os.File
}

func (p *ptyPipe) Read(b []byte) (int, error)  { return p.pty.Read(b) }
func (p *ptyPipe) Write(b []byte) (int, error) { return p.pty.Write(b) }
func (p *ptyPipe) Close() error                { return p.pty.Close() }
func (p *ptyPipe) cancelRead()                 { p.pty.cancelRead() }
func (p *ptyPipe) cancelWrite()                { p.pty.cancelWrite() }
func (p *ptyPipe) setSize(cols, rows int) error {
	return p.pty.setSize(cols, rows)
}

// spawnTermPipe starts cmd under a real PTY sized cols×rows.
func spawnTermPipe(cmd *exec.Cmd, cols, rows int) (termPipe, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	transport, err := configurePTYMaster(f)
	if err != nil {
		_ = f.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return nil, fmt.Errorf("configure PTY master: %w", err)
	}
	return &ptyPipe{pty: transport, f: f}, nil
}
