//go:build !android && !ios

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestVersion(t *testing.T) {
	var out strings.Builder
	if rc := run([]string{"version"}, &out); rc != 0 {
		t.Fatalf("version rc = %d, want 0", rc)
	}
	if !strings.Contains(out.String(), "amate "+version) {
		t.Errorf("version output %q missing %q", out.String(), version)
	}
}

func TestDoctor(t *testing.T) {
	var out strings.Builder
	rc := run([]string{"doctor"}, &out)
	// go and git are required; the test itself runs under go, so go must
	// be found. git is required for the repo.
	if rc != 0 {
		t.Fatalf("doctor rc = %d, want 0; output:\n%s", rc, out.String())
	}
	for _, tool := range []string{"go", "git", "agy", "pi"} {
		if !strings.Contains(out.String(), tool) {
			t.Errorf("doctor output missing %q check:\n%s", tool, out.String())
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	var out strings.Builder
	if rc := run([]string{"frobnicate"}, &out); rc == 0 {
		t.Fatal("unknown command rc = 0, want non-zero")
	}
}

func TestNoArgs(t *testing.T) {
	var out, errw strings.Builder
	if rc := runIO(nil, strings.NewReader(""), &out, &errw); rc == 0 {
		t.Fatal("no args rc = 0, want non-zero")
	}
	// No-args usage goes to stderr (stdout stays machine-readable).
	if !strings.Contains(errw.String(), "Usage:") {
		t.Errorf("no-args stderr missing usage:\n%s", errw.String())
	}
}

// --- amate hook forwarder -----------------------------------------------
// Contract: agy fails OPEN on non-zero exit or unparseable stdout, so
// every path returns 0; PreToolUse failures print an explicit deny.

func hookOut(t *testing.T, stdin, url, sid, token string) (int, string) {
	t.Helper()
	t.Setenv("AMATE_DAEMON_URL", url)
	t.Setenv("AMATE_SESSION_ID", sid)
	t.Setenv("AMATE_TOKEN", token)
	var out strings.Builder
	rc := hookForwarder(strings.NewReader(stdin), &outWriter{w: &out})
	return rc, out.String()
}

const preTool = `{"hookEventName":"PreToolUse","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"rm -rf /"}}}`
const otherEv = `{"hookEventName":"SessionStart","transcriptPath":"/x"}`

func TestHookEmptyStdin(t *testing.T) {
	rc, out := hookOut(t, "", "http://x", "s1", "")
	if rc != 0 || strings.TrimSpace(out) != "{}" {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
}

// An unparseable payload cannot prove it is NOT a PreToolUse, so it
// must fail closed toward an explicit deny rather than "{}" (which
// agy reads as allow).
func TestHookUnparseablePayloadDenies(t *testing.T) {
	rc, out := hookOut(t, "{not json", "http://127.0.0.1:1", "s1", "")
	if rc != 0 || !strings.Contains(out, `"decision":"deny"`) {
		t.Fatalf("rc=%d out=%q, want rc=0 + deny", rc, out)
	}
}

// A read that delivers a partial PreToolUse then errors must deny
// immediately — no "{}" and no request reaches the daemon.
func TestHookPartialReadThenErrorDenies(t *testing.T) {
	var forwarded atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Store(true)
		io.WriteString(w, `{}`)
	}))
	defer ts.Close()

	t.Setenv("AMATE_DAEMON_URL", ts.URL)
	t.Setenv("AMATE_SESSION_ID", "s1")
	var out strings.Builder
	rc := hookForwarder(io.MultiReader(
		strings.NewReader(`{"hookEventName":"PreToolUse"`),
		failReader{}), &outWriter{w: &out})
	if rc != 0 {
		t.Fatalf("rc=%d, want 0", rc)
	}
	if !strings.Contains(out.String(), `"decision":"deny"`) {
		t.Fatalf("out=%q, want deny", out.String())
	}
	if forwarded.Load() {
		t.Fatal("request reached daemon despite read failure")
	}
}

// failReader always errors mid-stream (an interrupted stdin read).
type failReader struct{}

func (failReader) Read([]byte) (int, error) {
	return 0, errors.New("read interrupted")
}

// A successful command whose stdout write fails reports 1 to the
// shell instead of a silent success.
func TestRunIOFailedOutputWrite(t *testing.T) {
	var errw strings.Builder
	rc := runIO([]string{"version"}, strings.NewReader(""),
		failWriter{}, &errw)
	if rc != 1 {
		t.Fatalf("version with failing stdout: rc=%d, want 1", rc)
	}
}

// failWriter fails every Write — a broken stdout pipe.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

// The hook contract keeps exit 0 even when the deny/{} write itself
// fails — agy must never see a nonzero exit from a broken pipe.
func TestHookFailedWriteStillZero(t *testing.T) {
	t.Setenv("AMATE_DAEMON_URL", "http://127.0.0.1:1")
	t.Setenv("AMATE_SESSION_ID", "s1")
	rc := runIO([]string{"hook"}, strings.NewReader(preTool), failWriter{}, failWriter{})
	if rc != 0 {
		t.Fatalf("hook with broken stdout: rc=%d, want 0", rc)
	}
}

func TestHookNoDaemonURL(t *testing.T) {
	rc, out := hookOut(t, preTool, "", "s1", "")
	if rc != 0 || !strings.Contains(out, `"decision":"deny"`) {
		t.Fatalf("rc=%d out=%q, want rc=0 + deny", rc, out)
	}
}

func TestHookDaemonUnreachable(t *testing.T) {
	rc, out := hookOut(t, preTool, "http://127.0.0.1:1", "s1", "")
	if rc != 0 || !strings.Contains(out, `"decision":"deny"`) {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	// Non-PreTool events degrade to {}
	rc, out = hookOut(t, otherEv, "http://127.0.0.1:1", "s1", "")
	if rc != 0 || strings.TrimSpace(out) != "{}" {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
}

// Runs the REAL `amate hook` binary as a subprocess, the way agy
// invokes it — proving the actual process exit code is 0 even when
// the forwarder fails closed, because agy treats non-zero as ALLOW.
func TestHookSubprocessExitCode(t *testing.T) {
	name := "amate"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build amate: %v\n%s", err, out)
	}

	cmd := exec.Command(bin, "hook")
	cmd.Env = append(os.Environ(),
		"AMATE_DAEMON_URL=http://127.0.0.1:1", // unreachable → fail closed
		"AMATE_SESSION_ID=s1")
	cmd.Stdin = strings.NewReader(preTool)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rc != 0: %v (out=%s) — agy would treat this as ALLOW", err, out)
	}
	if !strings.Contains(string(out), `"decision":"deny"`) {
		t.Fatalf("stdout %q, want explicit deny", out)
	}
}

// End-to-end: forwarder → fake daemon; asserts request shape (session_id,
// event, payload passthrough, bearer) and result passthrough.
func TestHookForwarderRoundTrip(t *testing.T) {
	var got map[string]json.RawMessage
	var auth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/hooks/agy" {
			t.Errorf("path %q", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"decision":"allow"}`)
	}))
	defer ts.Close()

	rc, out := hookOut(t, preTool, ts.URL, "s-42", "tok9")
	if rc != 0 || !strings.Contains(out, `"decision":"allow"`) {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	if auth != "Bearer tok9" {
		t.Fatalf("auth %q", auth)
	}
	var sid string
	json.Unmarshal(got["session_id"], &sid)
	if sid != "s-42" {
		t.Fatalf("session_id %q", sid)
	}
	var ev string
	json.Unmarshal(got["event"], &ev)
	if ev != "PreToolUse" {
		t.Fatalf("event %q", ev)
	}
	var pay map[string]any
	json.Unmarshal(got["payload"], &pay)
	if pay["hookEventName"] != "PreToolUse" {
		t.Fatalf("payload not forwarded intact: %v", pay)
	}
}

// Daemon 500 => explicit deny, rc 0.
func TestHookDaemonError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer ts.Close()
	rc, out := hookOut(t, preTool, ts.URL, "s1", "")
	if rc != 0 || !strings.Contains(out, `"decision":"deny"`) {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
}

// Daemon 200 with garbage or a decision-less body => still deny
// (agy would fail open on an invalid PreToolUse result).
func TestHookDaemonInvalidResult(t *testing.T) {
	for _, body := range []string{"not json", `{"decision":"bogus"}`, `{"ok":true}`} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, body)
		}))
		rc, out := hookOut(t, preTool, ts.URL, "s1", "")
		ts.Close()
		if rc != 0 || !strings.Contains(out, `"decision":"deny"`) {
			t.Fatalf("body %q => rc=%d out=%q, want rc=0 + deny", body, rc, out)
		}
	}
}

// Non-PreTool events accept any JSON object result, forwarded as-is.
func TestHookOtherEventPassthrough(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"injectSteps":[{"systemMessage":{"systemMessage":"hi"}}]}`)
	}))
	defer ts.Close()
	rc, out := hookOut(t, otherEv, ts.URL, "s1", "")
	if rc != 0 || !strings.Contains(out, "injectSteps") {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
}
