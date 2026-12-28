//go:build !android && !ios && !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func detachedSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

func notifyDetachedSignals(ch chan<- os.Signal) {
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
}

func detachedTerminate(proc *os.Process) {
	_ = proc.Signal(syscall.SIGTERM)
}
