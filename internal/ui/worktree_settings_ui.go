package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func parseWorktreeIncludes(raw string) []string {
	var out []string
	for f := range strings.FieldsFuncSeq(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == ';'
	}) {
		if p := strings.TrimSpace(f); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) worktreeLoadSettings(tv *ThreadView) {
	id := tv.Thread.Info.ID
	b := a.backend
	if b == nil || id == "" {
		tv.WorktreeSettingsErr.Set(T("Not connected to a daemon."))
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	tv.WorktreeSettingsBusy.Set(true)
	tv.WorktreeSettingsErr.Set("")
	var st protocol.WorktreeSettings
	var err error
	a.guarded(gen, func() {
		st, err = b.WorktreeSettings(ctx, id)
	}, func() bool { return a.views[id] == tv && tv.WorktreeSettingsOpen.Peek() }, func() {
		tv.WorktreeSettingsBusy.Set(false)
		if err != nil {
			tv.WorktreeSettingsErr.Set(Tf("Could not load worktree settings: %v", err))
			return
		}
		tv.WorktreeInclude.Set(strings.Join(st.Include, "\n"))
		tv.WorktreeSetup.Set(st.Setup)
		tv.WorktreeTeardown.Set(st.Teardown)
	})
}

func (a *App) worktreeSaveSettings(tv *ThreadView) {
	id := tv.Thread.Info.ID
	b := a.backend
	if b == nil || id == "" || tv.WorktreeSettingsBusy.Peek() {
		return
	}
	st := protocol.WorktreeSettings{
		Include:  parseWorktreeIncludes(tv.WorktreeInclude.Peek()),
		Setup:    strings.TrimSpace(tv.WorktreeSetup.Peek()),
		Teardown: strings.TrimSpace(tv.WorktreeTeardown.Peek()),
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	tv.WorktreeSettingsBusy.Set(true)
	tv.WorktreeSettingsErr.Set("")
	var err error
	a.guarded(gen, func() {
		_, err = b.SaveWorktreeSettings(ctx, id, st)
	}, func() bool { return a.views[id] == tv }, func() {
		tv.WorktreeSettingsBusy.Set(false)
		if err != nil {
			tv.WorktreeSettingsErr.Set(Tf("Could not save worktree settings: %v", err))
			return
		}
		tv.WorktreeSettingsOpen.Set(false)
		tv.Git.Notice.Set(T("Worktree settings saved"))
	})
}

func (a *App) worktreeSettingsPanel(tv *ThreadView) {
	ui.Column().Style(surfaceCard(8, 10), s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text(T("Worktree settings")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
		ui.Text(T("Applies to new worktrees created from this repository.")).Style(smallMuted)
		ui.TextInput(tv.WorktreeInclude).Placeholder(T("Include files (one pattern per line")).
			Label(T("Include files")).Style(s.Width(s.Fill))
		ui.TextInput(tv.WorktreeSetup).Placeholder(T("Setup command")).
			Label(T("Setup command")).Style(s.Width(s.Fill))
		ui.TextInput(tv.WorktreeTeardown).Placeholder(T("Teardown command")).
			Label(T("Teardown command")).Style(s.Width(s.Fill))
		ui.Show(func() bool { return tv.WorktreeSettingsErr.Get() != "" }, func() {
			ui.Text(tv.WorktreeSettingsErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			primaryButton("Save worktree settings").Disabled(tv.WorktreeSettingsBusy.Get).
				OnClick(func() { a.worktreeSaveSettings(tv) })
			ghostButton("Cancel").OnClick(func() { tv.WorktreeSettingsOpen.Set(false) })
		})
	})
}
