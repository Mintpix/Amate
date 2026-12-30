// Left sidebar: session list, needs-you section, icon rail, footer.
package ui

import (
	"fmt"
	"sort"
	"strings"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarPane is the left column's surface.
func (a *App) sidebarPane() {
	bar := ui.Current().TitleBar()
	ui.Column().Style(chromeFill).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Height(max(b.Height, 36)), s.Align(s.Center), s.Gap(8),
				s.Padding(0, 12, 0, max(12, b.Left)),
				s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
		})).Children(func() {
			ui.Icon(iconPty).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
			ui.Text("Amate").Style(s.FontSize(14), s.FontWeight(s.Medium),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			iconButton(iconPanelLeftClose, "Toggle sidebar").Tooltip(T("Toggle sidebar")).
				OnClick(func() { a.leftOpen.Set(false) })
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8)).Children(a.sidebarContent)
		})
		a.sidebarFooter()
	})
}

// workspacePane is the center column: settings view, the chat or
// terminal workspace, and over chat the first-run / offline cards.
func (a *App) workspacePane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0),
		s.Background(s.Palette.Background)).Children(func() {
		ui.DynamicOn(a.paneLayout.Get, func(layout config.PaneLayout) {
			ui.Show(func() bool { return a.workspaceLayoutFits(layout) }, func() {
				a.workspaceSplit(layout)
			}, a.workspacePaneDefault)
		})
	})
}

func (a *App) workspacePaneDefault() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0),
		s.Background(s.Palette.Background)).Children(func() {
		ui.DynamicOn(a.settingsOpen.Get, func(open bool) {
			if open {
				a.settingsView()
				return
			}
			ui.DynamicOn(a.connState.Get, func(st string) {
				switch st {
				case "setup":
					a.firstRunCard()
				case "offline":
					a.offlineCard()
				default:
					a.chatPane()
				}
			})
		})
	})
}

// sidebarFooter is the compact bottom strip: status + theme + settings.
func (a *App) sidebarFooter() {
	ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center), s.Gap(2),
		s.Padding(0, 12),
		s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
		ui.Text(func() string {
			return a.connectionStatusText()
		}).Style(s.FontSize(11), s.Dynamic(func() s.Attr {
			return connectionStatusColor(a.connectionStateKey())
		}))
		ui.Spacer()
		ui.ButtonBase().Label(T("Toggle theme")).Style(ghostIconStyle).Tooltip(T("Toggle theme")).
			OnClick(func() {
				if a.darkMode.Peek() {
					a.applyTheme(config.ThemePaper, config.ThemePaper)
					return
				}
				a.applyTheme(config.ThemeGraphite, config.ThemeGraphite)
			}).Children(func() {
			ui.Dynamic(func() {
				if a.darkMode.Get() {
					ui.Icon(iconSun).Style(s.Width(15), s.Height(15))
					return
				}
				ui.Icon(iconMoon).Style(s.Width(15), s.Height(15))
			})
		})
		iconButton(iconSettings, "Settings").Tooltip(T("Settings")).
			OnClick(func() { a.openSettings(0) })
	})
}

// --- sidebar --------------------------------------------------------------

// sectionHeader is a sidebar section heading: 12px semibold in the
// theme's readable muted color, with a trailing action.
func (a *App) sectionHeader(label func() string, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Align(s.Center),
		s.Padding(0, 8), s.Gap(8)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted),
			s.Grow(1), s.SingleLine(true))
		if trailing != nil {
			trailing()
		}
	})
}

// phoneNewSessionButton keeps the phone drawer's New-session entry
// reachable on whichever section header is visible.
func (a *App) phoneNewSessionButton() {
	c := ui.Current()
	ui.Show(func() bool { return !Wide(c.Size().Get().Width) }, func() {
		iconButton(iconPlus, "New session").Tooltip(T("New session")).
			OnClick(a.openNewSessionDialog)
	})
}

// sidebarHostArea renders the Host section: one merged clickable row
// when Local is the active connection, otherwise the current host row
// plus a pinned Local switch row on desktop. The New-session entry
// lives on the phone drawer's section headers — no duplicate here.
// The sidebar never prints raw dial errors.
func (a *App) sidebarHostArea() {
	localActive := func() bool { return a.localAvailable() && a.isConnectedURL(a.localURL) }
	ui.Show(localActive, func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(32)).Children(func() {
			ui.ButtonBase().Label(Tf("Local host: %s", localHostName)).OnClick(a.connectLocal).
				Style(s.Of(ghostStyle, s.Grow(1), s.Justify(s.Start), s.Padding(0, 4), s.Height(30))).Children(func() {
				ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.TextColor(successColor))
				ui.Text(localHostName).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			iconButton(iconPlug, "Connect to daemon").Tooltip(T("Connect to daemon")).
				OnClick(a.openConnectDialog)
			iconButton(iconRefresh, "Refresh").Tooltip(T("Refresh")).OnClick(a.refreshActive)
		})
	})
	ui.Show(func() bool { return !localActive() }, func() {
		// Current host row (remote, offline, connecting or setup).
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(32)).Children(func() {
			ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
				return connectionStatusColor(a.connectionStateKey())
			}))
			ui.Text(func() string {
				if n := a.hostName.Get(); n != "" {
					return n
				}
				if ep := a.endpointIn.Get(); ep != "" {
					return connHost(ep)
				}
				return T("No host")
			}).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			iconButton(iconPlug, "Connect to daemon").Tooltip(T("Connect to daemon")).
				OnClick(a.openConnectDialog)
			iconButton(iconRefresh, "Refresh").Tooltip(T("Refresh")).
				OnClick(a.refreshActive)
		})
		// Built-in desktop host pinned below the current remote —
		// read-only, one click to switch, never persisted.
		ui.Show(func() bool { return a.localAvailable() && !localActive() }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 4), s.Height(30),
				s.Radius(6), s.Hover(s.Background(hoverColor))).
				Label("Local host: " + localHostName).
				OnClick(func() { a.connectLocal() }).Children(func() {
				ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.TextColor(s.Palette.TextMuted))
				ui.Text(localHostName).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
	})
}

func (a *App) sidebarContent() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		a.sidebarQuickEntries()
		a.sidebarHostArea()
		ui.Show(func() bool { return a.sessionsErr.Get() != "" }, func() {
			ui.Text(func() string { return Tf("Session refresh failed: %s", a.sessionsErr.Get()) }).Style(smallMuted)
		})
		ui.Show(func() bool { return a.needsErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Padding(2, 4),
				s.Radius(6), s.Background(raisedColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.Danger))
				ui.Text(a.needsErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
				ghostPillButton("Retry").OnClick(func() {
					if a.backend != nil {
						a.refreshNeedsYou(a.connGen, a.backend)
					}
				})
			})
		})

		a.sidebarNeedsYouSection()

		// Workspaces: persisted host folders added through the directory
		// browser, each collapsible and holding its matching sessions.
		ui.Show(a.sidebarGrouped.Get, func() {
			a.sectionHeader(func() string { return T("Workspaces") }, func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
					ghostPillButtonNamed("New Workspace", "+ New").Tooltip(T("New Workspace")).
						OnClick(a.openWorkspaceDialog)
					a.phoneNewSessionButton()
				})
			})
			a.workspacesSection()
		})

		// Grouped mode shows matching sessions under their workspace; the
		// list here is only the unmatched remainder, and its heading is
		// omitted entirely when no ungrouped sessions remain. Flat mode
		// lists every session under the Sessions heading. Every structural
		// dependency is an explicit DynamicOn key; streaming text deltas
		// only move sessionsVer when title/branch/status metadata actually
		// changes.
		ui.DynamicOn(a.hostKey.Get, func(_ string) {
			ui.DynamicOn(a.sessionsVer.Get, func(_ int) {
				ui.DynamicOn(a.workspacesVer.Get, func(_ int) {
					ui.DynamicOn(a.sidebarGrouped.Get, func(grouped bool) {
						visible := 0
						for _, si := range a.sessions.Peek() {
							if grouped && a.workspaceForCwd(si.Cwd) != nil {
								continue
							}
							visible++
						}
						if grouped && visible == 0 {
							return
						}
						var trailing func()
						if !grouped {
							trailing = a.phoneNewSessionButton
						}
						a.sectionHeader(func() string {
							return fmt.Sprintf("Sessions (%d)", visible)
						}, trailing)
						for _, si := range a.sessions.Peek() {
							if grouped && a.workspaceForCwd(si.Cwd) != nil {
								continue
							}
							a.sessionRow(si, false)
						}
					})
				})
			})
		})
	})
}

// sidebarQuickEntries is the flat top action pair above the host.
func (a *App) sidebarNeedsYouSection() {
	ui.Show(func() bool {
		return a.showNeedsYou.Get() && len(a.needsYou.Get()) > 0
	}, func() {
		a.sectionHeader(func() string {
			return fmt.Sprintf("Needs you (%d)", len(a.needsYou.Get()))
		}, nil)
		ui.For(a.needsYou, needsYouKey, func(it protocol.NeedsYouItem) {
			name := it.SessionName
			if name == "" {
				name = it.SessionID
			}
			ui.Row().Style(s.Dynamic(func() s.Attr {
				base := s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(0, 8),
					s.Height(44), s.Radius(6), s.Hover(s.Background(hoverColor)), microMotion())
				if a.activeID.Get() == it.SessionID {
					return s.Of(base, s.Background(selectedColor))
				}
				return base
			})).Label(Tf("Needs you: %s", name)).OnClick(func() {
				a.selectSession(it.SessionID)
				a.SetTerminalMode(it.SessionID, 0)
			}).Children(func() {
				ui.Row().Style(s.Width(2), s.Height(18), s.Radius(1), s.Dynamic(func() s.Attr {
					if a.activeID.Get() == it.SessionID {
						return s.Background(s.Palette.Accent)
					}
					return s.Background(s.Transparent)
				}))
				ui.Row().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center),
					s.Radius(6), s.Background(warningColor.Alpha(0.14))).Children(func() {
					ui.Icon(iconBell).Style(s.Width(13), s.Height(13), s.TextColor(warningColor))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium),
						s.SingleLine(true), s.Ellipsis("…"))
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(it.Reason).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted),
							s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						if it.Agent != "" {
							ui.Text(string(it.Agent)).Style(neutralBadge())
						}
					})
				})
			})
		})
	})
}

func (a *App) sidebarQuickEntries() {
	entry := func(label, shortcutID string, ic *ui.SVG, action func()) {
		ui.ButtonBase().Label(T(label)).Style(s.Of(ghostStyle, s.Width(s.Fill),
			s.Justify(s.Start), s.Height(32), s.Padding(0, 6), s.Radius(6),
			s.Gap(6), s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))).OnClick(action).Children(func() {
			ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
			ui.Text(T(label)).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0),
				s.SingleLine(true), s.Ellipsis("…"))
			ui.Show(func() bool { return !a.narrowViewport() && a.shortcutHint(shortcutID) != "" }, func() {
				ui.Text(func() string { return a.shortcutHint(shortcutID) }).Style(
					s.Font("monospace"), s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
		})
	}
	entry("Open command palette", "palette", iconSearch, a.paletteShortcut)
	entry("Past conversations", "past-conversations", iconHistory, a.openHistory)
}

// workspacesSection renders the persisted workspace folder groups and
// their matching sessions.
func (a *App) workspacesSection() {
	ui.DynamicOn(a.hostKey.Get, func(_ string) {
		ui.DynamicOn(a.workspacesVer.Get, func(_ int) {
			ui.DynamicOn(a.sessionsVer.Get, func(_ int) {
				ws := a.workspaceList()
				if len(ws) == 0 {
					ui.Text(T("No workspace folders yet.")).Style(smallMuted)
					return
				}
				owned := make([][]protocol.SessionInfo, len(ws))
				for _, si := range a.sessions.Peek() {
					if i := workspaceOwner(ws, si.Cwd); i >= 0 {
						owned[i] = append(owned[i], si)
					}
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					for i, w := range ws {
						a.workspaceGroup(w, owned[i])
					}
				})
			})
		})
	})
}

// workspaceOwner returns the index of the first workspace covering cwd,
// so a session can only ever appear under one group.
func workspaceOwner(ws []config.WorkspaceConfig, cwd string) int {
	if strings.TrimSpace(cwd) == "" {
		return -1
	}
	for i := range ws {
		if workspacePathEqual(ws[i].Path, cwd) {
			return i
		}
	}
	return -1
}

// workspaceList returns the persisted workspaces for the current host
// only, or the volatile test list when no config store is attached.
// Legacy records with no Host belong to the built-in Local host.
func (a *App) workspaceList() []config.WorkspaceConfig {
	host := a.currentHostKey()
	var all []config.WorkspaceConfig
	if store := a.cfg(); store != nil {
		all = store.Workspaces()
	} else {
		all = a.memWorkspaces
	}
	out := make([]config.WorkspaceConfig, 0, len(all))
	for _, w := range all {
		if workspaceHostKey(w.Host) == host {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Pinned && !out[j].Pinned
	})
	return out
}

// workspaceForCwd returns the configured workspace covering cwd, if any.
func (a *App) workspaceForCwd(cwd string) *config.WorkspaceConfig {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	ws := a.workspaceList()
	for i := range ws {
		if workspacePathEqual(ws[i].Path, cwd) {
			return &ws[i]
		}
	}
	return nil
}

func workspaceDisplayName(w config.WorkspaceConfig) string {
	if w.Name != "" {
		return w.Name
	}
	if base := hostPathBase(w.Path); base != "" {
		return base
	}
	return w.Path
}

// groupActionsStyle reveals trailing row actions on hover/focus where
// hover exists, and keeps them visible on touch devices.
func groupActionsStyle() s.Attr {
	if !ui.Current().Preferences().AnyHover() {
		return s.Of(s.Opacity(1))
	}
	return s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)))
}

// workspaceMeta summarises a group's sessions: first branch plus
// counts of sessions, running agents and needs-you items.
func (a *App) workspaceMeta(sessions []protocol.SessionInfo) (branch, meta string) {
	running, needs := 0, 0
	for _, si := range sessions {
		info := si
		if th := a.threads[si.ID]; th != nil {
			info = th.Info
		}
		if branch == "" && info.Branch != "" {
			branch = info.Branch
		}
		switch info.Status {
		case protocol.StatusRunning:
			running++
		case protocol.StatusNeedsYou:
			needs++
		}
	}
	var sessionPart string
	if len(sessions) == 1 {
		sessionPart = T("1 session")
	} else {
		sessionPart = Tf("%d sessions", len(sessions))
	}
	parts := []string{sessionPart}
	if running > 0 {
		parts = append(parts, Tf("%d running", running))
	}
	if needs > 0 {
		parts = append(parts, Tf("%d needs you", needs))
	}
	if branch != "" {
		parts = append([]string{branch}, parts...)
	}
	return branch, strings.Join(parts, " · ")
}

// workspaceGroup renders one workspace folder heading and, unless
// collapsed, its owned sessions.
func (a *App) workspaceGroup(w config.WorkspaceConfig, sessions []protocol.SessionInfo) {
	name := workspaceDisplayName(w)
	_, meta := a.workspaceMeta(sessions)
	manageActions := func() {
		pinLabel := Tf("Pin workspace %s", name)
		if w.Pinned {
			pinLabel = Tf("Unpin workspace %s", name)
		}
		ghostIconButtonNarrow(iconCheck, pinLabel).Tooltip(pinLabel).
			OnClick(func() { a.toggleWorkspacePinned(w) })
		ghostIconButtonNarrow(iconFolder, Tf("Open workspace %s in external app", name)).
			Tooltip(T("Open in")).OnClick(func() { a.openWorkspaceIn(w) })
		ghostIconButtonNarrow(iconEdit, Tf("Rename workspace %s", name)).
			Tooltip(T("Rename workspace")).OnClick(func() { a.openRenameWorkspace(w) })
	}
	workspaceActionsMenu := func() {
		label := Tf("Workspace actions for %s", name)
		ghostIconButton(iconMore, label).Tooltip(label).PopoverMenuButton(func(m *ui.Menu) {
			pinLabel := Tf("Pin workspace %s", name)
			if w.Pinned {
				pinLabel = Tf("Unpin workspace %s", name)
			}
			m.Item(pinLabel).OnClick(func() { a.toggleWorkspacePinned(w) })
			m.Item(Tf("Open workspace %s in external app", name)).
				OnClick(func() { a.openWorkspaceIn(w) })
			m.Item(Tf("Rename workspace %s", name)).
				OnClick(func() { a.openRenameWorkspace(w) })
		})
	}
	primaryActions := func() {
		ui.Dynamic(func() {
			narrow := a.narrowViewport()
			btn := func(ic *ui.SVG, label, tip string) ui.Element {
				if narrow {
					return ghostIconButtonNarrow(ic, label).Tooltip(tip)
				}
				return iconButton(ic, label).Tooltip(tip)
			}
			btn(iconPlus, Tf("New session in %s", name), T("New session here")).
				OnClick(func() {
					a.openNewSessionDialogAt(w.Path)
				})
			btn(iconClose, Tf("Close workspace %s", name), T("Remove workspace group")).
				OnClick(func() { a.removeWorkspace(w) })
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Height(44),
			s.Padding(0, 4), s.Radius(8), s.Hover(s.Background(hoverColor)), microMotion()).Group().Children(func() {
			ui.Row().Style(s.Of(
				s.Grow(1), s.Justify(s.Start), s.Align(s.Center), s.Gap(6), s.Padding(0, 4),
				s.Height(44), s.MinWidth(0))).Group().OnClick(func() { a.toggleWorkspaceCollapsed(w) }).
				Children(func() {
					if w.Collapsed {
						ui.Icon(iconChevronRight).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
					} else {
						ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
					}
					workspaceAvatar(name, w.Path, 20)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
						ui.Row().Style(s.Width(s.MaxContent), s.Gap(4), s.Align(s.Center), s.MinWidth(0)).
							Label(Tf("Workspace: %s", name)).
							OnClick(func() { a.toggleWorkspaceCollapsed(w) }).Children(func() {
							ui.Text(name).Style(s.FontSize(14), s.FontWeight(s.Medium),
								s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if w.Pinned {
								ui.Icon(iconCheck).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted))
							}
						})
						ui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.Ellipsis("…"))
					})
				})
			ui.Show(func() bool { return !a.narrowViewport() }, workspaceActionsMenu)
			primaryActions()
		})
		ui.Show(func() bool { return a.narrowViewport() && !w.Collapsed }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Center),
				s.Justify(s.End), s.Padding(0, 4, 2, 4)).Children(func() {
				manageActions()
			})
		})
		if w.Collapsed {
			return
		}
		for _, si := range sessions {
			a.sessionRow(si, true)
		}
	})
}

// toggleWorkspaceCollapsed persists the collapse state and rebuilds.
func (a *App) toggleWorkspaceCollapsed(w config.WorkspaceConfig) {
	next := !w.Collapsed
	if store := a.cfg(); store != nil {
		a.cfgSave(func(st *config.Store) error {
			return st.SetWorkspaceCollapsed(w.Host, w.Path, next)
		})
	} else {
		for i := range a.memWorkspaces {
			if a.memWorkspaces[i].Path == w.Path && a.memWorkspaces[i].Host == w.Host {
				a.memWorkspaces[i].Collapsed = next
			}
		}
	}
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
}

// removeWorkspace drops the folder group (its sessions fall back to the
// regular Sessions list rather than being deleted).
func (a *App) removeWorkspace(w config.WorkspaceConfig) {
	if store := a.cfg(); store != nil {
		a.cfgSave(func(st *config.Store) error { return st.RemoveWorkspace(w.Host, w.Path) })
	} else {
		out := a.memWorkspaces[:0]
		for _, old := range a.memWorkspaces {
			if old.Path != w.Path || old.Host != w.Host {
				out = append(out, old)
			}
		}
		a.memWorkspaces = out
	}
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
}

// sessionRow is one sidebar session entry. A small state mark, compact
// agent metadata and a hover-revealed close action keep the row scannable.
func (a *App) sessionRow(si protocol.SessionInfo, nested bool) {
	info := si
	if th := a.threads[si.ID]; th != nil {
		info = th.Info
	}
	active := func() bool { return a.activeID.Get() == si.ID }
	showSub := func() bool { return a.showBranchStatus == nil || a.showBranchStatus.Get() }
	title := sessionTitle(info)
	ui.Row().Style(a.sessionRowStyle(active, showSub, nested)).Group().
		OnClick(func() { a.selectSession(si.ID) }).Label("Session: " + title).
		Children(func() { a.sessionRowContent(si, info, title, active, showSub) })
}

func (a *App) sessionRowStyle(active, showSub func() bool, nested bool) s.Attr {
	leftPad := float32(10)
	if nested {
		leftPad = 20
	}
	return s.Of(s.Position(s.Relative), s.Dynamic(func() s.Attr {
		height := a.densitySize(32, 28)
		if showSub() {
			height = a.densitySize(44, 36)
		}
		base := s.Of(s.Gap(8), s.Align(s.Center), s.Padding(0, 10, 0, leftPad),
			s.Height(height), s.Radius(8), s.Hover(s.Background(hoverColor)), microMotion())
		if active() {
			return s.Of(base, s.Background(accentSoftColor), s.TextColor(s.Palette.Text),
				s.FontWeight(s.Medium))
		}
		return base
	}))
}

func (a *App) sessionRowContent(si protocol.SessionInfo, info protocol.SessionInfo, title string,
	active, showSub func() bool) {
	ui.Row().Style(s.Width(2), s.Height(18), s.Radius(1), s.Dynamic(func() s.Attr {
		if active() {
			return s.Background(s.Palette.Accent)
		}
		return s.Background(s.Transparent)
	}))
	ui.Row().Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Icon(sessionStatusIcon(info.Status)).Style(s.Width(sessionStatusIconSize(info.Status)),
			s.Height(sessionStatusIconSize(info.Status)), s.TextColor(sessionStatusColor(info.Status)))
	})
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"),
			s.Dynamic(func() s.Attr {
				if active() {
					return s.FontWeight(s.Medium)
				}
				return s.Attr{}
			}))
		ui.Show(showSub, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Text(sessionSubtitle(info)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				if info.Agent != "" {
					ui.Text(string(info.Agent)).Style(neutralBadge())
				}
			})
		})
	})
	a.sessionRowCloseAction(si, info, title, showSub)
}

func (a *App) sessionRowCloseAction(si protocol.SessionInfo, info protocol.SessionInfo, title string,
	showSub func() bool) {
	ui.Row().Style(s.Dynamic(func() s.Attr {
		base := s.Of(s.Gap(2), s.Align(s.Center), groupActionsStyle())
		if a.narrowViewport() {
			return base
		}
		height := a.densitySize(32, 28)
		if showSub() {
			height = a.densitySize(44, 36)
		}
		return s.Of(base, s.Position(s.Absolute), s.Right(4),
			s.Top((height-28)/2), s.Radius(6), s.Background(chromeColor))
	})).Children(func() {
		verb := sessionDismissVerb(info)
		iconButton(iconClose, verb+": "+title).
			Tooltip(verb).OnClick(func() { a.requestStopAgent(si.ID) })
	})
}

func sessionStatusIcon(status protocol.SessionStatus) *ui.SVG {
	if status == protocol.StatusNeedsYou {
		return iconBell
	}
	return iconDot
}

func sessionStatusIconSize(status protocol.SessionStatus) float32 {
	if status == protocol.StatusNeedsYou {
		return 13
	}
	return 8
}

func sessionStatusColor(status protocol.SessionStatus) s.Color {
	switch status {
	case protocol.StatusRunning, protocol.StatusNeedsYou:
		return warningColor
	case protocol.StatusDone:
		return successColor
	case protocol.StatusError:
		return dangerColor
	default:
		return s.Palette.TextMuted
	}
}

func sessionSubtitle(info protocol.SessionInfo) string {
	label := statusLabel(info.Status)
	if info.Branch != "" {
		return info.Branch + " · " + label
	}
	return label
}

// needsYouKey keeps multiple pending items for one session distinct.
func needsYouKey(it protocol.NeedsYouItem) string {
	key := it.SessionID + "\x00" + it.Reason
	if it.Approval != nil && it.Approval.ID != "" {
		key += "\x00" + it.Approval.ID
	} else if !it.UpdatedAt.IsZero() {
		key += "\x00" + it.UpdatedAt.String()
	}
	return key
}
