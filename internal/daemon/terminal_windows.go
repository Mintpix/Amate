//go:build windows

package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
)

// defaultShell prefers %COMSPEC%, then cmd.exe — Windows has no
// /bin/sh and no SHELL convention.
func defaultShell() string {
	if cs := os.Getenv("COMSPEC"); cs != "" {
		return cs
	}
	return "cmd.exe"
}

// pipeTerm is the Windows termPipe: real PTYs don't exist outside
// ConPTY, so the child's stdin and combined stdout/stderr ride plain
// os.Pipe pairs. Reads block until the far end closes; cancelRead
// closes the parent read end, cancelWrite closes the stdin end.
// setSize records nothing — a pipe has no window.
type pipeTerm struct {
	r      *os.File // child stdout+stderr
	w      *os.File // child stdin
	mu     sync.Mutex
	closed bool
}

func (p *pipeTerm) Read(b []byte) (int, error) {
	p.mu.Lock()
	f := p.r
	p.mu.Unlock()
	if f == nil {
		return 0, errors.New("terminal pipe closed")
	}
	return f.Read(b)
}

func (p *pipeTerm) Write(b []byte) (int, error) {
	p.mu.Lock()
	f := p.w
	p.mu.Unlock()
	if f == nil {
		return 0, errors.New("terminal pipe closed")
	}
	return f.Write(b)
}

// Close releases both parent ends; drain's blocked Read wakes.
func (p *pipeTerm) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	if p.r != nil {
		_ = p.r.Close()
	}
	if p.w != nil {
		_ = p.w.Close()
	}
	return nil
}

func (p *pipeTerm) cancelRead() {
	p.mu.Lock()
	f := p.r
	p.mu.Unlock()
	if f != nil {
		_ = f.Close()
	}
}

func (p *pipeTerm) cancelWrite() {
	p.mu.Lock()
	f := p.w
	p.mu.Unlock()
	if f != nil {
		_ = f.Close()
	}
}

// A pipe carries no window — resize is a metadata no-op.
func (p *pipeTerm) setSize(cols, rows int) error { return nil }

// spawnTermPipe starts cmd with stdin/stdout pipes (stdout+stderr
// merged so terminal output keeps order).
func spawnTermPipe(cmd *exec.Cmd, cols, rows int) (termPipe, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = outW
	cmd.Stderr = outW
	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = outR.Close()
		_ = outW.Close()
		return nil, fmt.Errorf("start %q: %w", cmd.Path, err)
	}
	// The child owns its copies; the parent keeps only its ends.
	_ = stdinR.Close()
	_ = outW.Close()
	return &pipeTerm{r: outR, w: stdinW}, nil
}
