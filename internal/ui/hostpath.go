// UI-facing host-path and host-identity helpers. Path lexing lives in
// internal/hostpath so config and UI share one comparison identity.
package ui

import (
	"net/url"
	"strings"

	"amate/internal/hostpath"
)

// hostPathBase returns the final path component without trimming
// valid trailing spaces; roots return themselves.
func hostPathBase(p string) string { return hostpath.Base(p) }

// workspacePathEqual compares host paths using the host OS semantics:
// case-insensitive for Windows, case-sensitive for Unix.
func workspacePathEqual(a, b string) bool { return hostpath.Equal(a, b) }

// hostPathBreadcrumbs splits a host path into cumulative crumbs.
func hostPathBreadcrumbs(p string) (names, paths []string) {
	return hostpath.Breadcrumbs(p)
}

// hostPathWorktreeRepo returns the repository root owning a managed
// worktree path using the host path syntax, so a client on one OS can
// handle a daemon path from another OS.
func hostPathWorktreeRepo(worktreePath string) string {
	_, paths := hostPathBreadcrumbs(worktreePath)
	if len(paths) < 3 || hostPathBase(paths[len(paths)-2]) != ".amate-worktrees" {
		return ""
	}
	return paths[len(paths)-3]
}

// hostPathSeparator returns the display/join separator for the host
// path syntax (backslash on Windows, slash elsewhere).
func hostPathSeparator(p string) string {
	if hostpath.IsWindows(p) {
		return `\`
	}
	return "/"
}

// endpointIdentity canonicalizes a daemon endpoint into a stable,
// credential-free host identity. Userinfo, query and fragment are
// dropped; scheme, host:port and any base path are lowercased/trimmed.
func endpointIdentity(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	p, err := url.Parse(u)
	if err != nil || p.Hostname() == "" {
		if h := connHost(raw); h != "daemon" {
			return "endpoint://" + h
		}
		return ""
	}
	scheme := strings.ToLower(p.Scheme)
	host := strings.ToLower(p.Host)
	path := strings.TrimRight(p.Path, "/")
	return "endpoint:" + scheme + "://" + host + path
}

// hostKeyForReq computes the workspace-isolation identity for a dial
// request: the built-in Local host is always "local" (even when its
// random port changes across restarts), otherwise the canonical
// endpoint URL. Host IDs are deliberately not used — config can reuse
// an ID or edit a host's URL, and workspaces must not follow that ID.
func (a *App) hostKeyForReq(req connectReq) string {
	if req.intent == intentLocal || (a.localURL != "" && req.url == a.localURL) {
		return "local"
	}
	return endpointIdentity(req.url)
}

// currentHostKey returns the reactive host identity currently active.
// It never falls back to Local without a Local request/connection.
func (a *App) currentHostKey() string {
	if a.hostKey != nil {
		return a.hostKey.Peek()
	}
	return a.hostKeyForReq(a.lastReq)
}

// workspaceHostKey normalizes legacy records created before Host was
// persisted to the Local host key.
func workspaceHostKey(host string) string {
	if host == "" {
		return "local"
	}
	return host
}
