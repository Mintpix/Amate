package ui

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

// FilesView is the per-session workspace file inspector's reactive state.
type FilesView struct {
	Tree           *ui.Signal[*protocol.FileTreeResponse]
	File           *ui.Signal[*protocol.FileReadResponse]
	Path           *ui.Signal[string]
	Err            *ui.Signal[string]
	Busy           *ui.Signal[bool]
	Filter         *ui.Signal[string]
	RetryOp        *ui.Signal[string]
	MarkdownSource *ui.Signal[bool]
	Copied         *ui.Signal[bool]
	Editing        *ui.Signal[bool]
	Saving         *ui.Signal[bool]
	SaveErr        *ui.Signal[string]
	Conflict       *ui.Signal[bool]
	OpMode         *ui.Signal[string]
	OpTarget       *ui.Signal[string]
	OpInput        *ui.Signal[string]
	OpErr          *ui.Signal[string]
	OpBusy         *ui.Signal[bool]
	DeleteTarget   *ui.Signal[string]

	// Node 3 resumable file transfers shown in the Files inspector.
	Transfers   *ui.Signal[[]protocol.FileTransferInfo]
	TransferErr *ui.Signal[string]

	Editor      *editor.State
	EditorPath  string
	BaseContent string
	SaveVersion string
	copyCancel  func()
}

func newFilesView() *FilesView {
	return &FilesView{
		Tree:           ui.NewSignal[*protocol.FileTreeResponse](nil),
		File:           ui.NewSignal[*protocol.FileReadResponse](nil),
		Path:           ui.NewSignal(""),
		Err:            ui.NewSignal(""),
		Busy:           ui.NewSignal(false),
		Filter:         ui.NewSignal(""),
		RetryOp:        ui.NewSignal(""),
		MarkdownSource: ui.NewSignal(false),
		Copied:         ui.NewSignal(false),
		Editing:        ui.NewSignal(false),
		Saving:         ui.NewSignal(false),
		SaveErr:        ui.NewSignal(""),
		Conflict:       ui.NewSignal(false),
		OpMode:         ui.NewSignal(""),
		OpTarget:       ui.NewSignal(""),
		OpInput:        ui.NewSignal(""),
		OpErr:          ui.NewSignal(""),
		OpBusy:         ui.NewSignal(false),
		DeleteTarget:   ui.NewSignal(""),
		Transfers:      ui.NewSignalFunc([]protocol.FileTransferInfo(nil), nil),
		TransferErr:    ui.NewSignal(""),
	}
}

func (a *App) loadFilesPane(gen int, id string, tv *ThreadView, pseq int, ctx context.Context, done chan struct{}) {
	b := a.backend
	if b == nil {
		close(done)
		return
	}
	a.refreshTransfers(tv)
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
			tv.Files.RetryOp.Set("tree")
			tv.Files.Err.Set(err.Error())
			return
		}
		tv.Files.Err.Set("")
		tv.Files.RetryOp.Set("")
		tv.Files.Tree.Set(&tree)
		// Deliver the re-read only while the same file is still
		// open; a Back click since the request started wins.
		cur := tv.Files.File.Peek()
		if openFile != "" && cur != nil && cur.Path == openFile {
			if ferr != nil {
				tv.Files.RetryOp.Set("file:" + openFile)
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
	tv.Files.RetryOp.Set("")
	tv.Files.Filter.Set("")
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
	tv.Files.RetryOp.Set("")
	tv.Files.MarkdownSource.Set(false)
	var f protocol.FileReadResponse
	var ferr error
	a.guarded(gen, func() {
		f, ferr = b.ReadFile(ctx, sid, filePath)
	}, func() bool {
		return a.activeID.Peek() == sid && a.filesSeq == seq
	}, func() {
		tv.Files.Busy.Set(false)
		if ferr != nil && ctx.Err() == nil {
			tv.Files.RetryOp.Set("file:" + filePath)
			tv.Files.Err.Set(ferr.Error())
			return
		}
		tv.Files.Err.Set("")
		tv.Files.RetryOp.Set("")
		tv.Files.Editor = nil
		tv.Files.EditorPath = ""
		tv.Files.Editing.Set(false)
		tv.Files.File.Set(&f)
	})
}

func (a *App) filesInspector() {
	tv := a.threadView(a.activeID.Peek())
	f := tv.Files
	// Horizontally scrollable path strip with Up and clickable
	// breadcrumb segments so deep paths stay reachable on phones.
	ui.Dynamic(func() {
		if f.Path.Get() == "" {
			return
		}
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Width(s.Fill),
			s.Overflow(s.ScrollX), s.Padding(0, 0, 4, 0)).Children(func() {
			iconButton(iconArrowUp, "Up").Tooltip(T("Up")).
				OnClick(func() { a.filesUp(tv.Thread.Info.ID) })
			a.filesBreadcrumb(tv)
		})
	})
	ui.Show(func() bool { return f.Err.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
			s.Radius(6), s.Background(raisedColor)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
			ui.Text(f.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0), s.Wrap(true))
			ghostPillButton("Retry").OnClick(func() {
				op := f.RetryOp.Peek()
				if rest, ok := strings.CutPrefix(op, "file:"); ok && rest != "" {
					a.filesOpenFile(tv.Thread.Info.ID, rest)
					return
				}
				tv.Files.Busy.Set(true)
				a.loadPane(paneFiles)
			})
		})
	})
	ui.Show(func() bool { return f.Busy.Get() }, func() {
		ui.Text(T("Loading…")).Style(smallMuted)
	})
	ui.Show(func() bool { return f.File.Get() != nil }, func() {
		ui.Dynamic(func() { a.fileContentView(tv) })
	}, func() {
		ui.Show(func() bool { return f.Tree.Get() == nil }, func() {
			ui.Text(T("Loading files…")).Style(muted)
		}, func() {
			in := ui.TextInput(f.Filter).Placeholder(T("Filter files…"))
			in.Label(T("Filter files"))
			in.Style(s.Width(s.Fill))
			a.filesTreeOps(tv)
			a.transferList(tv)
			ui.Dynamic(func() {
				tree := f.Tree.Get()
				if tree == nil {
					return
				}
				if len(tree.Entries) == 0 {
					ui.Text(T("Empty directory — no files here.")).Style(muted)
					return
				}
				query := strings.ToLower(strings.TrimSpace(f.Filter.Get()))
				visible := 0
				ui.ScrollView().Style(s.Grow(1), s.Gap(2)).Children(func() {
					for _, entry := range tree.Entries {
						e := entry
						if query != "" && !strings.Contains(strings.ToLower(e.Name), query) {
							continue
						}
						visible++
						// Desktop rows stay compact; phone rows clear the 32 DIP action targets.
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Dynamic(func() s.Attr {
							if a.narrowViewport() {
								return s.MinHeight(36)
							}
							return s.Height(28)
						}), s.Radius(6),
							s.Padding(0, 6), s.Hover(s.Background(hoverColor))).Children(func() {
							icon := iconFile
							if e.IsDir {
								icon = iconFolder
							}
							ui.Icon(icon).Style(s.Width(14), s.Height(14),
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
								ui.Text(label).Style(s.FontSize(14), s.SingleLine(true), s.Ellipsis("…"))
							})
							if !e.IsDir {
								ui.Text(humanBytes(e.Size)).Style(smallMuted, s.NoShrink(true))
							}
							a.filesEntryActions(tv, e)
						})
					}
					if visible == 0 {
						ui.Column().Style(s.Padding(8, 4), s.Gap(4)).Children(func() {
							ui.Text(Tf("No files match %s", strconv.Quote(query))).Style(smallMuted)
							ghostPillButton("Clear filter").OnClick(func() { f.Filter.Set("") })
						})
					}
				})
			})
			a.portForwardsDisclosure()
		})
	})
}

// portForwardsDisclosure keeps loopback forwarding collapsed below the
// file tree until requested; the badge surfaces active forwards without
// pushing the tree off screen.
func (a *App) portForwardsDisclosure() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(4, 0, 0, 0),
		s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(borderColor)).Children(func() {
		ui.ButtonBase().Label(T("Port forwards")).Style(s.Of(
			s.Width(s.Fill), s.MinHeight(32), s.Padding(4, 6), s.Radius(8),
			s.Align(s.Center), s.Justify(s.Start),
			s.Hover(s.Background(hoverColor)), microMotion())).
			OnClick(func() { a.portForwardsOpen.Set(!a.portForwardsOpen.Peek()) }).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(iconPlug).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
				ui.Text(T("Port forwards")).Style(s.FontSize(12), s.FontWeight(s.Medium))
				ui.Show(func() bool { return len(a.forwards.Get()) > 0 }, func() {
					ui.Textf("%d", len(a.forwards.Get())).Style(softBadge(s.Palette.Accent))
				})
				ui.Spacer()
				ui.Text(func() string {
					if a.portForwardsOpen.Get() {
						return T("Hide")
					}
					return T("Show")
				}).Style(smallMuted)
			})
		})
		ui.Show(a.portForwardsOpen.Get, func() {
			a.portForwardPanel()
		})
	})
}

// filesBreadcrumb renders / + each path segment as a clickable
// button navigating to that prefix; it is called inside an
// overflow-scroll row so deep paths can be panned.
func (a *App) filesBreadcrumb(tv *ThreadView) {
	f := tv.Files
	ghostPillButton("/").Label(T("Root directory")).OnClick(func() {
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
		ghostPillButton(part).Label(Tf("Open %s", dst)).OnClick(func() {
			a.filesOpenDir(tv.Thread.Info.ID, dst)
		})
	}
}

func isMarkdownPath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

func (a *App) fileContentView(tv *ThreadView) {
	f := tv.Files.File.Get()
	ed := a.ensureFileEditor(tv, f)
	if ed != nil {
		ed.ReadOnly = !tv.Files.Editing.Get()
	}
	a.fileHeader(tv, f)
	a.fileBody(tv, f, ed)
}

func (a *App) fileHeader(tv *ThreadView, f *protocol.FileReadResponse) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		ghostButton("← Back").OnClick(func() { tv.Files.File.Set(nil) })
		ui.Text(f.Path).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold),
			s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(Tf("%s · %d lines", humanBytes(f.Size), f.LineCount)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		copyLabel := T("Copy path")
		if tv.Files.Copied.Get() {
			copyLabel = T("Copied path")
		}
		ui.ButtonBase().Label(copyLabel).Style(ghostPillStyle).Tooltip(T("Copy path")).
			OnClick(func() { a.copyFilePath(tv, f.Path) }).Children(func() {
			ui.Text(copyLabel).Style(s.SingleLine(true))
		})
		if isMarkdownPath(f.Path) && !f.Binary && !f.Truncated && !tv.Files.Editing.Get() {
			if tv.Files.MarkdownSource.Get() {
				ghostPillButton("Preview Markdown").OnClick(func() { tv.Files.MarkdownSource.Set(false) })
			} else {
				ghostPillButton("Show source").OnClick(func() { tv.Files.MarkdownSource.Set(true) })
			}
		}
	})
	ui.Show(func() bool { return !f.Binary && !f.Truncated }, func() {
		a.fileEditToolbar(tv, f)
	})
}

func (a *App) fileBody(tv *ThreadView, f *protocol.FileReadResponse, ed *editor.State) {
	if f.Binary {
		a.fileBinaryNotice(f)
		return
	}
	if f.Truncated {
		a.fileTruncatedNotice(f)
	}
	if isMarkdownPath(f.Path) && !f.Truncated && !tv.Files.MarkdownSource.Get() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(2, 2)).Children(func() {
			markdown.View(f.Content, &a.md)
		})
		return
	}
	a.fileCodeEditor(f, ed)
}

func (a *App) fileBinaryNotice(f *protocol.FileReadResponse) {
	ui.Column().Style(s.Align(s.Center), s.Gap(6), s.Padding(16, 12)).Children(func() {
		ui.Icon(iconFile).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.TextMuted))
		ui.Text(T("Binary file — preview unavailable")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
		ui.Text(humanBytes(f.Size)).Style(smallMuted)
	})
}

func (a *App) fileTruncatedNotice(f *protocol.FileReadResponse) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(4, 6),
		s.Radius(6), s.Background(raisedColor)).Children(func() {
		ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Warning))
		ui.Text(Tf("Showing the first %s of %s (truncated)", humanBytes(int64(len(f.Content))), humanBytes(f.Size))).
			Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Wrap(true))
	})
}

func (a *App) fileCodeEditor(f *protocol.FileReadResponse, ed *editor.State) {
	if ed == nil {
		ed = a.fileEditorState(f)
	}
	// The inspector wraps panes in a ScrollView, so the editor needs an
	// explicit height (Grow collapses to zero inside unbounded scroll
	// content) or it paints nothing.
	h := float32(160)
	if f.LineCount > 0 {
		lineH := a.codeFontDIP() * 1.45
		if want := float32(f.LineCount)*lineH + 24; want > h {
			h = want
		}
	}
	if h > 480 {
		h = 480
	}
	ui.Box().Style(s.Width(s.Fill), s.Height(h)).Children(func() {
		editor.View(ed).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

func (a *App) copyFilePath(tv *ThreadView, p string) {
	if tv == nil || p == "" || a.ctx == nil {
		return
	}
	a.ctx.WriteClipboard(p)
	f := tv.Files
	f.Copied.Set(true)
	if f.copyCancel != nil {
		f.copyCancel()
	}
	f.copyCancel = a.ctx.After(1500*time.Millisecond, func() {
		f.Copied.Set(false)
		f.copyCancel = nil
	})
}

// fileEditorState builds the read-only editor.State for an open file
// with the default 13 DIP code font (tests and plain callers).
func fileEditorState(f *protocol.FileReadResponse) *editor.State {
	return fileEditorStateAt(f, 13)
}

func (a *App) fileEditorState(f *protocol.FileReadResponse) *editor.State {
	return fileEditorStateAt(f, a.codeFontDIP())
}

func fileEditorStateAt(f *protocol.FileReadResponse, size float32) *editor.State {
	buf := editor.NewBuffer(f.Content)
	buf.SetLanguage(editor.LanguageFor(f.Path))
	return &editor.State{
		Buffer: buf, ReadOnly: true, LineNumbers: editor.LineNumbersOn,
		SoftWrap: true, Font: editor.Font{Size: size},
	}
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
