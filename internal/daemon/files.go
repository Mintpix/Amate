//go:build !android && !ios

package daemon

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"amate/internal/protocol"
)

// defaultReadCap bounds ReadFile when maxBytes <= 0.
const defaultReadCap = 512 << 10

// maxReadCap is the hard ceiling for ReadFile.
const maxReadCap = 8 << 20

// resolveRoot returns root's absolute and symlink-resolved forms.
func resolveRoot(root string) (abs, resolved string, err error) {
	if root == "" {
		return "", "", errors.New("empty root")
	}
	abs, err = filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	resolved, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", "", err
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", "", err
	}
	if !st.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", root)
	}
	return abs, resolved, nil
}

// within reports whether target is strictly inside root (both must be
// absolute, slash-normalized, symlink-resolved paths for the caller's
// comparison to be meaningful).
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isProtectedComponent reports whether a resolved path component is a
// hidden workspace-internal directory (never exposed through Files).
func isProtectedComponent(name string) bool {
	return name == ".git" || name == WorktreesDir
}

// unsafePathComponent rejects protected directories (including Windows
// case/trailing-dot/space aliases) and Windows device names.
func unsafePathComponent(name string) bool {
	return hostComponentProtected(name) || (runtime.GOOS == "windows" && isWindowsDeviceName(name))
}

// isAbsoluteWorkspaceRel reports whether rel is an absolute, rooted or
// volume-qualified path rather than a workspace-relative one.
func isAbsoluteWorkspaceRel(rel string) bool {
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || filepath.VolumeName(rel) != "" {
		return true
	}
	return runtime.GOOS == "windows" && strings.HasPrefix(rel, `\`)
}

// resolvedHasProtected reports whether any component of rel (relative
// to the symlink-resolved workspace root) is protected.
func resolvedHasProtected(rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if unsafePathComponent(part) {
			return true
		}
	}
	return false
}

// lexicalHasProtected reports whether the raw request path names a
// protected directory lexically (before cleaning/symlink resolution),
// so a protected directory that is itself an in-workspace symlink can
// never be reached through its own name.
func lexicalHasProtected(rel string) bool {
	if rel == "" {
		return false
	}
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if unsafePathComponent(part) {
			return true
		}
	}
	return false
}

// openDirInRoot opens rel inside root non-blocking and verifies the
// opened descriptor is a directory. Non-blocking prevents a FIFO from
// hanging the request; the post-open fstat prevents a check/open race.
func openDirInRoot(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	f, err := root.OpenFile(rel, openReadOnlyFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !st.IsDir() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%q is not a directory", rel)
	}
	return f, st, nil
}

// openRegularInRoot opens rel inside root non-blocking and verifies
// the opened descriptor is a regular file (never a directory, FIFO,
// device or socket), eliminating the stat/open race.
func openRegularInRoot(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	f, err := root.OpenFile(rel, openReadOnlyFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if st.IsDir() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%q is a directory", rel)
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%q is not a regular file", rel)
	}
	return f, st, nil
}

// countWorkspaceLines counts lines in a small regular non-symlink
// file inside root; symlinks and special files are skipped without
// opening their targets and reads are non-blocking and confined to
// root via os.Root with O_NOFOLLOW.
func countWorkspaceLines(rootDir, rel string) (int, bool) {
	if rel == "" || isAbsoluteWorkspaceRel(rel) ||
		strings.ContainsRune(rel, 0) || lexicalHasProtected(rel) {
		return 0, false
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == "." {
		return 0, false
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return 0, false
	}
	defer func() { _ = root.Close() }() // best-effort release
	info, err := root.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return 0, false
	}
	f, err := root.OpenFile(clean, openReadOnlyNoFollowFlags, 0)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }() // best-effort release
	if fst, err := f.Stat(); err != nil || !fst.Mode().IsRegular() || fst.Size() > 4<<20 {
		return 0, false
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	n := 0
	for sc.Scan() {
		n++
	}
	return n, sc.Err() == nil
}

// resolveSafePath validates rel and returns the absolute lexical
// path, the normalised workspace-relative POSIX path, and the
// symlink-resolved path relative to root (used for confined os.Root
// access so internal absolute symlinks work without re-resolving
// user input during open). It rejects traversal, absolute paths,
// protected directory components lexically and after resolution,
// and escaping symlinks (including symlinked ancestors).
func resolveSafePath(root, rel string) (target, relPath, realRel string, err error) {
	if strings.ContainsRune(rel, 0) {
		return "", "", "", fmt.Errorf("NUL byte in path %q", rel)
	}
	if isAbsoluteWorkspaceRel(rel) {
		return "", "", "", fmt.Errorf("absolute path %q not allowed", rel)
	}
	if lexicalHasProtected(rel) {
		return "", "", "", fmt.Errorf("path %q is not accessible", rel)
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", "", "", fmt.Errorf("path %q escapes the workspace", rel)
	}
	absRoot, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return "", "", "", err
	}
	target = filepath.Join(absRoot, clean)
	if clean != "." && !within(absRoot, target) {
		return "", "", "", fmt.Errorf("path %q escapes the workspace", rel)
	}

	// Resolve the deepest EXISTING ancestor so a symlinked parent
	// directory cannot smuggle the target outside root; non-existing
	// trailing components are appended lexically.
	existing := target
	var suffix []string
	for {
		if _, lerr := os.Lstat(existing); lerr == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", "", "", fmt.Errorf("no existing ancestor for %q", rel)
		}
		suffix = append([]string{filepath.Base(existing)}, suffix...)
		existing = parent
	}
	resolvedExisting, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", "", "", err
	}
	resolved := resolvedExisting
	for _, s := range suffix {
		resolved = filepath.Join(resolved, s)
	}
	if resolved != resolvedRoot && !within(resolvedRoot, resolved) {
		return "", "", "", fmt.Errorf("path %q escapes the workspace", rel)
	}
	realRel, rerr := filepath.Rel(resolvedRoot, resolved)
	if rerr != nil {
		return "", "", "", rerr
	}
	if resolvedHasProtected(realRel) {
		return "", "", "", fmt.Errorf("path %q is not accessible", rel)
	}
	relPath = ""
	if clean != "." {
		relPath = posixRel(rel)
	}
	return target, relPath, realRel, nil
}

// ResolveSafePath turns a workspace-relative path into a filesystem
// path guaranteed to stay inside root. Traversal (../), absolute
// paths, symlinks that escape root, and protected directories
// (.git, .amate-worktrees — including through symlink aliases) are
// all refused.
func ResolveSafePath(root, rel string) (string, error) {
	target, _, _, err := resolveSafePath(root, rel)
	return target, err
}

// posixRel normalizes a workspace-relative path to forward slashes,
// mapping the root ("" or ".") to "". File names are preserved
// verbatim (no whitespace trimming).
func posixRel(rel string) string {
	if rel == "" {
		return ""
	}
	clean := path.Clean(filepath.ToSlash(rel))
	if clean == "." || clean == "/" {
		return ""
	}
	return strings.TrimPrefix(clean, "./")
}

// ListFiles lists the direct children of rel (root when empty),
// skipping .git and .amate-worktrees (and symlink aliases resolving
// into them). Directories sort first, then case-insensitive name.
func ListFiles(root, rel string) (protocol.FileTreeResponse, error) {
	res := protocol.FileTreeResponse{
		Cwd:     root,
		Path:    posixRel(rel),
		Entries: []protocol.FileEntry{},
	}
	_, _, dirRealRel, err := resolveSafePath(root, rel)
	if err != nil {
		return res, err
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return res, err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return res, err
	}
	defer func() { _ = osRoot.Close() }() // best-effort release
	dirFile, _, err := openDirInRoot(osRoot, dirRealRel)
	if err != nil {
		return res, err
	}
	defer func() { _ = dirFile.Close() }() // best-effort release
	ents, err := dirFile.ReadDir(-1)
	if err != nil {
		return res, err
	}
	entries := make([]protocol.FileEntry, 0, len(ents))
	for _, de := range ents {
		name := de.Name()
		if unsafePathComponent(name) {
			continue
		}
		childUserPath := path.Join(res.Path, name)
		childRealRel := path.Join(dirRealRel, name)
		// Skip dangling symlinks, escaping symlinks, and aliases into
		// protected directories. Listing uses the symlink-resolved
		// realRelative path through os.Root so internal absolute
		// symlinks are listable while reads stay confined.
		childAbs := filepath.Join(resolvedRoot, filepath.FromSlash(childRealRel))
		realChild, rerr := filepath.EvalSymlinks(childAbs)
		if rerr != nil {
			continue
		}
		if !within(resolvedRoot, realChild) && realChild != resolvedRoot {
			continue
		}
		childReal, rerr := filepath.Rel(resolvedRoot, realChild)
		if rerr != nil || resolvedHasProtected(childReal) {
			continue
		}
		info, ierr := osRoot.Lstat(childReal)
		if ierr != nil {
			continue
		}
		e := protocol.FileEntry{
			Name:  name,
			Path:  childUserPath,
			IsDir: info.IsDir(),
		}
		if !info.IsDir() {
			e.Size = info.Size()
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		li, lj := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})
	res.Entries = entries
	return res, nil
}

// trimPartialRuneTail removes only an incomplete trailing UTF-8
// sequence (lead byte plus some but not all continuation bytes), such
// as a rune split by a truncated read. Complete runes and genuinely
// invalid byte sequences are left untouched.
func trimPartialRuneTail(data []byte) []byte {
	for i := len(data) - 1; i >= 0 && i >= len(data)-4; i-- {
		b := data[i]
		if b < 0x80 {
			return data // ASCII is complete
		}
		if b&0xC0 == 0x80 {
			continue // continuation byte, keep scanning back
		}
		var need int
		switch {
		case b&0xE0 == 0xC0:
			need = 2
		case b&0xF0 == 0xE0:
			need = 3
		case b&0xF8 == 0xF0:
			need = 4
		default:
			return data // invalid lead byte: not a truncated valid rune
		}
		if len(data)-i < need {
			return data[:i]
		}
		return data
	}
	return data
}

// isBinaryContent applies a NUL + UTF-8 + content-type heuristic to
// decide whether bytes look like text. Callers pass the content that
// will actually be returned (truncation-tail rune already trimmed).
func isBinaryContent(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	if !utf8.Valid(data) {
		return true
	}
	ct := http.DetectContentType(data)
	if strings.HasPrefix(ct, "text/") {
		return false
	}
	switch strings.SplitN(ct, ";", 2)[0] {
	case "application/json", "application/xml", "application/javascript",
		"application/x-sh", "image/svg+xml":
		return false
	}
	return true
}

// countTextLines counts lines in a text payload: newlines plus a final
// unterminated line.
func countTextLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// ReadFile returns the content of rel (workspace-relative), capped at
// maxBytes, with binary detection and accurate line counting. Strictly
// read-only; directories, non-regular files (FIFOs, devices, sockets)
// and escaping symlinks are refused. The actual open is confined to
// the workspace with os.Root.
func ReadFile(root, rel string, maxBytes int64) (protocol.FileReadResponse, error) {
	res := protocol.FileReadResponse{Path: posixRel(rel)}
	if maxBytes <= 0 {
		maxBytes = defaultReadCap
	}
	if maxBytes > maxReadCap {
		maxBytes = maxReadCap
	}
	_, relPath, realRel, err := resolveSafePath(root, rel)
	if err != nil {
		return res, err
	}
	if relPath == "" || realRel == "." {
		return res, fmt.Errorf("%q is a directory", rel)
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return res, err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return res, err
	}
	defer func() { _ = osRoot.Close() }() // best-effort release
	// Open the already-validated symlink-resolved relative path
	// through os.Root, non-blocking, then verify the opened
	// descriptor is a regular file. This rejects FIFOs without
	// blocking and closes the check/open race.
	f, fst, err := openRegularInRoot(osRoot, realRel)
	if err != nil {
		return res, err
	}
	defer func() { _ = f.Close() }() // best-effort release
	res.Size = fst.Size()
	res.Truncated = fst.Size() > maxBytes

	limit := maxBytes
	if !res.Truncated {
		limit = fst.Size()
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return res, err
	}
	if res.Truncated {
		data = trimPartialRuneTail(data)
	}
	if isBinaryContent(data) {
		res.Binary = true
		return res, nil
	}
	res.Content = string(data)
	res.LineCount = countTextLines(res.Content)
	if !res.Truncated {
		res.Version = contentVersion(data)
	}
	return res, nil
}
