// Directory browser modal: browse host subdirectories through
// /api/v1/fs/dirs and pick a workspace folder or a session cwd.
package ui

import (
	"strings"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	dirModeWorkspace = 0
	dirModeSession   = 1
)

// openDirBrowser shows the picker for mode (workspace folder or session
// cwd). fromNewSession remembers to return to the New session dialog
// after the picker closes when it was opened from Browse…
func (a *App) openDirBrowser(mode int, fromNewSession bool) {
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.dirMode.Set(mode)
	a.dirReturnNew = fromNewSession
	a.dirFilter.Set("")
	a.dirErr.Set("")
	a.dirPath.Set("")
	a.dirParent.Set("")
	a.dirEntries.Set(nil)
	a.dirRoots.Set(nil)
	a.dirReady.Set(false)
	a.dirLoading.Set(true)
	a.dirOpen.Set(true)
	a.dirLoad("")
}

// closeDirBrowser dismisses the modal; the dirOpen watcher performs the
// shared cleanup (also used by Escape and backdrop dismissal).
func (a *App) closeDirBrowser() { a.dirOpen.Set(false) }

// onDirBrowserClosed invalidates in-flight listing replies, clears the
// previous directory entirely so no stale path can be selected, and
// reopens the New session dialog when Browse… started the picker.
func (a *App) onDirBrowserClosed() {
	a.dirSeq++
	a.dirPath.Set("")
	a.dirParent.Set("")
	a.dirErr.Set("")
	a.dirFilter.Set("")
	a.dirEntries.Set(nil)
	a.dirRoots.Set(nil)
	a.dirLoading.Set(false)
	a.dirReady.Set(false)
	if a.dirReturnNew {
		a.dirReturnNew = false
		a.newSessDlg.Set(true)
	}
}

// dirNavigate moves to a directory and clears the previous level's
// filter so entering a child folder never shows a misleading empty list.
func (a *App) dirNavigate(path string) {
	a.dirFilter.Set("")
	a.dirLoad(path)
}

// dirLoad fetches one host directory listing; stale replies are dropped
// by sequence number and every path is supplied by the daemon. While a
// listing is in flight (or after failure) Select Folder is disabled.
func (a *App) dirLoad(path string) {
	b := a.backend
	if b == nil {
		a.dirErr.Set("Connect to a daemon to browse folders")
		a.dirReady.Set(false)
		a.dirLoading.Set(false)
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.dirSeq++
	seq := a.dirSeq
	a.dirReady.Set(false)
	a.dirLoading.Set(true)
	a.dirErr.Set("")
	a.dirPath.Set("")
	a.dirParent.Set("")
	a.dirEntries.Set(nil)
	a.dirTarget = path
	var res protocol.FSDirsResponse
	var err error
	done := make(chan struct{})
	a.dirLastDone = done
	a.guardedDone(gen, done, func() {
		res, err = b.FSDirs(ctx, path)
	}, func() bool { return seq == a.dirSeq && a.dirOpen.Peek() }, func() {
		a.dirLoading.Set(false)
		if err != nil || res.Path == "" {
			msg := "Could not read this folder"
			if err != nil {
				msg += ": " + err.Error()
			}
			a.dirErr.Set(msg)
			a.dirReady.Set(false)
			return
		}
		a.dirErr.Set("")
		a.dirPath.Set(res.Path)
		a.dirParent.Set(res.Parent)
		a.dirEntries.Set(append([]protocol.DirEntry(nil), res.Entries...))
		a.dirRoots.Set(append([]protocol.DirRoot(nil), res.Roots...))
		a.dirReady.Set(true)
	})
}

// dirSelect commits the current path to the workspace list or the new
// session form, depending on how the picker was opened. Only a
// successfully loaded, current listing is ever accepted.
func (a *App) dirSelect() {
	if a.dirLoading.Peek() || !a.dirReady.Peek() {
		return
	}
	path := a.dirPath.Peek()
	if path == "" {
		return
	}
	mode := a.dirMode.Peek()
	if mode == dirModeSession {
		a.cwdIn.Set(path)
		a.dirOpen.Set(false)
		return
	}
	name := hostPathBase(path)
	if name == "" {
		name = path
	}
	ws := config.WorkspaceConfig{Host: a.currentHostKey(), Path: path, Name: name}
	if s := a.cfg(); s != nil {
		a.cfgSave(func(st *config.Store) error { return st.AddWorkspace(ws) })
	} else {
		found := false
		for i := range a.memWorkspaces {
			if a.memWorkspaces[i].Path == path && a.memWorkspaces[i].Host == ws.Host {
				a.memWorkspaces[i].Name = name
				a.memWorkspaces[i].Collapsed = false
				found = true
			}
		}
		if !found {
			a.memWorkspaces = append(a.memWorkspaces, ws)
		}
	}
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
	a.dirReturnNew = false
	a.dirOpen.Set(false)
}

// dialogWidth clamps a modal to the current window with a small gutter.
func dialogWidth(max float32) float32 {
	w := ui.Current().Size().Get().Width
	if w > 0 && w-24 < max {
		return w - 24
	}
	return max
}

// dialogListHeight clamps the directory list so the modal stays usable
// on a 390×844 phone without clipping its actions.
func dialogListHeight() float32 {
	h := ui.Current().Size().Get().Height
	if h > 0 && h-430 < 280 {
		hh := h - 430
		if hh < 120 {
			hh = 120
		}
		return hh
	}
	return 280
}

func (a *App) directoryBrowserDialog() {
	ui.Dialog(a.dirOpen, func(panel ui.Element) {
		panel.Label("Directory Browser").Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), s.Width(dialogWidth(560)),
				s.Shadow(shadowFloating))
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(iconFolder).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
			ui.Text(func() string {
				if a.dirMode.Get() == dirModeSession {
					return "Choose working directory"
				}
				return "Choose workspace folder"
			}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			iconButton(iconClose, "Close directory browser").Tooltip("Close").
				OnClick(a.closeDirBrowser)
		})
		// Breadcrumb / current path bar with Up.
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ghostPillButton("Up").Label("Up one folder").Disabled(func() bool {
				return a.dirParent.Get() == "" || a.dirLoading.Get()
			}).OnClick(func() {
				if p := a.dirParent.Peek(); p != "" {
					a.dirNavigate(p)
				}
			})
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
					ui.DynamicOn(a.dirPath.Get, func(string) {
						names, paths := hostPathBreadcrumbs(a.dirPath.Get())
						if len(names) == 0 {
							if a.dirLoading.Get() {
								ui.Text("Loading…").Style(smallMuted)
							} else {
								ui.Text("Home").Style(smallMuted)
							}
							return
						}
						for i := range names {
							name, p := names[i], paths[i]
							ghostPillButton(name).Label("Folder " + name).OnClick(func() { a.dirNavigate(p) })
							if i < len(names)-1 {
								sep := hostPathSeparator(a.dirPath.Get())
								ui.Text(sep).Style(smallMuted)
							}
						}
					})
				})
			})
		})
		// Quick roots (Home, Windows drives).
		ui.Show(func() bool { return len(a.dirRoots.Get()) > 0 }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("Quick").Style(smallMuted)
				ui.For(a.dirRoots, func(r protocol.DirRoot) string { return r.Path },
					func(r protocol.DirRoot) {
						root := r
						ghostPillButton(root.Name).Label("Quick location " + root.Name).
							OnClick(func() { a.dirNavigate(root.Path) })
					})
			})
		})
		// Filter box.
		ui.TextInput(a.dirFilter).Placeholder("Filter folders…").Label("Filter folders")
		ui.Show(func() bool { return a.dirErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(a.dirErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
				ghostPillButton("Retry").Disabled(func() bool { return a.dirLoading.Get() }).
					OnClick(func() { a.dirLoad(a.dirTarget) })
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Radius(6),
			s.Dynamic(func() s.Attr { return s.Of(s.Height(dialogListHeight())) }),
			s.BorderWidth(1), s.BorderColor(borderColor), s.Background(raisedColor)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4)).Children(func() {
				ui.DynamicOn(a.dirFilter.Get, func(string) {
					q := strings.ToLower(a.dirFilter.Peek())
					ui.Show(func() bool {
						for _, ent := range a.dirEntries.Get() {
							if q == "" || strings.Contains(strings.ToLower(ent.Name), q) {
								return true
							}
						}
						return false
					}, func() {
						ui.For(a.dirEntries, func(ent protocol.DirEntry) string { return ent.Path },
							func(ent protocol.DirEntry) {
								if q != "" && !strings.Contains(strings.ToLower(ent.Name), q) {
									return
								}
								entry := ent
								ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Height(30),
									s.Padding(0, 8), s.Radius(5),
									s.Hover(s.Background(hoverColor))).
									Label("Directory: " + entry.Name).
									OnClick(func() { a.dirNavigate(entry.Path) }).Children(func() {
									if entry.IsGit {
										ui.Icon(iconGitCommit).Style(s.Width(14), s.Height(14),
											s.TextColor(s.Palette.Accent))
									} else {
										ui.Icon(iconFolder).Style(s.Width(14), s.Height(14),
											s.TextColor(s.Palette.TextMuted))
									}
									ui.Text(entry.Name).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0),
										s.SingleLine(true), s.Ellipsis("…"))
									if entry.IsGit {
										ui.Text("git").Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted),
											s.Padding(1, 5), s.Radius(4), s.BorderWidth(1),
											s.BorderColor(borderColor))
									}
								})
							})
					}, func() {
						if a.dirLoading.Get() {
							ui.Text("Loading folders…").Style(smallMuted)
						} else {
							ui.Text("No subdirectories here.").Style(smallMuted)
						}
					})
				})
			})
		})
		ui.Text(func() string { return a.dirPath.Get() }).Style(smallMuted,
			s.SingleLine(true), s.Ellipsis("…"))
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").OnClick(a.closeDirBrowser)
			ui.PrimaryButton("Select Folder").Disabled(func() bool {
				return a.dirLoading.Get() || !a.dirReady.Get()
			}).OnClick(a.dirSelect)
		})
	})
}
