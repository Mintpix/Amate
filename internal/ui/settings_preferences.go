// Settings sections added for the v0.2.10 preference center: Chat &
// Composer, Shortcuts, About reset defaults.
package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) settingsChatComposer() {
	ui.Column().Style(s.Gap(12), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Text("Chat & Composer").Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text("Send message with").Style(s.FontWeight(s.Medium))
		segmentControl(a.sendShortcutSel,
			[]string{"Enter sends", "Ctrl+Enter sends"},
			[]string{"Send with Enter", "Send with Ctrl+Enter"},
			"Send shortcut", false)
		ui.Text(func() string {
			if a.sendShortcutSel.Get() == 1 {
				return "Enter adds a new line; Ctrl+Enter (Cmd+Enter on macOS) sends."
			}
			return "Enter sends; Shift+Enter adds a new line."
		}).Style(smallMuted)
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Switch(a.autoScroll, "Auto-scroll to newest message")
			ui.Text("When off, the chat keeps your scroll position; use Scroll to bottom to jump down.").Style(smallMuted)
			ui.Box().Style(s.Height(1), s.Background(borderColor))
			ui.Switch(a.expandThinking, "Expand thinking cards by default")
			ui.Switch(a.expandTools, "Expand tool cards by default")
			ui.Text("These defaults apply to newly received thinking and tool cards in every session.").Style(smallMuted)
			ui.Box().Style(s.Height(1), s.Background(borderColor))
			ui.Switch(a.showProgress, "Show live progress strip while running")
			ui.Text("Shows live agent activity and notifications above the composer.").Style(smallMuted)
		})
	})
}

type shortcutEntry struct {
	keys string
	desc string
}

var shortcutCheatSheet = []shortcutEntry{
	{"Enter", "Send the message (Enter-send mode)"},
	{"Ctrl/Cmd + Enter", "Send the message (either mode)"},
	{"Shift + Enter", "Insert a new line in the composer"},
	{"Esc", "Close the open dialog, drawer, or sheet"},
	{"Ctrl/Cmd + ,", "Open Settings"},
	{"Ctrl/Cmd + B", "Toggle the sidebar"},
	{"Ctrl/Cmd + I", "Toggle the inspector"},
	{"Ctrl/Cmd + N", "Start a new session"},
}

// registerShortcuts wires the global keyboard shortcuts advertised in
// Settings -> Shortcuts. They live for the lifetime of the root view.
func (a *App) registerShortcuts(c *ui.Context) {
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.openSettings(0) })
	ui.Shortcut(ui.Cmd, ui.KeyB, func() {
		if c.Size().Peek().Width < 720 {
			a.drawerOpen.Set(!a.drawerOpen.Peek())
			return
		}
		a.leftOpen.Set(!a.leftOpen.Peek())
	})
	ui.Shortcut(ui.Cmd, ui.KeyI, func() {
		if a.activeID.Peek() == "" {
			return
		}
		if a.inspector.Peek() == paneNone {
			a.openPane(paneGit)
			return
		}
		a.inspector.Set(paneNone)
	})
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		if a.connectDlg.Peek() || a.newSessDlg.Peek() || a.dirOpen.Peek() {
			return
		}
		if a.online.Peek() {
			a.openNewSessionDialog()
			return
		}
		a.connectDlg.Set(true)
	})
}

// shortcutRow renders one readable key + description line that wraps
// safely on narrow phones instead of clipping long labels.
func shortcutRow(entry shortcutEntry) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start),
		s.Padding(7, 10), s.Radius(10), s.Background(raisedColor),
		s.BorderWidth(1), s.BorderColor(borderColor), s.Shadow(shadowSoft)).Children(func() {
		ui.Text(entry.keys).Style(s.Font("monospace"), s.FontSize(12),
			s.FontWeight(s.Semibold), s.MinWidth(126), s.TextColor(s.Palette.Text))
		ui.Text(entry.desc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			s.Grow(1), s.MinWidth(0), s.Wrap(true))
	})
}

func (a *App) settingsShortcuts() {
	ui.Column().Style(s.Gap(8), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Text("Keyboard shortcuts").Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text("All shortcuts work on desktop and tablet keyboards; on touch devices use the visible controls.").Style(smallMuted)
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, entry := range shortcutCheatSheet {
				shortcutRow(entry)
			}
		})
	})
}

func (a *App) settingsResetCard() {
	ui.Box().Style(s.Height(1), s.Background(borderColor))
	ui.Text("Reset preferences").Style(s.FontSize(14), s.FontWeight(s.Semibold))
	ui.Text("Resets theme, density, fonts, chat/sidebar/agent preferences and path overrides. Saved hosts, workspaces and last-used directories stay.").Style(smallMuted)
	ui.Show(func() bool { return a.settingsNotice.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(8, 10),
			s.Radius(10), s.Background(successSoftColor),
			s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
			ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(successColor))
			ui.Text(a.settingsNotice).Style(s.FontSize(12), s.TextColor(successColor), s.Grow(1), s.MinWidth(0), s.Wrap(true))
		})
	})
	ui.Show(func() bool { return !a.resetArmed.Get() }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start)).Children(func() {
			ghostButton("Restore defaults").OnClick(func() {
				a.settingsNotice.Set("")
				a.resetArmed.Set(true)
			})
		})
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(12), s.Radius(12),
			s.Background(warningSoftColor), s.BorderWidth(1), s.BorderColor(warningColor)).Children(func() {
			ui.Text("Reset all preferences to defaults? This cannot be undone.").Style(s.FontSize(12), s.Wrap(true))
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.PrimaryButton("Confirm reset").OnClick(a.restoreDefaults)
				ghostButton("Cancel").OnClick(func() { a.resetArmed.Set(false) })
			})
		})
	})
}

// settingsPresetSummary is used by About and shortcut help to keep the
// persisted preference surface explicit and testable.
func (a *App) settingsPresetSummary() string {
	store := a.cfg()
	if store == nil {
		return "Settings are not persisted on this platform"
	}
	mode := "Enter sends"
	if store.SendShortcut() == "ctrl-enter" {
		mode = "Ctrl+Enter sends"
	}
	density := store.Density()
	font := store.FontSize()
	code := store.CodeFontSize()
	return mode + " · " + density + " · UI " +
		fmt.Sprintf("%.0f", font) + " px · code " + fmt.Sprintf("%.0f", code) + " px"
}
