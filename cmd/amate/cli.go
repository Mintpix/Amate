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
	out  *outWriter
	errw *outWriter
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
		if key, _, ok := strings.Cut(a, "="); ok {
			name = key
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
		env.errw.printf("amate: unknown command %q\n\n", args[0])
		cliUsage(env.errw)
		return 2
	}
}

func cliUsage(w *outWriter) {
	w.println(`Usage: amate <command> [options]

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
		env.out.printf("%s\n", data)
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
		env.errw.printf("amate: wait: %v\n", err)
		return res, 1
	}
	if e := emit(env, asJSON, res, func() {
		env.out.printf("%s: %s\n", res.SessionID, res.Status)
	}); e != nil {
		env.errw.printf("amate: %v\n", e)
		return res, 1
	}
	if !res.Settled {
		return res, 3
	}
	return res, 0
}

// --- session ---------------------------------------------------------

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
		env.errw.printf("%s: unexpected args %v\n", cmdName, pos)
		return 2
	}
	return -1
}

// --- brief -------------------------------------------------------------

// --- helpers -----------------------------------------------------------

// emitOK wraps emit with an error → exit code mapping.
func emitOK(env cliEnv, asJSON bool, v any, human func()) int {
	if err := emit(env, asJSON, v, human); err != nil {
		env.errw.printf("amate: %v\n", err)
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
