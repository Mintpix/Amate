//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"amate/internal/client"
	"amate/internal/config"
	"amate/internal/protocol"
)

func TestStartLocalDaemonSmoke(t *testing.T) {
	// Keep Local-mode persistent data inside the test's temp cache dir,
	// never the developer's real cache or a shared /tmp path.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))

	url, token, stop, err := startLocalDaemon(context.Background())
	if err != nil {
		t.Fatalf("startLocalDaemon: %v", err)
	}
	if stop == nil {
		t.Fatal("no stop func")
	}
	t.Cleanup(stop)

	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("local url = %q, want loopback ephemeral", url)
	}
	if len(token) < 32 {
		t.Fatalf("random token too short: %d", len(token))
	}

	// /healthz requires the bearer token too (M0 contract) and answers
	// 200 when given it.
	resp0, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatalf("healthz no-token: %v", err)
	}
	_ = resp0.Body.Close()
	if resp0.StatusCode != 401 {
		t.Fatalf("healthz without token = %d, want 401", resp0.StatusCode)
	}
	hreq, _ := http.NewRequest(http.MethodGet, url+"/healthz", nil)
	hreq.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("healthz status = %d, want 200", resp.StatusCode)
	}

	// A protected route requires the generated bearer token.
	req, _ := http.NewRequest(http.MethodGet, url+"/api/v1/sessions", nil)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sessions no-token: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("sessions without token = %d, want 401", resp2.StatusCode)
	}
	req2, _ := http.NewRequest(http.MethodGet, url+"/api/v1/sessions", nil)
	req2.Header.Set("Authorization", "Bearer "+token)
	resp3, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("sessions with token: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != 200 {
		t.Fatalf("sessions with token = %d, want 200", resp3.StatusCode)
	}

	// Stop shuts the listener down and is idempotent.
	stop()
	stop()
	if _, err := http.Get(url + "/healthz"); err == nil {
		t.Fatal("daemon still answering after stop")
	}
}

func getLocalHostInfo(t *testing.T, url, token string) protocol.HostInfo {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url+"/api/v1/host/info", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("host info: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host info status = %d", resp.StatusCode)
	}
	var info protocol.HostInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode host info: %v", err)
	}
	return info
}

func writeFakePi(t *testing.T, script, marker string) {
	t.Helper()
	escaped := strings.ReplaceAll(marker, "'", `'\''`)
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + escaped + "'\nexec sleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// waitLocalFile waits until the fake pi argument marker has at least two
// complete newline-terminated lines. A single shell printf can deliver its
// arguments in separate writes, so an early read may observe only
// `--mode\n` before `rpc\n` arrives on a fast host.
func waitLocalFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 && data[len(data)-1] == '\n' {
			text := string(data)
			if len(strings.Split(strings.TrimSuffix(text, "\n"), "\n")) >= 2 {
				return text
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s never reached 2 lines", path)
	return ""
}

func localSessionIDs(t *testing.T, c *client.Client) map[string]bool {
	t.Helper()
	list, err := c.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	out := map[string]bool{}
	for _, s := range list {
		out[s.ID] = true
	}
	return out
}

// Desktop Local path updates happen in place on the running manager:
// endpoint, token and existing sessions survive, new sessions use the
// updated override, and clearing restores PATH detection.
func TestLocalDaemonUpdatesAgentPathsInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script override launch test")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("AMATE_PI_BIN", "")
	t.Setenv("AMATE_AGY_BIN", "")
	dir := t.TempDir()
	marker1 := filepath.Join(dir, "ran1.txt")
	script1 := filepath.Join(dir, "fake-pi-1.sh")
	writeFakePi(t, script1, marker1)
	missingAgy := filepath.Join(dir, "missing-agy")
	url, token, update, stop, err := startLocalDaemonManaged(context.Background(), script1, missingAgy)
	if err != nil {
		t.Fatalf("start with overrides: %v", err)
	}
	t.Cleanup(stop)
	info := getLocalHostInfo(t, url, token)
	if !info.PiFound || info.PiPath != script1 {
		t.Fatalf("host info pi = %+v, want found %q", info, script1)
	}
	if info.AgyFound {
		t.Fatalf("missing agy override reported found: %+v", info)
	}
	ctx := context.Background()
	c := client.New(url, token)
	s1, err := c.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: dir})
	if err != nil {
		t.Fatalf("create first session: %v", err)
	}
	if got := waitLocalFile(t, marker1); !strings.Contains(got, "--mode") || !strings.Contains(got, "rpc") {
		t.Fatalf("initial override pi args = %q", got)
	}

	// Update while session 1 is live: no restart, same endpoint/token.
	marker2 := filepath.Join(dir, "ran2.txt")
	script2 := filepath.Join(dir, "fake-pi-2.sh")
	writeFakePi(t, script2, marker2)
	update(script2, missingAgy)
	info = getLocalHostInfo(t, url, token)
	if !info.PiFound || info.PiPath != script2 {
		t.Fatalf("updated host info pi = %+v, want %q", info, script2)
	}
	if ids := localSessionIDs(t, c); !ids[s1.ID] {
		t.Fatalf("existing session %s lost after path update: %v", s1.ID, ids)
	}
	s2, err := c.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: dir})
	if err != nil {
		t.Fatalf("create second session: %v", err)
	}
	if got := waitLocalFile(t, marker2); !strings.Contains(got, "--mode") || !strings.Contains(got, "rpc") {
		t.Fatalf("updated override pi args = %q", got)
	}
	if ids := localSessionIDs(t, c); !ids[s1.ID] || !ids[s2.ID] {
		t.Fatalf("sessions after update = %v, want %s and %s", ids, s1.ID, s2.ID)
	}

	// Clear overrides: same daemon endpoint/token/sessions, PATH discovery.
	binDir := t.TempDir()
	pathPi := filepath.Join(binDir, "pi")
	marker3 := filepath.Join(dir, "ran3.txt")
	writeFakePi(t, pathPi, marker3)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	update("", "")
	info = getLocalHostInfo(t, url, token)
	if !info.PiFound || info.PiPath != pathPi {
		t.Fatalf("cleared override host info pi = %+v, want PATH pi %q", info, pathPi)
	}
	if ids := localSessionIDs(t, c); !ids[s1.ID] || !ids[s2.ID] {
		t.Fatalf("sessions lost after clearing paths: %v", ids)
	}
	s3, err := c.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: dir})
	if err != nil {
		t.Fatalf("create third session: %v", err)
	}
	if got := waitLocalFile(t, marker3); !strings.Contains(got, "--mode") || !strings.Contains(got, "rpc") {
		t.Fatalf("PATH pi args = %q", got)
	}
	if ids := localSessionIDs(t, c); !ids[s1.ID] || !ids[s2.ID] || !ids[s3.ID] {
		t.Fatalf("sessions after clear = %v, want all three", ids)
	}
}

// Native window appearance follows the canonical persisted scheme name,
// covering legacy "light", canonical github-light, and all dark schemes.
func TestNativeThemeFollowsPersistedScheme(t *testing.T) {
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if got := nativeThemeFor(store); got != mygo.ThemeDark {
		t.Fatalf("default native theme = %v, want dark", got)
	}
	for _, scheme := range []string{"light", config.ThemeGitHubLight} {
		if err := store.SetTheme(scheme); err != nil {
			t.Fatal(err)
		}
		if got := nativeThemeFor(config.OpenPath(filepath.Join(t.TempDir(), "unused.json"))); got != mygo.ThemeDark {
			t.Fatalf("empty store theme = %v", got)
		}
		if got := nativeThemeFor(store); got != mygo.ThemeLight {
			t.Fatalf("scheme %q native theme = %v, want light", scheme, got)
		}
	}
	for _, scheme := range []string{config.ThemeGitHubDark, config.ThemeTokyoNight,
		config.ThemeCatppuccinMocha, config.ThemeGruvboxDark} {
		if err := store.SetTheme(scheme); err != nil {
			t.Fatal(err)
		}
		if got := nativeThemeFor(store); got != mygo.ThemeDark {
			t.Fatalf("scheme %q native theme = %v, want dark", scheme, got)
		}
	}
}

func TestStartLocalDaemonHonorsContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))

	ctx, cancel := context.WithCancel(context.Background())
	url, _, stop, err := startLocalDaemon(ctx)
	if err != nil {
		t.Fatalf("startLocalDaemon: %v", err)
	}
	t.Cleanup(stop)
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := http.Get(url + "/healthz"); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon still answering after context cancellation")
}
