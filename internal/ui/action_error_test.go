package ui

import (
	"errors"
	"strings"
	"testing"

	"amate/internal/protocol"
)

func TestSendPromptFailurePersistsAndRetry(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	m.mu.Lock()
	m.promptErr = errors.New("connection reset")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "hello")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" &&
			textsHave(tt, "Could not send message: connection reset") &&
			textsHave(tt, "Retry")
	})
	// The failed draft is restored so the user can keep editing or retry.
	if a.composer.Peek() != "hello" {
		t.Fatalf("composer after failure = %q, want hello", a.composer.Peek())
	}
	// Dismiss hides the persistent notice without losing the draft.
	click(t, tt, "Dismiss error")
	waitUI(t, tt, func() bool { return a.actionErr.Peek() == "" })
	if textsHave(tt, "Could not send message: connection reset") {
		t.Fatal("dismissed error notice still visible")
	}
	if a.composer.Peek() != "hello" {
		t.Fatalf("dismiss lost composer draft: %q", a.composer.Peek())
	}

	// Trigger again, then retry through the real Retry button.
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Retry")
	})
	m.mu.Lock()
	m.promptErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() == "" && a.composer.Peek() == ""
	})
	m.mu.Lock()
	prompts := append([]string(nil), m.prompts...)
	m.mu.Unlock()
	if len(prompts) != 3 {
		t.Fatalf("prompt attempts = %v, want 3", prompts)
	}
	if prompts[2] != "s-1:hello" {
		t.Fatalf("retried prompt = %q", prompts[2])
	}
}

// Stopping an agent never deletes its conversation: the row remains as
// read-only history and the transcript stays available.
func TestDeleteSessionFailurePersistsAndRetry(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.deleteErr = errors.New("daemon busy")
	m.mu.Unlock()
	click(t, tt, "Stop agent: Repo two")
	waitUI(t, tt, func() bool { return a.stopConfirm.Peek() })
	click(t, tt, "Stop agent")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" &&
			textsHave(tt, "Could not delete session: daemon busy") &&
			textsHave(tt, "Retry")
	})
	if !textsHave(tt, "Session: Repo two") || len(a.sessions.Peek()) != 3 {
		t.Fatal("failed delete removed the session from the UI")
	}
	m.mu.Lock()
	m.deleteErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() == "" &&
			textsHave(tt, "Session: Repo two") &&
			textsHave(tt, "Archive conversation: Repo two") &&
			len(a.sessions.Peek()) == 3
	})
	m.mu.Lock()
	deleted := append([]string(nil), m.deleted...)
	m.mu.Unlock()
	if len(deleted) != 2 || deleted[0] != "s-3" || deleted[1] != "s-3" {
		t.Fatalf("deleted attempts = %v, want [s-3 s-3]", deleted)
	}
}

func TestDirBrowserFailureShowsErrorAndRetries(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.dirs[""] = protocol.FSDirsResponse{
		Path: "/home", Parent: "",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "bad", Path: "/bad"}},
	}
	m.dirErrs["/bad"] = errors.New("permission denied")
	m.mu.Unlock()
	openWorkspaceFolderPicker(t, tt)
	waitUI(t, tt, func() bool { return a.dirReady.Peek() && textsHave(tt, "Directory: bad") })
	click(t, tt, "Directory: bad")
	waitUI(t, tt, func() bool {
		return !a.dirLoading.Peek() && !a.dirReady.Peek() &&
			strings.Contains(a.dirErr.Peek(), "permission denied") &&
			textsHave(tt, "Retry")
	})
	if a.dirPath.Peek() != "" {
		t.Fatalf("failed directory kept path %q", a.dirPath.Peek())
	}
	m.mu.Lock()
	delete(m.dirErrs, "/bad")
	m.dirs["/bad"] = protocol.FSDirsResponse{
		Path: "/home/bad", Parent: "/home",
		Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home"}},
		Entries: []protocol.DirEntry{{Name: "repo", Path: "/home/bad/repo"}},
	}
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		return a.dirReady.Peek() && a.dirPath.Peek() == "/home/bad" &&
			a.dirErr.Peek() == "" && textsHave(tt, "Directory: repo")
	})
}

// Session refresh failures keep the actual backend detail visible in
// the sidebar and clear once a later refresh succeeds.
func TestSessionRefreshErrorShowsDetailAndClears(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	m.mu.Lock()
	m.listErr = errors.New("daemon busy")
	m.mu.Unlock()
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.sessionsErr.Peek(), "daemon busy") &&
			textsHave(tt, "Session refresh failed: daemon busy")
	})
	m.mu.Lock()
	m.listErr = nil
	m.mu.Unlock()
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool {
		return a.sessionsErr.Peek() == "" &&
			!textsHave(tt, "Session refresh failed: daemon busy")
	})
}

// A failed conversation refresh must not evict the open conversation
// or its unsent draft while the daemon list is unavailable/incomplete.
func TestSessionRefreshErrorKeepsActiveConversationAndDraft(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	typeInto(t, tt, "Message", "keep this draft")
	m.mu.Lock()
	m.listErr = errors.New("daemon session store is incomplete")
	m.mu.Unlock()
	click(t, tt, "Refresh")
	waitUI(t, tt, func() bool {
		return strings.Contains(a.sessionsErr.Peek(), "incomplete")
	})
	if a.activeID.Peek() != "s-1" {
		t.Fatalf("active conversation cleared by failed refresh: %q", a.activeID.Peek())
	}
	if got := a.composer.Peek(); got != "keep this draft" {
		t.Fatalf("draft lost by failed refresh: %q", got)
	}
	if !textsHave(tt, "Session: Repo one") {
		t.Fatal("session row evicted by failed refresh")
	}
	if _, ok := a.threads["s-1"]; !ok {
		t.Fatal("thread evicted by failed refresh")
	}
}

// A late failure from a switched-away session is dropped, and a Retry
// left from the old session cannot reappear or replay on the new one.
func TestPromptRetryScopedAcrossSessionSwitch(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	a.async = true
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	gate := make(chan struct{})
	opDone := make(chan struct{})
	a.testOpDone = opDone
	m.mu.Lock()
	m.promptErr = errors.New("late failure")
	m.promptGate = gate
	m.mu.Unlock()
	typeInto(t, tt, "Message", "first")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 1
	})
	click(t, tt, "Session: Docs one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-2" })
	close(gate)
	// opDone closes only after the callback was queued; one frame
	// applies it deterministically.
	<-opDone
	tt.Frame()
	if a.actionErr.Peek() != "" || textsHave(tt, "Retry") {
		t.Fatalf("late failure surfaced after switch: err=%q", a.actionErr.Peek())
	}

	// Fail on s-2, switch away, and verify the error and Retry leave
	// the workspace instead of replaying against the old session.
	m.mu.Lock()
	m.promptGate = nil
	m.promptErr = errors.New("fail now")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "fail")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Could not send message: fail now") && textsHave(tt, "Retry")
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		return a.activeID.Peek() == "s-1" && a.actionErr.Peek() == "" && !textsHave(tt, "Retry")
	})
}

func TestPromptRetryPreservesEditedDraftAndSuccessInvalidates(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	m.mu.Lock()
	m.promptErr = errors.New("send failed")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "old")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && a.composer.Peek() == "old" && textsHave(tt, "Retry")
	})
	// Editing after failure must survive Retry; the retried request
	// still carries the original failed text.
	typeInto(t, tt, "Message", "edited")
	m.mu.Lock()
	m.promptErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.prompts) == 2 && a.actionErr.Peek() == ""
	})
	if a.composer.Peek() != "edited" {
		t.Fatalf("Retry lost edited draft: %q", a.composer.Peek())
	}
	m.mu.Lock()
	if m.prompts[1] != "s-1:old" {
		t.Fatalf("retried prompt = %q", m.prompts[1])
	}
	m.mu.Unlock()

	// A fresh failed prompt followed by an ordinary successful send
	// clears the obsolete Retry instead of replaying the older text.
	m.mu.Lock()
	m.promptErr = errors.New("again")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "bad")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Retry") && a.composer.Peek() == "bad"
	})
	m.mu.Lock()
	m.promptErr = nil
	m.mu.Unlock()
	typeInto(t, tt, "Message", "new")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() == "" && !textsHave(tt, "Retry") && a.composer.Peek() == ""
	})
	m.mu.Lock()
	if m.prompts[len(m.prompts)-1] != "s-1:new" {
		t.Fatalf("last prompt = %q", m.prompts[len(m.prompts)-1])
	}
	m.mu.Unlock()
}

func TestTerminalDeleteFailurePersistsAndRetries(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Terminal")
	click(t, tt, "+ Shell")
	waitUI(t, tt, func() bool { return textsHave(tt, "Close Shell") })
	m.mu.Lock()
	m.deleteTermErr = errors.New("delete failed")
	m.mu.Unlock()
	click(t, tt, "Close Shell")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Could not delete terminal: delete failed") && textsHave(tt, "Retry")
	})
	m.mu.Lock()
	m.deleteTermErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	waitUI(t, tt, func() bool { return a.actionErr.Peek() == "" && !textsHave(tt, "Retry") })
	m.mu.Lock()
	deleted := append([]string(nil), m.deletedTerms...)
	m.mu.Unlock()
	if len(deleted) != 2 || deleted[0] != deleted[1] {
		t.Fatalf("terminal delete attempts = %v", deleted)
	}
}

func TestStreamFailureVisibleAndRetryClears(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	a.reconnectGrace = 0
	a.async = true
	m.mu.Lock()
	m.sseErr = errors.New("sse down")
	m.mu.Unlock()
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Session stream disconnected: sse down") && textsHave(tt, "Retry")
	})
	m.mu.Lock()
	m.sseErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	// The fresh stream's replayDone closes only after its replay
	// callback is queued; one frame then applies the recovery.
	rd := a.stream.replayDone
	<-rd
	tt.Frame()
	if a.actionErr.Peek() != "" {
		t.Fatalf("stream retry did not clear error: %q", a.actionErr.Peek())
	}
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.streamCtxs) >= 2
	})
}

// The workspace notice stays visible on a narrow phone layout and its
// Retry control remains inside the window.
func TestActionErrorNoticeOnPhone(t *testing.T) {
	a, m, _, tt := seedWorkspaceAppAt(t, 390, 844)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	m.mu.Lock()
	m.promptErr = errors.New("offline")
	m.mu.Unlock()
	typeInto(t, tt, "Message", "retry me")
	click(t, tt, "Send")
	waitUI(t, tt, func() bool {
		return a.actionErr.Peek() != "" && textsHave(tt, "Retry")
	})
	r := findRect(t, tt, "Retry")
	if r.W <= 0 || r.H <= 0 || !insideWindow(r, 390, 844) {
		t.Fatalf("Retry not visible on phone: %v", r)
	}
}
