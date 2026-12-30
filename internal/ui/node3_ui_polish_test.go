package ui

import (
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// At phone width workspace actions use 32 DIP touch targets and every
// creation shortcut appears only once in the drawer.
func TestNode3PhoneWorkspaceActionsAndSingleCreationEntry(t *testing.T) {
	a, _, store, tt := seedWorkspaceAppAt(t, 390, 600)
	// Make the docs session ungrouped so both Workspaces and Sessions
	// headers render in the phone drawer.
	_ = store.RemoveWorkspace("endpoint:http://127.0.0.1:7777", "/docs")
	a.workspacesVer.Set(a.workspacesVer.Peek() + 1)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	openPhoneDrawer(t, tt)
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Workspace: amate") && textsHave(tt, "Sessions (1)")
	})
	tt.Frame()
	if n := countExactText(tt, "+ New Workspace"); n != 1 {
		t.Fatalf("phone drawer has %d New Workspace entries, want 1: %v", n, tt.Texts())
	}
	if n := countExactText(tt, "New session"); n != 1 {
		t.Fatalf("phone drawer has %d New session entries, want 1: %v", n, tt.Texts())
	}
	for _, label := range []string{
		"Pin workspace amate",
		"Open workspace amate in external app",
		"Rename workspace amate",
		"New session in amate",
		"Close workspace amate",
	} {
		r := find(t, tt, label)
		if r.W < 32 || r.H < 32 {
			t.Fatalf("phone workspace action %q below 32 DIP: %+v", label, r)
		}
	}
	click(t, tt, "Workspace: amate")
	waitUI(t, tt, func() bool {
		return !textsHave(tt, "Pin workspace amate") &&
			!textsHave(tt, "Open workspace amate in external app") &&
			!textsHave(tt, "Rename workspace amate")
	})
	click(t, tt, "Workspace: amate")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Pin workspace amate") &&
			textsHave(tt, "Open workspace amate in external app") &&
			textsHave(tt, "Rename workspace amate")
	})
	if a.narrowViewport() != true {
		t.Fatalf("expected narrow viewport at 390 DIP")
	}
}

func TestNeedsYouCountIsDisplayedOnce(t *testing.T) {
	_, _, tt := seedShotApp(t, 1280, 800, false)
	waitUI(t, tt, func() bool { return textsHave(tt, "Needs you (2)") })
	if countExactText(tt, "2") != 0 {
		t.Fatalf("Needs You count is duplicated outside the heading: %v", tt.Texts())
	}
}

// The phone inspector sheet exposes the same Git branch switcher as
// the desktop inspector header with a 32 DIP target.
func TestNode3PhoneSheetGitBranchToggle(t *testing.T) {
	a, m, _, tt := seedWorkspaceAppAt(t, 390, 600)
	m.mu.Lock()
	m.gitStatus = protocol.GitStatus{Cwd: "/repo", IsRepo: true, Branch: "main"}
	m.gitLog = protocol.GitLogResponse{Cwd: "/repo", IsRepo: true, Branch: "main"}
	m.mu.Unlock()
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	click(t, tt, "Inspector")
	waitUI(t, tt, func() bool { return a.sheetOpen.Peek() })
	for range 4 {
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
	}
	waitUI(t, tt, func() bool { _, ok := tt.Find("Toggle branches"); return ok })
	r := find(t, tt, "Toggle branches")
	if r.H < 32 {
		t.Fatalf("phone sheet branch toggle below 32 DIP: %+v", r)
	}
	click(t, tt, "Toggle branches")
	waitUI(t, tt, func() bool { return textsHave(tt, "feature") })
}

// Git pane header carries a single branch selector; the inline file
// path keeps usable width even at the minimum inspector width.
func TestNode3GitBranchHeaderAndFileRowWidth(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	a.inspWidth.Set(220)
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { _, ok := tt.Find("Toggle branches"); return ok })
	tt.Frame()
	if textsHave(tt, "Branch: main") {
		t.Fatalf("duplicate Branch row still rendered: %v", tt.Texts())
	}
	click(t, tt, "Toggle branches")
	waitUI(t, tt, func() bool { return textsHave(tt, "feature") })
	tt.Frame()
	pathRect := find(t, tt, "Open patch dirty.go")
	if pathRect.W < 70 {
		t.Fatalf("git file path squeezed at 220 DIP: %+v", pathRect)
	}
}

// Settings search opens the owning Connections control and expands the
// Advanced section so the matched anchor is visible.
func TestNode3AdvancedSettingSearchExpandsSection(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	typeInto(t, tt, "Search settings", "Server administration")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	click(t, tt, "Server administration")
	waitUI(t, tt, func() bool {
		return a.settingsTab.Peek() == 0 && a.settingsSearch.Peek() == "" &&
			a.advancedOpen.Peek()
	})
	waitUI(t, tt, func() bool {
		tt.Frame()
		return textsHave(tt, "Restart local server") && textsHave(tt, "Advanced")
	})
}

// Settings remains usable on a 390x600 phone viewport with 32 DIP
// header controls and no horizontal clipping.
func TestNode3PhoneSettingsShortViewport(t *testing.T) {
	a, _, tt := seedShotApp(t, 390, 600, true)
	openPhoneSettings(t, tt)
	tt.Frame()
	for _, label := range []string{"Back to workspace", "Close settings"} {
		r := find(t, tt, label)
		if r.W < 32 || r.H < 32 || r.X < -0.5 || r.X+r.W > 391 || r.Y+r.H > 601 {
			t.Fatalf("settings header control %q clipped or too small at 390x600: %+v", label, r)
		}
	}
	for _, label := range []string{"Connections", "About"} {
		r := find(t, tt, label)
		if r.W <= 0 || r.H < 30 || r.X < -0.5 || r.X+r.W > 391 || r.Y+r.H > 601 {
			t.Fatalf("settings nav %q clipped or too small at 390x600: %+v", label, r)
		}
	}
	scrollSettingsToLabel(t, tt, "Advanced")
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitUI(t, tt, func() bool { return !a.settingsOpen.Peek() })
}
