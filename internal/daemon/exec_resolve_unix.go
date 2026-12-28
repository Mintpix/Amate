//go:build !android && !ios && !windows

package daemon

import (
	"os"
	"path/filepath"
)

// resolveExplicitExecutable uses a configured override verbatim (no
// trimming or PATH fallback); invalid configured values fail.
func resolveExplicitExecutable(name, override string) resolvedExec {
	if override == "" {
		return notFoundExec(name, override, "")
	}
	p, err := filepath.Abs(override)
	if err != nil {
		return notFoundExec(name, override, "resolve "+override+": "+err.Error())
	}
	if !isExecutableFile(p) {
		return notFoundExec(name, override, "")
	}
	return directExec(p)
}

// searchExecutable scans absolute PATH entries for a regular executable
// file, skipping implicit current directory, relative entries,
// directories, and special files such as FIFOs.
func searchExecutable(name string) resolvedExec {
	return searchUnixDirs(name, filepath.SplitList(os.Getenv("PATH")), fallbackUnixDirs())
}

// searchUnixDirs scans explicit PATH entries first, then fallback
// directories (mise shims, Homebrew, user tool locations). Entries are
// absolute, regular executable files; symlink shims stay at their shim
// path so argv[0] identifies the requested tool. Both lists are bounded
// and deduplicated without consulting the current directory.
func searchUnixDirs(name string, pathDirs, fallbackDirs []string) resolvedExec {
	seen := map[string]bool{}
	for _, dir := range append(append([]string{}, pathDirs...), fallbackDirs...) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		cand := filepath.Join(clean, name)
		if isExecutableFile(cand) {
			return directExec(cand)
		}
	}
	return notFoundExec(name, "", "")
}
