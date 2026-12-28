//go:build !android && !ios

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestGitBranchesCheckoutAndCommitDetail(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	br, err := ReadGitBranches(ctx, dir)
	if err != nil || !br.IsRepo || br.Branch != "main" || len(br.Local) != 1 || br.Local[0] != "main" {
		t.Fatalf("branches: %+v err=%v", br, err)
	}
	if err := GitCheckout(ctx, dir, "feature", true); err != nil {
		t.Fatal(err)
	}
	br, _ = ReadGitBranches(ctx, dir)
	if br.Branch != "feature" || len(br.Local) != 2 {
		t.Fatalf("after create: %+v", br)
	}
	if err := GitCheckout(ctx, dir, "bad..name", true); err == nil {
		t.Fatal("invalid branch accepted")
	}
	if err := GitCheckout(ctx, dir, "main", false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644)
	gitCmd(t, dir, "add", "a.txt")
	commit, err := GitCommit(ctx, dir, "change a")
	if err != nil {
		t.Fatal(err)
	}
	detail, err := ReadGitCommitDetail(ctx, dir, commit.Hash)
	if err != nil || detail.Commit.ShortHash != commit.ShortHash || len(detail.Files) != 1 ||
		detail.Files[0].Path != "a.txt" || detail.Files[0].Patch == "" {
		t.Fatalf("detail: %+v err=%v", detail, err)
	}
	if _, err := ReadGitCommitDetail(ctx, dir, "--all"); err == nil {
		t.Fatal("option hash accepted")
	}
}
