package ui

import (
	"encoding/base64"
	"strings"

	"amate/internal/protocol"
)

const notifyIDPrefix = "amate-session:"

// notificationID encodes both the originating host and session ID so
// equal session IDs on two hosts can never cross-open.
func notificationID(host, sid string) string {
	h := base64.RawURLEncoding.EncodeToString([]byte(host))
	s := base64.RawURLEncoding.EncodeToString([]byte(sid))
	return notifyIDPrefix + h + "." + s
}

func parseNotificationID(raw string) (host, sid string, ok bool) {
	rest, found := strings.CutPrefix(raw, notifyIDPrefix)
	if !found || rest == "" {
		return "", "", false
	}
	if hPart, sPart, hasDot := strings.Cut(rest, "."); hasDot {
		h, errH := base64.RawURLEncoding.DecodeString(hPart)
		s, errS := base64.RawURLEncoding.DecodeString(sPart)
		if errH != nil || errS != nil || len(h) == 0 || len(s) == 0 {
			return "", "", false
		}
		return string(h), string(s), true
	}
	// Legacy notifications carried only the session ID; treat the
	// current host as the origin so pending/click handling still works.
	return "", rest, true
}

func notificationScope(host, id string) string {
	return "notify:" + host + ":" + id
}

func (a *App) clearNotificationError() {
	if strings.HasPrefix(a.actionScope, "notify:") {
		a.clearActionError()
	}
}

// OpenNotificationID handles a notification callback carrying the
// host-scoped ID produced by maybeNotifySession.
func (a *App) OpenNotificationID(rawID string) {
	host, sid, ok := parseNotificationID(rawID)
	if !ok {
		return
	}
	a.post(func() {
		if a.closed || sid == "" {
			return
		}
		a.requestOpenNotification(host, sid)
	})
}

// OpenFromNotification handles a desktop notification click by posting
// the session switch onto the UI thread; any modal or settings view is
// dismissed so the conversation is visible. A click that launches the
// app before the first connect is remembered until sessions load.
func (a *App) OpenFromNotification(sessionID string) {
	a.post(func() {
		if a.closed || sessionID == "" {
			return
		}
		a.requestOpenNotification(a.notificationHostKey(), sessionID)
	})
}

// notificationHostKey resolves the host identity even before the first
// successful health dial, following Start's endpoint priority.
func (a *App) notificationHostKey() string {
	if k := a.currentHostKey(); k != "" {
		return k
	}
	if a.lastReq.url != "" {
		return a.hostKeyForReq(a.lastReq)
	}
	if a.connURL != "" {
		return a.hostKeyForReq(connectReq{url: a.connURL})
	}
	if s := a.cfg(); s != nil {
		if h, ok := s.ActiveHost(); ok {
			return endpointIdentity(h.URL)
		}
	}
	if a.localAvailable() {
		return "local"
	}
	return ""
}

func (a *App) requestOpenNotification(host, sid string) {
	if sid == "" {
		return
	}
	current := a.notificationHostKey()
	if host != "" && current != "" && host != current {
		a.showActionError("This conversation belongs to another host. Switch to that host to open it.",
			notificationScope(host, sid), nil)
		return
	}
	a.notifySeq++
	seq := a.notifySeq
	a.pendingOpenSession = ""
	a.pendingOpenHost = ""
	a.dismissOverlaysForNotification()
	if host == "" {
		host = current
	}
	if a.backend == nil || a.connState.Peek() != "online" || !a.started {
		a.pendingOpenSession = sid
		a.pendingOpenHost = host
		return
	}
	a.openNotificationSession(seq, host, sid)
}

// invalidateNotificationLookup drops any pending notification target
// and invalidates an in-flight lookup when the user navigates or the
// host connection changes.
func (a *App) invalidateNotificationLookup() {
	a.pendingOpenSession = ""
	a.pendingOpenHost = ""
	a.notifySeq++
}

// dismissOverlaysForNotification clears anything covering the
// conversation before a notification jump; dirReturnNew is cleared
// before closing the picker so its close watcher cannot reopen the
// New session dialog.
func (a *App) dismissOverlaysForNotification() {
	a.closeSettings()
	a.connectDlg.Set(false)
	a.newSessDlg.Set(false)
	a.paletteOpen.Set(false)
	a.historyOpen.Set(false)
	a.dirReturnNew = false
	a.dirOpen.Set(false)
	a.sheetOpen.Set(false)
	a.drawerOpen.Set(false)
}

func (a *App) notificationHostMatches(host string) bool {
	if host == "" {
		return true
	}
	current := a.notificationHostKey()
	return current == "" || current == host
}

func (a *App) notificationRetry(host, id string) func() {
	return func() {
		a.post(func() {
			if a.closed {
				return
			}
			a.requestOpenNotification(host, id)
		})
	}
}

func (a *App) applyNotificationLookup(items []protocol.SessionInfo, id, scope string, err error, retry func()) {
	if a.modalOpen() || a.settingsOpen.Peek() {
		return
	}
	if err != nil {
		a.showActionError("Could not open conversation: "+err.Error(), scope, retry)
		return
	}
	for _, info := range items {
		if info.ID == id {
			a.clearNotificationError()
			a.openHistorySession(info)
			return
		}
	}
	a.showActionError("Conversation not found: it may have been removed.", scope, retry)
}

// openNotificationSession selects a live conversation, reopens a
// stopped one read-only from stored history, or reports that it is gone.
func (a *App) openNotificationSession(seq int, host, id string) {
	if seq != a.notifySeq || a.modalOpen() || a.settingsOpen.Peek() || !a.notificationHostMatches(host) {
		return
	}
	scope := notificationScope(host, id)
	if a.sessionAvailable(id) {
		a.clearNotificationError()
		a.selectSession(id)
		a.refreshActive()
		return
	}
	b := a.backend
	if b == nil || a.connState.Peek() != "online" {
		a.pendingOpenSession = id
		a.pendingOpenHost = host
		return
	}
	gen := a.connGen
	ctx := a.workCtxOrBG()
	retry := a.notificationRetry(host, id)
	var items []protocol.SessionInfo
	var err error
	done := make(chan struct{})
	a.notifyLookupQueued = done
	a.guardedDone(gen, done, func() {
		items, err = b.ListSessionsWithStopped(ctx)
	}, func() bool { return seq == a.notifySeq }, func() {
		a.applyNotificationLookup(items, id, scope, err, retry)
	})
}

func (a *App) sessionAvailable(id string) bool {
	for _, si := range a.sessions.Peek() {
		if si.ID == id {
			return true
		}
	}
	return a.retainedHistory[id] && a.threads[id] != nil
}

// consumePendingOpenSession opens a notification target once the first
// live session list has arrived after launch.
func (a *App) consumePendingOpenSession() {
	id := a.pendingOpenSession
	host := a.pendingOpenHost
	if id == "" {
		return
	}
	a.pendingOpenSession = ""
	a.pendingOpenHost = ""
	if a.modalOpen() || a.settingsOpen.Peek() {
		return
	}
	current := a.notificationHostKey()
	if host != "" && current != "" && host != current {
		return
	}
	if host == "" {
		host = current
	}
	a.openNotificationSession(a.notifySeq, host, id)
}

// maybeNotifySession fires a notification when a background session
// crosses into a state that wants the human: blocked on approval,
// finished, or failed. The first observation of a session only seeds
// the map so startup does not replay old completions.
func (a *App) maybeNotifySession(info protocol.SessionInfo) {
	if info.ID == "" {
		return
	}
	if a.notifiedStatus == nil {
		a.notifiedStatus = map[string]protocol.SessionStatus{}
	}
	prev, seen := a.notifiedStatus[info.ID]
	if seen && prev == info.Status {
		return
	}
	a.notifiedStatus[info.ID] = info.Status
	if !seen || info.Status == prev {
		return
	}
	if a.activeID.Peek() == info.ID {
		return
	}
	if a.notificationsOn != nil && !a.notificationsOn.Peek() {
		return
	}
	if a.onNotify == nil {
		return
	}
	body := a.notificationBody(info)
	if body == "" {
		return
	}
	a.onNotify(notificationID(a.notificationHostKey(), info.ID), sessionTitle(info), body)
}

func (a *App) notificationBody(info protocol.SessionInfo) string {
	switch info.Status {
	case protocol.StatusNeedsYou:
		if reason := strings.TrimSpace(info.NeedsYouReason); reason != "" {
			return "Needs your input · " + reason
		}
		return "Needs your input"
	case protocol.StatusDone:
		if snippet := a.lastAssistantSnippet(info.ID); snippet != "" {
			return "Finished · " + snippet
		}
		return "Finished"
	case protocol.StatusError:
		if snippet := a.lastErrorSnippet(info.ID); snippet != "" {
			return "Failed · " + snippet
		}
		return "Session failed"
	default:
		return ""
	}
}

func (a *App) lastAssistantSnippet(id string) string {
	th := a.threads[id]
	if th == nil {
		return ""
	}
	for i := len(th.Items) - 1; i >= 0; i-- {
		it := th.Items[i]
		if it.Kind != KindAssistant {
			continue
		}
		if text := notificationSnippet(it.Text); text != "" {
			return text
		}
	}
	return ""
}

func (a *App) lastErrorSnippet(id string) string {
	th := a.threads[id]
	if th == nil {
		return ""
	}
	for i := len(th.Items) - 1; i >= 0; i-- {
		it := th.Items[i]
		if !isFailureItem(it) {
			continue
		}
		if text := notificationSnippet(it.Text); text != "" {
			return text
		}
	}
	return ""
}

func isFailureItem(it *ChatItem) bool {
	if it.IsError {
		return true
	}
	switch it.Kind {
	case KindError:
		return true
	}
	return false
}

func notificationSnippet(text string) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return text
}
