//go:build !android && !ios

// mcp_skill.go wires the `amate mcp` stdio server and the
// `amate skill install|status` commands.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"amate/internal/mcp"
	amateskill "amate/skills/amate"
)

// cmdMCP runs the built-in MCP server over stdin/stdout. Connection
// flags (--url/--token, env fallback) resolve exactly like the other
// subcommands. Protocol frames go to stdout only.
func cmdMCP(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate mcp: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		env.errw.printf("amate mcp: unexpected args %v\n", pos)
		return 2
	}
	srv := mcp.New(fs.conn())
	if err := srv.Serve(context.Background(), env.in, env.out); err != nil {
		env.errw.printf("amate mcp: %v\n", err)
		return 1
	}
	return 0
}

// --- skill ------------------------------------------------------------

// skillTarget resolves where `amate skill` installs: --dir when given,
// else ~/.agents/skills/amate.
func skillTarget(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home: %w", err)
	}
	return filepath.Join(home, ".agents", "skills", "amate"), nil
}

func runSkill(shared, args []string, env cliEnv) int {
	if len(args) == 0 {
		env.errw.println("amate skill: missing subcommand (install|status)")
		return 2
	}
	leaf := func(operand []string) []string {
		return append(append([]string{}, shared...), operand...)
	}
	switch args[0] {
	case "install":
		return cmdSkillInstall(leaf(args[1:]), env)
	case "status":
		return cmdSkillStatus(leaf(args[1:]), env)
	default:
		env.errw.printf("amate skill: unknown subcommand %q\n", args[0])
		return 2
	}
}

// skillFlags parses the single shared --dir flag.
func skillFlags(args []string, env cliEnv, cmdName string) (string, int) {
	fs := newFlagSet()
	var dir string
	fs.String("dir", &dir)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate skill %s: %v\n", cmdName, err)
		return "", 2
	}
	if len(pos) != 0 {
		env.errw.printf("amate skill %s: unexpected args %v\n", cmdName, pos)
		return "", 2
	}
	return dir, -1
}

func cmdSkillInstall(args []string, env cliEnv) int {
	dir, rc := skillFlags(args, env, "install")
	if rc >= 0 {
		return rc
	}
	target, err := skillTarget(dir)
	if err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	path := filepath.Join(target, "SKILL.md")
	if err := os.MkdirAll(target, 0o755); err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	// Refuse to follow a symlink or clobber a non-regular file at
	// the target — install must never truncate an unrelated file.
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			env.errw.printf("amate skill install: %s is a symlink — refusing\n", path)
			return 1
		}
		if !fi.Mode().IsRegular() {
			env.errw.printf("amate skill install: %s is not a regular file\n", path)
			return 1
		}
	} else if !os.IsNotExist(err) {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	// Write a same-directory temp file then rename: atomic replace,
	// never a follow-or-truncate of a racing symlink.
	tmp, err := os.CreateTemp(target, ".SKILL.md.*")
	if err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // cleanup if rename fails
	if _, err := tmp.Write([]byte(amateskill.SKILL)); err != nil {
		_ = tmp.Close()
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	if err := tmp.Close(); err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	env.out.printf("installed %s\n", path)
	return 0
}

func cmdSkillStatus(args []string, env cliEnv) int {
	dir, rc := skillFlags(args, env, "status")
	if rc >= 0 {
		return rc
	}
	target, err := skillTarget(dir)
	if err != nil {
		env.errw.printf("amate skill status: %v\n", err)
		return 1
	}
	path := filepath.Join(target, "SKILL.md")
	data, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		env.out.printf("missing %s\n", path)
		return 0
	case err != nil:
		env.errw.printf("amate skill status: %v\n", err)
		return 1
	case string(data) == amateskill.SKILL:
		env.out.printf("installed %s\n", path)
		return 0
	default:
		env.out.printf("outdated %s\n", path)
		return 0
	}
}
