// Agents settings: host executable diagnostics, path overrides, and
// saved-host connectivity tests.
package ui

import (
	"context"
	"strings"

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
	var info protocol.HostInfo
	var err error
	a.guarded(gen, func() {
		info, err = b.HostInfo(ctx)
	}, func() bool { return seq == a.hostInfoSeq }, func() {
		if err != nil {
			a.hostInfoErr.Set("Host info unavailable")
			return
		}
		a.hostInfoErr.Set("")
		a.hostInfo.Set(&info)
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

func hostExecColor(path string, found, isShim, resolved bool) s.Attr {
	switch hostExecBadge(path, found, isShim, resolved) {
	case "found", "shim resolved":
		if isShim {
			return s.TextColor(warningColor)
		}
		return s.TextColor(successColor)
	case "shim":
		return s.TextColor(warningColor)
	default:
		return s.TextColor(s.Palette.TextMuted)
	}
}

func (a *App) hostExecRow(name, path string, found, isShim, resolved bool) {
	badge := hostExecBadge(path, found, isShim, resolved)
	ui.Column().Style(s.Gap(2), s.Padding(8), s.Radius(6),
		s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			ui.Text(badge).Style(s.FontSize(10), s.Padding(1, 6), s.Radius(4),
				hostExecColor(path, found, isShim, resolved),
				s.BorderWidth(1), s.BorderColor(borderColor))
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
		ui.Text("Detected executables").Style(s.FontWeight(s.Semibold))
		ui.Show(func() bool { return a.hostInfoErr.Get() != "" }, func() {
			ui.Text(a.hostInfoErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		})
		ui.DynamicOn(a.hostInfo.Get, func(infoPtr *protocol.HostInfo) {
			if infoPtr == nil {
				ui.Text("Connect to a host to inspect its installed agents.").Style(smallMuted)
				return
			}
			info := *infoPtr
			if info.OS == "" && info.PiPath == "" && info.AgyPath == "" {
				ui.Text("Connect to a host to inspect its installed agents.").Style(smallMuted)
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
		ui.Text("Path overrides").Style(s.FontWeight(s.Semibold))
		ui.Text("Overrides apply only to the desktop's built-in Local daemon. Remote hosts and mobile devices keep their own executable paths.").Style(smallMuted)
		fieldLabel("pi executable override")
		ui.TextInput(a.piPathIn).Placeholder("/usr/local/bin/pi").Label("pi executable override")
		fieldLabel("agy executable override")
		ui.TextInput(a.agyPathIn).Placeholder("/usr/local/bin/agy").Label("agy executable override")
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton("Save agent paths").OnClick(a.saveAgentPaths)
			ghostButton("Refresh detection").OnClick(func() {
				if a.backend != nil && a.connState.Peek() == "online" {
					a.refreshHostInfo(a.connGen, a.backend)
				}
			})
		})
		ui.Show(func() bool { return a.agentPathMsg.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
				s.Radius(6), s.Background(raisedColor)).Children(func() {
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
		ui.Box().Style(s.Height(1), s.Background(borderColor))
		ui.Text("Defaults").Style(s.FontWeight(s.Semibold))
		ui.Text("Default agent").Style(smallMuted)
		seg := ui.Segmented(a.agentSel, "pi", "agy")
		seg.Label("Default agent")
		seg.Choice(0).Label("Default agent: pi")
		seg.Choice(1).Label("Default agent: agy")
		ui.Switch(a.manualAppr, "Manual approvals (default)")
	})
}

// testSavedHost checks a saved host's Health endpoint without changing
// the active connection or writing config. Only a safe status word is
// shown — never a raw error or token.
func (a *App) testSavedHost(h config.HostConfig) {
	label := firstNonEmpty(h.Name, connHost(h.URL))
	gen := a.connGen
	ctx := a.workCtxOrBG()
	var ok bool
	var err error
	a.guarded(gen, func() {
		_, err = client.New(h.URL, h.Token).Health(ctx)
		ok = err == nil
	}, nil, func() {
		if ok {
			a.hostTest.Set(label + ": healthy")
			return
		}
		if err == context.DeadlineExceeded {
			a.hostTest.Set(label + ": timed out")
			return
		}
		a.hostTest.Set(label + ": cannot reach")
	})
}
