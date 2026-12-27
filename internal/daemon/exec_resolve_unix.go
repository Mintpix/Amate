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
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		cand := filepath.Join(dir, name)
		if isExecutableFile(cand) {
			return directExec(cand)
		}
	}
	return notFoundExec(name, "", "")
}
