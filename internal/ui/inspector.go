// Inspector: pane icons/labels, meta line, and the Diff/Brief/PTY
// inspector bodies.
package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// paneIcon is the rail and pane-header icon for an inspector pane.
func paneIcon(p inspectorPane) *ui.SVG {
	switch p {
	case paneFiles:
		return iconFiles
	case paneGit:
		return iconGitCommit
	case paneDiff:
		return iconDiff
	case paneBrief:
		return iconBrief
	case panePTY:
		return iconPty
	}
	return iconDot
}

// paneLabel names an inspector pane for accessibility.
func paneLabel(p inspectorPane) string {
	switch p {
	case paneFiles:
		return "Files"
	case paneGit:
		return "Git"
	case paneDiff:
		return "Diff"
	case paneBrief:
		return "Brief"
	case panePTY:
		return "PTY"
	}
	return "Inspector"
}

// inspectorPane is the right column's surface; the fixed rail lives
// beside it (wideView) so collapsing never hides the rail.
func (a *App) inspectorPane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor)).Children(func() {
		// Viewer header: pane icon + name, refresh and close.
		ui.Row().Style(paneHeaderStyle).Children(func() {
			ui.Dynamic(func() {
				ui.Icon(paneIcon(a.inspector.Get())).Style(s.Width(14), s.Height(14),
					s.TextColor(s.Palette.TextMuted))
			})
			ui.Text(func() string { return paneLabel(a.inspector.Get()) }).
				Style(s.FontWeight(s.Medium), s.SingleLine(true))
			a.inspectorHeaderMeta(a.inspector.Get, false)
			iconButton(iconRefresh, "Reload pane").Tooltip(T("Reload")).
				OnClick(func() { a.loadPane(a.inspector.Peek()) })
			iconButton(iconClose, "Close pane").Tooltip(T("Close")).
				OnClick(func() { a.inspector.Set(paneNone) })
		})
		ui.ScrollView().Label(T("Inspector content")).Style(s.Grow(1), s.Padding(10)).Children(func() {
			// Rebind on session AND pane so a session switch remounts
			// the pane against the new threadView.
			ui.DynamicOn(a.activeID.Get, func(id string) {
				if id == "" {
					return
				}
				ui.DynamicOn(a.inspector.Get, func(p inspectorPane) { a.inspectorView(p) })
			})
		})
	})
}

// inspectorHeaderMeta renders the pane's secondary header control:
// a branch switcher for Git, otherwise the pane metadata text.
func (a *App) inspectorHeaderMeta(pane func() inspectorPane, narrow bool) ui.Element {
	row := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center))
	row.Children(func() {
		ui.Dynamic(func() {
			p := pane()
			if p == paneGit {
				if tv := a.views[a.activeID.Get()]; tv != nil {
					if st := tv.Git.Status.Get(); st != nil && st.IsRepo {
						branch := st.Branch
						if branch == "" {
							branch = T("Branches")
						}
						style := s.Of(ghostPillStyle, s.Grow(1), s.MinWidth(0),
							s.Justify(s.Start), s.Padding(2, 4))
						if narrow {
							style = s.Of(style, s.MinHeight(32))
						}
						ui.ButtonBase().Label(T("Toggle branches")).
							Style(style).Tooltip(T("Toggle branches")).
							OnClick(func() {
								tv.Git.BranchOpen.Set(!tv.Git.BranchOpen.Peek())
							}).Children(func() {
							ui.Icon(iconGitCommit).Style(s.Width(11), s.Height(11),
								s.TextColor(s.Palette.TextMuted))
							ui.Text(branch).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
								s.SingleLine(true), s.Ellipsis("…"))
						})
						return
					}
				}
			}
			ui.Text(func() string { return a.paneMeta(p) }).
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
	return row
}

// paneMeta is the viewer header's secondary text per pane: the
// session's Git branch, the open Files dir, or the PTY id.
func (a *App) paneMeta(p inspectorPane) string {
	a.threadsVer.Get()
	tv := a.views[a.activeID.Peek()]
	if tv == nil {
		return ""
	}
	switch p {
	case paneGit, paneDiff:
		if st := tv.Git.Status.Get(); st != nil && st.Branch != "" {
			return st.Branch
		}
		if d := tv.Diff.Get(); d != nil && d.Branch != "" {
			return d.Branch
		}
		th := a.threads[a.activeID.Peek()]
		if th != nil {
			return th.Info.Branch
		}
	case paneFiles:
		if f := tv.Files.File.Get(); f != nil {
			return f.Path
		}
		if d := tv.Files.Path.Get(); d != "" {
			return "/" + d
		}
		return "/"
	case paneBrief:
		if b := tv.Brief.Get(); b != nil {
			return b.Title
		}
	case panePTY:
		if id := a.activeID.Peek(); id != "" {
			return id
		}
	}
	return ""
}

func (a *App) inspectorView(p inspectorPane) {
	switch p {
	case paneDiff:
		a.diffInspector()
	case paneBrief:
		a.briefInspector()
	case paneGit:
		a.gitInspector()
	case paneFiles:
		a.filesInspector()
	case panePTY:
		a.ptyInspector()
	default:
		ui.Text(T("Choose Diff, Git, Files, Brief or PTY.")).Style(muted)
	}
}

func (a *App) diffInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Show(func() bool { return tv.PaneErr.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
			s.Radius(8), s.Background(dangerSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
			ui.Text(tv.PaneErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").Label(T("Retry diff")).
				OnClick(func() { a.loadPane(paneDiff) })
		})
	})
	ui.Show(func() bool { return tv.Diff.Get() == nil }, func() {
		ui.Text(T("Loading diff…")).Style(muted)
	}, func() {
		ui.Dynamic(func() {
			d := tv.Diff.Get()
			if d == nil {
				return
			}
			ui.Text(T("Workspace diff")).Style(s.FontWeight(s.Semibold))
			ui.Text(T("Combined staged + worktree changes")).Style(smallMuted)
			ui.Text(func() string {
				if d.Branch != "" {
					return d.Branch
				}
				return d.Cwd
			}).Style(smallMuted)
			ui.ScrollView().Style(s.Grow(1), s.Gap(6)).Children(func() {
				for _, f := range d.Files {
					file := f
					open := ui.NewSignal(false)
					ui.Column().Style(cardStyle, s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Icon(gitMark(file.Status)).Style(s.Width(13), s.Height(13),
								gitMarkColor(file.Status))
							ui.Text(file.Path).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0),
								s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(diffCounts(file.Added, file.Removed)).Style(s.FontSize(11),
								s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							ui.ButtonBase().Label(func() string {
								if open.Get() {
									return "Hide"
								}
								return "Show"
							}).Style(ghostPillStyle).OnClick(func() { open.Set(!open.Get()) }).Children(func() {
								ui.Text(func() string {
									if open.Get() {
										return "Hide"
									}
									return "Show"
								}).Style(s.SingleLine(true))
							})
						})
						ui.Show(open, func() {
							a.patchView(file.Patch, 240)
						})
					})
				}
				if len(d.Files) == 0 {
					ui.Text(T("Working tree clean")).Style(muted)
				}
			})
		})
	})
}

func (a *App) ptyInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Show(func() bool { return tv.SnapErr.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
			s.Radius(8), s.Background(dangerSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
			ui.Text(tv.SnapErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").Label(T("Retry snapshot")).
				OnClick(func() { a.loadPane(panePTY) })
		})
	})
	// Dark mono snapshot surface, as the terminal workspace.
	ui.ScrollView().Style(s.Grow(1), s.Padding(6), s.Radius(8),
		s.Background(deepTerminalBg)).Children(func() {
		ui.Text(tv.Snapshot).Selectable().Style(s.Font("monospace"), s.FontSize(11),
			s.TextColor(terminalFg))
	})
	ui.Show(func() bool { return !a.activeReadOnly() }, func() {
		ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX), s.Padding(4, 0, 0, 0)).Children(func() {
			for _, key := range []string{"Enter", "Esc", "y", "n", "1", "2", "Ctrl-C"} {
				k := key
				ghostPillButton(k).Style(s.Of(ghostPillStyle, s.MinHeight(30), s.Padding(4, 10))).
					OnClick(func() { a.sendKeys(k) })
			}
		})
	}, func() {
		ui.Text(T("Read-only snapshot")).Style(smallMuted)
	})
}
