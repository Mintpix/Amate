//go:build !android && !ios && !windows

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeUnixExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func clearUnixPathEnv(t *testing.T) {
	t.Helper()
	t.Setenv("MISE_SHIMS_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("AMATE_PI_BIN", "")
	t.Setenv("AMATE_AGY_BIN", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
}

func TestUnixFallbackFindsMiseShimSymlinkUnderMinimalPATH(t *testing.T) {
	clearUnixPathEnv(t)
	home, _ := os.UserHomeDir()
	miseBin := filepath.Join(home, ".local", "bin", "mise")
	writeUnixExecutable(t, miseBin, "#!/bin/sh\nexit 0\n")
	shimDir := filepath.Join(home, ".local", "share", "mise", "shims")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(shimDir, "pi")
	if err := os.Symlink(miseBin, shim); err != nil {
		t.Fatal(err)
	}

	res := resolveAgentExecutable("pi", "")
	if !res.Found || res.CommandPath != shim || res.Path != shim {
		t.Fatalf("mise shim resolution = %+v, want shim path %q", res, shim)
	}
}

func TestUnixFallbackRespectsMiseLocationOverrides(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, tmp string) string
	}{
		{
			name: "MISE_SHIMS_DIR",
			setup: func(t *testing.T, tmp string) string {
				dir := filepath.Join(tmp, "custom-shims")
				t.Setenv("MISE_SHIMS_DIR", dir)
				return dir
			},
		},
		{
			name: "MISE_DATA_DIR",
			setup: func(t *testing.T, tmp string) string {
				root := filepath.Join(tmp, "mise-data")
				t.Setenv("MISE_DATA_DIR", root)
				return filepath.Join(root, "shims")
			},
		},
		{
			name: "XDG_DATA_HOME",
			setup: func(t *testing.T, tmp string) string {
				root := filepath.Join(tmp, "xdg-data")
				t.Setenv("XDG_DATA_HOME", root)
				return filepath.Join(root, "mise", "shims")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearUnixPathEnv(t)
			tmp := t.TempDir()
			dir := tc.setup(t, tmp)
			execPath := filepath.Join(dir, "pi")
			writeUnixExecutable(t, execPath, "#!/bin/sh\nexit 0\n")

			res := resolveAgentExecutable("pi", "")
			if !res.Found || res.CommandPath != execPath {
				t.Fatalf("resolution = %+v, want %q", res, execPath)
			}
		})
	}
}

func TestUnixPathPrecedenceAndInvalidOverrideNoFallback(t *testing.T) {
	clearUnixPathEnv(t)
	pathDir := t.TempDir()
	pathPI := filepath.Join(pathDir, "pi")
	writeUnixExecutable(t, pathPI, "#!/bin/sh\nexit 0\n")
	shimDir := filepath.Join(t.TempDir(), "shims")
	shimPI := filepath.Join(shimDir, "pi")
	writeUnixExecutable(t, shimPI, "#!/bin/sh\nexit 0\n")
	t.Setenv("MISE_SHIMS_DIR", shimDir)
	t.Setenv("PATH", pathDir)

	res := resolveAgentExecutable("pi", "")
	if !res.Found || res.CommandPath != pathPI {
		t.Fatalf("PATH precedence = %+v, want %q", res, pathPI)
	}

	missing := filepath.Join(t.TempDir(), "missing-pi")
	res = resolveAgentExecutable("pi", missing)
	if res.Found || !strings.Contains(res.Warning, "not found") {
		t.Fatalf("invalid explicit override must not fall back: %+v", res)
	}
	t.Setenv("AMATE_PI_BIN", filepath.Join(t.TempDir(), "missing-env-pi"))
	res = resolveAgentExecutable("pi", "")
	if res.Found || !strings.Contains(res.Warning, "not found") {
		t.Fatalf("invalid env override must not fall back: %+v", res)
	}
}

func TestParseDelimitedShellPathIgnoresNoiseAndRelativeEntries(t *testing.T) {
	out := "welcome banner\n" +
		shellPathBeginMarker + "\r\n" +
		"/opt/homebrew/bin:relative-bin::/usr/local/bin:/bin\n" +
		shellPathEndMarker + "\n" +
		"trailing noise\n"
	got := parseDelimitedShellPath([]byte(out))
	want := "/opt/homebrew/bin:/usr/local/bin:/bin"
	if got != want {
		t.Fatalf("parsed PATH = %q, want %q", got, want)
	}
}

func TestParseDelimitedShellPathRequiresClosingMarker(t *testing.T) {
	out := "banner\n" + shellPathBeginMarker + "\n/opt/homebrew/bin:/usr/bin\n"
	if got := parseDelimitedShellPath([]byte(out)); got != "" {
		t.Fatalf("truncated probe output = %q, want empty", got)
	}
}

func TestProbeShellPathReadsDelimitedPATH(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "fake-shell")
	body := "#!/bin/sh\n" +
		"echo MOTD noise\n" +
		"echo " + shellPathBeginMarker + "\n" +
		"echo \"/opt/homebrew/bin:relative:/usr/local/bin\"\n" +
		"echo " + shellPathEndMarker + "\n" +
		"echo AFTER\n"
	writeUnixExecutable(t, fake, body)

	got := probeShellPath(context.Background(), fake)
	want := "/opt/homebrew/bin:/usr/local/bin"
	if got != want {
		t.Fatalf("probed PATH = %q, want %q", got, want)
	}
}

func TestProbeShellPathRespectsTimeout(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "slow-shell")
	writeUnixExecutable(t, fake, "#!/bin/sh\nsleep 5\necho done\n")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if got := probeShellPath(ctx, fake); got != "" {
		t.Fatalf("timed-out shell probe = %q, want empty", got)
	}
}

func TestMergeUnixPathAndMinimalDesktopPathDetection(t *testing.T) {
	got := mergeUnixPath("/usr/bin:/bin", "/opt/homebrew/bin:relative:/usr/bin:/bin")
	want := "/usr/bin:/bin:/opt/homebrew/bin"
	if got != want {
		t.Fatalf("merged PATH = %q, want %q", got, want)
	}
	if !desktopPathNeedsShellProbe("/usr/bin:/bin:/usr/sbin:/sbin") {
		t.Fatal("minimal launchd PATH should trigger shell probe")
	}
	cryptex := "/var/run/com.apple.security.cryptexd/codex.system/bootstrap/usr/bin" +
		":/Library/Apple/usr/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	if !desktopPathNeedsShellProbe(cryptex) {
		t.Fatal("modern macOS Cryptex GUI PATH should trigger shell probe")
	}
	if desktopPathNeedsShellProbe("/usr/local/bin:/usr/bin:/bin") {
		t.Fatal("full PATH should not trigger shell probe")
	}
}

func TestResolveDesktopPathPrecedence(t *testing.T) {
	clearUnixPathEnv(t)
	minimal := "/var/run/com.apple.security.cryptexd/codex.system/" +
		"bootstrap/usr/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	probed := "/custom/mise/bin:/opt/homebrew/bin"
	called := false
	got := resolveDesktopPath(context.Background(), minimal,
		func(context.Context) string {
			called = true
			return probed
		})
	if !called {
		t.Fatal("minimal GUI PATH did not run the shell probe")
	}
	if !strings.HasPrefix(got, probed+":") {
		t.Fatalf("probed PATH = %q, want probe directories first", got)
	}
	if strings.Index(got, probed) > strings.Index(got, "/usr/bin") {
		t.Fatalf("system /usr/bin shadowed probed dirs: %q", got)
	}

	explicit := "/opt/homebrew/bin:/usr/bin:/bin"
	called = false
	got = resolveDesktopPath(context.Background(), explicit,
		func(context.Context) string {
			called = true
			return probed
		})
	if called {
		t.Fatal("non-minimal PATH should skip the shell probe")
	}
	if !strings.HasPrefix(got, explicit) {
		t.Fatalf("explicit PATH order changed: %q", got)
	}
}

func TestNonPOSIXShellDoesNotPoisonLoginPathProbe(t *testing.T) {
	clearUnixPathEnv(t)
	dir := t.TempDir()
	fish := filepath.Join(dir, "fish")
	poison := filepath.Join(dir, "fish-only-bin")
	body := "#!/bin/sh\nprintf '\\n" + shellPathBeginMarker + "\\n'\n" +
		"printf '%s\\n' '" + poison + "'\n" +
		"printf '\\n" + shellPathEndMarker + "\\n'\n"
	writeUnixExecutable(t, fish, body)
	t.Setenv("SHELL", fish)
	for _, candidate := range loginShellCandidates() {
		if candidate == fish || !isPOSIXLoginShell(candidate) {
			t.Fatalf("non-POSIX SHELL entered login candidates: %q", candidate)
		}
	}
	if got := probeLoginShellPath(context.Background()); strings.Contains(got, poison) {
		t.Fatalf("non-POSIX SHELL poisoned probed PATH: %q", got)
	}
}

func TestZshLoginShellProbeFindsMiseActivatePath(t *testing.T) {
	zsh := "/bin/zsh"
	if !isExecutableFile(zsh) {
		found, err := exec.LookPath("zsh")
		if err != nil {
			t.Skip("zsh not available on this host")
		}
		zsh = found
	}
	clearUnixPathEnv(t)
	home, _ := os.UserHomeDir()
	customBin := filepath.Join(home, "custom-mise-bin")
	fakePI := filepath.Join(customBin, "pi")
	writeUnixExecutable(t, fakePI, "#!/bin/sh\nexit 0\n")
	zshrc := "export PATH=\"" + customBin + ":$PATH\"\n"
	// Seed both .zshenv and .zshrc: zsh always sources .zshenv, while
	// interactive startup may include host login profile noise.
	for _, name := range []string{".zshenv", ".zshrc"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(zshrc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	minimal := "/var/run/com.apple.security.cryptexd/codex.system/" +
		"bootstrap/usr/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", zsh)
	t.Setenv("PATH", minimal)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probed := probeLoginShellPath(ctx)
	if !strings.Contains(probed, customBin) {
		t.Fatalf("zsh probe PATH = %q, missing .zshrc dir %q", probed, customBin)
	}
	resolved := resolveDesktopPath(ctx, minimal,
		func(context.Context) string { return probed })
	if !strings.HasPrefix(resolved, customBin+":") {
		t.Fatalf("resolved desktop PATH = %q, want %q first", resolved, customBin)
	}
	res := searchUnixDirs("pi", filepath.SplitList(resolved), nil)
	if !res.Found || res.CommandPath != fakePI {
		t.Fatalf("search over resolved PATH = %+v, want %q", res, fakePI)
	}
}

func TestAgentCommandEnvironmentCarriesEnrichedPATH(t *testing.T) {
	clearUnixPathEnv(t)
	basePATH := t.TempDir()
	t.Setenv("PATH", basePATH)
	shimDir := filepath.Join(t.TempDir(), "mise-shims")
	shimPI := filepath.Join(shimDir, "pi")
	writeUnixExecutable(t, shimPI, "#!/bin/sh\nexit 0\n")
	t.Setenv("MISE_SHIMS_DIR", shimDir)

	res := resolveAgentExecutable("pi", "")
	if !res.Found {
		t.Fatalf("pi shim not found: %+v", res)
	}
	cmd, err := buildAgentCommand(res, []string{"--mode", "rpc"})
	if err != nil {
		t.Fatal(err)
	}
	withAgentEnv(cmd, res, "AMATE_TEST_EXTRA=1")
	pathEnv := ""
	pathCount := 0
	extraFound := false
	for _, entry := range cmd.Env {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			pathEnv = value
			pathCount++
		}
		if entry == "AMATE_TEST_EXTRA=1" {
			extraFound = true
		}
	}
	if pathCount != 1 {
		t.Fatalf("PATH entries in child env = %d, want 1", pathCount)
	}
	if !extraFound {
		t.Fatal("adapter extra env missing from child env")
	}
	if !strings.HasPrefix(pathEnv, basePATH+string(os.PathListSeparator)) {
		t.Fatalf("child PATH = %q, want existing base PATH first", pathEnv)
	}
	if !strings.Contains(pathEnv, shimDir) {
		t.Fatalf("child PATH = %q, want shim dir %q", pathEnv, shimDir)
	}
}
