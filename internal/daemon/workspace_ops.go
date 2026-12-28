//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"amate/internal/protocol"
)

// validateNewDirName rejects path separators, traversal and protected
// workspace-internal names for a single newly created directory.
func validateNewDirName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name is required")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) ||
		strings.ContainsRune(name, 0) {
		return errors.New("name must be one directory component")
	}
	if validateHostComponent(name) != nil {
		return errors.New("name is not allowed")
	}
	return nil
}

// resolveHostChild validates parent as an existing host directory and
// joins one safe child component without requiring it to exist.
func resolveHostChild(parent, name string) (string, error) {
	if err := validateNewDirName(name); err != nil {
		return "", err
	}
	absParent, err := resolveFSDirPath(parent)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(absParent, strings.TrimSpace(name))
	if filepath.Dir(dest) != absParent {
		return "", errors.New("destination escapes parent")
	}
	return dest, nil
}

// MkdirHost creates one directory inside parent. Existing paths fail so
// a user never silently reuses another project's folder.
func MkdirHost(parent, name string) (string, error) {
	dest, err := resolveHostChild(parent, name)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		return "", fmt.Errorf("directory %q already exists", name)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}
	if err := os.Mkdir(dest, 0o755); err != nil {
		return "", err
	}
	return dest, nil
}

// CloneDirectoryName derives a safe directory name from a clone URL.
func CloneDirectoryName(rawURL string) (string, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", errors.New("repository URL is required")
	}
	if strings.HasPrefix(u, "-") {
		return "", errors.New("invalid repository URL")
	}
	if strings.ContainsAny(u, "\r\n\t ") {
		return "", errors.New("invalid repository URL")
	}
	name := u
	if strings.Contains(u, "://") {
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			return "", errors.New("invalid repository URL")
		}
		name = strings.TrimRight(parsed.Path, "/")
	} else if idx := strings.LastIndexAny(u, ":/"); idx >= 0 {
		name = u[idx+1:]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(name, ".git")
	name = strings.TrimSpace(name)
	if err := validateNewDirName(name); err != nil {
		return "", errors.New("repository URL has no usable directory name")
	}
	return name, nil
}

// CloneRepository clones rawURL into parent/name and returns the new
// repository path. Output is bounded and returned in errors for useful
// diagnostics without exposing unbounded logs.
func CloneRepository(ctx context.Context, rawURL, parent, name string) (protocol.GitCloneResponse, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return protocol.GitCloneResponse{}, errors.New("repository URL is required")
	}
	if strings.HasPrefix(rawURL, "-") || strings.ContainsAny(rawURL, "\r\n\t") {
		return protocol.GitCloneResponse{}, errors.New("invalid repository URL")
	}
	if name == "" {
		derived, err := CloneDirectoryName(rawURL)
		if err != nil {
			return protocol.GitCloneResponse{}, err
		}
		name = derived
	}
	dest, err := resolveHostChild(parent, name)
	if err != nil {
		return protocol.GitCloneResponse{}, err
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		return protocol.GitCloneResponse{}, fmt.Errorf("directory %q already exists", name)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return protocol.GitCloneResponse{}, statErr
	}
	cmd := exec.CommandContext(ctx, "git", "clone", "--", rawURL, dest)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	configureNoConsole(cmd)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		// The destination did not exist before this call; remove only
		// the incomplete clone this invocation created.
		_ = os.RemoveAll(dest)
		msg := strings.TrimSpace(string(out))
		if len(msg) > 4000 {
			msg = msg[:4000] + "…"
		}
		if msg != "" {
			return protocol.GitCloneResponse{}, fmt.Errorf("git clone failed: %w: %s", runErr, msg)
		}
		return protocol.GitCloneResponse{}, fmt.Errorf("git clone failed: %w", runErr)
	}
	return protocol.GitCloneResponse{Path: dest, Name: name}, nil
}

// openPreset is one built-in host launch command.
type openPreset struct {
	id      string
	name    string
	command string
	args    []string
}

func hostOpenPresets() []openPreset {
	return []openPreset{
		{id: "zed", name: "Zed", command: "zed"},
		{id: "vscode", name: "VS Code", command: "code"},
		{id: "cursor", name: "Cursor", command: "cursor"},
		{id: "intellij", name: "IntelliJ IDEA", command: "idea"},
	}
}

// DetectOpenTargets lists built-in editors present on PATH plus the
// platform file manager, which is always available.
func DetectOpenTargets() []protocol.OpenTarget {
	targets := make([]protocol.OpenTarget, 0, 5)
	for _, p := range hostOpenPresets() {
		if _, err := exec.LookPath(p.command); err == nil {
			targets = append(targets, protocol.OpenTarget{ID: p.id, Name: p.name})
		}
	}
	targets = append(targets, protocol.OpenTarget{ID: "files", Name: "File manager"})
	return targets
}

// splitCommandLine parses a simple command line with single or double
// quotes. It never invokes a shell.
func splitCommandLine(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			args = append(args, cur.String())
			cur.Reset()
			started = false
		}
	}
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			started = true
		case r == '\'' || r == '"':
			quote = r
			started = true
		case unicode.IsSpace(r):
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in command")
	}
	flush()
	if len(args) == 0 {
		return nil, errors.New("command is empty")
	}
	return args, nil
}

// commandLineArgs expands {path} in a command line and appends path when
// the command has no placeholder.
func commandLineArgs(line, targetPath string) ([]string, error) {
	args, err := splitCommandLine(line)
	if err != nil {
		return nil, err
	}
	replaced := false
	for i, arg := range args {
		if strings.Contains(arg, "{path}") {
			args[i] = strings.ReplaceAll(arg, "{path}", targetPath)
			replaced = true
		}
	}
	if !replaced {
		args = append(args, targetPath)
	}
	return args, nil
}

func systemFileManagerArgs(p string, reveal bool) (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		if reveal {
			return "open", []string{"-R", p}
		}
		return "open", []string{p}
	case "windows":
		if reveal {
			return "explorer", []string{"/select," + p}
		}
		return "explorer", []string{p}
	default:
		target := p
		if reveal {
			target = filepath.Dir(p)
		}
		return "xdg-open", []string{target}
	}
}

// OpenHostPath launches a host editor or the file manager for an
// existing workspace path. Built-in TargetID uses fixed argv; Command is
// a user-configured command line parsed without a shell.
func OpenHostPath(ctx context.Context, req protocol.OpenPathRequest) error {
	p := strings.TrimSpace(req.Path)
	if p == "" || strings.ContainsRune(p, 0) {
		return errors.New("path is required")
	}
	if !filepath.IsAbs(p) {
		return errors.New("path must be absolute")
	}
	p = filepath.Clean(p)
	if _, err := os.Lstat(p); err != nil {
		return err
	}
	var cmdName string
	var args []string
	switch {
	case strings.TrimSpace(req.Command) != "":
		parsed, err := commandLineArgs(req.Command, p)
		if err != nil {
			return err
		}
		cmdName, args = parsed[0], parsed[1:]
	case req.TargetID == "" || req.TargetID == "files":
		cmdName, args = systemFileManagerArgs(p, req.Reveal)
	default:
		found := false
		for _, preset := range hostOpenPresets() {
			if preset.id == req.TargetID {
				cmdName = preset.command
				args = append(append([]string(nil), preset.args...), p)
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown open target %q", req.TargetID)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(cmdName, args...)
	configureNoConsole(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open failed: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
