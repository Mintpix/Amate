//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"
)

// lifecycleManager builds a real Manager + HTTP server on dir with the
// fake agent helpers, optionally owning the startup lease.
func lifecycleManager(t *testing.T, dir string, reconcile bool, onPiArgs func([]string)) (*httptest.Server, *Manager) {
	t.Helper()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		DaemonURL:            "http://daemon.test",
		ReconcileInterrupted: reconcile,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			if onPiArgs != nil {
				onPiArgs(append([]string(nil), cfg.Args...))
			}
			cfg.Binary = os.Args[0]
			cfg.Args = []string{"-test.run", "TestHelperPiRPC"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_PI=1")
			return NewPiAdapter(sid, cfg, sink)
		},
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			cfg.Binary = os.Args[0]
			cfg.Args = []string{"-test.run", "TestHelperAgyPTY"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_AGY=1")
			cfg.HookCommand = "amate hook"
			return NewAgyAdapter(sid, cfg, sink)
		},
	})
	ts := httptest.NewServer(NewServer(mgr, "").Handler())
	return ts, mgr
}

// waitConversationText polls the stored event log over real HTTP until
// a text event containing want is present.
func waitConversationText(t *testing.T, ctx context.Context, cli *client.Client, id, want string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := cli.Events(ctx, id, 0)
		if err == nil {
			for _, ev := range res.Events {
				if strings.Contains(ev.Text, want) {
					return len(res.Events)
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("event log never contained %q (last err %v)", want, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// A real daemon restart on the same data directory keeps the
// conversation visible, marks the interrupted turn, and resumes pi in
// place on the same session identity.
func TestLifecycleRestartPreservesConversation(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var createArgs []string
	ts1, mgr1 := lifecycleManager(t, dir, true, func(args []string) {
		createArgs = args
	})
	cli1 := client.New(ts1.URL, "")
	info, err := cli1.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: cwd, Name: "Restart me",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(createArgs, " "); !strings.Contains(got, "--session-id "+info.ID) {
		t.Fatalf("pi create args = %q, want --session-id %s", got, info.ID)
	}
	if err := cli1.SendPrompt(ctx, info.ID, "simple", false); err != nil {
		t.Fatal(err)
	}
	before := waitConversationText(t, ctx, cli1, info.ID, "reply via prompt")

	// Shut the first daemon down, then leave metadata exactly as an
	// abrupt kill would: still running with a pending reason.
	ts1.Close()
	mgr1.Close(ctx)
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	stale := info
	stale.Status = protocol.StatusRunning
	stale.NeedsYouReason = "approval"
	if err := store.SaveSession(stale); err != nil {
		t.Fatal(err)
	}

	var resumeArgs []string
	ts2, mgr2 := lifecycleManager(t, dir, true, func(args []string) {
		resumeArgs = args
	})
	cli2 := client.New(ts2.URL, "")

	got, err := cli2.GetSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != protocol.StatusStopped || !got.Interrupted || got.NeedsYouReason != "" {
		t.Fatalf("reconciled session = status %q interrupted %v reason %q",
			got.Status, got.Interrupted, got.NeedsYouReason)
	}
	convs, err := cli2.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range convs {
		if c.ID == info.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("conversation %s missing from durable list: %+v", info.ID, convs)
	}
	afterRestart := waitConversationText(t, ctx, cli2, info.ID, "reply via prompt")
	if afterRestart < before {
		t.Fatalf("persisted events shrank from %d to %d", before, afterRestart)
	}

	resumed, err := cli2.ResumeSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.ID != info.ID || resumed.Status != protocol.StatusIdle || resumed.Interrupted {
		t.Fatalf("resumed session = %+v", resumed)
	}
	if got := strings.Join(resumeArgs, " "); !strings.Contains(got, "--session-id "+info.ID) {
		t.Fatalf("pi resume args = %q, want --session-id %s", got, info.ID)
	}
	if err := cli2.SendPrompt(ctx, info.ID, "simple", false); err != nil {
		t.Fatal(err)
	}
	afterResume := waitConversationText(t, ctx, cli2, info.ID, "reply via prompt")
	if afterResume <= afterRestart {
		t.Fatalf("resumed turn added no events (%d -> %d)", afterRestart, afterResume)
	}
	// The next daemon restart must not treat the resumed session as
	// interrupted again once it was shut down cleanly.
	ts2.Close()
	mgr2.Close(ctx)
	ts3, mgr3 := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts3.Close()
		mgr3.Close(context.Background())
	}()
	if err := mgr3.LeaseError(); err != nil {
		t.Fatalf("lease not released on Close: %v", err)
	}
	cli3 := client.New(ts3.URL, "")
	got3, err := cli3.GetSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got3.Interrupted {
		t.Fatalf("cleanly stopped conversation marked interrupted: %+v", got3)
	}
}

// Two managers on one data directory never both own the lease: the
// second must not reconcile metadata while the first is alive, and
// must not remove the first manager's lease on Close.
func TestLifecycleSecondManagerRespectsLiveLease(t *testing.T) {
	dir := t.TempDir()
	ts1, mgr1 := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts1.Close()
		mgr1.Close(context.Background())
	}()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	live := protocol.SessionInfo{
		ID: "s-live-1", Name: "Owned by first daemon",
		Agent: protocol.AgentPi, Cwd: dir,
		Status: protocol.StatusRunning, UpdatedAt: time.Now(),
	}
	if err := store.SaveSession(live); err != nil {
		t.Fatal(err)
	}
	// A second daemon in this process must observe the held lease,
	// refuse ownership, and leave the first daemon's metadata untouched.
	ts2, mgr2 := lifecycleManager(t, dir, true, nil)
	defer ts2.Close()
	if err := mgr2.LeaseError(); err == nil {
		t.Fatal("second manager acquired a live lease")
	}
	kept, err := store.LoadSession(live.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Status != protocol.StatusRunning || kept.Interrupted {
		t.Fatalf("second manager rewrote first manager's session: %+v", kept)
	}
	if _, err := mgr2.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: dir,
	}); err == nil || !strings.Contains(err.Error(), "does not own") {
		t.Fatalf("second manager accepted CreateSession: %v", err)
	}
	if err := mgr2.SaveBrief(protocol.Brief{ID: "b-noowner", Title: "nope"}); err == nil ||
		!strings.Contains(err.Error(), "does not own") {
		t.Fatalf("second manager accepted SaveBrief: %v", err)
	}
	if _, err := store.GetBrief("b-noowner"); err == nil {
		t.Fatal("second manager wrote a brief without owning the data directory")
	}
	mgr2.Close(context.Background())
	raw, err := os.ReadFile(leasePath(dir))
	if err != nil {
		t.Fatalf("second manager removed the live lease: %v", err)
	}
	var lease storeLease
	if err := json.Unmarshal(raw, &lease); err != nil || lease.Pid != os.Getpid() {
		t.Fatalf("lease file corrupted: %q (%v)", raw, err)
	}
	// Closing the owner must release the lock so a later manager can
	// claim the same directory.
	mgr1.Close(context.Background())
	ts3, mgr3 := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts3.Close()
		mgr3.Close(context.Background())
	}()
	if err := mgr3.LeaseError(); err != nil {
		t.Fatalf("lease not released after owner close: %v", err)
	}
}

// A lease left behind by a dead process is replaced, so the next
// daemon still reconciles interrupted conversations.
func TestLifecycleStaleLeaseIsReplaced(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	deadPid := 1 << 30
	stale := protocol.SessionInfo{
		ID: "s-stale-1", Name: "Left running",
		Agent: protocol.AgentPi, Cwd: dir,
		Status: protocol.StatusRunning, UpdatedAt: time.Now(),
	}
	if err := store.SaveSession(stale); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(storeLease{Pid: deadPid, At: time.Now().Add(-time.Hour)})
	if err := os.WriteFile(leasePath(dir), body, 0o600); err != nil {
		t.Fatal(err)
	}
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	got, err := store.LoadSession(stale.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != protocol.StatusStopped || !got.Interrupted {
		t.Fatalf("stale lease blocked reconcile: %+v", got)
	}
	// The new lease is owned by this process and kept on disk.
	raw, err := os.ReadFile(leasePath(dir))
	if err != nil {
		t.Fatalf("replacement lease missing: %v", err)
	}
	var lease storeLease
	if err := json.Unmarshal(raw, &lease); err != nil || lease.Pid != os.Getpid() {
		t.Fatalf("replacement lease = %s (%v)", raw, err)
	}
}

// Archiving removes a finished conversation from the default list
// while keeping it searchable and restorable.
func TestArchiveConversationHidesAndRestores(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	cli := client.New(ts.URL, "")
	info, err := cli.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: cwd, Name: "Archive me",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A live session cannot be archived.
	_, err = cli.ArchiveSession(ctx, info.ID, true)
	var httpErr *client.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 409 {
		t.Fatalf("archive live session err = %v, want 409", err)
	}
	if err := cli.DeleteSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	archived, err := cli.ArchiveSession(ctx, info.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !archived.Archived {
		t.Fatalf("archived flag not set: %+v", archived)
	}
	convs, err := cli.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range convs {
		if c.ID == info.ID {
			t.Fatalf("archived conversation still in default list: %+v", convs)
		}
	}
	search, err := cli.SearchSessions(ctx, "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range search.Sessions {
		if s.ID == info.ID && s.Archived {
			found = true
		}
	}
	if !found {
		t.Fatalf("archived conversation missing from history search: %+v", search.Sessions)
	}
	restored, err := cli.ArchiveSession(ctx, info.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Archived {
		t.Fatalf("restored conversation still archived: %+v", restored)
	}
	convs, err = cli.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	back := false
	for _, c := range convs {
		if c.ID == info.ID {
			back = true
		}
	}
	if !back {
		t.Fatalf("restored conversation missing from default list: %+v", convs)
	}
}

// Only pi conversations can resume; agy history stays read-only and
// reports the unsupported state explicitly.
func TestResumeUnsupportedAgentEndpoint(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	cli := client.New(ts.URL, "")
	info, err := cli.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentAgy, Cwd: dir, Name: "Agy history",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.DeleteSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	_, err = cli.ResumeSession(ctx, info.ID)
	var httpErr *client.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 409 {
		t.Fatalf("resume agy err = %v, want 409", err)
	}
	if _, err := cli.ResumeSession(ctx, "missing-session"); !errors.As(err, &httpErr) || httpErr.Status != 404 {
		t.Fatalf("resume missing err = %v, want 404", err)
	}
}

// The durable conversation list must page past the server's default
// 50-row cap so large histories never lose rows.
func TestListConversationsPaginatesPastServerCap(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	const total = 205
	base := time.Now().Add(-time.Hour)
	for i := 0; i < total; i++ {
		info := protocol.SessionInfo{
			ID: "s-page-" + fmt.Sprintf("%03d", i), Name: "Stored " + fmt.Sprintf("%03d", i),
			Agent: protocol.AgentPi, Cwd: dir,
			Status:    protocol.StatusStopped,
			UpdatedAt: base.Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveSession(info); err != nil {
			t.Fatal(err)
		}
	}
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	cli := client.New(ts.URL, "")
	list, err := cli.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != total {
		t.Fatalf("ListConversations returned %d rows, want %d", len(list), total)
	}
	seen := make(map[string]bool, total)
	for _, c := range list {
		if seen[c.ID] {
			t.Fatalf("duplicate conversation %s across pages", c.ID)
		}
		seen[c.ID] = true
	}
}

// A restart within the same second must not reuse an old session ID
// or overwrite its metadata; both conversations survive.
func TestLifecycleCreateAfterRestartDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ts1, mgr1 := lifecycleManager(t, dir, true, nil)
	cli1 := client.New(ts1.URL, "")
	first, err := cli1.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: dir, Name: "First",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts1.Close()
	mgr1.Close(ctx)
	ts2, mgr2 := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts2.Close()
		mgr2.Close(context.Background())
	}()
	cli2 := client.New(ts2.URL, "")
	second, err := cli2.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: dir, Name: "Second",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatalf("session id reused across restart: %s", first.ID)
	}
	store, _ := NewStore(dir)
	old, err := store.LoadSession(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Name != "First" {
		t.Fatalf("old session metadata overwritten: %+v", old)
	}
	if _, err := store.LoadSession(second.ID); err != nil {
		t.Fatalf("new session missing: %v", err)
	}
}

// A corrupt stored meta.json marks the listing incomplete over HTTP
// while a validly started daemon owns the store, so clients keep their
// prior snapshot instead of deleting missing rows.
func TestListConversationsReportsIncompleteStore(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(protocol.SessionInfo{ID: "s-ok", Name: "OK", Agent: protocol.AgentPi,
		Status: protocol.StatusStopped, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	if err := mgr.LeaseError(); err != nil {
		t.Fatalf("manager did not acquire clean store lease: %v", err)
	}
	badDir := filepath.Join(dir, "sessions", "s-bad")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "meta.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := client.New(ts.URL, "")
	if _, err := cli.ListConversations(ctx); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("incomplete store err = %v, want incomplete error", err)
	}
}

// Corrupt metadata at startup makes reconcile fail, releases the lease,
// and prevents the resulting manager from mutating the store.
func TestLifecycleStartupRefusesCorruptStore(t *testing.T) {
	dir := t.TempDir()
	badDir := filepath.Join(dir, "sessions", "s-bad")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "meta.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	if mgr.LeaseError() == nil {
		t.Fatal("manager accepted a corrupt store during startup reconcile")
	}
	if err := mgr.SaveBrief(protocol.Brief{ID: "b-corrupt", Title: "nope"}); err == nil ||
		!strings.Contains(err.Error(), "does not own") {
		t.Fatalf("failed-start manager accepted SaveBrief: %v", err)
	}
	if _, err := store.GetBrief("b-corrupt"); err == nil {
		t.Fatal("failed-start manager wrote a brief")
	}
	// Failed reconcile must release the OS lock so a repaired store can start.
	if err := os.RemoveAll(badDir); err != nil {
		t.Fatal(err)
	}
	next := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	defer next.Close(context.Background())
	if err := next.LeaseError(); err != nil {
		t.Fatalf("failed reconcile stranded the lease: %v", err)
	}
}

// Close waits for a held write guard to finish before releasing the
// lease, and once closed the old manager rejects new mutations.
func TestManagerCloseWaitsForWriteGuard(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	release, err := mgr.beginWrite()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		mgr.Close(context.Background())
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("Close returned while an operation still held the write guard")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not finish after write guard released")
	}
	if _, err := mgr.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: dir,
	}); err == nil {
		t.Fatal("closed manager still accepted CreateSession")
	}
	next := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	defer next.Close(context.Background())
	if err := next.LeaseError(); err != nil {
		t.Fatalf("lease not released after Close: %v", err)
	}
}

// Same-timestamp conversations must order by ID stably across pages.
func TestListConversationsEqualTimestampStableOrder(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, id := range []string{"s-a", "s-b", "s-c"} {
		if err := store.SaveSession(protocol.SessionInfo{ID: id, Name: id, Agent: protocol.AgentPi,
			Status: protocol.StatusStopped, CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
			t.Fatal(err)
		}
	}
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts.Close()
		mgr.Close(context.Background())
	}()
	cli := client.New(ts.URL, "")
	list, err := cli.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, c := range list {
		got += c.ID
	}
	if got != "s-cs-bs-a" {
		t.Fatalf("equal-timestamp order = %q, want descending IDs c,b,a", got)
	}
	page, err := cli.SearchSessions(ctx, "", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Sessions) != 2 ||
		page.Sessions[0].ID != "s-b" || page.Sessions[1].ID != "s-a" {
		t.Fatalf("equal-timestamp page = %+v", page)
	}
}

// A pending manual approval must not make Close wait for the user: the
// hook is cancelled, Close returns promptly, and the lease is freed.
func TestCloseUnblocksPendingApprovalAndReleasesLease(t *testing.T) {
	dir := t.TempDir()
	ts, mgr := lifecycleManager(t, dir, true, nil)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cli := client.New(ts.URL, "")
	info, err := cli.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentAgy, Cwd: t.TempDir(), Name: "Pending approval",
		ApprovalMode: protocol.ApprovalManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	type hookOutcome struct {
		res any
		err error
	}
	hookDone := make(chan hookOutcome, 1)
	go func() {
		res, err := mgr.HandleAgyHook(context.Background(), info.ID, "PreToolUse", []byte(
			`{"hookEventName":"PreToolUse","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"ls"}}}`))
		hookDone <- hookOutcome{res: res, err: err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if items := mgr.NeedsYou(); len(items) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approval request was not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	closed := make(chan struct{})
	go func() {
		mgr.Close(context.Background())
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung on a pending approval")
	}
	select {
	case out := <-hookDone:
		if out.err != nil {
			t.Fatalf("hook error on close: %v", out.err)
		}
		m, ok := out.res.(map[string]any)
		if !ok || m["decision"] != "deny" {
			t.Fatalf("hook result after close = %#v, want deny", out.res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending hook did not unblock after close")
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	next := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	defer next.Close(context.Background())
	if err := next.LeaseError(); err != nil {
		t.Fatalf("lease not released after approval close: %v", err)
	}
}

// startEmitStub emits an event during Start so resume must not later
// overwrite the runtime's newer metadata snapshot with a stale copy.
type startEmitStub struct {
	*stubRuntime
}

func (s *startEmitStub) Start(ctx context.Context) error {
	s.started = true
	s.sink(protocol.Event{Type: protocol.EventTextDelta, Delta: "runtime-start"})
	return nil
}

func TestResumeKeepsRuntimeEventsAndIsIdempotentConcurrently(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	info := protocol.SessionInfo{ID: "s-resume-concurrent", Name: "Stored",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true, CreatedAt: now, UpdatedAt: now}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			calls.Add(1)
			return &startEmitStub{stubRuntime: &stubRuntime{sink: sink}}
		},
	})
	defer mgr.Close(context.Background())
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := mgr.ResumeSession(ctx, info.ID)
			if err != nil {
				errs <- err
				return
			}
			if got.ID != info.ID || got.Status != protocol.StatusIdle {
				errs <- fmt.Errorf("resume returned %+v", got)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("resume started %d runtimes, want 1", got)
	}
	stored, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LastSeq == 0 {
		t.Fatal("resume overwrote the runtime's event snapshot with a stale local copy")
	}
	evs, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if ev.Type == protocol.EventTextDelta && ev.Delta == "runtime-start" {
			found = true
		}
	}
	if !found {
		t.Fatalf("runtime Start event missing from store: %+v", evs)
	}
}

func TestResumeAndArchiveSerialize(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	info := protocol.SessionInfo{ID: "s-resume-archive", Name: "Stored",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, CreatedAt: now, UpdatedAt: now}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &startEmitStub{stubRuntime: &stubRuntime{sink: sink}}
		},
	})
	defer mgr.Close(context.Background())
	var wg sync.WaitGroup
	var resumeErr, archiveErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, resumeErr = mgr.ResumeSession(ctx, info.ID)
	}()
	go func() {
		defer wg.Done()
		_, archiveErr = mgr.ArchiveSession(ctx, info.ID, true)
	}()
	wg.Wait()
	if resumeErr != nil {
		t.Fatalf("resume failed: %v", resumeErr)
	}
	stored, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if archiveErr == nil {
		if !stored.Archived {
			t.Fatal("archive succeeded before resume but archived flag was overwritten")
		}
	} else if !errors.Is(archiveErr, ErrSessionLive) {
		t.Fatalf("archive result = %v, want nil or ErrSessionLive", archiveErr)
	}
}

func TestStartupCorruptStoreRefusedByEntry(t *testing.T) {
	dir := t.TempDir()
	badDir := filepath.Join(dir, "sessions", "s-bad")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "meta.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{ReconcileInterrupted: true})
	if mgr.LeaseError() == nil {
		t.Fatal("corrupt store did not fail startup reconcile")
	}
	defer mgr.Close(context.Background())
}
