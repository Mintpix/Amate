//go:build windows

package daemon

import "testing"

// makeFifo has no Windows equivalent (no mkfifo); tests that need one
// skip rather than fail to compile.
func makeFifo(t *testing.T, path string) {
	t.Helper()
	t.Skip("mkfifo unavailable on windows")
}
