package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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
	for range 4 {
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
	for range 4 {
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

func TestFilesFilterCopyPathMarkdownPreviewAndRetry(t *testing.T) {
	a, m := seedApp(t)
	m.mu.Lock()
	tree := m.fileTrees[""]
	tree.Entries = append(tree.Entries, protocol.FileEntry{Name: "README.md", Path: "README.md", Size: 24})
	m.fileTrees[""] = tree
	m.fileReads["README.md"] = protocol.FileReadResponse{
		Path: "README.md", Size: 24, LineCount: 3, Content: "# Amate Guide\n\nBody text\n",
	}
	m.mu.Unlock()
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Files")
	tt.Frame()
	// Filter narrows the tree and offers a clear action when empty.
	focus(t, tt, "Filter files")
	tt.Type("main")
	tt.Frame()
	if !textsHave(tt, "main.go") || textsHave(tt, "blob.bin") {
		t.Fatalf("filter main failed, texts %q", tt.Texts())
	}
	click(t, tt, "Filter files")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("zzz")
	tt.Frame()
	if !textsHave(tt, "No files match") {
		t.Fatalf("empty filter notice missing, texts %q", tt.Texts())
	}
	click(t, tt, "Clear filter")
	tt.Frame()
	if !textsHave(tt, "main.go") || !textsHave(tt, "blob.bin") {
		t.Fatalf("clear filter failed, texts %q", tt.Texts())
	}
	// Copy path puts the repository-relative path on the clipboard.
	click(t, tt, "main.go")
	tt.Frame()
	click(t, tt, "Copy path")
	if got := tt.Clipboard(); got != "main.go" {
		t.Fatalf("copied path = %q", got)
	}
	if !textsHave(tt, "Copied path") {
		t.Fatalf("copy feedback missing, texts %q", tt.Texts())
	}
	click(t, tt, "← Back")
	tt.Frame()
	// Markdown opens as rendered preview and toggles to source editor.
	click(t, tt, "README.md")
	tt.Frame()
	if !textsHave(tt, "Show source") {
		t.Fatalf("markdown preview toggle missing, texts %q", tt.Texts())
	}
	if _, ok := tt.Find("Code editor"); ok {
		t.Fatalf("markdown preview mounted the source editor")
	}
	click(t, tt, "Show source")
	tt.Frame()
	if tv := a.views["s-1"]; !tv.Files.MarkdownSource.Peek() || !textsHave(tt, "Code editor") {
		t.Fatalf("show source failed: source=%v texts=%q", tv.Files.MarkdownSource.Peek(), tt.Texts())
	}
	if st := fileEditorState(a.views["s-1"].Files.File.Peek()); st.LineNumbers != editor.LineNumbersOn {
		t.Fatalf("line numbers not enabled: %v", st.LineNumbers)
	}
	click(t, tt, "Preview Markdown")
	tt.Frame()
	if a.views["s-1"].Files.MarkdownSource.Peek() || textsHave(tt, "Code editor") {
		t.Fatalf("preview toggle back failed")
	}
	click(t, tt, "← Back")
	tt.Frame()
	// A file read failure is persistent and Retry reissues the same read.
	m.mu.Lock()
	m.fileReadErr = errors.New("read exploded")
	m.mu.Unlock()
	click(t, tt, "main.go")
	tt.Frame()
	if !textsHave(tt, "read exploded") {
		t.Fatalf("read error missing, texts %q", tt.Texts())
	}
	m.mu.Lock()
	m.fileReadErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	tt.Frame()
	if f := a.views["s-1"].Files.File.Get(); f == nil || !strings.Contains(f.Content, "package main") {
		t.Fatalf("retry did not load file: %+v", f)
	}
	if !textsHave(tt, "Code editor") {
		t.Fatalf("retry did not mount editor, texts %q", tt.Texts())
	}
}

func TestFilesTreeActionsMeetPhoneTouchSize(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 390, 600)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Inspector")
	waitUI(t, tt, func() bool {
		tt.Advance(100 * time.Millisecond)
		return a.sheetOpen.Peek()
	})
	click(t, tt, "Files")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })

	for _, label := range []string{"Copy path main.go", "Rename main.go", "Delete main.go"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("phone action %q missing, texts %q", label, tt.Texts())
		}
		if r.H < 32 || r.X < 0 || r.Y < 0 || r.X+r.W > 390 || r.Y+r.H > 600 {
			t.Errorf("phone action %q has unsafe bounds: %+v", label, r)
		}
	}
}
