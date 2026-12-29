package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLogicAuditTerminalFindDispatchAndEsc(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Docs one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	a.SetTerminalMode("s-2", 1)
	waitUI(t, tt, func() bool {
		ws := a.terminalWorkspace("s-2")
		return ws.active() != nil && textsHave(tt, "agy PTY")
	})
	ws := a.terminalWorkspace("s-2")
	ts := ws.active()
	tv := a.threadView("s-2")

	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	waitUI(t, tt, func() bool { return ts.FindOpen.Peek() && !tv.FindOpen.Peek() })

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return !ts.FindOpen.Peek() && ts.FindQuery.Peek() == "" && ts.FindStatus.Peek() == ""
	})

	click(t, tt, "Find in conversation")
	waitUI(t, tt, func() bool { return ts.FindOpen.Peek() && !tv.FindOpen.Peek() })

	a.SetTerminalMode("s-2", 0)
	waitUI(t, tt, func() bool { return !ts.FindOpen.Peek() && !tv.FindOpen.Peek() })

	click(t, tt, "Find in conversation")
	waitUI(t, tt, func() bool { return tv.FindOpen.Peek() })
	a.SetTerminalMode("s-2", 1)
	waitUI(t, tt, func() bool { return !tv.FindOpen.Peek() && !ts.FindOpen.Peek() })
}

func TestLogicAuditTerminalFindClearedOnSessionSwitch(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Docs one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	a.SetTerminalMode("s-2", 1)
	waitUI(t, tt, func() bool { return a.terminalWorkspace("s-2").active() != nil })
	ts := a.terminalWorkspace("s-2").active()
	ts.FindQuery.Set("error")
	ts.FindStatus.Set("1 of 1")
	a.openActiveFind()
	waitUI(t, tt, func() bool { return ts.FindOpen.Peek() })

	click(t, tt, "Session: Repo two")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-3" })
	if ts.FindOpen.Peek() || ts.FindQuery.Peek() != "" || ts.FindStatus.Peek() != "" {
		t.Fatalf("terminal find leaked across session switch: open=%v query=%q status=%q",
			ts.FindOpen.Peek(), ts.FindQuery.Peek(), ts.FindStatus.Peek())
	}
}

func TestLogicAuditSettingsBlocksConversationFind(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	a.openSettings(0)
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	tv := a.threadView("s-1")

	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	a.openActiveFind()
	tt.Frame()
	if tv.FindOpen.Peek() {
		t.Fatal("conversation find opened behind Settings")
	}
	a.openSettings(0)
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
	click(t, tt, "Find in conversation")
	waitUI(t, tt, func() bool { return tv.FindOpen.Peek() })
}

func TestLogicAuditPhoneFindRespectsTerminalMode(t *testing.T) {
	a, _, _, tt := seedWorkspaceAppAt(t, 390, 600)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: Docs one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	a.SetTerminalMode("s-2", 1)
	waitUI(t, tt, func() bool { return a.terminalWorkspace("s-2").active() != nil })
	ts := a.terminalWorkspace("s-2").active()
	tv := a.threadView("s-2")

	click(t, tt, "Find in conversation")
	waitUI(t, tt, func() bool { return ts.FindOpen.Peek() && !tv.FindOpen.Peek() })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool { return !ts.FindOpen.Peek() })
}

func TestLogicAuditPhoneModalsDismissDrawer(t *testing.T) {
	a, _, _, tt := seedWorkspaceAppAt(t, 390, 600)
	closeModal := func() {
		t.Helper()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		for range 4 {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}

	openPhoneDrawer(t, tt)
	click(t, tt, "New Workspace")
	waitUI(t, tt, func() bool { return a.wsDialogOpen.Peek() && !a.drawerOpen.Peek() })
	closeModal()
	waitUI(t, tt, func() bool { return !a.wsDialogOpen.Peek() })

	openPhoneDrawer(t, tt)
	click(t, tt, "Rename workspace amate")
	waitUI(t, tt, func() bool { return a.wsRenameOpen.Peek() && !a.drawerOpen.Peek() })
	closeModal()
	waitUI(t, tt, func() bool { return !a.wsRenameOpen.Peek() })

	openPhoneDrawer(t, tt)
	click(t, tt, "Open workspace amate in external app")
	waitUI(t, tt, func() bool { return a.wsOpenInOpen.Peek() && !a.drawerOpen.Peek() })
	closeModal()
	waitUI(t, tt, func() bool { return !a.wsOpenInOpen.Peek() })

	openPhoneDrawer(t, tt)
	click(t, tt, "Connect to daemon")
	waitUI(t, tt, func() bool { return a.connectDlg.Peek() && !a.drawerOpen.Peek() })
	closeModal()
	waitUI(t, tt, func() bool { return !a.connectDlg.Peek() })

	openPhoneDrawer(t, tt)
	click(t, tt, "Stop agent: Repo one")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() && !a.drawerOpen.Peek() })
	closeModal()
	waitUI(t, tt, func() bool { return !a.stopConfirm.Peek() })
}
