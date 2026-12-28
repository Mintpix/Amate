package ui

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var chatSlashCommands = []string{"/help", "/clear", "/new", "/worktree", "/history"}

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
	})
}

func (a *App) insertCompletion(item string) {
	value := a.composer.Peek()
	prefix, _, ok := completionToken(value)
	if !ok {
		return
	}
	start := strings.LastIndex(value, "@")
	if prefix == "/" {
		start = strings.Index(value, "/")
	}
	if start < 0 {
		return
	}
	next := value[:start] + item + " "
	a.composer.Set(next)
	a.completionItems.Set(nil)
}

func (a *App) completionBar() {
	if !a.completionWatch {
		a.completionWatch = true
		ui.Watch(a.composer.Get, func(_, _ string) { a.refreshCompletion() })
	}
	ui.Show(func() bool { return len(a.completionItems.Get()) > 0 }, func() {
		ui.Column().Style(s.MaxWidth(820), s.Width(s.Fill), s.Gap(4)).Children(func() {
			head := T("File suggestions")
			if prefix, _, ok := completionToken(a.composer.Peek()); ok && prefix == "/" {
				head = T("Slash commands")
			}
			ui.Text(head).Style(smallMuted)
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, item := range a.completionItems.Get() {
					choice := item
					ghostPillButton(choice).Label(Tf("Insert %s", choice)).
						OnClick(func() { a.insertCompletion(choice) })
				}
			})
		})
	})
}
