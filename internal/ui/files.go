package ui

import (
	"context"
	"fmt"
	"path"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	a.run(func() {
		tree, err := b.FileTree(ctx, id, dir)
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != id || a.filesSeq != pseq {
				return
			}
			tv.Files.Busy.Set(false)
			if err != nil && ctx.Err() == nil {
				tv.Files.Err.Set(err.Error())
				return
			}
			tv.Files.Err.Set("")
			tv.Files.Tree.Set(&tree)
		})
		close(done)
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
	a.run(func() {
		f, err := b.ReadFile(ctx, sid, filePath)
		a.post(func() {
			if !a.live(gen) || a.activeID.Peek() != sid || a.filesSeq != seq {
				return
			}
			tv.Files.Busy.Set(false)
			if err != nil && ctx.Err() == nil {
				tv.Files.Err.Set(err.Error())
				return
			}
			tv.Files.File.Set(&f)
		})
	})
}

func (a *App) filesInspector() {
	tv := a.threadView(a.activeID.Peek())
	f := tv.Files
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Button("Up").OnClick(func() { a.filesUp(tv.Thread.Info.ID) })
		ui.Text(func() string {
			if f.Path.Get() == "" {
				return "/"
			}
			return "/" + f.Path.Get()
		}).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
		ui.Button("Refresh").OnClick(func() { a.filesOpenDir(tv.Thread.Info.ID, f.Path.Peek()) })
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
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							label := e.Name
							if e.IsDir {
								label += "/"
							}
							ui.Button(label).Style(s.Grow(1)).OnClick(func() {
								if e.IsDir {
									a.filesOpenDir(tv.Thread.Info.ID, e.Path)
								} else {
									a.filesOpenFile(tv.Thread.Info.ID, e.Path)
								}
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

func (a *App) fileContentView(tv *ThreadView) {
	f := tv.Files.File.Get()
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Button("← Back").OnClick(func() { tv.Files.File.Set(nil) })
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
	lines := strings.Split(f.Content, "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "%5d  %s\n", i+1, line)
	}
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Text(b.String()).Selectable().Style(s.Font("monospace"), s.FontSize(12))
	})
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
