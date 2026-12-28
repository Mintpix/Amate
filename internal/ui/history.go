package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// openHistory shows the past-session picker and refreshes the stored
// session list from the daemon.
func (a *App) openHistory() {
	a.invalidateNotificationLookup()
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.historyQuery.Set("")
	a.historyErr.Set("")
	a.historyOpen.Set(true)
	a.loadHistory()
}

func (a *App) closeHistory() { a.historyOpen.Set(false) }

// loadHistory fetches live plus persisted sessions; stale replies are
// dropped by generation and request sequence.
func (a *App) loadHistory() {
	a.historyList.Set(nil)
	a.historyMore.Set(false)
	b := a.backend
	if b == nil {
		a.historyErr.Set("Connect to a daemon to see past conversations")
		a.historyBusy.Set(false)
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	a.historySeq++
	seq := a.historySeq
	a.historyBusy.Set(true)
	a.historyErr.Set("")
	query := strings.TrimSpace(a.historyQuery.Peek())
	var res protocol.SessionsResponse
	var err error
	a.guarded(gen, func() {
		res, err = b.SearchSessions(ctx, query, 50, 0)
	}, func() bool {
		return seq == a.historySeq && a.historyOpen.Peek()
	}, func() {
		a.historyBusy.Set(false)
		if err != nil {
			a.historyErr.Set("Could not load past conversations: " + err.Error())
			return
		}
		a.historyList.Set(append([]protocol.SessionInfo(nil), res.Sessions...))
		a.historyMore.Set(res.HasMore)
	})
}

// loadHistoryMore appends the next server page of past conversations.
func (a *App) loadHistoryMore() {
	b := a.backend
	if b == nil || a.historyLoading.Peek() || !a.historyMore.Peek() {
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	seq := a.historySeq
	offset := len(a.historyList.Peek())
	query := strings.TrimSpace(a.historyQuery.Peek())
	a.historyLoading.Set(true)
	var res protocol.SessionsResponse
	var err error
	a.guarded(gen, func() {
		res, err = b.SearchSessions(ctx, query, 50, offset)
	}, func() bool {
		return seq == a.historySeq && a.historyOpen.Peek()
	}, func() {
		a.historyLoading.Set(false)
		if err != nil {
			a.historyErr.Set("Could not load more conversations: " + err.Error())
			return
		}
		items := append(append([]protocol.SessionInfo(nil), a.historyList.Peek()...), res.Sessions...)
		a.historyList.Set(items)
		a.historyMore.Set(res.HasMore)
	})
}

// openHistorySession opens a stored or live conversation. Sessions not
// currently live are retained so the periodic live-list refresh does
// not discard the thread while the user is reading it.
func (a *App) openHistorySession(info protocol.SessionInfo) {
	if info.ID == "" {
		return
	}
	// Stored history is authoritative for read-only status: a live
	// session may be missing from a stale local list, and must not be
	// trapped in retainedHistory just because the history dialog saw it.
	if info.Status == protocol.StatusStopped {
		a.retainedHistory[info.ID] = true
	} else {
		delete(a.retainedHistory, info.ID)
	}
	if th := a.threads[info.ID]; th == nil {
		a.threads[info.ID] = NewSessionThread(info)
	} else {
		th.Info = info
		if th.Info.Name == "" {
			th.Info.Name = sessionTitle(info)
		}
	}
	a.historyOpen.Set(false)
	a.selectSession(info.ID)
}

func (a *App) historyDialog() {
	ui.Dialog(a.historyOpen, func(panel ui.Element) {
		panel.Label(T("Past conversations")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(580),
				s.Shadow(shadowFloating))
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(iconHistory).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
			ui.Text(T("Past conversations")).Style(s.FontSize(16), s.FontWeight(s.Bold),
				s.LetterSpacing(-0.2), s.Grow(1))
			iconButton(iconClose, "Close past conversations").Tooltip(T("Close")).
				OnClick(a.closeHistory)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			in := ui.TextInput(a.historyQuery).Placeholder(T("Search conversations…"))
			in.OnSubmit(func() { a.loadHistory() })
			in.Label(T("Search past conversations"))
			in.Style(s.Grow(1), s.MinWidth(0))
			ghostPillButton("Refresh").Label(T("Refresh past conversations")).
				Disabled(func() bool { return a.historyBusy.Get() }).
				OnClick(func() { a.loadHistory() })
		})
		ui.Show(func() bool { return a.historyErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(dangerSoftColor),
				s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(dangerColor))
				ui.Text(a.historyErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0), s.Wrap(true))
				ghostPillButton("Retry").OnClick(func() { a.loadHistory() })
			})
		})
		ui.Show(func() bool { return a.historyBusy.Get() }, func() {
			ui.Text(T("Loading conversations…")).Style(smallMuted)
		})
		ui.Dynamic(func() {
			items := a.historyList.Get()
			query := strings.ToLower(strings.TrimSpace(a.historyQuery.Get()))
			visible := filterHistory(items, query)
			if len(visible) == 0 {
				if a.historyErr.Get() != "" || a.historyBusy.Get() {
					return
				}
				if query != "" {
					ui.Text(T("No conversations match this search.")).Style(muted)
				} else {
					ui.Text(T("No past conversations yet. Start a session and it will appear here.")).Style(muted)
				}
				return
			}
			ui.ScrollView().Style(s.Height(dialogListHeight()), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for _, info := range visible {
						item := info
						a.historyRow(item)
					}
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(6), s.Padding(2, 0, 0, 0)).Children(func() {
			ui.Show(func() bool { return a.historyMore.Get() }, func() {
				ghostButton("Load more").Label(T("Load more past conversations")).
					Disabled(func() bool { return a.historyLoading.Get() }).
					OnClick(func() { a.loadHistoryMore() })
			})
			ghostButton("Close").OnClick(a.closeHistory)
		})
	})
}

func filterHistory(items []protocol.SessionInfo, query string) []protocol.SessionInfo {
	if query == "" {
		return items
	}
	out := make([]protocol.SessionInfo, 0, len(items))
	for _, info := range items {
		haystack := strings.ToLower(info.Name + " " + string(info.Agent) + " " +
			info.Cwd + " " + info.ID + " " + string(info.Status) + " " +
			statusLabel(info.Status) + " " + info.Branch)
		if strings.Contains(haystack, query) {
			out = append(out, info)
		}
	}
	return out
}

func (a *App) historyRow(info protocol.SessionInfo) {
	title := sessionTitle(info)
	sub := strings.TrimSpace(info.Cwd)
	if info.Branch != "" {
		if sub != "" {
			sub += " · " + info.Branch
		} else {
			sub = info.Branch
		}
	}
	sub = strings.TrimSpace(sub)
	if !info.UpdatedAt.IsZero() {
		stamp := info.UpdatedAt.Local().Format("Jan 2 15:04")
		if sub != "" {
			sub += " · " + stamp
		} else {
			sub = stamp
		}
	}
	ui.Row().Style(s.Of(surfaceCard(8, 10), s.Width(s.Fill), s.Align(s.Center),
		s.Gap(8), s.Hover(s.Background(hoverColor)))).
		Label("Open conversation: " + title).
		OnClick(func() { a.openHistorySession(info) }).Children(func() {
		ui.Icon(iconHistory).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium),
					s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(agentBadgeText(info.Agent)).Style(neutralBadge())
				ui.Text(statusLabel(info.Status)).Style(historyStatusStyle(info.Status))
			})
			if sub != "" {
				ui.Text(sub).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"))
			}
		})
		ui.Icon(iconChevronRight).Style(s.Width(12), s.Height(12),
			s.TextColor(s.Palette.TextMuted))
	})
}

func statusLabel(status protocol.SessionStatus) string {
	if status == protocol.StatusNeedsYou {
		return "needs you"
	}
	return string(status)
}

func agentBadgeText(k protocol.AgentKind) string {
	if k == protocol.AgentAgy {
		return "agy"
	}
	return "pi"
}

func historyStatusStyle(st protocol.SessionStatus) s.Attr {
	switch st {
	case protocol.StatusRunning:
		return softBadge(s.Palette.Accent)
	case protocol.StatusNeedsYou:
		return softBadge(warningColor)
	case protocol.StatusError:
		return softBadge(dangerColor)
	case protocol.StatusDone, protocol.StatusIdle:
		return softBadge(successColor)
	default:
		return neutralBadge()
	}
}

// activeReadOnly reports whether the active conversation is historical
// or stopped and must not accept new prompts. It stays reactive through
// threadsVer so a live session turning stopped updates the composer.
func (a *App) activeReadOnly() bool {
	a.threadsVer.Get()
	return a.sessionReadOnly(a.activeID.Get())
}

func (a *App) sessionReadOnly(id string) bool {
	if id == "" {
		return false
	}
	if a.retainedHistory[id] {
		return true
	}
	th := a.threads[id]
	return th != nil && th.Info.Status == protocol.StatusStopped
}
