package ui

import (
	"strings"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// --- workspace creation / clone / new directory ---------------------------

func (a *App) openWorkspaceDialog() {
	a.dismissTransientOverlays()
	a.wsCloneURL.Set("")
	a.wsCloneParent.Set("")
	a.wsMkdirName.Set("")
	a.wsMkdirParent.Set("")
	a.wsErr.Set("")
	a.wsBusy.Set(false)
	a.wsDialogOpen.Set(true)
}

func (a *App) closeWorkspaceDialog() {
	if a.wsBusy.Peek() {
		return
	}
	a.wsDialogOpen.Set(false)
}

func (a *App) addWorkspacePath(path, name string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if name == "" {
		name = hostPathBase(path)
	}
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
}

func (a *App) submitCloneWorkspace() {
	raw := strings.TrimSpace(a.wsCloneURL.Peek())
	if raw == "" {
		a.wsErr.Set(T("Enter a repository URL."))
		return
	}
	b := a.backend
	if b == nil || a.wsBusy.Peek() {
		return
	}
	parent := strings.TrimSpace(a.wsCloneParent.Peek())
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.wsBusy.Set(true)
	a.wsErr.Set("")
	var res protocol.GitCloneResponse
	var err error
	a.guarded(gen, func() {
		res, err = b.GitClone(ctx, protocol.GitCloneRequest{URL: raw, Parent: parent})
	}, nil, func() {
		a.wsBusy.Set(false)
		if err != nil {
			a.wsErr.Set(err.Error())
			return
		}
		a.addWorkspacePath(res.Path, res.Name)
		a.wsDialogOpen.Set(false)
	})
}

func (a *App) submitMkdirWorkspace() {
	name := strings.TrimSpace(a.wsMkdirName.Peek())
	if name == "" {
		a.wsErr.Set(T("Enter a folder name."))
		return
	}
	b := a.backend
	if b == nil || a.wsBusy.Peek() {
		return
	}
	parent := strings.TrimSpace(a.wsMkdirParent.Peek())
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.wsBusy.Set(true)
	a.wsErr.Set("")
	var res protocol.FSMkdirResponse
	var err error
	a.guarded(gen, func() {
		res, err = b.FSMkdir(ctx, parent, name)
	}, nil, func() {
		a.wsBusy.Set(false)
		if err != nil {
			a.wsErr.Set(err.Error())
			return
		}
		a.addWorkspacePath(res.Path, name)
		a.wsDialogOpen.Set(false)
	})
}

func (a *App) browseWorkspaceParent(mode int) {
	a.wsDialogOpen.Set(false)
	a.dirReturnWS = true
	if mode == dirModeWsCloneParent {
		a.dirStartOverride = strings.TrimSpace(a.wsCloneParent.Peek())
	} else {
		a.dirStartOverride = strings.TrimSpace(a.wsMkdirParent.Peek())
	}
	a.openDirBrowser(mode, false)
}

func (a *App) workspaceParentField(label string, parent *ui.Signal[string], placeholder, browseLabel string, mode int) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(T(label)).Style(s.FontSize(11), s.FontWeight(s.Medium),
				s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
			ghostPillButton("Browse…").Label(T(browseLabel)).
				Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 12), s.Shrink(0))).
				OnClick(func() { a.browseWorkspaceParent(mode) })
		})
		ui.TextInput(parent).Placeholder(T(placeholder)).Label(T(label)).Style(s.Width(s.Fill))
	})
}

func (a *App) workspaceDialog() {
	ui.Dialog(a.wsDialogOpen, func(panel ui.Element) {
		panel.Label(T("New workspace")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(460),
				s.MaxHeight(dialogMaxHeight()), s.Shadow(shadowFloating))
		}))
		dialogHeader("New workspace", "Close new workspace dialog", a.closeWorkspaceDialog)
		ui.ScrollView().Label(T("Workspace dialog body")).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				ui.Column().Style(surfaceCard(12, 12), s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(T("Open an existing project")).Style(s.FontWeight(s.Semibold))
					ui.Text(T("Choose a folder on the host and add it to the workspace list.")).Style(smallMuted)
					ghostPillButton("Open folder…").Disabled(a.wsBusy.Get).OnClick(func() {
						a.wsDialogOpen.Set(false)
						a.dirReturnWS = false
						a.dirStartOverride = ""
						a.openDirBrowser(dirModeWorkspace, false)
					})
				})
				ui.Column().Style(surfaceCard(12, 12), s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(T("Clone repository")).Style(s.FontWeight(s.Semibold))
					ui.TextInput(a.wsCloneURL).Placeholder(T("https://github.com/org/repo.git")).
						Label(T("Repository URL")).Style(s.Width(s.Fill))
					a.workspaceParentField("Clone into (optional)", a.wsCloneParent,
						"Home directory", "Browse clone parent folder", dirModeWsCloneParent)
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						primaryButton("Clone repository").Disabled(func() bool {
							return a.wsBusy.Get() || strings.TrimSpace(a.wsCloneURL.Get()) == ""
						}).OnClick(a.submitCloneWorkspace)
					})
				})
				ui.Column().Style(surfaceCard(12, 12), s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(T("New directory")).Style(s.FontWeight(s.Semibold))
					ui.TextInput(a.wsMkdirName).Placeholder(T("Folder name")).
						Label(T("New folder name")).Style(s.Width(s.Fill))
					a.workspaceParentField("Create in (optional)", a.wsMkdirParent,
						"Home directory", "Browse new folder parent", dirModeWsMkdirParent)
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						primaryButton("Create folder").Disabled(func() bool {
							return a.wsBusy.Get() || strings.TrimSpace(a.wsMkdirName.Get()) == ""
						}).OnClick(a.submitMkdirWorkspace)
					})
				})
				ui.Show(func() bool { return a.wsErr.Get() != "" }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start), s.Padding(8, 10),
						s.Radius(10), s.Background(dangerSoftColor),
						s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
						ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
						ui.Text(a.wsErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
							s.Grow(1), s.MinWidth(0), s.Wrap(true))
					})
				})
				ui.Show(a.wsBusy.Get, func() {
					ui.Text(T("Working…")).Style(smallMuted)
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Close").Style(s.Of(ghostStyle, s.MinHeight(32))).Disabled(a.wsBusy.Get).
				OnClick(a.closeWorkspaceDialog)
		})
	})
}

// --- rename / pin / open in ------------------------------------------------

func (a *App) openRenameWorkspace(w config.WorkspaceConfig) {
	a.dismissTransientOverlays()
	a.wsRenameTarget.Set(w)
	a.wsRenameIn.Set(workspaceDisplayName(w))
	a.wsRenameErr.Set("")
	a.wsRenameOpen.Set(true)
}

func (a *App) saveRenameWorkspace() {
	w := a.wsRenameTarget.Peek()
	name := strings.TrimSpace(a.wsRenameIn.Peek())
	if w.Path == "" {
		a.wsRenameOpen.Set(false)
		return
	}
	if s := a.cfg(); s != nil {
		if err := s.RenameWorkspace(w.Host, w.Path, name); err != nil {
			a.wsRenameErr.Set(err.Error())
			return
		}
	} else {
		for i := range a.memWorkspaces {
			if a.memWorkspaces[i].Path == w.Path && a.memWorkspaces[i].Host == w.Host {
				a.memWorkspaces[i].Name = name
			}
		}
	}
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
	a.wsRenameOpen.Set(false)
}

func (a *App) workspaceRenameDialog() {
	ui.Dialog(a.wsRenameOpen, func(panel ui.Element) {
		panel.Label(T("Rename workspace")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(380),
				s.Shadow(shadowFloating))
		}))
		dialogHeader("Rename workspace", "Close rename workspace dialog",
			func() { a.wsRenameOpen.Set(false) })
		fieldLabel("Workspace name")
		ui.TextInput(a.wsRenameIn).OnSubmit(a.saveRenameWorkspace).
			Placeholder(T("Workspace name")).Label(T("Workspace name")).Style(s.Width(s.Fill))
		ui.Show(func() bool { return a.wsRenameErr.Get() != "" }, func() {
			ui.Text(a.wsRenameErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").OnClick(func() { a.wsRenameOpen.Set(false) })
			primaryButton("Save").OnClick(a.saveRenameWorkspace)
		})
	})
}

func (a *App) toggleWorkspacePinned(w config.WorkspaceConfig) {
	next := !w.Pinned
	if s := a.cfg(); s != nil {
		a.cfgSave(func(st *config.Store) error { return st.SetWorkspacePinned(w.Host, w.Path, next) })
	} else {
		for i := range a.memWorkspaces {
			if a.memWorkspaces[i].Path == w.Path && a.memWorkspaces[i].Host == w.Host {
				a.memWorkspaces[i].Pinned = next
			}
		}
	}
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
}

func (a *App) openWorkspaceIn(w config.WorkspaceConfig) {
	a.dismissTransientOverlays()
	a.wsOpenInTarget.Set(w)
	a.wsOpenTargets = nil
	a.wsOpenInErr.Set("")
	a.wsOpenInBusy.Set(false)
	a.wsOpenInVer.Set(a.wsOpenInVer.Peek() + 1)
	a.wsOpenInOpen.Set(true)
	b := a.backend
	if b == nil {
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.wsOpenInBusy.Set(true)
	var targets []protocol.OpenTarget
	var err error
	a.guarded(gen, func() {
		targets, err = b.OpenTargets(ctx)
	}, func() bool { return a.wsOpenInOpen.Peek() }, func() {
		a.wsOpenInBusy.Set(false)
		if err != nil {
			a.wsOpenInErr.Set(err.Error())
			return
		}
		a.wsOpenTargets = targets
		a.wsOpenInVer.Set(a.wsOpenInVer.Peek() + 1)
	})
}

func (a *App) launchOpenIn(req protocol.OpenPathRequest) {
	b := a.backend
	if b == nil || a.wsOpenInBusy.Peek() {
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.wsOpenInBusy.Set(true)
	a.wsOpenInErr.Set("")
	var err error
	a.guarded(gen, func() {
		err = b.OpenPath(ctx, req)
	}, func() bool { return a.wsOpenInOpen.Peek() }, func() {
		a.wsOpenInBusy.Set(false)
		if err != nil {
			a.wsOpenInErr.Set(err.Error())
			return
		}
		a.wsOpenInOpen.Set(false)
	})
}

func (a *App) workspaceOpenInDialog() {
	ui.Dialog(a.wsOpenInOpen, func(panel ui.Element) {
		panel.Label(T("Open in")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(400),
				s.MaxHeight(dialogMaxHeight()), s.Shadow(shadowFloating))
		}))
		dialogHeader("Open in", "Close open-in dialog", func() { a.wsOpenInOpen.Set(false) })
		ui.Text(a.wsOpenInTarget.Get().Path).Style(s.Font("monospace"), s.FontSize(11),
			s.TextColor(s.Palette.TextMuted), s.Wrap(true))
		ui.DynamicOn(a.wsOpenInVer.Get, func(_ int) {
			if a.wsOpenInBusy.Get() {
				ui.Text(T("Detecting editors…")).Style(smallMuted)
				return
			}
			if len(a.wsOpenTargets) == 0 {
				ui.Text(T("No external editors were detected on the host.")).Style(smallMuted)
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, target := range a.wsOpenTargets {
					t := target
					ghostButton(t.Name).Disabled(a.wsOpenInBusy.Get).OnClick(func() {
						a.launchOpenIn(protocol.OpenPathRequest{
							Path: a.wsOpenInTarget.Peek().Path, TargetID: t.ID,
						})
					})
				}
				for _, editor := range a.hostEditors() {
					ed := editor
					ghostButton(ed.Name).Disabled(a.wsOpenInBusy.Get).OnClick(func() {
						a.launchOpenIn(protocol.OpenPathRequest{
							Path: a.wsOpenInTarget.Peek().Path, Command: ed.Command,
						})
					})
				}
			})
		})
		ui.Show(func() bool { return a.wsOpenInErr.Get() != "" }, func() {
			ui.Text(a.wsOpenInErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Wrap(true))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			ghostButton("Close").OnClick(func() { a.wsOpenInOpen.Set(false) })
		})
	})
}

func (a *App) hostEditors() []config.EditorConfig {
	if s := a.cfg(); s != nil {
		return s.Editors()
	}
	return nil
}
