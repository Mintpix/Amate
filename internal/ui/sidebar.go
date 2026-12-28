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
	ui.Column().Style(chromeFill).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(a.densitySize(4, 3))).Children(a.sidebarContent)
		})
		a.sidebarFooter()
	})
}

// workspacePane is the center column: settings view, the chat or
// terminal workspace, and over chat the first-run / offline cards.
func (a *App) workspacePane() {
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

// sidebarFooter is the compact bottom strip: theme toggle + status.
func (a *App) sidebarFooter() {
	ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Align(s.Center), s.Gap(2),
		s.Padding(0, 4),
		s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
		iconButton(iconSettings, "Settings").Tooltip(T("Settings")).
			OnClick(func() { a.openSettings(0) })
		iconButton(iconHistory, "Past conversations").Tooltip(T("Past conversations")).
			OnClick(a.openHistory)
		iconButton(iconSearch, "Open command palette").Tooltip(T("Command palette")).
			OnClick(a.paletteShortcut)
		ui.ButtonBase().Label(T("Toggle theme")).Style(ghostIconStyle).Tooltip(T("Toggle theme")).
			OnClick(func() {
				if a.darkMode.Peek() {
					a.applyTheme("light", "github-light")
					return
				}
				a.applyTheme("dark", "github-dark")
			}).Children(func() {
			ui.Dynamic(func() {
				if a.darkMode.Get() {
					ui.Icon(iconSun).Style(s.Width(15), s.Height(15))
					return
				}
				ui.Icon(iconMoon).Style(s.Width(15), s.Height(15))
			})
		})
		ui.Spacer()
		ui.Text(func() string {
			switch a.connState.Get() {
			case "online":
				return T("online")
			case "offline":
				return T("offline")
			case "connecting":
				return T("connecting")
			default:
				return T("setup")
			}
		}).Style(s.FontSize(11), s.Dynamic(func() s.Attr {
			switch a.connState.Get() {
			case "online":
				return s.TextColor(successColor)
			case "offline":
				return s.TextColor(warningColor)
			default:
				return s.TextColor(s.Palette.TextMuted)
			}
		}))
	})
}

// --- sidebar --------------------------------------------------------------

// sectionHeader is a sidebar section heading: xs semibold at
// 70% opacity with a trailing action.
func (a *App) sectionHeader(label func() string, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(a.densitySize(32, 28)), s.Align(s.Center),
		s.Padding(0, 6), s.Gap(4)).Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.FontWeight(s.Semibold),
			s.LetterSpacing(0.5), s.TextColor(s.Palette.TextMuted),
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
				switch a.connState.Get() {
				case "online":
					return s.TextColor(successColor)
				case "offline":
					return s.TextColor(warningColor)
				default:
					return s.TextColor(s.Palette.TextMuted)
				}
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(a.densitySize(4, 3))).Children(func() {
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

		// Workspaces: persisted host folders added through the directory
		// browser, each collapsible and holding its matching sessions.
		ui.Show(a.sidebarGrouped.Get, func() {
			a.sectionHeader(func() string { return T("Workspaces") }, func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
					ghostPillButtonNamed("New Workspace", "+ New Workspace").
						OnClick(a.openWorkspaceDialog)
					a.phoneNewSessionButton()
				})
			})
			a.workspacesSection()
		})

		// Needs you, only while it holds anything and enabled.
		ui.Show(func() bool {
			return a.showNeedsYou.Get() && len(a.needsYou.Get()) > 0
		}, func() {
			a.sectionHeader(func() string {
				return fmt.Sprintf("Needs you (%d)", len(a.needsYou.Get()))
			}, func() {
				ui.Row().Style(softBadge(warningColor), s.Gap(3), s.Align(s.Center)).Children(func() {
					ui.Icon(iconBell).Style(s.Width(10), s.Height(10), s.TextColor(warningColor))
					ui.Textf("%d", ui.NewMemo(func() int { return len(a.needsYou.Get()) })).
						Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(warningColor))
				})
			})
			ui.For(a.needsYou, needsYouKey, func(it protocol.NeedsYouItem) {
				ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Padding(0, 6), s.Height(32),
					s.Radius(8),
					s.Background(warningColor.Alpha(0.08)),
					s.BorderWidth(1), s.BorderColor(borderColor),
					s.Hover(s.Background(hoverColor)), microMotion()).
					OnClick(func() {
						a.selectSession(it.SessionID)
						a.SetTerminalMode(it.SessionID, 0)
					}).Children(func() {
					ui.Icon(iconBell).Style(s.Width(14), s.Height(14), s.TextColor(warningColor))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
						ui.Text(func() string {
							if it.SessionName != "" {
								return it.SessionName
							}
							return it.SessionID
						}).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(it.Reason).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.Ellipsis("…"))
					})
				})
			})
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
						if !grouped || visible > 0 {
							a.sectionHeader(func() string {
								return fmt.Sprintf("Sessions (%d)", visible)
							}, a.phoneNewSessionButton)
						}
						for _, si := range a.sessions.Peek() {
							if grouped && a.workspaceForCwd(si.Cwd) != nil {
								continue
							}
							a.sessionRow(si)
						}
					})
				})
			})
		})
	})
}

// workspacesSection renders the persisted workspace folder groups and
// their matching sessions.
func (a *App) workspacesSection() {
	ui.DynamicOn(a.hostKey.Get, func(_ string) {
		ui.DynamicOn(a.workspacesVer.Get, func(_ int) {
			ui.DynamicOn(a.sessionsVer.Get, func(_ int) {
				ws := a.workspaceList()
				if len(ws) == 0 {
					ui.Text(T("No workspace folders yet. Add one to group sessions.")).Style(smallMuted)
					return
				}
				owned := make([][]protocol.SessionInfo, len(ws))
				for _, si := range a.sessions.Peek() {
					if i := workspaceOwner(ws, si.Cwd); i >= 0 {
						owned[i] = append(owned[i], si)
					}
				}
				for i, w := range ws {
					a.workspaceGroup(w, owned[i])
				}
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Height(a.densitySize(36, 32)),
			s.Padding(0, 4), s.Radius(8), s.Hover(s.Background(hoverColor)), microMotion()).Group().Children(func() {
			ui.ButtonBase().Label(Tf("Workspace: %s", name)).Style(s.Of(ghostStyle,
				s.Grow(1), s.Justify(s.Start), s.Padding(0, 4), s.Height(30), s.MinWidth(0))).
				OnClick(func() { a.toggleWorkspaceCollapsed(w) }).Children(func() {
				ui.Dynamic(func() {
					if w.Collapsed {
						ui.Icon(iconChevronRight12).Style(s.Width(12), s.Height(12))
					} else {
						ui.Icon(iconChevronDown12).Style(s.Width(12), s.Height(12))
					}
				})
				ui.Icon(iconFolder).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
					if w.Pinned {
						ui.Icon(iconCheck).Style(s.Width(10), s.Height(10), s.TextColor(s.Palette.Accent))
					}
					ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium),
						s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(meta).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Ellipsis("…"))
				})
			})
			ui.Row().Style(s.Gap(2), s.Align(s.Center)).Group().Children(func() {
				ui.Row().Style(s.Of(s.Gap(2), s.Align(s.Center), groupActionsStyle())).Children(func() {
					pinLabel := Tf("Pin workspace %s", name)
					pinText := T("Pin")
					if w.Pinned {
						pinLabel = Tf("Unpin workspace %s", name)
						pinText = T("Unpin")
					}
					ghostPillButtonNamed(pinLabel, pinText).OnClick(func() { a.toggleWorkspacePinned(w) })
					ghostPillButtonNamed(Tf("Open workspace %s in external app", name), T("Open in")).
						OnClick(func() { a.openWorkspaceIn(w) })
					iconButton(iconEdit, Tf("Rename workspace %s", name)).Tooltip(T("Rename workspace")).
						OnClick(func() { a.openRenameWorkspace(w) })
				})
				iconButton(iconPlus, Tf("New session in %s", name)).Tooltip(T("New session here")).
					OnClick(func() {
						a.openNewSessionDialogAt(w.Path)
					})
				iconButton(iconClose, Tf("Close workspace %s", name)).Tooltip(T("Remove workspace group")).
					OnClick(func() { a.removeWorkspace(w) })
			})
		})
		if w.Collapsed {
			return
		}
		for _, si := range sessions {
			a.sessionRow(si)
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

// sessionRow is one sidebar session entry: status dot, title, branch /
// status line, agent badge, and a hover-revealed × close button. Its
// snapshot is rebuilt only when sessionsVer moves, never per stream
// token.
func (a *App) sessionRow(si protocol.SessionInfo) {
	active := ui.NewMemo(func() bool { return a.activeID.Get() == si.ID })
	info := si
	if th := a.threads[si.ID]; th != nil {
		info = th.Info
	}
	title := sessionTitle(info)
	subtitle := func() string {
		if a.showBranchStatus != nil && !a.showBranchStatus.Get() {
			return ""
		}
		s := statusLabel(info.Status)
		if info.Branch != "" {
			s = info.Branch + " · " + s
		}
		return s
	}
	mark := iconDot
	markColor := s.TextColor(s.Palette.TextMuted)
	switch info.Status {
	case protocol.StatusRunning:
		markColor = s.TextColor(warningColor)
	case protocol.StatusNeedsYou:
		mark, markColor = iconBell, s.TextColor(dangerColor)
	case protocol.StatusDone:
		markColor = s.TextColor(successColor)
	case protocol.StatusError:
		markColor = s.TextColor(dangerColor)
	}
	ui.Row().Style(s.Dynamic(func() s.Attr {
		base := s.Of(s.Gap(7), s.Align(s.Center), s.Padding(0, 6), s.Height(a.densitySize(42, 36)),
			s.Radius(8), s.Hover(s.Background(hoverColor)), microMotion())
		if active.Get() {
			return s.Of(base, s.Background(accentSoftColor), s.Shadow(shadowSoft))
		}
		return base
	})).Group().OnClick(func() { a.selectSession(si.ID) }).
		Label("Session: " + title).Children(func() {
		ui.Icon(mark).Style(s.Width(12), s.Height(12), markColor)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if active.Get() {
						return s.FontWeight(s.Medium)
					}
					return s.Attr{}
				}))
			ui.Show(func() bool {
				return a.showBranchStatus == nil || a.showBranchStatus.Get()
			}, func() {
				ui.Text(subtitle()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"))
			})
		})
		ui.Text(a.agentBadge(info.Agent)).Style(neutralBadge(), s.Font("monospace"))
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Dynamic(groupActionsStyle)).Children(func() {
			verb := sessionDismissVerb(info)
			iconButton(iconClose, verb+": "+title).
				Tooltip(verb).OnClick(func() { a.requestStopAgent(si.ID) })
		})
	})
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
