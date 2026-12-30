// Inspector pane loading, switching, and pruning.
package ui

import (
	"context"

	"amate/internal/protocol"
)

func (a *App) openPane(p inspectorPane) chan struct{} {
	done := make(chan struct{})
	if !a.paneValidFor(p) {
		close(done)
		return done
	}
	if a.inspector.Peek() == p && !a.sheetOpen.Peek() {
		a.inspector.Set(paneNone)
		close(done)
		return done
	}
	// On a narrow-wide viewport (720–959 DIP) opening the inspector
	// would crowd the workspace column; auto-collapse the sidebar so
	// chat and the inspector keep room. The user can reopen it — the
	// fold happens only on the paneNone→open transition, not when
	// switching between panes of an already-open inspector.
	if was := a.inspector.Peek(); was == paneNone {
		if w := a.winSize.Peek().Width; w >= narrowBelow && w < 960 && a.leftOpen.Peek() {
			a.leftOpen.Set(false)
		}
	}
	a.inspector.Set(p)
	a.sheetPane.Set(p)
	a.sheetOpen.Set(false)
	return a.loadPane(p)
}

func (a *App) toggleInspector() {
	layout := a.paneLayout.Peek()
	current := a.inspector.Peek()
	if current != paneNone && !a.layoutHasPane(layout, current) {
		a.inspector.Set(paneNone)
		return
	}
	for _, p := range []inspectorPane{paneGit, paneFiles, paneDiff, paneBrief, panePTY} {
		if a.layoutHasPane(layout, p) || !a.paneValidFor(p) {
			continue
		}
		a.openPane(p)
		return
	}
}

func (a *App) openSheet(p inspectorPane) chan struct{} {
	done := make(chan struct{})
	if !a.paneValidFor(p) {
		close(done)
		return done
	}
	a.sheetPane.Set(p)
	a.sheetOpen.Set(true)
	a.drawerOpen.Set(false)
	return a.loadPane(p)
}

// paneValidFor reports whether pane p can show for the active session:
// an active session is required, and PTY needs an agy session.
func (a *App) paneValidFor(p inspectorPane) bool {
	id := a.activeID.Peek()
	if p == paneNone || id == "" {
		return false
	}
	if p == panePTY {
		th := a.threads[id]
		return th != nil && th.Info.Agent == protocol.AgentAgy &&
			!a.sessionReadOnly(id)
	}
	return true
}

// prunePanes fixes a pane selection the new active session cannot
// show: a stale PTY selection (agy→pi) downgrades to Git, and with
// no session the panes close.
func (a *App) prunePanes() {
	if a.activeID.Peek() == "" {
		a.inspector.Set(paneNone)
		a.sheetPane.Set(paneNone)
		a.sheetOpen.Set(false)
		return
	}
	if a.inspector.Peek() == panePTY && !a.paneValidFor(panePTY) {
		a.inspector.Set(paneGit)
	}
	if a.sheetPane.Peek() == panePTY && !a.paneValidFor(panePTY) {
		a.sheetPane.Set(paneGit)
	}
}

// loadPane dispatches a pane load and returns a channel closed once
// the load's completion callback has been queued (synchronous mode
// closes it before returning). Tests use it as a deterministic barrier
// for stale-load rejection; production callers ignore it.
func (a *App) loadPane(p inspectorPane) chan struct{} {
	done := make(chan struct{})
	b := a.backend
	id := a.activeID.Peek()
	th := a.threads[id]
	if b == nil || id == "" || th == nil {
		close(done)
		return done
	}
	gen := a.connGen
	briefID := th.Info.BriefID
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	tv := a.threadView(id)
	if p == paneGit {
		a.gitSeq++
		tv.Git.Busy.Set(true)
		tv.Git.Err.Set("")
		tv.Git.PatchFailed.Set(false)
		tv.Git.ConfirmDiscard.Set("")
		tv.Git.Patch.Set(nil)
		a.gitDiffSeq++
		a.loadGitPane(gen, id, tv, a.gitSeq, ctx, done)
		a.loadRunConfigs(tv)
		return done
	}
	if p == paneFiles {
		a.filesSeq++
		tv.Files.Busy.Set(true)
		tv.Files.Err.Set("")
		a.loadFilesPane(gen, id, tv, a.filesSeq, ctx, done)
		return done
	}
	isPTY := p == panePTY
	var pseq int
	var snapBase int64
	if isPTY {
		a.ptySeq++
		pseq = a.ptySeq
		// A snapshot event may land while the REST call is in flight;
		// only deliver when the thread's snapshot is still the one this
		// request was issued against.
		snapBase = th.SnapshotSeq
	} else {
		a.inspSeq++
		pseq = a.inspSeq
	}
	var (
		diff   *protocol.WorkspaceDiff
		brief  *protocol.Brief
		briefs []protocol.Brief
		snap   string
		perr   error
	)
	a.guardedDone(gen, done, func() {
		switch p {
		case paneDiff:
			d, err := b.Diff(ctx, id)
			diff, perr = &d, err
		case paneBrief:
			briefs, perr = b.ListBriefs(ctx)
			if perr == nil && briefID != "" {
				var br protocol.Brief
				br, perr = b.GetBrief(ctx, briefID)
				if perr == nil {
					brief = &br
				}
			}
		case panePTY:
			snap, perr = b.Snapshot(ctx, id)
		}
	}, func() bool {
		if a.activeID.Peek() != id {
			return false
		}
		if isPTY {
			return a.ptySeq == pseq && th.SnapshotSeq == snapBase
		}
		return a.inspSeq == pseq
	}, func() {
		if isPTY {
			tv.SnapErr.Set("")
			if perr != nil && ctx.Err() == nil {
				tv.SnapErr.Set(perr.Error())
				return
			}
			tv.SnapshotSeq = th.SnapshotSeq
			tv.Snapshot.Set(snap)
			return
		}
		tv.PaneErr.Set("")
		if perr != nil && ctx.Err() == nil {
			tv.PaneErr.Set(perr.Error())
			return
		}
		switch p {
		case paneDiff:
			tv.Diff.Set(diff)
		case paneBrief:
			tv.BriefUI.List.Set(briefs)
			if brief != nil {
				tv.Brief.Set(brief)
			}
		}
	})
	return done
}
