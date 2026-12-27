//go:build !android && !ios && !windows

package daemon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestUnixPathSearchSkipsNonRegularEntries(t *testing.T) {
	dirCheck := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirCheck, "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dirCheck, "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirFifo := t.TempDir()
	fifo := filepath.Join(dirFifo, "pi")
	if err := syscall.Mkfifo(fifo, 0o755); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := os.Chmod(fifo, 0o755); err != nil {
		t.Fatal(err)
	}
	dirReal := t.TempDir()
	real := filepath.Join(dirReal, "pi")
	if err := os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pathEnv := ".:relative-bin" + string(os.PathListSeparator) +
		dirCheck + string(os.PathListSeparator) +
		dirFifo + string(os.PathListSeparator) + dirReal
	t.Setenv("AMATE_PI_BIN", "")
	t.Setenv("PATH", pathEnv)
	res := resolveAgentExecutable("pi", "")
	if !res.Found || res.CommandPath != real {
		t.Fatalf("expected real executable %q, got %+v", real, res)
	}
}
