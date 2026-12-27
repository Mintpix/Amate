//go:build windows

package daemon

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// configureNoConsole prevents console child processes launched from the
// GUI from flashing or owning a console window. It preserves any
// existing SysProcAttr fields (notably an explicit cmd.exe CmdLine).
func configureNoConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}
