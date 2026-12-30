// Dialogs: connect/new-session dialogs and the mobile drawer/sheet.
package ui

import (
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// --- dialogs --------------------------------------------------------------

// dismissTransientOverlays closes the phone Drawer and Inspector Sheet
// before a modal opens so two modal layers never stack.
func (a *App) dismissTransientOverlays() {
	if a.drawerOpen != nil {
		a.drawerOpen.Set(false)
	}
	if a.sheetOpen != nil {
		a.sheetOpen.Set(false)
	}
}

// modalSignals lists every ui.Dialog state so modal guards and overlay
// dismissal share one source of truth.
func (a *App) modalSignals() []*ui.Signal[bool] {
	return []*ui.Signal[bool]{
		a.connectDlg, a.newSessDlg, a.dirOpen, a.historyOpen, a.paletteOpen,
		a.wsDialogOpen, a.wsRenameOpen, a.wsOpenInOpen, a.imagePreviewOpen,
		a.quitPrompt, a.stopConfirm,
	}
}

// modalOpen reports whether any modal dialog currently owns the window.
func (a *App) modalOpen() bool {
	for _, sig := range a.modalSignals() {
		if sig != nil && sig.Peek() {
			return true
		}
	}
	return false
}

// openNewSessionDialog shows the New session modal over the workspace;
// on phones it first dismisses the Drawer/Sheet so they cannot cover it.
func (a *App) openNewSessionDialog() {
	a.openNewSessionDialogAt(a.newSessionCwd())
}

// openNewSessionDialogAt opens the New session modal with an explicit
// working directory (workspace shortcut or the configured default).
func (a *App) openNewSessionDialogAt(path string) {
	a.invalidateNotificationLookup()
	a.dismissTransientOverlays()
	a.cancelNewSessionRequest()
	// Initialize the per-dialog draft from persisted defaults without
	// sharing the Settings signals: temporary changes in New session
	// must never rewrite defaults (and Cancel leaves them untouched).
	a.newSessErr.Set("")
	a.cwdIn.Set(path)
	a.newSessName.Set("")
	a.newSessSummary.Set("")
	a.newSessHandoff.Set(false)
	a.newSessWT.Set(false)
	a.newSessBranch.Set("")
	a.newSessBaseRef.Set("")
	a.newAgentSel.Set(a.agentSel.Peek())
	a.newManualAppr.Set(a.manualAppr.Peek())
	a.newSessDlg.Set(true)
}

// cancelNewSessionRequest invalidates any in-flight create callback,
// cancels its work context, and clears the busy guard. The persistent
// error signal is left alone so reopening after Browse preserves it.
func (a *App) cancelNewSessionRequest() {
	a.newSessSeq++
	if a.newSessCancel != nil {
		a.newSessCancel()
		a.newSessCancel = nil
	}
	a.newSessBusy.Set(false)
}

// onNewSessionDialogClosed handles × / Cancel / Escape / backdrop for
// the New session modal: stale callbacks must never mutate the UI.
func (a *App) onNewSessionDialogClosed() {
	a.cancelNewSessionRequest()
}

// watchNewSessionDialog registers the modal close watcher.
func (a *App) watchNewSessionDialog() {
	newSessSeen := false
	ui.Watch(a.newSessDlg.Get, func(open, _ bool) {
		if newSessSeen && !open {
			a.onNewSessionDialogClosed()
		}
		newSessSeen = true
	})
}

func dialogHeader(title, closeLabel string, close func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(0, 0, 4, 0)).Children(func() {
		ui.Text(T(title)).Style(s.FontWeight(s.Bold), s.FontSize(17),
			s.LetterSpacing(-0.2), s.Grow(1))
		iconButton(iconClose, closeLabel).Tooltip(T("Close")).OnClick(close)
	})
}

func (a *App) openConnectDialog() {
	a.invalidateNotificationLookup()
	a.dismissTransientOverlays()
	a.connectDlg.Set(true)
}

func (a *App) connectDialog() {
	ui.Dialog(a.connectDlg, func(panel ui.Element) {
		panel.Label(T("Connect")).Style(s.Dynamic(func() s.Attr {
			return popoverDialogStyle(360)
		}))
		dialogHeader("Connect to amated", "Close Connect dialog", func() { a.connectDlg.Set(false) })
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true)).Children(func() {
			settingsSecondaryButton("Paste connection details").OnClick(a.pasteConnectionDetailsFields)
		})
		fieldLabel("Daemon URL")
		ui.TextInput(a.daemonURLIn).Placeholder("http://host:7777").Label(T("Daemon URL field"))
		fieldLabel("Token (optional)")
		ui.TextInput(a.tokenIn).Placeholder(T("Token")).Password(true).Label(T("Token field"))
		ui.Show(func() bool { return a.connErr.Get() != "" }, func() {
			ui.Text(a.connErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Clear").OnClick(func() {
				a.daemonURLIn.Set("")
				a.tokenIn.Set("")
			})
			ghostButton("Cancel").OnClick(func() { a.connectDlg.Set(false) })
			primaryButton("Connect").OnClick(func() {
				a.Connect()
				if a.connErr.Peek() == "" {
					a.connectDlg.Set(false)
				}
			})
		})
	})
}

func dialogMaxHeight() float32 {
	c := ui.Current()
	h := c.Size().Get().Height
	if h <= 0 {
		return 0
	}
	// The dialog backdrop insets its panel by 24 spacing units on each
	// side; size the panel to that padded area so it centers on screen
	// instead of overflowing the bottom when the content is tall.
	pad := float32(24)
	if t := c.Theme(); t != nil && t.Spacing > 0 {
		pad *= t.Spacing / 4
	}
	maxH := h - 2*pad
	if maxH < 160 {
		maxH = 160
	}
	return maxH
}

func (a *App) newSessionFields() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		directoryField("Working directory (optional)", "/path/to/workspace",
			"Working directory", "Browse working directory", a.cwdIn,
			func() bool { return a.newSessBusy.Get() }, func() {
				a.newSessDlg.Set(false)
				a.openDirBrowser(dirModeSession, true)
			})
		fieldLabel("Session name (optional)")
		ui.TextInput(a.newSessName).Placeholder(T("e.g. Fix login bug")).Label(T("Session name"))
		ui.Show(func() bool { return a.newSessHandoff.Get() }, func() {
			fieldLabel("Conversation summary (editable, not sent automatically)")
			ui.TextArea(a.newSessSummary).Lines(4, 10).Style(s.Width(s.Fill)).
				Label(T("Conversation summary"))
		})
		ui.Switch(a.newSessWT, T("Create in new git worktree"))
		ui.Show(a.newSessWT.Get, func() {
			fieldLabel("Branch name")
			ui.TextInput(a.newSessBranch).Placeholder("feature/fix-login").Label(T("Worktree branch")).
				Style(s.Width(s.Fill))
			fieldLabel("Base ref (optional)")
			ui.TextInput(a.newSessBaseRef).Placeholder("HEAD").Label(T("Worktree base ref")).
				Style(s.Width(s.Fill))
		})
		fieldLabel("Agent")
		segmentControl(a.newAgentSel, []string{"pi", "agy"},
			[]string{"New session agent: pi", "New session agent: agy"},
			"New session agent", false)
		ui.Show(func() bool { return a.newAgentSel.Get() == 1 }, func() {
			ui.Switch(a.newManualAppr, T("Manual approvals"))
		})
		ui.Show(func() bool { return a.newAgentSel.Get() == 0 }, func() {
			ui.Text(T("Pi approval prompts are handled in Terminal; manual approvals apply to agy sessions.")).
				Style(smallMuted)
		})
	})
}

func dialogErrorMaxHeight() float32 {
	h := ui.Current().Size().Get().Height
	if h <= 0 {
		return 120
	}
	maxH := h * 0.28
	if maxH > 120 {
		maxH = 120
	}
	if maxH < 72 {
		maxH = 72
	}
	return maxH
}

func (a *App) newSessionError() {
	ui.Show(func() bool { return a.newSessErr.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start), s.Padding(8, 10),
			s.Radius(10), s.Background(dangerSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Dynamic(func() s.Attr { return s.MaxHeight(dialogErrorMaxHeight()) })).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
			ui.ScrollView().Label(T("New session error details")).
				Style(s.Grow(1), s.MinWidth(0),
					s.Dynamic(func() s.Attr { return s.MaxHeight(dialogErrorMaxHeight() - 16) })).Children(func() {
				ui.Text(a.newSessErr).Label(T("New session error")).
					Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(s.Palette.Danger),
						s.Wrap(true))
			})
		})
	})
	ui.Show(a.newSessBusy.Get, func() {
		ui.Text(T("Creating session…")).Style(smallMuted)
	})
}

func (a *App) newSessionDialog() {
	ui.Dialog(a.newSessDlg, func(panel ui.Element) {
		panel.Label(T("New session")).Style(s.Dynamic(func() s.Attr {
			return s.Of(popoverDialogStyle(400), s.MaxHeight(dialogMaxHeight()))
		}))
		dialogHeader("New session", "Close New session dialog", func() { a.newSessDlg.Set(false) })
		ui.ScrollView().Label(T("New session fields")).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(a.newSessionFields)
		a.newSessionError()
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").Style(s.Of(ghostStyle, s.MinHeight(32))).
				OnClick(func() { a.newSessDlg.Set(false) })
			primaryButton("Create session").
				Style(s.MinHeight(32)).
				Disabled(func() bool { return a.newSessBusy.Get() }).
				OnClick(a.createSession)
		})
	})
}

func mobileDrawer(a *App) {
	mobile.Drawer(a.drawerOpen, mobile.DrawerOptions{}, func() {
		ui.Column().Style(fillStyle, s.Background(chromeColor)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Gap(8),
				s.Padding(0, 12), s.BorderWidth(s.Pad(0, 0, 1, 0)),
				s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconPty).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
				ui.Text("Amate").Style(s.FontSize(14), s.FontWeight(s.Medium),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ghostIconButtonNarrow(iconPanelLeftClose, "Close").Tooltip(T("Close")).
					OnClick(func() { a.drawerOpen.Set(false) })
			})
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8)).Children(a.sidebarContent)
			})
			a.sidebarFooter()
		})
	})
}

func mobileSheet(a *App) {
	mobile.Sheet(a.sheetOpen, mobile.SheetOptions{Detents: []float32{0.9}, Label: "Inspector"}, func() {
		sheetActive := s.Of(ghostIconNarrow, s.Background(selectedColor), s.TextColor(s.Palette.Text))
		ui.Column().Style(fillStyle, s.Background(popoverColor)).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(6, 8), s.Height(44),
				s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
				// Pane chooser: the rail's phone counterpart (32 DIP targets).
				for _, p := range []inspectorPane{paneFiles, paneGit, paneDiff, paneBrief} {
					pane := p
					ui.ButtonBase().Label(paneLabel(pane)).Style(s.Dynamic(func() s.Attr {
						if a.sheetPane.Get() == pane {
							return sheetActive
						}
						return ghostIconNarrow
					})).Tooltip(paneLabel(pane)).OnClick(func() { a.openSheet(pane) }).Children(func() {
						ui.Icon(paneIcon(pane)).Style(s.Width(15), s.Height(15))
					})
				}
				ui.Dynamic(func() {
					a.threadsVer.Get()
					th := a.activeThread()
					if th == nil || th.Info.Agent != protocol.AgentAgy ||
						a.sessionReadOnly(th.Info.ID) {
						return
					}
					ui.ButtonBase().Label(T("PTY")).Style(s.Dynamic(func() s.Attr {
						if a.sheetPane.Get() == panePTY {
							return sheetActive
						}
						return ghostIconNarrow
					})).Tooltip(T("PTY")).OnClick(func() { a.openSheet(panePTY) }).Children(func() {
						ui.Icon(iconPty).Style(s.Width(15), s.Height(15))
					})
				})
				a.inspectorHeaderMeta(a.sheetPane.Get, true).Style(s.Padding(0, 4))
				// Shared reload entry, as the wide viewer header's.
				ghostIconButtonNarrow(iconRefresh, "Reload pane").
					Tooltip(T("Reload")).OnClick(func() { a.loadPane(a.sheetPane.Peek()) })
				ghostIconButtonNarrow(iconClose, "Close").
					Tooltip(T("Close")).OnClick(func() { a.sheetOpen.Set(false) })
			})
			ui.ScrollView().Label(T("Inspector content")).Style(s.Grow(1), s.Padding(10)).Children(func() {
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
