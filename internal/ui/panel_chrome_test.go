package ui

import (
	"testing"
	"time"
)

func TestDesktopPanelCollapseControlsBelongToPanelHeaders(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")

	sidebarSplit := findRect(t, tt, "Sidebar width")
	sidebarWidth := sidebarSplit.X
	requireSidebarFullHeight(t, sidebarSplit.Y, sidebarSplit.H)
	sidebarCollapse := findRect(t, tt, "Toggle sidebar")
	if sidebarCollapse.Y < 0 || sidebarCollapse.Y+sidebarCollapse.H > 36 ||
		sidebarCollapse.X < 160 || sidebarCollapse.X+sidebarCollapse.W > sidebarWidth {
		t.Fatalf("sidebar collapse control is outside its flush top header: %+v, divider %.1f", sidebarCollapse, sidebarWidth)
	}
	inspectorExpand := findRect(t, tt, "Toggle inspector")
	if inspectorExpand.Y+inspectorExpand.H > 36 {
		t.Fatalf("collapsed inspector control is not in the title bar: %+v", inspectorExpand)
	}

	click(t, tt, "Toggle inspector")
	waitUI(t, tt, func() bool { return a.inspector.Peek() == paneGit })
	inspectorWidth := findRect(t, tt, "Toggle inspector")
	if inspectorWidth.Y < 36 || inspectorWidth.Y+inspectorWidth.H > 74 ||
		inspectorWidth.X < 900 || inspectorWidth.X+inspectorWidth.W > 1240 {
		t.Fatalf("inspector collapse control is outside its header: %+v", inspectorWidth)
	}

	click(t, tt, "Toggle inspector")
	waitUI(t, tt, func() bool { return a.inspector.Peek() == paneNone })
	inspectorExpand = findRect(t, tt, "Toggle inspector")
	if inspectorExpand.Y+inspectorExpand.H > 36 {
		t.Fatalf("collapsed inspector control did not return to the title bar: %+v", inspectorExpand)
	}

	click(t, tt, "Toggle sidebar")
	waitUI(t, tt, func() bool { return !a.leftOpen.Peek() })
	sidebarExpand := findRect(t, tt, "Toggle sidebar")
	if sidebarExpand.Y+sidebarExpand.H > 36 || sidebarExpand.X+sidebarExpand.W > 48 {
		t.Fatalf("collapsed sidebar control did not return to the title bar: %+v", sidebarExpand)
	}
}

func requireSidebarFullHeight(t *testing.T, y, height float32) {
	t.Helper()
	if y != 0 || height != 800 {
		t.Fatalf("expanded sidebar does not span the top of the window: y=%.1f h=%.1f", y, height)
	}
}

func TestSidebarContentAndFooterHaveComfortableInsets(t *testing.T) {
	a, _, tt := seedShotApp(t, 1280, 800, false)
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })

	divider := findRect(t, tt, "Sidebar width").X
	for _, label := range []string{"Workspaces", "Workspace: Amate", "Session: pi @ amate — UI polish"} {
		r := findRect(t, tt, label)
		if r.X < 10 || r.X+r.W > divider-10 {
			t.Errorf("%q is too close to a sidebar edge: rect=%+v divider=%.1f", label, r, divider)
		}
	}
	settings := findRect(t, tt, "Settings")
	if settings.X+settings.W > divider-8 || settings.Y+settings.H > 800 {
		t.Fatalf("sidebar footer control is too close to the panel edge: %+v divider=%.1f", settings, divider)
	}
}

func TestPhoneDrawerHasItsOwnCloseHeader(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 390, 600)
	tt.Frame()
	click(t, tt, "☰")
	waitUI(t, tt, func() bool { return a.drawerOpen.Peek() })
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	close := findRect(t, tt, "Close")
	if close.H < 32 || close.X < 0 || close.Y < 0 || close.X+close.W > 390 || close.Y+close.H > 44 {
		t.Fatalf("drawer close control is outside its 44-DIP header or too small: %+v", close)
	}
	click(t, tt, "Close")
	waitUI(t, tt, func() bool { return !a.drawerOpen.Peek() })
}
