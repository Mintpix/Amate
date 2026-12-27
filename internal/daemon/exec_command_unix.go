//go:build !android && !ios && !windows

package daemon

import "os/exec"

// buildAgentCommand constructs a direct command; Unix never needs a
// shell wrapper. PrefixArgs hold node script/args or fixed shim args.
func buildAgentCommand(res resolvedExec, args []string) (*exec.Cmd, error) {
	full := append(append([]string{}, res.PrefixArgs...), args...)
	return exec.Command(res.CommandPath, full...), nil
}
