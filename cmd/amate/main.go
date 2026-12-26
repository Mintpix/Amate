//go:build !android && !ios

// Command amate is the Amate CLI: version, doctor, and the `hook`
// forwarder that lets an unmodified agy binary report lifecycle events
// to amated.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

const version = "0.2.0"

// run executes args as an amate invocation, writing to out, and returns
// the process exit code. Separated from main for tests.
func run(args []string, out io.Writer) int {
	return runIO(args, os.Stdin, out, os.Stderr)
}

// runIO is run with injectable stdin/stderr — tests drive subcommands
// that read '-' without touching real stdio.
func runIO(args []string, in io.Reader, out, errw io.Writer) int {
	if len(args) == 0 {
		cliUsage(errw)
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
		cliUsage(errw)
		return 2
	}
	args = append(rest[:1:1], append(shared, rest[1:]...)...)
	switch args[0] {
	case "version", "--version", "-version":
		fmt.Fprintf(out, "amate %s\n", version)
		return 0
	case "doctor":
		return doctor(out)
	case "hook":
		return hookForwarder(in, out)
	case "help", "--help", "-help":
		cliUsage(out)
		return 0
	case "session", "brief", "needs-you", "approve", "mcp", "skill":
		return runCLI(args, cliEnv{in: in, out: out, errw: errw})
	default:
		fmt.Fprintf(errw, "amate: unknown command %q\n", args[0])
		cliUsage(errw)
		return 2
	}
}

// usage is kept for flag.Usage (prints to stderr on bad flags).
func usage(out io.Writer) { cliUsage(out) }

// doctor checks the tools Amate builds and works with. Missing optional
// tools are reported but do not fail the check; a missing go toolchain
// does, since nothing builds without it.
func doctor(out io.Writer) int {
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
			fmt.Fprintf(out, "✗ %-4s MISSING (required)\n", c.name)
			rc = 1
		case err != nil:
			fmt.Fprintf(out, "- %-4s not found (optional in M0)\n", c.name)
		default:
			fmt.Fprintf(out, "✓ %-4s %s\n", c.name, path)
		}
	}
	if rc == 0 {
		fmt.Fprintln(out, "doctor: ok")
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
func hookForwarder(in io.Reader, out io.Writer) int {
	daemonURL := os.Getenv("AMATE_DAEMON_URL")
	sessionID := os.Getenv("AMATE_SESSION_ID")
	token := os.Getenv("AMATE_TOKEN")

	payload, err := io.ReadAll(in)
	if err != nil || len(bytes.TrimSpace(payload)) == 0 {
		fmt.Fprint(out, "{}\n")
		return 0
	}

	// The agy event name lives inside the payload as hookEventName.
	var head struct {
		Event string `json:"hookEventName"`
	}
	json.Unmarshal(payload, &head)
	isPreTool := head.Event == "PreToolUse"

	writeFailClosed := func(reason string) int {
		if isPreTool {
			res, _ := json.Marshal(map[string]any{
				"decision": "deny", "reason": reason})
			fmt.Fprintf(out, "%s\n", res)
		} else {
			fmt.Fprint(out, "{}\n")
		}
		return 0 // exit 0: a nonzero exit would fail the hook OPEN
	}

	if daemonURL == "" {
		return writeFailClosed("AMATE_DAEMON_URL unset")
	}

	body := map[string]any{
		"session_id": sessionID,
		"event":      head.Event,
		"payload":    json.RawMessage(payload),
	}
	data, err := json.Marshal(body)
	if err != nil {
		return writeFailClosed(err.Error())
	}

	req, err := http.NewRequest("POST", daemonURL+"/api/v1/hooks/agy", bytes.NewReader(data))
	if err != nil {
		return writeFailClosed(err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// PreToolUse in manual mode blocks on a human decision, so allow a
	// long but bounded wait (hooks.json gives the command 600s).
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return writeFailClosed("daemon unreachable: " + err.Error())
	}
	defer resp.Body.Close()
	resBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return writeFailClosed(err.Error())
	}
	if resp.StatusCode != http.StatusOK {
		return writeFailClosed(fmt.Sprintf("daemon status %d", resp.StatusCode))
	}
	resBody = bytes.TrimSpace(resBody)
	if !validHookResult(resBody, isPreTool) {
		return writeFailClosed("daemon returned an invalid hook result")
	}
	fmt.Fprintf(out, "%s\n", resBody)
	return 0
}

// validHookResult checks the daemon answered with a JSON object, and
// for PreToolUse that it carries a usable `decision` enum — anything
// else would fail open inside agy.
func validHookResult(body []byte, isPreTool bool) bool {
	res := map[string]any{}
	if err := json.Unmarshal(body, &res); err != nil {
		return false
	}
	if res == nil { // JSON `null`
		return false
	}
	if !isPreTool {
		return true
	}
	switch res["decision"] {
	case "allow", "deny", "ask", "force_ask":
		return true
	}
	return false
}

func main() {
	flag.Usage = func() { usage(os.Stderr) }
	os.Exit(run(os.Args[1:], os.Stdout))
}
