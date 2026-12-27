//go:build !android && !ios && !windows

package daemon

import (
	"os"
	"syscall"
)

// openReadOnlyFlags is the ordinary non-blocking read-only open used
// for directory and regular-file inspection inside an os.Root.
const openReadOnlyFlags = os.O_RDONLY | syscall.O_NONBLOCK

// openReadOnlyNoFollowFlags additionally refuses to follow a final
// symlink (transcript/workspace-line counting).
const openReadOnlyNoFollowFlags = openReadOnlyFlags | syscall.O_NOFOLLOW

// procTerminate asks a child process to exit; unix sends SIGTERM so a
// cooperating agent can shut down gracefully before Kill escalates.
func procTerminate(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}
