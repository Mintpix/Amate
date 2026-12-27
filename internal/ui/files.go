package ui

import (
	"context"
	"fmt"
	"path"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// FilesView is the per-session workspace file inspector's reactive state.
type FilesView struct {
	Tree *ui.Signal[*protocol.FileTreeResponse]
	File *ui.Signal[*protocol.FileReadResponse]
	Path *ui.Signal[string]
	Err  *ui.Signal[string]
	Busy *ui.Signal[bool]
}

func newFilesView() *FilesView {
	return &FilesView{
		Tree: ui.NewSignal[*protocol.FileTreeResponse](nil),
		File: ui.NewSignal[*protocol.FileReadResponse](nil),
		Path: ui.NewSignal(""),
		Err:  ui.NewSignal(""),
		Busy: ui.NewSignal(false),
	}
}

func (a *App) loadFilesPane(gen int, id string, tv *ThreadView, pseq int, ctx context.Context, done chan struct{}) {
	b := a.backend
	if b == nil {
		close(done)
		return
	}
	dir := tv.Files.Path.Peek()
	// Refresh the open file too when one is open, not just the tree.
	openFile := ""
	if f := tv.Files.File.Peek(); f != nil {
		openFile = f.Path
	}
	var (
		tree protocol.FileTreeResponse
		err  error
		file *protocol.FileReadResponse
		ferr error
	)
	a.guardedDone(gen, done, func() {
		tree, err = b.FileTree(ctx, id, dir)
		if err == nil && openFile != "" {
			f, e := b.ReadFile(ctx, id, openFile)
			if e == nil {
				file = &f
			} else {
				ferr = e
			}
		}
	}, func() bool {
		return a.activeID.Peek() == id && a.filesSeq == pseq
	}, func() {
		tv.Files.Busy.Set(false)
		if err != nil && ctx.Err() == nil {
			tv.Files.Err.Set(err.Error())
			return
		}
		tv.Files.Err.Set("")
		tv.Files.Tree.Set(&tree)
		// Deliver the re-read only while the same file is still
		// open; a Back click since the request started wins.
		cur := tv.Files.File.Peek()
		if openFile != "" && cur != nil && cur.Path == openFile {
			if ferr != nil {
				tv.Files.Err.Set(ferr.Error())
			} else if file != nil {
				tv.Files.File.Set(file)
			}
		}
	})
}

func (a *App) filesOpenDir(sid, dir string) {
	tv := a.views[sid]
	if tv == nil || a.activeID.Peek() != sid {
		return
	}
	dir = path.Clean("/" + dir)
	if dir == "/" {
		dir = ""
	} else {
		dir = strings.TrimPrefix(dir, "/")
	}
	tv.Files.Path.Set(dir)
	tv.Files.File.Set(nil)
	tv.Files.Err.Set("")
	tv.Files.Busy.Set(true)
	a.loadPane(paneFiles)
}

func (a *App) filesUp(sid string) {
	tv := a.views[sid]
	if tv == nil || tv.Files.Path.Peek() == "" {
		return
	}
	parent := path.Dir(tv.Files.Path.Peek())
	if parent == "." || parent == "/" {
		parent = ""
	}
	a.filesOpenDir(sid, parent)
}

func (a *App) filesOpenFile(sid, filePath string) {
	tv := a.views[sid]
	b := a.backend
	if tv == nil || b == nil {
		return
	}
	gen := a.connGen
	a.filesSeq++
	seq := a.filesSeq
	ctx := a.workCtx
	if ctx == nil {
		ctx = context.Background()
	}
	tv.Files.Busy.Set(true)
	tv.Files.Err.Set("")
	var f protocol.FileReadResponse
	var ferr error
	a.guarded(gen, func() {
		f, ferr = b.ReadFile(ctx, sid, filePath)
	}, func() bool {
		return a.activeID.Peek() == sid && a.filesSeq == seq
	}, func() {
		tv.Files.Busy.Set(false)
		if ferr != nil && ctx.Err() == nil {
			tv.Files.Err.Set(ferr.Error())
			return
		}
		tv.Files.File.Set(&f)
	})
}

func (a *App) filesInspector() {
	tv := a.threadView(a.activeID.Peek())
	f := tv.Files
	// Up icon + clickable breadcrumb; the pane header's refresh
	// button reloads, so no duplicate entry here.
	ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool { return f.Path.Get() != "" }, func() {
			iconButton(iconArrowUp, "Up").Tooltip("Up").
				OnClick(func() { a.filesUp(tv.Thread.Info.ID) })
		})
		ui.Dynamic(func() {
			a.filesBreadcrumb(tv)
		})
		ui.Spacer()
	})
	ui.Show(func() bool { return f.Err.Get() != "" }, func() {
		ui.Text(f.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
	})
	ui.Show(func() bool { return f.Busy.Get() }, func() {
		ui.Text("Loading…").Style(smallMuted)
	})
	ui.Show(func() bool { return f.File.Get() != nil }, func() {
		ui.Dynamic(func() { a.fileContentView(tv) })
	}, func() {
		ui.Show(func() bool { return f.Tree.Get() == nil }, func() {
			ui.Text("Loading files…").Style(muted)
		}, func() {
			ui.Dynamic(func() {
				tree := f.Tree.Get()
				if tree == nil {
					return
				}
				if len(tree.Entries) == 0 {
					ui.Text("Empty directory").Style(muted)
					return
				}
				ui.ScrollView().Style(s.Grow(1), s.Gap(2)).Children(func() {
					for _, entry := range tree.Entries {
						e := entry
						// A tree row: glyph + name, muted size on files.
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Radius(6),
							s.Padding(2, 6), s.Hover(s.Background(hoverColor))).Children(func() {
							icon := iconFile
							if e.IsDir {
								icon = iconFolder
							}
							ui.Icon(icon).Style(s.Width(13), s.Height(13),
								s.TextColor(s.Palette.TextMuted))
							label := e.Name
							if e.IsDir {
								label = e.Name + "/"
							}
							ui.ButtonBase().Label(label).Style(s.Of(s.Grow(1), s.MinWidth(0),
								s.Justify(s.Start), s.Align(s.Center),
								s.Hover(s.TextColor(s.Palette.Text)))).OnClick(func() {
								if e.IsDir {
									a.filesOpenDir(tv.Thread.Info.ID, e.Path)
								} else {
									a.filesOpenFile(tv.Thread.Info.ID, e.Path)
								}
							}).Children(func() {
								ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"))
							})
							if !e.IsDir {
								ui.Text(humanBytes(e.Size)).Style(smallMuted)
							}
						})
					}
				})
			})
		})
	})
}

// filesBreadcrumb renders / + each path segment as a clickable
// button navigating to that prefix.
func (a *App) filesBreadcrumb(tv *ThreadView) {
	f := tv.Files
	ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
		ghostPillButton("/").Label("Root directory").OnClick(func() {
			a.filesOpenDir(tv.Thread.Info.ID, "")
		})
		var seg strings.Builder
		for part := range strings.SplitSeq(f.Path.Get(), "/") {
			if part == "" {
				continue
			}
			if seg.Len() > 0 {
				seg.WriteByte('/')
			}
			seg.WriteString(part)
			dst := seg.String()
			ui.Icon(iconChevronRight).Style(s.Width(10), s.Height(10),
				s.TextColor(s.Palette.TextMuted))
			ghostPillButton(part).Label("Open " + dst).OnClick(func() {
				a.filesOpenDir(tv.Thread.Info.ID, dst)
			})
		}
	})
}

func (a *App) fileContentView(tv *ThreadView) {
	f := tv.Files.File.Get()
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ghostButton("← Back").OnClick(func() { tv.Files.File.Set(nil) })
		ui.Text(f.Path).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold), s.Grow(1))
		ui.Textf("%s · %d lines", humanBytes(f.Size), f.LineCount).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	if f.Binary {
		ui.Text("Binary file — preview unavailable").Style(muted)
		return
	}
	if f.Truncated {
		ui.Text("Showing the first part of this file (truncated)").Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
	}
	// Read-only code viewer with syntax highlighting via the shared
	// editor widget; it is read-only, so no editing paths exist.
	// The inspector wraps panes in a ScrollView, so the editor needs an
	// explicit height (Grow collapses to zero inside unbounded scroll
	// content) or it paints nothing.
	h := float32(160)
	if f.LineCount > 0 {
		if want := float32(f.LineCount)*18 + 24; want > h {
			h = want
		}
	}
	if h > 480 {
		h = 480
	}
	ui.Box().Style(s.Width(s.Fill), s.Height(h)).Children(func() {
		editor.View(fileEditorState(f)).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

// fileEditorState builds the read-only editor.State for an open file.
func fileEditorState(f *protocol.FileReadResponse) *editor.State {
	buf := editor.NewBuffer(f.Content)
	buf.SetLanguage(editor.LanguageFor(f.Path))
	return &editor.State{Buffer: buf, ReadOnly: true}
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}
