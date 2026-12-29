package ui

import (
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// ensureFileEditor prepares an editor state for an opened file.
func (a *App) ensureFileEditor(tv *ThreadView, f *protocol.FileReadResponse) *editor.State {
	if f == nil {
		return nil
	}
	fs := tv.Files
	if fs.EditorPath == f.Path && fs.Editor != nil {
		return fs.Editor
	}
	buf := editor.NewBuffer(f.Content)
	buf.SetLanguage(editor.LanguageFor(f.Path))
	fs.EditorPath = f.Path
	fs.BaseContent = f.Content
	fs.SaveVersion = f.Version
	fs.Editor = &editor.State{
		Buffer: buf, ReadOnly: true, LineNumbers: editor.LineNumbersOn,
		SoftWrap: true, Font: editor.Font{Size: a.codeFontDIP()},
	}
	fs.Editing.Set(false)
	fs.Saving.Set(false)
	fs.SaveErr.Set("")
	fs.Conflict.Set(false)
	return fs.Editor
}

func (a *App) startEditingFile(tv *ThreadView) {
	fs := tv.Files
	if fs.Editor == nil {
		return
	}
	fs.MarkdownSource.Set(true)
	fs.Editor.ReadOnly = false
	fs.Editor.Refresh()
	fs.Editing.Set(true)
	fs.SaveErr.Set("")
}

func (a *App) cancelEditingFile(tv *ThreadView) {
	fs := tv.Files
	if fs.Editor != nil {
		buf := editor.NewBuffer(fs.BaseContent)
		buf.SetLanguage(editor.LanguageFor(fs.EditorPath))
		fs.Editor.Buffer = buf
		fs.Editor.ReadOnly = true
		fs.Editor.Refresh()
	}
	fs.Editing.Set(false)
	fs.SaveErr.Set("")
	fs.Conflict.Set(false)
}

func (a *App) saveOpenFile(tv *ThreadView, force bool) {
	id := tv.Thread.Info.ID
	b := a.backend
	fs := tv.Files
	if b == nil || fs.Editor == nil || fs.Saving.Peek() {
		return
	}
	path := fs.EditorPath
	content := fs.Editor.Buffer.String()
	baseVersion := fs.SaveVersion
	gen := a.connGen
	ctx := a.workCtxOrBG()
	fs.Saving.Set(true)
	fs.SaveErr.Set("")
	var res protocol.FileWriteResponse
	var err error
	a.guarded(gen, func() {
		res, err = b.WriteFile(ctx, id, protocol.FileWriteRequest{
			Path: path, Content: content, BaseVersion: baseVersion, Force: force,
		})
	}, func() bool { return a.views[id] == tv && fs.EditorPath == path }, func() {
		fs.Saving.Set(false)
		if err != nil {
			msg := err.Error()
			fs.Conflict.Set(strings.Contains(msg, "file changed on disk") ||
				strings.Contains(msg, "reload before saving"))
			fs.SaveErr.Set(Tf("Could not save file: %v", err))
			return
		}
		fs.BaseContent = content
		fs.SaveVersion = res.Version
		if fs.Editor != nil {
			fs.Editor.ReadOnly = true
			fs.Editor.Refresh()
		}
		fs.Editing.Set(false)
		fs.Conflict.Set(false)
		fs.SaveErr.Set("")
		cur := fs.File.Peek()
		if cur != nil {
			updated := *cur
			updated.Content = content
			updated.Size = res.Size
			updated.Version = res.Version
			updated.LineCount = countLines(content)
			fs.File.Set(&updated)
		}
		if a.activeID.Peek() == id {
			a.loadPane(paneGit)
			a.loadPane(paneDiff)
		}
	})
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// fileEditToolbar renders the Edit/Edit-mode save controls above the
// editor, including conflict recovery actions.
func (a *App) fileEditToolbar(tv *ThreadView, f *protocol.FileReadResponse) {
	fs := tv.Files
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
		if fs.Editing.Get() {
			primaryButton("Save file").Disabled(func() bool {
				if fs.Saving.Get() || fs.Editor == nil {
					return true
				}
				_ = fs.Editor.Version()
				return fs.Editor.Buffer.String() == fs.BaseContent
			}).OnClick(func() { a.saveOpenFile(tv, false) })
			ghostPillButton("Cancel edit").Disabled(fs.Saving.Get).
				OnClick(func() { a.cancelEditingFile(tv) })
			ui.Dynamic(func() {
				if fs.Editor == nil {
					return
				}
				_ = fs.Editor.Version()
				if fs.Editor.Buffer.String() != fs.BaseContent {
					ui.Text(T("Unsaved changes")).Style(s.FontSize(11),
						s.TextColor(s.Palette.Warning))
				}
			})
		} else {
			ghostPillButton("Edit file").Disabled(func() bool {
				return f.Binary || f.Truncated
			}).OnClick(func() { a.startEditingFile(tv) })
		}
	})
	ui.Show(func() bool { return fs.SaveErr.Get() != "" }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(6, 8), s.Radius(8),
			s.Background(dangerSoftColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Text(fs.SaveErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Wrap(true))
			ui.Show(fs.Conflict, func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					primaryButton("Overwrite anyway").Disabled(fs.Saving.Get).
						OnClick(func() { a.saveOpenFile(tv, true) })
					ghostPillButton("Reload from disk").Disabled(fs.Saving.Get).
						OnClick(func() { a.filesOpenFile(tv.Thread.Info.ID, f.Path) })
				})
			})
		})
	})
}
