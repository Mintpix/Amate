package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// --- git inspector -------------------------------------------------

func TestGitInspectorStageDiscardCommitHistory(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	if !textsHave(tt, "staged.go") || !textsHave(tt, "dirty.go") || !textsHave(tt, "new.go") {
		t.Fatalf("git sections missing, texts %q", tt.Texts())
	}
	click(t, tt, "Open patch dirty.go")
	tt.Frame()
	tt.Frame()
	if !textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("patch missing, texts %q", tt.Texts())
	}
	click(t, tt, "Stage dirty.go")
	tt.Frame()
	tt.Frame()
	if len(m.gitRequests) != 1 || m.gitRequests[0].Paths[0] != "dirty.go" {
		t.Fatalf("stage requests = %+v", m.gitRequests)
	}
	click(t, tt, "Discard dirty.go")
	tt.Frame()
	if _, ok := tt.Find("Confirm discard dirty.go"); !ok {
		t.Fatalf("discard confirmation missing, texts %q", tt.Texts())
	}
	click(t, tt, "Confirm discard dirty.go")
	tt.Frame()
	if len(m.gitRequests) != 2 || m.gitRequests[1].Paths[0] != "dirty.go" {
		t.Fatalf("discard requests = %+v", m.gitRequests)
	}
	m.mu.Lock()
	ops := append([]gitOp(nil), m.gitOps...)
	m.mu.Unlock()
	if len(ops) != 2 || ops[0].op != "stage" || ops[0].sid != "s-1" || ops[0].paths[0] != "dirty.go" || ops[1].op != "discard" || ops[1].sid != "s-1" || ops[1].paths[0] != "dirty.go" {
		t.Fatalf("git ops = %+v", ops)
	}
	focus(t, tt, "Commit message")
	tt.Type("feat: git ui")
	click(t, tt, "Commit")
	tt.Frame()
	if len(m.gitCommits) != 1 || m.gitCommits[0] != "feat: git ui" {
		t.Fatalf("commits = %+v", m.gitCommits)
	}
	click(t, tt, "History")
	tt.Frame()
	if !textsHave(tt, "first commit") {
		t.Fatalf("history missing, texts %q", tt.Texts())
	}
}

// At exactly 720 DIP (inspector ≈258 DIP) the row's inline actions
// and the two-step discard confirm remain clickable.
func TestGitRowActionsAt720(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 720, 600)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Stage dirty.go")
	tt.Frame()
	tt.Frame()
	if len(m.gitRequests) == 0 || m.gitRequests[0].Paths[0] != "dirty.go" {
		t.Fatalf("stage at 720 DIP failed: %+v", m.gitRequests)
	}
	click(t, tt, "Discard dirty.go")
	tt.Frame()
	if _, ok := tt.Find("Confirm discard dirty.go"); !ok {
		t.Fatalf("confirm missing at 720 DIP, texts %q", tt.Texts())
	}
	click(t, tt, "Confirm discard dirty.go")
	tt.Frame()
	if len(m.gitRequests) != 2 {
		t.Fatalf("confirm at 720 DIP failed: %+v", m.gitRequests)
	}
}

// At the 220 DIP minimum inspector width the row's inline actions
// and the two-step discard confirm/cancel stay clickable.
func TestGitRowActionsAt220(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	a.inspWidth.Set(220)
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Stage dirty.go")
	tt.Frame()
	tt.Frame()
	if len(m.gitRequests) == 0 || m.gitRequests[0].Paths[0] != "dirty.go" {
		t.Fatalf("stage at 220 DIP failed: %+v", m.gitRequests)
	}
	// The staged row's Unstage stays reachable too.
	click(t, tt, "Discard dirty.go")
	tt.Frame()
	if _, ok := tt.Find("Confirm discard dirty.go"); !ok {
		t.Fatalf("confirm missing at 220 DIP, texts %q", tt.Texts())
	}
	click(t, tt, "Cancel discard dirty.go")
	tt.Frame()
	if len(m.gitRequests) != 1 {
		t.Fatalf("cancel fired a request: %+v", m.gitRequests)
	}
	click(t, tt, "Discard dirty.go")
	tt.Frame()
	click(t, tt, "Confirm discard dirty.go")
	tt.Frame()
	if len(m.gitRequests) != 2 {
		t.Fatalf("confirm at 220 DIP failed: %+v", m.gitRequests)
	}
}

// Conflicted rows stay read-only: only a patch preview, never the
// ordinary Stage/Discard controls.
func TestGitConflictedRowIsReadOnly(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	if !textsHave(tt, "conflict.go") {
		t.Fatalf("conflicted row missing, texts %q", tt.Texts())
	}
	for _, name := range []string{"Stage conflict.go", "Discard conflict.go", "Unstage conflict.go"} {
		if _, ok := tt.Find(name); ok {
			t.Fatalf("conflicted row exposes %q", name)
		}
	}
	if _, ok := tt.Find("Open patch conflict.go"); !ok {
		t.Fatalf("conflicted patch button missing, texts %q", tt.Texts())
	}
	// Clicking the path only loads a diff; no write request may follow.
	click(t, tt, "Open patch conflict.go")
	tt.Frame()
	tt.Frame()
	if len(m.gitRequests) != 0 {
		t.Fatalf("conflicted patch issued writes: %+v", m.gitRequests)
	}
}

// patchView mounts editor.DiffView for a real patch and falls back to
// readable text otherwise, including a parse-without-hunks case.
func TestPatchViewMountsDiffView(t *testing.T) {
	a := &App{}
	patch := "diff --git a/f.go b/f.go\nindex 111..222 100644\n--- a/f.go\n+++ b/f.go\n@@ -1,2 +1,3 @@\n package main\n+import \"os\"\n func main() {}\n"
	tt := ui.NewTester(func() { a.patchView(patch, 200) }, 800, 600)
	tt.Frame()
	if !textsHave(tt, "@@ -1,2 +1,3 @@") {
		t.Fatalf("DiffView hunk header missing, texts %q", tt.Texts())
	}
	// Multi-file patch renders both files under their names.
	multi := patch + "diff --git a/g.go b/g.go\nindex 333..444 100644\n--- a/g.go\n+++ b/g.go\n@@ -1,1 +1,2 @@\n package g\n+var X = 1\n"
	ttm := ui.NewTester(func() { a.patchView(multi, 200) }, 800, 600)
	ttm.Frame()
	if !textsHave(ttm, "f.go") || !textsHave(ttm, "g.go") {
		t.Fatalf("multi-file names missing, texts %q", ttm.Texts())
	}
	// Unparsable input renders the raw patch text.
	tt2 := ui.NewTester(func() { a.patchView("@@ fallback patch", 200) }, 800, 600)
	tt2.Frame()
	if !textsHave(tt2, "@@ fallback patch") {
		t.Fatalf("fallback patch missing, texts %q", tt2.Texts())
	}
	// A header-only patch parses to zero hunks: still the fallback.
	tt3 := ui.NewTester(func() {
		a.patchView("diff --git a/f.go b/f.go\nindex 111..222 100644\n--- a/f.go\n+++ b/f.go\n", 200)
	}, 800, 600)
	tt3.Frame()
	if !textsHave(tt3, "index 111..222") {
		t.Fatalf("hunkless patch blank, texts %q", tt3.Texts())
	}
}

func TestGitStageAllAndUnstageAll(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	// Section batch actions send the section's exact paths, never
	// `git add -A`, so conflicts can never be marked resolved.
	click(t, tt, "Stage all unstaged")
	tt.Frame()
	if len(m.gitRequests) != 1 || m.gitRequests[0].All || m.gitRequests[0].Paths[0] != "dirty.go" {
		t.Fatalf("stage all = %+v", m.gitRequests)
	}
	click(t, tt, "Unstage all")
	tt.Frame()
	if len(m.gitRequests) != 2 || m.gitRequests[1].All || m.gitRequests[1].Paths[0] != "staged.go" {
		t.Fatalf("unstage all = %+v", m.gitRequests)
	}
	m.mu.Lock()
	ops := append([]gitOp(nil), m.gitOps...)
	m.mu.Unlock()
	if len(ops) != 2 || ops[0].op != "stage" || ops[0].all || ops[1].op != "unstage" || ops[1].all {
		t.Fatalf("git ops = %+v", ops)
	}
}

func TestGitPatchSelectionsForStagedAndUnstaged(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Open patch staged.go")
	tt.Frame()
	if !textsHave(tt, "@@ staged staged.go patch") {
		t.Fatalf("staged patch missing, texts %q", tt.Texts())
	}
	click(t, tt, "Open patch dirty.go")
	tt.Frame()
	if !textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("unstaged patch missing, texts %q", tt.Texts())
	}
	m.mu.Lock()
	diffs := append([]gitDiffCall(nil), m.gitDiffs...)
	m.mu.Unlock()
	if len(diffs) < 2 || !diffs[0].staged || diffs[1].staged || diffs[0].path != "staged.go" || diffs[1].path != "dirty.go" || diffs[0].sid != "s-1" || diffs[1].sid != "s-1" {
		t.Fatalf("patch selections = %+v", diffs)
	}
}

func TestGitWriteCompletionAfterSessionSwitch(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	tv := a.threadView("s-1")
	tv.Git.CommitMsg.Set("one")
	m.mu.Lock()
	m.gitGate = make(chan struct{})
	gate := m.gitGate
	m.mu.Unlock()
	a.gitCommit("s-1")
	waitUI(t, tt, func() bool { return tv.Git.Writing.Peek() })
	selectSession(t, tt, a, "s-2")
	tv.Git.CommitMsg.Set("edited while away")
	close(gate)
	waitUI(t, tt, func() bool { return !tv.Git.Writing.Peek() })
	if got := tv.Git.CommitMsg.Peek(); got != "edited while away" {
		t.Fatalf("draft cleared after switch: %q", got)
	}
}

func TestGitMutationsShowPersistentSuccessNotice(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Stage dirty.go")
	tt.Frame()
	if !textsHave(tt, "Staged dirty.go") {
		t.Fatalf("stage notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "Unstage all")
	tt.Frame()
	if !textsHave(tt, "Unstaged staged.go") {
		t.Fatalf("unstage notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "Discard dirty.go")
	tt.Frame()
	click(t, tt, "Confirm discard dirty.go")
	tt.Frame()
	if !textsHave(tt, "Discarded dirty.go") {
		t.Fatalf("discard notice missing, texts %q", tt.Texts())
	}
	focus(t, tt, "Commit message")
	tt.Type("feat: notice")
	click(t, tt, "Commit")
	tt.Frame()
	if !textsHave(tt, "Committed changes") {
		t.Fatalf("commit notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "Dismiss git notice")
	tt.Frame()
	if textsHave(tt, "Committed changes") {
		t.Fatalf("dismiss did not clear notice, texts %q", tt.Texts())
	}
}

func TestGitRowClickOpensPatchAndDismissClosesIt(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	tt.Frame()
	click(t, tt, "Open patch dirty.go")
	tt.Frame()
	tt.Frame()
	if !textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("row click did not open patch, texts %q", tt.Texts())
	}
	m.mu.Lock()
	diffs := append([]gitDiffCall(nil), m.gitDiffs...)
	m.mu.Unlock()
	if len(diffs) == 0 || diffs[len(diffs)-1].path != "dirty.go" {
		t.Fatalf("row click diff calls = %+v", diffs)
	}
	click(t, tt, "Dismiss patch")
	tt.Frame()
	if textsHave(tt, "@@ dirty.go patch") {
		t.Fatalf("dismiss left patch visible, texts %q", tt.Texts())
	}
	tv := a.threadView("s-1")
	if tv.Git.Patch.Peek() != nil || tv.Git.SelectedPath.Peek() != "" {
		t.Fatalf("dismiss kept state patch=%v path=%q", tv.Git.Patch.Peek(), tv.Git.SelectedPath.Peek())
	}
}

func TestDiffInspectorShowsCombinedStagedWorktreeHint(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Diff")
	tt.Frame()
	if !textsHave(tt, "Combined staged + worktree changes") {
		t.Fatalf("combined diff hint missing, texts %q", tt.Texts())
	}
}

func TestGitDiffEditorThemeUsesActiveScheme(t *testing.T) {
	for _, sc := range themeSchemeList() {
		theme := gitDiffEditorTheme(sc)
		if theme.Background != sc.Bg || theme.Text != sc.Text ||
			theme.LineNumber != sc.Muted || theme.GutterBorder != sc.Border ||
			theme.Added != sc.Success || theme.Deleted != sc.Danger || theme.Modified != sc.Accent {
			t.Errorf("%s diff theme did not use active scheme: %+v", sc.Key, theme)
		}
	}
}
