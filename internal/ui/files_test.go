package ui

import (
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

// --- files inspector -----------------------------------------------

func TestFilesInspectorNavigationAndViewer(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Files")
	tt.Frame()
	if !textsHave(tt, "main.go") || !textsHave(tt, "internal/") {
		t.Fatalf("file tree missing, texts %q", tt.Texts())
	}
	click(t, tt, "main.go")
	tt.Frame()
	// The viewer is editor.View (read-only); assert the fetched file
	// plus the path/size header row, since the editor does not expose
	// its rendered text to the tester.
	fv := a.views["s-1"].Files.File.Get()
	if fv == nil || !strings.Contains(fv.Content, "package main") || fv.Binary {
		t.Fatalf("file viewer loaded wrong content: %+v", fv)
	}
	if !textsHave(tt, "main.go") {
		t.Fatalf("file header missing, texts %q", tt.Texts())
	}
	// The read-only editor.View mounts as the "Code editor" widget,
	// over a ReadOnly state holding the fetched buffer.
	if !textsHave(tt, "Code editor") {
		t.Fatalf("editor.View missing, texts %q", tt.Texts())
	}
	if st := fileEditorState(fv); !st.ReadOnly || st.Buffer == nil || !strings.Contains(st.Buffer.String(), "package main") {
		t.Fatalf("editor state wrong: %+v", st)
	}
	// Pane refresh re-reads the open file, not only the tree.
	click(t, tt, "Reload pane")
	tt.Frame()
	tt.Frame()
	if f := a.views["s-1"].Files.File.Get(); f == nil || !strings.Contains(f.Content, "package main") {
		t.Fatalf("refresh dropped open file: %+v", f)
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "blob.bin")
	tt.Frame()
	if !textsHave(tt, "Binary file") {
		t.Fatalf("binary notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "big.txt")
	tt.Frame()
	if !textsHave(tt, "truncated") {
		t.Fatalf("truncation notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	click(t, tt, "internal/")
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if !textsHave(tt, "ui.go") {
		t.Fatalf("directory navigation missing, texts %q", tt.Texts())
	}
	// Breadcrumb back to root, then Up from a subdir.
	click(t, tt, "Root directory")
	tt.Frame()
	tt.Frame()
	if !textsHave(tt, "main.go") {
		t.Fatalf("breadcrumb to root failed, texts %q", tt.Texts())
	}
	click(t, tt, "internal/")
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	click(t, tt, "Up")
	tt.Frame()
	tt.Frame()
	if !textsHave(tt, "main.go") {
		t.Fatalf("Up failed, texts %q", tt.Texts())
	}
}

// A file re-read that lands after the user hit Back must not reopen
// the viewer; a successful refresh must deliver new content.
func TestFilesRefreshDoesNotReopenAfterBack(t *testing.T) {
	a, m := seedApp(t)
	a.SetAsync(true)
	m.fileGate = make(chan struct{}, 1)
	gate := m.fileGate
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Files")
	pumpUntil(t, tt, 4*time.Second, func() bool { return textsHave(tt, "main.go") })
	// Open the file; the first ReadFile is gated too, so pre-load a
	// token letting exactly that call through.
	gate <- struct{}{}
	click(t, tt, "main.go")
	pumpUntil(t, tt, 4*time.Second, func() bool {
		return a.views["s-1"].Files.File.Get() != nil
	})
	// Refresh with the gate drained: the re-read stays in flight
	// blocked on ReadFile.
	click(t, tt, "Reload pane")
	tt.Frame()
	// Back while the re-read is in flight.
	click(t, tt, "← Back")
	tt.Frame()
	if f := a.views["s-1"].Files.File.Get(); f != nil {
		t.Fatalf("back did not close viewer")
	}
	// Release the late ReadFile; it must not reopen the viewer.
	gate <- struct{}{}
	pumpUntil(t, tt, 4*time.Second, func() bool {
		return a.views["s-1"].Files.Tree.Get() != nil && !a.views["s-1"].Files.Busy.Get()
	})
	if f := a.views["s-1"].Files.File.Get(); f != nil {
		t.Fatalf("late re-read reopened the viewer")
	}
}

// A successful refresh while the file is still open delivers new
// content.
func TestFilesRefreshReloadsOpenFile(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Files")
	tt.Frame()
	click(t, tt, "main.go")
	tt.Frame()
	if f := a.views["s-1"].Files.File.Get(); f == nil || !strings.Contains(f.Content, "func main") {
		t.Fatalf("open failed")
	}
	// The mock now serves new content; refresh must deliver it.
	m.mu.Lock()
	m.fileReads["main.go"] = protocol.FileReadResponse{Path: "main.go", Size: 10, LineCount: 1, Content: "// v2\n"}
	m.mu.Unlock()
	click(t, tt, "Reload pane")
	tt.Frame()
	tt.Frame()
	if f := a.views["s-1"].Files.File.Get(); f == nil || !strings.Contains(f.Content, "// v2") {
		t.Fatalf("refresh did not reload file: %+v", f)
	}
}
