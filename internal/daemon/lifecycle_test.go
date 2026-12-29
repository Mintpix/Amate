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
	"strconv"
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
		DaemonURL:              "http://daemon.test",
		ReconcileInterrupted:   reconcile,
		SkipNativeContextCheck: true,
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

type startRunningStub struct {
	*stubRuntime
}

func (s *startRunningStub) Start(ctx context.Context) error {
	s.started = true
	s.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	return nil
}

// Resume must not overwrite a status emitted while the runtime starts
// with a trailing idle broadcast.
func TestResumeKeepsRuntimeStartStatus(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	info := protocol.SessionInfo{ID: "s-resume-start-status", Name: "Stored",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true, CreatedAt: now, UpdatedAt: now}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &startRunningStub{stubRuntime: &stubRuntime{sink: sink}}
		},
	})
	defer mgr.Close(context.Background())
	got, err := mgr.ResumeSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != protocol.StatusRunning {
		t.Fatalf("resume returned status %q, want runtime's running status", got.Status)
	}
	stored, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != protocol.StatusRunning {
		t.Fatalf("stored status = %q, want running", stored.Status)
	}
	evs, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	lastStatus := protocol.SessionStatus("")
	for _, ev := range evs {
		if ev.Type == protocol.EventStatusChanged {
			lastStatus = ev.Status
		}
	}
	if lastStatus != protocol.StatusRunning {
		t.Fatalf("last status event = %q, want running (events %+v)", lastStatus, evs)
	}
}

// A runtime instance that has been stopped must never deliver a late
// event into a newer runtime instance resumed for the same session ID.
func TestLateRuntimeEventsCannotMutateResumedSession(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sinks []EventSink
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			mu.Lock()
			sinks = append(sinks, sink)
			mu.Unlock()
			return &stubRuntime{sink: sink}
		},
	})
	defer mgr.Close(context.Background())
	info, err := mgr.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: cwd, Name: "Old runtime",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.DeleteSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ResumeSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(sinks) != 2 {
		mu.Unlock()
		t.Fatalf("captured %d runtime sinks, want 2", len(sinks))
	}
	oldSink, newSink := sinks[0], sinks[1]
	mu.Unlock()
	oldSink(protocol.Event{Type: protocol.EventTextDelta, Delta: "late-old"})
	newSink(protocol.Event{Type: protocol.EventTextDelta, Delta: "current-ok"})
	evs, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundNew := false
	for _, ev := range evs {
		if ev.Delta == "late-old" {
			t.Fatalf("late old-runtime event was persisted: %+v", ev)
		}
		if ev.Delta == "current-ok" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("current runtime event missing from store: %+v", evs)
	}
}

type blockingStartStub struct {
	*stubRuntime
	entered chan struct{}
	release chan struct{}
	onStart func()
}

func (s *blockingStartStub) Start(ctx context.Context) error {
	if s.entered != nil {
		close(s.entered)
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.onStart != nil {
		s.onStart()
	}
	return nil
}

type onStartStub struct {
	*stubRuntime
	onStart func()
}

func (s *onStartStub) Start(ctx context.Context) error {
	if s.onStart != nil {
		s.onStart()
	}
	return nil
}

type startFailStub struct {
	*stubRuntime
	err error
}

func (s *startFailStub) Start(ctx context.Context) error {
	s.sink(protocol.Event{Type: protocol.EventTextDelta, Delta: "discarded-on-fail"})
	s.sink(protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	return s.err
}

// A failed resume start must preserve the original stopped/interrupted/
// archived metadata and event sequence instead of leaving an idle or
// error record behind.
func TestResumeStartFailurePreservesStoredMetadata(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx := context.Background()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{ID: "s-resume-fail", Name: "Keep me",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true, Archived: true,
		NativeConversationID: "keep-conv", LastSeq: 2,
		CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now().Add(-time.Hour)}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(protocol.Event{SessionID: info.ID, Type: protocol.EventUserMessage, Text: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(protocol.Event{SessionID: info.ID, Type: protocol.EventTextDone, Text: "old reply"}); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeEvents, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		SkipNativeContextCheck: true,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &startFailStub{stubRuntime: &stubRuntime{sink: sink}, err: errors.New("model unavailable")}
		},
	})
	defer mgr.Close(context.Background())
	if _, err := mgr.ResumeSession(ctx, info.ID); err == nil || !strings.Contains(err.Error(), "model unavailable") {
		t.Fatalf("ResumeSession error = %v, want start failure", err)
	}
	after, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != before.Status || after.Interrupted != before.Interrupted ||
		after.Archived != before.Archived || after.NativeConversationID != before.NativeConversationID ||
		after.LastSeq != before.LastSeq || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("failed resume changed metadata: before=%+v after=%+v", before, after)
	}
	afterEvents, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEvents) != len(beforeEvents) {
		t.Fatalf("failed resume appended events: before=%d after=%d (%+v)", len(beforeEvents), len(afterEvents), afterEvents)
	}
	for i := range afterEvents {
		if afterEvents[i].Seq != beforeEvents[i].Seq || afterEvents[i].Type != beforeEvents[i].Type {
			t.Fatalf("failed resume changed event %d: before=%+v after=%+v", i, beforeEvents[i], afterEvents[i])
		}
	}
	if got, ok := mgr.GetSession(info.ID); ok {
		t.Fatalf("failed resume left a live session registered: %+v", got)
	}
}

// Saved history without the corresponding Pi native session file must
// fail with an explicit native-context warning instead of starting an
// empty Pi conversation.
func TestResumeRejectsMissingPiNativeContext(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", t.TempDir())
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{ID: "s-missing-context", Name: "Missing",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(protocol.Event{SessionID: info.ID, Type: protocol.EventUserMessage, Text: "saved question"}); err != nil {
		t.Fatal(err)
	}
	before, _ := store.LoadSession(info.ID)
	var started atomic.Int32
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			started.Add(1)
			return &stubRuntime{sink: sink}
		},
	})
	defer mgr.Close(context.Background())
	_, err = mgr.ResumeSession(context.Background(), info.ID)
	if !errors.Is(err, ErrNativeContextMissing) || !errors.Is(err, ErrResumeUnsupported) {
		t.Fatalf("ResumeSession error = %v, want missing native context", err)
	}
	if !strings.Contains(err.Error(), "summary") {
		t.Fatalf("error lacks summary handoff guidance: %v", err)
	}
	if started.Load() != 0 {
		t.Fatal("missing native context started a replacement runtime")
	}
	after, _ := store.LoadSession(info.ID)
	if after.Status != before.Status || !after.Interrupted || after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("missing-context check mutated metadata: before=%+v after=%+v", before, after)
	}
}

type verifyingStub struct {
	*stubRuntime
	called          bool
	requireMessages bool
	rejectRequire   bool
}

func (s *verifyingStub) VerifyNativeContext(ctx context.Context, id string, requireMessages bool) error {
	s.called = true
	s.requireMessages = requireMessages
	if s.rejectRequire && requireMessages {
		return errors.New("unexpected required-messages verification")
	}
	return nil
}

// A stopped Pi session that never had a conversation message can resume
// with identity-only verification instead of failing with "no messages".
func TestResumeEmptyPiSessionSkipsMessageRequirement(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", t.TempDir())
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{ID: "s-empty-context", Name: "Empty",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	var stub *verifyingStub
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			stub = &verifyingStub{stubRuntime: &stubRuntime{sink: sink}, rejectRequire: true}
			return stub
		},
	})
	defer mgr.Close(context.Background())
	got, err := mgr.ResumeSession(context.Background(), info.ID)
	if err != nil {
		t.Fatalf("empty Pi resume failed: %v", err)
	}
	if got.Status != protocol.StatusIdle || got.Interrupted {
		t.Fatalf("resumed empty session = %+v", got)
	}
	if stub == nil || !stub.called || stub.requireMessages {
		t.Fatalf("verifier called=%v requireMessages=%v, want called with false", stub != nil && stub.called, stub != nil && stub.requireMessages)
	}
}

// Existing Pi native session messages allow resume to proceed.
func TestResumeAcceptsPresentPiNativeContext(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	sessionsDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", sessionsDir)
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{ID: "s-present-context", Name: "Present",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(protocol.Event{SessionID: info.ID, Type: protocol.EventUserMessage, Text: "saved question"}); err != nil {
		t.Fatal(err)
	}
	dirPath := piProjectSessionDir(sessionsDir, cwd)
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dirPath, "2026-01-01T00-00-00-000Z_"+info.ID+".jsonl")
	body := "{\"type\":\"session\",\"version\":3,\"id\":\"" + info.ID + "\",\"cwd\":" + strconv.Quote(cwd) + "}\n" +
		"{\"type\":\"message\",\"id\":\"m1\",\"message\":{\"role\":\"user\",\"content\":\"hello\"}}\n"
	if err := os.WriteFile(native, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var stub *verifyingStub
	mgr := NewManager(store, ManagerOptions{
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			stub = &verifyingStub{stubRuntime: &stubRuntime{sink: sink}}
			return stub
		},
	})
	defer mgr.Close(context.Background())
	got, err := mgr.ResumeSession(context.Background(), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != protocol.StatusIdle || got.Interrupted {
		t.Fatalf("resumed session = %+v", got)
	}
	if stub == nil || !stub.called || !stub.requireMessages {
		t.Fatalf("verifier called=%v requireMessages=%v, want called with true", stub != nil && stub.called, stub != nil && stub.requireMessages)
	}
}

// Agy resumes its native conversation via --conversation when the
// SessionStart hook bound a conversation ID.
func TestResumeAgyUsesRecordedConversationID(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx := context.Background()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{ID: "s-agy-resume", Name: "Agy stored",
		Agent: protocol.AgentAgy, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true,
		NativeConversationID: "conv-agy-123"}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	var gotArgs []string
	mgr := NewManager(store, ManagerOptions{
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			gotArgs = append([]string(nil), cfg.Args...)
			return &stubRuntime{sink: sink}
		},
	})
	defer mgr.Close(context.Background())
	got, err := mgr.ResumeSession(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotArgs) != 2 || gotArgs[0] != "--conversation" || gotArgs[1] != info.NativeConversationID {
		t.Fatalf("agy resume args = %v, want --conversation %s", gotArgs, info.NativeConversationID)
	}
	if got.Status != protocol.StatusIdle || got.NativeConversationID != info.NativeConversationID {
		t.Fatalf("resumed agy info = %+v", got)
	}
}

func TestAgyConversationIDPersistsFromStartCallback(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	ctx := context.Background()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, ManagerOptions{
		NewAgyRuntime: func(sid string, cfg AgyConfig, sink EventSink) SessionRuntime {
			return &onStartStub{stubRuntime: &stubRuntime{sink: sink}, onStart: func() {
				if cfg.OnConversation != nil {
					cfg.OnConversation("conv-created")
				}
			}}
		},
	})
	defer mgr.Close(context.Background())
	info, err := mgr.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent: protocol.AgentAgy, Cwd: cwd, Name: "Agy created",
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.NativeConversationID != "conv-created" {
		t.Fatalf("stored native conversation ID = %q, want conv-created", stored.NativeConversationID)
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
		// ResumeSuccess explicitly restores sidebar visibility, so a
		// prior archive is cleared by a successful resume.
		if stored.Archived {
			t.Fatal("successful resume left a previously archived conversation hidden")
		}
	} else if !errors.Is(archiveErr, ErrSessionLive) {
		t.Fatalf("archive result = %v, want nil or ErrSessionLive", archiveErr)
	}
}

// While a resumed runtime is starting and verifying, public queries and
// senders must not observe it as live; successful activation publishes
// it, restores sidebar visibility for archived history, and strictly
// advances the event sequence.
func TestResumeIsPrivateUntilStartupCompletes(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	info := protocol.SessionInfo{ID: "s-resume-private", Name: "Private",
		Agent: protocol.AgentPi, Cwd: cwd, ApprovalMode: protocol.ApprovalAuto,
		Status: protocol.StatusStopped, Interrupted: true, Archived: true,
		CreatedAt: now, UpdatedAt: now}
	if err := store.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(protocol.Event{SessionID: info.ID, Type: protocol.EventUserMessage, Text: "before"}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	mgr := NewManager(store, ManagerOptions{
		SkipNativeContextCheck: true,
		NewPiRuntime: func(sid string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &blockingStartStub{stubRuntime: &stubRuntime{sink: sink},
				entered: entered, release: release, onStart: func() {
					sink(protocol.Event{Type: protocol.EventTextDelta, SessionID: sid, Delta: "resumed-stream"})
				}}
		},
	})
	defer mgr.Close(context.Background())
	type res struct {
		info protocol.SessionInfo
		err  error
	}
	done := make(chan res, 1)
	go func() {
		got, err := mgr.ResumeSession(context.Background(), info.ID)
		done <- res{got, err}
	}()
	<-entered
	if _, ok := mgr.GetSession(info.ID); ok {
		t.Fatal("starting resume was visible via GetSession")
	}
	if rows := mgr.ListSessions(); len(rows) != 0 {
		t.Fatalf("starting resume visible in ListSessions: %+v", rows)
	}
	if mgr.Subscribe(info.ID) != nil {
		t.Fatal("starting resume accepted a subscription")
	}
	if err := mgr.SendPrompt(context.Background(), info.ID, "too early", false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SendPrompt during starting = %v, want ErrNotExist", err)
	}
	close(release)
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.info.Status != protocol.StatusIdle || got.info.Archived || got.info.Interrupted {
		t.Fatalf("resumed info = %+v, want idle/visible/not interrupted", got.info)
	}
	stored, err := store.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Archived || stored.Interrupted || stored.Status != protocol.StatusIdle {
		t.Fatalf("stored resumed metadata = %+v", stored)
	}
	events, err := store.ReadEventsSince(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 {
		t.Fatalf("resumed events = %+v, want prior + idle + streamed event", events)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("event seq not strictly increasing: %+v", events)
		}
	}
	if events[len(events)-1].Delta != "resumed-stream" {
		t.Fatalf("start event missing or reordered: %+v", events)
	}
	if live, ok := mgr.GetSession(info.ID); !ok || live.Status != protocol.StatusIdle {
		t.Fatalf("activated session not live: %+v ok=%v", live, ok)
	}
	sub := mgr.Subscribe(info.ID)
	if sub == nil {
		t.Fatal("activated session did not accept subscription")
	}
	sub.Cancel()
	mgr.mu.Lock()
	starting := len(mgr.starting)
	mgr.mu.Unlock()
	if starting != 0 {
		t.Fatalf("starting map leaked %d entries", starting)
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
