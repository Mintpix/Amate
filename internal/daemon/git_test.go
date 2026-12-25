//go:build !android && !ios

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"amate/internal/protocol"
)

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-b", "main")
	gitCmd(t, dir, "config", "user.email", "t@t")
	gitCmd(t, dir, "config", "user.name", "t")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	gitCmd(t, dir, "add", "a.txt")
	gitCmd(t, dir, "commit", "-m", "init")
	return dir
}

func TestReadWorkspaceDiffNotARepo(t *testing.T) {
	d, err := ReadWorkspaceDiff(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if d.IsRepo || d.Clean || len(d.Files) != 0 {
		t.Fatalf("non-repo diff: %+v", d)
	}
}

func TestReadWorkspaceDiffStates(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	// modified (unstaged)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)
	// staged new file
	os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("s\n"), 0o644)
	gitCmd(t, dir, "add", "staged.txt")
	// untracked
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("u1\nu2\n"), 0o644)

	d, err := ReadWorkspaceDiff(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsRepo || d.Branch != "main" || d.Clean {
		t.Fatalf("diff meta: %+v", d)
	}
	byPath := map[string]struct {
		status         string
		added, removed int
	}{}
	for _, f := range d.Files {
		byPath[f.Path] = struct {
			status         string
			added, removed int
		}{f.Status, f.Added, f.Removed}
	}
	if f, ok := byPath["a.txt"]; !ok || f.status != "modified" || f.added != 1 || f.removed != 0 {
		t.Errorf("a.txt: %+v", byPath["a.txt"])
	}
	if f, ok := byPath["staged.txt"]; !ok || f.status != "added" || f.added != 1 {
		t.Errorf("staged.txt: %+v", byPath["staged.txt"])
	}
	if f, ok := byPath["new.txt"]; !ok || f.status != "untracked" || f.added != 2 {
		t.Errorf("new.txt: %+v", byPath["new.txt"])
	}

	// deleted file
	os.Remove(filepath.Join(dir, "a.txt"))
	d, err = ReadWorkspaceDiff(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var aDeleted bool
	for _, f := range d.Files {
		if f.Path == "a.txt" && f.Status == "deleted" {
			aDeleted = true
		}
	}
	if !aDeleted {
		t.Errorf("deletion not detected: %+v", d.Files)
	}
}

func TestReadWorkspaceDiffClean(t *testing.T) {
	dir := initRepo(t)
	d, err := ReadWorkspaceDiff(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsRepo || !d.Clean || len(d.Files) != 0 {
		t.Fatalf("clean repo diff: %+v", d)
	}
}

// --- M4: full git ops ----------------------------------------------------

// Full lifecycle: untracked → stage → staged diff → unstage → discard
// → stage → commit → log, with path-traversal refusal.
func TestGitOpsLifecycle(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	// Untracked file shows up in status's untracked bucket.
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("one\ntwo\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\nmod\n"), 0o644)
	st, err := ReadGitStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || st.Branch != "main" || st.Clean {
		t.Fatalf("status meta: %+v", st)
	}
	get := func(es []protocol.GitFileEntry, p string) *protocol.GitFileEntry {
		for i := range es {
			if es[i].Path == p {
				return &es[i]
			}
		}
		return nil
	}
	if e := get(st.Untracked, "f.txt"); e == nil || e.Status != "untracked" || e.Added != 2 {
		t.Fatalf("untracked f.txt: %+v", st.Untracked)
	}
	if e := get(st.Unstaged, "a.txt"); e == nil || e.Status != "modified" || e.Added != 1 || e.Staged {
		t.Fatalf("unstaged a.txt: %+v", st.Unstaged)
	}

	// Stage f.txt only → staged bucket + staged diff.
	if err := GitStage(ctx, dir, []string{"f.txt"}, false); err != nil {
		t.Fatal(err)
	}
	st, _ = ReadGitStatus(ctx, dir)
	if e := get(st.Staged, "f.txt"); e == nil || e.Status != "added" || !e.Staged {
		t.Fatalf("staged f.txt: %+v", st.Staged)
	}
	ds, err := ReadWorkspaceDiffScoped(ctx, dir, true, "")
	if err != nil || len(ds.Files) != 1 || ds.Files[0].Path != "f.txt" || ds.Files[0].Added != 2 {
		t.Fatalf("staged diff: %+v", ds)
	}
	// Path-scoped diff.
	ds, err = ReadWorkspaceDiffScoped(ctx, dir, false, "a.txt")
	if err != nil || len(ds.Files) != 1 || ds.Files[0].Path != "a.txt" {
		t.Fatalf("scoped diff: %+v", ds)
	}

	// Unstage → back to untracked; unstaged diff untouched.
	if err := GitUnstage(ctx, dir, []string{"f.txt"}, false); err != nil {
		t.Fatal(err)
	}
	st, _ = ReadGitStatus(ctx, dir)
	if len(st.Staged) != 0 || get(st.Untracked, "f.txt") == nil {
		t.Fatalf("after unstage: %+v", st)
	}

	// Discard the untracked file → gone from disk.
	if err := GitDiscard(ctx, dir, []string{"f.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); !os.IsNotExist(err) {
		t.Fatalf("discarded file still exists: %v", err)
	}

	// Discard a tracked modification → content restored.
	if err := GitDiscard(ctx, dir, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "one\n" {
		t.Fatalf("discard restored %q", data)
	}
	st, _ = ReadGitStatus(ctx, dir)
	if !st.Clean {
		t.Fatalf("status after discard: %+v", st)
	}

	// Stage-all → commit → log shows it.
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte("see\n"), 0o644)
	if err := GitStage(ctx, dir, nil, true); err != nil {
		t.Fatal(err)
	}
	res, err := GitCommit(ctx, dir, "add c")
	if err != nil {
		t.Fatal(err)
	}
	if res.Hash == "" || res.ShortHash == "" || res.Summary != "add c" {
		t.Fatalf("commit result %+v", res)
	}
	log, err := ReadGitLog(ctx, dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !log.IsRepo || len(log.Commits) != 2 || log.Commits[0].Subject != "add c" ||
		len(log.Commits[0].Parents) != 1 || log.Commits[0].Author != "t" ||
		log.Commits[0].Date.IsZero() {
		t.Fatalf("log %+v", log.Commits)
	}
	st, _ = ReadGitStatus(ctx, dir)
	if !st.Clean {
		t.Fatalf("post-commit status: %+v", st)
	}
}

// Path traversal / .git / absolute paths are refused before any git
// invocation or filesystem removal.
func TestGitPathsRejected(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	for _, p := range []string{"../x", "a/../../x", "/etc/passwd", ".git", ".git/config", "."} {
		if err := GitStage(ctx, dir, []string{p}, false); err == nil {
			t.Errorf("stage %q allowed", p)
		}
		if err := GitUnstage(ctx, dir, []string{p}, false); err == nil {
			t.Errorf("unstage %q allowed", p)
		}
		if err := GitDiscard(ctx, dir, []string{p}); err == nil {
			t.Errorf("discard %q allowed", p)
		}
		if _, err := ReadWorkspaceDiffScoped(ctx, dir, false, p); err == nil {
			t.Errorf("scoped diff %q allowed", p)
		}
	}
	// An escape must leave the outside file intact.
	outside := filepath.Join(filepath.Dir(dir), "victim.txt")
	os.WriteFile(outside, []byte("safe"), 0o644)
	_ = GitDiscard(ctx, dir, []string{"../victim.txt"})
	if data, err := os.ReadFile(outside); err != nil || string(data) != "safe" {
		t.Fatal("escape discard removed outside file")
	}
}

// Staged-new (never committed) discard restores from the index and
// preserves the staged entry (checkout -- never touches the index);
// empty commit message is rejected; non-repo behaves sanely.
func TestGitOpsEdgeCases(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	os.WriteFile(filepath.Join(dir, "n.txt"), []byte("x\n"), 0o644)
	gitCmd(t, dir, "add", "n.txt") // staged-new
	if err := GitDiscard(ctx, dir, []string{"n.txt"}); err != nil {
		t.Fatal(err)
	}
	st, _ := ReadGitStatus(ctx, dir)
	found := false
	for _, e := range st.Staged {
		if e.Path == "n.txt" && e.Status == "added" {
			found = true
		}
	}
	if !found {
		t.Fatalf("staged-new discard dropped staged entry: %+v", st)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "n.txt")); err != nil || string(data) != "x\n" {
		t.Fatalf("staged-new discard changed worktree: %q %v", data, err)
	}

	if _, err := GitCommit(ctx, dir, "   "); err == nil {
		t.Fatal("blank commit message accepted")
	}
	if err := GitStage(ctx, dir, nil, false); err == nil {
		t.Fatal("stage with no paths accepted")
	}
	if _, err := ReadGitStatus(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if l, err := ReadGitLog(ctx, t.TempDir(), 5); err != nil || l.IsRepo {
		t.Fatalf("non-repo log: %+v", l)
	}
}

// Unborn-HEAD repo: branch and staged line counts are populated,
// stage works, unstage falls back to rm --cached, staged diff shows
// additions.
func TestGitOpsUnbornHEAD(t *testing.T) {
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-b", "main")
	ctx := context.Background()

	// Empty unborn repo: repo with branch, clean, no commits.
	empty, err := ReadGitStatus(ctx, dir)
	if err != nil || !empty.IsRepo || empty.Branch != "main" || !empty.Clean {
		t.Fatalf("empty unborn status: %+v err=%v", empty, err)
	}
	if lg, err := ReadGitLog(ctx, dir, 10); err != nil || !lg.IsRepo || lg.Branch != "main" || len(lg.Commits) != 0 {
		t.Fatalf("empty unborn log: %+v err=%v", lg, err)
	}

	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o644)
	if err := GitStage(ctx, dir, nil, true); err != nil {
		t.Fatal(err)
	}
	st, err := ReadGitStatus(ctx, dir)
	if err != nil || st.Branch != "main" || len(st.Staged) != 1 ||
		st.Staged[0].Status != "added" || st.Staged[0].Added != 1 || st.Staged[0].Removed != 0 {
		t.Fatalf("unborn staged: %+v err=%v", st, err)
	}
	ds, err := ReadWorkspaceDiffScoped(ctx, dir, true, "")
	if err != nil || len(ds.Files) != 1 || ds.Files[0].Added != 1 || ds.Files[0].Path != "f.txt" {
		t.Fatalf("unborn staged diff: %+v", ds)
	}
	if err := GitUnstage(ctx, dir, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _ = ReadGitStatus(ctx, dir)
	if len(st.Staged) != 0 || len(st.Untracked) != 1 {
		t.Fatalf("unborn unstage: %+v", st)
	}
}

// Discard safety: missing subpaths never delete parents; symlinked
// ancestors and external targets are protected; staged content is
// preserved; ignored files/directories are refused; literal pathspecs
// do not expand globs.
func TestGitDiscardSafety(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	// Tracked + untracked subdirectories must survive a missing child.
	writeFile(t, filepath.Join(dir, "dir/keep.txt"), "keep")
	gitCmd(t, dir, "add", "dir/keep.txt")
	gitCmd(t, dir, "commit", "-m", "dir")
	writeFile(t, filepath.Join(dir, "udir/u.txt"), "u")
	for _, p := range []string{"dir/missing.txt", "udir/missing.txt"} {
		if err := GitDiscard(ctx, dir, []string{p}); err == nil {
			t.Errorf("discard %q unexpectedly succeeded", p)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "dir/keep.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("tracked parent damaged: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "udir/u.txt")); err != nil || string(data) != "u" {
		t.Fatalf("untracked parent damaged: %q %v", data, err)
	}

	// External symlinked ancestor: outside file untouched.
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(outside, filepath.Join(dir, "outlink")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := GitDiscard(ctx, dir, []string{"outlink/secret.txt"}); err == nil {
		t.Error("external symlink ancestor discard allowed")
	}
	if data, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(data) != "secret" {
		t.Fatalf("outside target damaged: %q %v", data, err)
	}

	// Internal symlinked ancestor: target file untouched.
	writeFile(t, filepath.Join(dir, "realdir/keep.txt"), "r")
	if err := os.Symlink(filepath.Join(dir, "realdir"), filepath.Join(dir, "inlink")); err != nil {
		t.Fatal(err)
	}
	if err := GitDiscard(ctx, dir, []string{"inlink/keep.txt"}); err == nil {
		t.Error("internal symlink ancestor discard allowed")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "realdir/keep.txt")); err != nil || string(data) != "r" {
		t.Fatalf("internal link target damaged: %q %v", data, err)
	}

	// Untracked symlink FILE pointing outside is refused and leaves
	// both the link and its target intact.
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "linkfile.txt")); err != nil {
		t.Fatal(err)
	}
	if err := GitDiscard(ctx, dir, []string{"linkfile.txt"}); err == nil {
		t.Error("discard external symlink file allowed")
	}
	if _, err := os.Lstat(filepath.Join(dir, "linkfile.txt")); err != nil {
		t.Fatalf("symlink removed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(data) != "secret" {
		t.Fatalf("symlink target damaged: %q %v", data, err)
	}

	// Discard restores worktree from the INDEX, preserving staged
	// content (staged <worktree).
	writeFile(t, filepath.Join(dir, "a.txt"), "one\nstaged\n")
	gitCmd(t, dir, "add", "a.txt")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\nstaged\nwork\n")
	if err := GitDiscard(ctx, dir, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(data) != "one\nstaged\n" {
		t.Fatalf("discard did not restore index content: %q", data)
	}
	st, _ := ReadGitStatus(ctx, dir)
	if len(st.Staged) != 1 || st.Staged[0].Path != "a.txt" || len(st.Unstaged) != 0 {
		t.Fatalf("staged change lost on discard: %+v", st)
	}

	// Ignored file and directories are refused and untouched.
	writeFile(t, filepath.Join(dir, ".gitignore"), "ignored.txt\n")
	gitCmd(t, dir, "add", ".gitignore")
	gitCmd(t, dir, "commit", "-m", "ignore")
	writeFile(t, filepath.Join(dir, "ignored.txt"), "ig")
	if err := GitDiscard(ctx, dir, []string{"ignored.txt"}); err == nil {
		t.Error("ignored file discard allowed")
	}
	if _, err := os.Stat(filepath.Join(dir, "ignored.txt")); err != nil {
		t.Fatalf("ignored file removed: %v", err)
	}
	if err := GitDiscard(ctx, dir, []string{"udir"}); err == nil {
		t.Error("directory discard allowed")
	}
	if _, err := os.Stat(filepath.Join(dir, "udir/u.txt")); err != nil {
		t.Fatalf("directory contents removed: %v", err)
	}
	if err := GitDiscard(ctx, t.TempDir(), []string{"x.txt"}); err == nil {
		t.Error("non-repo discard allowed")
	}
}

// Literal pathspecs: '*' in a path must not expand to other files.
func TestGitLiteralPathspecs(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(dir, "a*b.txt"), "star\n")
	writeFile(t, filepath.Join(dir, "axb.txt"), "x\n")
	gitCmd(t, dir, "add", "--", "a*b.txt", "axb.txt")
	gitCmd(t, dir, "commit", "-m", "glob")
	writeFile(t, filepath.Join(dir, "a*b.txt"), "star-mod\n")
	writeFile(t, filepath.Join(dir, "axb.txt"), "x-mod\n")

	if err := GitStage(ctx, dir, []string{"a*b.txt"}, false); err != nil {
		t.Fatal(err)
	}
	st, _ := ReadGitStatus(ctx, dir)
	if len(st.Staged) != 1 || st.Staged[0].Path != "a*b.txt" {
		t.Fatalf("glob expanded on stage: %+v", st)
	}
	if len(st.Unstaged) != 1 || st.Unstaged[0].Path != "axb.txt" {
		t.Fatalf("other file touched on stage: %+v", st)
	}

	// Literal discard of a*b.txt affects only that file.
	if err := GitDiscard(ctx, dir, []string{"a*b.txt"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "axb.txt")); string(data) != "x-mod\n" {
		t.Fatalf("literal discard touched axb.txt: %q", data)
	}
}

// A file staged and then modified again appears in both buckets with
// bucket-specific counts; renames keep new path + orig path.
func TestGitStatusSameFileAndRename(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	writeFile(t, filepath.Join(dir, "a.txt"), "one\nstaged\n")
	gitCmd(t, dir, "add", "a.txt")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\nstaged\nwork\n")
	st, err := ReadGitStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 1 || st.Staged[0].Path != "a.txt" || st.Staged[0].Added != 1 {
		t.Fatalf("staged bucket: %+v", st.Staged)
	}
	if len(st.Unstaged) != 1 || st.Unstaged[0].Path != "a.txt" || st.Unstaged[0].Staged {
		t.Fatalf("unstaged bucket: %+v", st.Unstaged)
	}
	stagedDiff, err := ReadWorkspaceDiffScoped(ctx, dir, true, "")
	if err != nil || len(stagedDiff.Files) != 1 || stagedDiff.Files[0].Path != "a.txt" {
		t.Fatalf("staged diff: %+v %v", stagedDiff, err)
	}
	unstagedDiff, err := ReadWorkspaceDiffScoped(ctx, dir, false, "")
	if err != nil || len(unstagedDiff.Files) != 1 || unstagedDiff.Files[0].Path != "a.txt" {
		t.Fatalf("unstaged diff: %+v %v", unstagedDiff, err)
	}
	if stagedDiff.Files[0].Patch == unstagedDiff.Files[0].Patch {
		t.Fatalf("staged and unstaged patches identical: %q", stagedDiff.Files[0].Patch)
	}

	// Reset to a clean base, then rename in the index.
	gitCmd(t, dir, "reset", "--hard", "HEAD")
	gitCmd(t, dir, "mv", "a.txt", "b.txt")
	st, err = ReadGitStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 1 || st.Staged[0].Path != "b.txt" ||
		st.Staged[0].OrigPath != "a.txt" || st.Staged[0].Status != "renamed" {
		t.Fatalf("rename status: %+v", st.Staged)
	}
	renameDiff, err := ReadWorkspaceDiffScoped(ctx, dir, true, "")
	if err != nil || len(renameDiff.Files) != 1 || renameDiff.Files[0].Path != "b.txt" ||
		renameDiff.Files[0].Status != "renamed" {
		t.Fatalf("rename diff: %+v %v", renameDiff, err)
	}
}

func TestGitStatusConflictAheadBehind(t *testing.T) {
	ctx := context.Background()
	// Merge conflict.
	dir := initRepo(t)
	gitCmd(t, dir, "checkout", "-b", "other")
	writeFile(t, filepath.Join(dir, "a.txt"), "other\n")
	gitCmd(t, dir, "commit", "-am", "other")
	gitCmd(t, dir, "checkout", "main")
	writeFile(t, filepath.Join(dir, "a.txt"), "main\n")
	gitCmd(t, dir, "commit", "-am", "main")
	cmd := exec.Command("git", "merge", "other")
	cmd.Dir = dir
	if err := cmd.Run(); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	st, err := ReadGitStatus(ctx, dir)
	if err != nil || len(st.Conflicted) != 1 || st.Conflicted[0].Path != "a.txt" || st.Clean {
		t.Fatalf("conflict status: %+v err=%v", st, err)
	}
	if _, err := ReadWorkspaceDiffScoped(ctx, dir, true, ""); err != nil {
		t.Fatalf("staged diff on conflict: %v", err)
	}
	if _, err := ReadWorkspaceDiffScoped(ctx, dir, false, ""); err != nil {
		t.Fatalf("unstaged diff on conflict: %v", err)
	}

	// Ahead/behind against a local upstream branch (no push/remote
	// operations are performed by the test).
	series := initRepo(t)
	gitCmd(t, series, "branch", "upstream")
	gitCmd(t, series, "branch", "--set-upstream-to=upstream", "main")
	writeFile(t, filepath.Join(series, "local.txt"), "l\n")
	gitCmd(t, series, "add", "local.txt")
	gitCmd(t, series, "commit", "-m", "local")
	gitCmd(t, series, "checkout", "upstream")
	writeFile(t, filepath.Join(series, "up.txt"), "u\n")
	gitCmd(t, series, "add", "up.txt")
	gitCmd(t, series, "commit", "-m", "upstream")
	gitCmd(t, series, "checkout", "main")
	st, err = ReadGitStatus(ctx, series)
	if err != nil || st.Ahead != 1 || st.Behind != 1 || st.Branch != "main" {
		t.Fatalf("ahead/behind: %+v err=%v", st, err)
	}
}

// Both Git readers must skip untracked symlinks (including links to
// FIFOs) rather than opening targets outside the workspace or
// blocking on special files.
func TestGitStatusSkipsUntrackedSymlinksAndSpecialFiles(t *testing.T) {
	ctx := context.Background()
	dir := initRepo(t)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "one\ntwo\nthree\nfour\n")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "outlink.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(dir, "inlink.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(outside, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "pipe"), filepath.Join(dir, "pipelink.txt")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "real.txt"), "a\nb\n")

	statusDone := make(chan error, 1)
	var st protocol.GitStatus
	go func() {
		var err error
		st, err = ReadGitStatus(ctx, dir)
		statusDone <- err
	}()
	select {
	case err := <-statusDone:
		if err != nil {
			t.Fatalf("status: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReadGitStatus blocked on special untracked file")
	}
	got := map[string]int{}
	for _, e := range st.Untracked {
		got[e.Path] = e.Added
	}
	for _, p := range []string{"outlink.txt", "inlink.txt", "pipelink.txt"} {
		if _, ok := got[p]; !ok {
			t.Errorf("untracked %q missing from status: %+v", p, st.Untracked)
			continue
		}
		if got[p] != 0 {
			t.Errorf("untracked symlink %q Added = %d, want 0", p, got[p])
		}
	}
	if got["real.txt"] != 2 {
		t.Errorf("regular untracked Added = %d, want 2", got["real.txt"])
	}

	diffDone := make(chan error, 1)
	var diff protocol.WorkspaceDiff
	go func() {
		var err error
		diff, err = ReadWorkspaceDiff(ctx, dir)
		diffDone <- err
	}()
	select {
	case err := <-diffDone:
		if err != nil {
			t.Fatalf("legacy diff: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReadWorkspaceDiff blocked on special untracked file")
	}
	diffAdded := map[string]int{}
	for _, f := range diff.Files {
		diffAdded[f.Path] = f.Added
	}
	for _, p := range []string{"outlink.txt", "inlink.txt", "pipelink.txt"} {
		if _, ok := diffAdded[p]; !ok {
			t.Errorf("untracked %q missing from legacy diff: %+v", p, diff.Files)
			continue
		}
		if diffAdded[p] != 0 {
			t.Errorf("legacy diff symlink %q Added = %d, want 0", p, diffAdded[p])
		}
	}
	if diffAdded["real.txt"] != 2 {
		t.Errorf("legacy diff regular Added = %d, want 2", diffAdded["real.txt"])
	}
}

// A tracked path replaced by a directory on disk is refused so untracked
// directory contents are never overwritten; mixed batches validate all
// paths before mutating any of them.
func TestGitDiscardTrackedDirectoryAndMixedNoMutation(t *testing.T) {
	ctx := context.Background()
	dir := initRepo(t)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "a.txt", "inner.txt"), "keep\n")
	if err := GitDiscard(ctx, dir, []string{"a.txt"}); err == nil {
		t.Fatal("discard of tracked path replaced by directory succeeded")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt", "inner.txt")); err != nil || string(data) != "keep\n" {
		t.Fatalf("directory content damaged: %q %v", data, err)
	}

	// Mixed valid tracked modification + invalid tracked-directory path:
	// the valid path must remain untouched because validation precedes
	// mutations.
	writeFile(t, filepath.Join(dir, "good.txt"), "base\n")
	gitCmd(t, dir, "add", "good.txt")
	gitCmd(t, dir, "commit", "-m", "good")
	writeFile(t, filepath.Join(dir, "good.txt"), "dirty\n")
	if err := GitDiscard(ctx, dir, []string{"good.txt", "a.txt"}); err == nil {
		t.Fatal("mixed discard with invalid path succeeded")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "good.txt")); err != nil || string(data) != "dirty\n" {
		t.Fatalf("valid path modified despite invalid sibling: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt", "inner.txt")); err != nil || string(data) != "keep\n" {
		t.Fatalf("directory content damaged after mixed request: %q %v", data, err)
	}
}

// Discard preflight must reject unmerged index entries, gitlinks,
// special files at tracked paths, and tracked subpaths whose ancestor
// is a regular file before mutating any earlier path in the batch.
func TestGitDiscardPreflightUnmergedGitlinkSpecialAncestor(t *testing.T) {
	ctx := context.Background()

	// Mixed batch: valid modified tracked file + untracked file +
	// unmerged conflict path. Neither valid path may be mutated.
	dir := initRepo(t)
	writeFile(t, filepath.Join(dir, "good.txt"), "base\n")
	gitCmd(t, dir, "add", "good.txt")
	gitCmd(t, dir, "commit", "-m", "good")
	gitCmd(t, dir, "checkout", "-b", "other")
	writeFile(t, filepath.Join(dir, "a.txt"), "other\n")
	gitCmd(t, dir, "commit", "-am", "other")
	gitCmd(t, dir, "checkout", "main")
	writeFile(t, filepath.Join(dir, "a.txt"), "main\n")
	gitCmd(t, dir, "commit", "-am", "main")
	merge := exec.Command("git", "merge", "other")
	merge.Dir = dir
	if err := merge.Run(); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	conflictBefore, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "good.txt"), "dirty\n")
	writeFile(t, filepath.Join(dir, "u.txt"), "untracked\n")
	if err := GitDiscard(ctx, dir, []string{"good.txt", "u.txt", "a.txt"}); err == nil {
		t.Fatal("mixed discard with unmerged path succeeded")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "good.txt")); err != nil || string(data) != "dirty\n" {
		t.Fatalf("valid tracked path mutated despite unmerged sibling: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "u.txt")); err != nil || string(data) != "untracked\n" {
		t.Fatalf("untracked path deleted despite unmerged sibling: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != string(conflictBefore) {
		t.Fatalf("conflict worktree content changed: %q %v", data, err)
	}

	// Gitlink (mode 160000) must be rejected even when no directory
	// exists on disk yet.
	repo := initRepo(t)
	head, err := runGit(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "update-index", "--add", "--cacheinfo", "160000", strings.TrimSpace(string(head)), "submod")
	if err := GitDiscard(ctx, repo, []string{"submod"}); err == nil {
		t.Fatal("gitlink discard succeeded")
	}
	idx, err := runGit(ctx, repo, "ls-files", "--stage", "--", "submod")
	if err != nil || !strings.Contains(string(idx), "160000") {
		t.Fatalf("gitlink index entry damaged: %q err=%v", idx, err)
	}

	// Tracked path replaced by a FIFO must be rejected without blocking.
	repoFIFO := initRepo(t)
	if err := os.Remove(filepath.Join(repoFIFO, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(repoFIFO, "a.txt"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	fifoDone := make(chan error, 1)
	go func() {
		fifoDone <- GitDiscard(ctx, repoFIFO, []string{"a.txt"})
	}()
	select {
	case err := <-fifoDone:
		if err == nil {
			t.Fatal("tracked FIFO discard succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("discard blocked on tracked FIFO")
	}

	// Tracked subpath whose ancestor is now a regular file must be
	// rejected and the ancestor file preserved.
	repoAnc := initRepo(t)
	writeFile(t, filepath.Join(repoAnc, "dir/keep.txt"), "keep\n")
	gitCmd(t, repoAnc, "add", "dir/keep.txt")
	gitCmd(t, repoAnc, "commit", "-m", "dir")
	if err := os.Remove(filepath.Join(repoAnc, "dir/keep.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repoAnc, "dir")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repoAnc, "dir"), "block\n")
	if err := GitDiscard(ctx, repoAnc, []string{"dir/keep.txt"}); err == nil {
		t.Fatal("tracked subpath with regular-file ancestor succeeded")
	}
	if data, err := os.ReadFile(filepath.Join(repoAnc, "dir")); err != nil || string(data) != "block\n" {
		t.Fatalf("ancestor regular file damaged: %q %v", data, err)
	}
}

// Subdirectory workspace reports only changes under cwd with
// workspace-relative paths; special filenames parse and diff cleanly.
func TestGitStatusSubdirAndSpecialNames(t *testing.T) {
	ctx := context.Background()
	dir := initRepo(t)
	writeFile(t, filepath.Join(dir, "sub/t.txt"), "s\n")
	writeFile(t, filepath.Join(dir, "top.txt"), "top\n")
	gitCmd(t, dir, "add", "sub/t.txt", "top.txt")
	gitCmd(t, dir, "commit", "-m", "sub")
	writeFile(t, filepath.Join(dir, "sub/t.txt"), "s2\n")
	writeFile(t, filepath.Join(dir, "top.txt"), "top2\n")
	sub := filepath.Join(dir, "sub")
	st, err := ReadGitStatus(ctx, sub)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Unstaged) != 1 || st.Unstaged[0].Path != "t.txt" || st.Unstaged[0].Added != 1 {
		t.Fatalf("subdir status: %+v", st)
	}
	if err := GitStage(ctx, sub, []string{"t.txt"}, false); err != nil {
		t.Fatal(err)
	}
	ds, err := ReadWorkspaceDiffScoped(ctx, sub, true, "")
	if err != nil || len(ds.Files) != 1 || ds.Files[0].Path != "t.txt" || ds.Files[0].Added != 1 {
		t.Fatalf("subdir staged diff: %+v err=%v", ds, err)
	}
	if err := GitDiscard(ctx, sub, []string{"t.txt"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "top.txt")); string(data) != "top2\n" {
		t.Fatalf("subdir discard touched parent file: %q", data)
	}
	if ds, err := ReadWorkspaceDiffScoped(ctx, sub, false, "../top.txt"); err == nil {
		t.Fatalf("parent path allowed: %+v", ds)
	}

	// Special filenames: space, tab, newline.
	dir2 := initRepo(t)
	names := []string{"sp ace.txt", "tab\tfile.txt", "new\nline.txt"}
	for _, n := range names {
		writeFile(t, filepath.Join(dir2, n), "v1\n")
	}
	gitCmd(t, dir2, "add", "--", names[0], names[1], names[2])
	gitCmd(t, dir2, "commit", "-m", "special")
	for _, n := range names {
		writeFile(t, filepath.Join(dir2, n), "v1\nv2\n")
	}
	st, err = ReadGitStatus(ctx, dir2)
	if err != nil || len(st.Unstaged) != len(names) {
		t.Fatalf("special status: %+v err=%v", st, err)
	}
	byPath := map[string]bool{}
	for _, e := range st.Unstaged {
		byPath[e.Path] = true
	}
	for _, n := range names {
		if !byPath[n] {
			t.Errorf("special filename missing from status: %q (%+v)", n, st.Unstaged)
		}
	}
	if err := GitStage(ctx, dir2, names, false); err != nil {
		t.Fatal(err)
	}
	ds, err = ReadWorkspaceDiffScoped(ctx, dir2, true, "")
	if err != nil || len(ds.Files) != len(names) {
		t.Fatalf("special diff: %+v err=%v", ds, err)
	}
	for _, f := range ds.Files {
		if f.Added != 1 || f.Patch == "" {
			t.Errorf("special diff entry %q: added=%d patch=%q", f.Path, f.Added, f.Patch)
		}
	}

	// Non-repo scoped diff must not claim IsRepo.
	nonRepo, err := ReadWorkspaceDiffScoped(ctx, t.TempDir(), false, "")
	if err != nil || nonRepo.IsRepo {
		t.Fatalf("non-repo scoped diff: %+v err=%v", nonRepo, err)
	}
}

func TestSanitizeBranch(t *testing.T) {
	for in, want := range map[string]string{
		"feat/x":     "feat-x",
		"feat/x y":   "feat-x-y",
		"..lead":     "lead",
		"":           "worktree",
		"a/b\\c d":   "a-b-c-d",
		"feat_x.y-z": "feat_x.y-z",
	} {
		if got := sanitizeBranch(in); got != want {
			t.Errorf("sanitizeBranch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorktreeLifecycle(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()

	wt, err := CreateWorktree(ctx, dir, "feat/topic", "")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, WorktreesDir, "feat-topic")
	if wt != want {
		t.Fatalf("worktree path %q, want %q", wt, want)
	}
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatalf("worktree missing checked-out files: %v", err)
	}
	if !runGitOK(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/feat/topic") {
		t.Fatal("branch not created")
	}

	// Existing branch: second worktree of another branch works too.
	wt2, err := CreateWorktree(ctx, dir, "other", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if err := RemoveWorktree(ctx, dir, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree dir still present: %v", err)
	}

	// Dirty worktree refuses removal (no force).
	os.WriteFile(filepath.Join(wt2, "dirty.txt"), []byte("x"), 0o644)
	if err := RemoveWorktree(ctx, dir, wt2); err == nil {
		t.Fatal("dirty worktree removal should fail")
	}

	// Outside the managed dir refuses outright.
	if err := RemoveWorktree(ctx, dir, dir); err == nil {
		t.Fatal("removal outside .amate-worktrees should fail")
	}
}
