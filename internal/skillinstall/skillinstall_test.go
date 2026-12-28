package skillinstall

import (
	"os"
	"path/filepath"
	"testing"

	amateskill "amate/skills/amate"
)

func TestInstallStatusAndUpdate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "amate")
	st, err := Status(dir)
	if err != nil || st.Status != "missing" || st.Path != filepath.Join(dir, "SKILL.md") {
		t.Fatalf("missing status = %+v err=%v", st, err)
	}
	st, err = Install(dir)
	if err != nil || st.Status != "installed" {
		t.Fatalf("install = %+v err=%v", st, err)
	}
	data, err := os.ReadFile(st.Path)
	if err != nil || string(data) != amateskill.SKILL {
		t.Fatalf("installed content mismatch: err=%v len=%d", err, len(data))
	}
	if err := os.WriteFile(st.Path, []byte("old skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = Status(dir)
	if err != nil || st.Status != "outdated" {
		t.Fatalf("outdated status = %+v err=%v", st, err)
	}
	if _, err := Install(dir); err != nil {
		t.Fatal(err)
	}
	st, err = Status(dir)
	if err != nil || st.Status != "installed" {
		t.Fatalf("reinstalled status = %+v err=%v", st, err)
	}
}

func TestInstallRefusesSymlinkAndDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "amate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "SKILL.md")
	if err := os.Symlink(victim, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := Install(dir); err == nil {
		t.Fatal("expected symlink refusal")
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep me" {
		t.Fatalf("symlink target was modified: %q", data)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(dir); err == nil {
		t.Fatal("expected directory refusal")
	}
}
