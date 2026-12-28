//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"amate/internal/protocol"
)

func deleteURL(t *testing.T, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	out, _ := readAll(r)
	return r.StatusCode, out
}

func mustCreateSessionAt(t *testing.T, url string, body map[string]any) protocol.SessionInfo {
	t.Helper()
	resp, out := post(t, url, "", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create session: %d %s", resp.StatusCode, out)
	}
	var info protocol.SessionInfo
	if err := json.Unmarshal(out, &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func mustStopSession(t *testing.T, baseURL, id string) {
	t.Helper()
	if code, out := deleteURL(t, baseURL+"/api/v1/sessions/"+id); code != http.StatusNoContent {
		t.Fatalf("stop session %s: %d %s", id, code, out)
	}
}

func mustRemoveWorktree(t *testing.T, baseURL, id string) protocol.SessionInfo {
	t.Helper()
	code, out := deleteURL(t, baseURL+"/api/v1/sessions/"+id+"/worktree")
	if code != http.StatusOK {
		t.Fatalf("remove worktree %s: %d %s", id, code, out)
	}
	var updated protocol.SessionInfo
	if err := json.Unmarshal(out, &updated); err != nil {
		t.Fatal(err)
	}
	return updated
}

func TestServerRemoveWorktreeEndpoint(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/cleanup",
	})
	wt := filepath.Join(repoDir, WorktreesDir, "iso-cleanup")
	if info.WorktreePath != wt {
		t.Fatalf("worktree path = %q, want %q", info.WorktreePath, wt)
	}
	// A live session refuses worktree removal.
	code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
	if code != http.StatusBadRequest {
		t.Fatalf("live removal status = %d body=%s", code, out)
	}
	mustStopSession(t, ts.URL, info.ID)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree should still exist after stop: %v", err)
	}
	updated := mustRemoveWorktree(t, ts.URL, info.ID)
	if updated.WorktreePath != "" || updated.Cwd != repoDir {
		t.Fatalf("updated info = %+v", updated)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still present: %v", err)
	}
	var stored protocol.SessionInfo
	if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID, "", &stored); code != http.StatusOK {
		t.Fatalf("get stored status = %d", code)
	}
	if stored.WorktreePath != "" || stored.Cwd != repoDir {
		t.Fatalf("stored info = %+v", stored)
	}
	if code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree"); code != http.StatusBadRequest {
		t.Fatalf("second removal status = %d body=%s", code, out)
	}
}

func TestRemoveWorktreeRewritesDefaultSessionName(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/named",
	})
	if info.Name != "pi @ "+info.WorktreePath {
		t.Fatalf("default worktree name = %q", info.Name)
	}
	mustStopSession(t, ts.URL, info.ID)
	updated := mustRemoveWorktree(t, ts.URL, info.ID)
	if updated.Name != "pi @ "+repoDir {
		t.Fatalf("name after removal = %q, want %q", updated.Name, "pi @ "+repoDir)
	}
	custom := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "name": "Keep me",
		"worktree_branch": "iso/custom",
	})
	mustStopSession(t, ts.URL, custom.ID)
	customUpdated := mustRemoveWorktree(t, ts.URL, custom.ID)
	if customUpdated.Name != "Keep me" {
		t.Fatalf("custom name after removal = %q", customUpdated.Name)
	}
}

func TestServerRemoveWorktreeRefusesNestedAndSymlinkCheckout(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/nested",
	})
	wt := info.WorktreePath
	mustStopSession(t, ts.URL, info.ID)
	nested := filepath.Join(wt, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	second := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": nested,
	})
	code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
	if code != http.StatusBadRequest || !strings.Contains(string(out), "in use") {
		t.Fatalf("nested checkout removal = %d %s", code, out)
	}
	mustStopSession(t, ts.URL, second.ID)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(wt, alias); err == nil {
		third := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
			"agent": "pi", "cwd": alias,
		})
		code, out = deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
		if code != http.StatusBadRequest || !strings.Contains(string(out), "in use") {
			t.Fatalf("symlink alias removal = %d %s", code, out)
		}
		mustStopSession(t, ts.URL, third.ID)
	}
	updated := mustRemoveWorktree(t, ts.URL, info.ID)
	if updated.WorktreePath != "" {
		t.Fatalf("updated info = %+v", updated)
	}
}

func TestServerRemoveWorktreeRefusesDirtyCheckout(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/dirty",
	})
	mustStopSession(t, ts.URL, info.ID)
	dirty := filepath.Join(info.WorktreePath, "wip.txt")
	if err := os.WriteFile(dirty, []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
	if code != http.StatusBadRequest {
		t.Fatalf("dirty removal = %d %s", code, out)
	}
	if _, err := os.Stat(info.WorktreePath); err != nil {
		t.Fatalf("dirty worktree removed: %v", err)
	}
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	mustRemoveWorktree(t, ts.URL, info.ID)
}

type checkoutRaceResult struct {
	code int
	body []byte
	err  error
}

func concurrentCreateAndRemove(baseURL, id, worktree string) (checkoutRaceResult, checkoutRaceResult) {
	payload, _ := json.Marshal(map[string]any{"agent": "pi", "cwd": worktree})
	start := make(chan struct{})
	var wg sync.WaitGroup
	var createRes, removeRes checkoutRaceResult
	do := func(req *http.Request, dst *checkoutRaceResult) {
		defer wg.Done()
		<-start
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			dst.err = err
			return
		}
		defer resp.Body.Close()
		dst.code = resp.StatusCode
		dst.body, dst.err = io.ReadAll(resp.Body)
	}
	createReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/sessions",
		bytes.NewReader(payload))
	removeReq, _ := http.NewRequest(http.MethodDelete,
		baseURL+"/api/v1/sessions/"+id+"/worktree", nil)
	wg.Add(2)
	go do(createReq, &createRes)
	go do(removeReq, &removeRes)
	close(start)
	wg.Wait()
	return createRes, removeRes
}

func assertConcurrentCreateWon(t *testing.T, i int, baseURL string,
	info protocol.SessionInfo, wt string, createRes, removeRes checkoutRaceResult) {
	t.Helper()
	if removeRes.code != http.StatusBadRequest ||
		!strings.Contains(string(removeRes.body), "in use") {
		t.Fatalf("race %d create won; removal = %d %s",
			i, removeRes.code, removeRes.body)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("race %d create won but worktree missing: %v", i, err)
	}
	var second protocol.SessionInfo
	if err := json.Unmarshal(createRes.body, &second); err != nil {
		t.Fatal(err)
	}
	if second.Cwd != wt {
		t.Fatalf("race %d second session cwd = %q, want %q", i, second.Cwd, wt)
	}
	var stored protocol.SessionInfo
	if code := getJSON(t, baseURL+"/api/v1/sessions/"+info.ID, "", &stored); code != http.StatusOK {
		t.Fatalf("race %d stored status = %d", i, code)
	}
	if stored.Status != protocol.StatusStopped || stored.WorktreePath != wt || stored.Cwd != wt {
		t.Fatalf("race %d stored metadata changed: %+v", i, stored)
	}
	mustStopSession(t, baseURL, second.ID)
	mustRemoveWorktree(t, baseURL, info.ID)
}

func assertConcurrentRemoveWon(t *testing.T, i int, mgr *Manager, repoDir, wt string,
	createRes, removeRes checkoutRaceResult) {
	t.Helper()
	if createRes.code != http.StatusBadRequest ||
		!strings.Contains(string(createRes.body), "working directory") {
		t.Fatalf("race %d remove won; create = %d %s",
			i, createRes.code, createRes.body)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("race %d removed worktree still present: %v", i, err)
	}
	var updated protocol.SessionInfo
	if err := json.Unmarshal(removeRes.body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status != protocol.StatusStopped ||
		updated.Cwd != repoDir || updated.WorktreePath != "" {
		t.Fatalf("race %d removed metadata = %+v", i, updated)
	}
	if live := mgr.ListSessions(); len(live) != 0 {
		t.Fatalf("race %d created live session after removal: %+v", i, live)
	}
}

func assertConcurrentWorktreeRace(t *testing.T, i int) {
	t.Helper()
	ts, mgr := testServer(t, "")
	repoDir := initRepo(t)
	branch := "iso/race-" + strconv.Itoa(i)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": branch,
	})
	wt := info.WorktreePath
	mustStopSession(t, ts.URL, info.ID)
	createRes, removeRes := concurrentCreateAndRemove(ts.URL, info.ID, wt)
	if createRes.err != nil || removeRes.err != nil {
		t.Fatalf("race %d transport errors: create=%v remove=%v",
			i, createRes.err, removeRes.err)
	}
	switch {
	case createRes.code == http.StatusCreated:
		assertConcurrentCreateWon(t, i, ts.URL, info, wt, createRes, removeRes)
	case removeRes.code == http.StatusOK:
		assertConcurrentRemoveWon(t, i, mgr, repoDir, wt, createRes, removeRes)
	default:
		t.Fatalf("race %d invalid outcome: create=%d %s remove=%d %s",
			i, createRes.code, createRes.body, removeRes.code, removeRes.body)
	}
}

func TestServerRemoveWorktreeConcurrentCreate(t *testing.T) {
	for i := range 6 {
		assertConcurrentWorktreeRace(t, i)
	}
}

func createWorktreeStub(t *testing.T, m *Manager, repoDir, branch string) protocol.SessionInfo {
	t.Helper()
	info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: repoDir, WorktreeBranch: branch,
	})
	if err != nil {
		t.Fatalf("create worktree session: %v", err)
	}
	return info
}

// A second manager opening the same store cannot prove that the first
// manager's live runtimes stopped, so it must never rewrite their
// metadata or remove an occupied worktree.
func TestSecondManagerLeavesLiveWorktreeOwnedByFirstIntact(t *testing.T) {
	first, st := newStubManager(t)
	repoDir := initRepo(t)
	info := createWorktreeStub(t, first, repoDir, "iso/shared-store")
	before, err := st.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := NewManager(st, ManagerOptions{})
	t.Cleanup(func() { second.Close(context.Background()) })
	if _, err := second.RemoveWorktree(context.Background(), info.ID); err == nil {
		t.Fatal("second manager removed a worktree owned by the first manager")
	}
	after, err := st.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != before.Status || after.NeedsYouReason != before.NeedsYouReason ||
		after.WorktreePath != before.WorktreePath {
		t.Fatalf("second manager rewrote metadata: before=%+v after=%+v", before, after)
	}
	if _, err := os.Stat(info.WorktreePath); err != nil {
		t.Fatalf("second manager changed worktree files: %v", err)
	}
}

// Manager B must also refuse a stopped owner's worktree when another
// manager's live session runs inside that checkout: B's in-memory map
// cannot see A's runtimes, so the persisted non-stopped session is the
// cross-manager safety signal.
func TestSecondManagerRefusesWorktreeUsedByOtherStoredLiveSession(t *testing.T) {
	first, st := newStubManager(t)
	repoDir := initRepo(t)
	owner := createWorktreeStub(t, first, repoDir, "iso/cross-manager")
	if err := first.DeleteSession(context.Background(), owner.ID); err != nil {
		t.Fatalf("stop worktree owner: %v", err)
	}
	nested := filepath.Join(owner.WorktreePath, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	live, err := first.CreateSession(context.Background(), protocol.CreateSessionRequest{
		Agent: protocol.AgentPi, Cwd: nested,
	})
	if err != nil {
		t.Fatalf("create live session inside worktree: %v", err)
	}
	second := NewManager(st, ManagerOptions{})
	t.Cleanup(func() { second.Close(context.Background()) })
	_, err = second.RemoveWorktree(context.Background(), owner.ID)
	if err == nil || !strings.Contains(err.Error(), "in use by session "+live.ID) {
		t.Fatalf("second manager removal error = %v, want in-use %s", err, live.ID)
	}
	if _, err := os.Stat(owner.WorktreePath); err != nil {
		t.Fatalf("worktree changed while live session used it: %v", err)
	}
	stored, err := st.LoadSession(owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.WorktreePath != owner.WorktreePath {
		t.Fatalf("owner metadata changed: %+v", stored)
	}
}

// Corrupt metadata in the shared store must block removal rather than
// being skipped by the lenient history enumeration.
func TestSecondManagerRefusesRemovalOnCorruptStoredMetadata(t *testing.T) {
	first, st := newStubManager(t)
	repoDir := initRepo(t)
	owner := createWorktreeStub(t, first, repoDir, "iso/corrupt-store")
	if err := first.DeleteSession(context.Background(), owner.ID); err != nil {
		t.Fatalf("stop worktree owner: %v", err)
	}
	corruptDir := filepath.Join(st.Dir(), "sessions", "broken-meta")
	if err := os.MkdirAll(corruptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "meta.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := NewManager(st, ManagerOptions{})
	t.Cleanup(func() { second.Close(context.Background()) })
	_, err := second.RemoveWorktree(context.Background(), owner.ID)
	if err == nil || !strings.Contains(err.Error(), "check stored sessions") {
		t.Fatalf("corrupt store removal error = %v, want fail-closed check error", err)
	}
	if _, err := os.Stat(owner.WorktreePath); err != nil {
		t.Fatalf("worktree changed with corrupt store metadata: %v", err)
	}
	stored, err := st.LoadSession(owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.WorktreePath != owner.WorktreePath {
		t.Fatalf("owner metadata changed: %+v", stored)
	}
}

func TestRemoveWorktreeRequiresStoppedMetadata(t *testing.T) {
	m, _ := newStubManager(t)
	repoDir := initRepo(t)
	info := createWorktreeStub(t, m, repoDir, "iso/stale")
	if _, err := m.RemoveWorktree(context.Background(), info.ID); err == nil {
		t.Fatal("live session worktree removal should fail")
	}
	// Simulate stale metadata left by a daemon that did not persist the
	// stopped status: the worktree must remain protected.
	m.mu.Lock()
	ms := m.sessions[info.ID]
	delete(m.sessions, info.ID)
	delete(m.subs, info.ID)
	m.mu.Unlock()
	if ms != nil {
		_ = ms.runtime.Close(context.Background())
	}
	if _, err := m.RemoveWorktree(context.Background(), info.ID); err == nil ||
		!strings.Contains(err.Error(), "not stopped") ||
		!strings.Contains(err.Error(), "stop that session from its daemon") {
		t.Fatalf("stale session removal error = %v, want stopped + recovery guidance", err)
	}
	if _, err := os.Stat(info.WorktreePath); err != nil {
		t.Fatalf("stale metadata allowed worktree removal: %v", err)
	}
}

func TestRemoveWorktreeRemovalFirstRejectsMissingWorktreeCwd(t *testing.T) {
	m, _ := newStubManager(t)
	repoDir := initRepo(t)
	info := createWorktreeStub(t, m, repoDir, "iso/removed-first")
	if err := m.DeleteSession(context.Background(), info.ID); err != nil {
		t.Fatalf("stop session: %v", err)
	}
	if _, err := m.RemoveWorktree(context.Background(), info.ID); err != nil {
		t.Fatalf("remove worktree: %v", err)
	}
	if _, err := os.Stat(info.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree still present after removal: %v", err)
	}
	for _, branch := range []string{"", "iso/after-removal"} {
		_, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
			Agent: protocol.AgentPi, Cwd: info.WorktreePath, WorktreeBranch: branch,
		})
		if err == nil || !strings.Contains(err.Error(), "working directory") {
			t.Fatalf("create after removal branch=%q error = %v, want working directory", branch, err)
		}
		if _, statErr := os.Stat(info.WorktreePath); !os.IsNotExist(statErr) {
			t.Fatalf("create after removal recreated %s: %v", info.WorktreePath, statErr)
		}
	}
}

func assertDeleteRemoveRace(t *testing.T, i int) {
	t.Helper()
	m, st := newStubManager(t)
	repoDir := initRepo(t)
	branch := "iso/del-race-" + strconv.Itoa(i)
	info := createWorktreeStub(t, m, repoDir, branch)
	wt := info.WorktreePath
	start := make(chan struct{})
	delCh := make(chan error, 1)
	remCh := make(chan error, 1)
	go func() {
		<-start
		delCh <- m.DeleteSession(context.Background(), info.ID)
	}()
	go func() {
		<-start
		_, err := m.RemoveWorktree(context.Background(), info.ID)
		remCh <- err
	}()
	close(start)
	if err := <-delCh; err != nil {
		t.Fatalf("iteration %d delete: %v", i, err)
	}
	remErr := <-remCh
	stored, err := st.LoadSession(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if remErr == nil {
		if stored.Status != protocol.StatusStopped ||
			stored.Cwd != repoDir || stored.WorktreePath != "" {
			t.Fatalf("iteration %d removed metadata = %+v", i, stored)
		}
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Fatalf("iteration %d removed worktree still present: %v", i, err)
		}
		return
	}
	if stored.Status != protocol.StatusStopped || stored.WorktreePath != wt {
		t.Fatalf("iteration %d failed removal corrupted metadata: %+v err=%v",
			i, stored, remErr)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("iteration %d failed removal touched worktree: %v", i, err)
	}
	updated, err := m.RemoveWorktree(context.Background(), info.ID)
	if err != nil || updated.WorktreePath != "" || updated.Cwd != repoDir {
		t.Fatalf("iteration %d retry removal = %+v err=%v", i, updated, err)
	}
}

func TestRemoveWorktreeSerializesWithDeleteMetadata(t *testing.T) {
	for i := range 8 {
		assertDeleteRemoveRace(t, i)
	}
}

func TestServerRemoveWorktreeRefusesLiveCheckout(t *testing.T) {
	ts, _ := testServer(t, "")
	repoDir := initRepo(t)
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repoDir, "worktree_branch": "iso/in-use",
	})
	wt := info.WorktreePath
	mustStopSession(t, ts.URL, info.ID)
	second := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": wt,
	})
	code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
	if code != http.StatusBadRequest ||
		!strings.Contains(string(out), "in use by live session") {
		t.Fatalf("in-use removal = %d %s", code, out)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree removed while live session used it: %v", err)
	}
	mustStopSession(t, ts.URL, second.ID)
	updated := mustRemoveWorktree(t, ts.URL, info.ID)
	if updated.WorktreePath != "" || updated.Cwd != repoDir {
		t.Fatalf("updated info = %+v", updated)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still present: %v", err)
	}
}
