package ui

import (
	"errors"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestNeedsYouAggregationKeyCollisionSwitchAndRefreshError(t *testing.T) {
	a, m := seedApp(t)
	m.mu.Lock()
	m.needsYou = []protocol.NeedsYouItem{
		{SessionID: "s-2", SessionName: "agy @ work", Agent: protocol.AgentAgy,
			Status: protocol.StatusNeedsYou, Reason: "first approval"},
		{SessionID: "s-2", SessionName: "agy @ work", Agent: protocol.AgentAgy,
			Status: protocol.StatusNeedsYou, Reason: "second approval"},
	}
	m.mu.Unlock()
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	a.refreshNeedsYou(a.connGen, a.backend)
	tt.Frame()
	if !textsHave(tt, "first approval") || !textsHave(tt, "second approval") {
		t.Fatalf("same-session needs-you items collided, texts %q", tt.Texts())
	}
	// Selecting a needs-you item switches the workspace back to Chat.
	a.SetTerminalMode("s-2", 1)
	tt.Frame()
	if a.terminalWorkspace("s-2").Mode.Peek() != 1 {
		t.Fatalf("terminal mode not set")
	}
	click(t, tt, "second approval")
	tt.Frame()
	if a.activeID.Peek() != "s-2" || a.terminalWorkspace("s-2").Mode.Peek() != 0 {
		t.Fatalf("needs-you click did not open Chat: active=%q mode=%d",
			a.activeID.Peek(), a.terminalWorkspace("s-2").Mode.Peek())
	}
	// Refresh failures stay visible with a working Retry.
	m.mu.Lock()
	m.needsErr = errors.New("needs down")
	m.mu.Unlock()
	a.refreshNeedsYou(a.connGen, a.backend)
	tt.Frame()
	if !textsHave(tt, "Could not refresh Needs you: needs down") {
		t.Fatalf("needs-you error missing, texts %q", tt.Texts())
	}
	m.mu.Lock()
	m.needsErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		tt.Frame()
		return a.needsErr.Peek() == "" && !textsHave(tt, "Could not refresh Needs you")
	})
	// Local approval completion refreshes Needs you immediately.
	m.mu.Lock()
	before := m.needsCalls
	m.mu.Unlock()
	req := &protocol.ApprovalRequest{ID: "ap-refresh", SessionID: "s-2"}
	a.resolveApproval(req, protocol.ResolveApprovalRequest{Allow: true})
	tt.Frame()
	m.mu.Lock()
	after := m.needsCalls
	m.mu.Unlock()
	if after <= before {
		t.Fatalf("approval resolve did not refresh Needs you: calls %d -> %d", before, after)
	}
}

func TestPhoneNeedsYouBadgeOpensDrawer(t *testing.T) {
	a, m := seedApp(t)
	m.needsYou = []protocol.NeedsYouItem{{SessionID: "s-2", SessionName: "agy @ work",
		Agent: protocol.AgentAgy, Status: protocol.StatusNeedsYou, Reason: "tool approval"}}
	a.needsYou.Set(m.needsYou)
	tt := newTester(t, a.View, 390, 844)
	tt.Frame()
	click(t, tt, "Needs you")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		return a.drawerOpen.Peek()
	})
}

func TestConnectDialogStaysOpenOnInvalidURL(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	click(t, tt, "Connect to daemon")
	tt.Frame()
	if !a.connectDlg.Peek() {
		t.Fatalf("connect dialog did not open")
	}
	a.daemonURLIn.Set("")
	click(t, tt, "Connect")
	tt.Frame()
	if !a.connectDlg.Peek() {
		t.Fatalf("dialog closed despite empty URL validation error")
	}
	if a.connErr.Peek() == "" {
		t.Fatalf("missing URL validation error")
	}
	a.daemonURLIn.Set("ftp://bad-host")
	click(t, tt, "Connect")
	tt.Frame()
	if !a.connectDlg.Peek() || a.connErr.Peek() == "" {
		t.Fatalf("dialog closed on invalid scheme: open=%v err=%q", a.connectDlg.Peek(), a.connErr.Peek())
	}
	click(t, tt, "Cancel")
	tt.Frame()
	if a.connectDlg.Peek() {
		t.Fatalf("cancel did not close dialog")
	}
}

func TestNarrowSettingsNavAndCenteredCards(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 390, 844)
	tt.Frame()
	click(t, tt, "☰")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		return a.drawerOpen.Peek()
	})
	for range 3 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	click(t, tt, "Settings")
	tt.Frame()
	for _, label := range []string{"Connections", "Appearance", "Agents", "Sidebar", "About"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("390 DIP settings tab %q missing, texts %q", label, tt.Texts())
		}
	}
	a.settingsOpen.Set(false)
	a.connState.Set("setup")
	tt.Frame()
	if _, ok := tt.Find("Connect to amated"); !ok {
		t.Fatalf("setup card missing at 390x844, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Connect & Save"); !ok {
		t.Fatalf("setup card actions clipped, texts %q", tt.Texts())
	}
}
