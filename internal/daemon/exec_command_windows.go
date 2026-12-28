//go:build windows

package daemon

import (
	"os"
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
		configureNoConsole(cmd)
		return cmd, nil
	}
	full := append(append([]string{}, res.PrefixArgs...), args...)
	cmd := exec.Command(res.CommandPath, full...)
	configureNoConsole(cmd)
	return cmd, nil
}

// withAgentEnv keeps the existing Windows environment plus adapter
// variables; PATH discovery and shims are native on Windows.
func withAgentEnv(cmd *exec.Cmd, _ resolvedExec, extra ...string) {
	cmd.Env = append(os.Environ(), extra...)
}
