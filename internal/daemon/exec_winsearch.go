//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"strings"
)

func allowedWindowsExecExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".exe", ".com", ".cmd", ".bat", ".ps1":
		return true
	}
	return false
}

type windowsSearchState struct {
	fallback *resolvedExec
	warning  string
}

// searchWindowsPath scans Windows PATH entries for candidate agent
// executables. Entries are validated as local drive-letter absolute
// paths before any Stat, so relative/empty entries, implicit current
// directory, UNC/device entries (both slash forms), invalid
// extensions, and unresolved candidates are skipped and cannot mask a
// later usable program. A safe batch wrapper fallback is only returned
// when no directly resolved target exists in any PATH directory.
func searchWindowsPath(name, lookup, pathEnv string, isLocal func(string) bool, resolve func(string) resolvedExec) resolvedExec {
	exts, bad := windowsLookupExts(name, lookup)
	if bad != nil {
		return *bad
	}
	var state windowsSearchState
	for _, rawDir := range filepath.SplitList(pathEnv) {
		dir, ok := cleanWindowsPathEntry(rawDir, isLocal)
		if !ok {
			continue
		}
		if res, found := scanWindowsDir(lookup, exts, dir, resolve, &state); found {
			return res
		}
	}
	if state.fallback != nil {
		return *state.fallback
	}
	if state.warning != "" {
		return resolvedExec{Warning: state.warning}
	}
	return notFoundExec(name, "", "")
}

func windowsLookupExts(name, lookup string) ([]string, *resolvedExec) {
	if filepath.Ext(lookup) == "" {
		return []string{".exe", ".com", ".cmd", ".bat", ".ps1"}, nil
	}
	if !allowedWindowsExecExt(filepath.Ext(lookup)) {
		res := notFoundExec(name, "", "unsupported executable extension for "+lookup)
		return nil, &res
	}
	return []string{""}, nil
}

func cleanWindowsPathEntry(rawDir string, isLocal func(string) bool) (string, bool) {
	dir := strings.Trim(strings.TrimSpace(rawDir), `"`)
	if !isLocal(dir) {
		return "", false
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", false
	}
	return dir, true
}

func scanWindowsDir(lookup string, exts []string, dir string, resolve func(string) resolvedExec, state *windowsSearchState) (resolvedExec, bool) {
	for _, ext := range exts {
		cand := filepath.Join(dir, lookup+ext)
		if !isRegularFile(cand) {
			continue
		}
		res := resolve(cand)
		if res.Found {
			if !res.IsShim || res.ShimResolved {
				return res, true
			}
			if state.fallback == nil {
				copyRes := res
				state.fallback = &copyRes
			}
			continue
		}
		if state.warning == "" && res.Warning != "" {
			state.warning = res.Warning
		}
	}
	return resolvedExec{}, false
}
