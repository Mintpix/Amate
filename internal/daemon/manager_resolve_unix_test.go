//go:build !android && !ios && !windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

// waitFileLines waits until path has at least minLines complete
// newline-terminated lines. Shell helpers write their lines in several
// printf calls, so returning on the first non-empty read can observe a
// half-written argument list on fast hosts.
func waitFileLines(t *testing.T, path string, minLines int, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 && data[len(data)-1] == '\n' {
			text := string(data)
			if len(strings.Split(strings.TrimSuffix(text, "\n"), "\n")) >= minLines {
				return text
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s never reached %d lines", path, minLines)
	return ""
}

// ManagerOptions.PiPath must reach the live Pi PTY runtime with the stable session ID.
func TestManagerPiPathOverrideReachesRealAdapter(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "fake-pi.sh")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + strings.ReplaceAll(argsFile, "'", `'\''`) + "'\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{PiPath: script})
	t.Cleanup(func() { mgr.Close(context.Background()) })
	info, err := mgr.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi,
		Cwd:   dir,
	})
	if err != nil {
		t.Fatalf("create session with PiPath override: %v", err)
	}
	got := waitFileLines(t, argsFile, 2, 5*time.Second)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 2 || lines[0] != "--session-id" || lines[1] != info.ID {
		t.Fatalf("child args = %q, want --session-id %s", got, info.ID)
	}
}

// An invalid explicit override must fail explicitly and never fall back
// to a pi found on PATH.
// A mise-style symlink shim found through the Unix fallback dirs must
// resolve in HostInfo, launch through the real pi adapter, and receive
// the enriched PATH needed for a helper that exists only beside the shim.
func TestManagerMiseShimLaunchWithMinimalPATH(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(t.TempDir(), "shim-launch.txt")
	shimDir := filepath.Join(home, ".local", "share", "mise", "shims")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(shimDir, "pi-helper")
	helperBody := "#!/bin/sh\nout=\"$1\"; shift\nprintf '%s\\n' \"$PWD\" > \"$out\"\nprintf '%s\\n' \"$@\" >> \"$out\"\n"
	if err := os.WriteFile(helper, []byte(helperBody), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeMise := filepath.Join(shimDir, "fake-mise")
	miseBody := "#!/bin/sh\npi-helper '" + marker + "' \"$@\"\n"
	if err := os.WriteFile(fakeMise, []byte(miseBody), 0o755); err != nil {
		t.Fatal(err)
	}
	shimPath := filepath.Join(shimDir, "pi")
	if err := os.Symlink(fakeMise, shimPath); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("MISE_SHIMS_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("AMATE_PI_BIN", "")
	t.Setenv("AMATE_AGY_BIN", "")
	t.Setenv("PATH", t.TempDir())
	workDir := t.TempDir()

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{})
	t.Cleanup(func() { mgr.Close(context.Background()) })
	info := mgr.HostInfo()
	if !info.PiFound || info.PiPath != shimPath {
		t.Fatalf("HostInfo pi resolution = %+v, want shim %q", info, shimPath)
	}
	sessionInfo, createErr := mgr.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi,
		Cwd:   workDir,
	})
	if createErr != nil {
		t.Fatalf("create session via mise shim: %v", createErr)
	}
	got := waitFileLines(t, marker, 3, 5*time.Second)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 3 {
		t.Fatalf("shim launch output = %q, want cwd and session ID args", got)
	}
	expectedCwd := workDir
	if resolved, err := filepath.EvalSymlinks(workDir); err == nil {
		expectedCwd = resolved
	}
	if lines[0] != expectedCwd && lines[0] != workDir {
		t.Fatalf("shim cwd = %q, want %q", lines[0], workDir)
	}
	if lines[1] != "--session-id" || lines[2] != sessionInfo.ID {
		t.Fatalf("shim args = %q, want --session-id %s", lines[1:], sessionInfo.ID)
	}
}

// An invalid explicit override must fail explicitly and never fall back
// to a pi found on PATH.
func TestManagerInvalidPiPathDoesNotFallBackToPATH(t *testing.T) {
	binDir := t.TempDir()
	marker := filepath.Join(binDir, "ran.txt")
	fakePi := filepath.Join(binDir, "pi")
	body := "#!/bin/sh\ntouch '" + strings.ReplaceAll(marker, "'", `'\''`) + "'\nexit 0\n"
	if err := os.WriteFile(fakePi, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{PiPath: filepath.Join(t.TempDir(), "missing-pi")})
	t.Cleanup(func() { mgr.Close(context.Background()) })
	_, err = mgr.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi,
		Cwd:   binDir,
	})
	if err == nil {
		t.Fatal("expected missing PiPath override to fail")
	}
	if !strings.Contains(err.Error(), "pi executable unavailable") {
		t.Fatalf("error should explain unavailable override: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("invalid override fell back to PATH pi")
	}
}
