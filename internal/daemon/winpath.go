//go:build !android && !ios

package daemon

import "strings"

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// isWindowsLocalDriveAbsPath accepts only drive-letter absolute local
// Windows paths (C:\... or C:/...), rejecting UNC (both slash forms),
// device namespaces, drive-relative paths, and additional colons such
// as alternate data streams.
func isWindowsLocalDriveAbsPath(p string) bool {
	if len(p) < 3 || !isASCIIAlpha(p[0]) || p[1] != ':' {
		return false
	}
	if p[2] != '\\' && p[2] != '/' {
		return false
	}
	if strings.ContainsRune(p[2:], ':') {
		return false
	}
	return true
}
