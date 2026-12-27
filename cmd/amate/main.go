//go:build !android && !ios

// Command amate is the Amate CLI: version, doctor, and the `hook`
// forwarder that lets an unmodified agy binary report lifecycle events
// to amated.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"

	"amate/internal/hookforward"
	appversion "amate/internal/version"
)

const version = appversion.Number

// outWriter wraps a sink so every print helper records the FIRST
// write error; a dispatch boundary then turns a failed output write
// into a nonzero exit instead of silently dropping output.
type outWriter struct {
	w   io.Writer
	err error
}

// Write implements io.Writer (e.g. the MCP stdio server) so every
// sink reaches the same first-error record.
func (o *outWriter) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	n, err := o.w.Write(p)
	if err != nil {
		o.err = err
	}
	return n, err
}

func (o *outWriter) printf(format string, a ...any) {
	o.print(fmt.Sprintf(format, a...))
}

func (o *outWriter) println(a ...any) {
	o.print(fmt.Sprintln(a...))
}

func (o *outWriter) print(a ...any) {
	o.write(fmt.Sprint(a...))
}

// write records only the FIRST sink error; later prints short-circuit.
func (o *outWriter) write(s string) {
	if o.err != nil {
		return
	}
	_, o.err = o.w.Write([]byte(s))
}

// run executes args as an amate invocation, writing to out, and returns
// the process exit code. Separated from main for tests.
func run(args []string, out io.Writer) int {
	return runIO(args, os.Stdin, out, os.Stderr)
}

// runIO is run with injectable stdin/stderr — tests drive subcommands
// that read '-' without touching real stdio.
func runIO(args []string, in io.Reader, out, errw io.Writer) int {
	ow := &outWriter{w: out}
	ew := &outWriter{w: errw}
	if len(args) == 0 {
		cliUsage(ew)
		return 2
	}
	// Shared connection flags may appear before the command verb:
	// `amate --url X --json session list` ≡ `amate session list
	// --url X --json`. splitShared lifts ONLY a leading run of
	// shared flags — never a "--" terminator or another flag's
	// value — and they are prepended to the operand so each leaf
	// flagSet parses once.
	shared, rest := splitShared(args)
	if len(rest) == 0 {
		// Bare shared flags with no command: usage.
		cliUsage(ew)
		return 2
	}
	args = append(rest[:1:1], append(shared, rest[1:]...)...)
	var rc int
	switch args[0] {
	case "version", "--version", "-version":
		ow.printf("amate %s\n", version)
		rc = 0
	case "doctor":
		rc = doctor(ow)
	case "hook":
		// The hook contract always exits 0, including on a broken
		// output pipe — never upgraded by the boundary check below.
		return hookForwarder(in, ow)
	case "help", "--help", "-help":
		cliUsage(ow)
		rc = 0
	case "session", "brief", "needs-you", "approve", "mcp", "skill":
		rc = runCLI(args, cliEnv{in: in, out: ow, errw: ew})
	default:
		ew.printf("amate: unknown command %q\n", args[0])
		cliUsage(ew)
		rc = 2
	}
	// A successful command whose output could not be written still
	// reports failure to the shell.
	if rc == 0 && (ow.err != nil || ew.err != nil) {
		rc = 1
	}
	return rc
}

// usage is kept for flag.Usage (prints to stderr on bad flags).
func usage(out io.Writer) { cliUsage(&outWriter{w: out}) }

// doctor checks the tools Amate builds and works with. Missing optional
// tools are reported but do not fail the check; a missing go toolchain
// does, since nothing builds without it.
func doctor(out *outWriter) int {
	checks := []struct {
		name     string
		required bool
	}{
		{"go", true},
		{"git", true},
		{"agy", false},
		{"pi", false},
	}
	rc := 0
	for _, c := range checks {
		path, err := exec.LookPath(c.name)
		switch {
		case err != nil && c.required:
			out.printf("✗ %-4s MISSING (required)\n", c.name)
			rc = 1
		case err != nil:
			out.printf("- %-4s not found (optional in M0)\n", c.name)
		default:
			out.printf("✓ %-4s %s\n", c.name, path)
		}
	}
	if rc == 0 {
		out.println("doctor: ok")
	}
	return rc
}

// hookForwarder implements `amate hook`. agy invokes hook commands with
// one JSON event document on stdin and parses the hook's stdout as the
// event result. This forwarder POSTs the event to amated and echoes the
// daemon's JSON result.
//
// Env (injected by the agy session adapter):
//
//	AMATE_DAEMON_URL — daemon base URL, e.g. http://127.0.0.1:7777
//	AMATE_SESSION_ID — owning session
//	AMATE_TOKEN      — bearer token (optional)
//
// Exit-code contract (agy builtin hooks doc): a non-zero exit or
// unparseable stdout FAILS OPEN — the tool call is allowed. To deny we
// must exit 0 while printing an explicit {"decision":"deny"}.
// Every failure path therefore still returns 0.
//
// Fail-closed for PreToolUse: an unreachable daemon, a non-200 answer,
// or a daemon result that is not a valid decision object all degrade
// to an explicit deny. Other events degrade to "{}" so the agent
// continues without injected steps.
func hookForwarder(in io.Reader, out *outWriter) int {
	hookforward.Forward(in, out)
	return 0
}

func main() {
	flag.Usage = func() { usage(os.Stderr) }
	os.Exit(run(os.Args[1:], os.Stdout))
}
