//go:build !android && !ios

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	amateskill "amate/skills/amate"
)

func TestSkillInstallAndStatus(t *testing.T) {
	dir := t.TempDir() // NEVER touch real $HOME

	// missing → status reports missing.
	out, _, rc := invokeArgs(t, "", "skill", "status", "--dir", dir)
	if rc != 0 || !strings.Contains(out, "missing") {
		t.Fatalf("status rc=%d out=%q", rc, out)
	}

	// install → installed; content is the embedded SKILL verbatim.
	out, _, rc = invokeArgs(t, "", "skill", "install", "--dir", dir)
	if rc != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("install rc=%d out=%q", rc, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil || string(data) != amateskill.SKILL {
		t.Fatalf("installed content differs: %v", err)
	}

	out, _, rc = invokeArgs(t, "", "skill", "status", "--dir", dir)
	if rc != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("status installed rc=%d out=%q", rc, out)
	}

	// Any byte difference → outdated.
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, rc = invokeArgs(t, "", "skill", "status", "--dir", dir)
	if rc != 0 || !strings.Contains(out, "outdated") {
		t.Fatalf("status outdated rc=%d out=%q", rc, out)
	}

	// Reinstall over an outdated file upgrades it in place.
	out, _, rc = invokeArgs(t, "", "skill", "install", "--dir", dir)
	if rc != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("upgrade rc=%d out=%q", rc, out)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if string(data) != amateskill.SKILL {
		t.Fatal("upgrade did not restore embedded content")
	}
}

// Install refuses a symlinked target — it must never write through.
func TestSkillInstallSymlinkRefused(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim.md")
	if err := os.WriteFile(victim, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "SKILL.md")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	_, _, rc := invokeArgs(t, "", "skill", "install", "--dir", dir)
	if rc == 0 {
		t.Fatal("install over symlink succeeded")
	}
	data, _ := os.ReadFile(victim)
	if string(data) != "precious" {
		t.Fatal("victim file was clobbered")
	}
}

// Default target lands under $HOME/.agents/skills/amate — never the
// real home: t.Setenv HOME + no --dir.
func TestSkillInstallDefaultHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows path — real home never touched
	out, _, rc := invokeArgs(t, "", "skill", "install")
	if rc != 0 {
		t.Fatalf("install rc=%d out=%q", rc, out)
	}
	want := filepath.Join(home, ".agents", "skills", "amate", "SKILL.md")
	if !strings.Contains(out, want) {
		t.Fatalf("installed path %q missing %s", out, want)
	}
	if data, err := os.ReadFile(want); err != nil || string(data) != amateskill.SKILL {
		t.Fatalf("installed content: %v", err)
	}
	// Status sees the same default location.
	out, _, rc = invokeArgs(t, "", "skill", "status")
	if rc != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("status rc=%d out=%q", rc, out)
	}
}

// invokeArgs is invoke() without the daemon URL (skill needs none).
func invokeArgs(t *testing.T, in string, args ...string) (string, string, int) {
	t.Helper()
	var out, errw strings.Builder
	rc := runIO(args, strings.NewReader(in), &out, &errw)
	return out.String(), errw.String(), rc
}

// `amate mcp` wires stdin → the MCP server → stdout frames.
func TestMCPSubcommandWiring(t *testing.T) {
	d := newCLIDaemon(t)
	var out, errw strings.Builder
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"brief_save","arguments":{"title":"wired"}}}` + "\n"
	rc := runIO([]string{"mcp", "--url", d.URL}, strings.NewReader(in), &out, &errw)
	if rc != 0 {
		t.Fatalf("mcp rc=%d err=%q", rc, errw.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 frames, got %d: %q", len(lines), out.String())
	}
	var initRes map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &initRes); err != nil {
		t.Fatal(err)
	}
	if initRes["id"] != float64(1) {
		t.Fatalf("init id %v", initRes["id"])
	}
	var callRes map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &callRes); err != nil {
		t.Fatal(err)
	}
	// The brief tool hit the fake daemon: result content carries b-9.
	if !strings.Contains(lines[1], "b-9") {
		t.Fatalf("brief_save result missing b-9: %q", lines[1])
	}
}
