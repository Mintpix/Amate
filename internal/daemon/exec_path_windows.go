//go:build windows

package daemon

import "context"

// BootstrapDesktopPath is a no-op on Windows; GUI launches already
// inherit the user PATH and executable shim handling is native.
func BootstrapDesktopPath(context.Context) {}
