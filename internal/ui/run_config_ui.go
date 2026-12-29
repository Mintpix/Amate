package ui

import (
	"context"
	"strconv"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func runConfigKey(source, id string) string { return source + "\x00" + id }

func runConfigLabel(cfg protocol.RunConfig) string {
	if cfg.Name != "" {
		return cfg.Name
	}
	return cfg.ID
}

func (a *App) runConfigBackend() (RunConfigBackend, bool) {
	rb, ok := a.backend.(RunConfigBackend)
	return rb, ok
}

func (a *App) loadRunConfigs(tv *ThreadView) {
	rb, ok := a.runConfigBackend()
	if !ok || tv == nil {
		if tv != nil {
			tv.RunConfigs.Set(nil)
			tv.RunConfigErr.Set("")
			tv.RunConfigLoading.Set(false)
		}
		return
	}
	id := tv.Thread.Info.ID
	if id == "" {
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	tv.RunConfigLoading.Set(true)
	var res protocol.RunConfigsResponse
	var err error
	a.guarded(gen, func() {
		res, err = rb.RunConfigs(ctx, id)
	}, func() bool { return a.views[id] == tv }, func() {
		tv.RunConfigLoading.Set(false)
		if err != nil {
			if ctx.Err() == nil {
				tv.RunConfigErr.Set(Tf("Could not load run configurations: %v", err))
			}
			return
		}
		tv.RunConfigErr.Set("")
		tv.RunConfigRepoRoot.Set(res.RepoRoot)
		tv.RunConfigs.Set(append([]protocol.RunConfig(nil), res.Configs...))
		key := tv.RunConfigConfirmKey.Peek()
		if key != "" && !runConfigPresent(res.Configs, key) {
			tv.RunConfigConfirmKey.Set("")
		}
	})
}

func runConfigPresent(configs []protocol.RunConfig, key string) bool {
	for _, cfg := range configs {
		if runConfigKey(cfg.Source, cfg.ID) == key {
			return true
		}
	}
	return false
}

func (a *App) openRunConfigConfirm(tv *ThreadView, cfg protocol.RunConfig) {
	if tv == nil || tv.RunConfigRunningKey.Peek() != "" {
		return
	}
	tv.RunConfigConfirmKey.Set(runConfigKey(cfg.Source, cfg.ID))
	tv.RunConfigTrust.Set(false)
	tv.RunConfigErr.Set("")
	tv.RunConfigNotice.Set("")
}

func (a *App) startRunConfig(tv *ThreadView, cfg protocol.RunConfig, trust bool) {
	rb, ok := a.runConfigBackend()
	if !ok || tv == nil || cfg.ID == "" || cfg.Fingerprint == "" || tv.RunConfigRunningKey.Peek() != "" {
		return
	}
	id := tv.Thread.Info.ID
	a.cancelRunConfig(false)
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	a.runConfigSeq++
	seq := a.runConfigSeq
	a.runConfigCancel = cancel
	a.runConfigSession = id
	tv.RunConfigRunningKey.Set(runConfigKey(cfg.Source, cfg.ID))
	tv.RunConfigConfirmKey.Set("")
	tv.RunConfigErr.Set("")
	tv.RunConfigNotice.Set("")
	tv.RunConfigResult.Set(nil)
	req := protocol.RunConfigRunRequest{
		Source: cfg.Source, ID: cfg.ID, Fingerprint: cfg.Fingerprint,
		Approve: true, Trust: trust && !cfg.Trusted,
	}
	gen := a.connGen
	var res protocol.RunConfigRunResult
	var err error
	a.run(func() {
		res, err = rb.RunConfigRun(ctx, id, req)
		a.post(func() {
			if a.runConfigSeq != seq || !a.live(gen) {
				return
			}
			a.runConfigCancel = nil
			a.runConfigSession = ""
			tv.RunConfigRunningKey.Set("")
			if err != nil {
				if ctx.Err() != nil {
					tv.RunConfigNotice.Set(T("Run canceled"))
					return
				}
				tv.RunConfigErr.Set(Tf("Could not run configuration: %v", err))
				return
			}
			out := res
			tv.RunConfigResult.Set(&out)
			if req.Trust {
				a.loadRunConfigs(tv)
			}
		})
	})
}

func (a *App) cancelRunConfig(markCanceled bool) {
	a.runConfigSeq++
	if a.runConfigCancel != nil {
		a.runConfigCancel()
		a.runConfigCancel = nil
	}
	if tv := a.views[a.runConfigSession]; tv != nil {
		tv.RunConfigRunningKey.Set("")
		if markCanceled {
			tv.RunConfigNotice.Set(T("Run canceled"))
		}
	}
	a.runConfigSession = ""
}

func (a *App) runConfigsPanel(tv *ThreadView) {
	if _, ok := a.runConfigBackend(); !ok {
		return
	}
	ui.Show(func() bool {
		return tv.RunConfigLoading.Get() || tv.RunConfigErr.Get() != "" ||
			len(tv.RunConfigs.Get()) > 0 || tv.RunConfigRunningKey.Get() != "" ||
			tv.RunConfigResult.Get() != nil || tv.RunConfigNotice.Get() != ""
	}, func() {
		ui.Column().Style(surfaceCard(9, 11), s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(T("Run configurations")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
				ui.Text(func() string { return strconv.Itoa(len(tv.RunConfigs.Get())) }).Style(neutralBadge())
			})
			ui.Text(T("Repository commands run only after approval.")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
			ui.Show(func() bool { return tv.RunConfigLoading.Get() }, func() {
				ui.Text(T("Loading run configurations…")).Style(smallMuted)
			}, nil)
			ui.Show(func() bool { return tv.RunConfigErr.Get() != "" }, func() {
				ui.Text(tv.RunConfigErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
			}, nil)
			ui.Show(func() bool { return tv.RunConfigNotice.Get() != "" }, func() {
				ui.Text(tv.RunConfigNotice).Style(smallMuted)
			}, nil)
			ui.Dynamic(func() {
				configs := tv.RunConfigs.Get()
				if len(configs) == 0 {
					return
				}
				ui.Column().Style(s.Gap(8), s.Width(s.Fill), s.MinWidth(0)).Children(func() {
					for _, cfg := range configs {
						a.runConfigRow(tv, cfg)
					}
				})
			})
			ui.DynamicOn(tv.RunConfigResult.Get, func(res *protocol.RunConfigRunResult) {
				if res == nil {
					return
				}
				a.runConfigResultPanel(tv, res)
			})
		})
	}, nil)
}

func (a *App) runConfigRow(tv *ThreadView, cfg protocol.RunConfig) {
	key := runConfigKey(cfg.Source, cfg.ID)
	label := runConfigLabel(cfg)
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			if cfg.Source == "local" {
				ui.Text(T("Local")).Style(softBadge(s.Palette.Accent))
			} else {
				ui.Text(T("Repo")).Style(softBadge(s.Palette.Accent))
			}
			if cfg.Trusted {
				ui.Text(T("Trusted")).Style(softBadge(successColor))
			} else {
				ui.Text(T("Unapproved")).Style(softBadge(warningColor))
			}
			if tv.RunConfigRunningKey.Get() == key {
				ghostPillButton("Cancel run").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 8))).
					OnClick(func() { a.cancelRunConfig(true) })
			} else {
				ghostPillButton(Tf("Run %s", label)).Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 8))).Disabled(func() bool {
					return tv.RunConfigRunningKey.Get() != ""
				}).OnClick(func() { a.openRunConfigConfirm(tv, cfg) })
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(cfg.Command).Style(s.Font("monospace"), s.FontSize(11), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(Tf("Working directory: %s · Timeout: %ds", cfg.Cwd, cfg.TimeoutSeconds)).Style(
				s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
		ui.Show(func() bool { return tv.RunConfigConfirmKey.Get() == key }, func() {
			a.runConfigConfirmPanel(tv, cfg)
		})
	})
}

func (a *App) runConfigConfirmPanel(tv *ThreadView, cfg protocol.RunConfig) {
	ui.Column().Style(s.Padding(8, 10), s.Radius(8), s.Width(s.Fill), s.MinWidth(0), s.Gap(4),
		s.Background(chromeColor)).Children(func() {
		ui.Text(T("Confirm run configuration")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
		if cfg.Source == "local" {
			ui.Text(T("Source: Local")).Style(smallMuted)
		} else {
			ui.Text(T("Source: Repo")).Style(smallMuted)
		}
		ui.Text(Tf("Command: %s", cfg.Command)).Style(s.Font("monospace"), s.FontSize(11), s.Wrap(true))
		ui.Text(Tf("Working directory: %s", cfg.Cwd)).Style(smallMuted)
		if cfg.Trusted {
			ui.Text(T("This configuration is already trusted.")).Style(smallMuted)
		} else {
			ui.Switch(tv.RunConfigTrust, T("Trust this configuration"))
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			primaryButton("Run configuration").OnClick(func() {
				a.startRunConfig(tv, cfg, !cfg.Trusted && tv.RunConfigTrust.Peek())
			})
			ghostButton("Cancel").OnClick(func() { tv.RunConfigConfirmKey.Set("") })
		})
	})
}

func (a *App) runConfigResultPanel(tv *ThreadView, res *protocol.RunConfigRunResult) {
	ui.Column().Style(s.Padding(8, 10), s.Radius(8), s.Width(s.Fill), s.MinWidth(0), s.Gap(4),
		s.Background(chromeColor)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(Tf("Result: %s", res.ID)).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.Wrap(true))
			if res.TimedOut {
				ui.Text(T("Timed out")).Style(softBadge(warningColor))
			} else if res.Canceled {
				ui.Text(T("Canceled")).Style(softBadge(warningColor))
			} else {
				ui.Text(Tf("Exit code %d", res.ExitCode)).Style(softBadge(s.Palette.Accent))
			}
			if res.Truncated {
				ui.Text(T("Output truncated")).Style(softBadge(warningColor))
			}
		})
		ui.Text(Tf("Command: %s", res.Command)).Style(s.Font("monospace"), s.FontSize(11), s.Wrap(true))
		ui.Text(Tf("Working directory: %s", res.Cwd)).Style(smallMuted)
		if res.Output == "" {
			ui.Text(T("No output")).Style(smallMuted)
		} else {
			ui.ScrollView().Style(s.Height(160), s.Width(s.Fill)).Children(func() {
				ui.Text(res.Output).Style(s.Font("monospace"), s.FontSize(11), s.Wrap(true), s.TextColor(s.Palette.Text))
			})
		}
		ghostPillButton("Dismiss result").OnClick(func() { tv.RunConfigResult.Set(nil) })
	})
}
