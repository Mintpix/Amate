//go:build !android && !ios

package main

import (
	"io"

	"amate/internal/hookforward"
)

// maybeForwardHook dispatches the dedicated hook argument before MyGo
// or Local daemon initialization. On Windows the GUI executable and the
// CLI share an inseparable filename (case-insensitively), so agy hooks
// may launch this executable directly with the "hook" argument.
func maybeForwardHook(args []string, in io.Reader, out io.Writer) (bool, int) {
	if len(args) < 2 || args[1] != "hook" {
		return false, 0
	}
	hookforward.Forward(in, out)
	return true, 0
}
