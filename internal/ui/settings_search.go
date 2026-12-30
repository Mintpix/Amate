package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// openSettingsControl opens the owning tab and scrolls its matching
// control into view, so search results land on the actual setting.
func (a *App) openSettingsControl(tab int, anchor string) {
	if anchor == "server-admin" || anchor == "external-apps" {
		a.advancedOpen.Set(true)
	}
	a.openSettings(tab)
	a.settingsSearch.Set("")
	a.settingsFocusLabel.Set(anchor)
}

// scrollAnchor registers an anchor element for settings search.
func (a *App) scrollAnchor(id string, el ui.Element) ui.Element {
	if id == "" || a.settingsFocusLabel == nil ||
		a.settingsFocusLabel.Peek() != id {
		return el
	}
	el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Center})
	ui.AfterFrame(func() {
		if a.settingsFocusLabel != nil && a.settingsFocusLabel.Peek() == id {
			a.settingsFocusLabel.Set("")
		}
	})
	return el
}

// anchorBlock wraps a settings subtree so search can scroll to it.
func (a *App) anchorBlock(id string, build func()) {
	col := ui.Column().Style(s.Width(s.Fill), s.Gap(14))
	col.Children(build)
	a.scrollAnchor(id, col)
}

// filteredSettingsSearch matches titles and aliases against a query.
func filteredSettingsSearch(query string) []settingsSearchEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	out := make([]settingsSearchEntry, 0, len(settingsSearchIndex))
	for _, entry := range settingsSearchIndex {
		haystack := strings.ToLower(entry.title + " " + entry.keywords + " " +
			settingsTitle(entry.tab))
		if strings.Contains(haystack, q) {
			out = append(out, entry)
		}
	}
	return out
}

func (a *App) settingsSearchResults(query string) {
	entries := filteredSettingsSearch(query)
	if len(entries) == 0 {
		ui.Text(T("No settings match this search.")).Style(muted)
		return
	}
	ui.ScrollView().Label(T("Settings search results")).
		Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(640), s.AlignSelf(s.Center), s.Gap(8)).Children(func() {
			for _, entry := range entries {
				e := entry
				ui.ButtonBase().Label(T(e.title)).
					Style(s.Of(surfaceCard(10, 12), s.Width(s.Fill), s.Gap(2),
						s.Align(s.Start), s.Hover(s.Background(hoverColor)))).
					OnClick(func() { a.openSettingsControl(e.tab, e.anchor) }).Children(func() {
					ui.Text(T(e.title)).Style(s.FontWeight(s.Semibold), s.Wrap(true))
					ui.Text(T(settingsTitle(e.tab))).Style(s.FontSize(11),
						s.TextColor(s.Palette.TextMuted))
				})
			}
		})
	})
}
