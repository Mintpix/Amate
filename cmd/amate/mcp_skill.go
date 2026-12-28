//go:build !android && !ios

// mcp_skill.go wires the `amate mcp` stdio server and the
// `amate skill install|status` commands.
package main

import (
	"context"

	"amate/internal/mcp"
	"amate/internal/skillinstall"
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
	st, err := skillinstall.Install(dir)
	if err != nil {
		env.errw.printf("amate skill install: %v\n", err)
		return 1
	}
	env.out.printf("installed %s\n", st.Path)
	return 0
}

func cmdSkillStatus(args []string, env cliEnv) int {
	dir, rc := skillFlags(args, env, "status")
	if rc >= 0 {
		return rc
	}
	st, err := skillinstall.Status(dir)
	if err != nil {
		env.errw.printf("amate skill status: %v\n", err)
		return 1
	}
	env.out.printf("%s %s\n", st.Status, st.Path)
	return 0
}
