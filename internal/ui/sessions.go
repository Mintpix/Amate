// Sessions, streaming, prompts, and approvals.
package ui

import (
	"context"
	"strings"
	"time"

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
		list, err = b.ListSessions(ctx)
	}, func() bool { return seq == a.sessionsSeq }, func() {
		if err != nil {
			if ctx.Err() == nil {
				a.sessionsErr.Set(err.Error())
			}
			return
		}
		a.sessionsErr.Set("")
		seen := make(map[string]bool, len(list))
		for i, info := range list {
			seen[info.ID] = true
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
			}
			if tv := a.views[info.ID]; tv != nil {
				a.syncThread(tv)
			}
		}
		a.sessions.Set(list)
		for id := range a.threads {
			if seen[id] {
				continue
			}
			a.forgetSession(id)
		}
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
	})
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

func (a *App) startPoll(gen int, b Backend) {
	if !a.async || a.workCtx == nil {
		return
	}
	ctx := a.workCtx
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				a.post(func() {
					if a.live(gen) {
						a.refreshSessions(gen, b)
						a.refreshNeedsYou(gen, b)
					}
				})
			}
		}
	}()
}

func (a *App) activeThread() *SessionThread {
	return a.threads[a.activeID.Get()]
}

func (a *App) selectSession(id string) {
	if id == "" {
		return
	}
	old := a.activeID.Peek()
	if old != id {
		if old != "" {
			a.drafts[old] = a.composer.Peek()
		}
		a.sessionSeq++
		a.clearActionError()
		a.activeID.Set(id)
		a.composer.Set(a.drafts[id])
	}
	a.drawerOpen.Set(false)
	a.sheetOpen.Set(false)
	a.approvalIn = map[string]*ui.Signal[string]{}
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
	if tv := a.views[id]; tv != nil {
		tv.Git.ConfirmDiscard.Set("")
	}
	// Keep the open inspector across session switches,
	// downgrading a stale PTY pane to Git, then reload the actually
	// open pane for the new session.
	a.prunePanes()
	if p := a.inspector.Peek(); p != paneNone {
		a.loadPane(p)
	} else if a.sheetOpen.Peek() && a.sheetPane.Peek() != paneNone {
		a.loadPane(a.sheetPane.Peek())
	}
	if a.backend != nil {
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
	a.replayAndStream(gen, b, th, ctx, seq)
}

func (a *App) replayAndStream(gen int, b Backend, th *SessionThread, sctx context.Context, sseq int) {
	sid := th.Info.ID
	done := a.stream.replayDone
	a.run(func() {
		res, err := b.Events(sctx, sid, th.LastSeq())
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != sid || a.stream.seq != sseq || sctx.Err() != nil {
				return
			}
			if err == nil {
				th.ApplyEvents(res.Events)
				a.clearActionErrorScope("stream:" + sid)
				a.syncThreadByID(sid)
			}
		})
		close(done)
		if sctx.Err() != nil || !a.async {
			return
		}
		go a.streamLoop(gen, b, th, sid, sctx, sseq)
	})
}

func (a *App) streamLoop(gen int, b Backend, th *SessionThread, sid string, ctx context.Context, sseq int) {
	backoff := 200 * time.Millisecond
	for {
		_, err := b.StreamEvents(ctx, sid, th.LastSeq(), func(ev protocol.Event) {
			a.post(func() {
				if a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq && ctx.Err() == nil {
					th.ApplyEvent(ev)
					a.clearActionErrorScope("stream:" + sid)
					a.syncThreadByID(sid)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if err != nil && ctx.Err() == nil && a.live(gen) && a.activeID.Peek() == sid && a.stream.seq == sseq {
				scope := "stream:" + sid
				if a.actionErr.Peek() != "" && a.actionScope != scope {
					return
				}
				sidCopy, genCopy, bCopy := sid, gen, b
				a.showActionError("Session stream disconnected: "+err.Error(), scope, func() {
					if !a.live(genCopy) || a.activeID.Peek() != sidCopy || a.threads[sidCopy] == nil {
						return
					}
					a.startStream(genCopy, bCopy, a.threads[sidCopy])
				})
			}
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
	delete(a.threads, id)
	delete(a.views, id)
	delete(a.drafts, id)
	delete(a.sidebarMeta, id)
	a.closeSessionTerminals(id)
	if a.activeID.Peek() != id {
		return
	}
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.composer.Set("")
	a.streamSeq++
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
	req := protocol.CreateSessionRequest{Agent: agent, Cwd: a.cwdIn.Peek()}
	if a.newManualAppr.Peek() {
		req.ApprovalMode = protocol.ApprovalManual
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
		a.newSessErr.Set("")
		a.newSessDlg.Set(false)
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
		if th := a.threads[info.ID]; th != nil {
			th.Info = info
		} else {
			a.threads[info.ID] = NewSessionThread(info)
		}
		a.noteSessionMeta(info)
		if store := a.cfg(); store != nil {
			cwd := firstNonEmpty(info.Cwd, req.Cwd)
			if cwd != "" {
				if err := store.SetLastCwd(hostKey, cwd); err != nil {
					a.persistErr.Set("Could not remember the last working directory")
				}
			}
		}
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
		a.selectSession(info.ID)
	})
}

func (a *App) deleteSession(id string) {
	b := a.backend
	if b == nil {
		return
	}
	gen := a.connGen
	scope := "delete:" + id
	retry := func() {
		if !a.live(gen) {
			return
		}
		a.deleteSession(id)
	}
	onSuccess := func() {
		a.forgetSession(id)
		list := a.sessions.Peek()
		out := make([]protocol.SessionInfo, 0, len(list))
		for _, si := range list {
			if si.ID != id {
				out = append(out, si)
			}
		}
		a.sessionsSeq++
		a.sessions.Set(out)
		a.threadsVer.Set(a.threadsVer.Peek() + 1)
		a.sessionsVer.Set(a.sessionsVer.Peek() + 1)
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
	text := strings.TrimSpace(a.composer.Peek())
	id := a.activeID.Peek()
	th := a.threads[id]
	if text == "" || id == "" || th == nil {
		return
	}
	running := th.Info.Status == protocol.StatusRunning
	if a.backend == nil {
		a.showActionError("Could not send message: not connected to a daemon", "prompt:"+id, func() {
			a.sendPromptTo(id, text, running)
		})
		return
	}
	a.composer.Set("")
	a.drafts[id] = ""
	a.sendPromptTo(id, text, running)
}

func (a *App) sendPromptTo(id, text string, running bool) {
	if id == "" {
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
		}
		a.sendPromptTo(id, text, running)
	}
	onFail := func(error) {
		if a.activeID.Peek() == id && a.composer.Peek() == "" {
			a.composer.Set(text)
			a.drafts[id] = text
		}
	}
	a.callError(gen, "Could not send message", scope, valid, func(ctx context.Context) error {
		return b.SendPrompt(ctx, id, text, running)
	}, retry, func() {
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, onFail)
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
	a.callError(gen, "Could not stop session", scope, valid, func(ctx context.Context) error {
		return b.Abort(ctx, id)
	}, retry, func() {
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, nil)
}

func (a *App) sendKeys(keys string) {
	if a.backend == nil || a.activeID.Peek() == "" {
		return
	}
	a.sendKeysTo(a.activeID.Peek(), keys)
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
		if a.backend != nil {
			a.refreshNeedsYou(a.connGen, a.backend)
		}
	}, nil)
}
