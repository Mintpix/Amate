// Agent skill status and one-click install for the connected host.
package ui

import (
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) initSkillSignals() {
	a.skillInfo = ui.NewSignal(protocol.SkillStatus{})
	a.skillBusy = ui.NewSignal(false)
	a.skillInstalling = ui.NewSignal(false)
	a.skillErr = ui.NewSignal("")
	a.skillNotice = ui.NewSignal("")
}

// refreshSkillStatus loads GET /api/v1/skill/status for the live host.
func (a *App) refreshSkillStatus(gen int, b Backend) {
	if b == nil || a.skillInstalling.Peek() {
		return
	}
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.skillSeq++
	seq := a.skillSeq
	a.skillBusy.Set(true)
	a.skillErr.Set("")
	var st protocol.SkillStatus
	var err error
	a.guarded(gen, func() {
		st, err = b.SkillStatus(ctx)
	}, func() bool { return seq == a.skillSeq }, func() {
		a.skillBusy.Set(false)
		if err != nil {
			a.skillErr.Set("Could not check skill status: " + err.Error())
			return
		}
		a.skillInfo.Set(st)
	})
}

// installSkill installs or updates the bundled agent skill on the host.
func (a *App) installSkill() {
	if a.skillInstalling.Peek() || a.skillBusy.Peek() || a.backend == nil || a.connState.Peek() != "online" {
		return
	}
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	gen := a.connGen
	b := a.backend
	a.skillSeq++
	seq := a.skillSeq
	a.skillInstalling.Set(true)
	a.skillErr.Set("")
	a.skillNotice.Set("")
	var st protocol.SkillStatus
	var err error
	a.guarded(gen, func() {
		st, err = b.InstallSkill(ctx)
	}, func() bool { return seq == a.skillSeq }, func() {
		a.skillInstalling.Set(false)
		if err != nil {
			a.skillErr.Set("Could not install skill: " + err.Error())
			return
		}
		a.skillInfo.Set(st)
		a.skillNotice.Set("Skill installed at " + st.Path)
	})
}

func skillBadge(status string) (label string, tone s.Color) {
	switch status {
	case "installed":
		return "Installed", successColor
	case "outdated":
		return "Outdated", warningColor
	case "missing":
		return "Not installed", s.Palette.TextMuted
	default:
		return "Not checked", s.Palette.TextMuted
	}
}

func skillInstallLabel(status string) string {
	switch status {
	case "installed":
		return "Reinstall skill"
	case "outdated":
		return "Update skill"
	default:
		return "Install skill"
	}
}

// settingsSkill renders the host agent-skill card in Settings -> Agents.
func (a *App) settingsSkill() {
	ui.Box().Style(s.Height(1), s.Background(borderColor))
	ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(T("Agent skill")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text(T("Installs the bundled amate skill for pi and agy so agents know how to use Amate sessions, briefs, and approvals.")).
			Style(smallMuted)
		ui.DynamicOn(a.skillInfo.Get, func(st protocol.SkillStatus) {
			label, tone := skillBadge(st.Status)
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill), s.Wrap(true)).Children(func() {
				ui.Text(label).Style(softBadge(tone))
				ui.Show(func() bool {
					return a.skillInstalling.Get() || a.skillBusy.Get()
				}, func() {
					ui.Text(func() string {
						if !a.skillInstalling.Get() {
							return "Checking skill status…"
						}
						if st.Status == "installed" || st.Status == "outdated" {
							return "Updating skill…"
						}
						return "Installing skill…"
					}).Style(smallMuted)
				})
			})
			ui.Show(func() bool { return a.connState.Get() != "online" }, func() {
				ui.Text(T("Connect to a host to check or install the agent skill on that host.")).Style(smallMuted)
			})
			if st.Path != "" {
				ui.Text(st.Path).Style(s.Font("monospace"), s.FontSize(11),
					s.TextColor(s.Palette.TextMuted), s.Wrap(true))
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.PrimaryButton(skillInstallLabel(st.Status)).
					Disabled(func() bool {
						return a.skillInstalling.Get() || a.skillBusy.Get() || a.connState.Get() != "online"
					}).
					OnClick(a.installSkill)
				ghostButton("Refresh skill status").
					Disabled(func() bool {
						return a.skillInstalling.Get() || a.skillBusy.Get() || a.connState.Get() != "online"
					}).
					OnClick(func() {
						if a.backend != nil && a.connState.Peek() == "online" {
							a.refreshSkillStatus(a.connGen, a.backend)
						}
					})
			})
		})
		ui.Show(func() bool { return a.skillNotice.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(successSoftColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconCheck).Style(s.Width(11), s.Height(11), s.TextColor(successColor))
				ui.Text(a.skillNotice).Style(s.FontSize(12), s.TextColor(successColor),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Show(func() bool { return a.skillErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(dangerSoftColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(dangerColor))
				ui.Text(a.skillErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
	})
}
