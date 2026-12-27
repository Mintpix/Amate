//go:build windows

package daemon

import "os"

// openReadOnlyFlags on Windows: os.Root already confines resolution
// inside the root, and O_NONBLOCK/O_NOFOLLOW don't exist there.
const openReadOnlyFlags = os.O_RDONLY

// openReadOnlyNoFollowFlags matches: Windows has no O_NOFOLLOW or
// O_NONBLOCK; callers Lstat before opening and fstat the opened handle
// to verify it is a real directory. There is no atomic no-follow open
// on Windows, so the pre-open Lstat guard is best-effort.
const openReadOnlyNoFollowFlags = openReadOnlyFlags

// procTerminate on Windows: there are no POSIX signals — Kill is the
// only reliable termination. Callers still run their bounded wait
// afterward, so behavior degrades to immediate kill.
func procTerminate(p *os.Process) error {
	return p.Kill()
}
