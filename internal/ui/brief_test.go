package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBriefInspectorListCreateEditValidateAndRetry(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	click(t, tt, "Brief")
	tt.Frame()
	if !textsHave(tt, "M2 plan") || !textsHave(tt, "Saved briefs") {
		t.Fatalf("brief inspector missing, texts %q", tt.Texts())
	}
	tv := a.threadView("s-2")
	if got := len(tv.BriefUI.List.Peek()); got != 1 {
		t.Fatalf("brief list = %d, want 1", got)
	}
	click(t, tt, "New brief")
	tt.Frame()
	// Empty title is validated locally and stays in the editor.
	click(t, tt, "Save brief")
	tt.Frame()
	if !textsHave(tt, "Brief title is required") {
		t.Fatalf("title validation missing, texts %q", tt.Texts())
	}
	focus(t, tt, "Brief title")
	tt.Type("Release checklist")
	focus(t, tt, "Brief goal")
	tt.Type("ship 1.0")
	focus(t, tt, "Brief plan")
	tt.Type("## Steps")
	focus(t, tt, "Acceptance criteria")
	tt.Type("tests pass")
	click(t, tt, "Save brief")
	tt.Frame()
	if !textsHave(tt, "Saved brief") {
		t.Fatalf("save notice missing, texts %q", tt.Texts())
	}
	if tv.Brief.Get() == nil || tv.Brief.Peek().Title != "Release checklist" || tv.Brief.Peek().Goal != "ship 1.0" {
		t.Fatalf("saved brief not selected: %+v", tv.Brief.Peek())
	}
	if got := len(tv.BriefUI.List.Peek()); got != 2 {
		t.Fatalf("brief list = %d, want 2", got)
	}
	// Failed save retains the editing draft and exposes Retry.
	click(t, tt, "Edit")
	tt.Frame()
	focus(t, tt, "Brief title")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Release checklist v2")
	m.mu.Lock()
	m.briefSaveErr = errTest("save failed")
	m.mu.Unlock()
	click(t, tt, "Save brief")
	tt.Frame()
	if !textsHave(tt, "Could not save brief: save failed") {
		t.Fatalf("save error missing, texts %q", tt.Texts())
	}
	if !tv.BriefUI.Editing.Peek() || tv.BriefUI.Title.Peek() != "Release checklist v2" {
		t.Fatalf("failed save lost draft: editing=%v title=%q",
			tv.BriefUI.Editing.Peek(), tv.BriefUI.Title.Peek())
	}
	m.mu.Lock()
	m.briefSaveErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	tt.Frame()
	if tv.BriefUI.Editing.Peek() {
		t.Fatalf("retry did not leave editor")
	}
	if tv.Brief.Peek().Title != "Release checklist v2" {
		t.Fatalf("retry title = %q", tv.Brief.Peek().Title)
	}
	if got := len(tv.BriefUI.List.Peek()); got != 2 {
		t.Fatalf("retry duplicated brief, list = %d", got)
	}
	// Saved brief list opens another brief.
	click(t, tt, "Open brief M2 plan")
	tt.Frame()
	if tv.Brief.Peek() == nil || tv.Brief.Peek().ID != "b-1" {
		t.Fatalf("open brief failed: %+v", tv.Brief.Peek())
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }
