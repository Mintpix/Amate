//go:build windows

package daemon

import "os"

// openReadOnlyFlags on Windows: os.Root already confines resolution
// inside the root, and O_NONBLOCK/O_NOFOLLOW don't exist there.
const openReadOnlyFlags = os.O_RDONLY

// openReadOnlyNoFollowFlags matches: symlink refusal is handled by
// the Lstat guard before OpenFile on Windows.
const openReadOnlyNoFollowFlags = openReadOnlyFlags

// procTerminate on Windows: there are no POSIX signals — Kill is the
// only reliable termination. Callers still run their bounded wait
// afterward, so behavior degrades to immediate kill.
func procTerminate(p *os.Process) error {
	return p.Kill()
}
