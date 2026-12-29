// Settings and rendering surface for Node 5 host integration.
package ui

import (
	"strings"

	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) watchNode5Settings() {
	keepSeen := false
	ui.Watch(a.keepAwake.Get, func(v, _ bool) {
		if !keepSeen {
			keepSeen = true
			return
		}
		if a.keepAwakeApplying {
			return
		}
		if a.keepAwakeRollback && !v {
			a.keepAwakeRollback = false
			return
		}
		if !v {
			_ = a.setKeepAwakeSetting(false)
			a.keepAwakeErr.Set("")
			a.keepAwakeInitialized = true
			a.cfgSave(func(store *config.Store) error { return store.SetKeepAwake(false) })
			return
		}
		if a.appActive && a.online.Peek() && a.hasRunningSession() {
			if err := a.setKeepAwakeSetting(true); err != nil {
				a.rollbackKeepAwake()
				return
			}
		}
		a.keepAwakeErr.Set("")
		a.keepAwakeInitialized = true
		a.cfgSave(func(store *config.Store) error { return store.SetKeepAwake(true) })
	})
	lockSeen := false
	lockRollback := false
	ui.Watch(a.appLockEnabled.Get, func(v, _ bool) {
		if !lockSeen {
			lockSeen = true
			return
		}
		if a.appLockApplying {
			return
		}
		if lockRollback && !v {
			lockRollback = false
			return
		}
		if v && !a.appLockIsUsable() {
			a.appLockApplying = true
			lockRollback = true
			a.appLockEnabled.Set(false)
			a.appLockApplying = false
			a.appLockErr.Set(T("App lock is unavailable on this device."))
			return
		}
		a.appLockErr.Set("")
		a.cfgSave(func(store *config.Store) error { return store.SetAppLockEnabled(v) })
		if !v {
			a.appLocked.Set(false)
			a.syncPrivacy()
		}
	})
	privacySeen := false
	ui.Watch(a.privacyOnBackground.Get, func(v, _ bool) {
		if !privacySeen {
			privacySeen = true
			return
		}
		a.cfgSave(func(store *config.Store) error { return store.SetPrivacyOnBackground(v) })
		a.syncPrivacy()
	})
}

func (a *App) saveAutoLock() {
	raw := strings.TrimSpace(a.autoLockIn.Peek())
	if raw == "" {
		raw = "0"
	}
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			a.appLockErr.Set(T("Auto-lock must be 0 to 240 minutes."))
			return
		}
		n = n*10 + int(r-'0')
		if n > 240 {
			a.appLockErr.Set(T("Auto-lock must be 0 to 240 minutes."))
			return
		}
	}
	a.appLockErr.Set("")
	a.autoLockIn.Set(intString(n))
	a.cfgSave(func(store *config.Store) error { return store.SetAutoLockMinutes(n) })
}

func settingsSecondaryButton(label string) ui.Element {
	label = T(label)
	return ui.ButtonBase().Label(label).Style(s.Of(ghostStyle,
		s.MinHeight(32), s.Padding(5, 12), s.Radius(8),
		s.AlignSelf(s.Start), s.TextColor(s.Palette.Text),
		s.Background(chromeColor), s.BorderWidth(1), s.BorderColor(borderColor),
		s.Hover(s.Background(hoverColor), s.BorderColor(s.Palette.Accent)),
	)).Children(func() {
		ui.Text(label).Style(s.SingleLine(true))
	})
}

func (a *App) settingsProxy() {
	a.anchorBlock("outbound-proxy", func() {
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(T("Outbound proxy")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			segmentControl(a.proxyModeSel,
				[]string{T("System proxy"), T("No proxy"), T("Manual proxy")},
				[]string{"Proxy mode: System", "Proxy mode: None", "Proxy mode: Manual"},
				"Outbound proxy mode", false)
			ui.Show(func() bool { return a.proxyModeSel.Get() == 2 }, func() {
				ui.TextInput(a.proxyURLIn).Placeholder(T("http://127.0.0.1:8080 or socks5://...")).
					Label(T("Manual proxy URL")).Style(s.Width(s.Fill))
			})
			ui.Show(func() bool { return a.proxyErr.Get() != "" }, func() {
				ui.Text(a.proxyErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Wrap(true))
			})
			ui.Show(func() bool { return a.proxyNotice.Get() != "" }, func() {
				ui.Text(a.proxyNotice).Style(s.FontSize(12), s.TextColor(successColor), s.Wrap(true))
			})
			settingsSecondaryButton("Save proxy").OnClick(a.SaveProxySettings)
		})
	})
}

func (a *App) settingsSSHDiscovery() {
	a.anchorBlock("ssh-hosts", func() {
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(T("SSH host metadata")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Show(func() bool { return a.sshDiscover != nil }, func() {
				settingsSecondaryButton("Discover SSH hosts").Disabled(a.sshBusy.Get).OnClick(a.discoverSSHHosts)
			}, func() {
				ui.Text(T("SSH discovery is unavailable on this platform.")).Style(smallMuted)
			})
			ui.Show(func() bool { return a.sshBusy.Get() }, func() {
				ui.Text(T("Reading SSH host metadata…")).Style(smallMuted)
			})
			ui.Show(func() bool { return a.sshErr.Get() != "" }, func() {
				ui.Text(a.sshErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Wrap(true))
			})
			ui.Show(func() bool { return a.sshHint.Get() != "" }, func() {
				ui.Text(a.sshHint).Style(smallMuted)
			})
			ui.Dynamic(func() {
				list := a.sshHosts.Get()
				shown := 0
				for _, rec := range list {
					item := rec
					if shown >= 24 {
						ui.Text(T("Showing the first 24 SSH host entries.")).Style(smallMuted)
						break
					}
					shown++
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true),
						s.Padding(6, 6), s.Radius(8), s.Hover(s.Background(hoverColor))).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(120), s.Gap(0)).Children(func() {
							ui.Text(item.Alias).Style(s.FontWeight(s.Semibold), s.Wrap(true))
							meta := sshMetaText(&item)
							ui.Text(strings.TrimPrefix(meta, "SSH · ")).Style(smallMuted, s.Wrap(true))
						})
						ghostPillButtonNamed(Tf("Fill connection form for %s", item.Alias), T("Fill connection form")).
							Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
							OnClick(func() { a.fillHostFromSSH(item) })
					})
				}
			})
		})
	})
}

func (a *App) settingsDeviceProtection() {
	a.anchorBlock("device-protection", func() {
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(T("Device protection")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Switch(a.keepAwake, T("Keep awake while Amate is active"))
			ui.Show(func() bool { return a.keepAwakeErr.Get() != "" }, func() {
				ui.Text(a.keepAwakeErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Wrap(true))
			})
			ui.Switch(a.privacyOnBackground, T("Hide content when the app is in the background"))
			ui.Switch(a.appLockEnabled, T("Require unlock when returning to Amate"))
			ui.Show(func() bool { return !a.appLockIsUsable() }, func() {
				ui.Text(T("App lock is unavailable on this device.")).Style(smallMuted)
			})
			ui.Show(func() bool { return a.appLockEnabled.Get() }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(T("Auto-lock (minutes, 0 = off)")).Style(smallMuted, s.Grow(1), s.MinWidth(100), s.Wrap(true))
					ui.TextInput(a.autoLockIn).Label(T("Auto-lock minutes")).Style(s.Width(86))
					settingsSecondaryButton("Save auto-lock").OnClick(a.saveAutoLock)
				})
				settingsSecondaryButton("Lock now").OnClick(a.LockNow)
			})
			ui.Show(func() bool { return a.appLockErr.Get() != "" }, func() {
				ui.Text(a.appLockErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Wrap(true))
			})
		})
	})
}
