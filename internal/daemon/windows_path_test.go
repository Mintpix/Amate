//go:build windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Windows drive roots are valid directory-browser paths and show up as
// quick roots.
func TestWindowsDriveRootAndUnicodeSpacePaths(t *testing.T) {
	base := t.TempDir()
	vol := filepath.VolumeName(base)
	if vol == "" {
		t.Fatal("temp dir has no volume")
	}
	root := vol + `\`
	gotRoot, err := resolveFSDirPath(root)
	if err != nil {
		t.Fatalf("resolve drive root %q: %v", root, err)
	}
	if filepath.Clean(gotRoot) != filepath.Clean(root) {
		t.Fatalf("resolved drive root = %q, want %q", gotRoot, root)
	}
	foundRoot := false
	for _, r := range quickDirRoots() {
		if strings.EqualFold(filepath.Clean(r.Path), filepath.Clean(root)) {
			foundRoot = true
			break
		}
	}
	if !foundRoot {
		t.Fatalf("quick roots missing %q: %+v", root, quickDirRoots())
	}

	// Backslashes, Unicode names and spaces survive resolution/listing.
	unicodeDir := filepath.Join(base, "空 格", "子 目 录")
	if err := os.MkdirAll(unicodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveFSDirPath(unicodeDir)
	if err != nil {
		t.Fatalf("resolve unicode/space path: %v", err)
	}
	want, err := filepath.EvalSymlinks(unicodeDir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("resolved unicode path = %q, want %q", got, want)
	}
	entries, err := listHostSubdirs(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "空 格" || entries[0].Path != filepath.Join(base, "空 格") {
		t.Fatalf("unicode/space child listing = %+v", entries)
	}
}

func TestWindowsFilesGitUnicodeSpaceAndProtectedAliases(t *testing.T) {
	dir := initRepo(t)
	rel := "目 录/文 件.txt"
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("hello\n世界\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Files inspector reads/listing preserves Unicode and spaces.
	res, err := ReadFile(dir, rel, 0)
	if err != nil || res.Content != "hello\n世界\n" {
		t.Fatalf("ReadFile unicode = %+v err=%v", res, err)
	}
	tree, err := ListFiles(dir, "目 录")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Entries) != 1 || tree.Entries[0].Name != "文 件.txt" ||
		tree.Entries[0].Path != rel {
		t.Fatalf("ListFiles unicode = %+v", tree.Entries)
	}

	// Git status/stage/scoped diff accept the same path.
	ctx := context.Background()
	st, err := ReadGitStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range st.Untracked {
		if e.Path == rel {
			found = true
		}
	}
	if !found {
		t.Fatalf("git untracked missing %q: %+v", rel, st.Untracked)
	}
	if err := GitStage(ctx, dir, []string{rel}, false); err != nil {
		t.Fatalf("stage unicode path: %v", err)
	}
	ds, err := ReadWorkspaceDiffScoped(ctx, dir, true, rel)
	if err != nil || len(ds.Files) != 1 || ds.Files[0].Path != rel {
		t.Fatalf("scoped diff unicode = %+v err=%v", ds, err)
	}

	// Windows-protected aliases, rooted paths and traversal are refused
	// before touching the filesystem.
	for _, p := range []string{
		".GIT/config", ".git./config", ".git /config",
		"CON", "NUL.txt", `\rooted`, `..\x`, "a\\..\\..\\x",
	} {
		if _, err := ResolveSafePath(dir, p); err == nil {
			t.Errorf("ResolveSafePath(%q) allowed", p)
		}
		if err := validRelPath(p); err == nil {
			t.Errorf("validRelPath(%q) allowed", p)
		}
	}
	if _, err := ResolveSafePath(dir, `目 录\文 件.txt`); err != nil {
		t.Errorf("backslash relative Unicode path rejected: %v", err)
	}
	if err := validRelPath(`目 录\文 件.txt`); err != nil {
		t.Errorf("validRelPath backslash Unicode rejected: %v", err)
	}
}

// Directory entries use protocol path separators (forward slash) while
// preserving original Unicode/spaces; backslash user requests work too.
func TestWindowsFilesBackslashRoundTrip(t *testing.T) {
	dir := t.TempDir()
	rel := "目录 一/文件 二.txt"
	abs := filepath.Join(dir, "目录 一", "文件 二.txt")
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree, err := ListFiles(dir, "")
	if err != nil || len(tree.Entries) != 1 {
		t.Fatalf("ListFiles root = %+v err=%v", tree.Entries, err)
	}
	if tree.Entries[0].Path != "目录 一" {
		t.Fatalf("entry path = %q", tree.Entries[0].Path)
	}
	back := strings.ReplaceAll(rel, "/", `\`)
	read, err := ReadFile(dir, back, 0)
	if err != nil || read.Path != rel || read.Content != "ok\n" {
		t.Fatalf("ReadFile backslash = %+v err=%v", read, err)
	}
}
