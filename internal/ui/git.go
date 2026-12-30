package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// GitView is the per-session Git inspector's reactive state.
type GitView struct {
	Status         *ui.Signal[*protocol.GitStatus]
	Log            *ui.Signal[*protocol.GitLogResponse]
	LogFilter      *ui.Signal[string]
	LogLimit       *ui.Signal[int]
	LogPageLoading *ui.Signal[bool]
	LogPageErr     *ui.Signal[string]
	Err            *ui.Signal[string]
	Tab            *ui.Signal[int]
	SelectedPath   *ui.Signal[string]
	SelectedStaged *ui.Signal[bool]
	Patch          *ui.Signal[*protocol.WorkspaceDiff]
	PatchFailed    *ui.Signal[bool]
	CommitMsg      *ui.Signal[string]
	ConfirmDiscard *ui.Signal[string]
	Busy           *ui.Signal[bool]
	Writing        *ui.Signal[bool]
	Notice         *ui.Signal[string]
	Branches       *ui.Signal[*protocol.GitBranchesResponse]
	BranchOpen     *ui.Signal[bool]
	NewBranch      *ui.Signal[string]
	SelectedCommit *ui.Signal[string]
	CommitDetail   *ui.Signal[*protocol.GitCommitDetailResponse]

	noticeCancel func()
}

func newGitView() *GitView {
	return &GitView{
		Status:         ui.NewSignal[*protocol.GitStatus](nil),
		Log:            ui.NewSignal[*protocol.GitLogResponse](nil),
		LogFilter:      ui.NewSignal(""),
		LogLimit:       ui.NewSignal(gitLogPageSize),
		LogPageLoading: ui.NewSignal(false),
		LogPageErr:     ui.NewSignal(""),
		Err:            ui.NewSignal(""),
		Tab:            ui.NewSignal(0),
		SelectedPath:   ui.NewSignal(""),
		SelectedStaged: ui.NewSignal(false),
		Patch:          ui.NewSignal[*protocol.WorkspaceDiff](nil),
		PatchFailed:    ui.NewSignal(false),
		CommitMsg:      ui.NewSignal(""),
		ConfirmDiscard: ui.NewSignal(""),
		Busy:           ui.NewSignal(false),
		Writing:        ui.NewSignal(false),
		Notice:         ui.NewSignal(""),
		Branches:       ui.NewSignal[*protocol.GitBranchesResponse](nil),
		BranchOpen:     ui.NewSignal(false),
		NewBranch:      ui.NewSignal(""),
		SelectedCommit: ui.NewSignal(""),
		CommitDetail:   ui.NewSignal[*protocol.GitCommitDetailResponse](nil),
	}
}

func (a *App) loadGitPane(gen int, id string, tv *ThreadView, pseq int, ctx context.Context, done chan struct{}) {
	b := a.backend
	if b == nil {
		close(done)
		return
	}
	var (
		st   protocol.GitStatus
		log  protocol.GitLogResponse
		brs  protocol.GitBranchesResponse
		berr error
		err  error
	)
	a.guardedDone(gen, done, func() {
		var lerr error
		st, err = b.GitStatus(ctx, id)
		log, lerr = b.GitLog(ctx, id, 30)
		if err == nil {
			err = lerr
		}
		brs, berr = b.GitBranches(ctx, id)
	}, func() bool {
		return a.activeID.Peek() == id && a.gitSeq == pseq
	}, func() {
		tv.Git.Busy.Set(false)
		if err != nil && ctx.Err() == nil {
			tv.Git.PatchFailed.Set(false)
			tv.Git.Err.Set(err.Error())
			return
		}
		tv.Git.PatchFailed.Set(false)
		tv.Git.Err.Set("")
		tv.Git.Status.Set(&st)
		tv.Git.Log.Set(&log)
		tv.Git.LogLimit.Set(gitLogPageSize)
		tv.Git.LogPageLoading.Set(false)
		tv.Git.LogPageErr.Set("")
		if berr == nil {
			tv.Git.Branches.Set(&brs)
		}
	})
}

func (a *App) gitCheckoutBranch(sid, branch string, create bool) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return
	}
	notice := "Switched to " + branch
	if create {
		notice = "Created branch " + branch
	}
	var tv *ThreadView
	a.gitMutation(sid, notice, func(ctx context.Context, b Backend) error {
		return b.GitCheckout(ctx, sid, protocol.GitCheckoutRequest{Branch: branch, Create: create})
	}, func() {
		tv = a.views[sid]
		if tv != nil {
			tv.Git.BranchOpen.Set(false)
			tv.Git.NewBranch.Set("")
			tv.Git.SelectedCommit.Set("")
			tv.Git.CommitDetail.Set(nil)
		}
	})
}

func (a *App) gitSelectCommit(tv *ThreadView, hash string) {
	id := tv.Thread.Info.ID
	b := a.backend
	if b == nil || tv == nil || hash == "" {
		return
	}
	tv.Git.SelectedCommit.Set(hash)
	tv.Git.CommitDetail.Set(nil)
	gen := a.connGen
	a.gitDiffSeq++
	seq := a.gitDiffSeq
	ctx := a.workCtxOrBG()
	var detail protocol.GitCommitDetailResponse
	var derr error
	a.guarded(gen, func() {
		detail, derr = b.GitCommitDetail(ctx, id, hash)
	}, func() bool {
		return a.views[id] == tv && tv.Git.SelectedCommit.Peek() == hash && a.gitDiffSeq == seq
	}, func() {
		if derr != nil {
			tv.Git.Err.Set(derr.Error())
			return
		}
		tv.Git.CommitDetail.Set(&detail)
	})
}

func discardKey(staged bool, path string) string {
	if staged {
		return "staged\x00" + path
	}
	return "worktree\x00" + path
}

func (a *App) gitSelect(sid string, staged bool, path string) {
	tv := a.threadView(sid)
	tv.Git.SelectedPath.Set(path)
	tv.Git.SelectedStaged.Set(staged)
	tv.Git.Patch.Set(nil)
	tv.Git.PatchFailed.Set(false)
	tv.Git.Err.Set("")
	tv.Git.ConfirmDiscard.Set("")
	a.loadGitDiff(sid, staged, path)
}

// retryGitError reissues the failed scoped patch load when that was
// the failure, otherwise it reloads the Git status pane.
func (a *App) retryGitError(tv *ThreadView) {
	g := tv.Git
	if g.PatchFailed.Peek() {
		if path := g.SelectedPath.Peek(); path != "" {
			a.loadGitDiff(tv.Thread.Info.ID, g.SelectedStaged.Peek(), path)
			return
		}
	}
	a.loadPane(paneGit)
}

func (a *App) loadGitDiff(sid string, staged bool, path string) {
	b := a.backend
	tv := a.views[sid]
	if b == nil || tv == nil {
		return
	}
	gen := a.connGen
	a.gitDiffSeq++
	seq := a.gitDiffSeq
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	var d protocol.WorkspaceDiff
	var derr error
	a.guarded(gen, func() {
		d, derr = b.DiffScoped(ctx, sid, staged, path)
	}, func() bool {
		return a.activeID.Peek() == sid && a.gitDiffSeq == seq
	}, func() {
		if derr != nil && ctx.Err() == nil {
			tv.Git.PatchFailed.Set(true)
			tv.Git.Err.Set(derr.Error())
			return
		}
		tv.Git.PatchFailed.Set(false)
		tv.Git.Err.Set("")
		tv.Git.Patch.Set(&d)
	})
}

func gitPathsLabel(verb string, paths []string) string {
	if len(paths) == 1 {
		return verb + " " + paths[0]
	}
	return fmt.Sprintf("%s %d files", verb, len(paths))
}

func (a *App) gitStage(sid string, paths []string, all bool) {
	notice := gitPathsLabel("Staged", paths)
	if all {
		notice = "Staged all changes"
	}
	a.gitMutation(sid, notice, func(ctx context.Context, b Backend) error {
		return b.GitStage(ctx, sid, protocol.GitPathsRequest{Paths: paths, All: all})
	})
}

func (a *App) gitUnstage(sid string, paths []string, all bool) {
	notice := gitPathsLabel("Unstaged", paths)
	if all {
		notice = "Unstaged all changes"
	}
	a.gitMutation(sid, notice, func(ctx context.Context, b Backend) error {
		return b.GitUnstage(ctx, sid, protocol.GitPathsRequest{Paths: paths, All: all})
	})
}

func (a *App) gitDiscard(sid, path string) {
	a.gitMutation(sid, "Discarded "+path, func(ctx context.Context, b Backend) error {
		return b.GitDiscard(ctx, sid, protocol.GitPathsRequest{Paths: []string{path}})
	})
}

func (a *App) gitCommit(sid string) {
	tv := a.views[sid]
	if tv == nil || tv.Git.Busy.Peek() || tv.Git.Writing.Peek() {
		return
	}
	msg := strings.TrimSpace(tv.Git.CommitMsg.Peek())
	draft := tv.Git.CommitMsg.Peek()
	if msg == "" {
		return
	}
	a.gitMutation(sid, "Committed changes", func(ctx context.Context, b Backend) error {
		_, err := b.GitCommit(ctx, sid, msg)
		return err
	}, func() {
		if tv.Git.CommitMsg.Peek() == draft {
			tv.Git.CommitMsg.Set("")
		}
	})
}

func (a *App) gitMutation(sid, notice string, fn func(context.Context, Backend) error, after ...func()) {
	b := a.backend
	tv := a.views[sid]
	if b == nil || tv == nil || tv.Git.Busy.Peek() || tv.Git.Writing.Peek() {
		return
	}
	gen := a.connGen
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	tv.Git.Writing.Set(true)
	tv.Git.Err.Set("")
	tv.Git.PatchFailed.Set(false)
	tv.Git.Notice.Set("")
	tv.Git.ConfirmDiscard.Set("")
	tv.Git.Patch.Set(nil)
	a.gitDiffSeq++
	var merr error
	a.guarded(gen, func() {
		merr = fn(ctx, b)
	}, func() bool {
		return a.views[sid] == tv
	}, func() {
		tv.Git.Writing.Set(false)
		if merr != nil {
			tv.Git.Err.Set(merr.Error())
			return
		}
		for _, f := range after {
			f()
		}
		a.setGitNotice(tv, notice)
		if a.activeID.Peek() == sid {
			a.loadPane(paneGit)
		}
	})
}

func (a *App) setGitNotice(tv *ThreadView, msg string) {
	if tv == nil || msg == "" {
		return
	}
	g := tv.Git
	g.Notice.Set(msg)
	if g.noticeCancel != nil {
		g.noticeCancel()
		g.noticeCancel = nil
	}
	if a.ctx != nil {
		g.noticeCancel = a.ctx.After(4*time.Second, func() {
			g.Notice.Set("")
			g.noticeCancel = nil
		})
	}
}

func (a *App) gitInspector() {
	tv := a.threadView(a.activeID.Peek())
	g := tv.Git
	ui.Dynamic(func() {
		a.threadsVer.Get()
		a.worktreeCard(tv)
	})
	ui.Show(func() bool { return g.Err.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(g.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").OnClick(func() { a.retryGitError(tv) })
		})
	})
	ui.Show(func() bool { return g.Notice.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor)).Children(func() {
			ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(successColor))
			ui.Text(g.Notice).Style(s.FontSize(12), s.TextColor(successColor),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			iconButton(iconClose, "Dismiss git notice").Tooltip(T("Dismiss")).
				OnClick(func() { g.Notice.Set("") })
		})
	})
	ui.Show(func() bool { return g.Busy.Get() || g.Writing.Get() }, func() {
		ui.Text(T("Working…")).Style(smallMuted)
	})
	ui.Show(func() bool { return g.Status.Get() == nil }, func() {
		ui.Text(T("Loading Git status…")).Style(muted)
	}, func() {
		ui.Dynamic(func() {
			st := g.Status.Get()
			if st == nil {
				return
			}
			if !st.IsRepo {
				ui.Text(Tf("Not a git repository: %s", st.Cwd)).Style(muted)
				return
			}
			// Vertical rhythm: segmented switch, commit row and the file
			// list keep an 8px gap between them.
			ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				a.runConfigsPanel(tv)
				segmentControl(g.Tab, []string{T("Changes"), T("History")}, nil, "Git view", true)
				ui.Show(func() bool {
					return st.Ahead > 0 || st.Behind > 0
				}, func() {
					ui.Text(func() string {
						out := ""
						if st.Ahead > 0 {
							out += fmt.Sprintf("↑%d ", st.Ahead)
						}
						if st.Behind > 0 {
							out += fmt.Sprintf("↓%d", st.Behind)
						}
						return strings.TrimSpace(out)
					}).Style(smallMuted)
				})
				a.gitBranchBar(tv)
				ui.Show(func() bool { return g.Tab.Get() == 1 }, func() {
					a.gitHistory(tv)
				}, func() {
					a.gitChanges(tv, st)
				})
			})
		})
	})
}

// worktreeCard surfaces a managed worktree and offers cleanup once the
// session has ended; live sessions must be stopped first.
func (a *App) worktreeCard(tv *ThreadView) {
	info := tv.Thread.Info
	if info.WorktreePath == "" {
		return
	}
	ui.Column().Style(inspectorCard(), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Icon(iconGitCommit).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Accent))
			ui.Text(T("Managed worktree")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			if info.Branch != "" {
				ui.Text(info.Branch).Style(softBadge(s.Palette.Accent))
			}
		})
		ui.Text(info.WorktreePath).Style(s.Font("monospace"), s.FontSize(11),
			s.TextColor(s.Palette.TextMuted), s.Wrap(true))
		ui.Show(func() bool { return tv.WorktreeErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(dangerColor))
				ui.Text(tv.WorktreeErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Show(tv.WorktreeConfirm, func() {
			a.worktreeRemovalPanel(tv)
		}, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ghostPillButton("Remove worktree").Disabled(func() bool {
					return tv.WorktreeBusy.Get() || tv.Thread.Info.Status != protocol.StatusStopped
				}).OnClick(func() { a.openWorktreeRemoval(tv) })
				ghostPillButton("Worktree settings").OnClick(func() {
					tv.WorktreeSettingsOpen.Set(!tv.WorktreeSettingsOpen.Peek())
					if tv.WorktreeSettingsOpen.Peek() {
						a.worktreeLoadSettings(tv)
					}
				})
				if tv.Thread.Info.Status != protocol.StatusStopped {
					ui.Text(T("Stop this session before removing its worktree.")).Style(smallMuted)
				}
			})
		})
		ui.Show(tv.WorktreeSettingsOpen, func() {
			a.worktreeSettingsPanel(tv)
		})
	})
}

// worktreeRemovalPanel shows the dirty-file preview, unmerged commits,
// branch-deletion choice and the confirm button for worktree removal.
func (a *App) worktreeRemovalPanel(tv *ThreadView) {
	ui.DynamicOn(tv.WorktreePreview.Get, func(preview *protocol.WorktreeRemovalPreview) {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(10, 12), s.Radius(8),
			s.Background(dangerSoftColor)).Children(func() {
			ui.Text(T("Remove this worktree?")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			if preview == nil {
				ui.Text(T("Checking changes and branch safety…")).Style(smallMuted)
			} else {
				a.worktreeRemovalPreview(tv, preview)
			}
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				dangerButton(worktreeRemoveLabel(preview)).Disabled(func() bool {
					return tv.WorktreeBusy.Get() || preview == nil || !preview.CanRemove
				}).OnClick(func() { a.removeActiveWorktree(tv, false) })
				ui.Show(tv.WorktreeTeardownFail, func() {
					ghostPillButton("Remove without teardown").Disabled(tv.WorktreeBusy.Get).
						OnClick(func() { a.removeActiveWorktree(tv, true) })
				})
				ghostPillButton("Cancel").Style(borderedPillStyle()).OnClick(func() {
					tv.WorktreeConfirm.Set(false)
					tv.WorktreePreview.Set(nil)
					tv.WorktreeTeardownFail.Set(false)
				})
			})
		})
	})
}

func worktreeRemoveLabel(preview *protocol.WorktreeRemovalPreview) string {
	if preview != nil && preview.Dirty {
		return T("Remove anyway (discard changes)")
	}
	return T("Confirm removal")
}

func (a *App) worktreeRemovalPreview(tv *ThreadView, preview *protocol.WorktreeRemovalPreview) {
	if preview.Branch != "" {
		ui.Text(Tf("Branch: %s", preview.Branch)).Style(s.FontSize(11),
			s.Font("monospace"), s.Wrap(true))
	}
	if preview.Reason != "" && !preview.CanRemove {
		ui.Text(T(preview.Reason)).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
	}
	if len(preview.Changes) > 0 {
		ui.Text(Tf("%d uncommitted file(s) will be discarded:", len(preview.Changes))).
			Style(s.FontSize(11), s.Wrap(true))
		ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.MaxHeight(150),
			s.Overflow(s.Clip)).Children(func() {
			ui.ScrollView().Label(T("Changed files")).Style(s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, f := range preview.Changes {
						file := f
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(file.Path).Style(s.Font("monospace"), s.FontSize(11),
								s.Grow(1), s.MinWidth(0), s.Ellipsis("…"))
							ui.Text(Tf("+%d −%d", file.Added, file.Removed)).
								Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
						})
					}
				})
			})
		})
	}
	if preview.Unmerged > 0 {
		ui.Text(Tf("%d commit(s) on this branch are not on the base branch.", preview.Unmerged)).
			Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
	}
	if preview.TeardownConfigured {
		ui.Text(T("Teardown command will run in the worktree before removal.")).Style(smallMuted)
	}
	if preview.Branch != "" {
		canDelete := preview.Unmerged == 0 && !preview.BranchBusy
		ui.Switch(tv.WorktreeDeleteBranch, T("Delete the worktree branch")).
			Disabled(func() bool { return !canDelete })
		if preview.Unmerged > 0 {
			ui.Text(T("The branch has unmerged commits and will be kept.")).Style(smallMuted)
		}
	}
}

func (a *App) openWorktreeRemoval(tv *ThreadView) {
	id := tv.Thread.Info.ID
	b := a.backend
	if b == nil || id == "" {
		tv.WorktreeErr.Set(T("Not connected to a daemon."))
		return
	}
	tv.WorktreeErr.Set("")
	tv.WorktreePreview.Set(nil)
	tv.WorktreeDeleteBranch.Set(false)
	tv.WorktreeTeardownFail.Set(false)
	tv.WorktreeConfirm.Set(true)
	gen := a.connGen
	ctx := a.workCtxOrBG()
	var preview protocol.WorktreeRemovalPreview
	var err error
	a.guarded(gen, func() {
		preview, err = b.PreviewWorktreeRemoval(ctx, id)
	}, func() bool { return a.views[id] == tv }, func() {
		if err != nil {
			tv.WorktreeConfirm.Set(false)
			tv.WorktreeErr.Set(Tf("Could not inspect worktree: %v", err))
			return
		}
		p := preview
		tv.WorktreeDeleteBranch.Set(p.Unmerged == 0 && p.Branch != "" && !p.BranchBusy)
		tv.WorktreePreview.Set(&p)
	})
}

func (a *App) removeActiveWorktree(tv *ThreadView, skipTeardown bool) {
	id := tv.Thread.Info.ID
	b := a.backend
	if b == nil || id == "" || tv.WorktreeBusy.Peek() {
		return
	}
	preview := tv.WorktreePreview.Peek()
	if preview == nil || !preview.CanRemove {
		return
	}
	force := preview.Dirty
	deleteBranch := tv.WorktreeDeleteBranch.Peek() && preview.Unmerged == 0
	gen := a.connGen
	tv.WorktreeBusy.Set(true)
	tv.WorktreeErr.Set("")
	ctx := a.workCtxOrBG()
	var updated protocol.SessionInfo
	var err error
	a.guarded(gen, func() {
		updated, err = b.RemoveWorktreeOptions(ctx, id, force, deleteBranch, skipTeardown)
	}, func() bool { return a.views[id] == tv }, func() {
		tv.WorktreeBusy.Set(false)
		if err != nil {
			tv.WorktreeErr.Set(Tf("Could not remove worktree: %v", err))
			if strings.Contains(err.Error(), "teardown failed") {
				tv.WorktreeTeardownFail.Set(true)
				return
			}
			tv.WorktreeConfirm.Set(false)
			tv.WorktreePreview.Set(nil)
			return
		}
		tv.Thread.Info = updated
		tv.WorktreeConfirm.Set(false)
		tv.WorktreePreview.Set(nil)
		tv.WorktreeTeardownFail.Set(false)
		tv.WorktreeErr.Set("")
		tv.Git.Notice.Set(T("Worktree removed · ") + updated.Cwd)
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		if a.activeID.Peek() == id {
			a.loadPane(paneGit)
		}
	})
}

func (a *App) gitChanges(tv *ThreadView, st *protocol.GitStatus) {
	g := tv.Git
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 0, 8, 0)).Children(func() {
			ui.TextInput(g.CommitMsg).Placeholder(T("Commit message")).Label(T("Commit message")).Style(s.Grow(1))
			primaryButton("Commit").Disabled(func() bool {
				return strings.TrimSpace(g.CommitMsg.Get()) == "" || len(st.Staged) == 0 || g.Busy.Get() || g.Writing.Get()
			}).Style(s.Disabled(s.Background(raisedColor), s.TextColor(s.Palette.TextMuted),
				s.BorderWidth(1), s.BorderColor(borderColor), s.Opacity(1))).
				OnClick(func() { a.gitCommit(tv.Thread.Info.ID) })
		})
		// Order: conflicts first, then tracked, then untracked.
		// Conflicted rows stay read-only: ordinary stage/discard
		// actions make no sense mid-merge, only Patch stays.
		if len(st.Conflicted) > 0 {
			a.gitSection("Conflicted", len(st.Conflicted), s.TextColor(dangerColor), nil)
			for _, f := range st.Conflicted {
				a.gitFileRow(tv, f, false, true)
			}
		}
		// Section batch actions pass the section's own paths, never
		// `git add -A`, so staging the Changes bucket can never mark
		// conflicted paths resolved.
		if len(st.Staged) > 0 {
			paths := entryPaths(st.Staged)
			a.gitSection("Staged", len(st.Staged), s.TextColor(s.Palette.TextMuted), func() {
				iconButton(iconSquareMinus, "Unstage all").Tooltip(T("Unstage all")).
					OnClick(func() { a.gitUnstage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Staged {
				a.gitFileRow(tv, f, true, false)
			}
		}
		if len(st.Unstaged) > 0 {
			paths := entryPaths(st.Unstaged)
			a.gitSection("Changes", len(st.Unstaged), s.TextColor(s.Palette.TextMuted), func() {
				iconButton(iconSquarePlus, "Stage all unstaged").Tooltip(T("Stage all")).
					OnClick(func() { a.gitStage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Unstaged {
				a.gitFileRow(tv, f, false, false)
			}
		}
		if len(st.Untracked) > 0 {
			paths := entryPaths(st.Untracked)
			a.gitSection("Untracked", len(st.Untracked), s.TextColor(s.Palette.TextMuted), func() {
				iconButton(iconSquarePlus, "Stage all untracked").Tooltip(T("Stage all")).
					OnClick(func() { a.gitStage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Untracked {
				a.gitFileRow(tv, f, false, false)
			}
		}
		if len(st.Staged)+len(st.Unstaged)+len(st.Untracked)+len(st.Conflicted) == 0 {
			ui.Text(T("Working tree clean")).Style(muted)
		}
		ui.Show(func() bool { return g.Patch.Get() != nil }, func() {
			ui.Column().Style(s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor),
				s.Padding(8, 0, 0, 0), s.Gap(4), s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					p := g.Patch.Get()
					if p == nil {
						return
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(T("Patch")).Style(s.FontWeight(s.Semibold), s.Grow(1))
						iconButton(iconClose, "Dismiss patch").Tooltip(T("Dismiss patch")).
							OnClick(func() {
								g.Patch.Set(nil)
								g.SelectedPath.Set("")
								g.SelectedStaged.Set(false)
							})
					})
					for _, f := range p.Files {
						file := f
						a.patchViewFile(file.Status, file.Path, file.Added, file.Removed,
							file.Patch, 220, nil)
					}
					if len(p.Files) == 0 {
						ui.Text(T("No patch for this file")).Style(smallMuted)
					}
				})
			})
		})
	})
}

// entryPaths extracts the paths of a status bucket.
func entryPaths(files []protocol.GitFileEntry) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Path
	}
	return out
}

// gitSection renders a section header: xs semibold name, a rounded
// count pill, and an optional icon batch action.
func (a *App) gitSection(name string, count int, color s.Attr, action func()) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Text(T(name)).Style(gitSectionStyle, color)
		ui.Textf("%d", count).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted),
			s.Padding(1, 6), s.Radius(8),
			s.BorderWidth(1), s.BorderColor(borderColor))
		ui.Spacer()
		if action != nil {
			action()
		}
	})
}

// gitFileRow renders a 28 DIP tree row: status glyph, path,
// green/red +N −N counts, then inline icon actions. Conflicted rows
// force the alert glyph and danger tone and stay read-only apart
// from the patch preview.
func (a *App) gitFileRow(tv *ThreadView, f protocol.GitFileEntry, staged, conflicted bool) {
	g := tv.Git
	key := discardKey(staged, f.Path)
	ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(28), s.Radius(6),
		s.Padding(0, 6),
		s.Dynamic(func() s.Attr {
			if g.SelectedPath.Get() == f.Path && g.SelectedStaged.Get() == staged {
				return s.Of(s.Background(selectedColor))
			}
			return s.Of(s.Hover(s.Background(hoverColor)))
		})).Group().Children(func() {
		mark, markColor := gitMark(f.Status), gitMarkColor(f.Status)
		if conflicted {
			mark, markColor = iconAlert, s.TextColor(dangerColor)
		}
		ui.Icon(mark).Style(s.Width(14), s.Height(14), markColor)
		ui.ButtonBase().Label(Tf("Open patch %s", f.Path)).Style(s.Of(s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start), s.Align(s.Center),
			s.Hover(s.TextColor(s.Palette.Text)))).OnClick(func() {
			a.gitSelect(tv.Thread.Info.ID, staged, f.Path)
		}).Children(func() {
			ui.Text(f.Path).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
		})
		if f.Added > 0 {
			ui.Textf("+%d", f.Added).Style(s.FontSize(11), s.TextColor(successColor),
				s.SingleLine(true))
		}
		if f.Removed > 0 {
			ui.Textf("−%d", f.Removed).Style(s.FontSize(11), s.TextColor(dangerColor),
				s.SingleLine(true))
		}
		if conflicted {
			return
		}
		// Trailing write actions follow hover-reveal: hidden
		// until the row is hovered or focused where hover exists,
		// always visible on touch, and pinned while the row is
		// selected or its discard is confirming.
		ui.Row().Style(s.Gap(2), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if !ui.Current().Preferences().AnyHover() {
					return s.Of(s.Opacity(1))
				}
				if g.ConfirmDiscard.Get() == key ||
					(g.SelectedPath.Get() == f.Path && g.SelectedStaged.Get() == staged) {
					return s.Of(s.Opacity(1))
				}
				return s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)),
					s.GroupFocusWithin(s.Opacity(1)))
			})).Children(func() {
			if staged {
				iconButton(iconSquareMinus, Tf("Unstage %s", f.Path)).Tooltip(T("Unstage")).
					OnClick(func() { a.gitUnstage(tv.Thread.Info.ID, []string{f.Path}, false) })
				return
			}
			iconButton(iconSquarePlus, Tf("Stage %s", f.Path)).Tooltip(T("Stage")).
				OnClick(func() { a.gitStage(tv.Thread.Info.ID, []string{f.Path}, false) })
			ui.Show(func() bool { return g.ConfirmDiscard.Get() == key }, func() {
				ghostPillButton("Yes").Label(Tf("Confirm discard %s", f.Path)).
					OnClick(func() { a.gitDiscard(tv.Thread.Info.ID, f.Path) })
				ghostPillButton("No").Label(Tf("Cancel discard %s", f.Path)).
					OnClick(func() { g.ConfirmDiscard.Set("") })
			}, func() {
				iconButton(iconClose, Tf("Discard %s", f.Path)).Tooltip(T("Discard")).
					OnClick(func() { g.ConfirmDiscard.Set(key) })
			})
		})
	})
}

// gitSectionStyle gives section labels the same readable 12 DIP weight
// used by other inspector panels.
var gitSectionStyle = s.Of(s.FontSize(12), s.FontWeight(s.Semibold),
	s.TextColor(s.Palette.TextMuted))

// gitMark picks the status glyph: added/untracked SquarePlus,
// modified SquareDot, deleted SquareMinus, conflicted TriangleAlert.
func gitMark(status string) *ui.SVG {
	switch status {
	case "A", "??", "added", "untracked":
		return iconSquarePlus
	case "D", "deleted":
		return iconSquareMinus
	case "U", "C", "conflicted":
		return iconAlert
	default:
		return iconSquareDot
	}
}

// gitMarkColor matches the glyph's tone: success for added, warning
// for modified, danger for deleted and conflicted.
func gitMarkColor(status string) s.Attr {
	switch status {
	case "A", "??", "added", "untracked":
		return s.TextColor(successColor)
	case "D", "U", "C", "deleted", "conflicted":
		return s.TextColor(dangerColor)
	default:
		return s.TextColor(warningColor)
	}
}

// patchView renders a unified diff inside one themed inspector card.
func (a *App) patchView(patch string, h float32) {
	a.patchViewFile("", "", 0, 0, patch, h, nil)
}

func (a *App) patchViewFile(status, path string, added, removed int, patch string, h float32, trailing func()) {
	ui.Column().Style(inspectorCard(), s.Width(s.Fill), s.Gap(6)).Children(func() {
		if path != "" || status != "" || trailing != nil {
			diffFileHeader(status, path, added, removed, trailing)
		}
		a.patchViewBody(patch, h)
	})
}

func diffFileHeader(status, path string, added, removed int, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
		if status != "" {
			ui.Icon(gitMark(status)).Style(s.Width(13), s.Height(13), s.NoShrink(true), gitMarkColor(status))
		}
		if path != "" {
			ui.Text(path).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		} else {
			ui.Spacer()
		}
		if added > 0 {
			ui.Text(fmt.Sprintf("+%d", added)).Style(s.FontSize(10), s.FontWeight(s.Semibold),
				s.TextColor(successColor), s.SingleLine(true), s.NoShrink(true))
		}
		if removed > 0 {
			ui.Text(fmt.Sprintf("−%d", removed)).Style(s.FontSize(10), s.FontWeight(s.Semibold),
				s.TextColor(dangerColor), s.SingleLine(true), s.NoShrink(true))
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (a *App) patchViewBody(patch string, h float32) {
	files, err := editor.ParsePatch(patch)
	if err == nil && strings.Contains(patch, "@@ ") {
		ok := len(files) > 0
		for _, f := range files {
			if len(f.Hunks) == 0 {
				ok = false
			}
		}
		if ok {
			for _, f := range files {
				if len(files) > 1 {
					name := f.NewName
					if name == "" {
						name = f.OldName
					}
					diffFileHeader("", name, 0, 0, nil)
				}
				d := &editor.DiffState{
					Layout: editor.DiffUnified, Indicators: editor.DiffClassic, Wrap: true,
					Font:       editor.Font{Family: "monospace", Size: a.codeFontDIP()},
					LineHeight: 1.42, Theme: gitDiffEditorTheme(a.activeScheme()),
				}
				d.SetPatch(f)
				ui.Box().Style(s.Height(h), s.Width(s.Fill), s.Radius(6), s.Overflow(s.Clip)).Children(func() {
					// DiffView paints nothing unless it owns its own size.
					editor.DiffView(d).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}
			return
		}
	}
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(h), s.Radius(6), s.Overflow(s.Clip)).Children(func() {
		for line := range strings.SplitSeq(strings.TrimRight(patch, "\n"), "\n") {
			ui.Text(line).Selectable().Style(diffFallbackLineStyle(line, a.activeScheme()))
		}
	})
}

func gitDiffEditorTheme(sc themeScheme) *editor.Theme {
	return &editor.Theme{
		Background:   sc.Bg,
		Text:         sc.Text,
		LineNumber:   sc.Muted,
		GutterBorder: sc.Border,
		Added:        sc.Success,
		Deleted:      sc.Danger,
		Modified:     sc.Accent,
	}
}

func diffFallbackLineStyle(line string, sc themeScheme) s.Attr {
	color, background := sc.Text, sc.Bg
	switch {
	case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
		color, background = sc.Success, sc.Success.Alpha(0.1)
	case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
		color, background = sc.Danger, sc.Danger.Alpha(0.1)
	case strings.HasPrefix(line, "@@"):
		color, background = sc.Accent, sc.Accent.Alpha(0.1)
	}
	return s.Of(s.Font("monospace"), s.FontSize(11), s.LineHeight(1.4),
		s.TextColor(color), s.Background(background), s.Padding(2, 8), s.Width(s.Fill), s.Wrap(true))
}

func (a *App) gitBranchBar(tv *ThreadView) {
	g := tv.Git
	ui.Show(g.BranchOpen, func() {
		ui.DynamicOn(g.Branches.Get, func(brs *protocol.GitBranchesResponse) {
			if brs == nil || !brs.IsRepo {
				return
			}
			ui.Column().Style(inspectorCard(), s.Width(s.Fill), s.Gap(4)).Children(func() {
				if len(brs.Local) > 0 {
					ui.Text(T("Local branches")).Style(gitSectionStyle)
					for _, name := range brs.Local {
						branch := name
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(branch).Style(s.Font("monospace"), s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Ellipsis("…"))
							if branch == brs.Branch {
								ui.Text(T("Current")).Style(softBadge(s.Palette.Accent))
							} else {
								ghostPillButton("Switch").Label(Tf("Switch to %s", branch)).
									Disabled(g.Writing.Get).
									OnClick(func() { a.gitCheckoutBranch(tv.Thread.Info.ID, branch, false) })
							}
						})
					}
				}
				if len(brs.Remotes) > 0 {
					ui.Text(T("Remote branches")).Style(gitSectionStyle)
					for _, name := range brs.Remotes[:min(len(brs.Remotes), 8)] {
						branch := name
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(branch).Style(s.Font("monospace"), s.FontSize(11),
								s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.Ellipsis("…"))
							ghostPillButton("Switch").Label(Tf("Switch to %s", branch)).
								Disabled(g.Writing.Get).OnClick(func() { a.gitCheckoutBranch(tv.Thread.Info.ID, branch, false) })
						})
					}
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.TextInput(g.NewBranch).Placeholder(T("New branch name")).Label(T("New branch name")).
						Style(s.Grow(1), s.MinWidth(120))
					primaryButton("Create & switch").Disabled(func() bool {
						return strings.TrimSpace(g.NewBranch.Get()) == "" || g.Writing.Get()
					}).OnClick(func() {
						a.gitCheckoutBranch(tv.Thread.Info.ID, g.NewBranch.Get(), true)
					})
				})
			})
		})
	})
}

func (a *App) gitHistory(tv *ThreadView) {
	g := tv.Git
	ui.Show(func() bool { return g.Log.Get() == nil }, func() {
		ui.Text(T("Loading history…")).Style(muted)
	}, func() {
		ui.Dynamic(func() {
			log := g.Log.Get()
			if log == nil {
				return
			}
			if !log.IsRepo {
				ui.Text(T("Not a git repository")).Style(muted)
				return
			}
			if len(log.Commits) == 0 {
				ui.Text(T("No commits")).Style(muted)
				return
			}
			filtered := filterGitLog(log.Commits, g.LogFilter.Get())
			projected := projectGitGraph(log.Commits)
			graphWidth := gitGraphGutterWidth(projected)
			rows := make(map[string]gitGraphRow, len(projected))
			for _, row := range projected {
				rows[row.Commit.Hash] = row
			}
			ui.Column().Style(s.Gap(6), s.Width(s.Fill), s.MinWidth(0)).Children(func() {
				ui.TextInput(g.LogFilter).
					Placeholder(T("Filter commits…")).
					Label(T("Filter commits by subject, hash, ref, author, or date")).
					Style(s.Width(s.Fill), s.MinWidth(0))
				limit := g.LogLimit.Get()
				if limit < gitLogPageSize {
					limit = gitLogPageSize
				}
				ui.Show(func() bool { return g.LogPageErr.Get() != "" }, func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Text(g.LogPageErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Wrap(true))
						ghostPillButton("Retry").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
							OnClick(func() { a.loadMoreGitHistory(tv) })
					})
				}, nil)
				if len(log.Commits) >= limit && limit < gitLogMaxRows {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true), s.Padding(0, 2)).Children(func() {
						ui.Text(func() string {
							if g.LogPageLoading.Get() {
								return T("Loading more history…")
							}
							return Tf("Showing %d commits", len(filtered))
						}).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.Padding(2, 6), s.Radius(6), s.Background(raisedColor), s.MinWidth(0))
						ui.Spacer()
						ghostPillButton("Load more commits").Style(borderedPillStyle()).
							Disabled(func() bool { return g.LogPageLoading.Get() }).
							OnClick(func() { a.loadMoreGitHistory(tv) })
					})
				}
				if len(filtered) == 0 {
					ui.Text(T("No commits match this filter")).Style(muted)
				} else {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.MinWidth(0)).Children(func() {
						for _, commit := range filtered {
							c := commit
							row := rows[c.Hash]
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start), s.MinWidth(0),
								s.Padding(5, 6), s.Radius(6), s.Hover(s.Background(hoverColor))).Children(func() {
								ui.Text(gitGraphGlyphs(row)).Style(s.Width(graphWidth), s.NoShrink(true),
									s.Font("monospace"), s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
									ui.ButtonBase().Label(Tf("Open commit %s", c.ShortHash)).
										Style(s.Of(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start),
											s.Padding(1, 2), s.Radius(4),
											s.Hover(s.TextColor(s.Palette.Text)))).
										OnClick(func() { a.gitSelectCommit(tv, c.Hash) }).Children(func() {
										ui.Text(c.ShortHash+" "+c.Subject).Style(s.FontSize(12), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
									})
									meta := fmt.Sprintf("%s · %s", c.Author, c.Date.Format("2006-01-02 15:04"))
									if len(c.Refs) > 0 {
										meta = strings.Join(c.Refs, ", ") + " · " + meta
									}
									ui.Text(meta).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
								})
							})
						}
					})
				}
				ui.Show(func() bool { return g.SelectedCommit.Get() != "" }, func() {
					a.gitCommitDetail(tv)
				})
			})
		})
	})
}

type gitLogPageCall struct {
	id    string
	gen   int
	seq   int
	limit int
}

func (a *App) loadMoreGitHistory(tv *ThreadView) {
	if tv == nil {
		return
	}
	g := tv.Git
	log := g.Log.Peek()
	limit := g.LogLimit.Peek()
	if a.backend == nil || a.workCtx == nil || log == nil || !log.IsRepo || g.LogPageLoading.Peek() {
		return
	}
	next := nextGitLogLimit(limit)
	if next <= limit || len(log.Commits) < limit {
		return
	}
	call := gitLogPageCall{id: tv.Thread.Info.ID, gen: a.connGen, seq: a.gitSeq, limit: next}
	b, ctx := a.backend, a.workCtx
	g.LogPageLoading.Set(true)
	g.LogPageErr.Set("")
	a.run(func() {
		res, err := b.GitLog(ctx, call.id, call.limit)
		a.post(func() { a.finishGitLogPage(g, call, ctx, res, err) })
	})
}

func (a *App) finishGitLogPage(g *GitView, call gitLogPageCall, ctx context.Context, res protocol.GitLogResponse, err error) {
	if !a.live(call.gen) || a.activeID.Peek() != call.id || a.gitSeq != call.seq || ctx.Err() != nil {
		return
	}
	g.LogPageLoading.Set(false)
	if err != nil {
		g.LogPageErr.Set(err.Error())
		return
	}
	if previous := g.Log.Peek(); previous != nil {
		res.Commits = reconcileGitLog(previous.Commits, res.Commits)
	}
	g.Log.Set(&res)
	g.LogLimit.Set(call.limit)
}

func (a *App) gitCommitDetail(tv *ThreadView) {
	g := tv.Git
	ui.DynamicOn(g.CommitDetail.Get, func(detail *protocol.GitCommitDetailResponse) {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.BorderWidth(s.Pad(1, 0, 0, 0)),
			s.BorderColor(borderColor), s.Padding(8, 0, 0, 0)).Children(func() {
			if detail == nil {
				ui.Text(T("Loading commit…")).Style(smallMuted)
				return
			}
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(detail.Commit.ShortHash).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold))
				ui.Text(detail.Commit.Subject).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Wrap(true))
				ghostPillButton("Close").OnClick(func() {
					g.SelectedCommit.Set("")
					g.CommitDetail.Set(nil)
				})
			})
			if len(detail.Files) == 0 && detail.Patch == "" {
				ui.Text(T("No file changes in this commit.")).Style(smallMuted)
			}
			for _, file := range detail.Files {
				f := file
				if f.Patch != "" {
					a.patchViewFile("", f.Path, f.Added, f.Removed, f.Patch, 200, nil)
				} else {
					diffFileHeader("", f.Path, f.Added, f.Removed, nil)
				}
			}
			if len(detail.Files) == 0 && detail.Patch != "" {
				a.patchView(detail.Patch, 240)
			}
		})
	})
}
