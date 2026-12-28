//go:build !android && !ios && windows

package daemon

import "os"

// processAlive reports whether pid names a live process. On Windows
// os.FindProcess opens a handle and fails when the process is gone.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}
