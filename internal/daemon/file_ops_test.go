//go:build !android && !ios

package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"amate/internal/protocol"
)

func TestWriteFileConflictAndForce(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	read, err := ReadFile(root, "a.txt", 0)
	if err != nil || read.Version == "" {
		t.Fatalf("ReadFile version: %+v err=%v", read, err)
	}
	res, err := WriteFile(root, "a.txt", protocol.FileWriteRequest{
		Path: "a.txt", Content: "two", BaseVersion: read.Version,
	})
	if err != nil || res.Version == read.Version {
		t.Fatalf("valid save: %+v err=%v", res, err)
	}
	_, err = WriteFile(root, "a.txt", protocol.FileWriteRequest{
		Path: "a.txt", Content: "stale", BaseVersion: read.Version,
	})
	if !errors.Is(err, ErrFileConflict) {
		t.Fatalf("stale save err = %v, want conflict", err)
	}
	res, err = WriteFile(root, "a.txt", protocol.FileWriteRequest{
		Path: "a.txt", Content: "forced", BaseVersion: read.Version, Force: true,
	})
	if err != nil || res.Size != int64(len("forced")) {
		t.Fatalf("force save: %+v err=%v", res, err)
	}
	if _, err := WriteFile(root, "a.txt", protocol.FileWriteRequest{
		Path: "a.txt", Content: "x", Create: true,
	}); err == nil {
		t.Fatal("create-only overwrote an existing file")
	}
	if _, err := WriteFile(root, "new.txt", protocol.FileWriteRequest{
		Path: "new.txt", Content: "fresh", Create: true,
	}); err != nil {
		t.Fatalf("create new: %v", err)
	}
}

func TestFileMutationsStayInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	if err := FileMkdir(root, "sub"); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(filepath.Dir(root), "outside.txt")
	if err := os.WriteFile(secret, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(secret) })
	if _, err := WriteFile(root, "../outside.txt", protocol.FileWriteRequest{
		Path: "../outside.txt", Content: "bad",
	}); err == nil {
		t.Fatal("escape write succeeded")
	}
	if err := FileRename(root, "sub", ".git"); err == nil {
		t.Fatal("rename into protected path succeeded")
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := FileRename(root, "sub/x.txt", "sub/y.txt"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := FileDelete(root, "sub"); err != nil {
		t.Fatalf("delete dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "sub")); !os.IsNotExist(err) {
		t.Fatalf("sub still exists: %v", err)
	}
}
