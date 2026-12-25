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
		fmt.Fprintf(env.errw, "amate mcp: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(env.errw, "amate mcp: unexpected args %v\n", pos)
		return 2
	}
	srv := mcp.New(fs.conn())
	if err := srv.Serve(context.Background(), env.in, env.out); err != nil {
		fmt.Fprintf(env.errw, "amate mcp: %v\n", err)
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
		fmt.Fprintln(env.errw, "amate skill: missing subcommand (install|status)")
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
		fmt.Fprintf(env.errw, "amate skill: unknown subcommand %q\n", args[0])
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
		fmt.Fprintf(env.errw, "amate skill %s: %v\n", cmdName, err)
		return "", 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(env.errw, "amate skill %s: unexpected args %v\n", cmdName, pos)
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
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	path := filepath.Join(target, "SKILL.md")
	if err := os.MkdirAll(target, 0o755); err != nil {
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	// Refuse to follow a symlink or clobber a non-regular file at
	// the target — install must never truncate an unrelated file.
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			fmt.Fprintf(env.errw, "amate skill install: %s is a symlink — refusing\n", path)
			return 1
		}
		if !fi.Mode().IsRegular() {
			fmt.Fprintf(env.errw, "amate skill install: %s is not a regular file\n", path)
			return 1
		}
	} else if !os.IsNotExist(err) {
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	// Write a same-directory temp file then rename: atomic replace,
	// never a follow-or-truncate of a racing symlink.
	tmp, err := os.CreateTemp(target, ".SKILL.md.*")
	if err != nil {
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write([]byte(amateskill.SKILL)); err != nil {
		tmp.Close()
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	if err := tmp.Close(); err != nil {
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		fmt.Fprintf(env.errw, "amate skill install: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.out, "installed %s\n", path)
	return 0
}

func cmdSkillStatus(args []string, env cliEnv) int {
	dir, rc := skillFlags(args, env, "status")
	if rc >= 0 {
		return rc
	}
	target, err := skillTarget(dir)
	if err != nil {
		fmt.Fprintf(env.errw, "amate skill status: %v\n", err)
		return 1
	}
	path := filepath.Join(target, "SKILL.md")
	data, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		fmt.Fprintf(env.out, "missing %s\n", path)
		return 0
	case err != nil:
		fmt.Fprintf(env.errw, "amate skill status: %v\n", err)
		return 1
	case string(data) == amateskill.SKILL:
		fmt.Fprintf(env.out, "installed %s\n", path)
		return 0
	default:
		fmt.Fprintf(env.out, "outdated %s\n", path)
		return 0
	}
}
