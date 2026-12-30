package ui

import (
	"context"
	"errors"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Handoff directions for the non-destructive terminal/chat handoff.
const (
	HandoffToChat     = "terminal-to-chat"
	HandoffToTerminal = "chat-to-terminal"
)

type handoffSnapshot struct {
	sessionID     string
	mode          int
	activeKey     string
	activeID      string
	composer      string
	pendingImages []protocol.ImageAttachment
}

type handoffStatus struct {
	Active    bool
	Direction string
	Phase     string // "negotiating" or "failed"
	Err       string
}

type handoffRequest struct {
	Direction   string
	SessionID   string
	Cwd         string
	Agent       protocol.AgentKind
	Screen      string
	HasTerminal bool
	Shell       string
	Backend     Backend
}

type handoffPlan struct {
	Draft       string
	Terminal    *protocol.TerminalInfo
	Reuse       bool
	SeedSession bool
}

func defaultHandoffPrepare(ctx context.Context, req handoffRequest) (handoffPlan, error) {
	if req.Direction == HandoffToChat && req.Agent == protocol.AgentPi {
		return handoffPlan{Reuse: true}, nil
	}
	if req.Direction == HandoffToChat {
		screen := strings.TrimSpace(req.Screen)
		if screen == "" {
			return handoffPlan{}, errors.New("terminal has no output to hand off")
		}
		lines := strings.Split(screen, "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		var b strings.Builder
		b.WriteString("Continue from the terminal session below.\n")
		if req.Cwd != "" {
			b.WriteString("Working directory: ")
			b.WriteString(req.Cwd)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
		b.WriteString(strings.Join(lines, "\n"))
		return handoffPlan{Draft: b.String()}, nil
	}
	if req.Agent == protocol.AgentAgy || req.Agent == protocol.AgentPi {
		return handoffPlan{SeedSession: true}, nil
	}
	if req.HasTerminal {
		return handoffPlan{Reuse: true}, nil
	}
	if req.Backend == nil {
		return handoffPlan{}, errors.New("no connection to open a terminal")
	}
	kind := protocol.TerminalKindShell
	termReq := protocol.CreateTerminalRequest{
		SessionID: req.SessionID, Kind: kind, Cwd: req.Cwd, Cols: 120, Rows: 40,
	}
	if kind == protocol.TerminalKindShell {
		termReq.Shell = req.Shell
	}
	info, err := req.Backend.CreateTerminal(ctx, termReq)
	if err != nil {
		return handoffPlan{}, err
	}
	return handoffPlan{Terminal: &info}, nil
}

func (a *App) snapshotHandoff(sid string) *handoffSnapshot {
	ws := a.terminalWorkspace(sid)
	snap := &handoffSnapshot{
		sessionID:     sid,
		mode:          ws.Mode.Peek(),
		activeKey:     ws.Active.Peek(),
		activeID:      a.activeID.Peek(),
		composer:      a.composer.Peek(),
		pendingImages: append([]protocol.ImageAttachment(nil), a.pendingImages.Peek()...),
	}
	return snap
}

func (a *App) restoreHandoffSnapshot(snap *handoffSnapshot) {
	if snap == nil {
		return
	}
	ws := a.terminalWorkspace(snap.sessionID)
	ws.Mode.Set(snap.mode)
	ws.Active.Set(snap.activeKey)
	a.activeID.Set(snap.activeID)
	a.composer.Set(snap.composer)
	a.pendingImages.Set(append([]protocol.ImageAttachment(nil), snap.pendingImages...))
}

// HandoffPhase reports the current handoff phase ("", "negotiating", or
// "failed") and the direction it belongs to.
func (a *App) HandoffPhase() (phase, direction string) {
	if a.handoff == nil {
		return "", ""
	}
	st := a.handoff.Peek()
	return st.Phase, st.Direction
}

// HandOffToChat prepares an unsent chat draft from the active terminal
// output without closing the terminal or sending the draft.
func (a *App) HandOffToChat(sid string) {
	if sid == "" || a.sessionReadOnly(sid) {
		return
	}
	a.beginHandoff(sid, HandoffToChat)
}

// HandOffToTerminal opens or focuses a workspace terminal for the active
// session and switches to terminal mode.
func (a *App) HandOffToTerminal(sid string) {
	if sid == "" || a.sessionReadOnly(sid) {
		return
	}
	a.beginHandoff(sid, HandoffToTerminal)
}

func (a *App) beginHandoff(sid, direction string) {
	th := a.threads[sid]
	if th == nil {
		return
	}
	if a.handoff == nil {
		a.handoff = ui.NewSignal(handoffStatus{})
	}
	if a.handoffCancel != nil {
		a.handoffCancel()
	}
	snap := a.snapshotHandoff(sid)
	a.handoffSnap = snap
	a.handoffSeq++
	token := a.handoffSeq
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	a.handoffCancel = cancel
	a.handoff.Set(handoffStatus{Active: true, Direction: direction, Phase: "negotiating"})

	ws := a.terminalWorkspace(sid)
	req := handoffRequest{
		Direction: direction, SessionID: sid, Cwd: th.Info.Cwd,
		Agent: th.Info.Agent, Shell: a.terminalShell(),
		HasTerminal: len(ws.Tabs.Peek()) > 0, Backend: a.backend,
	}
	if direction == HandoffToChat {
		if ts := ws.active(); ts != nil {
			req.Screen = terminalScreenText(ts)
		}
	}
	prepare := a.handoffPrepare
	if prepare == nil {
		prepare = defaultHandoffPrepare
	}
	gen := a.connGen
	b := a.backend
	a.run(func() {
		plan, err := prepare(ctx, req)
		if ctx.Err() != nil {
			if plan.Terminal != nil && b != nil {
				_ = b.DeleteTerminal(context.Background(), plan.Terminal.ID)
			}
			return
		}
		a.post(func() { a.finishHandoff(token, gen, snap, plan, err, b) })
	})
}

func (a *App) finishHandoff(token, gen int, snap *handoffSnapshot, plan handoffPlan, err error, b Backend) {
	if token != a.handoffSeq || a.handoff == nil {
		a.cleanupHandoffTerminal(plan.Terminal, b)
		return
	}
	if !a.live(gen) {
		a.handoffCancel = nil
		a.handoffSnap = nil
		a.cleanupHandoffTerminal(plan.Terminal, b)
		a.handoff.Set(handoffStatus{})
		return
	}
	dir := a.handoff.Peek().Direction
	a.handoffCancel = nil
	if err != nil {
		// Nothing was mutated during negotiation; restore anyway so a
		// concurrent edit made while negotiating does not leak state.
		a.restoreHandoffSnapshot(snap)
		a.handoffSnap = nil
		a.handoff.Set(handoffStatus{Active: false, Direction: dir, Phase: "failed", Err: err.Error()})
		return
	}
	ws := a.terminalWorkspace(snap.sessionID)
	switch dir {
	case HandoffToChat:
		if plan.Reuse {
			a.composer.Set(snap.composer)
			a.pendingImages.Set(append([]protocol.ImageAttachment(nil), snap.pendingImages...))
		} else {
			draft := plan.Draft
			if existing := strings.TrimSpace(snap.composer); existing != "" {
				draft = existing + "\n\n" + draft
			}
			a.composer.Set(draft)
		}
		ws.Mode.Set(0)
		a.closeWorkspaceTerminalFind(snap.sessionID)
	case HandoffToTerminal:
		if plan.SeedSession && ws.find(termKeySession(snap.sessionID)) == nil {
			cwd := ""
			var agent protocol.AgentKind
			if th := a.threads[snap.sessionID]; th != nil {
				cwd = th.Info.Cwd
				agent = th.Info.Agent
			}
			a.seedSessionPTY(ws, snap.sessionID, cwd, agent)
		}
		if plan.Terminal != nil {
			a.addTerminalTab(ws, snap.sessionID, *plan.Terminal)
		}
		ws.Mode.Set(1)
		a.closeChatFind(snap.sessionID)
	}
	a.handoffSnap = nil
	a.handoff.Set(handoffStatus{})
}

func (a *App) cleanupHandoffTerminal(info *protocol.TerminalInfo, b Backend) {
	if info == nil || b == nil || info.ID == "" {
		return
	}
	id := info.ID
	a.run(func() { _ = b.DeleteTerminal(context.Background(), id) })
}

// CancelHandoff aborts a negotiated handoff and restores the prior mode,
// active session, composer draft, and pending images.
func (a *App) CancelHandoff() {
	if a.handoff == nil {
		return
	}
	st := a.handoff.Peek()
	if st.Phase != "negotiating" {
		return
	}
	a.handoffSeq++
	if a.handoffCancel != nil {
		a.handoffCancel()
		a.handoffCancel = nil
	}
	a.restoreHandoffSnapshot(a.handoffSnap)
	a.handoffSnap = nil
	a.handoff.Set(handoffStatus{})
}

// DismissHandoffError clears a failed handoff status after rollback.
func (a *App) DismissHandoffError() {
	if a.handoff == nil {
		return
	}
	if a.handoff.Peek().Phase == "failed" {
		a.handoff.Set(handoffStatus{})
	}
}

func (a *App) cancelHandoffOnReset() {
	if a.handoff == nil {
		return
	}
	st := a.handoff.Peek()
	if st.Phase == "negotiating" {
		a.handoffSeq++
		if a.handoffCancel != nil {
			a.handoffCancel()
			a.handoffCancel = nil
		}
		a.restoreHandoffSnapshot(a.handoffSnap)
	}
	a.handoffSnap = nil
	a.handoff.Set(handoffStatus{})
}

func (a *App) handoffBar() {
	if a.handoff == nil {
		return
	}
	ui.DynamicOn(a.handoff.Get, func(st handoffStatus) {
		switch st.Phase {
		case "negotiating", "failed":
			a.handoffStatusContent(st)
		default:
			ui.Row().Style(s.MaxWidth(752), s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Justify(s.End)).Children(func() {
				ui.ButtonBase().Label(T("Hand off to terminal")).Style(s.Of(ghostPillStyle,
					s.MinHeight(32), s.Padding(4, 10), s.Radius(8), s.Gap(5),
					s.TextColor(s.Palette.TextMuted),
					s.Hover(s.Background(hoverColor), s.TextColor(s.Palette.Text)),
				)).OnClick(func() {
					id := a.activeID.Peek()
					a.HandOffToTerminal(id)
				}).Children(func() {
					ui.Icon(iconTerminal).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
					ui.Text(T("Hand off to terminal")).Style(s.SingleLine(true))
				})
			})
		}
	})
}

func (a *App) handoffStatusBar() {
	if a.handoff == nil {
		return
	}
	ui.DynamicOn(a.handoff.Get, func(st handoffStatus) {
		if st.Phase == "negotiating" || st.Phase == "failed" {
			a.handoffStatusContent(st)
		}
	})
}

func (a *App) handoffStatusContent(st handoffStatus) {
	switch st.Phase {
	case "negotiating":
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true),
			s.Padding(4, 8), s.Background(accentSoftColor),
			s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconTerminal).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Accent))
			ui.Text(T("Handing off between chat and terminal…")).Style(smallMuted, s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Cancel handoff").Style(borderedPillStyle()).OnClick(a.CancelHandoff)
		})
	case "failed":
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true),
			s.Padding(4, 8), s.Background(dangerSoftColor),
			s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(T("Handoff failed")+": "+st.Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Dismiss").Style(borderedPillStyle()).OnClick(a.DismissHandoffError)
		})
	}
}
