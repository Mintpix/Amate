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

func waitFileText(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return string(data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s never appeared", path)
	return ""
}

// ManagerOptions.PiPath must reach the real piAdapter start path, and
// the default `--mode rpc` args must reach the spawned process.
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
	if _, err := mgr.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi,
		Cwd:   dir,
	}); err != nil {
		t.Fatalf("create session with PiPath override: %v", err)
	}
	got := waitFileText(t, argsFile, 5*time.Second)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) < 2 || lines[0] != "--mode" || lines[1] != "rpc" {
		t.Fatalf("child args = %q, want --mode rpc", got)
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
