//go:build !android && !ios

// cli_brief.go implements the `brief`, `needs-you`, and `approve`
// command groups.
package main

import (
	"context"
	"io"
	"os"
	"strings"

	"amate/internal/protocol"
)

// --- brief -------------------------------------------------------------

func runBrief(shared, args []string, env cliEnv) int {
	if len(args) == 0 {
		env.errw.println("amate brief: missing subcommand")
		return 2
	}
	leaf := func(operand []string) []string {
		return append(append([]string{}, shared...), operand...)
	}
	switch args[0] {
	case "save":
		return cmdBriefSave(leaf(args[1:]), env)
	case "get":
		return cmdBriefGet(leaf(args[1:]), env)
	case "list":
		return cmdBriefList(leaf(args[1:]), env)
	default:
		env.errw.printf("amate brief: unknown subcommand %q\n", args[0])
		return 2
	}
}

func cmdBriefSave(args []string, env cliEnv) int {
	fs := newFlagSet()
	var (
		id, title, goal, plan, planFile string
		criteria                        []string
	)
	fs.String("id", &id)
	fs.String("title", &title)
	fs.String("goal", &goal)
	fs.String("plan", &plan)
	fs.String("plan-file", &planFile)
	fs.Repeat("criteria", &criteria)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate brief save: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		env.errw.printf("amate brief save: unexpected args %v\n", pos)
		return 2
	}
	if title == "" {
		env.errw.println("amate brief save: --title is required")
		return 2
	}
	if plan != "" && planFile != "" {
		env.errw.println("amate brief save: --plan and --plan-file are mutually exclusive")
		return 2
	}
	planText := plan
	if planFile != "" {
		var data []byte
		var err error
		if planFile == "-" {
			data, err = io.ReadAll(env.in)
		} else {
			data, err = os.ReadFile(planFile)
		}
		if err != nil {
			env.errw.printf("amate brief save: --plan-file: %v\n", err)
			return 2
		}
		planText = string(data)
	}
	b, err := fs.conn().SaveBrief(context.Background(), protocol.SaveBriefRequest{
		ID:                 id,
		Title:              title,
		Goal:               goal,
		PlanMarkdown:       planText,
		AcceptanceCriteria: criteria,
	})
	if err != nil {
		env.errw.printf("amate brief save: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, b, func() {
		env.out.printf("%s %s\n", b.ID, b.Title)
	})
}

func cmdBriefGet(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate brief get: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		env.errw.println("amate brief get: want <id>")
		return 2
	}
	b, err := fs.conn().GetBrief(context.Background(), pos[0])
	if err != nil {
		env.errw.printf("amate brief get: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, b, func() {
		env.out.printf("%s %s\n", b.ID, b.Title)
		if b.Goal != "" {
			env.out.printf("goal: %s\n", b.Goal)
		}
		if b.PlanMarkdown != "" {
			env.out.printf("%s\n", b.PlanMarkdown)
		}
		for i, crit := range b.AcceptanceCriteria {
			env.out.printf("%d. %s\n", i+1, crit)
		}
	})
}

func cmdBriefList(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate brief list: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate brief list"); rc >= 0 {
		return rc
	}
	list, err := fs.conn().ListBriefs(context.Background())
	if err != nil {
		env.errw.printf("amate brief list: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, list, func() {
		for _, b := range list {
			env.out.printf("%s  %s\n", b.ID, b.Title)
		}
	})
}

// --- needs-you / approve ------------------------------------------------

func cmdNeedsYou(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate needs-you: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate needs-you"); rc >= 0 {
		return rc
	}
	items, err := fs.conn().NeedsYou(context.Background())
	if err != nil {
		env.errw.printf("amate needs-you: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, items, func() {
		for _, it := range items {
			env.out.printf("%s  %-9s %s — %s\n", it.SessionID, it.Status, it.SessionName, it.Reason)
			// The request id is what `amate approve` needs.
			if it.Approval != nil {
				env.out.printf("  approve %s (%s)\n", it.Approval.ID, it.Approval.Title)
			}
		}
	})
}

func cmdApprove(args []string, env cliEnv) int {
	fs := newFlagSet()
	var (
		allow, deny, cancel bool
		value, reason       string
	)
	fs.Bool("allow", &allow)
	fs.Bool("deny", &deny)
	fs.Bool("cancel", &cancel)
	fs.String("value", &value)
	fs.String("reason", &reason)
	pos, err := fs.Parse(args)
	if err != nil {
		env.errw.printf("amate approve: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		env.errw.println("amate approve: want <request_id>")
		return 2
	}
	if (allow && deny) || (allow && cancel) || (deny && cancel) {
		env.errw.println("amate approve: --allow/--deny/--cancel are mutually exclusive")
		return 2
	}
	// --value is the SELECT/input answer and only combines with the
	// allow path — a deny/cancel carrying --value (even explicitly
	// empty) is contradictory.
	if (deny || cancel) && fs.seen["value"] {
		env.errw.println("amate approve: --value only applies to --allow")
		return 2
	}
	// No accidental approvals: a decision flag or a non-blank
	// --value is required — bare `amate approve <id>` or a blank
	// --value is a usage error.
	if !allow && !deny && !cancel && strings.TrimSpace(value) == "" {
		env.errw.println("amate approve: pass --allow, --deny, --cancel, or --value")
		return 2
	}
	req := protocol.ResolveApprovalRequest{Value: value, Reason: reason}
	switch {
	case deny:
		req.Allow = false
	case cancel:
		req.Cancelled = true
	default: // --allow or --value
		req.Allow = true
	}
	if err := fs.conn().ResolveApproval(context.Background(), pos[0], req); err != nil {
		env.errw.printf("amate approve: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, map[string]string{"resolved": pos[0]}, func() {
		env.out.printf("resolved %s\n", pos[0])
	})
}
