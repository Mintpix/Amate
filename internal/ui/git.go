package ui

import (
	"context"
	"fmt"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// GitView is the per-session Git inspector's reactive state.
type GitView struct {
	Status         *ui.Signal[*protocol.GitStatus]
	Log            *ui.Signal[*protocol.GitLogResponse]
	Err            *ui.Signal[string]
	Tab            *ui.Signal[int]
	SelectedPath   *ui.Signal[string]
	SelectedStaged *ui.Signal[bool]
	Patch          *ui.Signal[*protocol.WorkspaceDiff]
	CommitMsg      *ui.Signal[string]
	ConfirmDiscard *ui.Signal[string]
	Busy           *ui.Signal[bool]
	Writing        *ui.Signal[bool]
}

func newGitView() *GitView {
	return &GitView{
		Status:         ui.NewSignal[*protocol.GitStatus](nil),
		Log:            ui.NewSignal[*protocol.GitLogResponse](nil),
		Err:            ui.NewSignal(""),
		Tab:            ui.NewSignal(0),
		SelectedPath:   ui.NewSignal(""),
		SelectedStaged: ui.NewSignal(false),
		Patch:          ui.NewSignal[*protocol.WorkspaceDiff](nil),
		CommitMsg:      ui.NewSignal(""),
		ConfirmDiscard: ui.NewSignal(""),
		Busy:           ui.NewSignal(false),
		Writing:        ui.NewSignal(false),
	}
}

func (a *App) loadGitPane(gen int, id string, tv *ThreadView, pseq int, ctx context.Context, done chan struct{}) {
	b := a.backend
	if b == nil {
		close(done)
		return
	}
	a.run(func() {
		st, serr := b.GitStatus(ctx, id)
		log, lerr := b.GitLog(ctx, id, 30)
		err := serr
		if err == nil {
			err = lerr
		}
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != id || a.gitSeq != pseq {
				return
			}
			tv.Git.Busy.Set(false)
			if err != nil && ctx.Err() == nil {
				tv.Git.Err.Set(err.Error())
				return
			}
			tv.Git.Err.Set("")
			tv.Git.Status.Set(&st)
			tv.Git.Log.Set(&log)
		})
		close(done)
	})
}

func discardKey(staged bool, path string) string {
	if staged {
		return "staged\x00" + path
	}
	return "worktree\x00" + path
}

func (a *App) gitRefresh(sid string) {
	if a.activeID.Peek() != sid {
		return
	}
	tv := a.threadView(sid)
	if tv.Git.Busy.Peek() || tv.Git.Writing.Peek() {
		return
	}
	tv.Git.Busy.Set(true)
	tv.Git.Err.Set("")
	tv.Git.Patch.Set(nil)
	tv.Git.ConfirmDiscard.Set("")
	a.gitDiffSeq++
	a.loadPane(paneGit)
}

func (a *App) gitSelect(sid string, staged bool, path string) {
	tv := a.threadView(sid)
	tv.Git.SelectedPath.Set(path)
	tv.Git.SelectedStaged.Set(staged)
	tv.Git.Patch.Set(nil)
	tv.Git.ConfirmDiscard.Set("")
	a.loadGitDiff(sid, staged, path)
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
	a.run(func() {
		d, err := b.DiffScoped(ctx, sid, staged, path)
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != sid || a.gitDiffSeq != seq {
				return
			}
			if err != nil && ctx.Err() == nil {
				tv.Git.Err.Set(err.Error())
				return
			}
			tv.Git.Patch.Set(&d)
		})
	})
}

func (a *App) gitStage(sid string, paths []string, all bool) {
	a.gitMutation(sid, func(ctx context.Context, b Backend) error {
		return b.GitStage(ctx, sid, protocol.GitPathsRequest{Paths: paths, All: all})
	})
}

func (a *App) gitUnstage(sid string, paths []string, all bool) {
	a.gitMutation(sid, func(ctx context.Context, b Backend) error {
		return b.GitUnstage(ctx, sid, protocol.GitPathsRequest{Paths: paths, All: all})
	})
}

func (a *App) gitDiscard(sid, path string) {
	a.gitMutation(sid, func(ctx context.Context, b Backend) error {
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
	a.gitMutation(sid, func(ctx context.Context, b Backend) error {
		_, err := b.GitCommit(ctx, sid, msg)
		return err
	}, func() {
		if tv.Git.CommitMsg.Peek() == draft {
			tv.Git.CommitMsg.Set("")
		}
	})
}

func (a *App) gitMutation(sid string, fn func(context.Context, Backend) error, after ...func()) {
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
	tv.Git.ConfirmDiscard.Set("")
	tv.Git.Patch.Set(nil)
	a.gitDiffSeq++
	a.run(func() {
		err := fn(ctx, b)
		a.post(func() {
			if !a.live(gen) || a.views[sid] != tv {
				return
			}
			tv.Git.Writing.Set(false)
			if err != nil {
				tv.Git.Err.Set(err.Error())
				return
			}
			for _, f := range after {
				f()
			}
			if a.activeID.Peek() == sid {
				a.loadPane(paneGit)
			}
		})
	})
}

func (a *App) gitInspector() {
	tv := a.threadView(a.activeID.Peek())
	g := tv.Git
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			if st := g.Status.Get(); st != nil && st.Branch != "" {
				return st.Branch
			}
			return "Git"
		}).Style(s.FontWeight(s.Bold), s.Grow(1))
		ui.Text(func() string {
			st := g.Status.Get()
			if st == nil {
				return ""
			}
			out := ""
			if st.Ahead > 0 {
				out += fmt.Sprintf("↑%d ", st.Ahead)
			}
			if st.Behind > 0 {
				out += fmt.Sprintf("↓%d", st.Behind)
			}
			return strings.TrimSpace(out)
		}).Style(smallMuted)
		ui.Button("Refresh").OnClick(func() { a.gitRefresh(a.activeID.Peek()) })
	})
	ui.Show(func() bool { return g.Err.Get() != "" }, func() {
		ui.Text(g.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	ui.Show(func() bool { return g.Busy.Get() || g.Writing.Get() }, func() {
		ui.Text("Working…").Style(smallMuted)
	})
	ui.Show(func() bool { return g.Status.Get() == nil }, func() {
		ui.Text("Loading Git status…").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			st := g.Status.Get()
			if st == nil {
				return
			}
			if !st.IsRepo {
				ui.Text("Not a git repository: " + st.Cwd).Style(muted)
				return
			}
			ui.Segmented(g.Tab, "Changes", "History").Label("Git view")
			ui.Show(func() bool { return g.Tab.Get() == 1 }, func() {
				a.gitHistory(tv)
			}, func() {
				a.gitChanges(tv, st)
			})
		})
	})
}

func (a *App) gitChanges(tv *ThreadView, st *protocol.GitStatus) {
	g := tv.Git
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.TextInput(g.CommitMsg).Placeholder("Commit message").Label("Commit message").Style(s.Grow(1))
			ui.PrimaryButton("Commit").Disabled(func() bool {
				return strings.TrimSpace(g.CommitMsg.Get()) == "" || len(st.Staged) == 0 || g.Busy.Get() || g.Writing.Get()
			}).OnClick(func() { a.gitCommit(tv.Thread.Info.ID) })
		})
		if len(st.Staged) > 0 {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Textf("Staged (%d)", len(st.Staged)).Style(s.FontWeight(s.Bold))
				ui.Spacer()
				ui.Button("Unstage All").OnClick(func() { a.gitUnstage(tv.Thread.Info.ID, nil, true) })
			})
			for _, f := range st.Staged {
				a.gitFileRow(tv, f, true)
			}
		}
		if len(st.Unstaged) > 0 {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Textf("Changes (%d)", len(st.Unstaged)).Style(s.FontWeight(s.Bold))
				ui.Spacer()
				ui.Button("Stage All").OnClick(func() { a.gitStage(tv.Thread.Info.ID, nil, true) })
			})
			for _, f := range st.Unstaged {
				a.gitFileRow(tv, f, false)
			}
		}
		if len(st.Untracked) > 0 {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Textf("Untracked (%d)", len(st.Untracked)).Style(s.FontWeight(s.Bold))
				ui.Spacer()
				ui.Button("Stage All").OnClick(func() { a.gitStage(tv.Thread.Info.ID, nil, true) })
			})
			for _, f := range st.Untracked {
				a.gitFileRow(tv, f, false)
			}
		}
		if len(st.Conflicted) > 0 {
			ui.Textf("Conflicted (%d)", len(st.Conflicted)).Style(s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger))
			for _, f := range st.Conflicted {
				ui.Text(fmt.Sprintf("%s %s", f.Status, f.Path)).Style(s.FontSize(12))
			}
		}
		if len(st.Staged)+len(st.Unstaged)+len(st.Untracked)+len(st.Conflicted) == 0 {
			ui.Text("Working tree clean").Style(muted)
		}
		ui.Show(func() bool { return g.Patch.Get() != nil }, func() {
			ui.Dynamic(func() {
				p := g.Patch.Get()
				if p == nil {
					return
				}
				ui.Text("Patch").Style(s.FontWeight(s.Bold))
				ui.ScrollView().Style(s.Height(200)).Children(func() {
					for _, f := range p.Files {
						ui.Text(f.Path).Style(smallMuted)
						ui.Text(f.Patch).Selectable().Style(s.Font("monospace"), s.FontSize(11))
					}
					if len(p.Files) == 0 {
						ui.Text("No patch for this file").Style(smallMuted)
					}
				})
			})
		})
	})
}

func (a *App) gitFileRow(tv *ThreadView, f protocol.GitFileEntry, staged bool) {
	g := tv.Git
	ui.Column().Style(s.Padding(4), s.Radius(4), s.Gap(2), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Text(fmt.Sprintf("%s %s +%d/-%d", f.Status, f.Path, f.Added, f.Removed)).
				Style(s.FontSize(12), s.Grow(1))
			if g.SelectedPath.Get() == f.Path && g.SelectedStaged.Get() == staged {
				ui.Text("selected").Style(s.FontSize(10), muted)
			}
			// Short visible text; the accessible label names the file so
			// rows stay unique for users and tests without crowding the
			// narrow pane.
			ui.Button("Patch").Label(fmt.Sprintf("Patch %s %s", f.Path, patchSide(staged))).
				OnClick(func() { a.gitSelect(tv.Thread.Info.ID, staged, f.Path) })
		})
		ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
			if staged {
				ui.Button("− Unstage").OnClick(func() {
					a.gitUnstage(tv.Thread.Info.ID, []string{f.Path}, false)
				})
			} else {
				ui.Button("+ Stage").OnClick(func() {
					a.gitStage(tv.Thread.Info.ID, []string{f.Path}, false)
				})
				key := discardKey(staged, f.Path)
				ui.Show(func() bool { return g.ConfirmDiscard.Get() == key }, func() {
					ui.Button("Confirm Discard").OnClick(func() { a.gitDiscard(tv.Thread.Info.ID, f.Path) })
					ui.Button("Cancel").OnClick(func() { g.ConfirmDiscard.Set("") })
				}, func() {
					ui.Button("Discard").OnClick(func() { g.ConfirmDiscard.Set(key) })
				})
			}
		})
	})
}

func patchSide(staged bool) string {
	if staged {
		return "staged"
	}
	return "worktree"
}

func (a *App) gitHistory(tv *ThreadView) {
	g := tv.Git
	ui.Show(func() bool { return g.Log.Get() == nil }, func() {
		ui.Text("Loading history…").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			log := g.Log.Get()
			if log == nil {
				return
			}
			if !log.IsRepo {
				ui.Text("Not a git repository").Style(muted)
				return
			}
			if len(log.Commits) == 0 {
				ui.Text("No commits").Style(muted)
				return
			}
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				for _, commit := range log.Commits {
					ui.Textf("%s %s", commit.ShortHash, commit.Subject).Style(s.FontSize(13))
					meta := fmt.Sprintf("%s · %s", commit.Author, commit.Date.Format("2006-01-02 15:04"))
					if len(commit.Refs) > 0 {
						meta = strings.Join(commit.Refs, ", ") + " · " + meta
					}
					ui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	})
}
