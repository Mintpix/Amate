// Window chrome: shared styles, icon buttons, title bar, layout
// switching, and per-session title helpers.
package ui

import (
	"fmt"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	fillStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	muted      = s.TextColor(s.Palette.TextMuted)
	smallMuted = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	cardStyle  = s.Of(s.Padding(10), s.Radius(10), s.Background(raisedColor),
		s.BorderWidth(1), s.BorderColor(borderColor), s.Gap(6))
	// toolOutStyle: dark mono output inside a tool card.
	toolOutStyle = s.Of(s.Font("monospace"), s.FontSize(11), s.Padding(8), s.Radius(8),
		s.Background(deepTerminalBg), s.TextColor(terminalFg))

	// Shell geometry: the 36 DIP title bar, 48 DIP phone bar, 40 DIP
	// icon rail, and the 28 DIP pane headers (viewer_header).
	titleBarStyle = s.Of(s.Width(s.Fill), s.Height(36), s.Align(s.Center),
		s.Gap(6), s.Padding(0, 8),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	narrowBarStyle = s.Of(s.Width(s.Fill), s.Height(48), s.Align(s.Center),
		s.Gap(2), s.Padding(0, 4),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	railStyle = s.Of(s.Width(40), s.Height(s.Fill), s.Align(s.Center),
		s.Gap(4), s.Padding(2, 0),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor))
	// iconBtnStyle / iconBtnActive / iconBtnNarrow alias the ghost
	// primitives (see primitives.go) so existing call sites keep
	// their names; the default ui.Button chrome is gone for good.
	iconBtnStyle  = ghostIconStyle
	iconBtnActive = ghostIconActive
	iconBtnNarrow = ghostIconNarrow
	// paneHeader: the 28 DIP viewer header every inspector shares.
	paneHeaderStyle = s.Of(s.Width(s.Fill), s.Height(28), s.Align(s.Center),
		s.Gap(8), s.Padding(0, 10), s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	chromeFill = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(chromeColor))
)

// refreshChromeStyles rebuilds static chrome styles from the current
// theme's surface/state colors after a live scheme switch.
func refreshChromeStyles() {
	cardStyle = s.Of(s.Padding(10), s.Radius(10), s.Background(raisedColor),
		s.BorderWidth(1), s.BorderColor(borderColor), s.Gap(6))
	toolOutStyle = s.Of(s.Font("monospace"), s.FontSize(11), s.Padding(8), s.Radius(8),
		s.Background(deepTerminalBg), s.TextColor(terminalFg))
	titleBarStyle = s.Of(s.Width(s.Fill), s.Height(36), s.Align(s.Center),
		s.Gap(6), s.Padding(0, 8),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	narrowBarStyle = s.Of(s.Width(s.Fill), s.Height(48), s.Align(s.Center),
		s.Gap(2), s.Padding(0, 4),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	railStyle = s.Of(s.Width(40), s.Height(s.Fill), s.Align(s.Center),
		s.Gap(4), s.Padding(2, 0),
		s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(borderColor))
	paneHeaderStyle = s.Of(s.Width(s.Fill), s.Height(28), s.Align(s.Center),
		s.Gap(8), s.Padding(0, 10), s.Background(chromeColor),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor))
	chromeFill = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(chromeColor))
}

// --- window chrome ------------------------------------------------------

// titleBar is the 36 DIP control bar: a left column aligned to the
// sidebar (brand + sidebar toggle), then the workspace and inspector
// controls. Connection status lives only in the sidebar host row.
func (a *App) titleBar() {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(s.Of(titleBarStyle, s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, 36)), s.Padding(0, b.Right, 0, b.Left))
	}))).Label(T("Title bar")).Children(func() {
		// Left column shares the sidebar surface and ends at its border.
		ui.Row().Style(s.Dynamic(func() s.Attr {
			if !a.leftOpen.Get() {
				return s.Of(s.Width(48), s.Height(s.Fill), s.Align(s.Center),
					s.Justify(s.Center), s.Padding(0, 8), s.NoShrink(true))
			}
			return s.Of(s.Width(a.sidebarWidth.Get()), s.Height(s.Fill), s.Align(s.Center),
				s.Gap(8), s.Padding(0, 8), s.NoShrink(true),
				s.BorderWidth(s.Pad(0, 1, 0, 0)), s.BorderColor(borderColor))
		})).Children(func() {
			ui.Show(a.leftOpen.Get, func() {
				ui.Icon(iconPty).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
				ui.Text("Amate").Style(s.FontSize(14), s.FontWeight(s.Medium),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			})
			ui.ButtonBase().Label(T("Toggle sidebar")).Style(ghostIconStyle).
				Tooltip(T("Toggle sidebar")).
				OnClick(func() { a.leftOpen.Set(!a.leftOpen.Peek()) }).Children(func() {
				ui.Dynamic(func() {
					if a.leftOpen.Get() {
						ui.Icon(iconPanelLeftClose).Style(s.Width(16), s.Height(16))
						return
					}
					ui.Icon(iconPanelLeftOpen).Style(s.Width(16), s.Height(16))
				})
			})
		})
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(0, 6)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(func() string { return a.activeTitle() }).
					Tooltip(func() string { return a.activeTitle() }).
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
					}).Style(s.FontSize(12), s.FontWeight(s.Medium),
						s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
			a.updatePill()
			ui.Spacer()
			ui.DynamicOn(a.activeID.Get, func(id string) {
				if id == "" {
					return
				}
				ws := a.terminalWorkspace(id)
				ui.Show(func() bool { return !a.activeReadOnly() }, func() {
					a.modeSegment(ws)
				})
			})
			iconButton(iconPlus, "New session").Tooltip(T("New session")).
				OnClick(a.openNewSessionDialog)
			iconButton(iconSearch, "Find in conversation").
				Disabled(func() bool { return a.activeID.Get() == "" || a.settingsOpen.Get() }).
				Tooltip(T("Find in conversation")).
				OnClick(a.openActiveFind)
			ui.ButtonBase().Label(T("Toggle inspector")).Style(s.Dynamic(func() s.Attr {
				if a.inspector.Get() != paneNone {
					return iconBtnActive
				}
				return iconBtnStyle
			})).Disabled(func() bool { return a.activeID.Get() == "" }).Tooltip(T("Toggle inspector")).OnClick(func() {
				if a.inspector.Peek() == paneNone {
					a.openPane(paneGit)
					return
				}
				a.inspector.Set(paneNone)
			}).Children(func() {
				ui.Icon(iconPanelRight).Style(s.Width(16), s.Height(16))
			})
			ui.Show(func() bool { return a.activeID.Get() != "" }, func() {
				iconButton(iconClose, "✕").Tooltip(func() string { return a.activeDismissVerb() }).
					OnClick(a.dismissActive)
			})
		})
	})
}

// modeSegment is the refined Chat | Terminal toggle bound to the
// session's terminal workspace — two ghost segments on a bordered
// track, the active one filled.
func (a *App) modeSegment(ws *TerminalWorkspace) {
	seg := func(label string, mode int) {
		label = T(label)
		ui.ButtonBase().Label(label).Style(s.Dynamic(func() s.Attr {
			base := s.Of(s.Padding(4, 10), s.Radius(7), s.FontSize(12),
				s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(s.Palette.TextMuted),
				s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
				s.Pressed(s.Background(selectedColor)), microMotion())
			if ws.Mode.Get() == mode {
				return s.Of(base, s.Background(popoverColor), s.TextColor(s.Palette.Text),
					s.FontWeight(s.Medium))
			}
			return base
		})).OnClick(func() { a.SetTerminalMode(a.activeID.Peek(), mode) }).Children(func() {
			ui.Text(label).Style(s.SingleLine(true))
		})
	}
	ui.Row().Style(s.Gap(2), s.Padding(2), s.Radius(9), s.Align(s.Center),
		s.Background(chromeColor),
		s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		seg("Chat", 0)
		seg("Terminal", 1)
	})
}

// --- view ---

// applyUIFontSize zooms the content and recomputes code-surface sizes so
// Terminal & code font stays independent of the interface font size.
func (a *App) applyUIFontSize(fs float32) {
	if a.ctx != nil {
		a.ctx.SetZoom(fs / config.DefaultFontSize)
	}
	a.applyCodeFontSize()
	if a.themeKey != nil {
		a.themeKey.Set(a.themeKey.Peek() + 1)
	}
}

// View is the window's view. It runs once; everything that changes is
// bound to a signal.
func (a *App) View() {
	c := ui.Current()
	a.ctx = c
	ui.DynamicOn(a.shortcutRev.Get, func(_ int) {
		a.registerShortcuts(c)
	})
	// Mirror the window size so non-view code (the inspector's
	// sidebar auto-collapse) can read it without calling ui.Current.
	ui.Watch(func() ui.Size { return c.Size().Get() }, func(sz, _ ui.Size) {
		a.winSize.Set(sz)
	})
	// Persist appearance and split sizes as they change; notify the
	// host for the native window appearance. The initial fire of each
	// Watch just reasserts the already-loaded values, so persistence
	// writes skip it — a corrupt/blank config would otherwise be
	// overwritten with defaults before the user touches anything.
	fontSelSeen := false
	ui.Watch(a.fontSel.Get, func(sel, _ int) {
		if fontSelSeen {
			a.fontSizeSel.Set(float32(12 + sel))
		}
		fontSelSeen = true
	})
	densitySeen := false
	ui.Watch(a.densitySel.Get, func(sel, _ int) {
		if densitySeen {
			a.applyDensity(densityKey(sel))
		}
		densitySeen = true
	})
	agentSeen := false
	ui.Watch(a.agentSel.Get, func(sel, _ int) {
		if agentSeen {
			agent := "pi"
			if sel == 1 {
				agent = "agy"
			}
			a.cfgSave(func(s *config.Store) error { return s.SetDefaultAgent(agent) })
		}
		agentSeen = true
	})
	manualSeen := false
	ui.Watch(a.manualAppr.Get, func(manual, _ bool) {
		if manualSeen {
			mode := "auto"
			if manual {
				mode = "manual"
			}
			a.cfgSave(func(s *config.Store) error { return s.SetApprovalMode(mode) })
		}
		manualSeen = true
	})
	fontSeen := false
	ui.Watch(a.fontSizeSel.Get, func(fs, _ float32) {
		if fontSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetFontSize(fs) })
		}
		fontSeen = true
		a.applyUIFontSize(fs)
	})
	// Sidebar preferences persist on change (skip initial reassert).
	groupSeen := false
	ui.Watch(a.sidebarGrouped.Get, func(v, _ bool) {
		if groupSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetSidebarGrouped(v) })
		}
		groupSeen = true
	})
	needsSeen := false
	ui.Watch(a.showNeedsYou.Get, func(v, _ bool) {
		if needsSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetShowNeedsYou(v) })
		}
		needsSeen = true
	})
	// Dialog dismissal via ×, Cancel, Escape or backdrop closes the
	// directory browser through the same cleanup path.
	ui.Watch(a.dirOpen.Get, func(open, _ bool) {
		if !open {
			a.onDirBrowserClosed()
		}
	})
	a.watchNewSessionDialog()
	a.watchPreferences()
	a.watchNode5Settings()
	ui.Watch(a.privacyMask.Get, func(v, _ bool) {
		if !v && a.privacyRequired() {
			a.privacyMask.Set(true)
		}
	})
	sideSeen := false
	ui.Watch(a.sidebarWidth.Get, func(_, _ float32) {
		if sideSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetPaneWidths(a.sidebarWidth.Peek(), a.inspWidth.Peek()) })
		}
		sideSeen = true
	})
	inspSeen := false
	ui.Watch(a.inspWidth.Get, func(_, _ float32) {
		if inspSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetPaneWidths(a.sidebarWidth.Peek(), a.inspWidth.Peek()) })
		}
		inspSeen = true
	})
	layoutSeen := false
	ui.Watch(a.layoutSplitPct.Get, func(percent, _ float32) {
		if layoutSeen {
			ratio := percent / 100
			a.cfgSave(func(store *config.Store) error { return store.SetPaneLayoutRatio(ratio) })
		}
		layoutSeen = true
	})
	// Apply the current scheme before the first build; live switches go
	// through applyTheme, which updates the context and bumps themeKey.
	if a.currentScheme == "" {
		a.currentScheme = config.ThemeGraphite
	}
	sc, _ := applyThemeScheme(a.currentScheme)
	c.SetTheme(themeForScheme(sc, a.density))
	a.startOnce.Do(func() { c.Post(a.Start) })
	ui.DynamicOn(a.themeKey.Get, func(_ int) {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Background(s.Palette.Background), s.TextColor(s.Palette.Text)).Children(func() {
			ui.Show(func() bool { return Wide(c.Size().Get().Width) }, a.wideView, a.narrowView)
		})
		a.connectDialog()
		a.newSessionDialog()
		a.directoryBrowserDialog()
		a.historyDialog()
		a.paletteDialog()
		a.workspaceDialog()
		a.workspaceRenameDialog()
		a.workspaceOpenInDialog()
		a.imagePreviewDialog()
		a.quitDialog()
		a.stopAgentDialog()
		a.privacyCurtain()
	})
}

func (a *App) wideView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.titleBar()
		// Center row: draggable/collapsible sidebar and inspector, then
		// the fixed 40 DIP icon rail.
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.DynamicOn(a.paneLayout.Get, func(layout config.PaneLayout) {
				inspectorCollapsed := func() bool {
					pane := a.inspector.Get()
					return pane == paneNone || a.layoutHasPane(layout, pane)
				}
				if layout.InspectorSide == "left" {
					ui.Split(a.inspWidth, a.inspectorPane, a.sidebarWorkspaceColumns).
						Collapsed(inspectorCollapsed).
						Reset(320).Label(T("Inspector width")).
						Limits(ui.SplitLimits{FirstMin: 200, FirstMax: 480, SecondMin: 391}).
						Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
				} else {
					inner := ui.Split(a.inspWidth, a.sidebarWorkspaceColumns, a.inspectorPane)
					inner.Second().Collapsed(inspectorCollapsed).
						Reset(320).Label(T("Inspector width")).
						Limits(ui.SplitLimits{
							// First keeps 391 = sidebar 150 + divider 1 + workspace
							// 240, so at 720 DIPs of window the panes keep usable room.
							FirstMin: 391, SecondMin: 200, SecondMax: 480}).
						Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
				}
			})
			a.iconRail()
		})
	})
}

func (a *App) sidebarWorkspaceColumns() {
	ui.Split(a.sidebarWidth, a.sidebarPane, a.workspacePane).
		Collapsed(func() bool { return !a.leftOpen.Get() }).
		Reset(240).Label(T("Sidebar width")).
		Limits(ui.SplitLimits{FirstMin: 150, FirstMax: 360,
			// 240 DIPs is the chosen composer floor (input + Stop + Send).
			SecondMin: 240}).Style(s.Width(s.Fill), s.Height(s.Fill))
}

func (a *App) narrowView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.narrowTopBar()
		ui.Box().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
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
	})
	mobileDrawer(a)
	mobileSheet(a)
}

// narrowTopBar is the phone chrome: a single 48 DIP bar — drawer,
// title, needs-you badge, Chat|Terminal, connection, inspector entry
// (which opens the sheet's pane chooser) and close-session.
func (a *App) narrowTopBar() {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(s.Of(narrowBarStyle, s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, 48)), s.Padding(0, b.Right+4, 0, b.Left+4))
	}))).Children(func() {
		narrowBarButton(iconMenu, "☰").Tooltip(T("Menu")).
			OnClick(func() { a.drawerOpen.Set(true) })
		ui.Text(func() string { return a.activeTitle() }).Style(
			s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).
			Label(func() string { return a.activeTitle() }).Tooltip(func() string { return a.activeTitle() })
		ui.Show(func() bool { return a.showNeedsYou.Get() && len(a.needsYou.Get()) > 0 }, func() {
			ui.ButtonBase().Label(T("Needs you")).Style(iconBtnNarrow).
				Tooltip(T("Open Needs you")).OnClick(func() { a.drawerOpen.Set(true) }).Children(func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
					ui.Icon(iconBell).Style(s.Width(12), s.Height(12), s.TextColor(warningColor))
					ui.Textf("%d", ui.NewMemo(func() int { return len(a.needsYou.Get()) })).
						Style(s.TextColor(warningColor), s.FontSize(12))
				})
			})
		})
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				return
			}
			ws := a.terminalWorkspace(id)
			ui.Show(func() bool { return !a.activeReadOnly() }, func() {
				a.modeSegment(ws)
			})
		})
		// Phone keeps only the status dot; host text lives in the drawer.
		ui.ButtonBase().Label(T("Daemon connection")).Style(iconBtnNarrow).
			Tooltip(func() string {
				host := connHost(a.endpointIn.Get())
				switch a.connectionStateKey() {
				case "online":
					return Tf("Connected: %s", host)
				case "reconnecting":
					return Tf("Reconnecting to %s", host)
				case "token-rejected":
					return Tf("Token rejected by %s", host)
				case "offline":
					return Tf("Offline: %s", host)
				}
				return T("Daemon connection")
			}).OnClick(a.openConnectDialog).Children(func() {
			ui.Icon(iconDot).Style(s.Width(9), s.Height(9), s.Dynamic(func() s.Attr {
				return connectionStatusColor(a.connectionStateKey())
			}))
		})
		narrowBarButton(iconSearch, "Find in conversation").
			Tooltip(T("Find in conversation")).
			Disabled(func() bool { return a.activeID.Get() == "" || a.settingsOpen.Get() }).
			OnClick(a.openActiveFind)
		narrowBarButton(iconPanelRight, "Inspector").Tooltip(T("Inspector")).
			Disabled(func() bool { return a.activeID.Get() == "" }).
			OnClick(func() { a.openSheet(a.sheetPaneOr(paneGit)) })
		ui.Show(func() bool { return a.activeID.Get() != "" }, func() {
			narrowBarButton(iconClose, "✕").Tooltip(func() string { return a.activeDismissVerb() }).
				OnClick(a.dismissActive)
		})
	})
}

// narrowBarButton is the phone top bar's icon button: a 32 DIP
// touch target, all controls still inside a 390 DIP window.
func narrowBarButton(ic *ui.SVG, label string) ui.Element {
	return ghostIconButtonNarrow(ic, label)
}

// sheetPaneOr returns the pane the inspector entry opens: the last
// shown one, or a default.
func (a *App) sheetPaneOr(def inspectorPane) inspectorPane {
	if p := a.sheetPane.Peek(); p != paneNone {
		return p
	}
	return def
}

// reconnectStrip shows a quiet amber banner while the active
// conversation stream is auto-retrying after a network interruption.
func (a *App) reconnectStrip() {
	ui.Show(func() bool { return a.reconnecting.Get() }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
			s.Padding(4, 10), s.Background(warningSoftColor),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconRefresh).Style(s.Width(11), s.Height(11), s.TextColor(warningColor))
			ui.Text(T("Reconnecting…")).Style(s.FontSize(11), s.TextColor(s.Palette.Warning),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		})
	})
}

// actionErrorStrip renders the persistent core-operation error notice.
func (a *App) actionErrorStrip() {
	ui.Show(func() bool { return a.actionErr.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
			s.Padding(5, 10), s.Background(dangerSoftColor),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
			ui.Text(a.actionErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ui.Show(a.actionCanRetry.Get, func() {
				ghostPillButton("Retry").OnClick(func() {
					if retry := a.actionRetry; retry != nil {
						a.clearActionError()
						retry()
					}
				})
			})
			iconButton(iconClose, "Dismiss error").Tooltip(T("Dismiss")).
				OnClick(a.clearActionError)
		})
	})
}

func (a *App) chatPane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// A save that failed after a live connect: one thin amber strip
		// the user can dismiss — it takes no space when empty.
		ui.Show(func() bool { return a.persistErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
				s.Padding(5, 10), s.Background(warningSoftColor),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(warningColor))
				ui.Text(a.persistErr).Style(s.FontSize(11), s.TextColor(s.Palette.Warning),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				iconButton(iconClose, "Dismiss notice").Tooltip(T("Dismiss")).
					OnClick(func() { a.persistErr.Set("") })
			})
		})
		ui.DynamicOn(a.activeID.Get, func(id string) {
			if id == "" {
				a.chatBody()
				return
			}
			ws := a.terminalWorkspace(id)
			ui.DynamicOn(ws.Mode.Get, func(mode int) {
				ui.Show(func() bool { return mode == 1 && !a.activeReadOnly() }, func() {
					a.terminalBody()
				})
				ui.Show(func() bool { return mode != 1 || a.activeReadOnly() }, func() {
					a.chatBody()
				})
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
	return T("session")
}

// iconRail is the fixed 40 DIP strip at the window's right edge.
func (a *App) iconRail() {
	railBtn := func(p inspectorPane, ic *ui.SVG) {
		label := paneLabel(p)
		// A 2 DIP accent bar marks the active pane; an invisible
		// left border on inactive buttons keeps the icon centered.
		ui.ButtonBase().Label(label).Style(s.Dynamic(func() s.Attr {
			if a.inspector.Get() == p {
				return s.Of(ghostIconStyle, s.Background(selectedColor),
					s.TextColor(s.Palette.Text))
			}
			return ghostIconStyle
		})).Disabled(func() bool { return a.activeID.Get() == "" }).
			Tooltip(label).OnClick(func() { a.openPane(p) }).Children(func() {
			ui.Icon(ic).Style(s.Width(16), s.Height(16))
		})
	}
	ui.Column().Style(railStyle, s.NoShrink(true)).Label(T("Inspector rail")).Children(func() {
		for _, p := range []inspectorPane{paneFiles, paneGit, paneDiff, paneBrief} {
			railBtn(p, paneIcon(p))
		}
		ui.Dynamic(func() {
			a.threadsVer.Get()
			th := a.activeThread()
			if th == nil || th.Info.Agent != protocol.AgentAgy ||
				a.sessionReadOnly(th.Info.ID) {
				return
			}
			ui.ButtonBase().Label(T("PTY")).Style(s.Dynamic(func() s.Attr {
				if a.inspector.Get() == panePTY {
					return s.Of(ghostIconStyle, s.Background(selectedColor),
						s.TextColor(s.Palette.Text))
				}
				return ghostIconStyle
			})).Tooltip(T("PTY")).OnClick(func() { a.openPane(panePTY) }).Children(func() {
				ui.Icon(iconPty).Style(s.Width(16), s.Height(16))
			})
		})
	})
}
