//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"amate/internal/client"
	"amate/internal/protocol"
)

func rawStatus(t *testing.T, method, url, token string, body any) int {
	t.Helper()
	var rdr io.Reader = http.NoBody
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// TestQueueForkAndApprovalHTTPClient drives the Node 1 HTTP routes
// through the real client, including status-code mappings for invalid
// bodies, full queues, unknown fork points and missing sessions.
func TestQueueForkAndApprovalHTTPClient(t *testing.T) {
	const token = "queue-token"
	var rts []*queueTestRuntime
	m, st := newQueueManager(t, t.TempDir(), &rts)
	ts := httptest.NewServer(NewServer(m, token).Handler())
	t.Cleanup(func() {
		ts.Close()
		m.Close(context.Background())
	})
	ctx := context.Background()
	cl := client.New(ts.URL, token)

	info, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: t.TempDir(), Name: "http-queue",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFor(t, m, info.ID)
	rt.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})

	item, err := cl.EnqueuePrompt(ctx, info.ID, protocol.QueuePromptRequest{Message: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if item.ID == "" || item.Message != "first" {
		t.Fatalf("enqueued item = %+v", item)
	}
	if err := cl.EditQueuedMessage(ctx, info.ID, item.ID, "first edited"); err != nil {
		t.Fatal(err)
	}
	got, err := cl.GetSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Queue) != 1 || got.Queue[0].Message != "first edited" {
		t.Fatalf("queue after edit = %+v", got.Queue)
	}
	if err := cl.PauseQueue(ctx, info.ID, true, "hold"); err != nil {
		t.Fatal(err)
	}
	got, err = cl.GetSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.QueuePaused || got.QueuePausedReason != "hold" {
		t.Fatalf("paused state = %v/%q", got.QueuePaused, got.QueuePausedReason)
	}
	if err := cl.RemoveQueuedMessage(ctx, info.ID, item.ID); err != nil {
		t.Fatal(err)
	}
	if err := cl.RemoveQueuedMessage(ctx, info.ID, item.ID); err == nil {
		t.Fatal("removing unknown item should fail")
	}
	if err := cl.PauseQueue(ctx, info.ID, false, ""); err != nil {
		t.Fatal(err)
	}

	// Error status mappings: 400 invalid/unknown/full, 404 missing session.
	base := ts.URL + "/api/v1"
	if code := rawStatus(t, http.MethodPost, base+"/sessions/"+info.ID+"/queue", token,
		protocol.QueuePromptRequest{Message: "  "}); code != http.StatusBadRequest {
		t.Fatalf("empty enqueue status = %d", code)
	}
	if code := rawStatus(t, http.MethodDelete, base+"/sessions/"+info.ID+"/queue/nope", token, nil); code != http.StatusBadRequest {
		t.Fatalf("unknown queue delete status = %d", code)
	}
	if code := rawStatus(t, http.MethodPost, base+"/sessions/missing/queue", token,
		protocol.QueuePromptRequest{Message: "hello"}); code != http.StatusNotFound {
		t.Fatalf("missing session enqueue status = %d", code)
	}
	for i := range maxQueuedMessages {
		if _, err := cl.EnqueuePrompt(ctx, info.ID, protocol.QueuePromptRequest{Message: "q"}); err != nil {
			t.Fatalf("fill queue %d: %v", i, err)
		}
	}
	if code := rawStatus(t, http.MethodPost, base+"/sessions/"+info.ID+"/queue", token,
		protocol.QueuePromptRequest{Message: "overflow"}); code != http.StatusBadRequest {
		t.Fatalf("full queue status = %d", code)
	}

	// Fork through the client: source gets a user.message, then fork
	// with replaced text creates a new session with the parent link.
	if err := cl.SendPrompt(ctx, info.ID, "original prompt", false); err != nil {
		t.Fatal(err)
	}
	evs, err := st.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var userSeq int64
	for _, ev := range evs {
		if ev.Type == protocol.EventUserMessage {
			userSeq = ev.Seq
		}
	}
	if userSeq == 0 {
		t.Fatal("no user.message persisted")
	}
	forked, err := cl.ForkSession(ctx, info.ID, protocol.ForkSessionRequest{
		Seq: userSeq, Message: "forked prompt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if forked.ParentSessionID != info.ID {
		t.Fatalf("fork parent = %q", forked.ParentSessionID)
	}
	if p := latestRuntime(t, rts).promptList(); len(p) != 1 || p[0] != "forked prompt" {
		t.Fatalf("fork runtime prompts = %v", p)
	}
	if code := rawStatus(t, http.MethodPost, base+"/sessions/"+info.ID+"/fork", token,
		protocol.ForkSessionRequest{Seq: 999999}); code != http.StatusBadRequest {
		t.Fatalf("unknown fork seq status = %d", code)
	}

	// Form validation over HTTP: invalid answers return 400 and keep the
	// request pending; valid answers reach the runtime.
	rt.sink(protocol.Event{
		Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "http-form", SessionID: info.ID, Kind: protocol.ApprovalForm, Title: "Form",
			Fields: []protocol.FormField{
				{ID: "name", Prompt: "Name", Kind: protocol.FormFieldText, Required: true},
				{ID: "count", Prompt: "Count", Kind: protocol.FormFieldNumber, Required: true},
				{ID: "target", Prompt: "Target", Kind: protocol.FormFieldSelect,
					Options: []string{"staging", "prod"}, Required: true},
				{ID: "confirm", Prompt: "Confirm", Kind: protocol.FormFieldConfirm, Required: true},
			},
		},
	})
	waitFor(t, "http form pending", func() bool { return len(m.NeedsYou()) == 1 })
	if code := rawStatus(t, http.MethodPost, base+"/approvals/http-form", token,
		protocol.ResolveApprovalRequest{Allow: true, Answers: []protocol.FormAnswer{
			{FieldID: "name", Value: "v1"},
		}}); code != http.StatusBadRequest {
		t.Fatalf("invalid form status = %d", code)
	}
	if len(m.NeedsYou()) != 1 {
		t.Fatal("invalid form must keep pending request")
	}
	err = cl.ResolveApproval(ctx, "http-form", protocol.ResolveApprovalRequest{
		Allow: true,
		Answers: []protocol.FormAnswer{
			{FieldID: "name", Value: "v1"},
			{FieldID: "count", Value: "3"},
			{FieldID: "target", Selected: []string{"prod"}},
			{FieldID: "confirm", Value: "yes"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "http form resolved", func() bool { return len(m.NeedsYou()) == 0 })
	res := rt.resolvedList()
	if len(res) != 1 || !res[0].Allow || len(res[0].Answers) != 4 ||
		res[0].Answers[2].Value != "prod" || res[0].Answers[3].Value != "true" {
		t.Fatalf("http form decision = %+v", res)
	}

	// Tool permission: deny reason and session-scoped approval reach the
	// runtime and scope auto-approval work through HTTP.
	toolReq := func(id string) {
		rt.sink(protocol.Event{
			Type: protocol.EventApprovalRequested,
			Approval: &protocol.ApprovalRequest{
				ID: id, SessionID: info.ID, Kind: protocol.ApprovalToolPermission,
				ToolName: "shell", Title: "Allow shell?",
			},
		})
	}
	toolReq("http-tool-1")
	waitFor(t, "http tool-1 pending", func() bool { return len(m.NeedsYou()) == 1 })
	if err := cl.ResolveApproval(ctx, "http-tool-1", protocol.ResolveApprovalRequest{
		Allow: false, Reason: "unsafe command",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "http tool-1 resolved", func() bool { return len(m.NeedsYou()) == 0 })
	res = rt.resolvedList()
	if res[1].Allow || res[1].Reason != "unsafe command" {
		t.Fatalf("deny decision = %+v", res[1])
	}
	toolReq("http-tool-2")
	waitFor(t, "http tool-2 pending", func() bool { return len(m.NeedsYou()) == 1 })
	if err := cl.ResolveApproval(ctx, "http-tool-2", protocol.ResolveApprovalRequest{
		Allow: true, Scope: "session",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "http tool-2 resolved", func() bool { return len(m.NeedsYou()) == 0 })
	toolReq("http-tool-3")
	waitFor(t, "http tool-3 auto-resolved", func() bool {
		return len(rt.resolvedList()) == 4 && len(m.NeedsYou()) == 0
	})
	auto := rt.resolvedList()[3]
	if auto.RequestID != "http-tool-3" || !auto.Allow || auto.Scope != "session" {
		t.Fatalf("auto-approved decision = %+v", auto)
	}
}
