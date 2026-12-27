// Settings center and the first-run / offline cards.
//
// The settings view lives in the workspace column (like Condr's
// Settings page over the main window): a tab strip switches between
// Connections (saved LAN hosts) and Appearance & About. It shares
// the ghost primitives, so it carries no default button chrome.
package ui

import (
	"fmt"
	"strings"

	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appVersion is shown in the About section; main.go keeps it in step
// with const version (they are bumped together at release time).
const appVersion = "0.2.2"

// openSettings shows the settings view on tab idx (0=Connections,
// 1=Appearance & About).
func (a *App) openSettings(tab int) {
	a.settingsTab.Set(tab)
	a.settingsOpen.Set(true)
}

func (a *App) closeSettings() {
	a.clearHostForm()
	a.settingsOpen.Set(false)
}

// --- workspace cards -----------------------------------------------------

// firstRunCard is the onboarding form shown when no host is configured.
// Zero red: nothing here is an error until the user actually tries to
// connect and fails.
func (a *App) firstRunCard() {
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.MaxWidth(440), s.Radius(12), s.Background(popoverColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Padding(28), s.Gap(14)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Icon(iconPty).Style(s.Width(28), s.Height(28), s.TextColor(s.Palette.Accent))
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text("Connect to amated").Style(s.FontSize(17), s.FontWeight(s.Semibold))
					ui.Text("Enter your LAN daemon address (e.g. http://192.168.1.10:7777). No QR pairing required.").
						Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
				})
			})
			fieldLabel("Host name (optional)")
			ui.TextInput(a.hostNameIn).Placeholder("nixos-box").Label("Host name field")
			fieldLabel("Daemon URL")
			ui.TextInput(a.daemonURLIn).Placeholder("http://192.168.1.10:7777").Label("Daemon URL field")
			fieldLabel("Bearer token (optional)")
			ui.TextInput(a.tokenIn).Placeholder("Token").Password(true).Label("Token field")
			ui.Show(func() bool { return a.onboardErr.Get() != "" }, func() {
				ui.Text(a.onboardErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
				ghostPillButton("Details").OnClick(func() { a.offlineDetail.Set(!a.offlineDetail.Peek()) })
				ui.Show(a.offlineDetail.Get, func() {
					ui.Text(a.connDetail).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
				})
			})
			ui.Show(func() bool { return a.persistErr.Get() != "" }, func() {
				ui.Text(a.persistErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
			})
			ui.Column().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.PrimaryButton("Connect & Save").OnClick(func() {
					a.onboardErr.Set("")
					a.Connect()
				})
				ghostButton("Use localhost (127.0.0.1:7777)").OnClick(func() {
					a.daemonURLIn.Set("http://127.0.0.1:7777")
					a.onboardErr.Set("")
					a.Connect()
				})
			})
		})
	})
}

// offlineCard shows when a configured host cannot be reached. The
// sidebar only shows the amber dot + host name — never raw errors.
func (a *App) offlineCard() {
	ui.Column().Style(s.Align(s.Center), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.MaxWidth(440), s.Radius(12), s.Background(popoverColor),
			s.BorderWidth(1), s.BorderColor(borderColor),
			s.Padding(28), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Icon(iconDot).Style(s.Width(10), s.Height(10), s.TextColor(warningColor))
				ui.Text(func() string {
					n := a.hostName.Get()
					if n == "" {
						n = connHost(a.endpointIn.Get())
					}
					return "Offline · " + n
				}).Style(s.FontSize(16), s.FontWeight(s.Semibold))
			})
			ui.Text(func() string { return connHost(a.endpointIn.Get()) }).Style(smallMuted)
			ui.Text(func() string {
				if e := a.connErr.Get(); e != "" {
					return e
				}
				return "The daemon did not answer."
			}).Style(s.FontSize(12))
			ui.Show(func() bool { return a.connDetail.Get() != "" }, func() {
				ghostPillButton("Details").OnClick(func() { a.offlineDetail.Set(!a.offlineDetail.Peek()) })
				ui.Show(a.offlineDetail.Get, func() {
					ui.Text(a.connDetail).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Ellipsis("…"))
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton("Retry").OnClick(a.RetryHost)
				ghostButton("Open Settings").OnClick(func() { a.openSettings(0) })
				ui.Show(a.localAvailable(), func() {
					ghostButton("Switch to Local").OnClick(a.connectLocal)
				})
			})
		})
	})
}

// --- settings view ---------------------------------------------------------

// settingsView replaces the workspace column while open: header with
// Back + tabs, then the tab body. Same on desktop, tablet and phone.
func (a *App) settingsView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Padding(10)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			iconButton(iconChevronLeft, "Back to workspace").Tooltip("Back").
				OnClick(a.closeSettings)
			ui.Text("Settings").Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Spacer()
			ui.Segmented(a.settingsTab, "Connections", "Appearance & About").Label("Settings section")
		})
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			ui.DynamicOn(a.settingsTab.Get, func(tab int) {
				if tab == 1 {
					a.settingsAppearance()
				} else {
					a.settingsConnections()
				}
			})
		})
		// A save that failed after a live connect shows here — amber,
		// not a red wall.
		ui.Show(func() bool { return a.persistErr.Get() != "" }, func() {
			ui.Text(a.persistErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		})
	})
}

// settingsConnections lists saved hosts with actions and the
// add/edit form below.
func (a *App) settingsConnections() {
	ui.Column().Style(s.Gap(8), s.MaxWidth(560), s.Width(s.Fill)).Children(func() {
		ui.Text("Saved hosts").Style(s.FontWeight(s.Semibold))
		// The built-in desktop host pins to the top — read-only, no
		// delete, always present when the local daemon booted.
		ui.Show(a.localAvailable(), func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(6, 8), s.Radius(6),
				s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
					if a.isConnectedURL(a.localURL) {
						return s.TextColor(successColor)
					}
					return s.TextColor(s.Palette.TextMuted)
				}))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(localHostName).Style(s.FontWeight(s.Semibold))
						ui.Text("Built-in").Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
						ui.Show(func() bool { return a.isConnectedURL(a.localURL) }, func() {
							ui.Text("Active").Style(s.FontSize(10), s.TextColor(successColor))
						})
					})
					ui.Text("In-process amated · this machine").Style(smallMuted)
				})
				ui.Show(func() bool { return !a.isConnectedURL(a.localURL) }, func() {
					ghostPillButton("Switch to Local").OnClick(a.connectLocal)
				})
			})
		})
		// Rebuild the saved-host list whenever hostsVer moves (add /
		// edit / delete). No derived key holds credential material.
		ui.DynamicOn(a.hostsVer.Get, func(_ int) {
			store := a.cfg()
			var hosts []config.HostConfig
			if store != nil {
				hosts = store.Hosts()
			}
			if len(hosts) == 0 {
				ui.Text("No saved hosts yet. Add one below.").Style(muted)
				return
			}
			for _, h := range hosts {
				host := h
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(6, 8), s.Radius(6),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
						if a.isConnectedURL(host.URL) {
							return s.TextColor(successColor)
						}
						return s.TextColor(s.Palette.TextMuted)
					}))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(firstNonEmpty(host.Name, connHost(host.URL))).Style(s.FontWeight(s.Semibold))
							ui.Show(func() bool { return a.isConnectedURL(host.URL) }, func() {
								ui.Text("Active").Style(s.FontSize(10), s.TextColor(successColor))
							})
						})
						ui.Text(connHost(host.URL)).Style(smallMuted)
					})
					ui.Show(func() bool { return !a.isConnectedURL(host.URL) }, func() {
						ghostPillButtonNamed("Connect "+firstNonEmpty(host.Name, host.URL), "Connect").
							OnClick(func() { a.connectHost(host) })
					})
					iconButton(iconEdit, "Edit "+firstNonEmpty(host.Name, host.URL)).Tooltip("Edit").
						OnClick(func() { a.editHost(host) })
					iconButton(iconClose, "Delete "+firstNonEmpty(host.Name, host.URL)).Tooltip("Delete").
						OnClick(func() {
							a.cfgSave(func(st *config.Store) error {
								_, err := st.DeleteHost(host.ID)
								return err
							})
							if a.editHostID.Peek() == host.ID {
								a.clearHostForm()
							}
							a.reloadHosts()
						})
				})
			}
		})
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		ui.Text(func() string {
			if a.editHostID.Get() != "" {
				return "Edit host"
			}
			return "Add host"
		}).Style(s.FontWeight(s.Semibold))
		fieldLabel("Name")
		ui.TextInput(a.hostFormName).Placeholder("nixos-box").Label("Host name field")
		fieldLabel("URL")
		ui.TextInput(a.hostFormURL).Placeholder("http://192.168.1.10:7777").Label("Daemon URL field")
		fieldLabel("Token (optional)")
		ui.TextInput(a.hostFormToken).Placeholder("Token").Password(true).Label("Token field")
		ui.Show(func() bool { return a.hostFormErr.Get() != "" }, func() {
			ui.Text(a.hostFormErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton(func() string {
				if a.editHostID.Get() != "" {
					return "Save"
				}
				return "Add host"
			}).OnClick(a.saveHostForm)
			ui.Show(func() bool { return a.editHostID.Get() != "" }, func() {
				ghostButton("Cancel edit").OnClick(a.clearHostForm)
			})
		})
	})
}

// reloadHosts bumps the list version so the saved-host section rebuilds.
func (a *App) reloadHosts() {
	a.hostsVer.Set(a.hostsVer.Peek() + 1)
}

// clearHostForm wipes the Settings host editor completely — id,
// fields and errors — so an abandoned edit can never leak data.
func (a *App) clearHostForm() {
	a.editHostID.Set("")
	a.hostFormName.Set("")
	a.hostFormURL.Set("")
	a.hostFormToken.Set("")
	a.hostFormErr.Set("")
}

// connectHost selects host and dials it — a host-intent connect that
// only re-selects the record on success.
func (a *App) connectHost(h config.HostConfig) {
	a.clearHostForm()
	a.closeSettings()
	a.connectAs(connectReq{intent: intentHost, hostID: h.ID, name: h.Name, url: h.URL, token: h.Token})
}

// editHost fills the isolated Settings edit form from an existing host.
func (a *App) editHost(h config.HostConfig) {
	a.editHostID.Set(h.ID)
	a.hostFormName.Set(h.Name)
	a.hostFormURL.Set(h.URL)
	a.hostFormToken.Set(h.Token)
	a.hostFormErr.Set("")
}

// saveHostForm validates the add/edit form and routes it through the
// unified connect path: intentSave upserts+activates only after a
// healthy dial, so an edit that can no longer reach the host keeps the
// old record on disk. The host list refreshes via applyConnectIntent.
func (a *App) saveHostForm() {
	u := strings.TrimSpace(a.hostFormURL.Peek())
	if u == "" {
		a.hostFormErr.Set("Daemon URL is required")
		return
	}
	if bad := badHostURL(u); bad != "" {
		a.hostFormErr.Set(bad)
		return
	}
	if a.cfg() == nil {
		a.hostFormErr.Set("settings are not persisted on this platform")
		return
	}
	a.hostFormErr.Set("")
	a.connectAs(connectReq{
		intent: intentSave,
		hostID: a.editHostID.Peek(),
		name:   strings.TrimSpace(a.hostFormName.Peek()),
		url:    u,
		token:  strings.TrimSpace(a.hostFormToken.Peek()),
	})
}

// settingsAppearance renders theme, font size and the About block.
func (a *App) settingsAppearance() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(560), s.Width(s.Fill)).Children(func() {
		ui.Text("Theme").Style(s.FontWeight(s.Semibold))
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Segmented(a.themeSel, "Dark", "Light").Label("Theme")
		})
		ui.Text("Font size").Style(s.FontWeight(s.Semibold))
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Segmented(a.fontSel, "13", "14", "15", "16").Label("Font size")
		})
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		ui.Text("About").Style(s.FontWeight(s.Semibold))
		ui.Text(fmt.Sprintf("Amate %s", appVersion)).Style(s.FontSize(13))
		ui.Text(func() string {
			host := connHost(a.endpointIn.Get())
			switch a.connState.Get() {
			case "online":
				return "Daemon: " + host + " — healthy"
			case "offline":
				return "Daemon: " + host + " — unreachable"
			case "connecting":
				return "Daemon: " + host + " — connecting…"
			default:
				return "Daemon: not configured"
			}
		}).Style(smallMuted)
	})
}
