//go:build windows

package daemon

import (
	"path/filepath"
	"strings"
	"testing"
)

// Configured Windows overrides must be absolute local drive paths;
// relative/bare values are rejected without resolving against cwd.
func TestResolveExplicitExecutableRejectsRelative(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "tools", "pi.exe"), []byte("exe"), 0o755)
	t.Chdir(dir)
	for _, override := range []string{
		"pi",
		`tools\pi.exe`,
		`.\tools\pi.exe`,
		`C:relative\pi.exe`,
		`\\server\share\pi.exe`,
	} {
		res := resolveExplicitExecutable("pi", override)
		if res.Found || res.CommandPath != "" {
			t.Fatalf("override %q resolved: %+v", override, res)
		}
		if !strings.Contains(res.Warning, "absolute local drive path") {
			t.Fatalf("override %q warning = %q", override, res.Warning)
		}
	}
	abs := filepath.Join(dir, "tools", "pi.exe")
	res := resolveExplicitExecutable("pi", abs)
	if !res.Found || res.CommandPath != abs {
		t.Fatalf("absolute override %q did not resolve: %+v", abs, res)
	}
}
