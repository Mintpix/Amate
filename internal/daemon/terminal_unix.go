//go:build !android && !ios && !windows

package daemon

import (
	"fmt"
	"os"
	"os/exec"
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

// ptyPipe adapts the PTY master to termPipe — deadlines drive
// cancellation so a blocked drain or write wakes without relying on
// descriptor-close semantics.
type ptyPipe struct{ f *os.File }

func (p *ptyPipe) Read(b []byte) (int, error)  { return p.f.Read(b) }
func (p *ptyPipe) Write(b []byte) (int, error) { return p.f.Write(b) }
func (p *ptyPipe) Close() error                { return p.f.Close() }
func (p *ptyPipe) cancelRead()                 { _ = p.f.SetReadDeadline(time.Now()) }
func (p *ptyPipe) cancelWrite()                { _ = p.f.SetWriteDeadline(time.Now()) }
func (p *ptyPipe) setSize(cols, rows int) error {
	return ptySetSize(p.f, cols, rows)
}

// spawnTermPipe starts cmd under a real PTY sized cols×rows.
func spawnTermPipe(cmd *exec.Cmd, cols, rows int) (termPipe, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	if err := configurePTYMaster(f); err != nil {
		_ = f.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return nil, fmt.Errorf("configure PTY master: %w", err)
	}
	return &ptyPipe{f: f}, nil
}
