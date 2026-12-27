//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"amate/internal/protocol"
)

func TestDefaultWorkingDirUsesHomeNotCwd(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skipf("home directory unavailable: %v", err)
	}
	want := filepath.Clean(home)
	other := t.TempDir()
	t.Chdir(other)
	got, err := defaultWorkingDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("defaultWorkingDir = %q, want home %q (not cwd %q)", got, want, other)
	}
	if filepath.Clean(got) == filepath.Clean(other) {
		t.Fatalf("defaultWorkingDir fell back to process cwd %q", other)
	}
}

func TestCreateSessionEmptyCwdUsesHomeNotCwd(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skipf("home directory unavailable: %v", err)
	}
	other := t.TempDir()
	t.Chdir(other)
	m, _ := newStubManager(t)
	info, err := m.CreateSession(t.Context(), protocol.CreateSessionRequest{Agent: protocol.AgentPi})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(info.Cwd) != filepath.Clean(home) {
		t.Fatalf("session cwd = %q, want home %q", info.Cwd, home)
	}
}

func TestTerminalEmptyCwdUsesHomeNotCwd(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skipf("home directory unavailable: %v", err)
	}
	other := t.TempDir()
	t.Chdir(other)
	h := NewTerminalHub()
	t.Cleanup(func() { h.CloseAll(t.Context()) })
	info, err := h.Create(t.Context(), protocol.CreateTerminalRequest{Cols: 80, Rows: 24}, "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(info.Cwd) != filepath.Clean(home) {
		t.Fatalf("terminal cwd = %q, want home %q", info.Cwd, home)
	}
}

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
