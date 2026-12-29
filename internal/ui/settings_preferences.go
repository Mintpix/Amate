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
		ui.Text(T("Chat & Composer")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		a.anchorBlock("send-shortcut", func() {
			ui.Text(T("Send message with")).Style(s.FontWeight(s.Medium))
			segmentControl(a.sendShortcutSel,
				[]string{T("Enter sends"), T("Ctrl+Enter sends")},
				[]string{"Send with Enter", "Send with Ctrl+Enter"},
				"Send shortcut", false)
			ui.Text(func() string {
				if a.sendShortcutSel.Get() == 1 {
					return T("Enter adds a new line; Ctrl+Enter (Cmd+Enter on macOS) sends.")
				}
				return T("Enter sends; Shift+Enter adds a new line.")
			}).Style(smallMuted)
		})
		ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(10)).Children(func() {
			a.anchorBlock("auto-scroll", func() {
				ui.Switch(a.autoScroll, T("Auto-scroll to newest message"))
				ui.Text(T("When off, the chat keeps your scroll position; use Scroll to bottom to jump down.")).Style(smallMuted)
			})
			ui.Box().Style(s.Height(1), s.Background(borderColor))
			a.anchorBlock("expand-cards", func() {
				ui.Switch(a.expandThinking, T("Expand thinking cards by default"))
				ui.Switch(a.expandTools, T("Expand tool cards by default"))
				ui.Text(T("These defaults apply to newly received thinking and tool cards in every session.")).Style(smallMuted)
			})
			ui.Box().Style(s.Height(1), s.Background(borderColor))
			a.anchorBlock("progress-strip", func() {
				ui.Switch(a.showProgress, T("Show live progress strip while running"))
				ui.Text(T("Shows live agent activity and notifications above the composer.")).Style(smallMuted)
			})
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
	{"Ctrl/Cmd + Shift + P", "Open the command palette"},
	{"Ctrl/Cmd + K", "Open the command palette"},
	{"Ctrl/Cmd + Shift + O", "Open past conversations"},
}

// modalOpen reports whether a modal already owns the window so global
// shortcuts never stack dialogs on top of each other.
func (a *App) modalOpen() bool {
	return a.connectDlg.Peek() || a.newSessDlg.Peek() || a.dirOpen.Peek() ||
		a.historyOpen.Peek() || a.paletteOpen.Peek()
}

// registerShortcuts wires the global keyboard shortcuts advertised in
// Settings -> Shortcuts. They live for the lifetime of the root view.
func (a *App) registerShortcuts(c *ui.Context) {
	register := func(id string, mods ui.Modifiers, key ui.Key, fn func()) {
		m, k, ok := a.bindingFor(id, mods, key)
		if ok {
			ui.Shortcut(m, k, fn)
		}
	}
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.modalOpen() || a.drawerOpen.Peek() || a.sheetOpen.Peek() {
			return
		}
		if a.settingsOpen.Peek() {
			a.closeSettings()
			return
		}
		if id := a.activeID.Peek(); id != "" {
			if a.activeInTerminalMode(id) {
				if ws := a.termWS[id]; ws != nil {
					if ts := ws.active(); ts != nil && ts.FindOpen.Peek() {
						a.closeTerminalFind(ts)
					}
				}
				return
			}
			if tv := a.views[id]; tv != nil && tv.FindOpen.Peek() {
				a.closeChatFind(id)
			}
		}
	})
	register("open-settings", ui.Cmd, ui.KeyComma, func() {
		if !a.settingsOpen.Peek() {
			a.openSettings(0)
		}
	})
	register("toggle-sidebar", ui.Cmd, ui.KeyB, func() {
		if a.settingsOpen.Peek() {
			return
		}
		a.toggleSidebarShortcut(c.Size().Peek().Width)
	})
	register("toggle-inspector", ui.Cmd, ui.KeyI, func() {
		if a.settingsOpen.Peek() || a.activeID.Peek() == "" {
			return
		}
		if a.inspector.Peek() == paneNone {
			a.openPane(paneGit)
			return
		}
		a.inspector.Set(paneNone)
	})
	register("new-session", ui.Cmd, ui.KeyN, func() {
		if a.modalOpen() {
			return
		}
		if a.online.Peek() {
			a.openNewSessionDialog()
			return
		}
		a.openConnectDialog()
	})
	register("find-conversation", ui.Cmd, ui.KeyF, func() {
		a.openActiveFind()
	})
	register("palette", ui.Cmd, ui.KeyK, a.paletteShortcut)
	register("palette-alt", ui.Cmd|ui.Shift, ui.KeyP, a.paletteShortcut)
	register("past-conversations", ui.Cmd|ui.Shift, ui.KeyO, func() {
		if a.modalOpen() {
			return
		}
		if a.settingsOpen.Peek() {
			a.closeSettings()
		}
		a.openHistory()
	})
}

func (a *App) toggleSidebarShortcut(width float32) {
	if width < 720 {
		a.drawerOpen.Set(!a.drawerOpen.Peek())
		return
	}
	a.leftOpen.Set(!a.leftOpen.Peek())
}

// shortcutRow renders one readable key + description line that wraps
// safely on narrow phones instead of clipping long labels.
func shortcutRow(entry shortcutEntry) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start),
		s.Padding(7, 10), s.Radius(10), s.Background(raisedColor),
		s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
		ui.Text(entry.keys).Style(s.Font("monospace"), s.FontSize(12),
			s.FontWeight(s.Semibold), s.MinWidth(126), s.TextColor(s.Palette.Text))
		ui.Text(T(entry.desc)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted),
			s.Grow(1), s.MinWidth(0), s.Wrap(true))
	})
}

func (a *App) settingsShortcuts() {
	ui.Column().Style(s.Gap(8), s.MaxWidth(620), s.Width(s.Fill)).Children(func() {
		ui.Text(T("Keyboard shortcuts")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text(T("All shortcuts work on desktop and tablet keyboards; on touch devices use the visible controls.")).Style(smallMuted)
		a.anchorBlock("shortcuts", func() {
			ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, entry := range shortcutCheatSheet {
					shortcutRow(entry)
				}
			})
		})
		a.anchorBlock("rebind-shortcuts", func() {
			ui.Text(T("Rebind shortcuts")).Style(s.FontSize(13), s.FontWeight(s.Semibold))
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, action := range shortcutActions {
					a.shortcutBindingRow(action)
				}
			})
		})
	})
}

func (a *App) settingsResetCard() {
	ui.Box().Style(s.Height(1), s.Background(borderColor))
	ui.Text(T("Reset preferences")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
	ui.Text(T("Resets theme, density, fonts, chat/sidebar/agent preferences and path overrides. Saved hosts, workspaces and last-used directories stay.")).Style(smallMuted)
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
			ui.Text(T("Reset all preferences to defaults? This cannot be undone.")).Style(s.FontSize(12), s.Wrap(true))
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				primaryButton("Confirm reset").OnClick(a.restoreDefaults)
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
