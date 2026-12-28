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
	Err            *ui.Signal[string]
	Tab            *ui.Signal[int]
	SelectedPath   *ui.Signal[string]
	SelectedStaged *ui.Signal[bool]
	Patch          *ui.Signal[*protocol.WorkspaceDiff]
	CommitMsg      *ui.Signal[string]
	ConfirmDiscard *ui.Signal[string]
	Busy           *ui.Signal[bool]
	Writing        *ui.Signal[bool]
	Notice         *ui.Signal[string]

	noticeCancel func()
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
		Notice:         ui.NewSignal(""),
	}
}

func (a *App) loadGitPane(gen int, id string, tv *ThreadView, pseq int, ctx context.Context, done chan struct{}) {
	b := a.backend
	if b == nil {
		close(done)
		return
	}
	var (
		st  protocol.GitStatus
		log protocol.GitLogResponse
		err error
	)
	a.guardedDone(gen, done, func() {
		var lerr error
		st, err = b.GitStatus(ctx, id)
		log, lerr = b.GitLog(ctx, id, 30)
		if err == nil {
			err = lerr
		}
	}, func() bool {
		return a.activeID.Peek() == id && a.gitSeq == pseq
	}, func() {
		tv.Git.Busy.Set(false)
		if err != nil && ctx.Err() == nil {
			tv.Git.Err.Set(err.Error())
			return
		}
		tv.Git.Err.Set("")
		tv.Git.Status.Set(&st)
		tv.Git.Log.Set(&log)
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
	var d protocol.WorkspaceDiff
	var derr error
	a.guarded(gen, func() {
		d, derr = b.DiffScoped(ctx, sid, staged, path)
	}, func() bool {
		return a.activeID.Peek() == sid && a.gitDiffSeq == seq
	}, func() {
		if derr != nil && ctx.Err() == nil {
			tv.Git.Err.Set(derr.Error())
			return
		}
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
	// ahead/behind next to the segmented control; reload lives in the
	// shared viewer header, so no duplicate refresh button here.
	ui.Show(func() bool {
		st := g.Status.Get()
		return st != nil && st.IsRepo && (st.Ahead > 0 || st.Behind > 0)
	}, func() {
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
	})
	ui.Show(func() bool { return g.Err.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(g.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").OnClick(func() { a.loadPane(paneGit) })
		})
	})
	ui.Show(func() bool { return g.Notice.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor)).Children(func() {
			ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(successColor))
			ui.Text(g.Notice).Style(s.FontSize(12), s.TextColor(successColor),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			iconButton(iconClose, "Dismiss git notice").Tooltip("Dismiss").
				OnClick(func() { g.Notice.Set("") })
		})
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
			// Vertical rhythm: segmented switch, commit row and the file
			// list keep an 8px gap between them.
			ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				segmentControl(g.Tab, []string{"Changes", "History"}, nil, "Git view", true)
				ui.Show(func() bool { return g.Tab.Get() == 1 }, func() {
					a.gitHistory(tv)
				}, func() {
					a.gitChanges(tv, st)
				})
			})
		})
	})
}

func (a *App) gitChanges(tv *ThreadView, st *protocol.GitStatus) {
	g := tv.Git
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 0, 8, 0)).Children(func() {
			ui.TextInput(g.CommitMsg).Placeholder("Commit message").Label("Commit message").Style(s.Grow(1))
			ui.PrimaryButton("Commit").Disabled(func() bool {
				return strings.TrimSpace(g.CommitMsg.Get()) == "" || len(st.Staged) == 0 || g.Busy.Get() || g.Writing.Get()
			}).OnClick(func() { a.gitCommit(tv.Thread.Info.ID) })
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
				iconButton(iconSquareMinus, "Unstage all").Tooltip("Unstage all").
					OnClick(func() { a.gitUnstage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Staged {
				a.gitFileRow(tv, f, true, false)
			}
		}
		if len(st.Unstaged) > 0 {
			paths := entryPaths(st.Unstaged)
			a.gitSection("Changes", len(st.Unstaged), s.TextColor(s.Palette.TextMuted), func() {
				iconButton(iconSquarePlus, "Stage all unstaged").Tooltip("Stage all").
					OnClick(func() { a.gitStage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Unstaged {
				a.gitFileRow(tv, f, false, false)
			}
		}
		if len(st.Untracked) > 0 {
			paths := entryPaths(st.Untracked)
			a.gitSection("Untracked", len(st.Untracked), s.TextColor(s.Palette.TextMuted), func() {
				iconButton(iconSquarePlus, "Stage all untracked").Tooltip("Stage all").
					OnClick(func() { a.gitStage(tv.Thread.Info.ID, paths, false) })
			})
			for _, f := range st.Untracked {
				a.gitFileRow(tv, f, false, false)
			}
		}
		if len(st.Staged)+len(st.Unstaged)+len(st.Untracked)+len(st.Conflicted) == 0 {
			ui.Text("Working tree clean").Style(muted)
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
						ui.Text("Patch").Style(s.FontWeight(s.Semibold), s.Grow(1))
						iconButton(iconClose, "Dismiss patch").Tooltip("Dismiss patch").
							OnClick(func() {
								g.Patch.Set(nil)
								g.SelectedPath.Set("")
								g.SelectedStaged.Set(false)
							})
					})
					for _, f := range p.Files {
						file := f
						ui.Text(file.Path).Style(smallMuted)
						a.patchView(file.Patch, 220)
					}
					if len(p.Files) == 0 {
						ui.Text("No patch for this file").Style(smallMuted)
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
		ui.Text(name).Style(gitSectionStyle, color)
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
		ui.ButtonBase().Label("Open patch " + f.Path).Style(s.Of(s.Grow(1), s.MinWidth(0),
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
		iconButton(iconDiff, fmt.Sprintf("Patch %s %s", f.Path, patchSide(staged))).
			Tooltip("Patch").OnClick(func() { a.gitSelect(tv.Thread.Info.ID, staged, f.Path) })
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
				iconButton(iconSquareMinus, fmt.Sprintf("Unstage %s", f.Path)).Tooltip("Unstage").
					OnClick(func() { a.gitUnstage(tv.Thread.Info.ID, []string{f.Path}, false) })
				return
			}
			iconButton(iconSquarePlus, fmt.Sprintf("Stage %s", f.Path)).Tooltip("Stage").
				OnClick(func() { a.gitStage(tv.Thread.Info.ID, []string{f.Path}, false) })
			ui.Show(func() bool { return g.ConfirmDiscard.Get() == key }, func() {
				ghostPillButton("Yes").Label(fmt.Sprintf("Confirm discard %s", f.Path)).
					OnClick(func() { a.gitDiscard(tv.Thread.Info.ID, f.Path) })
				ghostPillButton("No").Label(fmt.Sprintf("Cancel discard %s", f.Path)).
					OnClick(func() { g.ConfirmDiscard.Set("") })
			}, func() {
				iconButton(iconClose, fmt.Sprintf("Discard %s", f.Path)).Tooltip("Discard").
					OnClick(func() { g.ConfirmDiscard.Set(key) })
			})
		})
	})
}

// gitSectionStyle is the shared look of the Staged/Changes/Untracked
// and Conflicted headings: xs semibold at 70% opacity.
var gitSectionStyle = s.Of(s.FontSize(11), s.FontWeight(s.Semibold),
	s.TextColor(s.Palette.TextMuted), s.Opacity(0.7))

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

// diffCounts renders "+N −N", omitting a zero side.
func diffCounts(added, removed int) string {
	parts := make([]string, 0, 2)
	if added > 0 {
		parts = append(parts, fmt.Sprintf("+%d", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("−%d", removed))
	}
	return strings.Join(parts, " ")
}

// patchView renders a unified diff: editor.DiffView per parsed file
// when the patch contains hunks, else a readable mono fallback.
func (a *App) patchView(patch string, h float32) {
	files, err := editor.ParsePatch(patch)
	// Only a patch that actually contains unified-diff hunks may
	// mount DiffView; binary notices and header-only text fall back.
	if err == nil && strings.Contains(patch, "@@ ") {
		ok := len(files) > 0
		for _, f := range files {
			if len(f.Hunks) == 0 {
				ok = false
			}
		}
		if ok {
			for i, f := range files {
				if len(files) > 1 {
					name := f.NewName
					if name == "" {
						name = f.OldName
					}
					ui.Text(name).Style(smallMuted)
				}
				d := &editor.DiffState{Layout: editor.DiffUnified}
				d.SetPatch(files[i])
				ui.Box().Style(s.Height(h), s.Width(s.Fill)).Children(func() {
					// DiffView paints nothing unless it owns its own size.
					editor.DiffView(d).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}
			return
		}
	}
	// Fallback: the raw patch on the dark output surface, lines
	// tinted by +/- as a plain readable diff.
	ui.ScrollView().Style(s.Height(h)).Children(func() {
		for line := range strings.SplitSeq(strings.TrimRight(patch, "\n"), "\n") {
			l := line
			color := terminalFg
			if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
				color = s.Hex("#56d364")
			} else if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
				color = s.Hex("#ffa198")
			} else if strings.HasPrefix(l, "@@") {
				color = s.Hex("#79c0ff")
			}
			ui.Text(l).Selectable().Style(s.Font("monospace"), s.FontSize(11),
				s.TextColor(color), s.Background(deepTerminalBg), s.Width(s.Fill))
		}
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
