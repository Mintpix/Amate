//go:build !android && !ios

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amate/internal/protocol"
)

// cliDaemon is an httptest amated stub that RECORDS every request so
// tests can assert paths, bodies and auth.
type cliDaemon struct {
	*httptest.Server
	seen   []string
	last   map[string]json.RawMessage
	bodies []json.RawMessage
	auths  []string // Authorization header per request

	sessions   []protocol.SessionInfo
	created    protocol.CreateSessionRequest
	prompts    []protocol.SendPromptRequest
	failPrompt bool
	failWait   bool
	resolved   []protocol.ResolveApprovalRequest
	waitRes    protocol.WaitResponse
	events     protocol.EventsResponse
	diff       protocol.WorkspaceDiff
	needsYou   []protocol.NeedsYouItem
	briefs     []protocol.Brief
	savedBrief protocol.SaveBriefRequest
}

func newCLIDaemon(t *testing.T) *cliDaemon {
	t.Helper()
	d := &cliDaemon{
		last: map[string]json.RawMessage{},
		sessions: []protocol.SessionInfo{
			{ID: "s-1", Name: "pi @ repo", Agent: protocol.AgentPi, Status: protocol.StatusIdle, Branch: "main"},
		},
		waitRes: protocol.WaitResponse{SessionID: "s-1", Status: protocol.StatusDone, Settled: true},
		diff: protocol.WorkspaceDiff{Cwd: "/repo", Branch: "main", IsRepo: true, Clean: false,
			Files: []protocol.DiffFile{{Path: "main.go", Status: "modified", Added: 3, Removed: 1}}},
		needsYou: []protocol.NeedsYouItem{
			{SessionID: "s-1", SessionName: "pi @ repo", Agent: protocol.AgentPi,
				Status: protocol.StatusNeedsYou, Reason: "tool approval",
				Approval: &protocol.ApprovalRequest{ID: "ap-1", Kind: protocol.ApprovalConfirm, Title: "run bash"}},
		},
		events: protocol.EventsResponse{SessionID: "s-1", LastSeq: 4, Events: []protocol.Event{
			{Seq: 1, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "hi"},
			{Seq: 2, SessionID: "s-1", Type: protocol.EventTextDone, Text: "answer"},
			{Seq: 3, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "c1", ToolName: "read"},
			{Seq: 4, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "c1", ToolName: "read", ToolResult: "{}"},
		}},
	}
	d.Server = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.Close)
	return d
}

func (d *cliDaemon) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	d.seen = append(d.seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	d.auths = append(d.auths, r.Header.Get("Authorization"))
	body := json.RawMessage(`{}`)
	if r.Body != nil {
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err == nil && len(raw) > 0 {
			body = raw
		}
	}
	d.bodies = append(d.bodies, body)

	p := r.URL.Path
	switch {
	case p == "/api/v1/sessions" && r.Method == http.MethodGet:
		json.NewEncoder(w).Encode(protocol.SessionsResponse{Sessions: d.sessions})
	case r.Method == http.MethodGet && p == "/api/v1/sessions/s-1":
		json.NewEncoder(w).Encode(d.sessions[0])
	case p == "/api/v1/sessions" && r.Method == http.MethodPost:
		json.Unmarshal(body, &d.created)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(protocol.SessionInfo{
			ID: "s-2", Name: d.created.Name, Agent: d.created.Agent, Status: protocol.StatusIdle,
			Cwd: d.created.Cwd, WorktreePath: "/repo/.amate-worktrees/wt", Branch: "wt",
			ParentSessionID: d.created.ParentSessionID, BriefID: d.created.BriefID,
			ApprovalMode: d.created.ApprovalMode,
		})
	case strings.HasSuffix(p, "/prompt"):
		var req protocol.SendPromptRequest
		json.Unmarshal(body, &req)
		d.prompts = append(d.prompts, req)
		if d.failPrompt {
			http.Error(w, `{"error":"prompt failed"}`, http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	case strings.HasSuffix(p, "/wait"):
		if d.failWait {
			http.Error(w, `{"error":"wait failed"}`, http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(d.waitRes)
	case strings.HasSuffix(p, "/events"):
		json.NewEncoder(w).Encode(d.events)
	case strings.HasSuffix(p, "/diff"):
		json.NewEncoder(w).Encode(d.diff)
	case strings.HasSuffix(p, "/snapshot"):
		json.NewEncoder(w).Encode(protocol.SnapshotResponse{SessionID: "s-1", Snapshot: "snap"})
	case r.Method == http.MethodDelete:
		w.Write([]byte(`{"ok":true}`))
	case strings.HasPrefix(p, "/api/v1/approvals/"):
		var req protocol.ResolveApprovalRequest
		json.Unmarshal(body, &req)
		d.resolved = append(d.resolved, req)
		w.Write([]byte(`{"ok":true}`))
	case p == "/api/v1/needs-you":
		json.NewEncoder(w).Encode(protocol.NeedsYouResponse{Items: d.needsYou})
	case p == "/api/v1/briefs" && r.Method == http.MethodGet:
		json.NewEncoder(w).Encode(protocol.BriefsResponse{Briefs: d.briefs})
	case p == "/api/v1/briefs" && r.Method == http.MethodPost:
		json.Unmarshal(body, &d.savedBrief)
		json.NewEncoder(w).Encode(protocol.Brief{ID: "b-9", Title: d.savedBrief.Title, Goal: d.savedBrief.Goal,
			PlanMarkdown: d.savedBrief.PlanMarkdown, AcceptanceCriteria: d.savedBrief.AcceptanceCriteria})
	case strings.HasPrefix(p, "/api/v1/briefs/"):
		json.NewEncoder(w).Encode(protocol.Brief{ID: "b-9", Title: "M3", Goal: "ship"})
	default:
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
	}
}

// invoke runs the CLI against the fake daemon with injected stdin.
func invoke(t *testing.T, d *cliDaemon, in string, args ...string) (string, string, int) {
	t.Helper()
	var out, errw strings.Builder
	full := append(args, "--url", d.URL)
	rc := runIO(full, strings.NewReader(in), &out, &errw)
	return out.String(), errw.String(), rc
}

// `spawn --wait --json` emits ONE JSON document {session, wait}; a
// non-wait JSON send emits a single doc too.
func TestSpawnAndSendJSONSingleDocument(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "", "session", "spawn", "--agent", "pi", "--wait", "--json")
	if rc != 0 {
		t.Fatalf("spawn rc=%d", rc)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output not one JSON doc: %q (%v)", out, err)
	}
	if doc["session"] == nil || doc["wait"] == nil {
		t.Fatalf("doc missing fields: %v", doc)
	}

	out, _, rc = invoke(t, d, "", "session", "send", "s-1", "hi", "--json")
	var sd map[string]any
	if rc != 0 || json.Unmarshal([]byte(out), &sd) != nil || sd["sent"] != true {
		t.Fatalf("send json rc=%d out=%q", rc, out)
	}
}

// `--token=` explicitly empty must NOT silently inherit
// AMATE_TOKEN — the request carries NO Authorization header;
// an omitted flag inherits the env token instead.
func TestEmptyTokenFlagOverridesEnv(t *testing.T) {
	d := newCLIDaemon(t)
	t.Setenv("AMATE_TOKEN", "envsecret")
	out, _, rc := invoke(t, d, "", "--token=", "session", "list")
	if rc != 0 || out == "" {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	lastAuth := d.auths[len(d.auths)-1]
	if lastAuth != "" {
		t.Fatalf("--token= sent Authorization %q", lastAuth)
	}
	// Flag omitted → env token IS inherited.
	_, _, rc = invoke(t, d, "", "session", "list")
	if rc != 0 {
		t.Fatal(rc)
	}
	lastAuth = d.auths[len(d.auths)-1]
	if lastAuth != "Bearer envsecret" {
		t.Fatalf("env token Authorization %q", lastAuth)
	}
}

// Shared flags before the verb, with a "--" terminator: the prompt
// after `--` arrives VERBATIM at the right daemon.
func TestSharedFlagsBeforeVerbAndDashDash(t *testing.T) {
	d := newCLIDaemon(t)
	_, _, rc := invokeArgs(t, "",
		"--json", "--url", d.URL, "session", "send", "s-1", "--", "--json")
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if len(d.prompts) != 1 || d.prompts[0].Message != "--json" {
		t.Fatalf("prompts %+v", d.prompts)
	}
}

func TestSessionList(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "", "session", "list")
	if rc != 0 || !strings.Contains(out, "s-1") || !strings.Contains(out, "pi @ repo") {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	// --json emits parseable JSON.
	out, _, rc = invoke(t, d, "", "session", "list", "--json")
	if rc != 0 {
		t.Fatalf("json rc=%d", rc)
	}
	var got []protocol.SessionInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
		t.Fatalf("json out=%q err=%v", out, err)
	}
}

func TestSessionSpawnValidatesBeforeRequest(t *testing.T) {
	d := newCLIDaemon(t)
	if _, _, rc := invoke(t, d, "", "session", "spawn", "--agent", "unknown-agent"); rc != 2 {
		t.Fatalf("bad agent rc=%d", rc)
	}
	if _, _, rc := invoke(t, d, "", "session", "spawn", "--agent", "pi", "--approval", "maybe"); rc != 2 {
		t.Fatalf("bad approval rc=%d", rc)
	}
	// An explicit --approval= is NOT the enum — error before create.
	if _, _, rc := invoke(t, d, "", "session", "spawn", "--agent", "pi", "--approval="); rc != 2 {
		t.Fatalf("empty approval rc=%d", rc)
	}
	if len(d.seen) != 0 {
		t.Fatalf("validation made requests: %v", d.seen)
	}
}

func TestSessionSpawnFull(t *testing.T) {
	d := newCLIDaemon(t)
	t.Setenv("AMATE_SESSION_ID", "parent-7")
	out, _, rc := invoke(t, d, "", "session", "spawn",
		"--agent", "agy", "--name", "n1", "--cwd", "/repo",
		"--worktree", "feat", "--from", "main", "--brief", "b-9",
		"--approval", "manual", "--prompt", "do it")
	if rc != 0 || !strings.Contains(out, "s-2") {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	if d.created.Agent != protocol.AgentAgy || d.created.WorktreeBranch != "feat" ||
		d.created.BaseRef != "main" || d.created.BriefID != "b-9" ||
		d.created.ParentSessionID != "parent-7" || d.created.ApprovalMode != protocol.ApprovalManual {
		t.Fatalf("create req %+v", d.created)
	}
	if len(d.prompts) != 1 || d.prompts[0].Message != "do it" {
		t.Fatalf("prompts %v", d.prompts)
	}
}

// An explicit --parent beats AMATE_SESSION_ID — including
// `--parent=` which detaches the child entirely.
func TestSessionSpawnParentFlagWins(t *testing.T) {
	d := newCLIDaemon(t)
	t.Setenv("AMATE_SESSION_ID", "env-parent")
	invoke(t, d, "", "session", "spawn", "--agent", "pi", "--parent", "cli-parent")
	if d.created.ParentSessionID != "cli-parent" {
		t.Fatalf("parent %q", d.created.ParentSessionID)
	}
	d2 := newCLIDaemon(t)
	invoke(t, d2, "", "session", "spawn", "--agent", "pi", "--parent=")
	if d2.created.ParentSessionID != "" {
		t.Fatalf("--parent= inherited %q", d2.created.ParentSessionID)
	}
}

func TestSessionSpawnWaitAndStdin(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "typed via stdin", "session", "spawn",
		"--agent", "pi", "--prompt", "-", "--wait", "--timeout", "5000")
	if rc != 0 {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	if len(d.prompts) != 1 || d.prompts[0].Message != "typed via stdin" {
		t.Fatalf("prompts %v", d.prompts)
	}
	if !strings.Contains(strings.Join(d.seen, "|"), "POST /api/v1/sessions/s-2/wait") {
		t.Fatalf("wait not called: %v", d.seen)
	}
	// Unsettled wait → rc 3.
	d.waitRes.Settled = false
	_, _, rc = invoke(t, d, "", "session", "wait", "s-1", "--timeout", "10")
	if rc != 3 {
		t.Fatalf("unsettled wait rc=%d", rc)
	}
}

func TestSessionSendAndWait(t *testing.T) {
	d := newCLIDaemon(t)
	if _, _, rc := invoke(t, d, "", "session", "send", "s-1", "go on", "--steer"); rc != 0 {
		t.Fatalf("send rc=%d", rc)
	}
	if len(d.prompts) != 1 || d.prompts[0].Message != "go on" || !d.prompts[0].Steer {
		t.Fatalf("prompts %+v", d.prompts)
	}
	out, _, rc := invoke(t, d, "", "session", "wait", "s-1", "--timeout", "1")
	if rc != 0 || !strings.Contains(out, "done") {
		t.Fatalf("wait rc=%d out=%q", rc, out)
	}
	if _, _, rc := invoke(t, d, "", "session", "send", "s-1"); rc != 2 {
		t.Fatalf("missing prompt rc=%d", rc)
	}
}

func TestSessionReadModes(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "", "session", "read", "s-1")
	if rc != 0 || !strings.Contains(out, "answer") || !strings.Contains(out, "read") ||
		!strings.Contains(out, "+3/-1") {
		t.Fatalf("summary rc=%d out=%q", rc, out)
	}
	out, _, rc = invoke(t, d, "", "session", "read", "s-1", "--mode", "diff")
	if rc != 0 || !strings.Contains(out, "modified main.go") {
		t.Fatalf("diff rc=%d out=%q", rc, out)
	}
	out, _, rc = invoke(t, d, "", "session", "read", "s-1", "--mode", "full", "--after-seq", "2")
	if rc != 0 || strings.Count(strings.TrimSpace(out), "\n") != 3 {
		t.Fatalf("full rc=%d out=%q", rc, out)
	}
	if !strings.Contains(d.seen[len(d.seen)-1], "after_seq=2") {
		t.Fatalf("after_seq not passed: %v", d.seen)
	}
	if _, _, rc := invoke(t, d, "", "session", "read", "s-1", "--mode", "bogus"); rc != 2 {
		t.Fatalf("bad mode rc=%d", rc)
	}
}

func TestSessionStop(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "", "session", "stop", "s-1")
	if rc != 0 || !strings.Contains(out, "stopped s-1") {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	if !strings.Contains(strings.Join(d.seen, "|"), "DELETE /api/v1/sessions/s-1") {
		t.Fatalf("seen %v", d.seen)
	}
}

func TestBriefSaveGetList(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "# plan doc", "brief", "save",
		"--title", "M3", "--goal", "ship", "--plan-file", "-",
		"--criteria", "a", "--criteria", "b")
	if rc != 0 || !strings.Contains(out, "b-9") {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
	if d.savedBrief.Title != "M3" || d.savedBrief.PlanMarkdown != "# plan doc" ||
		len(d.savedBrief.AcceptanceCriteria) != 2 {
		t.Fatalf("brief %+v", d.savedBrief)
	}
	out, _, rc = invoke(t, d, "", "brief", "get", "b-9")
	if rc != 0 || !strings.Contains(out, "goal: ship") {
		t.Fatalf("get rc=%d out=%q", rc, out)
	}
	d.briefs = []protocol.Brief{{ID: "b-1", Title: "one"}, {ID: "b-2", Title: "two"}}
	out, _, rc = invoke(t, d, "", "brief", "list")
	if rc != 0 || !strings.Contains(out, "b-1") || !strings.Contains(out, "two") {
		t.Fatalf("list rc=%d out=%q", rc, out)
	}
	// --title required, mutually exclusive plan flags rejected.
	if _, _, rc := invoke(t, d, "", "brief", "save"); rc != 2 {
		t.Fatalf("missing title rc=%d", rc)
	}
	if _, _, rc := invoke(t, d, "", "brief", "save", "--title", "x", "--plan", "p", "--plan-file", "f"); rc != 2 {
		t.Fatalf("plan conflict rc=%d", rc)
	}
}

func TestNeedsYouAndApprove(t *testing.T) {
	d := newCLIDaemon(t)
	out, _, rc := invoke(t, d, "", "needs-you")
	// Human output carries the request ID for `amate approve`.
	if rc != 0 || !strings.Contains(out, "s-1") || !strings.Contains(out, "ap-1") {
		t.Fatalf("needs-you rc=%d out=%q", rc, out)
	}
	// Bare approve (no decision) MUST be a usage error — no
	// accidental approvals.
	if _, _, rc := invoke(t, d, "", "approve", "ap-x"); rc != 2 {
		t.Fatalf("bare approve rc=%d want 2", rc)
	}
	out, _, rc = invoke(t, d, "", "approve", "ap-1", "--deny", "--reason", "no")
	if rc != 0 || !strings.Contains(out, "resolved") {
		t.Fatalf("approve rc=%d out=%q", rc, out)
	}
	if len(d.resolved) != 1 || d.resolved[0].Allow || d.resolved[0].Reason != "no" {
		t.Fatalf("resolved %+v", d.resolved)
	}
	_, _, rc = invoke(t, d, "", "approve", "ap-2", "--allow", "--deny")
	if rc != 2 {
		t.Fatalf("conflict rc=%d", rc)
	}
	_, _, rc = invoke(t, d, "", "approve", "ap-3", "--value", "B")
	if rc != 0 || !d.resolved[1].Allow || d.resolved[1].Value != "B" {
		t.Fatalf("select approve rc=%d %+v", rc, d.resolved)
	}
	// Stray positionals on list commands are usage errors.
	for _, c := range [][]string{
		{"session", "list", "extra"},
		{"brief", "list", "extra"},
		{"needs-you", "extra"},
	} {
		if _, _, rc := invoke(t, d, "", c...); rc != 2 {
			t.Fatalf("%v rc=%d want 2", c, rc)
		}
	}
	// Shared flags BEFORE the command work identically.
	out, _, rc = invoke(t, d, "", "--json", "session", "list")
	if rc != 0 {
		t.Fatalf("flags-first list rc=%d out=%q", rc, out)
	}
	var ls []protocol.SessionInfo
	if err := json.Unmarshal([]byte(out), &ls); err != nil || len(ls) != 1 {
		t.Fatalf("flags-first list json out=%q err=%v", out, err)
	}
	// An explicitly empty --prompt errors BEFORE create.
	before := len(d.bodies)
	_, _, rc = invoke(t, d, "", "session", "spawn", "--agent", "pi", "--prompt", "   ")
	if rc != 2 || len(d.bodies) != before {
		t.Fatalf("empty prompt rc=%d requests +%d", rc, len(d.bodies)-before)
	}
}

// When the prompt POST fails AFTER create, the session ID still
// lands on stderr (even in --json mode).
func TestSpawnPromptFailureKeepsID(t *testing.T) {
	d := newCLIDaemon(t)
	d.failPrompt = true
	out, errw, rc := invoke(t, d, "", "session", "spawn", "--agent", "pi",
		"--prompt", "do it", "--json")
	if rc != 1 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, errw)
	}
	if !strings.Contains(errw, "s-2") {
		t.Fatalf("stderr missing session id: %q", errw)
	}
	// wait failure likewise.
	d.failPrompt, d.failWait = false, true
	out, errw, rc = invoke(t, d, "", "session", "spawn", "--agent", "pi",
		"--wait", "--json")
	if rc != 1 || !strings.Contains(errw, "s-2") {
		t.Fatalf("wait fail rc=%d out=%q err=%q", rc, out, errw)
	}
}

// approve validation happens BEFORE any HTTP request: conflicts and
// blank decisions leave the fake daemon untouched.
func TestApproveValidationNoRequest(t *testing.T) {
	d := newCLIDaemon(t)
	for _, args := range [][]string{
		{"approve", "ap-1", "--deny", "--value", "x"},
		{"approve", "ap-1", "--cancel", "--value="},
		{"approve", "ap-1", "--value", "   "},
		{"approve", "ap-1"},
	} {
		before := len(d.resolved)
		_, _, rc := invoke(t, d, "", args...)
		if rc != 2 || len(d.resolved) != before {
			t.Fatalf("%v rc=%d resolved +%d", args, rc, len(d.resolved)-before)
		}
	}
}

func TestCLIErrorPaths(t *testing.T) {
	d := newCLIDaemon(t)
	if _, errw, rc := invoke(t, d, "", "session", "bogus"); rc != 2 {
		t.Fatalf("unknown sub rc=%d", rc)
	} else if !strings.Contains(errw, "unknown subcommand") {
		t.Fatalf("err %q", errw)
	}
	if _, _, rc := invoke(t, d, "", "session", "list", "--nope"); rc != 2 {
		t.Fatalf("unknown flag rc=%d", rc)
	}
	// Unreachable daemon → rc 1.
	var out, errw strings.Builder
	rc := runIO([]string{"session", "list", "--url", "http://127.0.0.1:9"},
		strings.NewReader(""), &out, &errw)
	if rc != 1 || !strings.Contains(errw.String(), "amate session list") {
		t.Fatalf("unreachable rc=%d err=%q", rc, errw.String())
	}
}

// A successful `session list --json` whose stdout write fails returns
// 1 at the runIO boundary instead of a silent success.
func TestSessionListJSONFailedStdoutWrite(t *testing.T) {
	d := newCLIDaemon(t)
	var errw strings.Builder
	rc := runIO([]string{"session", "list", "--json", "--url", d.URL},
		strings.NewReader(""), failWriter{}, &errw)
	if rc != 1 {
		t.Fatalf("session list --json with broken stdout: rc=%d, want 1", rc)
	}
}

// A failed STDERR write must not mask the usage-error exit code 2
// (the boundary only upgrades rc==0 → 1).
func TestFailedStderrWritePreservesUsageError(t *testing.T) {
	var out strings.Builder
	rc := runIO([]string{"bogus-cmd"}, strings.NewReader(""),
		&out, failWriter{})
	if rc != 2 {
		t.Fatalf("unknown cmd with broken stderr: rc=%d, want 2", rc)
	}
}

// Pending wait keeps exit code 3 even when the settle-status write
// fails (3 must not be overwritten by the boundary check).
func TestFailedWritePreservesPendingWait(t *testing.T) {
	d := newCLIDaemon(t)
	d.waitRes = protocol.WaitResponse{SessionID: "s-1", Status: protocol.StatusRunning, Settled: false}
	var errw strings.Builder
	rc := runIO([]string{"session", "wait", "s-1", "--timeout", "50", "--url", d.URL},
		strings.NewReader(""), failWriter{}, &errw)
	if rc != 3 {
		t.Fatalf("pending wait with broken stdout: rc=%d, want 3", rc)
	}
}
