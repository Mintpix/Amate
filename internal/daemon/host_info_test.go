//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

func hostTestServer(t *testing.T, token, piPath, agyPath string) *httptest.Server {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		DaemonURL: "http://daemon.test",
		PiPath:    piPath,
		AgyPath:   agyPath,
	})
	srv := NewServer(mgr, token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		mgr.Close(context.Background())
	})
	return ts
}

func getWithToken(t *testing.T, rawURL, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func assertBearerOnlyAuth(t *testing.T, rawURL, token string) {
	t.Helper()
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	for _, u := range []string{rawURL, rawURL + sep + "token=" + url.QueryEscape(token)} {
		resp := getWithToken(t, u, "")
		status := resp.StatusCode
		resp.Body.Close()
		if status != http.StatusUnauthorized {
			t.Fatalf("auth for %s: got %d want 401", u, status)
		}
	}
}

func canonicalHostHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func decodeHostInfo(t *testing.T, resp *http.Response) protocol.HostInfo {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host info status %d", resp.StatusCode)
	}
	var info protocol.HostInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	return info
}

func TestHostInfoEndpoint(t *testing.T) {
	binDir := t.TempDir()
	piExe := filepath.Join(binDir, "pi.exe")
	agyExe := filepath.Join(binDir, "agy.exe")
	for _, p := range []string{piExe, agyExe} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ts := hostTestServer(t, "tok", piExe, agyExe)
	assertBearerOnlyAuth(t, ts.URL+"/api/v1/host/info", "tok")

	info := decodeHostInfo(t, getWithToken(t, ts.URL+"/api/v1/host/info", "tok"))
	if info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Fatalf("os/arch: %+v", info)
	}
	for i, addr := range info.Addresses {
		ip := net.ParseIP(addr)
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			t.Fatalf("bad address candidate %q in %v", addr, info.Addresses)
		}
		if i > 0 && info.Addresses[i-1] >= addr {
			t.Fatalf("addresses not strictly sorted/deduped: %v", info.Addresses)
		}
	}
	if info.HomeDir == "" || info.DefaultRoot != info.HomeDir {
		t.Fatalf("home/default root: %+v", info)
	}
	if !info.PiFound || info.PiPath != piExe || info.PiIsShim {
		t.Fatalf("pi resolution: %+v", info)
	}
	if !info.AgyFound || info.AgyPath != agyExe || info.AgyIsShim {
		t.Fatalf("agy resolution: %+v", info)
	}
}

func TestHostInfoMissingOverrideWarns(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-pi")
	ts := hostTestServer(t, "", missing, missing)
	info := decodeHostInfo(t, getWithToken(t, ts.URL+"/api/v1/host/info", ""))
	if info.PiFound || info.AgyFound {
		t.Fatalf("missing overrides should not be found: %+v", info)
	}
	wantWarnings := 2
	if conPTYHostWarning() != "" {
		wantWarnings++
	}
	if len(info.Warnings) != wantWarnings {
		t.Fatalf("expected pi/agy warnings plus optional ConPTY warning: %+v", info.Warnings)
	}
	joined := strings.Join(info.Warnings, "\n")
	if !strings.Contains(joined, "pi") || !strings.Contains(joined, "agy") {
		t.Fatalf("warnings: %v", info.Warnings)
	}
	if w := conPTYHostWarning(); w != "" && !strings.Contains(joined, w) {
		t.Fatalf("HostInfo missing ConPTY warning %q: %v", w, info.Warnings)
	}
}

// The ConPTY capability warning is present only when this Windows
// version lacks the ConPTY entry points; supported hosts stay clean.
func TestHostInfoConPTYWarningMatchesCapability(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-pi")
	ts := hostTestServer(t, "", missing, missing)
	info := decodeHostInfo(t, getWithToken(t, ts.URL+"/api/v1/host/info", ""))
	joined := strings.Join(info.Warnings, "\n")
	w := conPTYHostWarning()
	if w == "" && strings.Contains(joined, "ConPTY unavailable on this Windows version") {
		t.Fatalf("unexpected ConPTY warning on supported host: %v", info.Warnings)
	}
	if w != "" && !strings.Contains(joined, w) {
		t.Fatalf("missing ConPTY warning %q: %v", w, info.Warnings)
	}
}

func decodeFSDirs(t *testing.T, resp *http.Response) protocol.FSDirsResponse {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fs dirs status %d", resp.StatusCode)
	}
	var res protocol.FSDirsResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	return res
}

func fsEntryNames(entries []protocol.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

func fsHasEntry(entries []protocol.DirEntry, name string) bool {
	for _, e := range entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

func makeFSDirsHome(t *testing.T) string {
	t.Helper()
	home := canonicalHostHome(t)
	for _, d := range []string{"alpha", "repo", ".git", "internal spaced dir", filepath.Join("internal spaced dir", "inner")} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, "repo", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestFSDirsEndpoint(t *testing.T) {
	home := makeFSDirsHome(t)
	ts := hostTestServer(t, "tok", "", "")
	assertBearerOnlyAuth(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(home), "tok")

	res := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(home), "tok"))
	if res.Path != home || res.Parent != filepath.Dir(home) {
		t.Fatalf("path/parent: %+v", res)
	}
	names := fsEntryNames(res.Entries)
	wantNames := []string{"alpha", "internal spaced dir", "repo"}
	if strings.Join(names, "|") != strings.Join(wantNames, "|") {
		t.Fatalf("entries (dirs only, .git/special skipped): %v want %v", names, wantNames)
	}
	for _, e := range res.Entries {
		if e.Name == "repo" && !e.IsGit {
			t.Fatalf("repo should be git: %+v", res.Entries)
		}
	}
	if len(res.Roots) == 0 || res.Roots[0].Name != "Home" || res.Roots[0].Path != home {
		t.Fatalf("roots: %+v", res.Roots)
	}

	// Internal spaces are preserved, not trimmed or rewritten.
	spaced := filepath.Join(home, "internal spaced dir")
	res = decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(spaced), "tok"))
	if res.Path != spaced {
		t.Fatalf("spaced path = %q want %q", res.Path, spaced)
	}
	if got := fsEntryNames(res.Entries); len(got) != 1 || got[0] != "inner" {
		t.Fatalf("spaced entries: %v", got)
	}

	// Empty path falls back to home.
	fallback := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs", "tok"))
	if fallback.Path != home {
		t.Fatalf("empty path fallback = %q, want %q", fallback.Path, home)
	}
}

func TestFSDirsRootNavigation(t *testing.T) {
	home := canonicalHostHome(t)
	ts := hostTestServer(t, "tok", "", "")
	if runtime.GOOS == "windows" {
		root := filepath.VolumeName(home) + `\`
		res := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(root), "tok"))
		if res.Path != root || res.Parent != "" {
			t.Fatalf("windows root: %+v", res)
		}
		return
	}
	res := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path=%2F", "tok"))
	if res.Path != "/" || res.Parent != "" {
		t.Fatalf("unix root: %+v", res)
	}
}

func TestFSDirsRejectsUnsafePaths(t *testing.T) {
	home := makeFSDirsHome(t)
	ts := hostTestServer(t, "tok", "", "")
	badPaths := []string{
		"relative/path",
		filepath.Join(home, "file.txt"),
		filepath.Join(home, "missing"),
		home + "/alpha/../alpha",
		filepath.Join(home, ".git"),
		filepath.Join(home, "repo", ".git"),
		home + "\x00x",
		"//server/share",
		`\\server\share`,
		`\\.\pipe\foo`,
		`\\?\C:\Windows`,
	}
	for _, bad := range badPaths {
		resp := getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(bad), "tok")
		status := resp.StatusCode
		resp.Body.Close()
		if status != http.StatusBadRequest {
			t.Fatalf("bad path %q: got %d want 400", bad, status)
		}
	}
}

func TestFSDirsSymlinkAliasAndListing(t *testing.T) {
	home := canonicalHostHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	aliasGit := filepath.Join(home, "git-alias")
	if err := os.Symlink(filepath.Join(home, ".git"), aliasGit); err != nil {
		t.Logf("symlink unsupported: %v", err)
		return
	}
	aliasAlpha := filepath.Join(home, "alpha-alias")
	if err := os.Symlink(filepath.Join(home, "alpha"), aliasAlpha); err != nil {
		t.Fatal(err)
	}
	ts := hostTestServer(t, "tok", "", "")

	// A symlink alias resolving to a protected directory is refused.
	resp := getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(aliasGit), "tok")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("protected symlink alias: got %d want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// Listing must not follow symlink entries.
	res := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(home), "tok"))
	if fsHasEntry(res.Entries, "git-alias") || fsHasEntry(res.Entries, "alpha-alias") {
		t.Fatalf("symlink entries leaked into listing: %v", fsEntryNames(res.Entries))
	}

	// Direct browsing through a normal symlink resolves to its real target.
	res = decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(aliasAlpha), "tok"))
	if res.Path != filepath.Join(home, "alpha") {
		t.Fatalf("normal symlink resolved path = %q", res.Path)
	}
}

func TestFSDirsSpecialFileDoesNotBlock(t *testing.T) {
	home := canonicalHostHome(t)
	fifo := filepath.Join(home, "pipe.fifo")
	makeFifo(t, fifo)
	done := make(chan error, 1)
	go func() {
		if _, err := listHostSubdirs(fifo); err == nil {
			done <- os.ErrInvalid
			return
		}
		ents, err := listHostSubdirs(home)
		if err != nil {
			done <- err
			return
		}
		for _, e := range ents {
			if e.Name == "pipe.fifo" {
				done <- os.ErrInvalid
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("special file handling: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("listHostSubdirs blocked on special file")
	}
}
