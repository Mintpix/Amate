//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"amate/internal/protocol"
)

func repoRootForCwd(ctx context.Context, cwd string) (string, error) {
	out, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", errors.New("not a git repository")
	}
	return root, nil
}

func worktreeSettingsPath(ctx context.Context, repoRoot string) (string, error) {
	out, err := runGit(ctx, repoRoot, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repoRoot, dir)
	}
	return filepath.Join(dir, "amate-worktree.json"), nil
}

// ReadWorktreeSettings loads repository worktree settings; a missing file
// means defaults rather than an error.
func ReadWorktreeSettings(ctx context.Context, repoRoot string) (protocol.WorktreeSettings, error) {
	var st protocol.WorktreeSettings
	p, err := worktreeSettingsPath(ctx, repoRoot)
	if err != nil {
		return st, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("parse worktree settings: %w", err)
	}
	return st, nil
}

// WriteWorktreeSettings persists repository worktree settings inside the
// repository's git common directory (never tracked by git).
func WriteWorktreeSettings(ctx context.Context, repoRoot string, st protocol.WorktreeSettings) error {
	if len(st.Include) > 64 {
		return errors.New("too many include patterns")
	}
	for i, pat := range st.Include {
		pat = strings.TrimSpace(pat)
		if pat == "" || strings.Contains(pat, "..") {
			return fmt.Errorf("invalid include pattern %q", pat)
		}
		st.Include[i] = pat
	}
	if len(st.Setup) > 4096 || len(st.Teardown) > 4096 {
		return errors.New("worktree command is too long")
	}
	if strings.TrimSpace(st.Setup) != "" {
		if _, err := splitCommandLine(st.Setup); err != nil {
			return fmt.Errorf("setup command: %w", err)
		}
	}
	if strings.TrimSpace(st.Teardown) != "" {
		if _, err := splitCommandLine(st.Teardown); err != nil {
			return fmt.Errorf("teardown command: %w", err)
		}
	}
	p, err := worktreeSettingsPath(ctx, repoRoot)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func runWorktreeCommand(ctx context.Context, dir, line string) error {
	if strings.TrimSpace(line) == "" {
		return nil
	}
	args, err := splitCommandLine(line)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return nil
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	configureNoConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 4096 {
			msg = msg[:4096]
		}
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func copyWorktreeIncludes(repoRoot, wt string, patterns []string) error {
	if len(patterns) == 0 {
		return nil
	}
	for _, pat := range patterns {
		matches, err := filepath.Glob(filepath.Join(repoRoot, filepath.FromSlash(pat)))
		if err != nil {
			return err
		}
		for _, src := range matches {
			rel, err := filepath.Rel(repoRoot, src)
			if err != nil || strings.HasPrefix(rel, "..") || rel == WorktreesDir || strings.HasPrefix(rel, WorktreesDir+string(filepath.Separator)) {
				continue
			}
			dst := filepath.Join(wt, rel)
			if err := copyWorktreePath(src, dst); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyWorktreePath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			target := filepath.Join(dst, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			return copyWorktreeFile(p, target)
		})
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return copyWorktreeFile(src, dst)
}

func copyWorktreeFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, 64<<20)); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
