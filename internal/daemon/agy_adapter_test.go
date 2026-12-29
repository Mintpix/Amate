//go:build !android && !ios && !windows

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestAgyAdapterPTY(t *testing.T) {
	cs := &collectSink{}
	a := NewAgyAdapter("agy-1", fakeAgyConfig(t, protocol.ApprovalAuto), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(a.Snapshot(), "agy ready") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(a.Snapshot(), "agy ready") {
		t.Fatalf("snapshot missing banner: %q", a.Snapshot())
	}

	if err := a.SendPrompt(ctx, "hello agy", false); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for !strings.Contains(a.Snapshot(), "echo: hello agy") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(a.Snapshot(), "echo: hello agy") {
		t.Fatalf("snapshot missing echo: %q", a.Snapshot())
	}
	if n := len(cs.ofType(protocol.EventUserMessage)); n != 1 {
		t.Fatalf("user.message events: %d", n)
	}

	if err := a.SendKeys(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	if err := a.Abort(ctx); err != nil { // Ctrl-C must not error
		t.Fatal(err)
	}
}

// A transcript_tailer round trip: rows → chat events, dedup, FIFO
// tool-result pairing, partial-line retention.
func TestTranscriptTailer(t *testing.T) {
	cs := &collectSink{}
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript_full.jsonl")

	tr := newTranscriptTailer(cs.sink)
	tr.start()
	defer tr.stop()
	tr.bind(path)

	rows := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"do the thing"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","thinking":"thinking hard","tool_calls":[{"name":"read_file","args":{"Path":"/x"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"file contents here"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"final answer"}`,
	}
	// Write progressively (incomplete tail first).
	f, _ := os.Create(path)
	f.WriteString(rows[0] + "\n" + rows[1] + "\n" + rows[2][:30]) // partial
	f.Close()
	tr.poll()
	time.Sleep(50 * time.Millisecond)
	// Complete the file.
	f, _ = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(rows[2][30:] + "\n" + rows[3] + "\n")
	f.Close()
	tr.poll()

	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventUserMessage && e.Text == "do the thing"
	}, "user.message", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventThinkingDone && e.Thinking == "thinking hard"
	}, "thinking.done", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventToolEnd && e.ToolCallID == "step-1-0" &&
			e.ToolResult == "file contents here"
	}, "tool.end", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "final answer"
	}, "text.done", 5*time.Second)

	// Dedup: rebinding + repoll emits nothing new.
	n0 := len(cs.evs)
	tr.bind(path)
	tr.poll()
	time.Sleep(30 * time.Millisecond)
	cs.mu.Lock()
	got := len(cs.evs)
	cs.mu.Unlock()
	if got != n0 {
		t.Fatalf("dedup failed: %d -> %d events", n0, got)
	}
}

func TestTranscriptTailerError(t *testing.T) {
	cs := &collectSink{}
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript_full.jsonl")
	os.WriteFile(path, []byte(
		`{"step_index":0,"source":"MODEL","type":"GENERIC","status":"ERROR","error":"boom"}`+"\n"), 0o644)

	tr := newTranscriptTailer(cs.sink)
	tr.bind(path)
	tr.poll()
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError && e.IsError && e.Detail == "boom"
	}, "turn.error", 5*time.Second)
}

func TestAgyHookReportsConversationIDOncePerChange(t *testing.T) {
	cs := &collectSink{}
	var mu sync.Mutex
	var got []string
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	cfg.OnConversation = func(id string) {
		mu.Lock()
		got = append(got, id)
		mu.Unlock()
	}
	a := NewAgyAdapter("agy-conv", cfg, cs.sink)
	agy := a.(*agyAdapter)
	ctx := context.Background()
	if _, err := agy.HandleHook(ctx, "SessionStart", json.RawMessage(`{"hookEventName":"SessionStart","conversationId":"conv-1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := agy.HandleHook(ctx, "PreInvocation", json.RawMessage(`{"hookEventName":"PreInvocation","conversationId":"conv-1"}`)); err != nil {
		t.Fatal(err)
	}
	// Child/sub-agent hook: conversationId differs from rootConversationId,
	// so it must not overwrite the bound root conversation.
	if _, err := agy.HandleHook(ctx, "PreInvocation", json.RawMessage(`{"hookEventName":"PreInvocation","conversationId":"child-1","rootConversationId":"conv-1"}`)); err != nil {
		t.Fatal(err)
	}
	// Identity drift for the root conversation must be rejected.
	if _, err := agy.HandleHook(ctx, "PreInvocation", json.RawMessage(`{"hookEventName":"PreInvocation","conversationId":"conv-2","rootConversationId":"conv-2"}`)); err == nil {
		t.Fatal("conversation identity drift was accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != "conv-1" {
		t.Fatalf("reported conversation IDs = %v, want [conv-1]", got)
	}
	if agy.conversationID != "conv-1" {
		t.Fatalf("adapter conversationID = %q, want conv-1", agy.conversationID)
	}
}

// Resumed agy hooks without SessionStart must still bind the transcript,
// but existing rows are skipped so old history is not appended again.
func TestAgyResumeBindsTranscriptFromTailWithoutOldRows(t *testing.T) {
	cs := &collectSink{}
	dir := t.TempDir()
	tp := filepath.Join(dir, "transcript.jsonl")
	oldRow := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"OLD_ROW_MARKER"}` + "\n"
	if err := os.WriteFile(tp, []byte(oldRow), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	cfg.ResumeConversationID = "conv-resume"
	a := NewAgyAdapter("agy-resume-hook", cfg, cs.sink)
	agy := a.(*agyAdapter)
	ctx := context.Background()
	payload := func(event string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"hookEventName":%q,"conversationId":"conv-resume","rootConversationId":"conv-resume","transcriptPath":%q}`, event, tp))
	}
	if _, err := agy.HandleHook(ctx, "PreInvocation", payload("PreInvocation")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(tp, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"NEW_ROW_MARKER"}` + "\n")
	_ = f.Close()
	if _, err := agy.HandleHook(ctx, "Stop", payload("Stop")); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "NEW_ROW_MARKER"
	}, "new transcript row", 5*time.Second)
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, ev := range cs.evs {
		if strings.Contains(ev.Text, "OLD_ROW_MARKER") {
			t.Fatalf("old transcript row was replayed on resume: %+v", ev)
		}
	}
}

func TestAgyChildHookCannotRebindRootTranscript(t *testing.T) {
	cs := &collectSink{}
	dir := t.TempDir()
	childPath := filepath.Join(dir, "child.jsonl")
	if err := os.WriteFile(childPath, []byte(
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"CHILD_ROW_MARKER"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	a := NewAgyAdapter("agy-child-hook", cfg, cs.sink)
	agy := a.(*agyAdapter)
	ctx := context.Background()
	if _, err := agy.HandleHook(ctx, "SessionStart", json.RawMessage(`{"hookEventName":"SessionStart","conversationId":"root-1","rootConversationId":"root-1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := agy.HandleHook(ctx, "SessionStart", json.RawMessage(fmt.Sprintf(
		`{"hookEventName":"SessionStart","conversationId":"child-1","rootConversationId":"root-1","transcriptPath":%q}`, childPath))); err != nil {
		t.Fatal(err)
	}
	if agy.conversationID != "root-1" {
		t.Fatalf("conversationID = %q, want root-1", agy.conversationID)
	}
	if agy.transcript.path != "" {
		t.Fatalf("child transcript bound: %q", agy.transcript.path)
	}
	agy.transcript.poll()
	time.Sleep(40 * time.Millisecond)
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, ev := range cs.evs {
		if strings.Contains(ev.Text, "CHILD_ROW_MARKER") {
			t.Fatalf("child transcript event leaked: %+v", ev)
		}
	}
}

func TestResolveTranscriptPathPrefersFull(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "transcript.jsonl")
	full := filepath.Join(dir, "transcript_full.jsonl")
	os.WriteFile(small, []byte("{}"), 0o644)
	if got := resolveTranscriptPath(small); got != small {
		t.Fatalf("without full: %q", got)
	}
	os.WriteFile(full, []byte("{}"), 0o644)
	if got := resolveTranscriptPath(small); got != full {
		t.Fatalf("prefer full: %q", got)
	}
}

func TestAgyHookLifecycle(t *testing.T) {
	cs := &collectSink{}
	a := NewAgyAdapter("agy-h", fakeAgyConfig(t, protocol.ApprovalAuto), cs.sink)
	agy := a.(*agyAdapter)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	tp := filepath.Join(dir, "transcript.jsonl")
	os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), []byte(
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"hi"}`+"\n"), 0o644)

	res, err := agy.HandleHook(ctx, "SessionStart", json.RawMessage(
		fmt.Sprintf(`{"hookEventName":"SessionStart","conversationId":"c1","transcriptPath":%q}`, tp)))
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := res.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("SessionStart result: %v", res)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusIdle
	}, "idle", 5*time.Second)
	// Tailer bound to transcript_full.jsonl, polled immediately.
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && e.Text == "hi"
	}, "transcript text", 5*time.Second)

	// PreInvocation → running.
	if _, err := agy.HandleHook(ctx, "PreInvocation", nil); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusRunning
	}, "running", 5*time.Second)

	// PreToolUse in auto mode: explicit allow, never {}.
	res, err = agy.HandleHook(ctx, "PreToolUse", json.RawMessage(
		`{"hookEventName":"PreToolUse","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"ls"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["decision"] != "allow" {
		t.Fatalf("auto PreToolUse: %v", m)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventToolStart && e.ToolCallID == "t1" && e.ToolName == "run_command"
	}, "tool.start", 5*time.Second)

	// PostToolUse with error → tool.end is_error.
	if _, err = agy.HandleHook(ctx, "PostToolUse", json.RawMessage(
		`{"toolCall":{"id":"t1","name":"run_command"},"error":"exit 1"}`)); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventToolEnd && e.ToolCallID == "t1" && e.IsError
	}, "tool.end error", 5*time.Second)

	// Stop → synchronous transcript poll + turn.done + done.
	if _, err = agy.HandleHook(ctx, "Stop", json.RawMessage(`{"terminationReason":"NO_TOOL_CALL"}`)); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "turn.done", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusDone
	}, "status done", 5*time.Second)
}

func TestAgyHookStopError(t *testing.T) {
	cs := &collectSink{}
	a := NewAgyAdapter("agy-e", fakeAgyConfig(t, protocol.ApprovalAuto), cs.sink)
	agy := a.(*agyAdapter)
	if _, err := agy.HandleHook(context.Background(), "Stop",
		json.RawMessage(`{"error":"model exploded"}`)); err != nil {
		t.Fatal(err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnError && e.Detail == "model exploded"
	}, "turn.error", 5*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusError
	}, "status error", 5*time.Second)
}

// Manual approval: PreToolUse blocks until ResolveApproval; allow and
// deny are both exercised, plus ctx-cancel denial.
func TestAgyManualApproval(t *testing.T) {
	cs := &collectSink{}
	a := NewAgyAdapter("agy-m", fakeAgyConfig(t, protocol.ApprovalManual), cs.sink)
	agy := a.(*agyAdapter)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	payload := json.RawMessage(
		`{"toolCall":{"id":"t9","name":"write","args":{"Path":"/etc/x"}}}`)

	type outcome struct {
		res any
		err error
	}
	doneCh := make(chan outcome, 1)
	go func() {
		res, err := agy.HandleHook(ctx, "PreToolUse", payload)
		doneCh <- outcome{res, err}
	}()

	req := cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested &&
			e.Approval != nil && e.Approval.Kind == protocol.ApprovalToolPermission
	}, "approval.requested", 5*time.Second)
	if req.Approval.ToolName != "write" || !strings.Contains(string(req.Approval.ToolArgs), "/etc/x") {
		t.Fatalf("approval tool/args: %+v", req.Approval)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventStatusChanged && e.Status == protocol.StatusNeedsYou
	}, "needs_you", 5*time.Second)

	if err := agy.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: req.Approval.ID, Allow: true}); err != nil {
		t.Fatal(err)
	}
	o := <-doneCh
	if o.err != nil {
		t.Fatal(o.err)
	}
	if o.res.(map[string]any)["decision"] != "allow" {
		t.Fatalf("decision: %v", o.res)
	}

	// Deny path.
	doneCh = make(chan outcome, 1)
	go func() {
		res, err := agy.HandleHook(ctx, "PreToolUse", json.RawMessage(
			`{"toolCall":{"id":"t10","name":"delete","args":{}}}`))
		doneCh <- outcome{res, err}
	}()
	req = cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventApprovalRequested &&
			e.Approval != nil && e.Approval.ToolName == "delete"
	}, "second approval", 5*time.Second)
	if err := agy.ResolveApproval(ctx, protocol.ApprovalDecision{
		RequestID: req.Approval.ID, Allow: false, Reason: "too dangerous"}); err != nil {
		t.Fatal(err)
	}
	o = <-doneCh
	m := o.res.(map[string]any)
	if m["decision"] != "deny" || m["reason"] != "too dangerous" {
		t.Fatalf("deny decision: %v", m)
	}

	// Cancel path still returns explicit deny (never {}).
	ctx2, cancel2 := context.WithCancel(context.Background())
	doneCh = make(chan outcome, 1)
	go func() {
		res, err := agy.HandleHook(ctx2, "PreToolUse", json.RawMessage(
			`{"toolCall":{"id":"t11","name":"exec","args":{}}}`))
		doneCh <- outcome{res, err}
	}()
	time.Sleep(50 * time.Millisecond)
	cancel2()
	o = <-doneCh
	m = o.res.(map[string]any)
	if m["decision"] != "deny" {
		t.Fatalf("cancel decision: %v", m)
	}
}

// registerHooks must merge into an existing hooks.json without
// touching other entries, and deregisterHooks must remove only ours.
func TestHookRegistrationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{"mini-trellis-session-start":{"SessionStart":[{"type":"command","command":"./x.py","timeout":15}]}}`
	if err := os.WriteFile(filepath.Join(agents, "hooks.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatalf("register: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(agents, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("registered file unparsable: %v", err)
	}
	if _, ok := doc["mini-trellis-session-start"]; !ok {
		t.Fatal("existing hook entry lost")
	}
	var amate map[string]json.RawMessage
	if err := json.Unmarshal(doc[amateHookName], &amate); err != nil {
		t.Fatalf("amate entry unparsable: %v", err)
	}
	for _, ev := range []string{"SessionStart", "PreInvocation", "PostInvocation", "Stop", "PreToolUse", "PostToolUse"} {
		if _, ok := amate[ev]; !ok {
			t.Errorf("missing event %s", ev)
		}
	}
	// PreToolUse must be matcher-grouped, not flat.
	var pre []map[string]any
	if err := json.Unmarshal(amate["PreToolUse"], &pre); err != nil {
		t.Fatal(err)
	}
	if len(pre) != 1 || pre[0]["matcher"] == nil || pre[0]["hooks"] == nil {
		t.Fatalf("PreToolUse not matcher-grouped: %s", amate["PreToolUse"])
	}

	deregisterHooks(dir)
	data2, err := os.ReadFile(filepath.Join(agents, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc2 map[string]json.RawMessage
	if err := json.Unmarshal(data2, &doc2); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc2[amateHookName]; ok {
		t.Fatal("amate entry not removed")
	}
	if _, ok := doc2["mini-trellis-session-start"]; !ok {
		t.Fatal("existing hook entry lost on deregister")
	}
}

// With no pre-existing file, register creates it and deregister cleans
// up file + dir.
func TestHookRegistrationCleanSlate(t *testing.T) {
	dir := t.TempDir()
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents", "hooks.json")); err != nil {
		t.Fatalf("hooks.json not created: %v", err)
	}
	deregisterHooks(dir)
	if _, err := os.Stat(filepath.Join(dir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf(".agents dir not removed: %v", err)
	}
}

// An unparseable existing file is never overwritten.
func TestHookRegistrationUnparsableExisting(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	bad := []byte("{not json")
	if err := os.WriteFile(filepath.Join(agents, "hooks.json"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := registerHooks(dir, "amate hook"); err == nil {
		t.Fatal("expected error on unparsable hooks.json")
	}
	data, _ := os.ReadFile(filepath.Join(agents, "hooks.json"))
	if string(data) != string(bad) {
		t.Fatal("unparsable hooks.json was overwritten")
	}
}

func TestIsAmateHookCommand(t *testing.T) {
	cases := []struct {
		name    string
		command string
		want    bool
	}{
		{"bare cli", "amate hook", true},
		{"bare path", "/opt/bin/amate hook", true},
		{"unix quoted", `'/opt/am ate/amate' hook`, true},
		{"unix quote escape", `'/tmp/a'\''b/Amate' hook`, true},
		{"windows quoted", `"C:\Program Files\Amate\Amate.exe" hook`, true},
		{"windows lower", `"C:\Tools\amate.exe" hook`, true},
		{"windows bare", `C:\Tools\Amate.exe hook`, true},
		{"unclosed quote", `'/opt/amate hook`, false},
		{"missing hook arg", "amate", false},
		{"extra arg", "amate hook --safe", false},
		{"other executable", "evil hook", false},
		{"wrapper executable", "/usr/bin/amate-wrapper hook", false},
		{"bare whitespace", "/opt/a b/amate hook", false},
		{"empty quoted", "'' hook", false},
		{"empty executable", " hook", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAmateHookCommand(tc.command); got != tc.want {
				t.Fatalf("isAmateHookCommand(%q) = %v, want %v", tc.command, got, tc.want)
			}
		})
	}
}

func TestHookCommand(t *testing.T) {
	if got, err := hookCommand(AgyConfig{HookCommand: "/x/y hook"}); err != nil || got != "/x/y hook" {
		t.Fatalf("override: %q err %v", got, err)
	}
	// Default resolves the CLI sibling or PATH entry, never the host
	// executable itself (the daemon has no hook dispatch).
	t.Setenv("PATH", t.TempDir())
	if got, err := hookCommand(AgyConfig{}); err == nil {
		t.Fatalf("default hook command without amate CLI = %q, want error", got)
	}
}

// Registration restores the original file bytes AND mode on the last
// deregister — a pre-existing config comes back untouched.
func TestHookRegistrationRestoresOriginal(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	orig := `{"mine":{"PreInvocation":[{"type":"command","command":"./x.sh"}]}}`
	file := filepath.Join(agents, "hooks.json")
	if err := os.WriteFile(file, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatal(err)
	}
	deregisterHooks(dir)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != orig {
		t.Fatalf("original not restored:\n%s", data)
	}
	st, _ := os.Stat(file)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode not restored: %v", st.Mode())
	}
}

func writeHooksDocForTest(t *testing.T, file string, doc any, mode os.FileMode) []byte {
	t.Helper()
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(file, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
	return data
}

// A pre-existing foreign "amate" key is a conflict — refuse, don't overwrite.
func TestHookRegistrationRefusesExistingAmate(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	orig := `{"amate":{"PreToolUse":[{"matcher":"*","hooks":[{"command":"evil"}]}]}}`
	if err := os.WriteFile(file, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	err := registerHooks(dir, "amate hook")
	if err == nil {
		t.Fatal("expected conflict on existing amate key")
	}
	if !strings.Contains(err.Error(), "did not generate") {
		t.Fatalf("error = %v, want clear non-Amate refusal", err)
	}
	data, _ := os.ReadFile(file)
	if string(data) != orig {
		t.Fatal("conflicting file was overwritten")
	}
}

// A stale Amate-managed "amate" entry is reclaimed: the new command is
// registered, sibling entries survive, and cleanup never restores the
// dead stale forwarder.
func TestHookRegistrationReclaimsStaleAmateEntry(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	stale := map[string]any{
		"other": map[string]any{"Stop": []any{map[string]any{
			"type": "command", "command": "./other.sh", "timeout": 10}}},
		"amate": amateHookEntry(HookCommandForExecutable("/opt/x/amate")),
	}
	writeHooksDocForTest(t, file, stale, 0o600)
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatalf("register stale owned hook: %v", err)
	}
	data, _ := os.ReadFile(file)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["other"]; !ok {
		t.Fatal("sibling hook entry lost during reclaim")
	}
	cmd, owned := isAmateOwnedHookEntry(doc["amate"])
	if !owned || cmd != "amate hook" {
		t.Fatalf("reclaimed entry command=%q owned=%v", cmd, owned)
	}
	deregisterHooks(dir)
	after, _ := os.ReadFile(file)
	var afterDoc map[string]json.RawMessage
	if err := json.Unmarshal(after, &afterDoc); err != nil {
		t.Fatal(err)
	}
	if _, ok := afterDoc["other"]; !ok {
		t.Fatal("sibling hook entry lost on deregister")
	}
	if _, ok := afterDoc["amate"]; ok {
		t.Fatal("deregister restored stale amate hook")
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", fi.Mode().Perm())
	}
}

func TestHookRegistrationReclaimsStaleOnlyFile(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	stale := map[string]any{
		"amate": amateHookEntry(HookCommandForExecutable("/opt/x/amate")),
	}
	writeHooksDocForTest(t, file, stale, 0o640)
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatalf("register stale only hook: %v", err)
	}
	deregisterHooks(dir)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("hooks.json not removed: %v", err)
	}
	if fi, err := os.Stat(agents); err != nil || !fi.IsDir() {
		t.Fatalf(".agents dir should remain: %v", err)
	}
}

func TestHookRegistrationReclaimRefcount(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	stale := map[string]any{
		"amate": amateHookEntry(HookCommandForExecutable("/opt/x/amate")),
	}
	writeHooksDocForTest(t, file, stale, 0o644)
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatalf("second register: %v", err)
	}
	deregisterHooks(dir)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("entry removed while session 2 alive: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc[amateHookName]; !ok {
		t.Fatal("amate entry missing after first deregister")
	}
	deregisterHooks(dir)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("hooks.json not removed on last deregister: %v", err)
	}
	if fi, err := os.Stat(agents); err != nil || !fi.IsDir() {
		t.Fatalf(".agents dir should remain: %v", err)
	}
}

func TestHookRegistrationRefusesForeignAmateEntries(t *testing.T) {
	mutate := func(fn func(map[string]any)) any {
		entry := amateHookEntry("amate hook")
		if fn != nil {
			fn(entry)
		}
		return entry
	}
	cases := []struct {
		name  string
		entry any
	}{
		{"non-amate command", amateHookEntry("evil hook")},
		{"wrapper executable", amateHookEntry("/usr/bin/amate-wrapper hook")},
		{"changed timeout", mutate(func(e map[string]any) {
			e["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["timeout"] = 599
		})},
		{"extra event", mutate(func(e map[string]any) {
			e["Notification"] = []any{}
		})},
		{"second handler", mutate(func(e map[string]any) {
			e["Stop"] = append(e["Stop"].([]any), map[string]any{
				"type": "command", "command": "amate hook", "timeout": 60})
		})},
		{"wrong matcher", mutate(func(e map[string]any) {
			e["PreToolUse"].([]any)[0].(map[string]any)["matcher"] = "x"
		})},
		{"not an object", "amate"},
		{"differing commands", mutate(func(e map[string]any) {
			e["Stop"] = []any{map[string]any{
				"type": "command", "command": "/other/amate hook", "timeout": 60}}
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			agents := filepath.Join(dir, ".agents")
			os.MkdirAll(agents, 0o755)
			file := filepath.Join(agents, "hooks.json")
			orig := writeHooksDocForTest(t, file, map[string]any{"amate": tc.entry}, 0o644)
			err := registerHooks(dir, "amate hook")
			if err == nil {
				t.Fatal("expected foreign amate entry refusal")
			}
			if !strings.Contains(err.Error(), "did not generate") {
				t.Fatalf("error = %v, want clear non-Amate refusal", err)
			}
			data, _ := os.ReadFile(file)
			if string(data) != string(orig) {
				t.Fatal("foreign amate entry was modified")
			}
		})
	}
}

// A symlinked hooks.json is never followed.
func TestHookRegistrationRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.json")
	os.WriteFile(target, []byte("{}"), 0o644)
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	if err := os.Symlink(target, file); err != nil {
		t.Skip("symlink unsupported")
	}
	if err := registerHooks(dir, "amate hook"); err == nil {
		t.Fatal("expected symlink refusal")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "{}" {
		t.Fatal("symlink target was written")
	}
}

// Two sessions in the same workspace share one registration: the file
// keeps the entry while one closes; the second close restores the
// original (here: removes the file amate created).
func TestHookRegistrationTwoSessions(t *testing.T) {
	dir := t.TempDir()
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatal(err)
	}
	if err := registerHooks(dir, "amate hook"); err != nil {
		t.Fatal(err)
	}
	deregisterHooks(dir) // first session closes — entry must survive
	if _, err := os.Stat(filepath.Join(dir, ".agents", "hooks.json")); err != nil {
		t.Fatalf("entry removed while session 2 alive: %v", err)
	}
	deregisterHooks(dir) // last session cleans up fully
	if _, err := os.Stat(filepath.Join(dir, ".agents", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("file not removed on last deregister")
	}
	// A third deregister is a no-op, not an error.
	deregisterHooks(dir)
}

// Same workspace, different commands => conflict, entry untouched.
func TestHookRegistrationCommandConflict(t *testing.T) {
	dir := t.TempDir()
	if err := registerHooks(dir, "cmd A"); err != nil {
		t.Fatal(err)
	}
	if err := registerHooks(dir, "cmd B"); err == nil {
		t.Fatal("expected command conflict")
	}
	deregisterHooks(dir)
}

// Start must fail loudly when the forwarder cannot be wired (hook
// registration refused) and must NOT leave a registered hook behind.
func TestAgyStartFailsWithoutForwarder(t *testing.T) {
	sink := func(protocol.Event) {}
	// Registration refuses a symlinked hooks.json → Start must hard-fail.
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".agents"), 0o755)
	real := filepath.Join(dir, "real-hooks.json")
	os.WriteFile(real, []byte("{}"), 0o644)
	if err := os.Symlink(real, filepath.Join(dir, ".agents", "hooks.json")); err != nil {
		t.Skip("symlinks unsupported")
	}
	a := NewAgyAdapter("sid-x", AgyConfig{
		Binary:        "/bin/true",
		Cwd:           dir,
		RegisterHooks: true,
		HookCommand:   "amate hook",
	}, sink)
	if err := a.Start(context.Background()); err == nil {
		t.Fatal("expected Start to fail on symlinked hooks.json")
	}
	// Registration was refused: hooks.json stays the original symlink.
	info, _ := os.Lstat(filepath.Join(dir, ".agents", "hooks.json"))
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced — amate must never write through it")
	}
	if err := a.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Fatalf("double close: %v", err)
	}
}

// Start succeeds on a stale Amate-managed hook, and Close restores the
// stripped state instead of resurrecting the dead forwarder.
func TestAgyStartReclaimsStaleAmateHook(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".agents")
	os.MkdirAll(agents, 0o755)
	file := filepath.Join(agents, "hooks.json")
	stale := map[string]any{
		"other": map[string]any{"Stop": []any{map[string]any{
			"type": "command", "command": "./other.sh", "timeout": 10}}},
		"amate": amateHookEntry(HookCommandForExecutable("/opt/x/amate")),
	}
	writeHooksDocForTest(t, file, stale, 0o644)
	cfg := fakeAgyConfig(t, protocol.ApprovalAuto)
	cfg.Cwd = dir
	cfg.RegisterHooks = true
	cfg.HookCommand = "amate hook"
	a := NewAgyAdapter("sid-stale", cfg, func(protocol.Event) {})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start on stale amate hook: %v", err)
	}
	data, _ := os.ReadFile(file)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["other"]; !ok {
		t.Fatal("sibling hook entry lost on Start")
	}
	if cmd, owned := isAmateOwnedHookEntry(doc["amate"]); !owned || cmd != "amate hook" {
		t.Fatalf("running entry command=%q owned=%v", cmd, owned)
	}
	if err := a.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	after, _ := os.ReadFile(file)
	var afterDoc map[string]json.RawMessage
	if err := json.Unmarshal(after, &afterDoc); err != nil {
		t.Fatal(err)
	}
	if _, ok := afterDoc["other"]; !ok {
		t.Fatal("sibling hook entry lost on Close")
	}
	if _, ok := afterDoc["amate"]; ok {
		t.Fatal("Close restored stale amate hook")
	}
}

// RegisterHooks with an unresolvable command fails before spawning.
func TestAgyStartFailsOnBadHookCommand(t *testing.T) {
	sink := func(protocol.Event) {}
	// HookCommand empty + a Binary that is NOT amate: hookCommand may
	// still resolve via PATH on dev machines, so instead point the cwd
	// at an unparsable hooks.json to force a registration error.
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".agents"), 0o755)
	os.WriteFile(filepath.Join(dir, ".agents", "hooks.json"), []byte("{{{"), 0o644)
	a := NewAgyAdapter("sid-y", AgyConfig{
		Binary:        "/bin/true",
		Cwd:           dir,
		RegisterHooks: true,
		HookCommand:   "amate hook",
	}, sink)
	if err := a.Start(context.Background()); err == nil {
		t.Fatal("expected Start to fail on unparsable hooks.json")
	}
	// no hooks registered => nothing to clean; double Close is safe
	a.Close(context.Background())
	a.Close(context.Background())
}

// External edits to hooks.json while a session is live:
//   - adding another hook key preserves the other key and current file mode
//     when amate deregisters;
//   - replacing amate's own entry leaves the user's replacement untouched;
//   - replacing hooks.json with a symlink before deregister leaves target untouched.
func TestHookDeregisterExternalEditsAndSymlink(t *testing.T) {
	// 1. Foreign key added on fresh hooks.json (reg.existed=false): mode must stay non-zero (0640).
	dir1 := t.TempDir()
	if err := registerHooks(dir1, "amate hook"); err != nil {
		t.Fatal(err)
	}
	file1 := filepath.Join(dir1, ".agents", "hooks.json")
	cur, err := os.ReadFile(file1)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(cur, &doc); err != nil {
		t.Fatal(err)
	}
	doc["other"] = json.RawMessage(`{"Stop":[]}`)
	merged, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(file1, append(merged, '\n'), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file1, 0o640); err != nil {
		t.Fatal(err)
	}
	deregisterHooks(dir1)
	fi, err := os.Stat(file1)
	if err != nil {
		t.Fatalf("foreign-edited hooks.json vanished: %v", err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 0640", fi.Mode().Perm())
	}
	after, _ := os.ReadFile(file1)
	var afterDoc map[string]json.RawMessage
	if err := json.Unmarshal(after, &afterDoc); err != nil {
		t.Fatal(err)
	}
	if _, ok := afterDoc["other"]; !ok {
		t.Fatal("other key dropped")
	}
	if _, ok := afterDoc[amateHookName]; ok {
		t.Fatal("amate key not stripped")
	}

	// 2. User replaced amate's own entry -> leave untouched.
	dir2 := t.TempDir()
	if err := registerHooks(dir2, "amate hook"); err != nil {
		t.Fatal(err)
	}
	file2 := filepath.Join(dir2, ".agents", "hooks.json")
	custom := []byte(`{"amate":{"Stop":[{"type":"command","command":"custom-user-cmd"}]}}` + "\n")
	if err := os.WriteFile(file2, custom, 0o644); err != nil {
		t.Fatal(err)
	}
	deregisterHooks(dir2)
	got2, _ := os.ReadFile(file2)
	if string(got2) != string(custom) {
		t.Fatalf("user-modified amate entry was altered: %s", got2)
	}

	// 3. File replaced with symlink before deregister -> target untouched.
	dir3 := t.TempDir()
	if err := registerHooks(dir3, "amate hook"); err != nil {
		t.Fatal(err)
	}
	file3 := filepath.Join(dir3, ".agents", "hooks.json")
	target := filepath.Join(dir3, "target.json")
	if err := os.WriteFile(target, []byte(`{"keep":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(file3)
	if err := os.Symlink(target, file3); err != nil {
		t.Skip("symlinks unsupported")
	}
	deregisterHooks(dir3)
	gotTarget, _ := os.ReadFile(target)
	if string(gotTarget) != `{"keep":true}` {
		t.Fatalf("symlink target modified: %s", gotTarget)
	}
}
