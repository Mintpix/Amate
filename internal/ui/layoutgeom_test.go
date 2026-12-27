package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// findRect returns the rect of the uniquely labelled element or fails.
func findRect(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("element %q not found (texts %q)", label, tt.Texts())
	}
	return r
}

// insideWindow reports whether r fits a w×h viewport.
func insideWindow(r ui.Rect, w, h float32) bool {
	return r.X >= 0 && r.Y >= 0 && r.X+r.W <= w+0.5 && r.Y+r.H <= h+0.5
}

// The wide layout must fill the whole viewport height: the title bar
// pins to the top, the sidebar to the bottom — in every seed state,
// including the empty session that used to centre the split at ~300 DIP.
func TestWideLayoutFillsViewport(t *testing.T) {
	for _, h := range []float32{720, 900} {
		_, _, tt := seedShotApp(t, 1280, h, false)
		bar := findRect(t, tt, "Title bar")
		if bar.Y != 0 || bar.H != 38 {
			t.Fatalf("h=%v title bar at %v, want y=0 h=38", h, bar)
		}
		div := findRect(t, tt, "Sidebar width")
		want := h - 38
		if div.Y != 38 || div.H < want-1 {
			t.Fatalf("h=%v sidebar divider %v, want y=38 h≈%v", h, div, want)
		}
	}
}

// With a live session the composer, inspector header and every top-bar
// control stay inside the window and clickable at 1280 and at the
// 720 DIP breakpoint with the inspector open — and Send really sends.
func TestWideActiveControlsInside(t *testing.T) {
	for _, w := range []float32{1280, 720, 820} {
		h := float32(720)
		if w == 820 {
			h = 1180
		}
		_, m, tt := seedShotApp(t, w, h, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		click(t, tt, "Git") // open the inspector the way the user would
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		// Below 960 the inspector auto-collapses the sidebar, so its
		// footer (online) and the sidebar divider are absent there.
		want := []string{"Title bar", "Message", "Send", "Toggle sidebar",
			"Toggle inspector", "Inspector rail", "Reload pane"}
		if w >= 960 {
			want = append(want, "online", "Sidebar width")
		}
		for _, lab := range want {
			r := findRect(t, tt, lab)
			if !insideWindow(r, w, h) {
				t.Fatalf("w=%v %q rect %v escapes the window", w, lab, r)
			}
		}
		// Composer: type and send through the real path.
		focus(t, tt, "Message")
		tt.Type("ship it")
		click(t, tt, "Send")
		tt.Frame()
		m.mu.Lock()
		prompts := append([]string(nil), m.prompts...)
		m.mu.Unlock()
		if len(prompts) != 1 || prompts[0] != "s-1:ship it" {
			t.Fatalf("w=%v prompts = %+v", w, prompts)
		}
	}
}

// Opening the inspector on a narrow-wide viewport (<960) collapses the
// sidebar automatically; at >=960 it stays; reopening at 720 keeps
// both panes clickable and Send working; switching panes must not
// re-collapse a manually reopened sidebar.
func TestInspectorAutoCollapseSidebar(t *testing.T) {
	for _, w := range []float32{720, 820, 959} {
		_, m, tt := seedShotApp(t, w, 720, false)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
		if _, ok := tt.Find("Sidebar width"); !ok {
			t.Fatalf("w=%v sidebar missing before inspector", w)
		}
		click(t, tt, "Git")
		tt.Frame()
		if _, ok := tt.Find("Sidebar width"); ok {
			t.Fatalf("w=%v sidebar stayed after opening the inspector", w)
		}
		// The user can reopen it — and both panes stay usable.
		click(t, tt, "Toggle sidebar")
		tt.Frame()
		if _, ok := tt.Find("Sidebar width"); !ok {
			t.Fatalf("w=%v sidebar did not reopen", w)
		}
		focus(t, tt, "Message")
		tt.Type("still works")
		click(t, tt, "Send")
		tt.Frame()
		m.mu.Lock()
		prompts := append([]string(nil), m.prompts...)
		m.mu.Unlock()
		if len(prompts) != 1 || prompts[0] != "s-1:still works" {
			t.Fatalf("w=%v prompts = %+v", w, prompts)
		}
		// Switching Git→Files must not re-collapse the reopened sidebar.
		click(t, tt, "Files")
		tt.Frame()
		if _, ok := tt.Find("Sidebar width"); !ok {
			t.Fatalf("w=%v pane switch re-collapsed the sidebar", w)
		}
	}
	// >=960 the sidebar keeps its place when the inspector opens.
	_, _, tt := seedShotApp(t, 960, 720, false)
	click(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
	click(t, tt, "Git")
	tt.Frame()
	if _, ok := tt.Find("Sidebar width"); !ok {
		t.Fatalf("w=960 sidebar was collapsed on inspector open")
	}
}

// The phone layout keeps the composer and the approval bar inside the
// 390 DIP window, and Deny resolves the approval for real.
func TestPhoneComposerAndApprovalInside(t *testing.T) {
	_, m, tt := seedShotApp(t, 390, 844, true)
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, "Session: pi @ amate — UI polish")
	waitUI(t, tt, func() bool { return textsHave(tt, "What changed") })
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	for _, lab := range []string{"Message", "Allow", "Deny", "Cancel"} {
		r := findRect(t, tt, lab)
		if r.X < 0 || r.Y < 48 || !insideWindow(r, 390, 844) {
			t.Fatalf("%q rect %v escapes the phone window", lab, r)
		}
	}
	// Phone composer sends too.
	focus(t, tt, "Message")
	tt.Type("hi")
	click(t, tt, "Send")
	tt.Frame()
	m.mu.Lock()
	prompts := append([]string(nil), m.prompts...)
	m.mu.Unlock()
	if len(prompts) != 1 || prompts[0] != "s-1:hi" {
		t.Fatalf("prompts = %+v", prompts)
	}
	click(t, tt, "Deny")
	// The backend call runs on a worker when the app is async; wait for
	// the resolution to land instead of assuming one frame is enough.
	waitUI(t, tt, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.resolved) == 1
	})
	m.mu.Lock()
	allow := m.resolved[0].dec.Allow
	m.mu.Unlock()
	if allow {
		t.Fatalf("Deny resolved as allow: %+v", m.resolved)
	}
}
