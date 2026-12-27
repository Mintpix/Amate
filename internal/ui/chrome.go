// Window chrome: shared styles, icon buttons, title bar, layout
// switching, and per-session title helpers.
package ui

import (
	"fmt"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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

// iconButton makes a ghost icon-only button with an accessible label.
func iconButton(ic *ui.SVG, label string) ui.Element {
	return ui.Button("").Label(label).Style(iconBtnStyle).Children(func() {
		ui.Icon(ic).Style(s.Width(16), s.Height(16))
	})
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

// --- view ---

// View is the window's view. It runs once; everything that changes is
// bound to a signal.
func (a *App) View() {
	c := ui.Current()
	a.ctx = c
	// The Condr-derived themes; the mode toggle swaps them live.
	ui.Watch(a.darkMode.Get, func(dark, _ bool) {
		if dark {
			c.SetTheme(condrDarkTheme())
		} else {
			c.SetTheme(condrLightTheme())
		}
	})
	a.startOnce.Do(func() { c.Post(a.Start) })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Background(s.Palette.Background), s.TextColor(s.Palette.Text)).Children(func() {
		ui.Show(func() bool { return Wide(c.Size().Get().Width) }, a.wideView, a.narrowView)
	})
	a.connectDialog()
	a.newSessionDialog()
}

func (a *App) wideView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.titleBar()
		// Center row: draggable/collapsible sidebar, workspace,
		// inspector measured on the second pane, then the fixed
		// 40 DIP icon rail (which stays when the pane is collapsed).
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			inner := ui.Split(a.inspWidth,
				func() {
					ui.Split(a.sidebarWidth, a.sidebarPane, a.workspacePane).
						Collapsed(func() bool { return !a.leftOpen.Get() }).
						Reset(240).Label("Sidebar width").
						Limits(ui.SplitLimits{FirstMin: 180, FirstMax: 360,
							// 240 DIPs is the measured composer minimum (input
							// + Stop + Send).
							SecondMin: 240}).Style(s.Width(s.Fill), s.Height(s.Fill))
				},
				a.inspectorPane,
			)
			inner.Second().Collapsed(func() bool { return a.inspector.Get() == paneNone }).
				Reset(320).Label("Inspector width").
				Limits(ui.SplitLimits{
					// First keeps 421 = sidebar 180 + divider 1 + workspace
					// 240, so at 720 DIPs of window the panes measure
					// 180 + 240 + ~258 + rail 40.
					FirstMin: 421, SecondMin: 220, SecondMax: 480}).
				Style(s.Width(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
			a.iconRail()
		})
	})
}

func (a *App) narrowView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.narrowTopBar()
		ui.Box().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.chatPane()
		})
	})
	mobileDrawer(a)
	mobileSheet(a)
}

// narrowTopBar is the phone chrome: a single 44 DIP bar — drawer,
// title, needs-you badge, Chat|Terminal, connection, inspector entry
// (which opens the sheet's pane chooser) and close-session.
func (a *App) narrowTopBar() {
	ui.Row().Style(narrowBarStyle).Children(func() {
		narrowBarButton(iconMenu, "☰").Tooltip("Menu").
			OnClick(func() { a.drawerOpen.Set(true) })
		ui.Text(func() string { return a.activeTitle() }).Style(
			s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		ui.Show(func() bool { return len(a.needsYou.Get()) > 0 }, func() {
			ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
				ui.Icon(iconBell).Style(s.Width(12), s.Height(12), s.TextColor(warningColor))
				ui.Textf("%d", ui.NewMemo(func() int { return len(a.needsYou.Get()) })).
					Style(s.TextColor(dangerColor), s.FontSize(12))
			})
		})
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				return
			}
			a.modeSegment(a.terminalWorkspace(id))
		})
		a.connCapsule()
		narrowBarButton(iconPanelRight, "Inspector").Tooltip("Inspector").
			Disabled(func() bool { return a.activeID.Get() == "" }).
			OnClick(func() { a.openSheet(a.sheetPaneOr(paneGit)) })
		ui.Show(func() bool { return a.activeID.Get() != "" }, func() {
			narrowBarButton(iconClose, "✕").Tooltip("Close session").
				OnClick(func() { a.deleteSession(a.activeID.Peek()) })
		})
	})
}

// narrowBarButton is the phone top bar's denser icon button: a 24 DIP
// target, so all controls fit inside a 390 DIP window.
func narrowBarButton(ic *ui.SVG, label string) ui.Element {
	return ui.Button("").Label(label).Style(iconBtnNarrow).Children(func() {
		ui.Icon(ic).Style(s.Width(15), s.Height(15))
	})
}

// sheetPaneOr returns the pane the inspector entry opens: the last
// shown one, or a default.
func (a *App) sheetPaneOr(def inspectorPane) inspectorPane {
	if p := a.sheetPane.Peek(); p != paneNone {
		return p
	}
	return def
}

func (a *App) chatPane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				a.chatBody()
				return
			}
			ws := a.terminalWorkspace(id)
			ui.DynamicOn(ws.Mode.Get, func(mode int) {
				if mode == 1 {
					a.terminalBody()
					return
				}
				a.chatBody()
			})
		})
	})
}

func (a *App) activeTitle() string {
	a.threadsVer.Get()
	id := a.activeID.Get()
	if id == "" {
		return "Amate"
	}
	th := a.threads[id]
	if th == nil {
		return id
	}
	return sessionTitle(th.Info)
}

func sessionTitle(info protocol.SessionInfo) string {
	if info.Name != "" {
		return info.Name
	}
	if info.ID != "" {
		return fmt.Sprintf("%s @ %s", info.Agent, info.ID)
	}
	return "session"
}

func (a *App) agentBadge(k protocol.AgentKind) string {
	if k == protocol.AgentAgy {
		return "[agy]"
	}
	return "[pi]"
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
