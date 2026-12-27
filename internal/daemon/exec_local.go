//go:build !android && !ios

package daemon

import (
	"path/filepath"
	"runtime"
	"strings"
)

// isLocalAbsolutePath reports whether p is a verifiable absolute local
// path on the current host (drive-letter local path on Windows, POSIX
// absolute path on Unix, rejecting UNC/device namespace forms).
func isLocalAbsolutePath(p string) bool {
	if runtime.GOOS == "windows" {
		return isWindowsLocalDriveAbsPath(p)
	}
	if !filepath.IsAbs(p) {
		return false
	}
	if strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\\`) ||
		strings.HasPrefix(p, `\??\`) || strings.HasPrefix(p, "//?/") ||
		strings.HasPrefix(p, "//./") {
		return false
	}
	return true
}
