//go:build !android && !ios && !windows

package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	shellPathBeginMarker = "__AMATE_PATH_BEGIN__"
	shellPathEndMarker   = "__AMATE_PATH_END__"
	shellProbeBudget     = 3 * time.Second
	shellPerShellBudget  = 2 * time.Second
	shellOutputLimit     = 64 << 10
)

var desktopBootstrapOnce sync.Once

// BootstrapDesktopPath enriches the desktop process PATH when it was
// launched with a minimal GUI environment (such as macOS launchd).
// Agent shims, git, hook forwarders, and terminal children then inherit
// login-shell and common user tool locations.
func BootstrapDesktopPath(ctx context.Context) {
	desktopBootstrapOnce.Do(func() {
		current := os.Getenv("PATH")
		merged := resolveDesktopPath(ctx, current, probeLoginShellPath)
		if merged != current {
			_ = os.Setenv("PATH", merged)
		}
	})
}

// resolveDesktopPath picks the final process PATH for a desktop start.
// A probed interactive shell PATH wins over a minimal GUI PATH so mise
// or Homebrew directories are not shadowed by /usr/bin. An explicit
// non-minimal PATH keeps its own order and is not probed.
func resolveDesktopPath(ctx context.Context, current string, probe func(context.Context) string) string {
	fallback := strings.Join(fallbackUnixDirs(), string(os.PathListSeparator))
	if desktopPathNeedsShellProbe(current) {
		probed := ""
		if probe != nil {
			probed = probe(ctx)
		}
		if probed != "" {
			return mergeUnixPath(probed, current, fallback)
		}
	}
	return mergeUnixPath(current, fallback)
}

// desktopPathNeedsShellProbe reports whether PATH only contains the
// minimal system directories inherited by GUI-launched apps, including
// the Apple Cryptex/bootstrap entries on modern macOS.
func desktopPathNeedsShellProbe(pathEnv string) bool {
	entries := filepath.SplitList(pathEnv)
	if len(entries) == 0 {
		return true
	}
	for _, dir := range entries {
		if dir == "" || isMinimalGUIPathEntry(dir) {
			continue
		}
		return false
	}
	return true
}

func isMinimalGUIPathEntry(dir string) bool {
	switch dir {
	case "/usr/bin", "/bin", "/usr/sbin", "/sbin", "/Library/Apple/usr/bin":
		return true
	}
	for _, prefix := range []string{
		"/var/run/com.apple.security.cryptexd/",
		"/System/Cryptexes/",
		"/System/Volumes/Preboot/Cryptexes/",
	} {
		if strings.HasPrefix(dir, prefix) {
			return true
		}
	}
	return false
}

// fallbackUnixDirs returns existing, absolute, deduplicated directories
// to consult after the process PATH. Mise shims come first so a tool
// installed with mise is found even when GUI PATH activation is absent.
func fallbackUnixDirs() []string {
	home, _ := os.UserHomeDir()
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		if home != "" {
			dataHome = filepath.Join(home, ".local", "share")
		} else {
			dataHome = ""
		}
	}
	miseData := os.Getenv("MISE_DATA_DIR")
	if !filepath.IsAbs(miseData) {
		if dataHome != "" {
			miseData = filepath.Join(dataHome, "mise")
		} else {
			miseData = ""
		}
	}
	var candidates []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		candidates = append(candidates, dir)
	}
	add(os.Getenv("MISE_SHIMS_DIR"))
	if miseData != "" {
		add(filepath.Join(miseData, "shims"))
	}
	add("/usr/local/share/mise/shims")
	if home != "" {
		add(filepath.Join(home, ".local", "bin"))
		add(filepath.Join(home, "bin"))
		add(filepath.Join(home, ".volta", "bin"))
		add(filepath.Join(home, ".asdf", "shims"))
		add(filepath.Join(home, ".bun", "bin"))
		add(filepath.Join(home, ".cargo", "bin"))
		add(filepath.Join(home, ".nix-profile", "bin"))
	}
	add("/opt/homebrew/bin")
	add("/opt/homebrew/sbin")
	add("/usr/local/bin")
	add("/usr/local/sbin")
	add("/nix/var/nix/profiles/default/bin")

	seen := map[string]bool{}
	var out []string
	for _, dir := range candidates {
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		st, err := os.Stat(clean)
		if err != nil || !st.IsDir() {
			continue
		}
		out = append(out, clean)
	}
	return out
}

// mergeUnixPath preserves existing entries in order, drops relative or
// empty additions, and appends missing absolute entries.
func mergeUnixPath(existing string, additions ...string) string {
	seen := map[string]bool{}
	var out []string
	add := func(entry string, allowRelative bool) {
		if entry == "" {
			return
		}
		key := entry
		if filepath.IsAbs(entry) {
			key = filepath.Clean(entry)
		} else if !allowRelative {
			return
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, entry)
	}
	for _, entry := range filepath.SplitList(existing) {
		add(entry, true)
	}
	for _, raw := range additions {
		for _, entry := range filepath.SplitList(raw) {
			add(entry, false)
		}
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// enrichUnixPath ensures a spawned agent and its children can resolve
// the agent directory and common user tool shims under a minimal GUI
// PATH while preserving the existing entries first.
func enrichUnixPath(pathEnv string, res resolvedExec) string {
	var additions []string
	sep := string(os.PathListSeparator)
	if res.Path != "" && filepath.IsAbs(res.Path) {
		additions = append(additions, filepath.Dir(res.Path))
	}
	if res.CommandPath != "" && filepath.IsAbs(res.CommandPath) {
		dir := filepath.Dir(res.CommandPath)
		if len(additions) == 0 || additions[len(additions)-1] != dir {
			additions = append(additions, dir)
		}
	}
	additions = append(additions, fallbackUnixDirs()...)
	return mergeUnixPath(pathEnv, strings.Join(additions, sep))
}

func isPOSIXLoginShell(shell string) bool {
	switch filepath.Base(shell) {
	case "zsh", "bash", "sh", "dash", "ksh", "ash", "mksh":
		return true
	}
	return false
}

func loginShellCandidates() []string {
	seen := map[string]bool{}
	var out []string
	add := func(shell string) {
		if shell == "" || !filepath.IsAbs(shell) || seen[shell] || !isPOSIXLoginShell(shell) {
			return
		}
		if !isExecutableFile(shell) {
			return
		}
		seen[shell] = true
		out = append(out, shell)
	}
	add(os.Getenv("SHELL"))
	add("/bin/zsh")
	add("/usr/bin/zsh")
	add("/bin/bash")
	add("/bin/sh")
	return out
}

func probeLoginShellPath(parent context.Context) string {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, shellProbeBudget)
	defer cancel()
	for _, shell := range loginShellCandidates() {
		if ctx.Err() != nil {
			break
		}
		if pathEnv := probeShellPath(ctx, shell); pathEnv != "" {
			return pathEnv
		}
	}
	return ""
}

func probeShellPath(parent context.Context, shell string) string {
	if shell == "" || !filepath.IsAbs(shell) {
		return ""
	}
	ctx, cancel := context.WithTimeout(parent, shellPerShellBudget)
	defer cancel()
	script := "printf '\\n" + shellPathBeginMarker + "\\n'; printf '%s\\n' \"$PATH\"; printf '\\n" + shellPathEndMarker + "\\n'"
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", script)
	cmd.Stdin = nil
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 500 * time.Millisecond
	_ = cmd.Run()
	return parseDelimitedShellPath(out.Bytes())
}

// parseDelimitedShellPath extracts a sanitized PATH from shell output
// with startup banners or MOTD noise around the unique markers.
func parseDelimitedShellPath(output []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n")
	inPath := false
	value := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inPath {
			if trimmed == shellPathBeginMarker {
				inPath = true
			}
			continue
		}
		if trimmed == shellPathEndMarker {
			if value == "" {
				return ""
			}
			return mergeUnixPath("", value)
		}
		if trimmed != "" && value == "" {
			value = strings.TrimSuffix(line, "\r")
		}
	}
	return ""
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.limit = shellOutputLimit
	}
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			_, _ = b.buf.Write(p[:room])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }
