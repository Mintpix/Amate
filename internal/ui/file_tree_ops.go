package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func joinTreePath(dir, name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if dir == "" {
		return name
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

func (a *App) filesStartTreeOp(tv *ThreadView, mode, target, initial string) {
	f := tv.Files
	f.OpMode.Set(mode)
	f.OpTarget.Set(target)
	f.OpInput.Set(initial)
	f.OpErr.Set("")
	f.DeleteTarget.Set("")
}

func (a *App) filesCancelTreeOp(tv *ThreadView) {
	f := tv.Files
	f.OpMode.Set("")
	f.OpTarget.Set("")
	f.OpInput.Set("")
	f.OpErr.Set("")
}

func (a *App) filesTreeOps(tv *ThreadView) {
	f := tv.Files
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ghostPillButton("New file").Style(borderedPillStyle()).Disabled(f.OpBusy.Get).
			OnClick(func() { a.filesStartTreeOp(tv, "file", "", "") })
		ghostPillButton("New folder").Style(borderedPillStyle()).Disabled(f.OpBusy.Get).
			OnClick(func() { a.filesStartTreeOp(tv, "folder", "", "") })
		ui.Show(func() bool { return a.onPickUploadFile != nil }, func() {
			ghostPillButton("Upload file").Style(borderedPillStyle()).
				OnClick(func() { a.startUploadTransfer(tv) })
		})
	})
	ui.Show(func() bool { return f.OpMode.Get() != "" }, func() {
		ui.Column().Style(inspectorCard(), s.Width(s.Fill), s.Gap(6)).Children(func() {
			label := T("New file name")
			switch f.OpMode.Get() {
			case "folder":
				label = T("New folder name")
			case "rename":
				label = T("New path")
			}
			ui.TextInput(f.OpInput).Placeholder(label).Label(label).Style(s.Width(s.Fill))
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				primaryButton("Save").Disabled(func() bool {
					return f.OpBusy.Get() || strings.TrimSpace(f.OpInput.Get()) == ""
				}).OnClick(func() { a.filesSubmitTreeOp(tv) })
				ghostButton("Cancel").OnClick(func() { a.filesCancelTreeOp(tv) })
			})
		})
	})
	ui.Show(func() bool { return f.DeleteTarget.Get() != "" }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(10, 12), s.Radius(8),
			s.Background(dangerSoftColor)).Children(func() {
			ui.Text(Tf("Delete %s?", f.DeleteTarget.Get())).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Wrap(true))
			ui.Text(T("This cannot be undone.")).Style(smallMuted)
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				dangerButton("Delete").Disabled(f.OpBusy.Get).OnClick(func() { a.filesConfirmDelete(tv) })
				ghostPillButton("Cancel").Style(borderedPillStyle()).OnClick(func() { f.DeleteTarget.Set("") })
			})
		})
	})
	ui.Show(func() bool { return f.OpErr.Get() != "" }, func() {
		ui.Text(f.OpErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
	})
}

func filesEntryIconButton(ic *ui.SVG, label, tip string, disabled, narrow func() bool, click func()) ui.Element {
	style := s.Dynamic(func() s.Attr {
		if narrow() {
			return ghostIconNarrow
		}
		return ghostIconStyle
	})
	iconSize := s.Dynamic(func() s.Attr {
		size := float32(14)
		if narrow() {
			size = 15
		}
		return s.Of(s.Width(size), s.Height(size))
	})
	btn := ui.ButtonBase().Label(label).Tooltip(tip).Style(style).OnClick(click).Children(func() {
		ui.Icon(ic).Style(iconSize)
	})
	if disabled != nil {
		return btn.Disabled(disabled)
	}
	return btn
}

func (a *App) filesEntryActions(tv *ThreadView, e protocol.FileEntry) {
	ui.Row().Style(s.Gap(0), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		filesEntryIconButton(iconCopy, Tf("Copy path %s", e.Path), T("Copy path"), nil, a.narrowViewport, func() {
			if a.ctx != nil {
				a.ctx.WriteClipboard(e.Path)
			}
		})
		if !e.IsDir && a.onPickDownloadDest != nil {
			filesEntryIconButton(iconDownload, Tf("Download %s", e.Path), T("Download file"), nil,
				a.narrowViewport, func() { a.startDownloadTransfer(tv, e.Path) })
		}
		filesEntryIconButton(iconEdit, Tf("Rename %s", e.Path), T("Rename"), tv.Files.OpBusy.Get,
			a.narrowViewport, func() { a.filesStartTreeOp(tv, "rename", e.Path, e.Path) })
		filesEntryIconButton(iconClose, Tf("Delete %s", e.Path), T("Delete"), tv.Files.OpBusy.Get,
			a.narrowViewport, func() {
				tv.Files.OpMode.Set("")
				tv.Files.OpErr.Set("")
				tv.Files.DeleteTarget.Set(e.Path)
			})
	})
}

func (a *App) filesSubmitTreeOp(tv *ThreadView) {
	id := tv.Thread.Info.ID
	b := a.backend
	f := tv.Files
	if b == nil || f.OpBusy.Peek() {
		return
	}
	mode := f.OpMode.Peek()
	input := strings.TrimSpace(strings.ReplaceAll(f.OpInput.Get(), "\\", "/"))
	if input == "" {
		return
	}
	target := f.OpTarget.Peek()
	ctx := a.workCtxOrBG()
	gen := a.connGen
	f.OpBusy.Set(true)
	f.OpErr.Set("")
	var err error
	var createdPath, renamedTo string
	a.guarded(gen, func() {
		switch mode {
		case "file":
			createdPath = joinTreePath(f.Path.Peek(), input)
			_, err = b.WriteFile(ctx, id, protocol.FileWriteRequest{
				Path: createdPath, Content: "", Create: true,
			})
		case "folder":
			createdPath = joinTreePath(f.Path.Peek(), input)
			err = b.FileMkdir(ctx, id, protocol.FileMkdirRequest{Path: createdPath})
		case "rename":
			renamedTo = input
			if !strings.Contains(input, "/") && f.Path.Peek() != "" {
				renamedTo = joinTreePath(f.Path.Peek(), input)
			}
			err = b.FileRename(ctx, id, protocol.FileRenameRequest{From: target, To: renamedTo})
		}
	}, func() bool { return a.views[id] == tv }, func() {
		f.OpBusy.Set(false)
		if err != nil {
			f.OpErr.Set(err.Error())
			return
		}
		a.filesCancelTreeOp(tv)
		if mode == "file" && createdPath != "" {
			if a.activeID.Peek() == id {
				a.filesOpenFile(id, createdPath)
			}
			return
		}
		if cur := f.File.Peek(); cur != nil && cur.Path == target && mode == "rename" {
			f.File.Set(nil)
			f.Editor = nil
			f.EditorPath = ""
			f.Editing.Set(false)
		}
		if a.activeID.Peek() == id {
			f.Busy.Set(true)
			a.loadPane(paneFiles)
		}
	})
}

func (a *App) filesConfirmDelete(tv *ThreadView) {
	id := tv.Thread.Info.ID
	b := a.backend
	f := tv.Files
	target := f.DeleteTarget.Peek()
	if b == nil || target == "" || f.OpBusy.Peek() {
		return
	}
	ctx := a.workCtxOrBG()
	gen := a.connGen
	f.OpBusy.Set(true)
	f.OpErr.Set("")
	var err error
	a.guarded(gen, func() {
		err = b.FileDelete(ctx, id, target)
	}, func() bool { return a.views[id] == tv }, func() {
		f.OpBusy.Set(false)
		if err != nil {
			f.OpErr.Set(err.Error())
			return
		}
		if cur := f.File.Peek(); cur != nil && (cur.Path == target || strings.HasPrefix(cur.Path, strings.TrimSuffix(target, "/")+"/")) {
			f.File.Set(nil)
			f.Editor = nil
			f.EditorPath = ""
			f.Editing.Set(false)
		}
		f.DeleteTarget.Set("")
		if a.activeID.Peek() == id {
			f.Busy.Set(true)
			a.loadPane(paneFiles)
		}
	})
}
