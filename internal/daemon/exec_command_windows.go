//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
)

// buildAgentCommand constructs a direct command for resolved targets
// (exe / node + script), or a validated explicit cmd.exe command line
// through SysProcAttr.CmdLine for safely wrapped batch shims.
func buildAgentCommand(res resolvedExec, args []string) (*exec.Cmd, error) {
	if res.CmdShim != "" {
		line, err := buildWindowsCmdShimCommandLine(res.CommandPath, res.CmdShim, args)
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(res.CommandPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
		return cmd, nil
	}
	full := append(append([]string{}, res.PrefixArgs...), args...)
	return exec.Command(res.CommandPath, full...), nil
}
