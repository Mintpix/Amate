package ui

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var chatSlashCommands = []string{
	"/new", "/worktree", "/history", "/clear", "/terminal",
	"/files", "/git", "/diff", "/brief", "/settings", "/stop", "/help",
}

func completionToken(value string) (prefix, query string, ok bool) {
	trimmed := value
	if strings.HasPrefix(strings.TrimLeft(trimmed, " \t"), "/") &&
		!strings.ContainsAny(strings.TrimLeft(trimmed, " \t"), " \n\t") {
		return "/", strings.TrimLeft(trimmed, " \t"), true
	}
	at := strings.LastIndex(value, "@")
	if at < 0 || strings.ContainsAny(value[at+1:], " \n\t") {
		return "", "", false
	}
	return value[:at+1], value[at+1:], true
}

func (a *App) completionCandidates(value string) []string {
	prefix, query, ok := completionToken(value)
	if !ok {
		return nil
	}
	q := strings.ToLower(strings.TrimPrefix(query, "/"))
	var out []string
	if prefix == "/" {
		for _, cmd := range chatSlashCommands {
			if strings.HasPrefix(strings.ToLower(cmd), strings.ToLower(query)) {
				out = append(out, cmd)
			}
		}
		return out
	}
	for _, file := range a.completionFiles {
		if strings.Contains(strings.ToLower(file), q) {
			out = append(out, "@"+file)
		}
		if len(out) >= 12 {
			break
		}
	}
	return out
}

func (a *App) refreshCompletion() {
	value := a.composer.Peek()
	items := a.completionCandidates(value)
	a.completionItems.Set(items)
	a.completionIndex.Set(0)
	if len(items) == 0 && strings.Contains(value, "@") && len(a.completionFiles) == 0 {
		a.loadCompletionFiles()
	}
}

func (a *App) loadCompletionFiles() {
	b := a.backend
	if b == nil || !a.online.Peek() {
		return
	}
	sid := a.activeID.Peek()
	if sid == "" {
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.guarded(gen, func() {
		res, err := b.FileTree(ctx, sid, "")
		if err != nil {
			return
		}
		files := make([]string, 0, len(res.Entries))
		for _, entry := range res.Entries {
			if entry.IsDir {
				files = append(files, entry.Name+"/")
			} else {
				files = append(files, entry.Name)
			}
		}
		sort.Strings(files)
		a.completionFiles = files
	}, func() bool {
		return gen == a.connGen && a.activeID.Peek() == sid
	}, func() {
		a.completionItems.Set(a.completionCandidates(a.composer.Peek()))
		if idx := a.completionIndex.Peek(); idx >= len(a.completionItems.Peek()) {
			a.completionIndex.Set(0)
		}
	})
}

func (a *App) completionCursor(value string) int {
	cursor := len(value)
	if a.composerEl != nil {
		if start, _ := a.composerEl.TextSelection(); start >= 0 && start <= len(value) {
			cursor = start
		}
	}
	return cursor
}

func (a *App) insertCompletion(item string) {
	value := a.composer.Peek()
	prefix, _, ok := completionToken(value)
	if !ok {
		return
	}
	cursor := a.completionCursor(value)
	start := strings.LastIndex(value[:cursor], "@")
	if prefix == "/" {
		start = strings.Index(value, "/")
		cursor = len(value)
	}
	if start < 0 || start > cursor {
		return
	}
	replacement := item + " "
	next := value[:start] + replacement + value[cursor:]
	if a.composerEl != nil {
		a.composerEl.ReplaceText(start, cursor, replacement)
		a.composerEl.SetTextSelection(start+len(replacement), start+len(replacement))
	}
	a.composer.Set(next)
	a.completionItems.Set(nil)
	a.completionIndex.Set(0)
}

// runSlashCommand executes a slash command locally instead of sending
// its text to the active agent.
func (a *App) runSlashCommand(cmd string) {
	a.composer.Set("")
	a.completionItems.Set(nil)
	a.completionIndex.Set(0)
	actions := map[string]func(){
		"/help":  a.paletteShortcut,
		"/clear": func() {},
		"/new":   a.openNewSessionSlash,
		"/worktree": func() {
			a.openNewSessionSlash()
			if a.newSessDlg.Peek() {
				a.newSessWT.Set(true)
			}
		},
		"/history":  a.openHistory,
		"/terminal": func() { a.withActiveSession(func(id string) { a.SetTerminalMode(id, 1) }) },
		"/files":    func() { a.withActiveSession(func(string) { a.openPane(paneFiles) }) },
		"/git":      func() { a.withActiveSession(func(string) { a.openPane(paneGit) }) },
		"/diff":     func() { a.withActiveSession(func(string) { a.openPane(paneDiff) }) },
		"/brief":    func() { a.withActiveSession(func(string) { a.openPane(paneBrief) }) },
		"/settings": func() { a.openSettings(0) },
		"/stop":     func() { a.withActiveSession(a.requestStopAgent) },
	}
	if run, ok := actions[cmd]; ok {
		run()
	}
}

func (a *App) openNewSessionSlash() {
	if !a.online.Peek() {
		a.openConnectDialog()
		return
	}
	a.openNewSessionDialog()
}

func (a *App) withActiveSession(run func(string)) {
	if sid := a.activeID.Peek(); sid != "" {
		run(sid)
	}
}

func (a *App) completionMenuOpen() bool {
	return len(a.completionItems.Peek()) > 0
}

func (a *App) moveCompletion(delta int) {
	items := a.completionItems.Peek()
	if len(items) == 0 {
		return
	}
	idx := a.completionIndex.Peek() + delta
	if idx < 0 {
		idx = len(items) - 1
	}
	if idx >= len(items) {
		idx = 0
	}
	a.completionIndex.Set(idx)
}

func (a *App) completeCurrent() {
	items := a.completionItems.Peek()
	if len(items) == 0 {
		return
	}
	idx := a.completionIndex.Peek()
	if idx < 0 || idx >= len(items) {
		idx = 0
	}
	item := items[idx]
	if prefix, _, ok := completionToken(a.composer.Peek()); ok && prefix == "/" {
		a.runSlashCommand(item)
		return
	}
	a.insertCompletion(item)
}

func (a *App) completionBar() {
	if !a.completionWatch {
		a.completionWatch = true
		ui.Watch(a.composer.Get, func(_, _ string) { a.refreshCompletion() })
	}
	ui.Show(func() bool { return len(a.completionItems.Get()) > 0 }, func() {
		ui.Dynamic(func() {
			items := a.completionItems.Get()
			idx := a.completionIndex.Get()
			if idx < 0 || idx >= len(items) {
				idx = 0
			}
			head := T("File suggestions")
			prefix, _, slash := completionToken(a.composer.Get())
			if slash && prefix == "/" {
				head = T("Slash commands")
			}
			ui.Column().Style(s.MaxWidth(752), s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(head).Style(smallMuted)
				ui.ScrollView().Label(T("Completion suggestions")).
					Style(s.Width(s.Fill), s.MaxHeight(200)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						var selected ui.Element
						hasSelected := false
						for i, item := range items {
							choice := item
							rowIdx := i
							rowStyle := s.Of(s.Width(s.Fill), s.Height(32), s.Padding(0, 8), s.Radius(8),
								s.Align(s.Center), s.Justify(s.Start), s.Hover(s.Background(hoverColor)),
								microMotion())
							if rowIdx == idx {
								rowStyle = s.Of(rowStyle, s.Background(selectedColor), s.TextColor(s.Palette.Text),
									s.FontWeight(s.Medium))
							} else {
								rowStyle = s.Of(rowStyle, s.TextColor(s.Palette.TextMuted))
							}
							row := ui.ButtonBase().Label(Tf("Insert %s", choice)).Style(rowStyle).OnClick(func() {
								if prefix, _, ok := completionToken(a.composer.Peek()); ok && prefix == "/" {
									a.runSlashCommand(choice)
									return
								}
								a.insertCompletion(choice)
							}).Children(func() {
								ui.Text(choice).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"))
							})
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
		})
	})
}
