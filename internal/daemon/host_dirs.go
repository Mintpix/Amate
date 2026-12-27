//go:build !android && !ios

package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"amate/internal/protocol"
)

// resolveFSDirPath canonicalizes a host directory request for the
// workspace picker. It preserves whitespace in legal directory names
// (only the exact empty string falls back to home), rejects raw
// traversal components, protected components before and after symlink
// resolution, and non-local Windows namespaces (UNC/device paths).
func resolveFSDirPath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("invalid path: NUL byte")
	}
	if raw == "" {
		home, err := defaultWorkingDir()
		if err != nil {
			return "", err
		}
		raw = home
	}
	if err := validateRawHostPath(raw); err != nil {
		return "", err
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("path must be absolute")
	}
	clean := filepath.Clean(raw)
	if err := validateResolvedHostPath(clean); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("cannot open directory: %w", err)
	}
	if err := validateResolvedHostPath(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

// defaultWorkingDir returns the host user's home directory for empty
// session/terminal cwd values. Never fall back to the daemon process
// cwd: GUI launches and Windows shims can run from a shim directory.
func defaultWorkingDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("home directory unavailable")
	}
	return filepath.Clean(home), nil
}

func validateRawHostPath(raw string) error {
	if err := validateHostPathPrefix(raw); err != nil {
		return err
	}
	for _, part := range splitHostPathParts(raw) {
		if part == ".." {
			return errors.New("path traversal is not allowed")
		}
		if err := validateHostComponent(part); err != nil {
			return err
		}
	}
	return nil
}

func validateResolvedHostPath(path string) error {
	if err := validateHostPathPrefix(path); err != nil {
		return err
	}
	for _, part := range splitHostPathParts(path) {
		if part == ".." {
			return errors.New("path traversal is not allowed")
		}
		if err := validateHostComponent(part); err != nil {
			return err
		}
	}
	return nil
}

func validateHostPathPrefix(path string) error {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, `//`) ||
		strings.HasPrefix(path, `\??\`) || strings.HasPrefix(path, `//?/`) ||
		strings.HasPrefix(path, `//./`) {
		return errors.New("non-local path is not allowed")
	}
	if runtime.GOOS == "windows" && !isWindowsLocalDriveAbsPath(path) {
		return errors.New("non-local Windows path is not allowed")
	}
	return nil
}

func splitHostPathParts(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
}

func validateHostComponent(part string) error {
	if hostComponentProtected(part) {
		return errors.New("protected path is not allowed")
	}
	if runtime.GOOS == "windows" && isWindowsDeviceName(part) {
		return errors.New("device path is not allowed")
	}
	return nil
}

func hostComponentProtected(name string) bool {
	if isProtectedComponent(name) {
		return true
	}
	return runtime.GOOS == "windows" && windowsProtectedComponent(name)
}

// windowsProtectedComponent rejects protected directory aliases that
// Win32 would normalize to .git/.amate-worktrees via trailing dots or
// spaces, and matches case-insensitively.
func windowsProtectedComponent(name string) bool {
	trimmed := strings.TrimRight(name, ". ")
	return strings.EqualFold(trimmed, ".git") || strings.EqualFold(trimmed, WorktreesDir)
}

func isWindowsDeviceName(name string) bool {
	base := strings.TrimRight(name, ". ")
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	upper := strings.ToUpper(strings.TrimSpace(base))
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		return upper[3] >= '1' && upper[3] <= '9'
	}
	return false
}

// openHostDirectory opens abs after a pre-open Lstat guard (needed on
// Windows, which has no O_NOFOLLOW), then verifies the opened handle is
// a real directory. Unix also uses O_NOFOLLOW/O_NONBLOCK to close the
// race and avoid blocking on special files.
func openHostDirectory(abs string) (*os.File, error) {
	linfo, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("cannot open directory: %w", err)
	}
	if !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("path is not a directory")
	}
	f, err := os.OpenFile(abs, openReadOnlyNoFollowFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot open directory: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cannot stat directory: %w", err)
	}
	if !st.Mode().IsDir() {
		_ = f.Close()
		return nil, errors.New("path is not a directory")
	}
	return f, nil
}

// listHostSubdirs opens the canonical directory and lists only real
// non-symlink child directories. Symlink entries and special files are
// skipped instead of followed.
func listHostSubdirs(abs string) ([]protocol.DirEntry, error) {
	f, err := openHostDirectory(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	ents, err := f.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("cannot read directory: %w", err)
	}
	entries := make([]protocol.DirEntry, 0, len(ents))
	for _, de := range ents {
		name := de.Name()
		if hostComponentProtected(name) {
			continue
		}
		if runtime.GOOS == "windows" && isWindowsDeviceName(name) {
			continue
		}
		child := filepath.Join(abs, name)
		info, lerr := os.Lstat(child)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		_, gitErr := os.Lstat(filepath.Join(child, ".git"))
		entries = append(entries, protocol.DirEntry{
			Name:  name,
			Path:  child,
			IsGit: gitErr == nil,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		li, lj := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

func quickDirRoots() []protocol.DirRoot {
	roots := make([]protocol.DirRoot, 0, 4)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, protocol.DirRoot{Name: "Home", Path: filepath.Clean(home)})
	}
	if runtime.GOOS == "windows" {
		for letter := byte('A'); letter <= 'Z'; letter++ {
			drive := string(letter) + `:\`
			if st, err := os.Stat(drive); err == nil && st.IsDir() {
				roots = append(roots, protocol.DirRoot{Name: drive, Path: drive})
			}
		}
		return roots
	}
	roots = append(roots, protocol.DirRoot{Name: "Root", Path: "/"})
	return roots
}
