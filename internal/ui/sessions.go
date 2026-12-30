// Sessions, streaming, prompts, and approvals.
package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func (a *App) refreshSessions(gen int, b Backend) {
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.sessionsSeq++
	seq := a.sessionsSeq
	var list []protocol.SessionInfo
	var err error
	a.guarded(gen, func() {
		list, err = b.ListConversations(ctx)
	}, func() bool { return seq == a.sessionsSeq }, func() {
		if err != nil {
			if ctx.Err() == nil {
				a.sessionsErr.Set(err.Error())
				a.noteBackendError(err)
			}
			return
		}
		a.sessionsErr.Set("")
		seen := make(map[string]bool, len(list))
		for i, info := range list {
			seen[info.ID] = true
			delete(a.retainedHistory, info.ID)
			th := a.threads[info.ID]
			if th == nil {
				th = NewSessionThread(info)
				a.threads[info.ID] = th
			} else {
				// A slow list reply must not regress status that SSE
				// already advanced past the server's snapshot.
				if th.LastSeq() > info.LastSeq {
					info.Status = th.Info.Status
					info.NeedsYouReason = th.Info.NeedsYouReason
				}
				list[i] = info
				th.Info = info
				if th.LastSeq() <= info.LastSeq {
					// Session metadata is the durable queue source; adopt
					// it when the list snapshot is at least as new as the
					// events already folded into the thread.
					th.SetQueueFromInfo(info)
				}
			}
			if tv := a.views[info.ID]; tv != nil {
				a.syncThread(tv)
			}
			a.maybeNotifySession(th.Info)
		}
		a.sessions.Set(list)
		a.syncKeepAwake()
		for id := range a.threads {
			if seen[id] || a.retainedHistory[id] {
				continue
			}
			a.forgetSession(id)
		}
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		a.consumePendingOpenSession()
		a.restoreLastSession()
	})
}

// restoreLastSession reopens the conversation the user was last
// reading on this host once per connection, when nothing else was
// selected (a notification target still wins).
func (a *App) restoreLastSession() {
	if a.activeID.Peek() != "" || a.restoredFor == a.connGen || a.pendingOpenSession != "" {
		return
	}
	a.restoredFor = a.connGen
	store := a.cfg()
	if store == nil {
		return
	}
	id := store.LastSession(a.hostKey.Peek())
	if id == "" {
		return
	}
	for _, info := range a.sessions.Peek() {
		if info.ID == id {
			a.selectSession(id)
			return
		}
	}
}

// storedDraft reads the persisted unsent draft for one conversation.
func (a *App) storedDraft(sessionID string) string {
	store := a.cfg()
	if store == nil || sessionID == "" {
		return ""
	}
	return store.Draft(a.hostKey.Peek(), sessionID)
}

// persistDraft stores one conversation's unsent composer text so a
// restart or crash never loses it.
func (a *App) persistDraft(sessionID, text string) {
	if sessionID == "" {
		return
	}
	store := a.cfg()
	if store == nil {
		return
	}
	_ = store.SetDraft(a.hostKey.Peek(), sessionID, text)
}

// persistActiveDraft flushes the visible composer into the store.
func (a *App) persistActiveDraft() {
	id := a.activeID.Peek()
	if id == "" || a.sessionReadOnly(id) {
		return
	}
	a.persistDraft(id, a.composer.Peek())
}

func (a *App) refreshNeedsYou(gen int, b Backend) {
	ctx := a.workCtx
	if ctx == nil {
		return
	}
	a.needsSeq++
	seq := a.needsSeq
	var items []protocol.NeedsYouItem
	var nerr error
	a.guarded(gen, func() {
		items, nerr = b.NeedsYou(ctx)
	}, func() bool { return seq == a.needsSeq }, func() {
		if nerr != nil {
			if ctx.Err() == nil {
				a.needsErr.Set("Could not refresh Needs you: " + nerr.Error())
				a.noteBackendError(nerr)
			}
			return
		}
		a.needsErr.Set("")
		a.needsYou.Set(items)
	})
}

func (a *App) refreshActive() {
	if a.backend == nil {
		return
	}
	gen, b := a.connGen, a.backend
	a.refreshSessions(gen, b)
	a.refreshNeedsYou(gen, b)
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	if th := a.threads[id]; th != nil {
		a.startStream(gen, b, th)
	}
}

func (a *App) activeThread() *SessionThread {
	// Depend on threadsVer so reactive callers refresh when thread
	// metadata changes (resume, archive, restore).
	a.threadsVer.Get()
	return a.threads[a.activeID.Get()]
}

func (a *App) selectSession(id string) {
	if id == "" {
		return
	}
	a.invalidateNotificationLookup()
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.closeSettings()
	}
	old := a.activeID.Peek()
	if old != id {
		if old != "" {
			a.drafts[old] = a.composer.Peek()
			a.persistDraft(old, a.composer.Peek())
			a.saveReadingPosition(old)
			if tv := a.views[old]; tv != nil && tv.FindOpen.Peek() {
				a.closeChatFind(old)
			}
			a.closeWorkspaceTerminalFind(old)
		}
		a.sessionSeq++
		a.clearActionError()
		a.activeID.Set(id)
		if _, ok := a.drafts[id]; !ok {
			a.drafts[id] = a.storedDraft(id)
		}
		a.composer.Set(a.drafts[id])
		a.pendingImages.Set(nil)
		if store := a.cfg(); store != nil {
			_ = store.SetLastSession(a.hostKey.Peek(), id)
		}
	}
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.approvalIn = map[string]*ui.Signal[string]{}
	a.approvalForms = map[string]*approvalFormState{}
	a.approvalReason = map[string]*ui.Signal[string]{}
	a.forkOpen.Set(false)
	a.forkErr.Set("")
	a.queueEditID.Set("")
	a.queueErr.Set("")
	a.inspSeq++
	a.ptySeq++
	a.gitSeq++
	a.filesSeq++
	a.gitDiffSeq++
	th := a.threads[id]
	if th == nil {
		th = NewSessionThread(protocol.SessionInfo{ID: id})
		a.threads[id] = th
	}
	a.threadView(id)
	if old != id {
		if tv := a.views[id]; tv != nil {
			tv.restorePending = true
			tv.restoreSeq = a.storedReadSeq(id)
		}
	}
	if tv := a.views[id]; tv != nil {
		tv.Git.ConfirmDiscard.Set("")
		tv.WorktreeConfirm.Set(false)
		tv.WorktreeErr.Set("")
		tv.WorktreePreview.Set(nil)
		tv.WorktreeDeleteBranch.Set(false)
	}
	if a.sessionReadOnly(id) {
		a.terminalWorkspace(id).Mode.Set(0)
	}
	// Keep the open inspector and saved split surfaces across session
	// switches, downgrading stale PTY panes before reloading their data.
	a.prunePanes()
	a.reloadWorkspacePanes()
	if a.backend != nil {
		delete(a.historyReplayReady, id)
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.startStream(a.connGen, a.backend, th)
	}
}

func (a *App) startStream(gen int, b Backend, th *SessionThread) {
	if a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
	parent := a.workCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	a.streamSeq++
	seq := a.streamSeq
	a.stream = streamCtl{ctx: ctx, cancel: cancel, sid: th.Info.ID, seq: seq,
		replayDone: make(chan struct{})}
	a.reconnecting.Set(false)
	a.streamState.Set("idle")
	follow := th.Info.Status != protocol.StatusStopped && !a.sessionReadOnly(th.Info.ID)
	a.replayAndStream(gen, b, th, ctx, seq, follow)
}

func (a *App) replayAndStream(gen int, b Backend, th *SessionThread, sctx context.Context, sseq int, follow bool) {
	sid := th.Info.ID
	done := a.stream.replayDone
	a.run(func() {
		res, err := b.Events(sctx, sid, th.LastSeq())
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != sid || a.stream.seq != sseq || sctx.Err() != nil {
				return
			}
			if err == nil {
				a.historyReplayReady[sid] = true
				th.ApplyEvents(res.Events)
				if !follow {
					// Historical replay may contain old running or
					// approval events; the session stays stopped and
					// read-only regardless of its recorded transitions.
					th.Info.Status = protocol.StatusStopped
					th.Info.NeedsYouReason = ""
					th.Progress = ""
					th.Pending = nil
					th.finalizeStreaming()
				}
				a.reconnecting.Set(false)
				if follow {
					a.streamState.Set("live")
				} else {
					a.streamState.Set("idle")
				}
				a.clearActionErrorScope("stream:" + sid)
				a.syncThreadByID(sid)
				a.syncKeepAwake()
				a.restoreReadingPosition(sid)
				a.threadsVer.Set(a.threadsVer.Peek() + 1)
				return
			}
			delete(a.historyReplayReady, sid)
			a.streamState.Set("failed")
			a.noteBackendError(err)
			a.threadsVer.Set(a.threadsVer.Peek() + 1)
			sidCopy, genCopy, bCopy := sid, gen, b
			a.showActionError("Could not load conversation: "+err.Error(), "stream:"+sid,
				func() { a.retryStreamReplay(genCopy, bCopy, sidCopy, sseq, follow) })
		})
		close(done)
		if sctx.Err() != nil || !a.async || !follow {
			return
		}
		go a.streamLoop(gen, b, th, sid, sctx, sseq)
	})
}

// retryStreamReplay reconnects replay for the failed active stream;
// stopped history sessions still replay without subscribing to SSE.
func (a *App) retryStreamReplay(gen int, b Backend, sid string, expected int, follow bool) {
	if !a.live(gen) || a.activeID.Peek() != sid || a.stream.seq != expected {
		return
	}
	th := a.threads[sid]
	if th == nil {
		return
	}
	if a.stream.cancel != nil {
		a.stream.cancel()
	}
	parent := a.workCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	a.streamSeq++
	seq := a.streamSeq
	a.stream = streamCtl{ctx: ctx, cancel: cancel, sid: sid, seq: seq,
		replayDone: make(chan struct{})}
	a.replayAndStream(gen, b, th, ctx, seq, follow)
}

func (a *App) streamLoop(gen int, b Backend, th *SessionThread, sid string, ctx context.Context, sseq int) {
	backoff := 200 * time.Millisecond
	failures := 0
	for {
		var madeProgress atomic.Bool
		_, err := b.StreamEventsOpen(ctx, sid, th.LastSeq(), func() {
			madeProgress.Store(true)
			a.post(func() {
				if a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq && ctx.Err() == nil {
					a.reconnecting.Set(false)
					a.streamState.Set("live")
					a.clearActionErrorScope("stream:" + sid)
				}
			})
		}, func(ev protocol.Event) {
			madeProgress.Store(true)
			a.post(func() {
				if a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq && ctx.Err() == nil {
					a.reconnecting.Set(false)
					a.streamState.Set("live")
					beforeItems := len(th.Items)
					th.ApplyEvent(ev)
					a.noteLiveEvent(sid, ev, beforeItems)
					a.clearActionErrorScope("stream:" + sid)
					a.syncThreadByID(sid)
					a.syncKeepAwake()
					if ev.Type == protocol.EventTurnDone || ev.Type == protocol.EventTurnError ||
						ev.Type == protocol.EventStatusChanged {
						a.queueChangeRefresh(gen, b)
					}
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		if madeProgress.Swap(false) {
			failures = 0
			backoff = 200 * time.Millisecond
		}
		failures++
		attempt := failures
		streamErr := err
		errText := "stream ended"
		if streamErr != nil {
			errText = streamErr.Error()
		}
		a.post(func() {
			if ctx.Err() != nil || !a.live(gen) || a.activeID.Peek() != sid || a.stream.seq != sseq {
				return
			}
			scope := "stream:" + sid
			if attempt <= a.reconnectGrace {
				// The loop is already retrying: a quiet banner says so
				// instead of a red error card the user would "retry".
				a.reconnecting.Set(true)
				a.streamState.Set("reconnecting")
				return
			}
			a.reconnecting.Set(false)
			a.streamState.Set("failed")
			a.noteBackendError(streamErr)
			if a.actionErr.Peek() != "" && a.actionScope != scope {
				return
			}
			sidCopy, genCopy, bCopy := sid, gen, b
			a.showActionError("Session stream disconnected: "+errText, scope, func() {
				if !a.live(genCopy) || a.activeID.Peek() != sidCopy || a.threads[sidCopy] == nil {
					return
				}
				a.startStream(genCopy, bCopy, a.threads[sidCopy])
			})
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff *= 2; backoff > 3*time.Second {
				backoff = 3 * time.Second
			}
		}
	}
}

func (a *App) forgetSession(id string) {
	delete(a.retainedHistory, id)
	delete(a.resumeContextMissing, id)
	delete(a.threads, id)
	delete(a.views, id)
	delete(a.drafts, id)
	delete(a.sidebarMeta, id)
	a.closeSessionTerminals(id)
	delete(a.historyReplayReady, id)
	if a.activeID.Peek() != id {
		return
	}
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.composer.Set("")
	a.streamSeq++
	a.reconnecting.Set(false)
	a.streamState.Set("idle")
	if a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
	a.inspSeq++
	a.ptySeq++
	a.gitSeq++
	a.filesSeq++
	a.gitDiffSeq++
}

func (a *App) createSession() {
	if a.newSessBusy.Peek() {
		return
	}
	b := a.backend
	if b == nil {
		a.newSessErr.Set("Connect to a daemon before creating a session")
		return
	}
	gen := a.connGen
	seq := a.newSessSeq
	hostKey := a.currentHostKey()
	agent := protocol.AgentPi
	if a.newAgentSel.Peek() == 1 {
		agent = protocol.AgentAgy
	}
	req := protocol.CreateSessionRequest{Agent: agent, Cwd: a.cwdIn.Peek(),
		Name: strings.TrimSpace(a.newSessName.Peek())}
	if agent == protocol.AgentAgy && a.newManualAppr.Peek() {
		req.ApprovalMode = protocol.ApprovalManual
	}
	if a.newSessWT.Peek() {
		branch := strings.TrimSpace(a.newSessBranch.Peek())
		if branch == "" {
			a.newSessErr.Set("Enter a branch name for the new git worktree, or turn off worktree creation.")
			return
		}
		req.WorktreeBranch = branch
		req.BaseRef = strings.TrimSpace(a.newSessBaseRef.Peek())
	}
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	a.newSessCancel = cancel
	a.newSessErr.Set("")
	a.newSessBusy.Set(true)
	var info protocol.SessionInfo
	var cerr error
	done := a.newSessDone
	a.newSessDone = nil
	a.guardedDone(gen, done, func() {
		info, cerr = b.CreateSession(ctx, req)
	}, func() bool { return seq == a.newSessSeq && a.newSessDlg.Peek() }, func() {
		cancel()
		a.newSessCancel = nil
		a.newSessBusy.Set(false)
		if cerr != nil {
			a.newSessErr.Set("Could not create session: " + cerr.Error() + ". Check agent settings and try again.")
			return
		}
		// Capture edits made while CreateSession was in flight; every
		// edit up to completion becomes the new draft.
		summary := strings.TrimSpace(a.newSessSummary.Peek())
		a.newSessErr.Set("")
		a.newSessDlg.Set(false)
		a.newSessHandoff.Set(false)
		list := append([]protocol.SessionInfo(nil), a.sessions.Peek()...)
		found := false
		for _, si := range list {
			if si.ID == info.ID {
				found = true
				break
			}
		}
		if !found {
			list = append(list, info)
		}
		a.sessionsSeq++
		a.sessions.Set(list)
		a.syncKeepAwake()
		if th := a.threads[info.ID]; th != nil {
			th.Info = info
		} else {
			a.threads[info.ID] = NewSessionThread(info)
		}
		a.noteSessionMeta(info)
		a.rememberCreatedCwd(hostKey, req, info)
		if summary != "" {
			// Handoff summaries are prefilled drafts only: never send them
			// automatically, and leave the original conversation intact.
			a.drafts[info.ID] = summary
			a.persistDraft(info.ID, summary)
		}
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		a.selectSession(info.ID)
	})
}

// rememberCreatedCwd stores the repository directory for a worktree
// session rather than the disposable worktree path, so a later Last-
// directory session returns to the repository. Non-worktree sessions
// use the daemon-normalized session cwd when available.
func (a *App) rememberCreatedCwd(hostKey string, req protocol.CreateSessionRequest, info protocol.SessionInfo) {
	store := a.cfg()
	if store == nil {
		return
	}
	cwd := info.Cwd
	if info.WorktreePath != "" {
		if root := hostPathWorktreeRepo(info.WorktreePath); root != "" {
			cwd = root
		}
	} else if cwd == "" {
		cwd = req.Cwd
	}
	if cwd == "" {
		return
	}
	if err := store.SetLastCwd(hostKey, cwd); err != nil {
		a.persistErr.Set("Could not remember the last working directory")
	}
}

func sessionDismissVerb(info protocol.SessionInfo) string {
	if info.Status == protocol.StatusStopped {
		return "Archive conversation"
	}
	return "Stop agent"
}

// requestStopAgent asks before ending a live agent runtime; a stopped
// conversation row archives instead of touching the daemon runtime.
func (a *App) requestStopAgent(id string) {
	if id == "" {
		return
	}
	if a.sessionReadOnly(id) {
		a.archiveSession(id)
		return
	}
	name := id
	for _, si := range a.sessions.Peek() {
		if si.ID == id {
			name = sessionTitle(si)
			break
		}
	}
	a.dismissTransientOverlays()
	a.stopConfirmID.Set(id)
	a.stopConfirmName.Set(name)
	a.stopConfirm.Set(true)
}

// closeReadOnly dismisses a read-only conversation view without
// archiving or deleting anything on the daemon.
func (a *App) closeReadOnly(id string) {
	if a.activeID.Peek() == id {
		a.drafts[id] = a.composer.Peek()
		a.persistDraft(id, a.composer.Peek())
	}
	if a.stream.sid == id && a.stream.cancel != nil {
		a.stream.cancel()
		a.stream = streamCtl{}
	}
	a.forgetSession(id)
	a.threadsVer.Set(a.threadsVer.Peek() + 1)
	a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
}

// archiveSession hides a finished conversation from the default list.
func (a *App) archiveSession(id string) {
	b := a.backend
	if b == nil || id == "" {
		return
	}
	gen := a.connGen
	scope := "archive:" + id
	retry := func() {
		if a.live(gen) {
			a.archiveSession(id)
		}
	}
	onSuccess := func() {
		if a.activeID.Peek() == id {
			a.closeReadOnly(id)
		}
		list := a.sessions.Peek()
		out := make([]protocol.SessionInfo, 0, len(list))
		for _, si := range list {
			if si.ID != id {
				out = append(out, si)
			}
		}
		a.sessionsSeq++
		a.sessions.Set(out)
		a.syncKeepAwake()
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
	}
	a.callError(gen, "Could not archive conversation", scope, nil, func(ctx context.Context) error {
		_, err := b.ArchiveSession(ctx, id, true)
		return err
	}, retry, onSuccess, nil)
}

// restoreActive puts an archived conversation back in the default list.
func (a *App) restoreActive() {
	id := a.activeID.Peek()
	b := a.backend
	if id == "" || b == nil {
		return
	}
	gen := a.connGen
	scope := "restore:" + id
	var restored protocol.SessionInfo
	retry := func() {
		if a.live(gen) {
			a.restoreActive()
		}
	}
	onSuccess := func() {
		if th := a.threads[id]; th != nil {
			th.Info.Archived = false
		}
		list := a.sessions.Peek()
		found := false
		for i := range list {
			if list[i].ID == id {
				list[i] = restored
				found = true
			}
		}
		if !found {
			list = append([]protocol.SessionInfo{restored}, list...)
		}
		a.sessionsSeq++
		a.sessions.Set(list)
		a.syncKeepAwake()
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
	}
	a.callError(gen, "Could not restore conversation", scope, nil, func(ctx context.Context) error {
		info, err := b.ArchiveSession(ctx, id, false)
		if err != nil {
			return err
		}
		restored = info
		return nil
	}, retry, onSuccess, nil)
}

// resumeActive reopens the active stopped pi conversation in place so
// the agent continues with its own saved context.
// canResumeConversation reports whether the agent recorded enough
// native identity for in-place resume: Pi always uses the stable
// Amate session ID, while agy needs a hook-captured conversation ID.
func canResumeConversation(info protocol.SessionInfo) bool {
	if info.Agent == protocol.AgentPi {
		return true
	}
	return info.Agent == protocol.AgentAgy && strings.TrimSpace(info.NativeConversationID) != ""
}

func (a *App) resumeActive() {
	id := a.activeID.Peek()
	b := a.backend
	if id == "" || b == nil || a.connState.Peek() != "online" {
		return
	}
	th := a.threads[id]
	if th == nil || !canResumeConversation(th.Info) {
		return
	}
	gen := a.connGen
	scope := "resume:" + id
	var resumed protocol.SessionInfo
	valid := func() bool { return a.activeID.Peek() == id }
	retry := func() {
		if a.live(gen) && valid() {
			a.resumeActive()
		}
	}
	onSuccess := func() {
		delete(a.retainedHistory, id)
		delete(a.resumeContextMissing, id)
		if th := a.threads[id]; th != nil {
			th.Info = resumed
		}
		list := a.sessions.Peek()
		found := false
		for i := range list {
			if list[i].ID == id {
				list[i] = resumed
				found = true
			}
		}
		if !found {
			list = append([]protocol.SessionInfo{resumed}, list...)
		}
		a.sessionsSeq++
		a.sessions.Set(list)
		a.syncKeepAwake()
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		if _, ok := a.drafts[id]; !ok {
			a.drafts[id] = a.storedDraft(id)
		}
		if a.activeID.Peek() == id {
			a.composer.Set(a.drafts[id])
		}
		if th := a.threads[id]; th != nil {
			a.startStream(a.connGen, b, th)
		}
	}
	a.callErrorHandled(gen, "Could not continue conversation", scope, valid, func(ctx context.Context) error {
		info, err := b.ResumeSession(ctx, id)
		if err != nil {
			return err
		}
		resumed = info
		return nil
	}, retry, onSuccess, func(err error) bool {
		if !client.IsNativeContextMissing(err) {
			return false
		}
		a.resumeContextMissing[id] = true
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.showActionError(T("Native context missing. Transcript and draft preserved."), scope, nil)
		return true
	})
}

func (a *App) activeDismissVerb() string {
	if a.activeReadOnly() {
		return "Close history"
	}
	return "Stop agent"
}

// dismissActive closes the visible conversation: read-only history is
// only dismissed locally, a live agent asks before being stopped.
func (a *App) dismissActive() {
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	if a.activeReadOnly() {
		a.closeReadOnly(id)
		return
	}
	a.requestStopAgent(id)
}

func (a *App) deleteSession(id string) {
	b := a.backend
	if b == nil {
		return
	}
	if a.sessionReadOnly(id) {
		// Stopped history has no live runtime; closing it only dismisses
		// the local read-only view without a DELETE request.
		if a.stream.sid == id && a.stream.cancel != nil {
			a.stream.cancel()
			a.stream = streamCtl{}
		}
		a.forgetSession(id)
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		return
	}
	// Stop ends the runtime but preserves the conversation as read-only
	// history: keep the sidebar row, transcript, and unsent draft.
	if a.activeID.Peek() == id {
		a.drafts[id] = a.composer.Peek()
	}
	a.persistDraft(id, a.drafts[id])
	gen := a.connGen
	scope := "delete:" + id
	retry := func() {
		if !a.live(gen) {
			return
		}
		a.deleteSession(id)
	}
	onSuccess := func() {
		delete(a.retainedHistory, id)
		if a.stream.sid == id && a.stream.cancel != nil {
			a.stream.cancel()
			a.stream = streamCtl{}
		}
		list := append([]protocol.SessionInfo(nil), a.sessions.Peek()...)
		var stopped protocol.SessionInfo
		found := false
		for i := range list {
			if list[i].ID == id {
				list[i].Status = protocol.StatusStopped
				list[i].NeedsYouReason = ""
				stopped = list[i]
				found = true
				break
			}
		}
		if !found {
			if th := a.threads[id]; th != nil {
				stopped = th.Info
			}
			stopped.ID = id
			stopped.Status = protocol.StatusStopped
			stopped.NeedsYouReason = ""
			list = append(list, stopped)
		}
		if th := a.threads[id]; th != nil {
			th.Info = stopped
			th.Progress = ""
			th.Pending = nil
			th.finalizeStreaming()
		} else {
			a.threads[id] = NewSessionThread(stopped)
		}
		a.historyReplayReady[id] = true
		needs := a.needsYou.Peek()
		filtered := make([]protocol.NeedsYouItem, 0, len(needs))
		for _, item := range needs {
			if item.SessionID != id {
				filtered = append(filtered, item)
			}
		}
		a.needsYou.Set(filtered)
		a.sessionsSeq++
		a.sessions.Set(list)
		a.syncKeepAwake()
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		if a.backend != nil {
			a.refreshNeedsYou(gen, a.backend)
		}
	}
	a.callError(gen, "Could not delete session", scope, nil, func(ctx context.Context) error {
		return b.DeleteSession(ctx, id)
	}, retry, onSuccess, nil)
}

// noteSessionMeta records the fields the sidebar renders (title,
// branch, status) and reports whether they changed. Chat text deltas
// update items but leave this metadata untouched, so the sidebar is
// not rebuilt on every streaming token.
func (a *App) noteSessionMeta(info protocol.SessionInfo) bool {
	key := sessionTitle(info) + "|" + info.Branch + "|" + string(info.Status)
	if a.sidebarMeta == nil {
		a.sidebarMeta = map[string]string{}
	}
	if a.sidebarMeta[info.ID] == key {
		return false
	}
	a.sidebarMeta[info.ID] = key
	return true
}

func (a *App) sendPrompt() {
	if a.activeReadOnly() {
		return
	}
	text := strings.TrimSpace(a.composer.Peek())
	pending := append([]protocol.ImageAttachment(nil), a.pendingImages.Peek()...)
	id := a.activeID.Peek()
	th := a.threads[id]
	if (text == "" && len(pending) == 0) || id == "" || th == nil {
		return
	}
	running := th.Info.Status == protocol.StatusRunning
	if a.backend == nil {
		a.showActionError("Could not send message: not connected to a daemon", "prompt:"+id, func() {
			a.sendPromptToImages(id, text, running, pending)
		})
		return
	}
	a.composer.Set("")
	a.drafts[id] = ""
	a.persistDraft(id, "")
	a.pendingImages.Set(nil)
	a.sendPromptToImages(id, text, running, pending)
}

func (a *App) sendPromptTo(id, text string, running bool) {
	a.sendPromptToImages(id, text, running, nil)
}

func (a *App) sendPromptToImages(id, text string, running bool, images []protocol.ImageAttachment) {
	if id == "" || a.sessionReadOnly(id) {
		return
	}
	b := a.backend
	if b == nil {
		scope := "prompt:" + id
		a.showActionError("Could not send message: not connected to a daemon", scope, func() {
			a.sendPromptTo(id, text, running)
		})
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "prompt:" + id
	valid := func() bool {
		return a.sessionSeq == ss && a.activeID.Peek() == id && a.threads[id] != nil
	}
	retry := func() {
		if !a.live(gen) || !valid() {
			return
		}
		// Clear the composer only when it still holds the failed text; a
		// draft edited after failure is preserved across Retry.
		if a.composer.Peek() == text {
			a.composer.Set("")
			a.drafts[id] = ""
			a.persistDraft(id, "")
		}
		a.sendPromptToImages(id, text, running, images)
	}
	onFail := func(error) {
		if a.activeID.Peek() == id && a.composer.Peek() == "" {
			a.composer.Set(text)
			a.drafts[id] = text
			a.persistDraft(id, text)
		}
		if a.activeID.Peek() == id && len(a.pendingImages.Peek()) == 0 && len(images) > 0 {
			a.pendingImages.Set(images)
		}
	}
	a.callError(gen, "Could not send message", scope, valid, func(ctx context.Context) error {
		return deliverPrompt(ctx, b, id, text, running, images)
	}, retry, func() {
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, onFail)
}

func deliverPrompt(ctx context.Context, b Backend, id, text string, running bool, images []protocol.ImageAttachment) error {
	if len(images) == 0 {
		return b.SendPrompt(ctx, id, text, running)
	}
	stored := make([]protocol.ImageAttachment, 0, len(images))
	for _, im := range images {
		att, err := b.UploadImage(ctx, id, im.Name, im.MimeType, im.Data)
		if err != nil {
			return err
		}
		stored = append(stored, att)
	}
	return b.SendPromptImages(ctx, id, text, running, stored)
}

func (a *App) abortActive() {
	if a.backend == nil || a.activeID.Peek() == "" {
		return
	}
	a.abortSession(a.activeID.Peek())
}

func (a *App) abortSession(id string) {
	b := a.backend
	if b == nil || id == "" {
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "abort:" + id
	valid := func() bool {
		return a.sessionSeq == ss && a.activeID.Peek() == id && a.threads[id] != nil
	}
	retry := func() {
		if a.live(gen) && valid() {
			a.abortSession(id)
		}
	}
	a.callError(gen, "Could not interrupt turn", scope, valid, func(ctx context.Context) error {
		return b.Abort(ctx, id)
	}, retry, func() {
		if th := a.threads[id]; th != nil {
			// Abort ends the turn: never leave a phantom approval or a
			// stuck Needs-you badge if a settle event is delayed.
			th.Pending = nil
			th.turnSettled = ""
			th.Progress = ""
			th.finalizeStreaming()
			if th.Info.Status == protocol.StatusNeedsYou || th.Info.Status == protocol.StatusRunning {
				th.Info.Status = protocol.StatusIdle
			}
			th.Info.NeedsYouReason = ""
			a.syncThreadByID(id)
		}
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, nil)
}

func (a *App) sendKeys(keys string) {
	id := a.activeID.Peek()
	if a.backend == nil || id == "" || a.sessionReadOnly(id) {
		return
	}
	a.sendKeysTo(id, keys)
}

func (a *App) sendKeysTo(id, keys string) {
	b := a.backend
	if b == nil || id == "" {
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	scope := "keys:" + id
	valid := func() bool {
		return a.sessionSeq == ss && a.activeID.Peek() == id && a.threads[id] != nil
	}
	retry := func() {
		if a.live(gen) && valid() {
			a.sendKeysTo(id, keys)
		}
	}
	a.callError(gen, "Could not send keys", scope, valid, func(ctx context.Context) error {
		return b.SendKeys(ctx, id, keys)
	}, retry, nil, nil)
}

func (a *App) approvalSignal(id string) *ui.Signal[string] {
	if s, ok := a.approvalIn[id]; ok {
		return s
	}
	s := ui.NewSignal("")
	a.approvalIn[id] = s
	return s
}

func (a *App) resolveApproval(req *protocol.ApprovalRequest, dec protocol.ResolveApprovalRequest) {
	if a.backend == nil || req == nil {
		return
	}
	if id := a.activeID.Peek(); id != "" && a.sessionReadOnly(id) {
		return
	}
	gen := a.connGen
	ss := a.sessionSeq
	reqID := req.ID
	sid := req.SessionID
	b := a.backend
	scope := "approval:" + reqID
	valid := func() bool {
		if a.sessionSeq != ss {
			return false
		}
		return sid == "" || a.activeID.Peek() == sid
	}
	retry := func() {
		if a.live(gen) && valid() {
			a.resolveApproval(req, dec)
		}
	}
	a.callError(gen, "Could not resolve approval", scope, valid, func(ctx context.Context) error {
		return b.ResolveApproval(ctx, reqID, dec)
	}, retry, func() {
		target := sid
		if target == "" {
			target = a.activeID.Peek()
		}
		if th := a.threads[target]; th != nil {
			th.ApplyLocalApproval(req, dec)
			a.syncThreadByID(target)
		}
		delete(a.approvalIn, reqID)
		delete(a.approvalForms, reqID)
		delete(a.approvalReason, reqID)
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, nil)
}
