//go:build !android && !ios && !windows

package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/creack/pty"
)

// unixAgyProcess is the Unix PTY transport backed by /dev/ptmx through
// the shared unixPTY polling/deadline transport.
type unixAgyProcess struct {
	ptmx *os.File
	pty  *unixPTY
	cmd  *exec.Cmd
}

func (p *unixAgyProcess) ReadOutput(buf []byte) (int, error) { return p.pty.Read(buf) }

func (p *unixAgyProcess) WriteInput(b []byte) error {
	n, err := p.pty.Write(b)
	if err != nil {
		return err
	}
	if n != len(b) {
		return io.ErrShortWrite
	}
	return nil
}

func (p *unixAgyProcess) Resize(cols, rows int) error {
	return p.pty.setSize(cols, rows)
}

func (p *unixAgyProcess) CancelRead()  { p.pty.cancelRead() }
func (p *unixAgyProcess) CancelWrite() { p.pty.cancelWrite() }
func (p *unixAgyProcess) Close()       { _ = p.pty.Close() }

func (p *unixAgyProcess) Terminate() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
}

func (p *unixAgyProcess) Kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

func (p *unixAgyProcess) Wait() error    { return p.cmd.Wait() }
func (p *unixAgyProcess) ProcessExited() {}

func startAgyProcess(cmd *exec.Cmd, rows, cols int) (agyProcess, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: uint16(rows),
		Cols: uint16(cols),
	})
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
		return nil, fmt.Errorf("configure agy PTY master: %w", err)
	}
	return &unixAgyProcess{ptmx: f, pty: transport, cmd: cmd}, nil
}

// quoteHookCommand wraps a path for `sh -c` hook commands.
func quoteHookCommand(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// defaultHookForwarderExecutable prefers a sibling CLI next to the
// daemon executable, then PATH. It never falls back to the current
// executable: the daemon has no hook dispatch.
func defaultHookForwarderExecutable() (string, error) {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "amate")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	if path, err := exec.LookPath("amate"); err == nil {
		return path, nil
	}
	return "", errors.New("amate hook forwarder binary not found (need sibling bin/amate or amate on PATH)")
}
