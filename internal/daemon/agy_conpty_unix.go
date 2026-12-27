//go:build !android && !ios && !windows

package daemon

// conPTYHostWarning is empty on Unix hosts; the capability warning is
// Windows-specific.
func conPTYHostWarning() string { return "" }
