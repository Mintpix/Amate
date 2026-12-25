//go:build !android && !ios

// cli.go implements the six collaboration-primitive commands:
// session (list/spawn/send/wait/read/stop), brief (save/get/list),
// needs-you, and approve — all over internal/client. Shared flags:
// --url (default $AMATE_DAEMON_URL, else http://127.0.0.1:7777),
// --token (default $AMATE_TOKEN), --json.
//
// Exit codes: 0 ok · 2 usage error (validated BEFORE any request) ·
// 1 request/backend failure · 3 a wait returned without settling
// (timeout). stdin "-" is honored for --prompt and --plan(-file).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"amate/internal/client"
	"amate/internal/protocol"
)

// cliEnv is the injectable environment of a subcommand invocation.
type cliEnv struct {
	in   io.Reader
	out  io.Writer
	errw io.Writer
}

// splitShared extracts only the SHARED flags (--url, --token,
// --json, = forms included) that appear BEFORE the next verb. It
// stops at the first non-shared token — whether a subcommand, a
// positional, an unknown flag, or the "--" terminator — so another
// flag's value is never eaten and post-"--" args are untouched.
// The leaf flagSet still parses shared flags appearing after the
// verb (they are always registered).
func splitShared(args []string) (shared, rest []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := a
		if j := strings.Index(a, "="); j >= 0 {
			name = a[:j]
		}
		switch name {
		case "--json":
			shared = append(shared, a)
		case "--url", "--token":
			shared = append(shared, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				i++
				shared = append(shared, args[i])
			}
		default:
			return shared, args[i:]
		}
	}
	return shared, nil
}

// runCLI dispatches the six-primitive command groups. args starts
// AFTER the group name (`session`, `brief`, `needs-you`, `approve`,
// `mcp`, `skill`), possibly carrying shared flags lifted by runIO.
func runCLI(args []string, env cliEnv) int {
	if len(args) == 0 {
		cliUsage(env.errw)
		return 2
	}
	// Shared flags that precede the sub-verb are lifted to the leaf
	// command's own flagSet for a single parse.
	shared, rest := splitShared(args[1:])
	leafArgs := func(operand []string) []string {
		return append(append([]string{}, shared...), operand...)
	}
	switch args[0] {
	case "session":
		return runSession(shared, rest, env)
	case "brief":
		return runBrief(shared, rest, env)
	case "needs-you":
		return cmdNeedsYou(leafArgs(rest), env)
	case "approve":
		return cmdApprove(leafArgs(rest), env)
	case "mcp":
		return cmdMCP(leafArgs(rest), env)
	case "skill":
		return runSkill(shared, rest, env)
	default:
		fmt.Fprintf(env.errw, "amate: unknown command %q\n\n", args[0])
		cliUsage(env.errw)
		return 2
	}
}

func cliUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: amate <command> [options]

Daemon commands (connect via --url/--token or AMATE_DAEMON_URL/AMATE_TOKEN):
  session list [--json]
  session spawn --agent pi|agy [--name N] [--cwd D] [--worktree BR]
        [--from REF] [--brief ID] [--approval auto|manual] [--parent ID]
        [--prompt TEXT|-] [--wait] [--timeout MS] [--json]
  session send <id> <prompt|-> [--steer] [--wait] [--timeout MS] [--json]
  session wait <id> [--timeout MS] [--json]
  session read <id> [--mode summary|diff|full] [--after-seq N] [--json]
  session stop <id> [--json]
  brief save --title T [--id ID] [--goal G] [--plan TEXT] [--plan-file P|-]
        [--criteria C ...] [--json]
  brief get <id> [--json]
  brief list [--json]
  needs-you [--json]
  approve <request_id> --allow|--deny|--cancel|--value V [--reason R] [--json]

Other:
  mcp       run the stdio MCP server (8 tools: 5 session + 3 brief)
  skill     install|status of the bundled amate skill
  version   print the version
  doctor    check the local tool environment
  hook      forward one agy hook event to amated (stdin JSON → stdout JSON)`)
}

// parseCLI splits args into parsed flags and positionals. It
// understands --name value, --name=value, repeatable flags, and
// terminates on "--" (everything after is positional). Every flag
// must be declared: unknown flags are a usage error so typos never
// silently become prompts. `seen` records which flags were actually
// provided — distinguishing "flag given an empty value" from
// "flag never provided".
type flagSpec struct {
	kind     flagKind
	value    *string
	repeated *[]string
}

type flagKind int

const (
	flagString flagKind = iota
	flagBool
	flagRepeat
)

func parseCLI(args []string, specs map[string]*flagSpec, seen map[string]bool) (pos []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			return pos, nil
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		val := ""
		hasVal := false
		if j := strings.Index(name, "="); j >= 0 {
			val, name = name[j+1:], name[:j]
			hasVal = true
		}
		spec, ok := specs[name]
		if !ok {
			return nil, fmt.Errorf("unknown flag --%s", name)
		}
		seen[name] = true
		switch spec.kind {
		case flagBool:
			if hasVal {
				return nil, fmt.Errorf("flag --%s takes no value", name)
			}
			*spec.value = "true"
		default:
			if !hasVal {
				i++
				if i >= len(args) {
					return nil, fmt.Errorf("flag --%s requires a value", name)
				}
				val = args[i]
			}
			if spec.kind == flagRepeat {
				*spec.repeated = append(*spec.repeated, val)
			} else {
				*spec.value = val
			}
		}
	}
	return pos, nil
}

// connFrom resolves the daemon connection. Explicitly PROVIDED
// flags beat env — including an explicitly empty value (so
// `--token=` never silently inherits a stray env token).
func connFrom(urlFlag, tokenFlag string, urlSet, tokenSet bool) *client.Client {
	url := urlFlag
	if !urlSet {
		url = os.Getenv("AMATE_DAEMON_URL")
	}
	if url == "" {
		url = "http://127.0.0.1:7777"
	}
	token := tokenFlag
	if !tokenSet {
		token = os.Getenv("AMATE_TOKEN")
	}
	return client.New(url, token)
}

// readText reads a string value that may be "-" (stdin).
func readText(value string, in io.Reader) (string, error) {
	if value != "-" {
		return value, nil
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	return string(data), nil
}

// emit prints v as JSON when --json was given, else calls human.
func emit(env cliEnv, asJSON bool, v any, human func()) error {
	if asJSON {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintf(env.out, "%s\n", data)
		return nil
	}
	human()
	return nil
}

// waitSettled calls client.Wait and returns the response + the exit
// code the caller should use (3 = still not settled after timeout).
func waitSettled(ctx context.Context, c *client.Client, env cliEnv, id string, timeoutMS int64, asJSON bool) (protocol.WaitResponse, int) {
	res, err := c.Wait(ctx, id, timeoutMS)
	if err != nil {
		fmt.Fprintf(env.errw, "amate: wait: %v\n", err)
		return res, 1
	}
	if e := emit(env, asJSON, res, func() {
		fmt.Fprintf(env.out, "%s: %s\n", res.SessionID, res.Status)
	}); e != nil {
		fmt.Fprintf(env.errw, "amate: %v\n", e)
		return res, 1
	}
	if !res.Settled {
		return res, 3
	}
	return res, 0
}

// --- session ---------------------------------------------------------

func runSession(shared, args []string, env cliEnv) int {
	if len(args) == 0 {
		fmt.Fprintln(env.errw, "amate session: missing subcommand")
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
		fmt.Fprintf(env.errw, "amate session: unknown subcommand %q\n", args[0])
		return 2
	}
}

// flagSet declares a subcommand's flags. The shared --url / --token
// / --json are always registered; commands add their own.
type flagSet struct {
	specs    map[string]*flagSpec
	seen     map[string]bool // flags actually provided by the user
	json     *bool
	url      *string
	token    *string
	boolSync []boolPair
}

type boolPair struct {
	dst *bool
	src *string
}

func newFlagSet() *flagSet {
	fs := &flagSet{
		specs: map[string]*flagSpec{},
		seen:  map[string]bool{},
		json:  new(bool),
		url:   new(string),
		token: new(string),
	}
	fs.specs["url"] = &flagSpec{kind: flagString, value: fs.url}
	fs.specs["token"] = &flagSpec{kind: flagString, value: fs.token}
	fs.Bool("json", fs.json)
	return fs
}

// boolTarget returns the *string the flagSpec writes "true" into;
// Parse translates markers into the real bools after parseCLI.
func (fs *flagSet) boolTarget(b *bool) *string {
	s := new(string)
	fs.boolSync = append(fs.boolSync, boolPair{dst: b, src: s})
	return s
}

// Parse splits args per the registered spec, applies bools, and
// returns positionals.
func (fs *flagSet) Parse(args []string) ([]string, error) {
	pos, err := parseCLI(args, fs.specs, fs.seen)
	if err != nil {
		return nil, err
	}
	for _, p := range fs.boolSync {
		*p.dst = *p.src == "true"
	}
	return pos, nil
}

// Bool registers a boolean flag.
func (fs *flagSet) Bool(name string, dst *bool) {
	fs.specs[name] = &flagSpec{kind: flagBool, value: fs.boolTarget(dst)}
}

// String registers a string flag.
func (fs *flagSet) String(name string, dst *string) {
	fs.specs[name] = &flagSpec{kind: flagString, value: dst}
}

// Repeat registers a repeatable string flag.
func (fs *flagSet) Repeat(name string, dst *[]string) {
	fs.specs[name] = &flagSpec{kind: flagRepeat, repeated: dst}
}

// conn builds the client from the shared flags.
func (fs *flagSet) conn() *client.Client {
	return connFrom(*fs.url, *fs.token, fs.seen["url"], fs.seen["token"])
}

// requireNoPositional rejects stray positional args on flag-only
// commands. Returns the exit code to propagate, or -1 when fine.
func requireNoPositional(pos []string, env cliEnv, cmdName string) int {
	if len(pos) != 0 {
		fmt.Fprintf(env.errw, "%s: unexpected args %v\n", cmdName, pos)
		return 2
	}
	return -1
}

func cmdSessionList(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session list: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate session list"); rc >= 0 {
		return rc
	}
	c := fs.conn()
	list, err := c.ListSessions(context.Background())
	if err != nil {
		fmt.Fprintf(env.errw, "amate session list: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, list, func() {
		for _, s := range list {
			branch := ""
			if s.Branch != "" {
				branch = " ⎇ " + s.Branch
			}
			fmt.Fprintf(env.out, "%s  %-3s  %-9s %s%s\n",
				s.ID, s.Agent, s.Status, s.Name, branch)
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
		fmt.Fprintf(env.errw, "amate session spawn: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(env.errw, "amate session spawn: unexpected args %v\n", pos)
		return 2
	}
	// Validate BEFORE any side effect.
	switch protocol.AgentKind(agent) {
	case protocol.AgentPi, protocol.AgentAgy:
	default:
		fmt.Fprintf(env.errw, "amate session spawn: --agent must be pi|agy, got %q\n", agent)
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
		fmt.Fprintf(env.errw, "amate session spawn: --approval must be auto|manual, got %q\n", approval)
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session spawn: --timeout: %v\n", err)
		return 2
	}
	promptText, err := readText(prompt, env.in)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session spawn: %v\n", err)
		return 2
	}
	// An explicitly provided but empty prompt is an error BEFORE
	// creating the session — a typo must not leave an orphan.
	if fs.seen["prompt"] && strings.TrimSpace(promptText) == "" {
		fmt.Fprintln(env.errw, "amate session spawn: --prompt is empty")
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
		fmt.Fprintf(env.errw, "amate session spawn: %v\n", err)
		return 1
	}
	// Human output prints the id immediately so failures stay
	// traceable; JSON emits ONE combined document at the end.
	if !*fs.json {
		fmt.Fprintf(env.out, "%s\n", info.ID)
	}
	if promptText != "" {
		if err := c.SendPrompt(ctx, info.ID, promptText, false); err != nil {
			// The created session ID ALWAYS lands on stderr — even
			// in --json mode, so failures stay traceable.
			fmt.Fprintf(env.errw, "amate session spawn: session %s: prompt: %v\n", info.ID, err)
			return 1
		}
	}
	if wait {
		wres, werr := c.Wait(ctx, info.ID, timeoutMS)
		if werr != nil {
			fmt.Fprintf(env.errw, "amate session spawn: session %s: wait: %v\n", info.ID, werr)
			return 1
		}
		if e := emit(env, *fs.json,
			map[string]any{"session": info, "wait": wres},
			func() { fmt.Fprintf(env.out, "%s: %s\n", wres.SessionID, wres.Status) }); e != nil {
			fmt.Fprintf(env.errw, "amate session spawn: %v\n", e)
			return 1
		}
		if !wres.Settled {
			return 3
		}
		return 0
	}
	if e := emit(env, *fs.json, info, func() {}); e != nil {
		fmt.Fprintf(env.errw, "amate session spawn: %v\n", e)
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
		fmt.Fprintf(env.errw, "amate session send: %v\n", err)
		return 2
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprintln(env.errw, "amate session send: want <id> <prompt|->")
		return 2
	}
	id := pos[0]
	if len(pos) != 2 {
		fmt.Fprintln(env.errw, "amate session send: missing prompt")
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session send: --timeout: %v\n", err)
		return 2
	}
	text, err := readText(pos[1], env.in)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session send: %v\n", err)
		return 2
	}
	if strings.TrimSpace(text) == "" {
		fmt.Fprintln(env.errw, "amate session send: empty prompt")
		return 2
	}
	c := fs.conn()
	ctx := context.Background()
	if err := c.SendPrompt(ctx, id, text, steer); err != nil {
		fmt.Fprintf(env.errw, "amate session send: %v\n", err)
		return 1
	}
	if wait {
		wres, werr := c.Wait(ctx, id, timeoutMS)
		if werr != nil {
			fmt.Fprintf(env.errw, "amate session send: wait: %v\n", werr)
			return 1
		}
		if e := emit(env, *fs.json,
			map[string]any{"sent": true, "session_id": id, "wait": wres},
			func() { fmt.Fprintf(env.out, "%s: %s\n", wres.SessionID, wres.Status) }); e != nil {
			fmt.Fprintf(env.errw, "amate session send: %v\n", e)
			return 1
		}
		if !wres.Settled {
			return 3
		}
		return 0
	}
	return emitOK(env, *fs.json, map[string]any{"sent": true, "session_id": id}, func() {
		fmt.Fprintf(env.out, "sent %s\n", id)
	})
}

func cmdSessionWait(args []string, env cliEnv) int {
	fs := newFlagSet()
	var timeout string
	fs.String("timeout", &timeout)
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session wait: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errw, "amate session wait: want <id>")
		return 2
	}
	timeoutMS, err := parseTimeout(timeout)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session wait: --timeout: %v\n", err)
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
		fmt.Fprintf(env.errw, "amate session read: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errw, "amate session read: want <id>")
		return 2
	}
	if mode == "" {
		mode = "summary"
	}
	afterSeq, err := parseInt64(afterSeqStr, "after-seq")
	if err != nil {
		fmt.Fprintf(env.errw, "amate session read: %v\n", err)
		return 2
	}
	c := fs.conn()
	ctx := context.Background()
	id := pos[0]
	switch mode {
	case "summary":
		sum, err := c.SummarizeSession(ctx, id, afterSeq)
		if err != nil {
			fmt.Fprintf(env.errw, "amate session read: %v\n", err)
			return 1
		}
		return emitOK(env, *fs.json, sum, func() {
			fmt.Fprint(env.out, client.FormatSummary(sum))
		})
	case "diff":
		d, err := c.Diff(ctx, id)
		if err != nil {
			fmt.Fprintf(env.errw, "amate session read: %v\n", err)
			return 1
		}
		return emitOK(env, *fs.json, d, func() {
			fmt.Fprintf(env.out, "%s (branch %s)\n", d.Cwd, d.Branch)
			if !d.IsRepo {
				fmt.Fprintln(env.out, "not a git repository")
				return
			}
			state := "dirty"
			if d.Clean {
				state = "clean"
			}
			fmt.Fprintf(env.out, "%s — %d files\n", state, len(d.Files))
			for _, f := range d.Files {
				fmt.Fprintf(env.out, "  %s %s +%d/-%d\n", f.Status, f.Path, f.Added, f.Removed)
				if f.Patch != "" {
					fmt.Fprintf(env.out, "%s\n", f.Patch)
				}
			}
		})
	case "full":
		res, err := c.Events(ctx, id, afterSeq)
		if err != nil {
			fmt.Fprintf(env.errw, "amate session read: %v\n", err)
			return 1
		}
		if *fs.json {
			return emitOK(env, true, res, nil)
		}
		for _, ev := range res.Events {
			data, _ := json.Marshal(ev)
			fmt.Fprintf(env.out, "%s\n", data)
		}
		return 0
	default:
		fmt.Fprintf(env.errw, "amate session read: --mode must be summary|diff|full, got %q\n", mode)
		return 2
	}
}

func cmdSessionStop(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate session stop: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errw, "amate session stop: want <id>")
		return 2
	}
	c := fs.conn()
	if err := c.DeleteSession(context.Background(), pos[0]); err != nil {
		fmt.Fprintf(env.errw, "amate session stop: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, map[string]string{"stopped": pos[0]}, func() {
		fmt.Fprintf(env.out, "stopped %s\n", pos[0])
	})
}

// --- brief -------------------------------------------------------------

func runBrief(shared, args []string, env cliEnv) int {
	if len(args) == 0 {
		fmt.Fprintln(env.errw, "amate brief: missing subcommand")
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
		fmt.Fprintf(env.errw, "amate brief: unknown subcommand %q\n", args[0])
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
		fmt.Fprintf(env.errw, "amate brief save: %v\n", err)
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(env.errw, "amate brief save: unexpected args %v\n", pos)
		return 2
	}
	if title == "" {
		fmt.Fprintln(env.errw, "amate brief save: --title is required")
		return 2
	}
	if plan != "" && planFile != "" {
		fmt.Fprintln(env.errw, "amate brief save: --plan and --plan-file are mutually exclusive")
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
			fmt.Fprintf(env.errw, "amate brief save: --plan-file: %v\n", err)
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
		fmt.Fprintf(env.errw, "amate brief save: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, b, func() {
		fmt.Fprintf(env.out, "%s %s\n", b.ID, b.Title)
	})
}

func cmdBriefGet(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate brief get: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errw, "amate brief get: want <id>")
		return 2
	}
	b, err := fs.conn().GetBrief(context.Background(), pos[0])
	if err != nil {
		fmt.Fprintf(env.errw, "amate brief get: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, b, func() {
		fmt.Fprintf(env.out, "%s %s\n", b.ID, b.Title)
		if b.Goal != "" {
			fmt.Fprintf(env.out, "goal: %s\n", b.Goal)
		}
		if b.PlanMarkdown != "" {
			fmt.Fprintf(env.out, "%s\n", b.PlanMarkdown)
		}
		for i, crit := range b.AcceptanceCriteria {
			fmt.Fprintf(env.out, "%d. %s\n", i+1, crit)
		}
	})
}

func cmdBriefList(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate brief list: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate brief list"); rc >= 0 {
		return rc
	}
	list, err := fs.conn().ListBriefs(context.Background())
	if err != nil {
		fmt.Fprintf(env.errw, "amate brief list: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, list, func() {
		for _, b := range list {
			fmt.Fprintf(env.out, "%s  %s\n", b.ID, b.Title)
		}
	})
}

// --- needs-you / approve ------------------------------------------------

func cmdNeedsYou(args []string, env cliEnv) int {
	fs := newFlagSet()
	pos, err := fs.Parse(args)
	if err != nil {
		fmt.Fprintf(env.errw, "amate needs-you: %v\n", err)
		return 2
	}
	if rc := requireNoPositional(pos, env, "amate needs-you"); rc >= 0 {
		return rc
	}
	items, err := fs.conn().NeedsYou(context.Background())
	if err != nil {
		fmt.Fprintf(env.errw, "amate needs-you: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, items, func() {
		for _, it := range items {
			fmt.Fprintf(env.out, "%s  %-9s %s — %s\n", it.SessionID, it.Status, it.SessionName, it.Reason)
			// The request id is what `amate approve` needs.
			if it.Approval != nil {
				fmt.Fprintf(env.out, "  approve %s (%s)\n", it.Approval.ID, it.Approval.Title)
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
		fmt.Fprintf(env.errw, "amate approve: %v\n", err)
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.errw, "amate approve: want <request_id>")
		return 2
	}
	if (allow && deny) || (allow && cancel) || (deny && cancel) {
		fmt.Fprintln(env.errw, "amate approve: --allow/--deny/--cancel are mutually exclusive")
		return 2
	}
	// --value is the SELECT/input answer and only combines with the
	// allow path — a deny/cancel carrying --value (even explicitly
	// empty) is contradictory.
	if (deny || cancel) && fs.seen["value"] {
		fmt.Fprintln(env.errw, "amate approve: --value only applies to --allow")
		return 2
	}
	// No accidental approvals: a decision flag or a non-blank
	// --value is required — bare `amate approve <id>` or a blank
	// --value is a usage error.
	if !allow && !deny && !cancel && strings.TrimSpace(value) == "" {
		fmt.Fprintln(env.errw, "amate approve: pass --allow, --deny, --cancel, or --value")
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
		fmt.Fprintf(env.errw, "amate approve: %v\n", err)
		return 1
	}
	return emitOK(env, *fs.json, map[string]string{"resolved": pos[0]}, func() {
		fmt.Fprintf(env.out, "resolved %s\n", pos[0])
	})
}

// --- helpers -----------------------------------------------------------

// emitOK wraps emit with an error → exit code mapping.
func emitOK(env cliEnv, asJSON bool, v any, human func()) int {
	if err := emit(env, asJSON, v, human); err != nil {
		fmt.Fprintf(env.errw, "amate: %v\n", err)
		return 1
	}
	return 0
}

func parseTimeout(s string) (int64, error) {
	return parseInt64(s, "timeout")
}

func parseInt64(s, name string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("--%s must be an integer, got %q", name, s)
	}
	if v < 0 {
		return 0, fmt.Errorf("--%s must be ≥ 0, got %d", name, v)
	}
	return v, nil
}
