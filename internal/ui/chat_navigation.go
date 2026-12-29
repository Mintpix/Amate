// Chat navigation: bounded rendering windows, reading-position
// persistence, jump-to-latest/unread, and in-conversation search.
package ui

import (
	"math"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// publishChatWindow clamps the visible item window and updates the
// signals the chat view renders.
func (a *App) publishChatWindow(tv *ThreadView) {
	if tv == nil {
		return
	}
	n := len(tv.Thread.Items)
	if !tv.winInit {
		tv.winInit = true
		tv.winTail = true
		tv.winStart = max(0, n-chatWindowSize)
		tv.winEnd = n
	} else if tv.winTail {
		tv.winStart = max(0, n-chatWindowSize)
		tv.winEnd = n
	} else {
		tv.winStart = min(max(tv.winStart, 0), n)
		tv.winEnd = min(max(tv.winEnd, tv.winStart), n)
		if tv.winEnd-tv.winStart > chatWindowSize {
			tv.winEnd = tv.winStart + chatWindowSize
		}
	}
	rows := tv.Rows.Peek()
	if len(rows) != n {
		return
	}
	start, end := tv.winStart, tv.winEnd
	if start > len(rows) {
		start = len(rows)
	}
	if end > len(rows) {
		end = len(rows)
	}
	if end < start {
		end = start
	}
	vis := rows[start:end]
	old := tv.VisibleRows.Peek()
	changed := len(vis) != len(old)
	if !changed {
		for i := range vis {
			if vis[i] != old[i] {
				changed = true
				break
			}
		}
	}
	if changed {
		tv.rowEls = map[string]ui.Element{}
		tv.VisibleRows.Set(vis)
	}
	tv.HasEarlier.Set(start > 0)
	tv.HasLater.Set(end < len(rows))
}

// chatFollowingNewest reports whether the UI is at the latest message
// and the visible window is anchored to the tail.
func chatFollowingNewest(tv *ThreadView) bool {
	return tv != nil && tv.winTail && tv.ChatScroll.MaxY()-tv.ChatScroll.Y() <= 12
}

func (a *App) loadEarlierChat(id string) {
	tv := a.views[id]
	if tv == nil || tv.winStart <= 0 {
		return
	}
	tv.winStart = max(0, tv.winStart-chatWindowSize)
	tv.winEnd = min(len(tv.Thread.Items), tv.winStart+chatWindowSize)
	tv.winTail = false
	a.publishChatWindow(tv)
}

func (a *App) loadNewerChat(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	n := len(tv.Thread.Items)
	if tv.winEnd >= n {
		return
	}
	tv.winStart = min(max(0, n-chatWindowSize), tv.winStart+chatWindowSize)
	tv.winEnd = min(n, tv.winStart+chatWindowSize)
	tv.winTail = tv.winEnd >= n && tv.winStart >= max(0, n-chatWindowSize)
	a.publishChatWindow(tv)
}

func (a *App) jumpToLatest(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	tv.winTail = true
	tv.firstUnread = ""
	tv.NewBelow.Set(0)
	a.publishChatWindow(tv)
	tv.ChatScroll.ScrollTo(0, math.MaxFloat32, ui.Smooth)
}

// scrollToChatItem brings one item into view, widening/moving the
// bounded window when the target is outside it.
func (a *App) scrollToChatItem(tv *ThreadView, idx int, align s.Alignment) {
	if tv == nil {
		return
	}
	n := len(tv.Thread.Items)
	if idx < 0 || idx >= n {
		return
	}
	if idx < tv.winStart || idx >= tv.winEnd || tv.winTail && idx < max(0, n-chatWindowSize) {
		start := max(0, idx-chatWindowContext)
		if start+chatWindowSize > n {
			start = max(0, n-chatWindowSize)
		}
		end := min(n, start+chatWindowSize)
		if end <= idx {
			end = min(n, idx+1)
			start = max(0, end-chatWindowSize)
		}
		tv.winStart, tv.winEnd = start, end
		tv.winTail = false
		a.publishChatWindow(tv)
	}
	id := tv.Thread.Items[idx].ID
	if el, ok := tv.rowEls[id]; ok && el.LayoutBounds().W > 0 {
		el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: align})
		return
	}
	tv.pendingScrollID = id
	tv.pendingAlign = align
}

func (a *App) jumpToUnread(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	th := tv.Thread
	idx := -1
	if tv.firstUnread != "" {
		for i, it := range th.Items {
			if it != nil && it.ID == tv.firstUnread {
				idx = i
				break
			}
		}
	}
	if idx < 0 && len(th.Items) > 0 {
		idx = len(th.Items) - 1
	}
	tv.NewBelow.Set(0)
	tv.firstUnread = ""
	a.scrollToChatItem(tv, idx, s.Start)
}

// noteLiveEvent marks new output below the viewport when the reader is
// scrolled up, without disturbing their position.
func (a *App) noteLiveEvent(sid string, ev protocol.Event, beforeItems int) {
	switch ev.Type {
	case protocol.EventUserMessage, protocol.EventTextDelta, protocol.EventTextDone,
		protocol.EventThinkingDone, protocol.EventToolStart, protocol.EventToolEnd,
		protocol.EventTurnDone, protocol.EventTurnError:
	default:
		return
	}
	tv := a.views[sid]
	if tv == nil || chatFollowingNewest(tv) {
		return
	}
	th := tv.Thread
	appended := len(th.Items) - beforeItems
	if appended <= 0 || len(th.Items) == 0 {
		return
	}
	if tv.NewBelow.Peek() == 0 {
		idx := min(max(beforeItems, 0), len(th.Items)-1)
		tv.firstUnread = th.Items[idx].ID
	}
	tv.NewBelow.Set(tv.NewBelow.Peek() + appended)
}

func storedReadSeq(storeRead func(string, string) int64, hostKey, id string) int64 {
	if storeRead == nil || id == "" {
		return 0
	}
	return storeRead(hostKey, id)
}

func (a *App) storedReadSeq(id string) int64 {
	store := a.cfg()
	if store == nil || id == "" {
		return 0
	}
	return storedReadSeq(store.ReadSeq, a.hostKey.Peek(), id)
}

func (a *App) saveReadingPosition(id string) {
	if id == "" {
		return
	}
	tv := a.views[id]
	th := a.threads[id]
	if tv == nil || th == nil || len(th.Items) == 0 {
		return
	}
	var seq int64
	if chatFollowingNewest(tv) && !tv.ChatScroll.Scrolling() {
		seq = th.LastSeq()
	} else {
		seq = a.visibleReadSeq(tv)
	}
	if seq <= 0 {
		return
	}
	if store := a.cfg(); store != nil {
		_ = store.SetReadSeq(a.hostKey.Peek(), id, seq)
	}
}

// visibleReadSeq returns the highest event sequence among rows that
// intersect the chat viewport.
func (a *App) visibleReadSeq(tv *ThreadView) int64 {
	vp := tv.chatScrollEl.Bounds()
	if vp.H <= 0 {
		return 0
	}
	var maxSeq int64
	items := tv.Thread.Items
	start := min(max(tv.winStart, 0), len(items))
	end := min(max(tv.winEnd, start), len(items))
	for i := start; i < end; i++ {
		it := items[i]
		if it == nil || it.Seq <= 0 {
			continue
		}
		el, ok := tv.rowEls[it.ID]
		if !ok {
			continue
		}
		r := el.Bounds()
		if r.H <= 0 {
			continue
		}
		if r.Y+r.H > vp.Y+1 && r.Y < vp.Y+vp.H-1 && it.Seq > maxSeq {
			maxSeq = it.Seq
		}
	}
	if maxSeq == 0 {
		for i := end - 1; i >= start; i-- {
			if items[i] != nil && items[i].Seq > 0 {
				return items[i].Seq
			}
		}
	}
	return maxSeq
}

// restoreReadingPosition restores the saved anchor once, after the
// first successful replay of this visit.
func (a *App) restoreReadingPosition(id string) {
	tv := a.views[id]
	if tv == nil || !tv.restorePending {
		return
	}
	tv.restorePending = false
	saved := tv.restoreSeq
	tv.restoreSeq = 0
	th := tv.Thread
	n := len(th.Items)
	if saved <= 0 || n == 0 {
		return
	}
	idx := 0
	for i, it := range th.Items {
		if it == nil {
			continue
		}
		if it.Seq > 0 && it.Seq <= saved {
			idx = i
		}
	}
	if idx >= n-1 {
		tv.winTail = true
		a.publishChatWindow(tv)
		tv.ChatScroll.ScrollTo(0, math.MaxFloat32)
		return
	}
	tv.winTail = false
	a.scrollToChatItem(tv, idx, s.End)
}

// MatchChatItems returns item indices matching query (case-insensitive)
// across message text, tool fields, and answered decisions.
func MatchChatItems(th *SessionThread, query string) []int {
	if th == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var out []int
	for i, it := range th.Items {
		if it == nil {
			continue
		}
		hay := strings.ToLower(strings.Join([]string{
			it.Text, it.ToolName, it.ToolArgs, it.ToolResult,
			it.Decision.Title, it.Decision.Answer,
		}, "\n"))
		if strings.Contains(hay, q) {
			out = append(out, i)
		}
	}
	return out
}

func (a *App) activeInTerminalMode(id string) bool {
	if id == "" || a.sessionReadOnly(id) {
		return false
	}
	ws := a.termWS[id]
	return ws != nil && ws.Mode.Peek() == 1
}

func (a *App) openActiveFind() {
	if a.modalOpen() || a.settingsOpen.Peek() {
		return
	}
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	if a.activeInTerminalMode(id) {
		ws := a.termWS[id]
		if ts := ws.active(); ts != nil {
			ts.FindOpen.Set(true)
		}
		return
	}
	a.openChatFind(id)
}

func (a *App) closeTerminalFind(ts *TerminalViewState) {
	if ts == nil {
		return
	}
	if ts.FindOpen != nil {
		ts.FindOpen.Set(false)
	}
	if ts.FindQuery != nil {
		ts.FindQuery.Set("")
	}
	if ts.FindStatus != nil {
		ts.FindStatus.Set("")
	}
	ts.findQuery = ""
	ts.findLines = nil
	ts.findPos = 0
}

func (a *App) closeWorkspaceTerminalFind(sid string) {
	ws := a.termWS[sid]
	if ws == nil {
		return
	}
	for _, ts := range ws.Tabs.Peek() {
		a.closeTerminalFind(ts)
	}
}

func (a *App) openChatFind(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	tv.FindOpen.Set(true)
}

func (a *App) closeChatFind(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	tv.FindOpen.Set(false)
	tv.FindQuery.Set("")
	tv.FindStatus.Set("")
	tv.findMatches = nil
	tv.findPos = 0
}

func (a *App) updateChatFind(id string) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	query := tv.FindQuery.Peek()
	tv.findMatches = MatchChatItems(tv.Thread, query)
	tv.findPos = 0
	if strings.TrimSpace(query) == "" {
		tv.FindStatus.Set("")
		return
	}
	if len(tv.findMatches) == 0 {
		tv.FindStatus.Set(T("No matches"))
		return
	}
	tv.FindStatus.Set(Tf("%d of %d", 1, len(tv.findMatches)))
	a.scrollToChatItem(tv, tv.findMatches[0], s.Center)
}

func (a *App) findNextMatch(id string, delta int) {
	tv := a.views[id]
	if tv == nil {
		return
	}
	if len(tv.findMatches) == 0 {
		a.updateChatFind(id)
		return
	}
	tv.findPos = (tv.findPos + delta + len(tv.findMatches)) % len(tv.findMatches)
	tv.FindStatus.Set(Tf("%d of %d", tv.findPos+1, len(tv.findMatches)))
	a.scrollToChatItem(tv, tv.findMatches[tv.findPos], s.Center)
}
