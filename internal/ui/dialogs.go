// Dialogs: connect/new-session dialogs and the mobile drawer/sheet.
package ui

import (
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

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
