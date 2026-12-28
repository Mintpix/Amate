//go:build windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func detachedSysProcAttr() *syscall.SysProcAttr {
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP keeps the daemon
	// independent of the GUI console and process group.
	return &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200}
}

func notifyDetachedSignals(ch chan<- os.Signal) {
	signal.Notify(ch, os.Interrupt)
}

func detachedTerminate(proc *os.Process) {
	_ = proc.Kill()
}
