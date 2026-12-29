// Settings center and the first-run / offline cards.
//
// The settings view lives in the workspace column,
// Settings page over the main window): a tab strip switches between
// Connections (saved LAN hosts) and Appearance & About. It shares
// the ghost primitives, so it carries no default button chrome.
package ui

import (
	"fmt"
	"strings"

	"amate/internal/config"
	"amate/internal/protocol"
	"amate/internal/version"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appVersion is shown in the About section and shared with the CLI
// and MCP server through internal/version.
const appVersion = version.Number

// openSettings shows the settings view on section idx (0=Connections,
// 1=Appearance, 2=Agents, 3=Chat, 4=Sidebar, 5=Shortcuts, 6=About).
func (a *App) openSettings(tab int) {
	a.invalidateNotificationLookup()
	if !a.settingsOpen.Peek() {
		a.resetArmed.Set(false)
		a.settingsNotice.Set("")
	}
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.settingsTab.Set(tab)
	a.settingsOpen.Set(true)
	if tab == 2 && a.backend != nil && a.connState.Peek() == "online" {
		a.refreshHostInfo(a.connGen, a.backend)
		a.refreshSkillStatus(a.connGen, a.backend)
	}
}

func (a *App) closeSettings() {
	a.clearHostForm()
	a.resetArmed.Set(false)
	a.settingsDensityScroll = false
	a.settingsOpen.Set(false)
}

// --- workspace cards -----------------------------------------------------

// firstRunCard is the onboarding form shown when no host is configured.
// Zero red: nothing here is an error until the user actually tries to
// connect and fails.
func (a *App) firstRunCard() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.MinHeight(s.Percent(100)), s.Width(s.Fill),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
			ui.Column().Style(s.MaxWidth(460), s.Radius(12), s.Background(popoverColor),
				s.BorderWidth(1), s.BorderColor(borderColor),
				s.Shadow(shadowFloating),
				s.Padding(26), s.Gap(14)).Children(func() {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					iconTile(iconPty, s.Palette.Accent, 42, 22)
					ui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(T("Connect to amated")).Style(s.FontSize(20), s.FontWeight(s.Bold),
							s.LetterSpacing(-0.2))
						ui.Text(T("On the host run amated --addr 0.0.0.0:7777 --token <secret>, then enter that address and token here.")).
							Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
					})
				})
				fieldLabel("Host name (optional)")
				ui.TextInput(a.hostNameIn).Placeholder(T("nixos-box")).Label(T("Host name field"))
				fieldLabel("Daemon URL")
				ui.TextInput(a.daemonURLIn).Placeholder("http://192.168.1.10:7777").Label(T("Daemon URL field"))
				fieldLabel("Bearer token (optional)")
				ui.TextInput(a.tokenIn).Placeholder(T("Token")).Password(true).Label(T("Token field"))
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
					primaryButton("Connect & Save").OnClick(func() {
						a.onboardErr.Set("")
						a.Connect()
					})
					ghostButton("Paste connection details").OnClick(a.pasteConnectionDetailsFields)
					ghostButton("Use localhost (127.0.0.1:7777)").OnClick(func() {
						a.daemonURLIn.Set("http://127.0.0.1:7777")
						a.onboardErr.Set("")
						a.Connect()
					})
				})
			})
		})
	})
}

// offlineCard shows when a configured host cannot be reached. The
// sidebar only shows the amber dot + host name — never raw errors.
func (a *App) offlineCard() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.MinHeight(s.Percent(100)), s.Width(s.Fill),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
			ui.Column().Style(s.MaxWidth(460), s.Radius(12), s.Background(popoverColor),
				s.BorderWidth(1), s.BorderColor(borderColor),
				s.Shadow(shadowFloating),
				s.Padding(26), s.Gap(12)).Children(func() {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					iconTile(iconAlert, warningColor, 38, 20)
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(func() string {
							n := a.hostName.Get()
							if n == "" {
								n = connHost(a.endpointIn.Get())
							}
							return "Offline · " + n
						}).Style(s.FontSize(20), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(func() string { return connHost(a.endpointIn.Get()) }).Style(smallMuted)
					})
				})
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
					primaryButton("Retry").OnClick(a.RetryHost)
					ghostButton("Open Settings").OnClick(func() { a.openSettings(0) })
					ui.Show(a.localAvailable(), func() {
						ghostButton("Switch to Local").OnClick(a.connectLocal)
					})
				})
			})
		})
	})
}

// --- settings view ---------------------------------------------------------

var settingsSections = []struct {
	title string
	tab   int
}{
	{"Connections", 0},
	{"Appearance", 1},
	{"Agents", 2},
	{"Chat & Composer", 3},
	{"Sidebar", 4},
	{"Shortcuts", 5},
	{"About", 6},
}

// settingsNav renders the compact left navigation (a compact row
// on narrow layouts) with a selected-segment highlight.
func (a *App) settingsNav(horizontal bool) {
	btn := func(title string, tab int) {
		ui.ButtonBase().Label(title).Style(s.Dynamic(func() s.Attr {
			base := s.Of(ghostStyle, s.Justify(s.Start), s.MinWidth(0), microMotion())
			if horizontal {
				base = s.Of(base, s.Padding(5, 4), s.MinHeight(30), s.NoShrink(true))
			} else {
				base = s.Of(base, s.Width(s.Fill))
			}
			if a.settingsTab.Get() == tab {
				return s.Of(base, s.Background(popoverColor), s.TextColor(s.Palette.Text),
					s.FontWeight(s.Semibold))
			}
			return base
		})).OnClick(func() { a.openSettings(tab) }).Children(func() {
			ui.Text(T(title)).Style(s.SingleLine(true))
		})
	}
	if horizontal {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(2), s.GapY(3), s.Padding(4), s.Radius(12),
			s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			for _, sec := range settingsSections {
				btn(sec.title, sec.tab)
			}
		})
		return
	}
	ui.Column().Style(s.Width(168), s.Gap(2), s.Padding(6), s.Radius(12),
		s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		for _, sec := range settingsSections {
			btn(sec.title, sec.tab)
		}
	})
}

// settingsView replaces the workspace column while open: header with
// Back + close, a seven-section navigation, and the scrollable
// section body. Wide layouts use a left nav; phones use a wrapped
// top nav.
func (a *App) settingsView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Padding(10)).Children(func() {
		headerBtn := func(ic *ui.SVG, label, tip string) ui.Element {
			if a.narrowViewport() {
				return ghostIconButtonNarrow(ic, label).Tooltip(tip)
			}
			return iconButton(ic, label).Tooltip(tip)
		}
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 2)).Children(func() {
			headerBtn(iconChevronLeft, "Back to workspace", T("Back")).
				OnClick(a.closeSettings)
			ui.Text(T("Settings")).Style(s.FontSize(19), s.FontWeight(s.Bold),
				s.LetterSpacing(-0.2), s.Grow(1))
			headerBtn(iconClose, "Close settings", T("Close")).OnClick(a.closeSettings)
		})
		search := ui.TextInput(a.settingsSearch).Placeholder(T("Search settings…"))
		search.Search().Label(T("Search settings")).Style(s.Width(s.Fill))
		ui.DynamicOn(a.settingsSearch.Get, func(q string) {
			if strings.TrimSpace(q) != "" {
				a.settingsSearchResults(q)
				return
			}
			ui.DynamicOn(a.winSize.Get, func(sz ui.Size) {
				wide := sz.Width >= 720
				body := func() {
					ui.ScrollView().Label(T("Settings content")).Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.DynamicOn(a.settingsTab.Get, func(tab int) {
							a.settingsFocusLabel.Get()
							switch tab {
							case 1:
								a.settingsAppearance()
							case 2:
								a.settingsAgents()
							case 3:
								a.settingsChatComposer()
							case 4:
								a.settingsSidebar()
							case 5:
								a.settingsShortcuts()
							case 6:
								a.settingsAbout()
							default:
								a.settingsConnections()
							}
						})
					})
				}
				if wide {
					ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(12),
						s.Align(s.Stretch)).Children(func() {
						a.settingsNav(false)
						body()
					})
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
					a.settingsNav(true)
					body()
				})
			})
		})
		a.actionErrorStrip()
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
	a.anchorBlock("connections", func() {
		ui.Column().Style(s.Gap(8), s.MaxWidth(560), s.Width(s.Fill)).Children(func() {
			ui.Text(T("Saved hosts")).Style(s.FontWeight(s.Semibold))
			// The built-in desktop host pins to the top — read-only, no
			// delete, always present when the local daemon booted.
			ui.Show(a.localAvailable(), func() {
				ui.Row().Style(s.Of(surfaceCard(8, 10), s.Align(s.Center), s.Gap(8),
					s.Width(s.Fill))).Children(func() {
					ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.Dynamic(func() s.Attr {
						if a.isConnectedURL(a.localURL) {
							return s.TextColor(successColor)
						}
						return s.TextColor(s.Palette.TextMuted)
					}))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(localHostName).Style(s.FontWeight(s.Semibold))
							ui.Text(T("Built-in")).Style(neutralBadge())
							ui.Show(func() bool { return a.isConnectedURL(a.localURL) }, func() {
								ui.Text(T("Active")).Style(softBadge(successColor))
							})
						})
						ui.Text(T("In-process amated · this machine")).Style(smallMuted)
					})
					ui.Show(func() bool { return !a.isConnectedURL(a.localURL) }, func() {
						ghostPillButton("Switch to Local").OnClick(a.connectLocal)
					})
				})
				ui.Show(func() bool { return a.isConnectedURL(a.localURL) }, func() {
					ui.DynamicOn(a.hostInfo.Get, func(infoPtr *protocol.HostInfo) {
						if infoPtr == nil || len(infoPtr.Addresses) == 0 {
							return
						}
						ui.Column().Style(surfaceCard(10, 12), s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text(T("This machine's LAN addresses")).Style(s.FontWeight(s.Semibold))
							for _, addr := range infoPtr.Addresses {
								ui.Text(candidateHostURL(addr, "7777")).Selectable().Style(s.FontSize(12), s.Font("monospace"))
							}
							ui.Text(T("The built-in daemon only listens on 127.0.0.1. To connect a phone, run amated on this machine with --addr 0.0.0.0:7777 and a secret token.")).
								Style(smallMuted)
							ghostPillButton("Copy amated command").OnClick(a.copyAmatedLANCommand)
						})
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
					ui.Text(T("No saved hosts yet. Add one below.")).Style(muted)
					return
				}
				for _, h := range hosts {
					host := h
					ui.Row().Style(s.Of(surfaceCard(8, 10), s.Align(s.Center), s.Gap(8),
						s.Width(s.Fill), s.Wrap(true))).Children(func() {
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
									ui.Text(T("Active")).Style(softBadge(successColor))
								})
							})
							ui.Text(connHost(host.URL)).Style(smallMuted)
							ui.Show(func() bool { return host.LastDiscovery != nil }, func() {
								ui.Text(Tf("Last SSH metadata: %s", sshMetaText(host.LastDiscovery))).Style(smallMuted)
							})
						})
						ui.Show(func() bool { return !a.isConnectedURL(host.URL) }, func() {
							ghostPillButtonNamed("Connect "+firstNonEmpty(host.Name, host.URL), "Connect").
								Style(s.Of(ghostPillStyle, s.MinHeight(28))).
								OnClick(func() { a.connectHost(host) })
						})
						ghostPillButtonNamed(Tf("Test %s", firstNonEmpty(host.Name, host.URL)), T("Test")).
							Style(s.Of(ghostPillStyle, s.MinHeight(28))).
							OnClick(func() { a.testSavedHost(host) })
						iconButton(iconCopy, Tf("Copy connection details for %s", firstNonEmpty(host.Name, host.URL))).
							Tooltip(T("Copy connection details")).
							OnClick(func() { a.copyHostConnection(host) })
						iconButton(iconEdit, Tf("Edit %s", firstNonEmpty(host.Name, host.URL))).Tooltip(T("Edit")).
							OnClick(func() { a.editHost(host) })
						iconButton(iconClose, Tf("Delete %s", firstNonEmpty(host.Name, host.URL))).Tooltip(T("Delete")).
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
			ui.Show(func() bool { return a.hostTesting.Get() != "" }, func() {
				ui.Text(a.hostTesting).Style(smallMuted)
			})
			ui.Show(func() bool { return a.hostTest.Get() != "" }, func() {
				ui.Text(a.hostTest).Style(smallMuted)
			})
			ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill)).Children(func() {
				ui.Text(func() string {
					if a.editHostID.Get() != "" {
						return T("Edit host")
					}
					return T("Add host")
				}).Style(s.FontSize(14), s.FontWeight(s.Semibold))
				fieldLabel("Name")
				ui.TextInput(a.hostFormName).Placeholder(T("nixos-box")).Label(T("Host name field"))
				fieldLabel("URL")
				ui.TextInput(a.hostFormURL).Placeholder("http://192.168.1.10:7777").Label(T("Daemon URL field"))
				fieldLabel("Token (optional)")
				ui.TextInput(a.hostFormToken).Placeholder(T("Token")).Password(true).Label(T("Token field"))
				ui.Show(func() bool { return a.hostFormErr.Get() != "" }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Radius(8),
						s.Background(dangerSoftColor), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
						ui.Text(a.hostFormErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
							s.Grow(1), s.MinWidth(0), s.Wrap(true))
					})
				})
				ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
					ghostButton("Paste connection details").OnClick(a.pasteConnectionDetailsHostForm)
					ui.PrimaryButton(func() string {
						if a.editHostID.Get() != "" {
							return T("Save")
						}
						return T("Add host")
					}).OnClick(a.saveHostForm)
					ui.Show(func() bool { return a.editHostID.Get() != "" }, func() {
						ghostButton("Cancel edit").OnClick(a.clearHostForm)
					})
				})
			})
		})
	})
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(560), s.Gap(8)).Children(func() {
		a.settingsProxy()
		a.settingsSSHDiscovery()
		a.settingsDeviceProtection()
		ui.ButtonBase().Label(T("Advanced")).Style(s.Of(surfaceCard(10, 12), s.Width(s.Fill),
			s.Justify(s.Start), s.Hover(s.Background(hoverColor)))).
			OnClick(func() { a.advancedOpen.Set(!a.advancedOpen.Peek()) }).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(T("Advanced")).Style(s.FontWeight(s.Semibold))
				ui.Spacer()
				ui.Text(func() string {
					if a.advancedOpen.Get() {
						return T("Hide")
					}
					return T("Show")
				}).Style(smallMuted)
			})
		})
		ui.Show(a.advancedOpen.Get, func() {
			a.settingsExternalApps()
			a.settingsServerAdmin()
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
	a.pendingSSH = nil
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
		intent:    intentSave,
		hostID:    a.editHostID.Peek(),
		name:      strings.TrimSpace(a.hostFormName.Peek()),
		url:       u,
		token:     strings.TrimSpace(a.hostFormToken.Peek()),
		discovery: a.pendingSSH,
	})
}

// settingsSidebar renders sidebar grouping / Needs you toggles and
// split-width reset for the current host.
func (a *App) settingsSidebar() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Text(T("Sidebar")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(10)).Children(func() {
			a.anchorBlock("sidebar-grouped", func() {
				ui.Switch(a.sidebarGrouped, T("Group sessions by Workspace (folder)"))
				ui.Switch(a.showBranchStatus, T("Show branch and status badges"))
				ui.Switch(a.showNeedsYou, T("Show Needs You section"))
				ui.Text(T("Needs You reminders appear in the sidebar, the phone top bar, and the session list when an agent is blocked on you.")).Style(smallMuted)
			})
			ui.Box().Style(s.Height(1), s.Background(borderColor))
			a.anchorBlock("notifications", func() {
				ui.Switch(a.notificationsOn, T("Desktop notifications for background sessions"))
				ui.Text(T("Notifies you when a session that is not open needs your input, finishes, or fails.")).Style(smallMuted)
			})
		})
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		ui.Text(T("Split widths")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ghostButton("Reset split widths").OnClick(func() {
				a.sidebarWidth.Set(config.DefaultSidebarWidth)
				a.inspWidth.Set(config.DefaultInspectorWidth)
				a.resetPaneLayout()
			})
		})
	})
}

// settingsChoices renders a radio group as wrapping segments so all
// labels stay reachable at large font sizes on phones while keeping
// arrow-key navigation and assistive selection semantics.
func (a *App) settingsChoices(selected *ui.Signal[int], group string, labels []string) ui.Element {
	row, _ := a.settingsChoiceElements(selected, group, labels)
	return row
}

func (a *App) settingsChoiceElements(selected *ui.Signal[int], group string, labels []string) (ui.Element, []ui.Element) {
	seg := ui.SegmentedBase(selected)
	items := make([]ui.Element, 0, len(labels))
	seg.Group.Label(group).Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true), s.Align(s.Center)).Children(func() {
		for _, label := range labels {
			name := label
			item := seg.Segment().Label(name).Style(s.Of(
				s.MinHeight(32), s.Padding(5, 10), s.Radius(8), s.FontSize(13),
				s.Background(chromeColor), s.TextColor(s.Palette.TextMuted),
				s.BorderWidth(1), s.BorderColor(s.Transparent),
				s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
				s.Pressed(s.Background(selectedColor), s.TextColor(s.Palette.Text)),
				s.Checked(s.Background(popoverColor), s.TextColor(s.Palette.Text),
					s.FontWeight(s.Medium), s.BorderColor(s.Palette.Accent)),
				microMotion(),
			))
			item.Children(func() {
				ui.Text(name).Style(s.SingleLine(true))
			})
			items = append(items, item)
		}
	})
	return seg.Group, items
}

// selectThemeIndex applies one of the five persisted schemes live.
func (a *App) selectThemeIndex(idx int) {
	list := themeSchemeList()
	if idx < 0 || idx >= len(list) {
		return
	}
	sc := list[idx]
	if sc.Key == a.currentScheme {
		return
	}
	a.applyTheme(sc.Key, sc.Key)
}

// settingsAppearance renders the five color schemes, font size and
// density controls.
func (a *App) settingsAppearance() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		a.anchorBlock("theme", func() {
			ui.Text(T("Theme")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			for i, sc := range themeSchemeList() {
				scheme := sc
				ui.ButtonBase().Label(Tf("Theme: %s", scheme.Label)).Style(s.Dynamic(func() s.Attr {
					base := s.Of(s.Width(s.Fill), s.Padding(8, 10), s.Radius(12),
						s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor),
						s.Hover(s.Background(hoverColor)), microMotion())
					if a.themeName.Get() == scheme.Key {
						return s.Of(base, s.BorderColor(s.Palette.Accent),
							s.Background(accentSoftColor))
					}
					return base
				})).OnClick(func() { a.selectThemeIndex(i) }).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.Row().Style(s.Gap(0), s.Radius(6), s.Overflow(s.Clip),
							s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
							for _, c := range []s.Color{scheme.Bg, scheme.Chrome, scheme.Accent, scheme.Text} {
								ui.Box().Style(s.Width(13), s.Height(26), s.Background(c))
							}
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
							ui.Text(scheme.Label).Style(s.FontWeight(s.Semibold), s.SingleLine(true))
							ui.Text(scheme.Desc).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
								s.SingleLine(true), s.Ellipsis("…"))
						})
						ui.Show(func() bool { return a.themeName.Get() == scheme.Key }, func() {
							ui.Row().Style(softBadge(successColor), s.Gap(3), s.Align(s.Center)).Children(func() {
								ui.Icon(iconCheck).Style(s.Width(9), s.Height(9), s.TextColor(successColor))
								ui.Text(T("Active")).Style(s.FontSize(10), s.FontWeight(s.Semibold),
									s.TextColor(successColor))
							})
						})
					})
				})
			}
		})
		a.anchorBlock("ui-font", func() {
			ui.Text(T("Interface font size")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			a.settingsChoices(a.fontSel, "Font size", []string{"12", "13", "14", "15", "16", "17", "18"})
		})
		a.anchorBlock("density", func() {
			ui.Text(T("Interface density")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			_, densityChoices := a.settingsChoiceElements(a.densitySel, "Density",
				[]string{"Compact", "Comfortable", "Spacious"})
			if a.settingsDensityScroll {
				a.settingsDensityScroll = false
				if sel := a.densitySel.Peek(); sel >= 0 && sel < len(densityChoices) {
					densityChoices[sel].ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Center})
				}
			}
			ui.Text(T("Spacing, row heights and control padding follow density across the whole workbench.")).Style(smallMuted)
		})
		a.anchorBlock("language", func() {
			ui.Text(T("Interface language")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			a.settingsChoices(a.languageSel, "Language", []string{languageLabel(LangEnglish), languageLabel(LangChinese)})
		})
		a.anchorBlock("code-font", func() {
			ui.Text(T("Terminal & code font size")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				codeStep := func(symbol, label string, delta float32) ui.Element {
					return ui.ButtonBase().Label(label).Style(s.Of(ghostPillStyle,
						s.Width(32), s.Height(32), s.MinHeight(32),
						s.Align(s.Center), s.Justify(s.Center),
					)).OnClick(func() { a.adjustCodeFont(delta) }).Children(func() {
						ui.Text(symbol).Style(s.SingleLine(true), s.FontSize(14))
					})
				}
				codeStep("−", "Decrease code font", -1)
				ui.Text(func() string { return fmt.Sprintf("%.0f px", a.codeFontSel.Get()) }).
					Style(s.Font("monospace"), s.FontWeight(s.Semibold), s.Padding(3, 8))
				codeStep("+", "Increase code font", 1)
				ui.Text(T("10–22 px")).Style(smallMuted)
			})
			ui.Text(T("Applies to Markdown code blocks, the file viewer, and terminals.")).Style(smallMuted)
		})
		a.anchorBlock("reduce-motion", func() {
			ui.Switch(a.reduceMotion, T("Reduce motion"))
			ui.Text(T("Shortens or removes transitions, breathing dots, and smooth scrolling.")).Style(smallMuted)
		})
		a.anchorBlock("terminal-prefs", func() {
			ui.Text(T("Terminal")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
			ui.TextInput(a.termShellIn).Placeholder(T("Shell executable (leave empty for system default)")).
				Label(T("Terminal shell")).Style(s.Width(s.Fill))
			ui.TextInput(a.termFontIn).Placeholder(T("Terminal font family (for example JetBrains Mono)")).
				Label(T("Terminal font family")).Style(s.Width(s.Fill))
			ui.Switch(a.optionAsMeta, T("Option key acts as Meta"))
			ui.Switch(a.copyOnSelect, T("Copy selection to clipboard on select"))
			ui.Text(T("Shell applies to new shell terminals; font and key options apply to terminals opened after changing them.")).Style(smallMuted)
		})
	})
}

// settingsAbout renders version, host OS/arch, daemon status and the
// project URL (never raw credentials).
func (a *App) settingsAbout() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			iconTile(iconPty, s.Palette.Accent, 42, 22)
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(T("About Amate")).Style(s.FontSize(18), s.FontWeight(s.Bold),
					s.LetterSpacing(-0.2))
				ui.Text(fmt.Sprintf("Amate %s", appVersion)).Style(s.FontSize(12),
					s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.DynamicOn(a.hostInfo.Get, func(infoPtr *protocol.HostInfo) {
				if infoPtr == nil || infoPtr.OS == "" {
					ui.Text(T("Host: not available")).Style(smallMuted)
					return
				}
				ui.Text(Tf("Host: %s/%s · home %s", infoPtr.OS, infoPtr.Arch, firstNonEmpty(infoPtr.HomeDir, "unknown"))).Style(smallMuted)
				ui.Text(Tf("Daemon workspace root: %s", firstNonEmpty(infoPtr.DefaultRoot, "not reported"))).Style(smallMuted)
			})
			ui.Text(func() string {
				host := connHost(a.endpointIn.Get())
				switch a.connectionStateKey() {
				case "online":
					return "Daemon: " + host + " — healthy"
				case "reconnecting":
					return "Daemon: " + host + " — session stream reconnecting"
				case "token-rejected":
					return "Daemon: " + host + " — token rejected"
				case "offline":
					return "Daemon: " + host + " — unreachable"
				case "connecting":
					return "Daemon: " + host + " — connecting…"
				default:
					return "Daemon: not configured"
				}
			}).Style(smallMuted)
			ui.Text(func() string {
				if a.localAvailable() && a.isConnectedURL(a.localURL) {
					return "Connection mode: built-in Local daemon on this machine"
				}
				return "Connection mode: saved LAN host"
			}).Style(smallMuted)
			ui.Text(a.settingsPresetSummary()).Style(smallMuted)
			ui.Text("https://github.com/Mintpix/Amate").Selectable().Style(s.FontSize(12),
				s.TextColor(s.Palette.Accent))
		})
		a.anchorBlock("about-updates", func() {
			a.updatesCard()
			a.settingsResetCard()
		})
	})
}
