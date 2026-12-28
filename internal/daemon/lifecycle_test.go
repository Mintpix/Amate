//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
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
	if _, err := os.Stat(leasePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lease not released on Close: %v", err)
	}
	ts3, mgr3 := lifecycleManager(t, dir, true, nil)
	defer func() {
		ts3.Close()
		mgr3.Close(context.Background())
	}()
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
	// A second daemon in this process must observe the held lease and
	// leave the first daemon's running metadata untouched.
	ts2, mgr2 := lifecycleManager(t, dir, true, nil)
	defer ts2.Close()
	kept, err := store.LoadSession(live.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Status != protocol.StatusRunning || kept.Interrupted {
		t.Fatalf("second manager rewrote first manager's session: %+v", kept)
	}
	mgr2.Close(context.Background())
	raw, err := os.ReadFile(leasePath(dir))
	if err != nil {
		t.Fatalf("second manager removed the live lease: %v", err)
	}
	var lease storeLease
	if err := json.Unmarshal(raw, &lease); err != nil || lease.Pid <= 0 {
		t.Fatalf("lease file corrupted: %q (%v)", raw, err)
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
	if processAlive(deadPid) {
		t.Skipf("pid %d unexpectedly alive", deadPid)
	}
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
	// The new lease is owned by this process and cleared on Close.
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
