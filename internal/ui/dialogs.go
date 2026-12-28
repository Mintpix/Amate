// Dialogs: connect/new-session dialogs and the mobile drawer/sheet.
package ui

import (
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// --- dialogs --------------------------------------------------------------

// openNewSessionDialog shows the New session modal over the workspace;
// on phones it first dismisses the Drawer/Sheet so they cannot cover it.
func (a *App) openNewSessionDialog() {
	a.openNewSessionDialogAt(a.newSessionCwd())
}

// openNewSessionDialogAt opens the New session modal with an explicit
// working directory (workspace shortcut or the configured default).
func (a *App) openNewSessionDialogAt(path string) {
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.cancelNewSessionRequest()
	// Initialize the per-dialog draft from persisted defaults without
	// sharing the Settings signals: temporary changes in New session
	// must never rewrite defaults (and Cancel leaves them untouched).
	a.newSessErr.Set("")
	a.cwdIn.Set(path)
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
		ui.Text(title).Style(s.FontWeight(s.Bold), s.FontSize(17),
			s.LetterSpacing(-0.2), s.Grow(1))
		iconButton(iconClose, closeLabel).Tooltip("Close").OnClick(close)
	})
}

func (a *App) connectDialog() {
	ui.Dialog(a.connectDlg, func(panel ui.Element) {
		panel.Label("Connect").Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), s.Width(dialogWidth(360)),
				s.Shadow(shadowFloating))
		}))
		dialogHeader("Connect to amated", "Close Connect dialog", func() { a.connectDlg.Set(false) })
		fieldLabel("Daemon URL")
		ui.TextInput(a.daemonURLIn).Placeholder("http://host:7777").Label("Daemon URL field")
		fieldLabel("Token (optional)")
		ui.TextInput(a.tokenIn).Placeholder("Token").Password(true).Label("Token field")
		ui.Show(func() bool { return a.connErr.Get() != "" }, func() {
			ui.Text(a.connErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Clear").OnClick(func() {
				a.daemonURLIn.Set("")
				a.tokenIn.Set("")
			})
			ghostButton("Cancel").OnClick(func() { a.connectDlg.Set(false) })
			ui.PrimaryButton("Connect").OnClick(func() {
				a.Connect()
				if a.connErr.Peek() == "" {
					a.connectDlg.Set(false)
				}
			})
		})
	})
}

func (a *App) newSessionDialog() {
	ui.Dialog(a.newSessDlg, func(panel ui.Element) {
		panel.Label("New session").Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), s.Width(dialogWidth(400)),
				s.Shadow(shadowFloating))
		}))
		dialogHeader("New session", "Close New session dialog", func() { a.newSessDlg.Set(false) })
		fieldLabel("Working directory (optional)")
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.TextInput(a.cwdIn).Placeholder("/path/to/workspace").Label("Working directory")
			ghostButton("Browse…").Label("Browse working directory").
				Disabled(func() bool { return a.newSessBusy.Get() }).
				OnClick(func() {
					a.newSessDlg.Set(false)
					a.openDirBrowser(dirModeSession, true)
				})
		})
		fieldLabel("Agent")
		segmentControl(a.newAgentSel, []string{"pi", "agy"},
			[]string{"New session agent: pi", "New session agent: agy"},
			"New session agent", false)
		ui.Switch(a.newManualAppr, "Manual approvals")
		ui.Show(func() bool { return a.newSessErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
				s.Radius(10), s.Background(dangerSoftColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
				ui.Text(a.newSessErr).Label("New session error").
					Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
						s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Show(a.newSessBusy.Get, func() {
			ui.Text("Creating session…").Style(smallMuted)
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").OnClick(func() { a.newSessDlg.Set(false) })
			ui.PrimaryButton("Create session").
				Disabled(func() bool { return a.newSessBusy.Get() }).
				OnClick(a.createSession)
		})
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
					ui.ButtonBase().Label(paneLabel(pane)).Style(s.Dynamic(func() s.Attr {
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
					ui.ButtonBase().Label("PTY").Style(s.Dynamic(func() s.Attr {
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
