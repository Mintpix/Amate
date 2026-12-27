//go:build !android && !ios

package daemon

import (
	"os"
	"runtime"
	"testing"

	"amate/internal/protocol"
)

// requireAgyPTY skips on Windows: the Windows agy adapter explicitly
// reports that a real PTY is unavailable, so PTY-backed session tests
// only apply to Unix hosts.
func requireAgyPTY(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("agy requires a real PTY (unix only)")
	}
}

// fakeAgyConfig builds the shared agy test config on every platform;
// the fake process itself (TestHelperAgyPTY) only exists on unix.
func fakeAgyConfig(t *testing.T, mode protocol.ApprovalMode) AgyConfig {
	t.Helper()
	return AgyConfig{
		Binary:       os.Args[0],
		Args:         []string{"-test.run", "TestHelperAgyPTY"},
		Env:          []string{"GO_AMATE_FAKE_AGY=1"},
		DaemonURL:    "http://127.0.0.1:1",
		ApprovalMode: mode,
	}
}
