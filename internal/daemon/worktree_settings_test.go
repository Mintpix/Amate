//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amate/internal/protocol"
)

func TestWorktreeSettingsRoundTripAndLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".env.example"), []byte("A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteWorktreeSettings(ctx, repo, protocol.WorktreeSettings{
		Include:  []string{".env.example"},
		Setup:    "git rev-parse --is-inside-work-tree",
		Teardown: "git no-such-teardown-command",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "amate-worktree.json")); err != nil {
		t.Fatalf("settings not stored in git dir: %v", err)
	}
	st, err := ReadWorktreeSettings(ctx, repo)
	if err != nil || len(st.Include) != 1 || st.Setup == "" || st.Teardown == "" {
		t.Fatalf("settings round trip: %+v err=%v", st, err)
	}
	wt, err := CreateWorktree(ctx, repo, "settings-branch", "")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(wt, ".env.example")); err != nil || string(data) != "A=1\n" {
		t.Fatalf("included file missing: %q err=%v", data, err)
	}
	if err := WriteWorktreeSettings(ctx, repo, protocol.WorktreeSettings{
		Teardown: "git no-such-teardown-command",
	}); err != nil {
		t.Fatal(err)
	}
	if err := runWorktreeCommand(ctx, wt, "git no-such-teardown-command"); err == nil {
		t.Fatal("failing teardown command succeeded")
	}
}

func TestServerWorktreeSettingsAndTeardownFallback(t *testing.T) {
	ts, _ := testServer(t, "")
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repo, "worktree_branch": "wt-settings",
	})
	wt := info.WorktreePath
	if wt == "" {
		t.Fatal("worktree not created")
	}
	st := protocol.WorktreeSettings{
		Include:  []string{"shared.txt"},
		Setup:    "git rev-parse --is-inside-work-tree",
		Teardown: "git no-such-teardown-command",
	}
	body, _ := json.Marshal(st)
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/sessions/"+info.ID+"/git/worktree-settings", bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put settings status = %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/sessions/"+info.ID+"/git/worktree-settings", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got protocol.WorktreeSettings
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Include) != 1 || got.Teardown == "" {
		t.Fatalf("settings endpoint: %+v", got)
	}
	mustStopSession(t, ts.URL, info.ID)
	code, out := deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree")
	if code != http.StatusBadRequest || !strings.Contains(string(out), "teardown failed") {
		t.Fatalf("teardown failure response = %d %s", code, out)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree removed despite failed teardown: %v", err)
	}
	code, out = deleteURL(t, ts.URL+"/api/v1/sessions/"+info.ID+"/worktree?skip_teardown=1")
	if code != http.StatusOK {
		t.Fatalf("skip teardown removal = %d %s", code, out)
	}
}
