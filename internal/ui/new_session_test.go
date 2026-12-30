package ui

import (
	"errors"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// seedNewSessionApp boots an async app with workspace groups so the
// modal can be exercised through real MyGo clicks.
func seedNewSessionApp(t *testing.T, w, h float32) (*App, *mockBackend, *ui.Tester) {
	t.Helper()
	store := config.OpenPath(t.TempDir() + "/config.json")
	const host = "endpoint:http://127.0.0.1:7777"
	_ = store.AddWorkspace(config.WorkspaceConfig{Host: host, Path: "/repo", Name: "amate"})
	m := newMock()
	m.sessions = []protocol.SessionInfo{
		{ID: "s-1", Name: "Repo one", Agent: protocol.AgentPi, Cwd: "/repo",
			Status: protocol.StatusIdle, Branch: "main"},
	}
	m.dirs[""] = protocol.FSDirsResponse{Path: "/home", Parent: "",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "repo", Path: "/home/repo", IsGit: true}}}
	a := NewApp()
	a.SetAsync(true)
	a.SetConfigStore(store)
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, w, h)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() && len(a.sessions.Peek()) == 1 })
	return a, m, tt
}

func createCount(m *mockBackend) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.createReqs)
}

func createRequests(m *mockBackend) []protocol.CreateSessionRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]protocol.CreateSessionRequest(nil), m.createReqs...)
}

func openNewSessionAt(t *testing.T, tt *ui.Tester, phone bool) {
	t.Helper()
	if phone {
		openPhoneDrawer(t, tt)
	}
	click(t, tt, "New session")
}

func TestNewSessionAgySelectionNeverClosesDialog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  float32
		phone bool
	}{
		{"desktop", 1280, 800, false},
		{"phone", 390, 844, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, m, tt := seedNewSessionApp(t, tc.w, tc.h)
			openNewSessionAt(t, tt, tc.phone)
			waitUI(t, tt, func() bool {
				return a.newSessDlg.Peek() && textsHave(tt, "New session agent: agy")
			})
			click(t, tt, "New session agent: agy")
			tt.Frame()
			if !a.newSessDlg.Peek() {
				t.Fatal("selecting agy dismissed the New session dialog")
			}
			if a.newAgentSel.Peek() != 1 {
				t.Fatalf("agent selection = %d, want 1", a.newAgentSel.Peek())
			}
			click(t, tt, "Create session")
			waitUI(t, tt, func() bool {
				return createCount(m) == 1 && !a.newSessDlg.Peek() && a.activeID.Peek() == "s-2"
			})
			if req := createRequests(m)[0]; req.Agent != protocol.AgentAgy {
				t.Fatalf("create request agent = %q, want agy", req.Agent)
			}
		})
	}
}

func TestNewSessionManualApprovalsOnlyApplyToAgy(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 1280, 800)
	openNewSessionAt(t, tt, false)
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && textsHave(tt, "Pi approval prompts are handled in Terminal; manual approvals apply to agy sessions.")
	})
	if textsHave(tt, "Manual approvals") {
		t.Fatal("Pi new-session dialog exposed Amate manual approvals")
	}

	click(t, tt, "New session agent: agy")
	waitUI(t, tt, func() bool { return textsHave(tt, "Manual approvals") })
	click(t, tt, "Manual approvals")
	click(t, tt, "New session agent: pi")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Pi approval prompts are handled in Terminal; manual approvals apply to agy sessions.") && !textsHave(tt, "Manual approvals")
	})
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return createCount(m) == 1 && !a.newSessDlg.Peek() })
	if req := createRequests(m)[0]; req.Agent != protocol.AgentPi || req.ApprovalMode != "" {
		t.Fatalf("Pi create request carried Amate approval mode: %+v", req)
	}
}

// A failed agy creation keeps the modal open with its drafts intact,
// shows a persistent error through refreshes, blocks duplicate submits
// while busy, and succeeds on retry.
func TestNewSessionFailurePersistsAndRetryWorks(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 1280, 800)
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	m.mu.Lock()
	m.createErr = errors.New("agy start failed: ConPTY unavailable")
	m.createGate = gate
	m.createEntered = entered
	m.mu.Unlock()

	hover(t, tt, "Workspace: amate")
	click(t, tt, "New session in amate")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/repo" && textsHave(tt, "New session agent: agy")
	})
	click(t, tt, "New session agent: agy")
	click(t, tt, "Manual approvals")
	waitUI(t, tt, func() bool { return a.newAgentSel.Peek() == 1 && a.newManualAppr.Peek() })
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return a.newSessBusy.Peek() && createCount(m) == 1 })
	<-entered
	a.createSession() // busy guard: must not issue a second request
	tt.Frame()
	if n := createCount(m); n != 1 {
		t.Fatalf("duplicate submit while busy: %d requests", n)
	}
	close(gate)
	waitUI(t, tt, func() bool {
		return !a.newSessBusy.Peek() &&
			textsHave(tt, "Could not create session: agy start failed: ConPTY unavailable")
	})
	if !a.newSessDlg.Peek() {
		t.Fatal("failed creation dismissed the modal")
	}
	if a.cwdIn.Peek() != "/repo" || a.newAgentSel.Peek() != 1 || !a.newManualAppr.Peek() {
		t.Fatalf("drafts lost: cwd=%q agent=%d manual=%v",
			a.cwdIn.Peek(), a.newAgentSel.Peek(), a.newManualAppr.Peek())
	}
	// A session-list refresh must not clear the persistent modal error.
	a.refreshSessions(a.connGen, m)
	tt.Frame()
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() &&
			textsHave(tt, "Could not create session: agy start failed: ConPTY unavailable")
	})
	m.mu.Lock()
	m.createErr = nil
	m.createGate = nil
	m.createEntered = nil
	m.mu.Unlock()
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return createCount(m) == 2 && !a.newSessDlg.Peek() && a.activeID.Peek() == "s-2"
	})
	req := createRequests(m)[1]
	if req.Agent != protocol.AgentAgy || req.ApprovalMode != protocol.ApprovalManual ||
		req.Cwd != "/repo" {
		t.Fatalf("retry request = %+v", req)
	}
	if len(a.sessions.Peek()) != 2 {
		t.Fatalf("session count after retry = %d, want 2", len(a.sessions.Peek()))
	}
}

// Closing and reopening the modal while a request is in flight must
// invalidate its late success callback.
func TestNewSessionLateCallbackAfterReopenIgnored(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 1280, 800)
	// Reopen after dismissing a busy modal must leave the session list
	// and active selection untouched when the stale callback lands.
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	m.mu.Lock()
	m.createGate = gate
	m.createEntered = entered
	m.mu.Unlock()
	posted := make(chan struct{})
	a.newSessDone = posted
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	click(t, tt, "New session agent: agy")
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool { return a.newSessBusy.Peek() && createCount(m) == 1 })
	<-entered
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() && !a.newSessBusy.Peek() })
	click(t, tt, "New session")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() })
	close(gate)
	waitDone(t, "stale create post", posted)
	tt.Frame()
	m.mu.Lock()
	backendSessions := len(m.sessions)
	m.mu.Unlock()
	if backendSessions != 2 {
		t.Fatalf("backend sessions = %d, want 2 before apply", backendSessions)
	}
	if !a.newSessDlg.Peek() {
		t.Fatal("stale create callback dismissed the reopened dialog")
	}
	if len(a.sessions.Peek()) != 1 || a.activeID.Peek() != "" {
		t.Fatalf("stale callback mutated sessions: n=%d active=%q",
			len(a.sessions.Peek()), a.activeID.Peek())
	}
}

// On a phone the modal stays visible, shows the error, and retries.
func TestNewSessionFailurePersistsOnPhone(t *testing.T) {
	a, m, tt := seedNewSessionApp(t, 390, 844)
	m.mu.Lock()
	m.createErr = errors.New("agy start failed: spawn denied")
	m.mu.Unlock()
	openNewSessionAt(t, tt, true)
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && textsHave(tt, "New session agent: agy")
	})
	click(t, tt, "New session agent: agy")
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return a.newSessDlg.Peek() && !a.newSessBusy.Peek() &&
			textsHave(tt, "Could not create session: agy start failed: spawn denied")
	})
	m.mu.Lock()
	m.createErr = nil
	m.mu.Unlock()
	click(t, tt, "Create session")
	waitUI(t, tt, func() bool {
		return createCount(m) == 2 && !a.newSessDlg.Peek() && a.activeID.Peek() == "s-2"
	})
}
