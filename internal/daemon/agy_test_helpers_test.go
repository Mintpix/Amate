//go:build !android && !ios

package daemon

import (
	"os"
	"testing"

	"amate/internal/protocol"
)

// requireAgyPTY is kept as a capability hook for PTY-backed session
// tests; Windows ConPTY supports the same fake agy helper.
func requireAgyPTY(t *testing.T) {
	t.Helper()
}

// fakeAgyConfig builds the shared agy test config on every platform.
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
