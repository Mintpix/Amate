// Package skillinstall installs and inspects the bundled Amate agent
// skill. It is shared by the amate CLI and the daemon's host endpoints
// so every installer path enforces the same safety invariants.
package skillinstall

import (
	"fmt"
	"os"
	"path/filepath"

	"amate/internal/protocol"
	amateskill "amate/skills/amate"
)

// TargetDir resolves the skill directory: explicit dir when given,
// otherwise ~/.agents/skills/amate.
func TargetDir(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home: %w", err)
	}
	return filepath.Join(home, ".agents", "skills", "amate"), nil
}

// Status compares the installed SKILL.md with the bundled copy.
func Status(dir string) (protocol.SkillStatus, error) {
	target, err := TargetDir(dir)
	if err != nil {
		return protocol.SkillStatus{}, err
	}
	path := filepath.Join(target, "SKILL.md")
	data, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		return protocol.SkillStatus{Status: "missing", Path: path}, nil
	case err != nil:
		return protocol.SkillStatus{}, fmt.Errorf("read skill: %w", err)
	case string(data) == amateskill.SKILL:
		return protocol.SkillStatus{Status: "installed", Path: path}, nil
	default:
		return protocol.SkillStatus{Status: "outdated", Path: path}, nil
	}
}

// Install writes the bundled skill atomically. A symlink or non-regular
// file at the destination is refused and never followed or truncated.
func Install(dir string) (protocol.SkillStatus, error) {
	target, err := TargetDir(dir)
	if err != nil {
		return protocol.SkillStatus{}, err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return protocol.SkillStatus{}, fmt.Errorf("create skill dir: %w", err)
	}
	path := filepath.Join(target, "SKILL.md")
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return protocol.SkillStatus{}, fmt.Errorf("%s is a symlink — refusing", path)
		}
		if !fi.Mode().IsRegular() {
			return protocol.SkillStatus{}, fmt.Errorf("%s is not a regular file", path)
		}
	} else if !os.IsNotExist(err) {
		return protocol.SkillStatus{}, fmt.Errorf("inspect skill target: %w", err)
	}
	tmp, err := os.CreateTemp(target, ".SKILL.md.*")
	if err != nil {
		return protocol.SkillStatus{}, fmt.Errorf("create temp skill: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write([]byte(amateskill.SKILL)); err != nil {
		_ = tmp.Close()
		return protocol.SkillStatus{}, fmt.Errorf("write skill: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return protocol.SkillStatus{}, fmt.Errorf("close skill: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return protocol.SkillStatus{}, fmt.Errorf("install skill: %w", err)
	}
	return protocol.SkillStatus{Status: "installed", Path: path}, nil
}
