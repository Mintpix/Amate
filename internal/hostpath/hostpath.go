// Package hostpath implements lexical host-path handling for clients
// that may talk to a different OS than the one they run on. Paths keep
// their original bytes (including trailing spaces and case) except
// when comparing identity.
package hostpath

import (
	pathpkg "path"
	"strings"
)

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// IsWindows reports whether p uses Windows path syntax.
func IsWindows(p string) bool {
	if len(p) >= 2 && isAlpha(p[0]) && p[1] == ':' {
		return true
	}
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return !strings.HasPrefix(p, "/") && strings.Contains(p, `\`)
}

// Root returns the root prefix for p and whether p is Windows.
func Root(p string) (root string, windows bool) {
	if IsWindows(p) {
		if len(p) >= 2 && isAlpha(p[0]) && p[1] == ':' {
			return p[:2] + `\`, true
		}
		if strings.HasPrefix(p, `\\`) {
			rest := strings.TrimLeft(p[2:], `\/`)
			rest = strings.ReplaceAll(rest, `/`, `\`)
			parts := strings.Split(rest, `\`)
			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				return `\\` + parts[0] + `\` + parts[1], true
			}
			return `\\` + rest, true
		}
		return `\`, true
	}
	if strings.HasPrefix(p, "/") {
		return "/", false
	}
	return "", false
}

// Base returns the final component without trimming valid spaces;
// roots return themselves.
func Base(p string) string {
	if p == "" {
		return ""
	}
	root, win := Root(p)
	seps := "/"
	if win {
		seps = `/\`
	}
	end := len(p)
	for end > len(root) && strings.ContainsRune(seps, rune(p[end-1])) {
		end--
	}
	if end <= len(root) {
		if root != "" {
			return root
		}
		return p
	}
	trimmed := p[:end]
	idx := strings.LastIndexAny(trimmed, seps)
	if idx < 0 {
		return trimmed
	}
	base := trimmed[idx+1:]
	if base == "" {
		return trimmed
	}
	return base
}

// stripRoot removes p's root prefix, preserving the remaining bytes.
func stripRoot(p, root string) string {
	if len(p) >= 2 && isAlpha(p[0]) && p[1] == ':' {
		return p[2:]
	}
	if root != "" && len(p) >= len(root) && strings.EqualFold(p[:len(root)], root) {
		return p[len(root):]
	}
	return p
}

func joinRoot(root, rest string) string {
	if rest == "" {
		return root
	}
	if root == "" {
		return rest
	}
	if strings.HasSuffix(root, `\`) {
		return root + rest
	}
	return root + `\` + rest
}

// Clean performs a lexical clean for the path's own OS while
// preserving spaces and case.
func Clean(p string) string {
	if p == "" {
		return ""
	}
	if !IsWindows(p) {
		return pathpkg.Clean(p)
	}
	root, _ := Root(p)
	rest := stripRoot(p, root)
	rest = strings.ReplaceAll(rest, "/", `\`)
	parts := strings.Split(rest, `\`)
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, seg)
		}
	}
	return joinRoot(root, strings.Join(out, `\`))
}

// Equal compares host paths using the host OS semantics: Windows is
// case-insensitive and accepts either separator; Unix is case-sensitive
// and preserves trailing spaces. Trailing separators are ignored except
// on roots.
func Equal(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := Clean(a), Clean(b)
	if IsWindows(a) || IsWindows(b) {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// Breadcrumbs splits a host path into cumulative crumbs. Display names
// keep original segment bytes; paths are safe to pass back to FSDirs.
func Breadcrumbs(p string) (names, paths []string) {
	if p == "" {
		return nil, nil
	}
	root, win := Root(p)
	sep := "/"
	if win {
		sep = `\`
	}
	if root != "" {
		names = append(names, "Root")
		paths = append(paths, root)
	}
	rest := stripRoot(p, root)
	var segs []string
	if win {
		segs = strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	} else {
		segs = strings.Split(rest, "/")
	}
	cur := root
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else if strings.HasSuffix(cur, sep) {
			cur += seg
		} else {
			cur += sep + seg
		}
		names = append(names, seg)
		paths = append(paths, cur)
	}
	return names, paths
}
