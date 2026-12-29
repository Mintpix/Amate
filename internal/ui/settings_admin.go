package ui

import (
	"fmt"
	"strings"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) initAdminSignals() {
	a.editorNameIn = ui.NewSignal("")
	a.editorCmdIn = ui.NewSignal("")
	a.fmOpenIn = ui.NewSignal("")
	a.fmRevealIn = ui.NewSignal("")
	a.openAtLogin = ui.NewSignal(false)
	a.keepServerRun = ui.NewSignal(false)
	a.adminNotice = ui.NewSignal("")
	a.editorsVer = ui.NewSignal(0)
}

func (a *App) loadAdminSettings(store *config.Store) {
	if store == nil {
		return
	}
	openFM, revealFM := store.FileManagerCommands()
	a.fmOpenIn.Set(openFM)
	a.fmRevealIn.Set(revealFM)
	a.openAtLogin.Set(store.OpenAtLogin())
	a.keepServerRun.Set(store.KeepServerRunning())
	a.editorsVer.Set(a.editorsVer.Peek() + 1)
}

func (a *App) watchAdminSettings() {
	openSeen, revealSeen := false, false
	ui.Watch(a.fmOpenIn.Get, func(_, _ string) {
		if !openSeen {
			openSeen = true
			return
		}
		a.cfgSave(func(s *config.Store) error {
			return s.SetFileManagerCommands(a.fmOpenIn.Peek(), a.fmRevealIn.Peek())
		})
	})
	ui.Watch(a.fmRevealIn.Get, func(_, _ string) {
		if !revealSeen {
			revealSeen = true
			return
		}
		a.cfgSave(func(s *config.Store) error {
			return s.SetFileManagerCommands(a.fmOpenIn.Peek(), a.fmRevealIn.Peek())
		})
	})
	loginSeen := false
	ui.Watch(a.openAtLogin.Get, func(v, _ bool) {
		if !loginSeen {
			loginSeen = true
			return
		}
		a.cfgSave(func(s *config.Store) error { return s.SetOpenAtLogin(v) })
		if a.onOpenAtLogin != nil {
			a.onOpenAtLogin(v)
		}
	})
	keepSeen := false
	ui.Watch(a.keepServerRun.Get, func(v, _ bool) {
		if !keepSeen {
			keepSeen = true
			return
		}
		a.cfgSave(func(s *config.Store) error { return s.SetKeepServerRunning(v) })
		if a.onKeepServer != nil {
			a.onKeepServer(v)
		}
	})
}

func editorDuplicate(list []config.EditorConfig, name string) bool {
	for _, e := range list {
		if strings.EqualFold(strings.TrimSpace(e.Name), name) {
			return true
		}
	}
	return false
}

func (a *App) addEditorFromForm() {
	name := strings.TrimSpace(a.editorNameIn.Peek())
	command := strings.TrimSpace(a.editorCmdIn.Peek())
	if name == "" || command == "" || strings.ContainsRune(command, '\x00') {
		a.adminNotice.Set(T("Enter an editor name and command."))
		return
	}
	if a.cfg() != nil {
		list := a.cfg().Editors()
		if editorDuplicate(list, name) {
			a.adminNotice.Set(T("An editor with this name already exists."))
			return
		}
		list = append(list, config.EditorConfig{Name: name, Command: command})
		a.cfgSave(func(s *config.Store) error { return s.SetEditors(list) })
	}
	a.editorNameIn.Set("")
	a.editorCmdIn.Set("")
	a.adminNotice.Set("")
	a.editorsVer.Set(a.editorsVer.Peek() + 1)
}

func (a *App) removeEditor(name string) {
	if a.cfg() == nil {
		return
	}
	var list []config.EditorConfig
	for _, e := range a.cfg().Editors() {
		if e.Name != name {
			list = append(list, e)
		}
	}
	a.cfgSave(func(s *config.Store) error { return s.SetEditors(list) })
	a.editorsVer.Set(a.editorsVer.Peek() + 1)
}

func (a *App) settingsExternalApps() {
	a.anchorBlock("external-apps", func() {
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(T("External editors and file manager")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Text(T("Commands support {path}. Custom editors appear in workspace Open in menus.")).Style(smallMuted)
			ui.DynamicOn(a.editorsVer.Get, func(_ int) {
				var editors []config.EditorConfig
				if a.cfg() != nil {
					editors = a.cfg().Editors()
				}
				if len(editors) == 0 {
					ui.Text(T("No custom editors yet.")).Style(smallMuted)
				}
				for _, ed := range editors {
					e := ed
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(e.Name).Style(s.FontWeight(s.Semibold))
						ui.Text(e.Command).Style(smallMuted, s.Grow(1), s.MinWidth(0), s.Wrap(true))
						ghostPillButtonNamed("Remove "+e.Name, "Remove").Tooltip(T("Remove editor")).
							OnClick(func() { a.removeEditor(e.Name) })
					})
				}
			})
			ui.TextInput(a.editorNameIn).Placeholder(T("Editor name")).Label(T("Editor name")).Style(s.Width(s.Fill))
			ui.TextInput(a.editorCmdIn).Placeholder(T("Editor command")).Label(T("Editor command")).Style(s.Width(s.Fill))
			ui.Show(func() bool { return a.adminNotice.Get() != "" }, func() {
				ui.Text(a.adminNotice).Style(s.FontSize(11), s.TextColor(s.Palette.Warning), s.Wrap(true))
			})
			ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
				ghostPillButton("Add editor").Label(T("Add editor")).OnClick(a.addEditorFromForm)
			})
			ui.TextInput(a.fmOpenIn).Placeholder(T("File manager command (optional, {path})")).
				Label(T("File manager")).Style(s.Width(s.Fill))
		})
	})
}

func (a *App) settingsServerAdmin() {
	a.anchorBlock("server-admin", func() {
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(T("Server administration")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Text(func() string {
				if a.localAvailable() {
					return T("Server is managed by this app")
				}
				return T("Server is remote")
			}).Style(smallMuted)
			ui.DynamicOn(a.hostInfo.Get, func(info *protocol.HostInfo) {
				if info == nil || (info.OS == "" && info.Arch == "") {
					ui.Text(T("Daemon status unavailable")).Style(smallMuted)
					return
				}
				ui.Text(fmt.Sprintf("%s/%s · %s", info.OS, info.Arch, info.HomeDir)).Style(smallMuted)
				ui.Text(fmt.Sprintf("pi: %s · agy: %s", info.PiPath, info.AgyPath)).Style(smallMuted, s.Wrap(true))
				if info.Version != "" {
					ui.Text(Tf("Daemon version: %s", info.Version)).Style(smallMuted)
					ui.Show(func() bool { return info.Version != appVersion }, func() {
						ui.Text(Tf("Daemon %s differs from app %s.", info.Version, appVersion)).Style(smallMuted, s.Wrap(true))
					})
				}
			})
			ui.Show(func() bool { return a.localAvailable() }, func() {
				ui.Switch(a.openAtLogin, T("Open at login"))
				ui.Switch(a.keepServerRun, T("Keep server running after quit"))
				ui.Text(T("Keep server running starts an independent background daemon that survives quitting Amate; restart the local server when switching this option.")).Style(smallMuted)
				ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
					ghostPillButton("Restart local server").Label(T("Restart local server and reconnect")).
						OnClick(func() {
							if a.onRestartServer != nil {
								a.onRestartServer()
								a.adminNotice.Set(T("Local server restarted"))
							}
						})
					ghostPillButton("Test local server").OnClick(func() {
						if a.localURL != "" {
							a.testSavedHost(config.HostConfig{Name: localHostName, URL: a.localURL, Token: a.localToken})
						}
					})
				})
			})
			ui.Show(func() bool { return a.adminNotice.Get() != "" }, func() {
				ui.Text(a.adminNotice).Style(smallMuted)
			})
			ui.Text(T("Local daemon upgrades are delivered with signed Amate app updates. For a standalone daemon, run amated --version or amated --check-update and install the matching signed release.")).Style(smallMuted, s.Wrap(true))
		})
	})
}
