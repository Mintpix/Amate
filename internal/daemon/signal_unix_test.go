//go:build !android && !ios && !windows

package daemon

import (
	"os/signal"
	"syscall"
)

func ignoreSIGHUP() { signal.Ignore(syscall.SIGHUP) }
