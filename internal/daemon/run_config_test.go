//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"
)

func writeRunConfigJSON(t *testing.T, path string, configs []runConfigFileEntry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"configs":[`)
	for i, cfg := range configs {
		if i > 0 {
			data = append(data, ',')
		}
		entry := fmt.Sprintf(`{"id":%s,"name":%s,"command":%s,"cwd":%s,"timeout_seconds":%d}`,
			strconv.Quote(cfg.ID), strconv.Quote(cfg.Name), strconv.Quote(cfg.Command),
			strconv.Quote(cfg.Cwd), cfg.TimeoutSeconds)
		data = append(data, entry...)
	}
	data = append(data, []byte(`]}`)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func runConfigTestSession(t *testing.T, repo string) (*client.Client, *Server, *Manager) {
	t.Helper()
	ts, srv, mgr := testServerFull(t, "")
	mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": repo,
	})
	return client.New(ts.URL, ""), srv, mgr
}

func findRunConfigIn(t *testing.T, res protocol.RunConfigsResponse, source, id string) protocol.RunConfig {
	t.Helper()
	for _, cfg := range res.Configs {
		if cfg.Source == source && cfg.ID == id {
			return cfg
		}
	}
	t.Fatalf("run configuration %s/%s not found in %+v", source, id, res.Configs)
	return protocol.RunConfig{}
}

func TestRunConfigApprovalTrustStaleAndPaths(t *testing.T) {
	repo := initRepo(t)
	if err := os.Mkdir(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeRunConfigJSON(t, filepath.Join(repo, ".amate", "run.json"), []runConfigFileEntry{
		{ID: "echo", Name: "Repo Echo", Command: "git rev-parse --is-inside-work-tree", Cwd: "sub", TimeoutSeconds: 5},
		{ID: "other", Command: "git rev-parse --is-inside-work-tree", Cwd: ".", TimeoutSeconds: 5},
	})
	localPath := filepath.Join(repo, ".git", "amate-run.json")
	writeRunConfigJSON(t, localPath, []runConfigFileEntry{
		{ID: "echo", Name: "Local Echo", Command: "git rev-parse --show-prefix", Cwd: "sub", TimeoutSeconds: 5},
	})
	c, _, mgr := runConfigTestSession(t, repo)
	ctx := context.Background()
	list, err := c.RunConfigs(ctx, sessionIDForRepo(t, c))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Configs) != 2 {
		t.Fatalf("configs = %+v", list.Configs)
	}
	echo := findRunConfigIn(t, list, "local", "echo")
	other := findRunConfigIn(t, list, "repo", "other")
	if echo.Name != "Local Echo" || echo.Trusted || echo.Fingerprint == "" || other.Fingerprint == "" {
		t.Fatalf("effective configs = %+v", list.Configs)
	}
	sid := sessionIDForRepo(t, c)
	baseReq := protocol.RunConfigRunRequest{Source: echo.Source, ID: echo.ID, Fingerprint: echo.Fingerprint}

	_, err = c.RunConfigRun(ctx, sid, baseReq)
	if !runConfigHTTPStatus(err, 403) {
		t.Fatalf("unapproved run err = %v", err)
	}
	stale := baseReq
	stale.Fingerprint = "stale"
	if _, err := c.RunConfigRun(ctx, sid, stale); !runConfigHTTPStatus(err, 409) {
		t.Fatalf("stale run err = %v", err)
	}
	approved := baseReq
	approved.Approve = true
	approved.Trust = true
	out, err := c.RunConfigRun(ctx, sid, approved)
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 0 || !strings.Contains(out.Output, "sub/") || !strings.HasSuffix(filepath.Clean(out.Cwd), "sub") {
		t.Fatalf("approved run = %+v", out)
	}
	trustPath := filepath.Join(mgr.Store().Dir(), "run-config-trust.json")
	info, err := os.Stat(trustPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("trust store mode = %v err=%v", info, err)
	}
	list, err = c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if trusted := findRunConfigIn(t, list, "local", "echo"); !trusted.Trusted {
		t.Fatalf("trusted echo = %+v", trusted)
	}
	noApprove := baseReq
	if out, err := c.RunConfigRun(ctx, sid, noApprove); err != nil || out.ExitCode != 0 {
		t.Fatalf("trusted run without approve = %+v err=%v", out, err)
	}

	writeRunConfigJSON(t, localPath, []runConfigFileEntry{
		{ID: "echo", Name: "Local Echo", Command: "git rev-parse --is-inside-work-tree", Cwd: "sub", TimeoutSeconds: 5},
	})
	list, err = c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	changed := findRunConfigIn(t, list, "local", "echo")
	if changed.Trusted || changed.Fingerprint == echo.Fingerprint {
		t.Fatalf("changed config still trusted: %+v", changed)
	}
	if _, err := c.RunConfigRun(ctx, sid, baseReq); !runConfigHTTPStatus(err, 409) {
		t.Fatalf("old fingerprint err = %v", err)
	}
	if _, err := c.RunConfigRun(ctx, sid, protocol.RunConfigRunRequest{
		Source: changed.Source, ID: changed.ID, Fingerprint: changed.Fingerprint, Approve: true,
	}); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	link := filepath.Join(repo, "escape-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	writeRunConfigJSON(t, filepath.Join(repo, ".amate", "run.json"), []runConfigFileEntry{
		{ID: "escape", Command: "git rev-parse --is-inside-work-tree", Cwd: "escape-link", TimeoutSeconds: 5},
	})
	list, err = c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	escape := findRunConfigIn(t, list, "repo", "escape")
	if _, err := c.RunConfigRun(ctx, sid, protocol.RunConfigRunRequest{
		Source: escape.Source, ID: escape.ID, Fingerprint: escape.Fingerprint, Approve: true,
	}); !runConfigHTTPStatus(err, 400) {
		t.Fatalf("symlink escape run err = %v", err)
	}
	writeRunConfigJSON(t, filepath.Join(repo, ".amate", "run.json"), []runConfigFileEntry{
		{ID: "escape", Command: "git rev-parse --is-inside-work-tree", Cwd: "../outside", TimeoutSeconds: 5},
	})
	if _, err := c.RunConfigs(ctx, sid); !runConfigHTTPStatus(err, 400) {
		t.Fatalf("lexical path escape err = %v", err)
	}
}

func runConfigHTTPStatus(err error, status int) bool {
	var httpErr *client.HTTPError
	return errors.As(err, &httpErr) && httpErr.Status == status
}

func sessionIDForRepo(t *testing.T, c *client.Client) string {
	t.Helper()
	sessions, err := c.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.Cwd != "" {
			return s.ID
		}
	}
	t.Fatal("no session found")
	return ""
}

func helperCommand(t *testing.T, testName string) string {
	t.Helper()
	bin, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return strconv.Quote(bin) + " -test.run=^" + testName + "$"
}

func TestRunConfigExecutionBoundsTimeoutAndShutdown(t *testing.T) {
	repo := initRepo(t)
	c, srv, _ := runConfigTestSession(t, repo)
	sid := sessionIDForRepo(t, c)
	ctx := context.Background()
	configPath := filepath.Join(repo, ".amate", "run.json")
	t.Setenv("AMATE_RUN_CONFIG_OUTPUT", "1")
	writeRunConfigJSON(t, configPath, []runConfigFileEntry{{
		ID: "output", Command: helperCommand(t, "TestHelperRunConfigOutput"), TimeoutSeconds: 10,
	}})
	list, err := c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	outputCfg := list.Configs[0]
	out, err := c.RunConfigRun(ctx, sid, protocol.RunConfigRunRequest{
		Source: outputCfg.Source, ID: outputCfg.ID, Fingerprint: outputCfg.Fingerprint, Approve: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 0 || len(out.Output) != runConfigMaxOutput || !out.Truncated {
		t.Fatalf("bounded output = len %d exit %d truncated %v", len(out.Output), out.ExitCode, out.Truncated)
	}

	t.Setenv("AMATE_RUN_CONFIG_SLEEP", "1")
	t.Setenv("AMATE_RUN_CONFIG_READY", "")
	writeRunConfigJSON(t, configPath, []runConfigFileEntry{{
		ID: "sleep", Command: helperCommand(t, "TestHelperRunConfigSleep"), TimeoutSeconds: 1,
	}})
	list, err = c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	sleepCfg := list.Configs[0]
	start := time.Now()
	out, err = c.RunConfigRun(ctx, sid, protocol.RunConfigRunRequest{
		Source: sleepCfg.Source, ID: sleepCfg.ID, Fingerprint: sleepCfg.Fingerprint, Approve: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.TimedOut || out.Canceled || time.Since(start) > 5*time.Second {
		t.Fatalf("timed out run = %+v elapsed=%v", out, time.Since(start))
	}

	ready := filepath.Join(t.TempDir(), "ready")
	t.Setenv("AMATE_RUN_CONFIG_READY", ready)
	writeRunConfigJSON(t, configPath, []runConfigFileEntry{{
		ID: "shutdown", Command: helperCommand(t, "TestHelperRunConfigSleep"), TimeoutSeconds: 60,
	}})
	list, err = c.RunConfigs(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	shutdownCfg := list.Configs[0]
	done := make(chan error, 1)
	go func() {
		_, err := c.RunConfigRun(context.Background(), sid, protocol.RunConfigRunRequest{
			Source: shutdownCfg.Source, ID: shutdownCfg.ID, Fingerprint: shutdownCfg.Fingerprint, Approve: true,
		})
		done <- err
	}()
	waitFile(t, ready)
	closed := make(chan struct{})
	go func() {
		srv.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Server.Close blocked on active run configuration")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("active run configuration did not stop on Server.Close")
	}
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("run configuration did not start: %s", path)
}

func TestHelperRunConfigOutput(t *testing.T) {
	if os.Getenv("AMATE_RUN_CONFIG_OUTPUT") != "1" {
		return
	}
	fmt.Print(strings.Repeat("x", 70000))
}

func TestHelperRunConfigSleep(t *testing.T) {
	if os.Getenv("AMATE_RUN_CONFIG_SLEEP") != "1" {
		return
	}
	if ready := os.Getenv("AMATE_RUN_CONFIG_READY"); ready != "" {
		_ = os.WriteFile(ready, []byte("ready"), 0o600)
	}
	time.Sleep(30 * time.Second)
}
