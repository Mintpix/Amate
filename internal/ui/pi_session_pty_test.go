package ui

import (
	"testing"

	"amate/internal/protocol"
)

func TestPiChatAndTerminalShareSessionPTY(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Terminal")
	tt.Frame()
	ws := a.terminalWorkspace("s-1")
	pi := ws.active()
	requirePiSessionPTY(t, pi)

	a.composer.Set("keep this draft")
	_, _ = pi.Emu.Write([]byte("live Pi output\r\n"))
	pi.Rev.Set(pi.Rev.Peek() + 1)
	a.HandOffToChat("s-1")
	waitUI(t, tt, func() bool { return ws.Mode.Peek() == 0 })
	if ws.Mode.Peek() != 0 || a.composer.Peek() != "keep this draft" {
		t.Fatalf("chat return mode=%d draft=%q", ws.Mode.Peek(), a.composer.Peek())
	}
	if len(ws.Tabs.Peek()) != 1 || ws.Tabs.Peek()[0] != pi {
		t.Fatalf("Pi PTY changed on return to Chat: %+v", ws.Tabs.Peek())
	}

	a.HandOffToTerminal("s-1")
	waitUI(t, tt, func() bool { return ws.Mode.Peek() == 1 })
	if ws.Mode.Peek() != 1 || ws.active() != pi {
		t.Fatalf("terminal return mode=%d active=%+v", ws.Mode.Peek(), ws.active())
	}
	if len(m.createTerms) != 0 || len(m.deletedTerms) != 0 {
		t.Fatalf("Pi mode switches changed standalone terminals: created=%+v deleted=%v", m.createTerms, m.deletedTerms)
	}

	click(t, tt, "+ Shell")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 2 || ws.Active.Peek() != termKeyTerminal("t-1") {
		t.Fatalf("Pi and shell tabs=%+v active=%q", ws.Tabs.Peek(), ws.Active.Peek())
	}
	m.mu.Lock()
	if len(m.createTerms) != 1 || m.createTerms[0].Kind != protocol.TerminalKindShell {
		t.Fatalf("+ Shell requests = %+v", m.createTerms)
	}
	m.mu.Unlock()
	click(t, tt, "Close Shell")
	tt.Frame()
	if len(ws.Tabs.Peek()) != 1 || ws.Tabs.Peek()[0] != pi || ws.Active.Peek() != termKeySession("s-1") {
		t.Fatalf("Pi PTY after closing Shell=%+v active=%q", ws.Tabs.Peek(), ws.Active.Peek())
	}
}

func requirePiSessionPTY(t *testing.T, ts *TerminalViewState) {
	t.Helper()
	if ts == nil || !ts.SessionPTY || ts.Kind != string(protocol.TerminalKindPi) || ts.TerminalID != "" {
		t.Fatalf("Pi terminal is not the live session PTY: %+v", ts)
	}
}
