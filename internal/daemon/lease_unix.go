//go:build !android && !ios && !windows

package daemon

import (
	"errors"
	"syscall"
)

// processAlive reports whether pid names a live process this user can
// signal. EPERM means the process exists but belongs to someone else.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
