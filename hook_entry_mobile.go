//go:build android || ios

package main

import "io"

// maybeForwardHook is a no-op on mobile builds; only the CLI and the
// desktop executable host the hook forwarder.
func maybeForwardHook(args []string, in io.Reader, out io.Writer) (bool, int) {
	return false, 0
}
