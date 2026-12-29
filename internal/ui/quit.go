package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// QuitRiskText reports what would be lost by quitting now: running or
// blocked sessions and unsent message drafts. Empty means safe to quit.
func (a *App) QuitRiskText() string {
	running := 0
	waiting := 0
	for _, s := range a.sessions.Peek() {
		switch s.Status {
		case protocol.StatusRunning:
			running++
		case protocol.StatusNeedsYou:
			waiting++
		}
	}
	for _, d := range a.drafts {
		if strings.TrimSpace(d) != "" {
			return T("You have an unsent message draft.")
		}
	}
	for _, tv := range a.views {
		if tv == nil || tv.Files == nil || tv.Files.Editor == nil || !tv.Files.Editing.Peek() {
			continue
		}
		if tv.Files.Editor.Buffer.String() != tv.Files.BaseContent {
			return T("You have unsaved file changes.")
		}
	}
	if waiting > 0 {
		return Tf("%d session(s) are waiting for your approval.", waiting)
	}
	if running > 0 {
		return Tf("%d session(s) are still running.", running)
	}
	return ""
}

// OpenQuitConfirm asks the user to confirm quitting despite active work.
func (a *App) OpenQuitConfirm(reason string) {
	a.dismissTransientOverlays()
	a.quitReason.Set(reason)
	a.quitPrompt.Set(true)
}

// SetOnQuit wires the callback that actually quits after confirmation.
func (a *App) SetOnQuit(fn func()) {
	a.onQuit = fn
}

func (a *App) quitDialog() {
	ui.Dialog(a.quitPrompt, func(panel ui.Element) {
		panel.Label(T("Quit Amate?")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(420),
				s.Shadow(shadowFloating))
		}))
		dialogHeader("Quit Amate?", "Close quit dialog", func() {
			a.quitPrompt.Set(false)
		})
		ui.Text(a.quitReason).Style(s.FontSize(13), s.Wrap(true))
		ui.Text(T("Quitting ends active client work on this device. The daemon keeps running as its own process.")).
			Style(smallMuted)
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Wrap(true),
			s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").Style(s.Of(ghostStyle, s.MinHeight(32))).
				OnClick(func() { a.quitPrompt.Set(false) })
			primaryButton("Quit anyway").Style(s.MinHeight(32)).OnClick(func() {
				a.quitPrompt.Set(false)
				if a.onQuit != nil {
					a.onQuit()
				}
			})
		})
	})
}

// stopAgentDialog confirms before ending a live agent runtime. The
// conversation stays in the list as read-only history.
func (a *App) stopAgentDialog() {
	ui.Dialog(a.stopConfirm, func(panel ui.Element) {
		panel.Label(T("Stop agent?")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(420),
				s.Shadow(shadowFloating))
		}))
		dialogHeader("Stop agent?", "Close stop dialog", func() {
			a.stopConfirm.Set(false)
		})
		ui.Text(func() string {
			return Tf("Stop the agent for \"%s\"? The conversation stays in your list as read-only history.",
				a.stopConfirmName.Get())
		}).Style(s.FontSize(13), s.Wrap(true))
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Wrap(true),
			s.Padding(4, 0, 0, 0)).Children(func() {
			ghostButton("Cancel").Style(s.Of(ghostStyle, s.MinHeight(32))).
				OnClick(func() { a.stopConfirm.Set(false) })
			primaryButton("Stop agent").Style(s.MinHeight(32)).OnClick(func() {
				a.stopConfirm.Set(false)
				id := a.stopConfirmID.Peek()
				a.stopConfirmID.Set("")
				if id != "" {
					a.deleteSession(id)
				}
			})
		})
	})
}
