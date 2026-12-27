//go:build !android && !ios

// cli_session.go implements the `session` command group:
// list/spawn/send/wait/read/stop.
package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"amate/internal/client"
	"amate/internal/protocol"
)

// --- session ---------------------------------------------------------

func runSession(shared, args []string, env cliEnv) int {
	if len(args) == 0 {
		env.errw.println("amate session: missing subcommand")
		cliUsage(env.errw)
		return 2
	}
	leaf := func(operand []string) []string {
		return append(append([]string{}, shared...), operand...)
	}
	switch args[0] {
	case "list":
		return cmdSessionList(leaf(args[1:]), env)
	case "spawn":
		return cmdSessionSpawn(leaf(args[1:]), env)
	case "send":
		return cmdSessionSend(leaf(args[1:]), env)
	case "wait":
		return cmdSessionWait(leaf(args[1:]), env)
	case "read":
		return cmdSessionRead(leaf(args[1:]), env)
	case "stop":
		return cmdSessionStop(leaf(args[1:]), env)
	default:
		env.errw.printf("amate session: unknown subcommand %q\n", args[0])
		return 2
	}
}

func cmdSessionList(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session list: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate session list"); rc >= 0 {
		return rc
	}
	c := fs.conn()
	list, err := c.ListSessions(context.Background())
	if err != nil {
		env.errw.printf("amate session list: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, list, func() {
		for _, s := range list {
			branch := ""
			if s.Branch != "" {
				branch = " ⎇ " + s.Branch
			}
			env.out.printf("%s  %-3s  %-9s %s%s\n", s.ID, s.Agent, s.Status, s.Name, branch)
		}
	})
}

func cmdSessionSpawn(args []string, env cliEnv) int {
	fs := newFlagSet()
	var (
		agent, name, cwd, worktree, baseRef, brief, approval, parent, prompt string
		wait                                                                 bool
		timeout                                                              string
	)
	fs.String("agent", &agent)
	fs.String("name", &name)
	fs.String("cwd", &cwd)
	fs.String("worktree", &worktree)
	fs.String("from", &baseRef)
	fs.String("brief", &brief)
	fs.String("approval", &approval)
	fs.String("parent", &parent)
	fs.String("prompt", &prompt)
	fs.Bool("wait", &wait)
	fs.String("timeout", &timeout)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session spawn: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		env.errw.printf("amate session spawn: unexpected args %v\n", pos)
		return 2
	}
	// Validate BEFORE any side effect.
	switch protocol.AgentKind(agent) {
	case protocol.AgentPi, protocol.AgentAgy:
	default:
		env.errw.printf("amate session spawn: --agent must be pi|agy, got %q\n", agent)
		return 2
	}
	// An explicitly provided --approval= is NOT the enum: ""
	// must error, not silently become auto.
	var mode protocol.ApprovalMode
	switch {
	case approval == "auto" || approval == "" && !fs.seen["approval"]:
		mode = protocol.ApprovalAuto
	case approval == "manual":
		mode = protocol.ApprovalManual
	default:
		env.errw.printf("amate session spawn: --approval must be auto|manual, got %q\n", approval)
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		env.errw.printf("amate session spawn: --timeout: %v\n", err)
		return 2
	}
	promptText, err := readText(prompt, env.in)
	if err != nil {
		env.errw.printf("amate session spawn: %v\n", err)
		return 2
	}
	// An explicitly provided but empty prompt is an error BEFORE
	// creating the session — a typo must not leave an orphan.
	if fs.seen["prompt"] && strings.TrimSpace(promptText) == "" {
		env.errw.println("amate session spawn: --prompt is empty")
		return 2
	}
	// AMATE_SESSION_ID inherits the parent ONLY when --parent was
	// not provided — an explicit `--parent=` detaches the child.
	if !fs.seen["parent"] && parent == "" {
		parent = os.Getenv("AMATE_SESSION_ID")
	}

	c := fs.conn()
	ctx := context.Background()
	info, err := c.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent:           protocol.AgentKind(agent),
		Name:            name,
		Cwd:             cwd,
		ApprovalMode:    mode,
		WorktreeBranch:  worktree,
		BaseRef:         baseRef,
		BriefID:         brief,
		ParentSessionID: parent,
	})
	if err != nil {
		env.errw.printf("amate session spawn: %v\n", err)
		return 1
	}
	// Human output prints the id immediately so failures stay
	// traceable; JSON emits ONE combined document at the end.
	if !*fs.json {
		env.out.printf("%s\n", info.ID)
	}
	if promptText != "" {
		if err := c.SendPrompt(ctx, info.ID, promptText, false); err != nil {
			// The created session ID ALWAYS lands on stderr — even
			// in --json mode, so failures stay traceable.
			env.errw.printf("amate session spawn: session %s: prompt: %v\n", info.ID, err)
			return 1
		}
	}
	if wait {
		wres, werr := c.Wait(ctx, info.ID, timeoutMS)
		if werr != nil {
			env.errw.printf("amate session spawn: session %s: wait: %v\n", info.ID, werr)
			return 1
		}
		if e := emit(env, *fs.json,
			map[string]any{"session": info, "wait": wres},
			func() { env.out.printf("%s: %s\n", wres.SessionID, wres.Status) }); e != nil {
			env.errw.printf("amate session spawn: %v\n", e)
			return 1
		}
		if !wres.Settled {
			return 3
		}
		return 0
	}
	if e := emit(env, *fs.json, info, func() {}); e != nil {
		env.errw.printf("amate session spawn: %v\n", e)
		return 1
	}
	return 0
}

func cmdSessionSend(args []string, env cliEnv) int {
	fs := newFlagSet()
	var (
		steer, wait bool
		timeout     string
	)
	fs.Bool("steer", &steer)
	fs.Bool("wait", &wait)
	fs.String("timeout", &timeout)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session send: %v\n", err)
		return 2
	}
	if len(pos) < 1 || len(pos) > 2 {
		env.errw.println("amate session send: want <id> <prompt|->")
		return 2
	}
	id := pos[0]
	if len(pos) != 2 {
		env.errw.println("amate session send: missing prompt")
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		env.errw.printf("amate session send: --timeout: %v\n", err)
		return 2
	}
	text, err := readText(pos[1], env.in)
	if err != nil {
		env.errw.printf("amate session send: %v\n", err)
		return 2
	}
	if strings.TrimSpace(text) == "" {
		env.errw.println("amate session send: empty prompt")
		return 2
	}
	c := fs.conn()
	ctx := context.Background()
	if err := c.SendPrompt(ctx, id, text, steer); err != nil {
		env.errw.printf("amate session send: %v\n", err)
		return 1
	}
	if wait {
		wres, werr := c.Wait(ctx, id, timeoutMS)
		if werr != nil {
			env.errw.printf("amate session send: wait: %v\n", werr)
			return 1
		}
		if e := emit(env, *fs.json,
			map[string]any{"sent": true, "session_id": id, "wait": wres},
			func() { env.out.printf("%s: %s\n", wres.SessionID, wres.Status) }); e != nil {
			env.errw.printf("amate session send: %v\n", e)
			return 1
		}
		if !wres.Settled {
			return 3
		}
		return 0
	}
	return emitOK(env, *fs.json, map[string]any{"sent": true, "session_id": id}, func() {
		env.out.printf("sent %s\n", id)
	})
}

func cmdSessionWait(args []string, env cliEnv) int {
	fs := newFlagSet()
	var timeout string
	fs.String("timeout", &timeout)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session wait: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		env.errw.println("amate session wait: want <id>")
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		env.errw.printf("amate session wait: --timeout: %v\n", err)
		return 2
	}
	c := fs.conn()
	_, rc := waitSettled(context.Background(), c, env, pos[0], timeoutMS, *fs.json)
	return rc
}

func cmdSessionRead(args []string, env cliEnv) int {
	fs := newFlagSet()
	var mode, afterSeqStr string
	fs.String("mode", &mode)
	fs.String("after-seq", &afterSeqStr)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session read: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		env.errw.println("amate session read: want <id>")
		return 2
	}
	if mode == "" {
		mode = "summary"
	}
	afterSeq, err := parseInt64(afterSeqStr, "after-seq")
	if err != nil {
		env.errw.printf("amate session read: %v\n", err)
		return 2
	}
	c := fs.conn()
	ctx := context.Background()
	id := pos[0]
	switch mode {
	case "summary":
		sum, err := c.SummarizeSession(ctx, id, afterSeq)
		if err != nil {
			env.errw.printf("amate session read: %v\n", err)
			return 1
		}
		return emitOK(env, *fs.json, sum, func() {
			env.out.print(client.FormatSummary(sum))
		})
	case "diff":
		d, err := c.Diff(ctx, id)
		if err != nil {
			env.errw.printf("amate session read: %v\n", err)
			return 1
		}
		return emitOK(env, *fs.json, d, func() {
			env.out.printf("%s (branch %s)\n", d.Cwd, d.Branch)
			if !d.IsRepo {
				env.out.println("not a git repository")
				return
			}
			state := "dirty"
			if d.Clean {
				state = "clean"
			}
			env.out.printf("%s — %d files\n", state, len(d.Files))
			for _, f := range d.Files {
				env.out.printf("  %s %s +%d/-%d\n", f.Status, f.Path, f.Added, f.Removed)
				if f.Patch != "" {
					env.out.printf("%s\n", f.Patch)
				}
			}
		})
	case "full":
		res, err := c.Events(ctx, id, afterSeq)
		if err != nil {
			env.errw.printf("amate session read: %v\n", err)
			return 1
		}
		if *fs.json {
			return emitOK(env, true, res, nil)
		}
		for _, ev := range res.Events {
			data, _ := json.Marshal(ev)
			env.out.printf("%s\n", data)
		}
		return 0
	default:
		env.errw.printf("amate session read: --mode must be summary|diff|full, got %q\n", mode)
		return 2
	}
}

func cmdSessionStop(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate session stop: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		env.errw.println("amate session stop: want <id>")
		return 2
	}
	c := fs.conn()
	if err := c.DeleteSession(context.Background(), pos[0]); err != nil {
		env.errw.printf("amate session stop: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, map[string]string{"stopped": pos[0]}, func() {
		env.out.printf("stopped %s\n", pos[0])
	})
}
