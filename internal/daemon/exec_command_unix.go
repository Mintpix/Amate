//go:build !android && !ios && !windows

package daemon

import (
	"os"
	"os/exec"
	"strings"
)

// buildAgentCommand constructs a direct command; Unix never needs a
// shell wrapper. PrefixArgs hold node script/args or fixed shim args.
func buildAgentCommand(res resolvedExec, args []string) (*exec.Cmd, error) {
	full := append(append([]string{}, res.PrefixArgs...), args...)
	return exec.Command(res.CommandPath, full...), nil
}

// withAgentEnv builds the child environment with an enriched PATH so
// mise shims and shebang interpreter lookups work under a minimal GUI
// environment, without dropping adapter-specific variables.
func withAgentEnv(cmd *exec.Cmd, res resolvedExec, extra ...string) {
	env := os.Environ()
	pathEnv := enrichUnixPath(os.Getenv("PATH"), res)
	cmd.Env = append(setEnvValue(env, "PATH", pathEnv), extra...)
}

func setEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}
