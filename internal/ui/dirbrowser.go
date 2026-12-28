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
	dirModeWorkspace     = 0
	dirModeSession       = 1
	dirModeCustomCwd     = 2
	dirModeWsCloneParent = 3
	dirModeWsMkdirParent = 4
)

// openDirBrowser shows the picker for mode (workspace folder or session
// cwd). fromNewSession remembers to return to the New session dialog
// after the picker closes when it was opened from Browse…
func (a *App) openDirBrowser(mode int, fromNewSession bool) {
	a.invalidateNotificationLookup()
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.dirMode.Set(mode)
	a.dirReturnNew = fromNewSession
	start := ""
	switch mode {
	case dirModeSession:
		start = strings.TrimSpace(a.cwdIn.Peek())
	case dirModeCustomCwd:
		start = strings.TrimSpace(a.customCwdIn.Peek())
	case dirModeWsCloneParent, dirModeWsMkdirParent:
		start = strings.TrimSpace(a.dirStartOverride)
		a.dirStartOverride = ""
	}
	a.dirDirty = false
	a.dirEntry.Set(start)
	a.dirFilter.Set("")
	a.dirErr.Set("")
	a.dirPath.Set("")
	a.dirParent.Set("")
	a.dirEntries.Set(nil)
	a.dirRoots.Set(nil)
	a.dirReady.Set(false)
	a.dirLoading.Set(true)
	a.dirOpen.Set(true)
	a.dirLoad(start)
}

// closeDirBrowser dismisses the modal; the dirOpen watcher performs the
// shared cleanup (also used by Escape and backdrop dismissal).
func (a *App) closeDirBrowser() { a.dirOpen.Set(false) }

// onDirBrowserClosed invalidates in-flight listing replies, clears the
// previous directory entirely so no stale path can be selected, and
// reopens the New session dialog when Browse… started the picker.
func (a *App) onDirBrowserClosed() {
	a.dirSeq++
	a.dirDirty = false
	a.dirPath.Set("")
	a.dirEntry.Set("")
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
	if a.dirReturnWS {
		a.dirReturnWS = false
		a.wsDialogOpen.Set(true)
	}
}

// dirNavigate moves to a directory and clears the previous level's
// filter so entering a child folder never shows a misleading empty list.
func (a *App) dirNavigate(path string) {
	a.dirFilter.Set("")
	a.dirDirty = false
	a.dirEntry.Set(path)
	a.dirLoad(path)
}

// dirSubmitPath navigates to the path typed or pasted in the path field.
func (a *App) dirSubmitPath() {
	if a.dirLoading.Peek() {
		return
	}
	a.dirEntry.Set(strings.TrimSpace(a.dirEntry.Peek()))
	a.dirNavigate(a.dirEntry.Peek())
}

// dirGoHome returns to the host's default directory from any failed path.
func (a *App) dirGoHome() {
	a.dirEntry.Set("")
	a.dirNavigate("")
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
		if !a.dirDirty {
			a.dirEntry.Set(res.Path)
		}
		a.dirParent.Set(res.Parent)
		a.dirEntries.Set(append([]protocol.DirEntry(nil), res.Entries...))
		a.dirRoots.Set(append([]protocol.DirRoot(nil), res.Roots...))
		a.dirReady.Set(true)
	})
}

// dirSelectionReady reports whether the loaded directory is selectable:
// the listing must be ready and the path field must still name that exact
// directory, so typing another path without pressing Go cannot commit the
// previously loaded folder.
func dirSelectionReady(entry, loaded string, loading, ready bool) bool {
	return !loading && ready && loaded != "" && strings.TrimSpace(entry) == loaded
}

// dirSelect commits the current path to the workspace list or the new
// session form, depending on how the picker was opened. Only a
// successfully loaded, current listing whose path matches the field is
// ever accepted.
func (a *App) dirSelect() {
	if !dirSelectionReady(a.dirEntry.Peek(), a.dirPath.Peek(),
		a.dirLoading.Peek(), a.dirReady.Peek()) {
		return
	}
	path := a.dirPath.Peek()
	mode := a.dirMode.Peek()
	if mode == dirModeSession {
		a.cwdIn.Set(path)
		a.dirOpen.Set(false)
		return
	}
	if mode == dirModeCustomCwd {
		a.customCwdIn.Set(path)
		a.dirOpen.Set(false)
		return
	}
	if mode == dirModeWsCloneParent {
		a.wsCloneParent.Set(path)
		a.dirReturnWS = false
		a.dirOpen.Set(false)
		a.wsDialogOpen.Set(true)
		return
	}
	if mode == dirModeWsMkdirParent {
		a.wsMkdirParent.Set(path)
		a.dirReturnWS = false
		a.dirOpen.Set(false)
		a.wsDialogOpen.Set(true)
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

func directoryBrowserTitle(mode int) string {
	switch mode {
	case dirModeSession:
		return "Choose working directory"
	case dirModeCustomCwd:
		return "Choose default working directory"
	case dirModeWsCloneParent:
		return "Choose clone parent folder"
	case dirModeWsMkdirParent:
		return "Choose new folder parent"
	default:
		return "Choose workspace folder"
	}
}

// dialogWidth clamps a modal to the current window with a 12-DIP window
// gutter on each side. Context.Size is in content DIPs, so the gutter is
// converted by the active zoom first.
func dialogWidth(max float32) float32 {
	c := ui.Current()
	w := c.Size().Get().Width
	if w <= 0 {
		return max
	}
	zoom := c.Zoom()
	if zoom <= 0 {
		zoom = 1
	}
	avail := w - 24/zoom
	if avail < 0 {
		avail = 0
	}
	if avail < max {
		return avail
	}
	return max
}

// dialogWidthAttrs pins the panel width and overrides the theme-scaled
// base MinWidth so dense/zoomed dialogs keep their real window gutters.
func dialogWidthAttrs(max float32) s.Attr {
	w := dialogWidth(max)
	return s.Of(s.Width(w), s.MinWidth(w), s.MaxWidth(w))
}

// dialogListHeight clamps the directory list so the modal stays usable
// on a 390×844 phone; the picker body scrolls when it is taller.
func dialogListHeight() float32 {
	h := ui.Current().Size().Get().Height
	if h > 0 && h-480 < 280 {
		hh := h - 480
		if hh < 120 {
			hh = 120
		}
		return hh
	}
	return 280
}

func directoryPathRow(a *App) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		in := ui.TextInput(a.dirEntry).Placeholder(T("Type or paste a folder path…")).
			OnChange(func() { a.dirDirty = true }).
			OnSubmit(a.dirSubmitPath).Label(T("Folder path"))
		in.Style(s.Grow(1), s.MinWidth(0))
		ghostPillButton("Go").Label(T("Open folder path")).
			Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 12), s.Shrink(0))).
			Disabled(func() bool { return a.dirLoading.Get() }).OnClick(a.dirSubmitPath)
	})
}

func dirEntriesMatch(entries []protocol.DirEntry, q string) bool {
	for _, ent := range entries {
		if q == "" || strings.Contains(strings.ToLower(ent.Name), q) {
			return true
		}
	}
	return false
}

func directoryBrowserBreadcrumbs(a *App) {
	// Breadcrumb / current path bar with Up.
	ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Padding(4, 6),
		s.Radius(6), s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		ghostPillButton("Up").Label(T("Up one folder")).Disabled(func() bool {
			return a.dirParent.Get() == "" || a.dirLoading.Get()
		}).OnClick(func() {
			if p := a.dirParent.Peek(); p != "" {
				a.dirNavigate(p)
			}
		})
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					names, paths := hostPathBreadcrumbs(a.dirPath.Get())
					if len(names) == 0 {
						if a.dirLoading.Get() {
							ui.Text(T("Loading…")).Style(smallMuted)
						} else if a.dirErr.Get() != "" {
							ui.Text(T("No folder loaded")).Style(smallMuted)
						} else {
							ui.Text(T("Home")).Style(smallMuted)
						}
						return
					}
					sep := hostPathSeparator(a.dirPath.Get())
					for i := range names {
						name, p := names[i], paths[i]
						ghostPillButton(name).Label(Tf("Folder %s", name)).OnClick(func() { a.dirNavigate(p) })
						if i < len(names)-1 {
							ui.Text(sep).Style(smallMuted)
						}
					}
				})
			})
		})
	})
}

func directoryBrowserList(a *App) {
	ui.DynamicOn(a.dirFilter.Get, func(string) {
		q := strings.ToLower(a.dirFilter.Peek())
		ui.Show(func() bool {
			return dirEntriesMatch(a.dirEntries.Get(), q)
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
						Label(Tf("Directory: %s", entry.Name)).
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
		})
		ui.Show(func() bool { return a.dirLoading.Get() }, func() {
			ui.Text(T("Loading folders…")).Style(smallMuted)
		})
		ui.Show(func() bool {
			return !a.dirLoading.Get() && a.dirErr.Get() == "" && len(a.dirEntries.Get()) == 0
		}, func() {
			ui.Text(T("No subdirectories here.")).Style(smallMuted)
		})
		ui.Show(func() bool {
			ents := a.dirEntries.Get()
			return !a.dirLoading.Get() && a.dirErr.Get() == "" &&
				len(ents) > 0 && !dirEntriesMatch(ents, q)
		}, func() {
			ui.Text(T("No folders match this filter.")).Style(smallMuted)
		})
	})
}

func (a *App) directoryBrowserBody() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		directoryBrowserBreadcrumbs(a)
		directoryPathRow(a)
		// Quick roots (Home, Windows drives).
		ui.Show(func() bool { return len(a.dirRoots.Get()) > 0 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.GapY(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(T("Quick")).Style(smallMuted)
				ui.For(a.dirRoots, func(r protocol.DirRoot) string { return r.Path },
					func(r protocol.DirRoot) {
						root := r
						ghostPillButton(root.Name).Label(Tf("Quick location %s", root.Name)).
							OnClick(func() { a.dirNavigate(root.Path) })
					})
			})
		})
		// Filter box.
		ui.Show(func() bool { return a.dirErr.Get() == "" }, func() {
			ui.TextInput(a.dirFilter).Placeholder(T("Filter folders…")).Label(T("Filter folders"))
		})
		ui.Show(func() bool { return a.dirErr.Get() == "" }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Radius(6),
				s.Dynamic(func() s.Attr { return s.Of(s.Height(dialogListHeight())) }),
				s.BorderWidth(1), s.BorderColor(borderColor), s.Background(raisedColor)).Children(func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4)).Children(func() {
					directoryBrowserList(a)
				})
			})
		})
		ui.DynamicOn(a.dirPath.Get, func(p string) {
			if p == "" {
				return
			}
			ui.Text(p).Label(T("Current folder full path")).Style(s.FontSize(11),
				s.TextColor(s.Palette.TextMuted), s.Wrap(true), s.MaxLines(2), s.Ellipsis("…"))
		})
	})
}

func (a *App) directoryBrowserError() {
	ui.Show(func() bool { return a.dirErr.Get() != "" }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start), s.Padding(8, 10),
				s.Radius(10), s.Background(dangerSoftColor),
				s.BorderWidth(1), s.BorderColor(borderColor),
				s.Dynamic(func() s.Attr { return s.MaxHeight(dialogErrorMaxHeight()) })).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
				ui.ScrollView().Label(T("Directory error details")).
					Style(s.Grow(1), s.MinWidth(0),
						s.Dynamic(func() s.Attr { return s.MaxHeight(dialogErrorMaxHeight() - 16) })).Children(func() {
					ui.Text(a.dirErr).Style(s.Width(s.Fill), s.FontSize(12),
						s.TextColor(s.Palette.Danger), s.Wrap(true))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ghostPillButton("Retry").
					Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 12), s.Shrink(0))).
					Disabled(func() bool { return a.dirLoading.Get() }).
					OnClick(a.dirSubmitPath)
				ghostPillButton("Home folder").Label(T("Go to home folder")).
					Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 12), s.Shrink(0))).
					Disabled(func() bool { return a.dirLoading.Get() }).
					OnClick(a.dirGoHome)
			})
		})
	})
}

func (a *App) directoryBrowserDialog() {
	ui.Dialog(a.dirOpen, func(panel ui.Element) {
		panel.Label(T("Directory Browser")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(560),
				s.MaxHeight(dialogMaxHeight()), s.Shadow(shadowFloating))
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(iconFolder).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
			ui.Text(func() string { return T(directoryBrowserTitle(a.dirMode.Get())) }).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.Wrap(true), s.MaxLines(2), s.Ellipsis("…"))
			iconButton(iconClose, "Close directory browser").Tooltip(T("Close")).
				OnClick(a.closeDirBrowser)
		})
		ui.ScrollView().Label(T("Directory browser body")).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(a.directoryBrowserBody)
		a.directoryBrowserError()
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").Style(s.Of(ghostStyle, s.MinHeight(32))).OnClick(a.closeDirBrowser)
			primaryButton("Select Folder").
				Style(s.MinHeight(32)).
				Disabled(func() bool {
					return !dirSelectionReady(a.dirEntry.Get(), a.dirPath.Get(),
						a.dirLoading.Get(), a.dirReady.Get())
				}).OnClick(a.dirSelect)
		})
	})
}
