//go:build windows

package daemon

import (
	"fmt"
	"os"
	"os/exec"
)

// defaultShell prefers %COMSPEC%, then cmd.exe — Windows has no
// /bin/sh and no SHELL convention.
func defaultShell() string {
	if cs := os.Getenv("COMSPEC"); cs != "" {
		return cs
	}
	return "cmd.exe"
}

// winAgyProcess implements termPipe on Windows through its shared
// ConPTY transport, so standalone terminals have a real console window,
// resize, and interactive input just like agy sessions.
func (p *winAgyProcess) Read(b []byte) (int, error) { return p.ReadOutput(b) }

func (p *winAgyProcess) Write(b []byte) (int, error) {
	if err := p.WriteInput(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (p *winAgyProcess) cancelRead()  { p.CancelRead() }
func (p *winAgyProcess) cancelWrite() { p.CancelWrite() }
func (p *winAgyProcess) setSize(cols, rows int) error {
	return p.Resize(cols, rows)
}

// termConPTY adapts *winAgyProcess to termPipe's Close() error
// signature while keeping the promoted termProcess methods.
type termConPTY struct{ *winAgyProcess }

func (p *termConPTY) Close() error {
	p.winAgyProcess.Close()
	return nil
}

// spawnTermPipe starts cmd under a real ConPTY sized cols×rows.
func spawnTermPipe(cmd *exec.Cmd, cols, rows int) (termPipe, error) {
	if err := conPTYAvailable(); err != nil {
		return nil, fmt.Errorf("ConPTY unavailable on this Windows version: %w", err)
	}
	proc, err := startWindowsConPTYProcess(cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	return &termConPTY{proc}, nil
}
