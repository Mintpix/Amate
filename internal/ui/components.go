package ui

import (
	"fmt"
	"net/url"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/mobile"
)

var (
	fillStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	muted      = s.TextColor(s.Palette.TextMuted)
	smallMuted = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	cardStyle  = s.Of(s.Padding(8), s.Radius(8), s.Background(s.Palette.Surface), s.Gap(4))
	// toolOutStyle: dark mono output inside a tool card.
	toolOutStyle = s.Of(s.Font("monospace"), s.FontSize(11), s.Padding(6, 8), s.Radius(6),
		s.Background(deepTerminalBg), s.TextColor(terminalFg))

	// Condr geometry: the 36 DIP title bar, 44 DIP phone bar, 40 DIP
	// icon rail, and the 28 DIP pane headers (viewer_header).
	titleBarStyle = s.Of(s.Width(s.Fill), s.Height(36), s.Align(s.Center),
		s.Gap(6), s.Padding(0, 8),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	narrowBarStyle = s.Of(s.Width(s.Fill), s.Height(44), s.Align(s.Center),
		s.Gap(4), s.Padding(0, 6),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	railStyle = s.Of(s.Width(40), s.Height(s.Fill), s.Align(s.Center),
		s.Gap(4), s.Padding(2, 0),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor))
	// iconBtn: a 28x28 ghost icon button, hover/selected as list rows.
	iconBtnStyle = s.Of(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))
	iconBtnActive = s.Of(iconBtnStyle, s.Background(selectedColor), s.TextColor(s.Palette.Text))
	// iconBtnNarrow: the phone bar's denser variant, 24 DIP target.
	iconBtnNarrow = s.Of(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(6), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)))
	// paneHeader: the 28 DIP viewer header every inspector shares.
	paneHeaderStyle = s.Of(s.Width(s.Fill), s.Height(28), s.Align(s.Center),
		s.Gap(8), s.Padding(0, 8),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	chromeFill = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(chromeColor))
)

// iconButton makes a ghost icon-only button with an accessible label.
func iconButton(ic *ui.SVG, label string) ui.Element {
	return ui.Button("").Label(label).Style(iconBtnStyle).Children(func() {
		ui.Icon(ic).Style(s.Width(16), s.Height(16))
	})
}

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

// --- Condr window chrome -------------------------------------------------

// titleBar is the 36 DIP Condr control bar: sidebar toggle, session
// title + branch, Chat|Terminal toggle, connection capsule, New
// session, inspector toggle and close-session.
func (a *App) titleBar() {
	ui.Row().Style(titleBarStyle).Label("Title bar").Children(func() {
		ui.Button("").Label("Toggle sidebar").Style(iconBtnStyle).Tooltip("Toggle sidebar").
			OnClick(func() { a.leftOpen.Set(!a.leftOpen.Peek()) }).Children(func() {
			ui.Dynamic(func() {
				if a.leftOpen.Get() {
					ui.Icon(iconPanelLeftClose).Style(s.Width(16), s.Height(16))
					return
				}
				ui.Icon(iconPanelLeftOpen).Style(s.Width(16), s.Height(16))
			})
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			ui.Text(func() string { return a.activeTitle() }).
				Style(s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
			ui.Show(func() bool {
				a.threadsVer.Get()
				th := a.activeThread()
				return th != nil && th.Info.Branch != ""
			}, func() {
				ui.Text(func() string {
					a.threadsVer.Get()
					th := a.activeThread()
					if th == nil {
						return ""
					}
					return th.Info.Branch
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Padding(1, 6), s.Radius(4), s.Background(selectedColor))
			})
		})
		ui.Spacer()
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				return
			}
			ws := a.terminalWorkspace(id)
			a.modeSegment(ws)
		})
		a.connCapsule()
		iconButton(iconPlus, "New session").Tooltip("New session").
			OnClick(func() { a.newSessDlg.Set(true) })
		ui.Button("").Label("Toggle inspector").Style(s.Dynamic(func() s.Attr {
			if a.inspector.Get() != paneNone {
				return iconBtnActive
			}
			return iconBtnStyle
		})).Disabled(func() bool { return a.activeID.Get() == "" }).Tooltip("Toggle inspector").OnClick(func() {
			if a.inspector.Peek() == paneNone {
				a.openPane(paneGit)
				return
			}
			a.inspector.Set(paneNone)
		}).Children(func() {
			ui.Icon(iconPanelRight).Style(s.Width(16), s.Height(16))
		})
		ui.Show(func() bool { return a.activeID.Get() != "" }, func() {
			iconButton(iconClose, "✕").Tooltip("Close session").
				OnClick(func() { a.deleteSession(a.activeID.Peek()) })
		})
	})
}

// modeSegment is the refined Chat | Terminal toggle bound to the
// session's terminal workspace.
func (a *App) modeSegment(ws *TerminalWorkspace) {
	seg := func(label string, mode int) {
		ui.Button(label).Style(s.Dynamic(func() s.Attr {
			base := s.Of(s.Padding(3, 10), s.Radius(6), s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
				s.Hover(s.Background(hoverColor)))
			if ws.Mode.Get() == mode {
				return s.Of(base, s.Background(selectedColor), s.TextColor(s.Palette.Text))
			}
			return base
		})).OnClick(func() { a.SetTerminalMode(a.activeID.Peek(), mode) })
	}
	ui.Row().Style(s.Gap(2), s.Padding(2), s.Radius(8), s.Align(s.Center),
		s.Background(chromeColor),
		s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		seg("Chat", 0)
		seg("Terminal", 1)
	})
}

// connCapsule is the daemon connection pill: status dot + host, click
// opens the Connect dialog. The host follows the committed endpoint
// (endpointIn), never the URL's userinfo or query.
func (a *App) connCapsule() {
	ui.Button("").Label("Daemon connection").Style(s.Of(
		s.Padding(3, 8), s.Radius(6), s.Gap(6), s.Align(s.Center),
		s.Hover(s.Background(hoverColor)))).Tooltip(func() string {
		if a.online.Get() {
			return "Connected: " + connHost(a.endpointIn.Get())
		}
		return "Daemon connection"
	}).OnClick(func() { a.connectDlg.Set(true) }).Children(func() {
		ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
			if a.online.Get() {
				return s.TextColor(successColor)
			}
			return s.TextColor(s.Palette.TextMuted)
		}))
		ui.Text(func() string { return connHost(a.endpointIn.Get()) }).
			Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(160))
	})
}

// connHost shortens a daemon URL to host[:port] for display, dropping
// any scheme, userinfo, path or query. Unparsable or empty input
// shows a safe placeholder, never the raw URL.
func connHost(rawurl string) string {
	u := strings.TrimSpace(rawurl)
	if u == "" {
		return "daemon"
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Hostname() == "" {
		return "daemon"
	}
	host := parsed.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + portSuffix(parsed.Port())
}

func portSuffix(p string) string {
	if p == "" {
		return ""
	}
	return ":" + p
}

// sidebarPane is the left column's surface.
func (a *App) sidebarPane() {
	ui.Column().Style(chromeFill).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4)).Children(a.sidebarContent)
		})
		a.sidebarFooter()
	})
}

// workspacePane is the center column: chat or terminal workspace.
func (a *App) workspacePane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0),
		s.Background(s.Palette.Background)).Children(func() {
		a.chatPane()
	})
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
			ui.Text(func() string { return a.paneMeta(a.inspector.Get()) }).
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			iconButton(iconRefresh, "Reload pane").Tooltip("Reload").
				OnClick(func() { a.loadPane(a.inspector.Peek()) })
			iconButton(iconClose, "Close pane").Tooltip("Close").
				OnClick(func() { a.inspector.Set(paneNone) })
		})
		ui.ScrollView().Style(s.Grow(1), s.Padding(10)).Children(func() {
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

// iconRail is the fixed 40 DIP strip at the window's right edge.
func (a *App) iconRail() {
	ui.Column().Style(railStyle, s.NoShrink(true)).Label("Inspector rail").Children(func() {
		for _, p := range []inspectorPane{paneFiles, paneGit, paneDiff, paneBrief} {
			pane := p
			ui.Button("").Label(paneLabel(pane)).Style(s.Dynamic(func() s.Attr {
				if a.inspector.Get() == pane {
					return iconBtnActive
				}
				return iconBtnStyle
			})).Disabled(func() bool { return a.activeID.Get() == "" }).
				Tooltip(paneLabel(pane)).OnClick(func() { a.openPane(pane) }).Children(func() {
				ui.Icon(paneIcon(pane)).Style(s.Width(16), s.Height(16))
			})
		}
		ui.Dynamic(func() {
			a.threadsVer.Get()
			th := a.activeThread()
			if th == nil || th.Info.Agent != protocol.AgentAgy {
				return
			}
			ui.Button("").Label("PTY").Style(s.Dynamic(func() s.Attr {
				if a.inspector.Get() == panePTY {
					return iconBtnActive
				}
				return iconBtnStyle
			})).Tooltip("PTY").OnClick(func() { a.openPane(panePTY) }).Children(func() {
				ui.Icon(iconPty).Style(s.Width(16), s.Height(16))
			})
		})
	})
}

// sidebarFooter is the compact bottom strip: theme toggle + status.
func (a *App) sidebarFooter() {
	ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Gap(4),
		s.Padding(0, 6),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
		ui.Button("").Label("Toggle theme").Style(iconBtnStyle).Tooltip("Toggle theme").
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
			if a.online.Get() {
				return "online"
			}
			return "offline"
		}).Style(s.FontSize(11), s.Dynamic(func() s.Attr {
			if a.online.Get() {
				return s.TextColor(successColor)
			}
			return s.TextColor(s.Palette.TextMuted)
		}))
	})
}

// --- dialogs --------------------------------------------------------------

func (a *App) connectDialog() {
	ui.Dialog(a.connectDlg, func(panel ui.Element) {
		panel.Label("Connect").Style(s.Background(popoverColor))
		ui.Text("Connect to amated").Style(s.FontWeight(s.Bold))
		ui.TextInput(a.daemonURLIn).Placeholder("Daemon URL").Label("Daemon URL")
		ui.TextInput(a.tokenIn).Placeholder("Token (optional)").Password(true).Label("Token")
		ui.Show(func() bool { return a.connErr.Get() != "" }, func() {
			ui.Text(a.connErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Clear").OnClick(func() {
				a.daemonURLIn.Set("")
				a.tokenIn.Set("")
			})
			ui.PrimaryButton("Connect").OnClick(func() {
				a.Connect()
				a.connectDlg.Set(false)
			})
		})
	})
}

func (a *App) newSessionDialog() {
	ui.Dialog(a.newSessDlg, func(panel ui.Element) {
		panel.Label("New session").Style(s.Background(popoverColor))
		ui.Text("New session").Style(s.FontWeight(s.Bold))
		ui.TextInput(a.cwdIn).Placeholder("Working directory (optional)").Label("Working directory")
		ui.Segmented(a.agentSel, "pi", "agy").Label("Agent")
		ui.Switch(a.manualAppr, "Manual approvals")
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { a.newSessDlg.Set(false) })
			ui.PrimaryButton("Create session").OnClick(func() {
				a.newSessDlg.Set(false)
				a.createSession()
			})
		})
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

func (a *App) sidebarContent() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		// Compact top bar: connection status + connect/new icons.
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(32)).Children(func() {
			ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
				if a.online.Get() {
					return s.TextColor(successColor)
				}
				return s.TextColor(s.Palette.TextMuted)
			}))
			ui.Text(func() string { return connHost(a.endpointIn.Get()) }).
				Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			iconButton(iconPlug, "Connect to daemon").Tooltip("Connect to daemon").
				OnClick(func() { a.connectDlg.Set(true) })
			iconButton(iconPlus, "New session").Tooltip("New session").
				OnClick(func() { a.newSessDlg.Set(true) })
			iconButton(iconRefresh, "Refresh").Tooltip("Refresh").
				OnClick(a.refreshActive)
		})
		ui.Show(func() bool { return a.connErr.Get() != "" }, func() {
			ui.Text(a.connErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Show(func() bool { return a.sessionsErr.Get() != "" }, func() {
			ui.Text(a.sessionsErr).Style(smallMuted)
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
			iconButton(iconPlus, "New session").Tooltip("New session").
				OnClick(func() { a.newSessDlg.Set(true) })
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
					s.TextColor(s.Palette.TextMuted), s.Font("monospace"))
			})
		})
	})
}

func (a *App) chatBody() {
	ui.DynamicOn(a.activeID.Get, func(id string) {
		if id == "" {
			// Empty state: a centered raised card with the primary
			// actions, as Condr's welcome pane.
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Align(s.Center), s.Gap(10), s.Padding(24), s.Radius(10),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Text("Connect to amated, then choose or create a session.").Style(muted)
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.PrimaryButton("Connect").OnClick(func() { a.connectDlg.Set(true) })
						ui.Show(func() bool { return a.online.Get() }, func() {
							ui.Button("New session").OnClick(func() { a.newSessDlg.Set(true) })
						})
					})
				})
			})
			return
		}
		tv := a.threadView(id)
		ui.Column().Style(fillStyle).Children(func() {
			ui.ScrollView().Style(s.Grow(1)).FollowEnd().Children(func() {
				// Comfortable centered reading column, max 820 DIPs.
				ui.Column().Style(s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.MaxWidth(820), s.Width(s.Fill), s.Padding(10), s.Gap(8)).Children(func() {
						ui.Show(func() bool { return len(tv.Rows.Get()) == 0 }, func() {
							ui.Text("No messages yet. Send a prompt below.").Style(muted)
						}, func() {
							ui.For(tv.Rows, func(r *ChatRow) string { return r.ID }, func(r *ChatRow) {
								a.chatRow(r)
							})
						})
					})
				})
			})
			ui.For(tv.Pending, func(req *protocol.ApprovalRequest) string { return req.ID }, func(req *protocol.ApprovalRequest) {
				a.approvalBar(req)
			})
			a.composerBar()
		})
	})
}

func (a *App) chatRow(r *ChatRow) {
	switch r.Kind {
	case KindUser:
		// Raised bubble with a hairline border — not a solid accent.
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Text(r.Text).Selectable().Style(s.Padding(7, 12), s.Radius(10),
				s.Background(raisedColor),
				s.BorderWidth(1), s.BorderColor(borderColor))
		})
	case KindAssistant:
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
			done := ui.NewMemo(func() bool { return !r.Streaming.Get() })
			markdown.Stream(r.Text, done, &a.md)
		})
	case KindThinking:
		// Low-key left hairline + fold chevron; no card chrome.
		ui.Column().Style(s.Gap(2),
			s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor),
			s.Padding(2, 0, 2, 8)).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) }).Children(func() {
			ui.Text(func() string {
				if r.Expanded.Get() {
					return "▾ Thinking"
				}
				return "▸ Thinking"
			}).Style(s.FontSize(11), s.FontWeight(s.Semibold), muted)
			ui.Show(r.Expanded, func() {
				ui.Text(r.Text).Style(s.FontSize(12), muted)
			})
		})
	case KindTool:
		// Compact tool card: status glyph, mono name, arg preview,
		// Raw toggle and a fold button; expanded output is dark mono.
		ui.Column().Style(cardStyle, s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(func() *ui.SVG {
					if r.IsError.Get() {
						return iconAlert
					}
					if r.Done.Get() {
						return iconCheck
					}
					return iconDot
				}).Style(s.Width(12), s.Height(12), s.Dynamic(func() s.Attr {
					if r.IsError.Get() {
						return s.TextColor(dangerColor)
					}
					if r.Done.Get() {
						return s.TextColor(successColor)
					}
					return s.TextColor(warningColor)
				}))
				ui.Text(func() string {
					if n := r.ToolName.Get(); n != "" {
						return n
					}
					return "tool"
				}).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Semibold))
				ui.Text(r.ToolArgs).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				ui.Button(func() string {
					if r.Expanded.Get() {
						return "Hide"
					}
					return "Show"
				}).OnClick(func() { r.Expanded.Set(!r.Expanded.Get()) })
			})
			ui.Show(r.Expanded, func() {
				ui.Text(r.ToolArgs).Selectable().Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(s.Palette.TextMuted))
				ui.Show(r.ShowRaw, func() {
					ui.Text(r.Raw).Selectable().Style(toolOutStyle)
				}, func() {
					ui.Text(r.ToolResult).Selectable().Style(toolOutStyle)
				})
				ui.Button("Raw").OnClick(func() { r.ShowRaw.Set(!r.ShowRaw.Get()) })
			})
		})
	case KindError:
		ui.Text(r.Text).Style(s.Padding(7, 10), s.Radius(8), s.Gap(0),
			s.BorderWidth(s.Pad(0, 0, 0, 2)), s.BorderColor(dangerColor),
			s.Background(raisedColor), s.TextColor(dangerColor))
	default:
		ui.Text(r.Text).Style(smallMuted)
	}
}

func (a *App) approvalBar(req *protocol.ApprovalRequest) {
	// Centered with the reading column; an amber left stripe marks it.
	ui.Column().Style(s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.MaxWidth(820), s.Width(s.Fill), s.Radius(8),
			s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Overflow(s.Clip)).Children(func() {
			ui.Box().Style(s.Width(3), s.Height(s.Fill), s.Background(warningColor))
			ui.Column().Style(s.Padding(10), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					title := req.Title
					if title == "" {
						title = "Approval needed"
					}
					return title
				}).Style(s.FontWeight(s.Bold))
				ui.Text(req.Message).Style(smallMuted)
				switch req.Kind {
				case protocol.ApprovalSelect:
					ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
						for _, opt := range req.Options {
							value := opt
							ui.Button(opt).OnClick(func() {
								a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: value})
							})
						}
					})
					ui.Button("Cancel").OnClick(func() {
						a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
					})
				case protocol.ApprovalInput, protocol.ApprovalEditor:
					sig := a.approvalSignal(req.ID)
					in := ui.TextInput(sig).Placeholder("Answer")
					in.OnSubmit(func() {
						a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: sig.Peek()})
					})
					in.Label("Approval answer")
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.PrimaryButton("Submit").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true, Value: sig.Peek()})
						})
						ui.Button("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				default:
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.PrimaryButton("Allow").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
						})
						ui.Button("Deny").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: false, Reason: "denied"})
						})
						ui.Button("Cancel").OnClick(func() {
							a.resolveApproval(req, protocol.ResolveApprovalRequest{Cancelled: true})
						})
					})
				}
			})
		})
	})
}

func (a *App) composerBar() {
	// Floating rounded bar, centered with the reading column: raised
	// fill, input border, FocusWithin focus ring, icon buttons.
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.MaxWidth(820), s.Width(s.Fill), s.Margin(8, 10, 10, 10),
			s.Padding(4, 4, 4, 10), s.Gap(4), s.Align(s.Center), s.Radius(10),
			s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(inputBorderColor),
			s.FocusWithin(s.BorderColor(s.Palette.Focus))).Children(func() {
			in := ui.TextInput(a.composer).Placeholder("Message")
			in.OnSubmit(a.sendPrompt)
			in.Label("Message")
			in.Style(s.Grow(1), s.Padding(6, 6))
			ui.Show(func() bool {
				a.threadsVer.Get()
				th := a.activeThread()
				return th != nil && th.Info.Status == protocol.StatusRunning
			}, func() {
				iconButton(iconSquare, "Stop").Tooltip("Stop").OnClick(a.abortActive)
			})
			ui.Button("").Label("Send").Disabled(func() bool {
				return strings.TrimSpace(a.composer.Get()) == ""
			}).Style(s.Dynamic(func() s.Attr {
				if strings.TrimSpace(a.composer.Get()) == "" {
					return s.Of(iconBtnStyle, s.Opacity(0.45))
				}
				return iconBtnStyle
			})).Tooltip("Send").OnClick(a.sendPrompt).Children(func() {
				ui.Icon(iconSend).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
					if strings.TrimSpace(a.composer.Get()) == "" {
						return s.TextColor(s.Palette.TextMuted)
					}
					return s.TextColor(s.Palette.Accent)
				}))
			})
		})
	})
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
		ui.Text("Choose Diff, Git, Files, Brief or PTY.").Style(muted)
	}
}

func (a *App) diffInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Show(func() bool { return tv.PaneErr.Get() != "" }, func() {
		ui.Text(tv.PaneErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	ui.Show(func() bool { return tv.Diff.Get() == nil }, func() {
		ui.Text("Loading diff…").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			d := tv.Diff.Get()
			if d == nil {
				return
			}
			ui.Text("Workspace diff").Style(s.FontWeight(s.Semibold))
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
							ui.Button(func() string {
								if open.Get() {
									return "Hide"
								}
								return "Show"
							}).OnClick(func() { open.Set(!open.Get()) })
						})
						ui.Show(open, func() {
							a.patchView(file.Patch, 240)
						})
					})
				}
				if len(d.Files) == 0 {
					ui.Text("Working tree clean").Style(muted)
				}
			})
		})
	})
}

func (a *App) briefInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Show(func() bool { return tv.Brief.Get() == nil }, func() {
		ui.Text("No brief for this session.").Style(muted)
	}, func() {
		ui.Dynamic(func() {
			b := tv.Brief.Get()
			if b == nil {
				return
			}
			ui.Text(b.Goal).Style(smallMuted)
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				markdown.View(b.PlanMarkdown, &a.md)
			})
			if len(b.AcceptanceCriteria) > 0 {
				ui.Text("Acceptance").Style(gitSectionStyle)
				for i, c := range b.AcceptanceCriteria {
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.Icon(iconCheck).Style(s.Width(12), s.Height(12),
							s.TextColor(successColor))
						ui.Textf("%d. %s", i+1, c).Style(s.FontSize(12), s.Grow(1))
					})
				}
			}
		})
	})
}

func (a *App) ptyInspector() {
	tv := a.threadView(a.activeID.Peek())
	ui.Show(func() bool { return tv.SnapErr.Get() != "" }, func() {
		ui.Text(tv.SnapErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	// Dark mono snapshot surface, as the terminal workspace.
	ui.ScrollView().Style(s.Grow(1), s.Padding(6), s.Radius(8),
		s.Background(deepTerminalBg)).Children(func() {
		ui.Text(tv.Snapshot).Selectable().Style(s.Font("monospace"), s.FontSize(11),
			s.TextColor(terminalFg))
	})
	ui.Row().Style(s.Gap(4), s.Overflow(s.ScrollX), s.Padding(4, 0, 0, 0)).Children(func() {
		for _, key := range []string{"Enter", "Esc", "y", "n", "1", "2", "Ctrl-C"} {
			k := key
			ui.Button(k).OnClick(func() { a.sendKeys(k) })
		}
	})
}

func mobileDrawer(a *App) {
	mobile.Drawer(a.drawerOpen, mobile.DrawerOptions{}, func() {
		ui.Column().Style(fillStyle, s.Background(chromeColor)).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(6)).Children(a.sidebarContent)
			})
			a.sidebarFooter()
		})
	})
}

func mobileSheet(a *App) {
	mobile.Sheet(a.sheetOpen, mobile.SheetOptions{Detents: []float32{0.9}, Label: "Inspector"}, func() {
		ui.Column().Style(fillStyle, s.Background(popoverColor)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(8), s.Height(36),
				s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
				// Pane chooser: the rail's phone counterpart.
				for _, p := range []inspectorPane{paneFiles, paneGit, paneDiff, paneBrief} {
					pane := p
					ui.Button("").Label(paneLabel(pane)).Style(s.Dynamic(func() s.Attr {
						if a.sheetPane.Get() == pane {
							return iconBtnActive
						}
						return iconBtnStyle
					})).Tooltip(paneLabel(pane)).OnClick(func() { a.openSheet(pane) }).Children(func() {
						ui.Icon(paneIcon(pane)).Style(s.Width(16), s.Height(16))
					})
				}
				ui.Dynamic(func() {
					a.threadsVer.Get()
					th := a.activeThread()
					if th == nil || th.Info.Agent != protocol.AgentAgy {
						return
					}
					ui.Button("").Label("PTY").Style(s.Dynamic(func() s.Attr {
						if a.sheetPane.Get() == panePTY {
							return iconBtnActive
						}
						return iconBtnStyle
					})).Tooltip("PTY").OnClick(func() { a.openSheet(panePTY) }).Children(func() {
						ui.Icon(iconPty).Style(s.Width(16), s.Height(16))
					})
				})
				ui.Spacer()
				// Shared reload entry, as the wide viewer header's.
				iconButton(iconRefresh, "Reload pane").Tooltip("Reload").
					OnClick(func() { a.loadPane(a.sheetPane.Peek()) })
				iconButton(iconClose, "Close").Tooltip("Close").
					OnClick(func() { a.sheetOpen.Set(false) })
			})
			ui.ScrollView().Style(s.Grow(1), s.Padding(10)).Children(func() {
				ui.DynamicOn(a.activeID.Get, func(id string) {
					if id == "" {
						return
					}
					ui.DynamicOn(a.sheetPane.Get, func(p inspectorPane) { a.inspectorView(p) })
				})
			})
		})
	})
}
