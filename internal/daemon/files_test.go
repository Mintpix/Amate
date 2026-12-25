//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveSafePathRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(root, "ok.txt"), "ok")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")

	// Normal relative paths resolve inside root.
	for _, rel := range []string{"", ".", "ok.txt", "sub/new.txt"} {
		p, err := ResolveSafePath(root, rel)
		if err != nil {
			t.Errorf("ResolveSafePath(%q): %v", rel, err)
		} else if !strings.HasPrefix(p, root) {
			t.Errorf("ResolveSafePath(%q) = %q outside root", rel, p)
		}
	}

	// Traversal, absolute, and NUL paths are refused.
	for _, rel := range []string{
		"../secret.txt", "a/../../secret.txt", "/etc/passwd",
		outside, outside + "/secret.txt", "a\x00b",
	} {
		if _, err := ResolveSafePath(root, rel); err == nil {
			t.Errorf("ResolveSafePath(%q) allowed escape", rel)
		}
	}

	// Symlinked file escaping root is refused.
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if _, err := ResolveSafePath(root, "link.txt"); err == nil {
		t.Error("symlink file escaping root allowed")
	}
	// Symlinked DIRECTORY escaping root is refused for children too.
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSafePath(root, "linkdir/secret.txt"); err == nil {
		t.Error("symlinked dir escape allowed")
	}
	// A symlink pointing INSIDE root is fine.
	writeFile(t, filepath.Join(root, "sub/inside.txt"), "in")
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "inlink")); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSafePath(root, "inlink/inside.txt"); err != nil {
		t.Errorf("internal symlink rejected: %v", err)
	}
}

func TestListFilesTree(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "b.txt"), "b")
	writeFile(t, filepath.Join(root, "A.txt"), "a")
	writeFile(t, filepath.Join(root, "sub/c.txt"), "c")
	writeFile(t, filepath.Join(root, ".git/config"), "git")
	writeFile(t, filepath.Join(root, WorktreesDir+"/wt/x"), "wt")

	res, err := ListFiles(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Cwd != root || res.Path != "" {
		t.Fatalf("meta: %+v", res)
	}
	var names []string
	for _, e := range res.Entries {
		names = append(names, e.Name)
	}
	// dirs first, then case-insensitive name; .git and .amate-worktrees skipped.
	if got, want := strings.Join(names, ","), "sub,A.txt,b.txt"; got != want {
		t.Fatalf("root entries = %s, want %s", got, want)
	}
	if !res.Entries[0].IsDir || res.Entries[0].Path != "sub" {
		t.Fatalf("dir entry: %+v", res.Entries[0])
	}
	if res.Entries[1].Path != "A.txt" || res.Entries[1].Size != 1 {
		t.Fatalf("file entry: %+v", res.Entries[1])
	}

	// Nested listing carries workspace-relative POSIX paths.
	sub, err := ListFiles(root, "sub")
	if err != nil {
		t.Fatal(err)
	}
	if sub.Path != "sub" || len(sub.Entries) != 1 || sub.Entries[0].Path != "sub/c.txt" {
		t.Fatalf("nested: %+v", sub.Entries)
	}

	// Listing a file is refused; listing an escape is refused.
	if _, err := ListFiles(root, "b.txt"); err == nil {
		t.Error("listing a file allowed")
	}
	if _, err := ListFiles(root, "../"); err == nil {
		t.Error("listing escape allowed")
	}

	// Escaping symlinks are skipped from listings.
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "x")
	if err := os.Symlink(outside, filepath.Join(root, "vanish")); err == nil {
		res, err = ListFiles(root, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range res.Entries {
			if e.Name == "vanish" {
				t.Errorf("escaping symlink listed: %+v", e)
			}
		}
	}
}

// Internal absolute symlinks (allowed by ResolveSafePath) must actually
// be readable/listable through resolved real paths while user-facing
// paths keep the original lexical form.
func TestFilesInternalAbsoluteSymlinkAccess(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub/inside.txt"), "hello\n")
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "inlink")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "sub/inside.txt"), filepath.Join(root, "filelink.txt")); err != nil {
		t.Fatal(err)
	}

	res, err := ReadFile(root, "filelink.txt", 0)
	if err != nil || res.Path != "filelink.txt" || res.Content != "hello\n" {
		t.Fatalf("read internal file link: %+v err=%v", res, err)
	}
	res, err = ReadFile(root, "inlink/inside.txt", 0)
	if err != nil || res.Path != "inlink/inside.txt" || res.Content != "hello\n" {
		t.Fatalf("read through internal dir link: %+v err=%v", res, err)
	}
	tree, err := ListFiles(root, "")
	if err != nil {
		t.Fatal(err)
	}
	foundLink := false
	for _, e := range tree.Entries {
		if e.Name == "inlink" {
			foundLink = true
			if !e.IsDir || e.Path != "inlink" {
				t.Errorf("internal dir link entry: %+v", e)
			}
		}
	}
	if !foundLink {
		t.Fatalf("internal symlink dir missing from root listing: %+v", tree.Entries)
	}
	sub, err := ListFiles(root, "inlink")
	if err != nil {
		t.Fatal(err)
	}
	if sub.Path != "inlink" || len(sub.Entries) != 1 || sub.Entries[0].Path != "inlink/inside.txt" {
		t.Fatalf("list through internal dir link: %+v", sub)
	}
}

// Protected directory names are rejected lexically even when .git or
// .amate-worktrees is itself an internal symlink whose resolved real
// path has a different name.
func TestFilesProtectedLexicalSymlinkNames(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "realgit/config"), "git")
	writeFile(t, filepath.Join(root, "realwt/wt/x"), "wt")
	writeFile(t, filepath.Join(root, "ok.txt"), "ok")
	if err := os.Symlink(filepath.Join(root, "realgit"), filepath.Join(root, ".git")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "realwt"), filepath.Join(root, WorktreesDir)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		".git", ".git/config", "./realgit/../.git/config",
		WorktreesDir, WorktreesDir + "/wt/x",
	} {
		if _, err := ResolveSafePath(root, p); err == nil {
			t.Errorf("ResolveSafePath(%q) allowed lexical protected name", p)
		}
		if _, err := ListFiles(root, p); err == nil {
			t.Errorf("ListFiles(%q) allowed lexical protected name", p)
		}
		if _, err := ReadFile(root, p, 0); err == nil {
			t.Errorf("ReadFile(%q) allowed lexical protected name", p)
		}
	}
}

func TestFilesProtectedAndNonRegular(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git/config"), "git")
	writeFile(t, filepath.Join(root, WorktreesDir+"/wt/x"), "wt")
	writeFile(t, filepath.Join(root, "ok.txt"), "ok")

	for _, p := range []string{".git", ".git/config", WorktreesDir, WorktreesDir + "/wt/x"} {
		if _, err := ResolveSafePath(root, p); err == nil {
			t.Errorf("ResolveSafePath(%q) allowed protected path", p)
		}
		if _, err := ListFiles(root, p); err == nil {
			t.Errorf("ListFiles(%q) allowed protected path", p)
		}
		if _, err := ReadFile(root, p, 0); err == nil {
			t.Errorf("ReadFile(%q) allowed protected path", p)
		}
	}
	if err := os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "gitlink")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, WorktreesDir), filepath.Join(root, "wtlink")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"gitlink", "gitlink/config", "wtlink", "wtlink/wt/x"} {
		if _, err := ResolveSafePath(root, p); err == nil {
			t.Errorf("ResolveSafePath(%q) allowed protected alias", p)
		}
		if _, err := ListFiles(root, p); err == nil {
			t.Errorf("ListFiles(%q) allowed protected alias", p)
		}
		if _, err := ReadFile(root, p, 0); err == nil {
			t.Errorf("ReadFile(%q) allowed protected alias", p)
		}
	}
	tree, err := ListFiles(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Entries) != 1 || tree.Entries[0].Name != "ok.txt" {
		t.Fatalf("protected aliases leaked into listing: %+v", tree.Entries)
	}

	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "fifo"), filepath.Join(root, "fifolink")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fifo", "fifolink"} {
		done := make(chan error, 1)
		go func(name string) {
			_, err := ReadFile(root, name, 0)
			done <- err
		}(name)
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("ReadFile(%q) accepted non-regular file", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ReadFile(%q) blocked on non-regular file", name)
		}
		// Listing a FIFO or a symlink to a FIFO must fail promptly
		// instead of blocking before the type check.
		listDone := make(chan error, 1)
		go func(name string) {
			_, err := ListFiles(root, name)
			listDone <- err
		}(name)
		select {
		case err := <-listDone:
			if err == nil {
				t.Errorf("ListFiles(%q) accepted non-directory", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ListFiles(%q) blocked on non-regular file", name)
		}
	}
}

// Truncation cuts at maxBytes and only removes an incomplete trailing
// UTF-8 rune; valid Unicode boundaries are never misclassified.
func TestReadFileUnicodeTruncation(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name    string
		content string
		max     int64
		want    string
		trunc   bool
	}{
		{"aaé", "aaé", 3, "aa", true},
		{"aaé", "aaé", 4, "aaé", false},
		{"aaaé", "aaaé", 4, "aaa", true},
		{"aébb", "aébb", 4, "aéb", true},
		{"emoji", "a😀b", 4, "a", true},
		{"emoji-full", "a😀b", 6, "a😀b", false},
		{"ascii", "0123456789", 5, "01234", true},
	}
	for i, c := range cases {
		name := c.name + string(rune('a'+i)) + ".txt"
		writeFile(t, filepath.Join(root, name), c.content)
		res, err := ReadFile(root, name, c.max)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res.Content != c.want || res.Truncated != c.trunc || res.Binary {
			t.Errorf("%s max=%d: content=%q truncated=%v binary=%v; want %q trunc=%v",
				c.name, c.max, res.Content, res.Truncated, res.Binary, c.want, c.trunc)
		}
		if !utf8.ValidString(res.Content) || int64(len(res.Content)) > c.max {
			t.Errorf("%s: invalid or oversized content %q", c.name, res.Content)
		}
	}
	// Invalid UTF-8 is binary (untruncated and when invalid bytes remain
	// after a truncation trim).
	writeFile(t, filepath.Join(root, "bad.txt"), string([]byte{'a', 0xff, 0xfe}))
	if res, err := ReadFile(root, "bad.txt", 0); err != nil || !res.Binary || res.Content != "" {
		t.Fatalf("invalid utf8 read: %+v err=%v", res, err)
	}
	writeFile(t, filepath.Join(root, "badtail.txt"), string([]byte{0xff, 'a', 'b', 0xc3, 0xa9}))
	if res, err := ReadFile(root, "badtail.txt", 4); err != nil || !res.Binary {
		t.Fatalf("invalid+truncated read: %+v err=%v", res, err)
	}

	// File names preserve surrounding spaces (posixRel does not trim).
	writeFile(t, filepath.Join(root, " sp .txt "), "x\n")
	res, err := ReadFile(root, " sp .txt ", 0)
	if err != nil || res.Path != " sp .txt " || res.Content != "x\n" {
		t.Fatalf("spaced name read: %+v err=%v", res, err)
	}
	tree, err := ListFiles(root, "")
	if err != nil {
		t.Fatal(err)
	}
	foundSpaced := false
	for _, e := range tree.Entries {
		if e.Name == " sp .txt " && e.Path == " sp .txt " {
			foundSpaced = true
		}
	}
	if !foundSpaced {
		t.Errorf("spaced filename not preserved in listing: %+v", tree.Entries)
	}
}

func TestReadFileTextBinaryTruncate(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "text.txt"), "line1\nline2\nline3")
	writeFile(t, filepath.Join(root, "empty.txt"), "")
	writeFile(t, filepath.Join(root, "bin.dat"), string([]byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0x02}))
	writeFile(t, filepath.Join(root, "sub/deep.txt"), "deep\n")

	// Text: exact content + line count + size.
	res, err := ReadFile(root, "text.txt", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Binary || res.Truncated || res.Content != "line1\nline2\nline3" ||
		res.LineCount != 3 || res.Size != int64(len(res.Content)) || res.Path != "text.txt" {
		t.Fatalf("text read: %+v", res)
	}
	// Empty file: 0 lines.
	res, err = ReadFile(root, "empty.txt", 0)
	if err != nil || res.LineCount != 0 || res.Content != "" || res.Binary {
		t.Fatalf("empty read: %+v", res)
	}
	// Binary: marked, content withheld.
	res, err = ReadFile(root, "bin.dat", 0)
	if err != nil || !res.Binary || res.Content != "" {
		t.Fatalf("binary read: %+v", res)
	}
	// Nested relative path.
	res, err = ReadFile(root, "sub/deep.txt", 0)
	if err != nil || res.Content != "deep\n" || res.LineCount != 1 || res.Path != "sub/deep.txt" {
		t.Fatalf("nested read: %+v", res)
	}
	// Truncation cap: content stops at maxBytes, Truncated=true, full Size.
	big := strings.Repeat("0123456789", 100) // 1000 bytes, no newline
	writeFile(t, filepath.Join(root, "big.txt"), big)
	res, err = ReadFile(root, "big.txt", 40)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Content) != 40 || res.Size != 1000 || res.LineCount != 1 {
		t.Fatalf("truncated read: %+v", res)
	}

	// Directory and escapes are refused.
	if _, err := ReadFile(root, "sub", 0); err == nil {
		t.Error("reading a directory allowed")
	}
	if _, err := ReadFile(root, "../text.txt", 0); err == nil {
		t.Error("reading escape allowed")
	}
	if _, err := ReadFile(root, "missing.txt", 0); err == nil {
		t.Error("reading missing file allowed")
	}
}
