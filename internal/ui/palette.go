package ui

import (
	"strings"

	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type paletteItem struct {
	id       string
	title    string
	sub      string
	category string
	keywords string
	run      func()
}

// paletteShortcut opens the palette unless another modal dialog owns
// the window; Cmd/Ctrl+K and Cmd/Ctrl+Shift+P both reach it.
func (a *App) paletteShortcut() {
	if a.paletteOpen.Peek() {
		return
	}
	if a.modalOpen() {
		return
	}
	a.invalidateNotificationLookup()
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.paletteQuery.Set("")
	a.paletteIndex.Set(0)
	a.paletteOpen.Set(true)
}

func (a *App) movePalette(delta int) {
	items := filterPalette(a.paletteItems(), a.paletteQuery.Peek())
	if len(items) == 0 {
		return
	}
	idx := a.paletteIndex.Peek() + delta
	if idx < 0 {
		idx = len(items) - 1
	}
	if idx >= len(items) {
		idx = 0
	}
	a.paletteIndex.Set(idx)
}

func (a *App) runPalette(index int) {
	items := filterPalette(a.paletteItems(), a.paletteQuery.Peek())
	if len(items) == 0 {
		a.paletteOpen.Set(false)
		return
	}
	if index < 0 || index >= len(items) {
		index = 0
	}
	item := items[index]
	a.paletteOpen.Set(false)
	// Settings entries switch tabs, but every workspace command must
	// reveal its result instead of acting behind the Settings page.
	isSettings := strings.HasPrefix(item.id, "settings-") ||
		strings.HasPrefix(item.id, "setting-")
	if a.settingsOpen.Peek() && !isSettings {
		a.closeSettings()
	}
	if item.run != nil {
		item.run()
	}
}

func filterPalette(items []paletteItem, query string) []paletteItem {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return items
	}
	tokens := strings.Fields(query)
	out := make([]paletteItem, 0, len(items))
	for _, item := range items {
		hay := strings.ToLower(item.title + " " + item.sub + " " +
			item.category + " " + item.keywords)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, item)
		}
	}
	return out
}

func (a *App) paletteItems() []paletteItem {
	out := a.paletteActions()
	out = append(out, a.paletteSettings()...)
	out = append(out, a.paletteSessions()...)
	return out
}

func (a *App) paletteActions() []paletteItem {
	active := a.activeID.Peek()
	dismissTitle, dismissDesc := "Stop agent", "Stop the active agent; the conversation stays in history"
	readOnly := a.activeReadOnly()
	if readOnly {
		dismissTitle, dismissDesc = "Close history", "Dismiss this read-only conversation from the view"
	}
	items := []paletteItem{
		paletteAction("new-session", "New session", "Start a pi or agy session", "Action",
			"create start agent chat", func() {
				if a.online.Peek() {
					a.openNewSessionDialog()
					return
				}
				a.openConnectDialog()
			}),
		paletteAction("new-worktree-session", "New session in a git worktree",
			"Create an isolated branch checkout", "Action", "worktree branch parallel",
			func() {
				if !a.online.Peek() {
					a.openConnectDialog()
					return
				}
				a.openNewSessionDialog()
				a.newSessWT.Set(true)
			}),
		paletteAction("past-conversations", "Past conversations",
			"Browse and reopen stored sessions", "Action", "history stopped archived",
			a.openHistory),
		paletteAction("find-conversation", "Find in conversation",
			"Search messages and tool output in the active view", "Action", "search chat messages find",
			a.openActiveFind),
		paletteAction("toggle-theme", "Toggle light and dark theme",
			"Switch the current color scheme", "Appearance", "dark light color",
			func() {
				if a.darkMode.Peek() {
					a.applyTheme(config.ThemePaper, config.ThemePaper)
					return
				}
				a.applyTheme(config.ThemeGraphite, config.ThemeGraphite)
			}),
		paletteAction("toggle-sidebar", "Toggle sidebar", "Show or hide the workspace sidebar",
			"Action", "left panel collapse", func() {
				w := a.winSize.Peek().Width
				if w > 0 && w < narrowBelow {
					a.drawerOpen.Set(!a.drawerOpen.Peek())
					return
				}
				a.leftOpen.Set(!a.leftOpen.Peek())
			}),
		paletteAction("connect-host", "Connect to daemon…", "Enter a LAN host URL and token",
			"Connections", "host server remote switch", a.openConnectDialog),
		paletteAction("refresh", "Refresh sessions", "Reload live sessions and Needs you",
			"Action", "reload sync", a.refreshActive),
	}
	items = append(items, a.paneLayoutMenuActions()...)
	if active != "" {
		items = append(items,
			paletteAction("close-session", dismissTitle, dismissDesc,
				"Session", "stop delete archive", func() {
					id := a.activeID.Peek()
					if id == "" {
						return
					}
					if readOnly {
						a.closeReadOnly(id)
						return
					}
					a.requestStopAgent(id)
				}),
			paletteAction("new-session-here", "New session in this folder",
				"Start in the active session's working directory", "Session", "cwd same",
				func() {
					cwd := ""
					if th := a.activeThread(); th != nil {
						cwd = th.Info.Cwd
					}
					a.openNewSessionDialogAt(cwd)
				}),
			paletteAction("toggle-inspector", "Toggle inspector", "Show or hide the side pane",
				"Action", "right sidebar panel", func() {
					if a.inspector.Peek() == paneNone {
						a.openPane(paneGit)
						return
					}
					a.inspector.Set(paneNone)
				}),
		)
		for _, p := range []inspectorPane{paneFiles, paneGit, paneDiff, paneBrief} {
			pane := p
			items = append(items, paletteAction("pane-"+paneLabel(pane),
				"Open "+paneLabel(pane)+" pane", "Inspect the active session", "Inspector",
				"panel viewer", func() { a.paletteOpenPane(pane) }))
		}
	}
	return items
}

// paletteOpenPane routes to the phone sheet or the wide inspector
// without toggling an already-open pane closed.
func (a *App) paletteOpenPane(p inspectorPane) {
	if a.activeID.Peek() == "" || !a.paneValidFor(p) {
		return
	}
	if w := a.winSize.Peek().Width; w > 0 && w < narrowBelow {
		a.openSheet(p)
		return
	}
	if a.inspector.Peek() != p {
		a.openPane(p)
		return
	}
	a.loadPane(p)
}

func paletteAction(id, title, sub, category, keywords string, run func()) paletteItem {
	return paletteItem{id: id, title: title, sub: sub, category: category,
		keywords: keywords, run: run}
}

type settingsSearchEntry struct {
	title    string
	tab      int
	keywords string
	anchor   string
}

var settingsSearchIndex = []settingsSearchEntry{
	{"Connections & saved hosts", 0, "daemon url token host local remote switch test", "connections"},
	{"Outbound proxy", 0, "proxy system none manual http https socks5", "outbound-proxy"},
	{"SSH host metadata", 0, "ssh config discover hostname user port", "ssh-hosts"},
	{"Device protection", 0, "keep awake app lock privacy background biometric unlock", "device-protection"},
	{"Server administration", 0, "restart local server test daemon startup login background", "server-admin"},
	{"External editors and file manager", 0, "editor command file manager {path} open at login keep server running", "external-apps"},
	{"Appearance & themes", 1, "dark light color scheme tokens", "theme"},
	{"Interface language", 1, "english chinese language locale 语言 中文", "language"},
	{"Interface density", 1, "compact comfortable spacious spacing", "density"},
	{"UI font size", 1, "zoom text size 12 18", "ui-font"},
	{"Terminal and code font", 1, "code size markdown 10 22", "code-font"},
	{"Terminal shell and font", 1, "shell executable font family option meta copy select", "terminal-prefs"},
	{"Reduce motion", 1, "animation accessibility", "reduce-motion"},
	{"Agents & executable paths", 2, "pi agy path override detect reset", "agents-paths"},
	{"Agent skill install", 2, "skills bundled host update", "agent-skill"},
	{"Default agent and approvals", 2, "pi agy manual auto approval", "agent-defaults"},
	{"New-session working directory", 2, "home last custom cwd directory", "cwd-strategy"},
	{"Send shortcut", 3, "enter ctrl enter composer newline", "send-shortcut"},
	{"Auto-scroll to newest message", 3, "follow chat bottom", "auto-scroll"},
	{"Expand thinking and tool cards", 3, "collapse default details", "expand-cards"},
	{"Live progress strip", 3, "status progress notifications", "progress-strip"},
	{"Sidebar grouping and badges", 4, "workspace branch status needs you", "sidebar-grouped"},
	{"Desktop notifications", 4, "alerts system toast banner", "notifications"},
	{"Keyboard shortcuts", 5, "keybindings cheat sheet", "shortcuts"},
	{"About, updates and reset", 6, "version check update restore defaults", "about-updates"},
}

func (a *App) paletteSettings() []paletteItem {
	out := make([]paletteItem, 0, len(settingsSearchIndex)+4)
	for _, sec := range settingsSections {
		tab := sec.tab
		out = append(out, paletteItem{
			id: "settings-section-" + sec.title, title: "Settings: " + sec.title,
			keywords: "preferences configuration " + sec.title,
			run:      func() { a.openSettings(tab) },
		})
	}
	for _, entry := range settingsSearchIndex {
		e := entry
		out = append(out, paletteItem{
			id: "setting-" + e.title, title: e.title,
			sub:      "Settings → " + settingsTitle(e.tab),
			keywords: e.keywords, run: func() { a.openSettingsControl(e.tab, e.anchor) },
		})
	}
	return out
}

func paletteGroup(item paletteItem) string {
	switch {
	case strings.HasPrefix(item.id, "settings-section-"), strings.HasPrefix(item.id, "setting-"):
		return "Settings"
	case strings.HasPrefix(item.id, "session-"):
		return "Sessions"
	default:
		return "Actions"
	}
}

func paletteRowCategory(item paletteItem) string {
	switch item.category {
	case "", "Action", "Session", "Setting", "Settings":
		return ""
	default:
		return item.category
	}
}

func (a *App) paletteShortcutHint(item paletteItem) string {
	if strings.HasPrefix(item.id, "settings-section-") && strings.Contains(item.title, "Connections") {
		return a.shortcutHint("open-settings")
	}
	return a.shortcutHint(item.id)
}

func paletteListFitHeight(items []paletteItem) float32 {
	height := float32(8)
	lastGroup := ""
	elements := 0
	add := func(rowHeight float32) {
		if elements > 0 {
			height += 4
		}
		height += rowHeight
		elements++
	}
	for _, item := range items {
		group := paletteGroup(item)
		if group != lastGroup {
			add(20)
			lastGroup = group
		}
		rowHeight := float32(36)
		if item.sub != "" {
			rowHeight = 48
		}
		add(rowHeight)
	}
	return height + 8
}

func settingsTitle(tab int) string {
	for _, sec := range settingsSections {
		if sec.tab == tab {
			return sec.title
		}
	}
	return "Settings"
}

func (a *App) paletteSessions() []paletteItem {
	var out []paletteItem
	seen := map[string]bool{}
	for _, si := range a.sessions.Peek() {
		if si.ID == "" || seen[si.ID] {
			continue
		}
		seen[si.ID] = true
		item := si
		sub := strings.TrimSpace(item.Cwd)
		if item.Branch != "" {
			if sub != "" {
				sub += " · " + item.Branch
			} else {
				sub = item.Branch
			}
		}
		if sub == "" {
			sub = statusLabel(item.Status)
		}
		out = append(out, paletteItem{
			id: "session-" + item.ID, title: sessionTitle(item),
			sub: sub, category: "Session", keywords: string(item.Agent) + " " + item.ID,
			run: func() { a.selectSession(item.ID) },
		})
	}
	return out
}

func (a *App) paletteDialog() {
	ui.Watch(a.paletteQuery.Get, func(_, _ string) {
		a.paletteIndex.Set(0)
	})
	ui.Dialog(a.paletteOpen, func(panel ui.Element) {
		panel.Label(T("Command palette")).Style(s.Dynamic(func() s.Attr {
			return popoverDialogStyle(600)
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(iconSearch).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent))
			ui.Text(T("Command palette")).Style(s.FontSize(15), s.FontWeight(s.Bold),
				s.LetterSpacing(-0.2), s.Grow(1))
			iconButton(iconClose, "Close command palette").Tooltip(T("Close")).
				OnClick(func() { a.paletteOpen.Set(false) })
		})
		in := ui.TextInput(a.paletteQuery).
			Placeholder(T("Type a command, session or setting…"))
		in.OnSubmit(func() { a.runPalette(a.paletteIndex.Peek()) })
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				a.movePalette(1)
				return true
			case ui.KeyUp:
				a.movePalette(-1)
				return true
			}
			return false
		})
		in.Search().Label(T("Search commands and settings")).Style(s.Width(s.Fill))
		ui.Dynamic(func() {
			query := a.paletteQuery.Get()
			idx := a.paletteIndex.Get()
			items := filterPalette(a.paletteItems(), query)
			if len(items) == 0 {
				ui.Text(T("No commands, sessions or settings match this search.")).Style(muted)
				return
			}
			if idx < 0 || idx >= len(items) {
				idx = 0
			}
			listH := dialogListHeight()
			if fit := paletteListFitHeight(items); fit < listH {
				listH = fit
			}
			ui.ScrollView().Label(T("Command palette results")).Style(s.Height(listH), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					var selected ui.Element
					hasSelected := false
					lastGroup := ""
					for i, item := range items {
						group := paletteGroup(item)
						if group != lastGroup {
							ui.Text(T(group)).Style(s.FontSize(10), s.FontWeight(s.Semibold),
								s.TextColor(s.Palette.TextMuted), s.Padding(4, 8), s.SingleLine(true))
							lastGroup = group
						}
						it := item
						rowIdx := i
						row := a.paletteRow(it, rowIdx == idx, func() { a.runPalette(rowIdx) })
						if rowIdx == idx {
							selected = row
							hasSelected = true
						}
					}
					if hasSelected {
						selected.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Padding(5, 2, 0, 2),
			s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
			ui.Text(T("↑↓ choose · Enter run · Esc close")).Style(s.FontSize(10),
				s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (a *App) paletteRow(item paletteItem, selected bool, run func()) ui.Element {
	rowHeight := float32(36)
	if item.sub != "" {
		rowHeight = 48
	}
	row := ui.Row().Style(s.Dynamic(func() s.Attr {
		base := s.Of(s.Width(s.Fill), s.MinHeight(rowHeight), s.Align(s.Center), s.Gap(8),
			s.Padding(6, 10), s.Radius(8))
		if selected {
			return s.Of(base, s.Background(accentSoftColor))
		}
		return s.Of(base, s.Hover(s.Background(hoverColor)))
	})).Label(Tf("Run: %s", item.title)).OnClick(run).Children(func() {
		ui.Row().Style(s.Width(2), s.Height(20), s.Radius(1), s.Dynamic(func() s.Attr {
			if selected {
				return s.Background(s.Palette.Accent)
			}
			return s.Background(s.Transparent)
		}))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(item.title).Style(s.FontSize(13), s.FontWeight(s.Medium),
				s.SingleLine(true), s.Ellipsis("…"))
			if item.sub != "" {
				ui.Text(item.sub).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"))
			}
		})
		category := paletteRowCategory(item)
		shortcut := a.paletteShortcutHint(item)
		if category != "" || shortcut != "" && !a.narrowViewport() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if category != "" {
					ui.Text(category).Style(neutralBadge())
				}
				if shortcut != "" && !a.narrowViewport() {
					ui.Text(shortcut).Style(s.Of(neutralBadge(), s.Font("monospace"),
						s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
				}
			})
		}
	})
	return row
}
