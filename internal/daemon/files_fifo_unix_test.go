//go:build !android && !ios && !windows

package daemon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// makeFifo creates a named pipe for FIFO-specific tests; Windows skips.
func makeFifo(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
}

// FIFOs and FIFO symlinks must never block a read or listing —
// non-regular types are rejected before open. Unix-only: Windows has
// no mkfifo.
func TestFilesNonRegularNeverBlocks(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "fifo"), filepath.Join(root, "fifolink")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	for _, name := range []string{"fifo", "fifolink"} {
		done := make(chan error, 1)
		go func(name string) {
			_, err := ReadFile(root, name, 0)
			done <- err
		}(name)
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("ReadFile(%q) accepted non-regular file", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ReadFile(%q) blocked on non-regular file", name)
		}
		// Listing a FIFO or a symlink to a FIFO must fail promptly
		// instead of blocking before the type check.
		listDone := make(chan error, 1)
		go func(name string) {
			_, err := ListFiles(root, name)
			listDone <- err
		}(name)
		select {
		case err := <-listDone:
			if err == nil {
				t.Errorf("ListFiles(%q) accepted non-directory", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ListFiles(%q) blocked on non-regular file", name)
		}
	}
}
