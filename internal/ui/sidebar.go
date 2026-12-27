// Left sidebar: session list, needs-you section, icon rail, footer.
package ui

import (
	"fmt"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarPane is the left column's surface.
func (a *App) sidebarPane() {
	ui.Column().Style(chromeFill).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4)).Children(a.sidebarContent)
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
	ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Align(s.Center), s.Gap(4),
		s.Padding(0, 6),
		s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
		iconButton(iconSettings, "Settings").Tooltip("Settings").
			OnClick(func() { a.openSettings(0) })
		ui.ButtonBase().Label("Toggle theme").Style(ghostIconStyle).Tooltip("Toggle theme").
			OnClick(func() { a.darkMode.Set(!a.darkMode.Peek()) }).Children(func() {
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
				return "online"
			case "offline":
				return "offline"
			case "connecting":
				return "connecting"
			default:
				return "setup"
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

// sectionHeader is a Condr sidebar section heading: xs semibold at
// 70% opacity with a trailing action.
func (a *App) sectionHeader(label func() string, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Align(s.Center),
		s.Padding(0, 4), s.Gap(4)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Semibold),
			s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
		if trailing != nil {
			trailing()
		}
	})
}

// sidebarHostArea renders the Host section: one merged clickable row
// when Local is the active connection, otherwise the current host row
// plus a pinned Local switch row on desktop. The New-session entry
// lives on the Sessions section header (phone drawer only) — no
// duplicate here. The sidebar never prints raw dial errors.
func (a *App) sidebarHostArea() {
	localActive := func() bool { return a.localAvailable() && a.isConnectedURL(a.localURL) }
	ui.Show(localActive, func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(32)).Children(func() {
			ui.ButtonBase().Label("Local host: " + localHostName).OnClick(a.connectLocal).
				Style(s.Of(ghostStyle, s.Grow(1), s.Justify(s.Start), s.Padding(0, 4), s.Height(30))).Children(func() {
				ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.TextColor(successColor))
				ui.Text(localHostName).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			iconButton(iconPlug, "Connect to daemon").Tooltip("Connect to daemon").
				OnClick(func() { a.connectDlg.Set(true) })
			iconButton(iconRefresh, "Refresh").Tooltip("Refresh").OnClick(a.refreshActive)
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
				return "No host"
			}).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			iconButton(iconPlug, "Connect to daemon").Tooltip("Connect to daemon").
				OnClick(func() { a.connectDlg.Set(true) })
			iconButton(iconRefresh, "Refresh").Tooltip("Refresh").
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		a.sidebarHostArea()
		ui.Show(func() bool { return a.sessionsErr.Get() != "" }, func() {
			ui.Text("Session refresh failed").Style(smallMuted)
		})

		// Needs you, only while it holds anything.
		ui.Show(func() bool { return len(a.needsYou.Get()) > 0 }, func() {
			a.sectionHeader(func() string {
				return fmt.Sprintf("Needs you (%d)", len(a.needsYou.Get()))
			}, func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center),
					s.Padding(1, 6), s.Radius(6), s.Background(warningColor)).Children(func() {
					ui.Icon(iconBell).Style(s.Width(10), s.Height(10),
						s.TextColor(s.Palette.AccentText))
					ui.Textf("%d", ui.NewMemo(func() int { return len(a.needsYou.Get()) })).
						Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(s.Palette.AccentText))
				})
			})
			ui.For(a.needsYou, func(it protocol.NeedsYouItem) string { return it.SessionID }, func(it protocol.NeedsYouItem) {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 4), s.Height(30),
					s.Radius(6), s.Hover(s.Background(hoverColor))).
					OnClick(func() { a.selectSession(it.SessionID) }).Children(func() {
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

		a.sectionHeader(func() string {
			return fmt.Sprintf("Sessions (%d)", len(a.sessions.Get()))
		}, func() {
			// On the phone the drawer replaces the title bar, so it keeps
			// its own New-session entry; on wide layouts the title bar's
			// plus is the single entry point.
			c := ui.Current()
			ui.Show(func() bool { return !Wide(c.Size().Get().Width) }, func() {
				iconButton(iconPlus, "New session").Tooltip("New session").
					OnClick(func() { a.newSessDlg.Set(true) })
			})
		})
		ui.For(a.sessions, func(si protocol.SessionInfo) string { return si.ID }, func(si protocol.SessionInfo) {
			active := ui.NewMemo(func() bool { return a.activeID.Get() == si.ID })
			ui.Row().Style(s.Dynamic(func() s.Attr {
				base := s.Of(s.Gap(6), s.Align(s.Center), s.Padding(0, 4), s.Height(40),
					s.Radius(6), s.Hover(s.Background(hoverColor)))
				if active.Get() {
					return s.Of(base, s.Background(selectedColor))
				}
				return base
			})).OnClick(func() { a.selectSession(si.ID) }).
				Label(func() string { return "Session: " + sessionTitle(si) }).Children(func() {
				// Status dot in the session's tone.
				ui.Icon(func() *ui.SVG {
					a.threadsVer.Get()
					st := si.Status
					if th := a.threads[si.ID]; th != nil {
						st = th.Info.Status
					}
					if st == protocol.StatusNeedsYou {
						return iconBell
					}
					return iconDot
				}).Style(s.Width(12), s.Height(12), s.Dynamic(func() s.Attr {
					a.threadsVer.Get()
					st := si.Status
					if th := a.threads[si.ID]; th != nil {
						st = th.Info.Status
					}
					switch st {
					case protocol.StatusRunning:
						return s.TextColor(warningColor)
					case protocol.StatusNeedsYou:
						return s.TextColor(dangerColor)
					case protocol.StatusDone:
						return s.TextColor(successColor)
					case protocol.StatusError:
						return s.TextColor(dangerColor)
					}
					return s.TextColor(s.Palette.TextMuted)
				}))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
					ui.Text(func() string {
						a.threadsVer.Get()
						if th := a.threads[si.ID]; th != nil {
							return sessionTitle(th.Info)
						}
						return sessionTitle(si)
					}).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.Dynamic(func() s.Attr {
						if active.Get() {
							return s.FontWeight(s.Medium)
						}
						return s.Attr{}
					}))
					ui.Text(func() string {
						a.threadsVer.Get()
						info := si
						if th := a.threads[si.ID]; th != nil {
							info = th.Info
						}
						if info.Branch != "" {
							return info.Branch + " · " + string(info.Status)
						}
						return string(info.Status)
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Ellipsis("…"))
				})
				ui.Text(a.agentBadge(si.Agent)).Style(s.FontSize(10),
					s.Font("monospace"), s.TextColor(s.Palette.TextMuted),
					s.Padding(1, 5), s.Radius(4), s.SingleLine(true),
					s.BorderWidth(1), s.BorderColor(borderColor))
			})
		})
	})
}
