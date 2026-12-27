//go:build !android && !ios && !windows

package daemon

import "os/exec"

// configureNoConsole is a no-op outside Windows.
func configureNoConsole(cmd *exec.Cmd) {}
