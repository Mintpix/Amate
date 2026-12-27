//go:build !android && !ios

package daemon

import "testing"

func TestWindowsProtectedComponentAliases(t *testing.T) {
	for _, name := range []string{".git", ".GIT", ".git.", ".git ", ".Git.. ", WorktreesDir, WorktreesDir + ". "} {
		if !windowsProtectedComponent(name) {
			t.Fatalf("%q should be a protected Windows alias", name)
		}
	}
	for _, name := range []string{"git", ".github", ".gitignore", "worktree", "alpha"} {
		if windowsProtectedComponent(name) {
			t.Fatalf("%q should not be protected", name)
		}
	}
}
