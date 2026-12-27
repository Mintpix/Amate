//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
)

// resolvedExec describes how to spawn an agent executable, including a
// Windows shim that was resolved to a real target or safely wrapped.
type resolvedExec struct {
	// Path is the discovered source path (the shim path when IsShim).
	Path string
	// CommandPath is the executable actually passed to exec.Command.
	CommandPath string
	// PrefixArgs are inserted before the caller's args (node script
	// and fixed shim arguments).
	PrefixArgs []string
	// CmdShim is set when a batch shim must be invoked through the
	// trusted cmd.exe with a validated command line.
	CmdShim string
	Found   bool
	IsShim  bool
	// ShimResolved reports that a shim was unwrapped to a real exe or
	// node + script instead of falling back to a shell wrapper.
	ShimResolved bool
	Warning      string
}

func agentBinEnv(name string) string {
	switch name {
	case "pi":
		return "AMATE_PI_BIN"
	case "agy":
		return "AMATE_AGY_BIN"
	}
	return ""
}

// resolveAgentExecutable resolves an agent executable with precedence:
// explicit override (ManagerOptions or config), AMATE_PI_BIN /
// AMATE_AGY_BIN, then PATH search. Platform-specific files handle
// Windows shim unwrapping and Unix LookPath.
func resolveAgentExecutable(name, override string) resolvedExec {
	if override == "" {
		if envName := agentBinEnv(name); envName != "" {
			override = os.Getenv(envName)
		}
	}
	if override != "" {
		return resolveExplicitExecutable(name, override)
	}
	return searchExecutable(name)
}

func notFoundExec(name, override, reason string) resolvedExec {
	warning := reason
	if warning == "" {
		if override != "" {
			warning = name + " executable not found at " + override
		} else {
			warning = name + " executable not found on PATH"
		}
	}
	if override != "" {
		warning += "; set " + agentBinEnv(name) + " or configure it in Settings → Agents"
	} else {
		warning += "; install it, set " + agentBinEnv(name) + ", or configure it in Settings → Agents"
	}
	return resolvedExec{Warning: warning}
}

func directExec(path string) resolvedExec {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	return resolvedExec{Path: path, CommandPath: path, Found: true}
}

func isRegularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// isExecutableFile requires a regular file and, on Unix, at least one
// execute permission bit. Special files and non-executable overrides
// are never reported as found.
func isExecutableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode().Perm()&0o111 != 0
}

func replaceAllFold(s, old, repl string) string {
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(old))
	return re.ReplaceAllString(s, repl)
}
