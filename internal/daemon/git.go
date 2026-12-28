//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"amate/internal/protocol"
)

// maxPatchBytes caps one file's patch text in a WorkspaceDiff.
const maxPatchBytes = 64 << 10

// newGitCommand builds one git invocation; Windows hides its console
// window so GUI-launched git calls never flash a terminal.
func newGitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	configureNoConsole(cmd)
	return cmd
}

// runGit executes git with argv in dir and returns combined stdout.
// Arguments are passed as an array (never through a shell).
func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := newGitCommand(ctx, dir, args...)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out, fmt.Errorf("git %s: %w: %s", args[0], err,
				strings.TrimSpace(string(ee.Stderr)))
		}
		return out, err
	}
	return out, nil
}

// runGitLiteral executes git with --literal-pathspecs so user-supplied
// paths are matched literally (no glob or pathspec magic).
func runGitLiteral(ctx context.Context, dir string, args ...string) ([]byte, error) {
	all := append([]string{"--literal-pathspecs"}, args...)
	return runGit(ctx, dir, all...)
}

// currentBranch returns the checked-out branch name, falling back to
// symbolic-ref for unborn HEAD repositories.
func currentBranch(ctx context.Context, dir string) string {
	if out, err := runGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		if b := strings.TrimSpace(string(out)); b != "" && b != "HEAD" {
			return b
		}
	}
	if out, err := runGit(ctx, dir, "symbolic-ref", "--short", "HEAD"); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

// gitPrefix returns the repository-root prefix of cwd ("sub/" inside a
// subdirectory, "" at the root).
func gitPrefix(ctx context.Context, dir string) string {
	out, err := runGit(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cwdRelative converts a repo-root-relative git path into a
// workspace-relative path. ok is false when the path lies outside the
// workspace (cwd is a subdirectory).
func cwdRelative(prefix, p string) (string, bool) {
	if prefix == "" {
		return p, true
	}
	if !strings.HasPrefix(p, prefix) {
		return "", false
	}
	rel := strings.TrimPrefix(p, prefix)
	if rel == "" {
		return "", false
	}
	return rel, true
}

// ReadWorkspaceDiff reports the git state of cwd. When cwd is not
// inside a git repository it returns a non-repo WorkspaceDiff with a
// nil error, so callers can render "not a repo" without special-casing.
func ReadWorkspaceDiff(ctx context.Context, cwd string) (protocol.WorkspaceDiff, error) {
	d := protocol.WorkspaceDiff{Cwd: cwd}

	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return d, nil // not a repo: zero-value diff, nil error
	}
	d.IsRepo = true

	branch, err := runGit(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if err == nil {
		d.Branch = strings.TrimSpace(string(branch))
	}

	hasHEAD := runGitOK(ctx, cwd, "rev-parse", "--verify", "HEAD")

	status, err := runGit(ctx, cwd, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return d, err
	}
	files := parseStatusZ(status)

	// Per-file numstat against HEAD when it exists; everything in an
	// unborn-HEAD repo shows as untracked via status already.
	counts := map[string][2]int{}
	if hasHEAD {
		if ns, err := runGit(ctx, cwd, "diff", "HEAD", "--numstat", "-z", "--"); err == nil {
			counts = parseNumstatZ(ns)
		}
	}

	// Whole-diff text, split into per-file patches by "diff --git".
	patches := map[string]string{}
	if hasHEAD {
		if pd, err := runGit(ctx, cwd, "diff", "HEAD", "--"); err == nil {
			patches = splitPatch(pd)
		}
	}

	for _, sf := range files {
		df := protocol.DiffFile{Path: sf.path, Status: sf.status}
		if sf.status == "untracked" {
			if added, isText := countWorkspaceLines(cwd, sf.path); isText {
				df.Added = added
			}
		} else if c, ok := counts[df.Path]; ok {
			df.Added, df.Removed = c[0], c[1]
		}
		if p, ok := patches[df.Path]; ok {
			df.Patch = truncate(p, maxPatchBytes)
		}
		d.Files = append(d.Files, df)
	}
	d.Clean = len(d.Files) == 0
	return d, nil
}

func runGitOK(ctx context.Context, dir string, args ...string) bool {
	return newGitCommand(ctx, dir, args...).Run() == nil
}

type statusFile struct {
	path   string
	status string
}

// parseStatusZ parses `git status --porcelain=v1 -z`. With -z, rename
// fields appear as "XY new<path>\0orig<path>\0".
func parseStatusZ(out []byte) []statusFile {
	var files []statusFile
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) < 4 {
			continue
		}
		x, y := rec[0], rec[1]
		path := string(rec[3:])
		var status string
		switch {
		case x == '?' && y == '?':
			status = "untracked"
		case x == 'R' || y == 'R':
			status = "renamed"
			i++ // consume the orig-path record that follows
		case x == 'A' || y == 'A':
			status = "added"
		case x == 'D' || y == 'D':
			status = "deleted"
		default:
			status = "modified"
		}
		files = append(files, statusFile{path: path, status: status})
	}
	return files
}

// parseNumstatZ parses `git diff --numstat -z`: each record is
// "<added>\t<removed>\t" followed by a NUL-terminated path (renames add
// a second path record).
func parseNumstatZ(out []byte) map[string][2]int {
	m := map[string][2]int{}
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) == 0 {
			continue
		}
		// A numstat record contains "<a>\t<r>\t" then inline path when
		// not -z... with -z the counts record ends with the tab and the
		// path is the same record after the last tab.
		fields := bytes.SplitN(rec, []byte{'\t'}, 3)
		if len(fields) < 3 {
			continue
		}
		a, _ := strconv.Atoi(string(fields[0]))
		r, _ := strconv.Atoi(string(fields[1]))
		path := string(fields[2])
		// Rename form: "a\tr\t\0old\0new" — the path field is empty and
		// the next record(s) carry paths.
		if path == "" && i+1 < len(parts) {
			i++
			path = string(parts[i]) // use the new path
			if i+1 < len(parts) && len(parts[i+1]) > 0 && bytes.IndexByte(parts[i+1], '\t') < 0 {
				// rename yields old\0new; prefer new
				i++
				path = string(parts[i])
			}
		}
		m[path] = [2]int{a, r}
	}
	return m
}

var diffGitHeader = regexp.MustCompile(`(?m)^diff --git a/(.+) b/(.+)$`)

// splitPatch splits a multi-file `git diff` output into per-file patch
// text keyed by the b-side path.
func splitPatch(out []byte) map[string]string {
	m := map[string]string{}
	locs := diffGitHeader.FindAllSubmatchIndex(out, -1)
	for i, loc := range locs {
		bPath := string(out[loc[4]:loc[5]])
		end := len(out)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		m[bPath] = string(out[loc[0]:end])
	}
	return m
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... [patch truncated]\n"
}

// --- M4: structured status + full git ops --------------------------------

// validRelPath validates a user-supplied workspace-relative path: no
// traversal, no absolute/volume paths, no NUL, and no ".git" component
// at any position.
func validRelPath(p string) error {
	if p == "" {
		return errors.New("empty path")
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("NUL byte in path %q", p)
	}
	if isAbsoluteWorkspaceRel(p) {
		return fmt.Errorf("absolute path %q not allowed", p)
	}
	slash := filepath.ToSlash(p)
	for part := range strings.SplitSeq(slash, "/") {
		switch part {
		case ".", "..":
			return fmt.Errorf("path %q has a traversal component", p)
		}
		if unsafePathComponent(part) {
			return fmt.Errorf("path %q touches a protected path", p)
		}
	}
	clean := path.Clean(slash)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("path %q escapes the workspace", p)
	}
	return nil
}

// checkGitPaths validates a path list and verifies no symlinked
// ancestor escapes the workspace (or reaches protected directories).
func checkGitPaths(cwd string, paths []string) error {
	for _, p := range paths {
		if err := validRelPath(p); err != nil {
			return err
		}
		if _, err := ResolveSafePath(cwd, p); err != nil {
			return err
		}
	}
	return nil
}

// hasHEAD reports whether the repo at dir has a HEAD commit.
func hasHEAD(ctx context.Context, dir string) bool {
	return runGitOK(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
}

// nameStatusFile is one --name-status record: status letter plus the
// path (and orig path for renames/copies).
type nameStatusFile struct {
	status string // "added" | "modified" | "deleted" | "renamed"
	path   string
	orig   string
}

// parseNameStatusZ parses `git diff --name-status -z`: records are
// "<letter>\0<path>\0" and renames/copies are "R###\0<orig>\0<new>\0".
func parseNameStatusZ(out []byte) []nameStatusFile {
	var files []nameStatusFile
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) == 0 {
			continue
		}
		f := nameStatusFile{}
		switch rec[0] {
		case 'A':
			f.status = "added"
		case 'D':
			f.status = "deleted"
		case 'R', 'C':
			f.status = "renamed"
			// The next two NUL records carry orig then new path.
			if i+2 < len(parts) {
				f.orig = string(parts[i+1])
				f.path = string(parts[i+2])
				i += 2
			}
			files = append(files, f)
			continue
		default:
			f.status = "modified"
		}
		// Non-rename: the NEXT record is the path.
		if i+1 < len(parts) {
			i++
			f.path = string(parts[i])
		}
		files = append(files, f)
	}
	return files
}

// ReadWorkspaceDiffScoped returns the staged OR unstaged diff of the
// workspace at cwd (optionally filtered to one path) as a
// WorkspaceDiff whose paths are workspace-relative. When cwd is not
// inside a git repo it returns IsRepo=false with a nil error.
func ReadWorkspaceDiffScoped(ctx context.Context, cwd string, staged bool, filePath string) (protocol.WorkspaceDiff, error) {
	d := protocol.WorkspaceDiff{Cwd: cwd}
	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return d, nil
	}
	d.IsRepo = true
	d.Branch = currentBranch(ctx, cwd)
	var pathArgs []string
	if filePath != "" {
		if err := checkGitPaths(cwd, []string{filePath}); err != nil {
			return d, err
		}
		pathArgs = []string{"--", filePath}
	} else {
		pathArgs = []string{"--", "."}
	}
	diffArgs := func(extra ...string) []string {
		args := []string{"diff", "--relative"}
		if staged {
			args = append(args, "--cached")
		}
		args = append(args, extra...)
		return append(args, pathArgs...)
	}

	ns, err := runGitLiteral(ctx, cwd, diffArgs("--name-status", "-z")...)
	if err != nil {
		return d, err
	}
	statuses := parseNameStatusZ(ns)

	counts := map[string][2]int{}
	if num, err := runGitLiteral(ctx, cwd, diffArgs("--numstat", "-z")...); err == nil {
		counts = parseNumstatZ(num)
	}
	patches := map[string]string{}
	if pd, err := runGitLiteral(ctx, cwd, diffArgs()...); err == nil {
		patches = splitPatch(pd)
	}

	for _, sf := range statuses {
		df := protocol.DiffFile{Path: sf.path, Status: sf.status}
		if c, ok := counts[sf.path]; ok {
			df.Added, df.Removed = c[0], c[1]
		}
		if p, ok := patches[sf.path]; ok {
			df.Patch = truncate(p, maxPatchBytes)
		} else if sf.path != "" {
			// Quoted/special filenames don't match the "diff --git"
			// header regex; fetch that file's patch directly.
			one := []string{"diff", "--relative"}
			if staged {
				one = append(one, "--cached")
			}
			one = append(one, "--", sf.path)
			if out, oerr := runGitLiteral(ctx, cwd, one...); oerr == nil && len(out) > 0 {
				df.Patch = truncate(string(out), maxPatchBytes)
			}
		}
		d.Files = append(d.Files, df)
	}
	d.Clean = len(d.Files) == 0
	return d, nil
}

// porcelainXY maps one XY code pair onto the status buckets.
func porcelainStatus(x, y byte) (status string, conflicted bool) {
	switch {
	case x == 'U' || y == 'U' ||
		(x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
		return "", true
	}
	return "", false
}

func letterStatus(l byte) string {
	switch l {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'R', 'C':
		return "renamed"
	default:
		return "modified"
	}
}

// ReadGitStatus returns the structured status of the repo at cwd:
// branch + ahead/behind plus staged/unstaged/untracked/conflicted
// buckets with per-file line counts. A path can appear in both the
// staged and unstaged bucket (e.g. staged content plus further
// worktree edits). Paths are workspace-relative: when cwd is a
// subdirectory, only changes under cwd are reported.
func ReadGitStatus(ctx context.Context, cwd string) (protocol.GitStatus, error) {
	s := protocol.GitStatus{Cwd: cwd}
	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return s, nil // not a repo
	}
	s.IsRepo = true
	s.Branch = currentBranch(ctx, cwd)
	prefix := gitPrefix(ctx, cwd)

	out, err := runGit(ctx, cwd, "status", "--porcelain=v1", "-z", "-b", "--untracked-files=all", "--", ".")
	if err != nil {
		return s, err
	}
	parts := bytes.Split(out, []byte{0})
	// First record is the "## branch[...tracking]" line.
	if len(parts) > 0 && bytes.HasPrefix(parts[0], []byte("## ")) {
		line := string(parts[0])
		if i := strings.Index(line, "[ahead "); i >= 0 {
			num := line[i+7:]
			if j := strings.IndexAny(num, ",]"); j >= 0 {
				num = num[:j]
			}
			s.Ahead, _ = strconv.Atoi(num)
		}
		if i := strings.Index(line, "behind "); i >= 0 {
			num := line[i+7:]
			if j := strings.IndexAny(num, ",]"); j >= 0 {
				num = num[:j]
			}
			s.Behind, _ = strconv.Atoi(num)
		}
	}

	// Per-bucket numstat for real line counts (works on unborn HEAD
	// too; --relative yields workspace-relative paths).
	stagedCounts := map[string][2]int{}
	unstagedCounts := map[string][2]int{}
	if ns, err := runGitLiteral(ctx, cwd, "diff", "--relative", "--cached", "--numstat", "-z", "--", "."); err == nil {
		stagedCounts = parseNumstatZ(ns)
	}
	if ns, err := runGitLiteral(ctx, cwd, "diff", "--relative", "--numstat", "-z", "--", "."); err == nil {
		unstagedCounts = parseNumstatZ(ns)
	}

	for i := 1; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) < 4 {
			continue
		}
		x, y := rec[0], rec[1]
		path, ok := cwdRelative(prefix, string(rec[3:]))
		var orig string
		if x == 'R' || y == 'R' || x == 'C' {
			// In -z status output the first path is the new name and
			// the following record is the original name.
			if i+1 < len(parts) {
				i++
				if o, ok := cwdRelative(prefix, string(parts[i])); ok {
					orig = o
				}
			}
		}
		if !ok {
			continue
		}
		if x == '?' && y == '?' {
			e := protocol.GitFileEntry{Path: path, Status: "untracked"}
			if added, isText := countWorkspaceLines(cwd, path); isText {
				e.Added = added
			}
			s.Untracked = append(s.Untracked, e)
			continue
		}
		if _, conf := porcelainStatus(x, y); conf {
			s.Conflicted = append(s.Conflicted, protocol.GitFileEntry{
				Path: path, Status: "conflicted"})
			continue
		}
		if x != ' ' && x != '?' {
			e := protocol.GitFileEntry{Path: path, OrigPath: orig,
				Status: letterStatus(x), Staged: true}
			if c, ok := stagedCounts[path]; ok {
				e.Added, e.Removed = c[0], c[1]
			}
			s.Staged = append(s.Staged, e)
		}
		if y != ' ' && y != '?' {
			e := protocol.GitFileEntry{Path: path, OrigPath: orig,
				Status: letterStatus(y), Staged: false}
			if c, ok := unstagedCounts[path]; ok {
				e.Added, e.Removed = c[0], c[1]
			}
			s.Unstaged = append(s.Unstaged, e)
		}
	}
	s.Clean = len(s.Staged)+len(s.Unstaged)+len(s.Untracked)+len(s.Conflicted) == 0
	return s, nil
}

// GitStage adds paths to the index (all=true stages the workspace
// subtree with `git add -A -- .`).
func GitStage(ctx context.Context, cwd string, paths []string, all bool) error {
	if all {
		_, err := runGitLiteral(ctx, cwd, "add", "-A", "--", ".")
		return err
	}
	if err := checkGitPaths(cwd, paths); err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("no paths to stage")
	}
	args := append([]string{"add", "--"}, paths...)
	_, err := runGitLiteral(ctx, cwd, args...)
	return err
}

// GitUnstage removes paths from the index. With an unborn HEAD it
// falls back to `git rm --cached` (index-only).
func GitUnstage(ctx context.Context, cwd string, paths []string, all bool) error {
	var args []string
	unborn := !hasHEAD(ctx, cwd)
	if unborn {
		args = []string{"rm", "-r", "-q", "--cached", "--"}
	} else {
		args = []string{"reset", "-q", "HEAD", "--"}
	}
	if all {
		args = append(args, ".")
	} else {
		if err := checkGitPaths(cwd, paths); err != nil {
			return err
		}
		if len(paths) == 0 {
			return errors.New("no paths to unstage")
		}
		args = append(args, paths...)
	}
	_, err := runGitLiteral(ctx, cwd, args...)
	return err
}

// checkNoSymlinkAncestors refuses any path that traverses a symlinked
// ancestor directory (even an internal one), so discard can never
// delete or restore through a link to another target.
func checkNoSymlinkAncestors(root *os.Root, p string) error {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i := 1; i < len(parts); i++ {
		prefix := strings.Join(parts[:i], "/")
		if prefix == "" || prefix == "." {
			continue
		}
		info, err := root.Lstat(prefix)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path %q traverses a symlinked directory", p)
		}
	}
	return nil
}

// hasExactRecord reports whether out (NUL-separated git -z output)
// contains p as one complete record.
func hasExactRecord(out []byte, p string) bool {
	for _, rec := range bytes.Split(out, []byte{0}) {
		if string(rec) == p {
			return true
		}
	}
	return false
}

// trackedIndexState inspects `git ls-files --stage -z` output and
// reports whether p has an index record, plus whether any record is
// unmerged (stage 1/2/3) or a gitlink/submodule (mode 160000).
func trackedIndexState(out []byte, p string) (found, unmerged, gitlink bool) {
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 || string(rec[tab+1:]) != p {
			continue
		}
		fields := strings.Fields(string(rec[:tab]))
		if len(fields) < 3 {
			continue
		}
		found = true
		if fields[2] != "0" {
			unmerged = true
		}
		if fields[0] == "160000" {
			gitlink = true
		}
	}
	return found, unmerged, gitlink
}

// checkTrackedAncestors refuses a tracked path when any existing
// ancestor component is not a directory (for example a tracked
// subpath whose parent was replaced by a regular file); restoring the
// subpath would otherwise risk disturbing that file.
func checkTrackedAncestors(root *os.Root, p string) error {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i := 1; i < len(parts); i++ {
		prefix := strings.Join(parts[:i], "/")
		if prefix == "" || prefix == "." {
			continue
		}
		info, err := root.Lstat(prefix)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("ancestor %q of %q is not a directory", prefix, p)
		}
	}
	return nil
}

// GitDiscard restores tracked paths from the index (`git checkout --`,
// preserving staged content) and deletes explicitly-listed untracked
// files. Ignored files, directories, paths outside the repo and
// non-regular files are refused during preflight validation before
// any mutation; execution-time git or filesystem errors are not
// transactional and may leave earlier paths mutated.
func GitDiscard(ctx context.Context, cwd string, paths []string) error {
	if err := checkGitPaths(cwd, paths); err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("no paths to discard")
	}
	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return errors.New("workspace is not a git repository")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }() // best-effort release

	type discardOp struct {
		path    string
		tracked bool
	}
	ops := make([]discardOp, 0, len(paths))
	for _, p := range paths {
		if err := checkNoSymlinkAncestors(root, p); err != nil {
			return err
		}
		// Use --stage -z to distinguish ordinary tracked entries from
		// unmerged index entries (stages 1/2/3) and gitlink/submodule
		// entries (mode 160000); both must be rejected during preflight
		// before any earlier path in the batch is mutated.
		trackedOut, err := runGitLiteral(ctx, cwd, "ls-files", "--stage", "-z", "--", p)
		if err != nil {
			return err
		}
		found, unmerged, gitlink := trackedIndexState(trackedOut, p)
		if unmerged {
			return fmt.Errorf("path %q has unmerged index entries", p)
		}
		if gitlink {
			return fmt.Errorf("path %q is a gitlink/submodule", p)
		}
		if found {
			if err := checkTrackedAncestors(root, p); err != nil {
				return err
			}
			// A tracked path whose on-disk entry is now a directory
			// (a file replaced by a directory, or a submodule directory)
			// or a special file (FIFO/device/socket) must not be checked
			// out: doing so could remove/overwrite untracked content or
			// block on a special file.
			if info, lerr := root.Lstat(p); lerr == nil {
				if info.IsDir() {
					return fmt.Errorf("tracked path %q is a directory on disk", p)
				}
				if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
					return fmt.Errorf("tracked path %q is not a regular file or symlink", p)
				}
			} else if !os.IsNotExist(lerr) {
				return lerr
			}
			ops = append(ops, discardOp{path: p, tracked: true})
			continue
		}
		untrackedOut, err := runGitLiteral(ctx, cwd, "ls-files", "--others", "--exclude-standard", "-z", "--", p)
		if err != nil {
			return err
		}
		if !hasExactRecord(untrackedOut, p) {
			return fmt.Errorf("path %q is not a tracked or untracked file", p)
		}
		info, err := root.Lstat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return fmt.Errorf("path %q is a directory", p)
		}
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("path %q is not a regular file", p)
		}
		ops = append(ops, discardOp{path: p})
	}

	for _, o := range ops {
		if o.tracked {
			if _, err := runGitLiteral(ctx, cwd, "checkout", "--", o.path); err != nil {
				return err
			}
			continue
		}
		if err := root.Remove(o.path); err != nil {
			return err
		}
	}
	return nil
}

// GitCommit creates a commit from the staged index. Message must be
// non-blank.
func GitCommit(ctx context.Context, cwd, message string) (protocol.GitCommitResult, error) {
	if strings.TrimSpace(message) == "" {
		return protocol.GitCommitResult{}, errors.New("commit message required")
	}
	if _, err := runGit(ctx, cwd, "commit", "-m", message); err != nil {
		return protocol.GitCommitResult{}, err
	}
	out, err := runGit(ctx, cwd, "log", "-1", "--format=%H%x09%h%x09%s")
	if err != nil {
		return protocol.GitCommitResult{}, err
	}
	f := strings.SplitN(strings.TrimSpace(string(out)), "\t", 3)
	res := protocol.GitCommitResult{Summary: message}
	if len(f) == 3 {
		res.Hash, res.ShortHash, res.Summary = f[0], f[1], f[2]
	}
	return res, nil
}

// logSep/logEnd delimit fields and records in the custom log format —
// control bytes that can never appear inside commit metadata.
const (
	logSep = "\x1f"
	logEnd = "\x1e"
)

// ReadGitLog returns up to limit commits (default 30, capped at 500).
func ReadGitLog(ctx context.Context, cwd string, limit int) (protocol.GitLogResponse, error) {
	res := protocol.GitLogResponse{Cwd: cwd}
	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return res, nil
	}
	res.IsRepo = true
	res.Branch = currentBranch(ctx, cwd)
	if limit <= 0 {
		limit = 30
	}
	if limit > 500 {
		limit = 500
	}
	if !hasHEAD(ctx, cwd) {
		res.Commits = []protocol.GitLogEntry{}
		return res, nil
	}
	out, err := runGit(ctx, cwd, "log", "-n", strconv.Itoa(limit),
		"--format=%H"+logSep+"%h"+logSep+"%P"+logSep+"%an"+logSep+"%aI"+logSep+"%D"+logSep+"%s"+logEnd)
	if err != nil {
		return res, err
	}
	res.Commits = []protocol.GitLogEntry{}
	for rec := range strings.SplitSeq(string(out), logEnd) {
		f := strings.Split(rec, logSep)
		if len(f) < 7 || f[0] == "" {
			continue
		}
		e := protocol.GitLogEntry{
			Hash:      strings.TrimSpace(f[0]),
			ShortHash: f[1],
			Author:    f[3],
			Subject:   strings.TrimRight(f[6], "\n"),
		}
		if f[2] != "" {
			e.Parents = strings.Fields(f[2])
		}
		if t, err := time.Parse(time.RFC3339, f[4]); err == nil {
			e.Date = t
		}
		if f[5] != "" {
			for r := range strings.SplitSeq(f[5], ", ") {
				e.Refs = append(e.Refs, strings.TrimSpace(r))
			}
		}
		res.Commits = append(res.Commits, e)
	}
	return res, nil
}

// ReadGitBranches lists local and remote branches of the repository at cwd.
func ReadGitBranches(ctx context.Context, cwd string) (protocol.GitBranchesResponse, error) {
	res := protocol.GitBranchesResponse{Cwd: cwd, Local: []string{}, Remotes: []string{}}
	inside, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return res, nil
	}
	res.IsRepo = true
	res.Branch = currentBranch(ctx, cwd)
	out, err := runGit(ctx, cwd, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return res, err
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "refs/heads/"):
			res.Local = append(res.Local, strings.TrimPrefix(line, "refs/heads/"))
		case strings.HasPrefix(line, "refs/remotes/"):
			name := strings.TrimPrefix(line, "refs/remotes/")
			if strings.HasSuffix(name, "/HEAD") {
				continue
			}
			res.Remotes = append(res.Remotes, name)
		}
	}
	return res, nil
}

// GitCheckout switches cwd to branch, optionally creating it with -b.
func GitCheckout(ctx context.Context, cwd, branch string, create bool) error {
	branch = strings.TrimSpace(branch)
	if branch == "" || strings.HasPrefix(branch, "-") {
		return errors.New("branch name required")
	}
	if _, err := runGit(ctx, cwd, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	args := []string{"checkout"}
	if create {
		args = append(args, "-b")
	}
	args = append(args, branch)
	_, err := runGit(ctx, cwd, args...)
	return err
}

// ReadGitCommitDetail returns one commit's metadata and per-file patches.
func ReadGitCommitDetail(ctx context.Context, cwd, hash string) (protocol.GitCommitDetailResponse, error) {
	var res protocol.GitCommitDetailResponse
	if !gitHashPattern.MatchString(hash) {
		return res, errors.New("invalid commit hash")
	}
	if _, err := runGit(ctx, cwd, "cat-file", "-e", hash+"^{commit}"); err != nil {
		return res, fmt.Errorf("commit %s not found", hash)
	}
	meta, err := runGit(ctx, cwd, "log", "-1", "--format=%H"+logSep+"%h"+logSep+"%P"+logSep+"%an"+logSep+"%aI"+logSep+"%D"+logSep+"%s", hash)
	if err != nil {
		return res, err
	}
	fields := strings.Split(strings.TrimRight(string(meta), "\n"), logSep)
	if len(fields) >= 7 {
		res.Commit = protocol.GitLogEntry{Hash: fields[0], ShortHash: fields[1], Author: fields[3], Subject: fields[6]}
		if fields[2] != "" {
			res.Commit.Parents = strings.Fields(fields[2])
		}
		if t, err := time.Parse(time.RFC3339, fields[4]); err == nil {
			res.Commit.Date = t
		}
		if fields[5] != "" {
			for r := range strings.SplitSeq(fields[5], ", ") {
				res.Commit.Refs = append(res.Commit.Refs, strings.TrimSpace(r))
			}
		}
	}
	patchOut, err := runGit(ctx, cwd, "show", "--format=", "--patch", "--no-color", hash)
	if err != nil {
		return res, err
	}
	res.Patch = truncate(string(patchOut), maxPatchBytes)
	patches := splitPatch(patchOut)
	ns, _ := runGit(ctx, cwd, "show", "--format=", "--numstat", "-z", hash)
	counts := parseNumstatZ(ns)
	for p, patch := range patches {
		df := protocol.DiffFile{Path: p, Patch: truncate(patch, maxPatchBytes)}
		if c, ok := counts[p]; ok {
			df.Added, df.Removed = c[0], c[1]
		}
		res.Files = append(res.Files, df)
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })
	return res, nil
}

var gitHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// unsafeBranchChars are replaced with "-" in worktree directory names.
var unsafeBranchChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeBranch(branch string) string {
	s := unsafeBranchChars.ReplaceAllString(branch, "-")
	s = strings.Trim(s, ".-")
	if s == "" {
		return "worktree"
	}
	return s
}

// WorktreesDir is where managed worktrees live inside a repo.
const WorktreesDir = ".amate-worktrees"

// CreateWorktree creates a git worktree for branch inside
// <repoDir>/.amate-worktrees/<sanitized-branch>, based on baseRef
// (default "HEAD"). When the branch already exists it is checked out
// directly; otherwise it is created from baseRef. It returns the
// worktree path.
func CreateWorktree(ctx context.Context, repoDir, branch, baseRef string) (string, error) {
	if err := validID(sanitizeBranch(branch)); err != nil {
		return "", fmt.Errorf("invalid branch %q", branch)
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}
	dir := filepath.Join(repoDir, WorktreesDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, sanitizeBranch(branch))

	if runGitOK(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch) {
		if _, err := runGit(ctx, repoDir, "worktree", "add", path, branch); err != nil {
			return "", err
		}
	} else {
		if _, err := runGit(ctx, repoDir, "worktree", "add", "-b", branch, path, baseRef); err != nil {
			return "", err
		}
	}
	settings, err := ReadWorktreeSettings(ctx, repoDir)
	if err != nil {
		return path, err
	}
	if err := copyWorktreeIncludes(repoDir, path, settings.Include); err != nil {
		return path, fmt.Errorf("copy worktree files: %w", err)
	}
	if err := runWorktreeCommand(ctx, path, settings.Setup); err != nil {
		return path, fmt.Errorf("worktree setup failed: %w", err)
	}
	return path, nil
}

// RemoveWorktree removes a worktree previously created by
// CreateWorktree. It refuses paths outside <repoDir>/.amate-worktrees
// and refuses to force-remove a worktree with local modifications.
func RemoveWorktree(ctx context.Context, repoDir, worktreePath string) error {
	return RemoveWorktreeWithOptions(ctx, repoDir, worktreePath, false)
}

// RemoveWorktreeWithOptions removes a managed worktree. Force permits
// removing a worktree that still has local changes after the user has
// reviewed them in the removal preview.
func RemoveWorktreeWithOptions(ctx context.Context, repoDir, worktreePath string, force bool) error {
	base := filepath.Join(repoDir, WorktreesDir)
	abs, err := filepath.Abs(worktreePath)
	if err != nil {
		return err
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return err
	}
	if filepath.Dir(abs) != absBase {
		return fmt.Errorf("refusing to remove %q: not under %s", worktreePath, absBase)
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, abs)
	_, err = runGit(ctx, repoDir, args...)
	return err
}
