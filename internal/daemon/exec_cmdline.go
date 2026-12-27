//go:build !android && !ios

package daemon

import (
	"errors"
	"fmt"
	"strings"
)

// validateWindowsShellArg rejects characters that cannot be expressed
// safely inside a quoted cmd.exe token: quotes/percent/delayed-bang
// expansion and control characters (including CR/LF/NUL).
func validateWindowsShellArg(s string) error {
	for _, r := range s {
		switch r {
		case '"', '%', '!':
			return fmt.Errorf("disallowed character %q", r)
		}
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("control character 0x%02x", r)
		}
	}
	return nil
}

func quoteWindowsCmdToken(s string) string {
	return `"` + s + `"`
}

// buildWindowsCmdShimCommandLine builds an explicit cmd.exe command
// line using SysProcAttr.CmdLine (bypassing Go's argv escaping, which
// does not match cmd.exe's quoting rules). Every token is quoted; the
// inner command line is wrapped in an extra pair of quotes for
// `/d /s /c` so /s strips exactly the wrapper and preserves the
// individual quoted tokens.
func buildWindowsCmdShimCommandLine(cmdExe, shimPath string, args []string) (string, error) {
	if cmdExe == "" || shimPath == "" {
		return "", errors.New("empty cmd.exe or shim path")
	}
	if err := validateWindowsShellArg(cmdExe); err != nil {
		return "", fmt.Errorf("cmd.exe path: %w", err)
	}
	if err := validateWindowsShellArg(shimPath); err != nil {
		return "", fmt.Errorf("shim path: %w", err)
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWindowsCmdToken(shimPath))
	for _, a := range args {
		if err := validateWindowsShellArg(a); err != nil {
			return "", fmt.Errorf("argument %q: %w", a, err)
		}
		parts = append(parts, quoteWindowsCmdToken(a))
	}
	inner := strings.Join(parts, " ")
	return quoteWindowsCmdToken(cmdExe) + ` /d /s /c "` + inner + `"`, nil
}
