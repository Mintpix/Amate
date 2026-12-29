// Agents settings: host executable diagnostics, path overrides, and
// saved-host connectivity tests.
package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"amate/internal/client"
	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// refreshHostInfo fetches /api/v1/host/info for the current live
// connection; stale replies are dropped by sequence number.
func (a *App) refreshHostInfo(gen int, b Backend) {
	if b == nil {
		return
	}
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.hostInfoSeq++
	seq := a.hostInfoSeq
	a.hostInfoBusy.Set(true)
	var info protocol.HostInfo
	var err error
	a.guarded(gen, func() {
		info, err = b.HostInfo(ctx)
	}, nil, func() {
		if seq != a.hostInfoSeq {
			return
		}
		a.hostInfoBusy.Set(false)
		if err != nil {
			a.hostInfoErr.Set("Host info unavailable")
			return
		}
		a.hostInfoErr.Set("")
		a.hostInfo.Set(&info)
		if a.hasSessionEventsCapability() {
			a.startSessionEvents(gen, b)
		}
	})
}

// saveAgentPaths persists pi/agy executable overrides, tells the
// desktop host to apply them to the in-process Local daemon, and
// refreshes host diagnostics.
func (a *App) saveAgentPaths() {
	store := a.cfg()
	if store == nil {
		a.agentPathOK.Set(false)
		a.agentPathMsg.Set("Agent path settings are not persisted on this platform")
		return
	}
	pi := strings.TrimSpace(a.piPathIn.Peek())
	agy := strings.TrimSpace(a.agyPathIn.Peek())
	a.piPathIn.Set(pi)
	a.agyPathIn.Set(agy)
	saved := true
	var saveErr error
	a.cfgSave(func(st *config.Store) error {
		if err := st.SetAgentPaths(pi, agy); err != nil {
			saved = false
			saveErr = err
			return err
		}
		return nil
	})
	if !saved {
		msg := "Could not save agent paths"
		if saveErr != nil {
			msg += ": " + saveErr.Error()
		}
		a.agentPathOK.Set(false)
		a.agentPathMsg.Set(msg)
		return
	}
	if a.onAgentPathsChange != nil {
		a.onAgentPathsChange(pi, agy)
	}
	a.agentPathOK.Set(true)
	a.agentPathMsg.Set("Agent paths saved")
	if a.backend != nil && a.connState.Peek() == "online" {
		a.refreshHostInfo(a.connGen, a.backend)
	}
}

// hostExecBadge returns the short status word for one resolved agent.
func hostExecBadge(path string, found, isShim, resolved bool) string {
	if !found || path == "" {
		return "not found"
	}
	if isShim && resolved {
		return "shim resolved"
	}
	if isShim {
		return "shim"
	}
	return "found"
}

func hostExecTone(path string, found, isShim, resolved bool) s.Color {
	switch hostExecBadge(path, found, isShim, resolved) {
	case "found", "shim resolved":
		if isShim {
			return warningColor
		}
		return successColor
	case "shim":
		return warningColor
	default:
		return s.Palette.TextMuted
	}
}

func (a *App) hostExecRow(name, path string, found, isShim, resolved bool) {
	badge := hostExecBadge(path, found, isShim, resolved)
	tone := hostExecTone(path, found, isShim, resolved)
	ui.Column().Style(surfaceCard(10, 12), s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Semibold))
			ui.Text(badge).Style(softBadge(tone))
			ui.Spacer()
		})
		display := path
		if display == "" {
			display = "No executable detected"
		}
		ui.Text(display).Style(s.Font("monospace"), s.FontSize(11),
			s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
	})
}

// settingsAgents renders the Agents section: live host detection,
// persisted path overrides, and default agent/approval choices.
func (a *App) settingsAgents() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Text(T("Detected executables")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Show(func() bool { return a.hostInfoErr.Get() != "" }, func() {
			ui.Text(a.hostInfoErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		})
		ui.Show(a.hostInfoBusy.Get, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(iconDot).Style(s.Width(8), s.Height(8), s.TextColor(s.Palette.Accent))
				ui.Text(T("Detecting pi and agy on the host…")).Style(smallMuted)
			})
		})
		ui.DynamicOn(a.hostInfo.Get, func(infoPtr *protocol.HostInfo) {
			if infoPtr == nil {
				ui.Text(T("Connect to a host to inspect its installed agents.")).Style(smallMuted)
				return
			}
			info := *infoPtr
			if info.OS == "" && info.PiPath == "" && info.AgyPath == "" {
				ui.Text(T("Connect to a host to inspect its installed agents.")).Style(smallMuted)
				return
			}
			a.hostExecRow("pi", info.PiPath, info.PiFound, info.PiIsShim, info.PiShimResolved)
			a.hostExecRow("agy", info.AgyPath, info.AgyFound, info.AgyIsShim, info.AgyShimResolved)
			for _, warning := range info.Warnings {
				w := warning
				ui.Text(w).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
			}
		})
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		a.anchorBlock("agents-paths", a.settingsAgentPaths)
		a.anchorBlock("agent-skill", a.settingsSkill)
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		a.anchorBlock("agent-defaults", func() {
			ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Text(T("Defaults")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
				ui.Text(T("Default agent")).Style(smallMuted)
				segmentControl(a.agentSel, []string{"pi", "agy"},
					[]string{"Default agent: pi", "Default agent: agy"},
					"Default agent", false)
				ui.Switch(a.manualAppr, T("Manual approvals (default)"))
				a.anchorBlock("cwd-strategy", func() {
					ui.Text(T("Default new-session working directory")).Style(s.FontWeight(s.Semibold))
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
						segmentControl(a.cwdStrategySel,
							[]string{T("Home"), T("Last directory"), T("Custom")}, nil,
							"Default working directory", false)
					})
					ui.Show(func() bool { return a.cwdStrategySel.Get() == 2 }, func() {
						directoryField("Custom working directory", "/home/you/code",
							"Custom working directory", "Browse custom working directory", a.customCwdIn,
							nil, func() { a.openDirBrowser(dirModeCustomCwd, false) })
					})
					ui.Text(func() string {
						switch a.cwdStrategySel.Get() {
						case 1:
							return T("New sessions start in the last folder you used successfully on this host.")
						case 2:
							return T("New sessions start in the custom folder above.")
						default:
							return T("New sessions start in the host user's home directory.")
						}
					}).Style(smallMuted)
				})
			})
		})
	})
}

// settingsAgentPaths shows executable overrides on desktop hosts and a
// read-only explanation on mobile, where paths belong to the remote host.
func (a *App) settingsAgentPaths() {
	if !a.localAvailable() {
		ui.Text(T("Executable paths")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text(T("Executable paths belong to the host. This device connects to remote daemons and uses their configured pi and agy paths.")).Style(smallMuted)
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ghostButton("Refresh detection").Disabled(a.hostInfoBusy.Get).OnClick(func() {
				if a.backend != nil && a.connState.Peek() == "online" {
					a.refreshHostInfo(a.connGen, a.backend)
				}
			})
		})
		return
	}
	ui.Text(T("Path overrides")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
	ui.Text(T("Overrides apply only to the desktop's built-in Local daemon. Remote hosts and mobile devices keep their own executable paths.")).Style(smallMuted)
	fieldLabel("pi executable override")
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.TextInput(a.piPathIn).Placeholder("/usr/local/bin/pi").Label(T("pi executable override")).Style(s.Grow(1), s.MinWidth(180))
		ghostPillButton("Reset pi to default").Style(s.Of(ghostPillStyle, s.MinHeight(28))).OnClick(func() {
			a.piPathIn.Set("")
			a.saveAgentPaths()
		})
	})
	fieldLabel("agy executable override")
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.TextInput(a.agyPathIn).Placeholder("/usr/local/bin/agy").Label(T("agy executable override")).Style(s.Grow(1), s.MinWidth(180))
		ghostPillButton("Reset agy to default").Style(s.Of(ghostPillStyle, s.MinHeight(28))).OnClick(func() {
			a.agyPathIn.Set("")
			a.saveAgentPaths()
		})
	})
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		primaryButton("Save agent paths").OnClick(a.saveAgentPaths)
		ghostButton("Refresh detection").Disabled(a.hostInfoBusy.Get).OnClick(func() {
			if a.backend != nil && a.connState.Peek() == "online" {
				a.refreshHostInfo(a.connGen, a.backend)
			}
		})
	})
	ui.Show(func() bool { return a.agentPathMsg.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
			s.Radius(10), s.Background(raisedColor),
			s.BorderWidth(1), s.BorderColor(borderColor), microMotion()).Children(func() {
			ui.Icon(func() *ui.SVG {
				if a.agentPathOK.Get() {
					return iconCheck
				}
				return iconAlert
			}).Style(s.Width(12), s.Height(12), s.Dynamic(func() s.Attr {
				if a.agentPathOK.Get() {
					return s.TextColor(successColor)
				}
				return s.TextColor(s.Palette.Danger)
			}))
			ui.Text(a.agentPathMsg).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
				if a.agentPathOK.Get() {
					return s.TextColor(successColor)
				}
				return s.TextColor(s.Palette.Danger)
			}), s.Grow(1), s.MinWidth(0), s.Wrap(true))
		})
	})
}

// testSavedHost checks a saved host's Health endpoint without changing
// the active connection or writing config. Only a safe status word is
// shown — never a raw error or token.
func (a *App) testSavedHost(h config.HostConfig) {
	label := firstNonEmpty(h.Name, connHost(h.URL))
	gen := a.connGen
	baseCtx := a.workCtxOrBG()
	ctx, cancel := context.WithTimeout(baseCtx, 4*time.Second)
	a.hostTest.Set("")
	a.hostTesting.Set("Testing " + label + "…")
	var ok bool
	var err error
	var elapsed time.Duration
	a.guarded(gen, func() {
		start := time.Now()
		mode, proxyURL := "system", ""
		if st := a.cfg(); st != nil {
			mode, proxyURL = st.Proxy()
		}
		cl, cerr := client.NewWithProxy(h.URL, h.Token, mode, proxyURL)
		if cerr != nil {
			err = cerr
		} else {
			_, err = cl.Health(ctx)
		}
		elapsed = time.Since(start)
		cancel()
		ok = err == nil
	}, nil, func() {
		a.hostTesting.Set("")
		if ok {
			if elapsed < time.Millisecond {
				a.hostTest.Set(label + ": Connected · <1 ms")
				return
			}
			a.hostTest.Set(fmt.Sprintf("%s: Connected · %d ms", label, max(1, elapsed.Milliseconds())))
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			a.hostTest.Set(label + ": timed out after 4s")
			return
		}
		a.hostTest.Set(label + ": cannot reach")
	})
}
