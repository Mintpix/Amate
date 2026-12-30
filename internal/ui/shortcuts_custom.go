package ui

import (
	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type shortcutAction struct {
	id         string
	label      string
	mods       ui.Modifiers
	key        ui.Key
	defaultKey string
}

var shortcutActions = []shortcutAction{
	{"open-settings", "Open Settings", ui.Cmd, ui.KeyComma, "Cmd+Comma"},
	{"toggle-sidebar", "Toggle the sidebar", ui.Cmd, ui.KeyB, "Cmd+B"},
	{"toggle-inspector", "Toggle the inspector", ui.Cmd, ui.KeyI, "Cmd+I"},
	{"new-session", "Start a new session", ui.Cmd, ui.KeyN, "Cmd+N"},
	{"find-conversation", "Find in conversation", ui.Cmd, ui.KeyF, "Cmd+F"},
	{"palette", "Open the command palette", ui.Cmd, ui.KeyK, "Cmd+K"},
	{"palette-alt", "Open the command palette (alternate)", ui.Cmd | ui.Shift, ui.KeyP, "Cmd+Shift+P"},
	{"past-conversations", "Open past conversations", ui.Cmd | ui.Shift, ui.KeyO, "Cmd+Shift+O"},
}

func (a *App) initShortcutSignals() {
	a.shortcutRev = ui.NewSignal(0)
	a.shortcutSigs = make(map[string]*ui.Signal[ui.KeyShortcut], len(shortcutActions))
	for _, action := range shortcutActions {
		value := ui.KeyShortcut{Mods: action.mods, Key: action.key}
		value = normalizeShortcut(value)
		sig := ui.NewSignal(value)
		a.shortcutSigs[action.id] = sig
		seen := false
		id := action.id
		ui.Watch(sig.Get, func(_, _ ui.KeyShortcut) {
			if !seen {
				seen = true
				return
			}
			a.saveShortcutOverrides()
		})
		_ = id
	}
}

func normalizeShortcut(value ui.KeyShortcut) ui.KeyShortcut {
	if value.Key == 0 {
		return ui.KeyShortcut{}
	}
	return value
}

func (a *App) loadShortcutOverrides(store *config.Store) {
	if store == nil || a.shortcutSigs == nil {
		return
	}
	overrides := store.Keybindings()
	for _, action := range shortcutActions {
		raw, ok := overrides[action.id]
		if !ok {
			continue
		}
		if raw == "" {
			a.shortcutSigs[action.id].Set(ui.KeyShortcut{})
			continue
		}
		parsed, err := ui.ParseKeyShortcut(raw)
		if err != nil {
			continue
		}
		a.shortcutSigs[action.id].Set(normalizeShortcut(parsed))
	}
}

func (a *App) saveShortcutOverrides() {
	bindings := map[string]string{}
	for _, action := range shortcutActions {
		sig := a.shortcutSigs[action.id]
		if sig == nil {
			continue
		}
		value := sig.Peek()
		if value.IsZero() {
			bindings[action.id] = ""
			continue
		}
		bindings[action.id] = value.String()
	}
	a.cfgSave(func(s *config.Store) error { return s.SetKeybindings(bindings) })
	if a.shortcutRev != nil {
		a.shortcutRev.Set(a.shortcutRev.Peek() + 1)
	}
}

func (a *App) bindingFor(id string, fallbackMods ui.Modifiers, fallbackKey ui.Key) (ui.Modifiers, ui.Key, bool) {
	if a.shortcutSigs != nil {
		if sig := a.shortcutSigs[id]; sig != nil {
			value := sig.Peek()
			if value.IsZero() {
				return 0, 0, false
			}
			return value.Mods, value.Key, true
		}
	}
	return fallbackMods, fallbackKey, true
}

func (a *App) shortcutHint(id string) string {
	if a.shortcutRev != nil {
		a.shortcutRev.Get()
	}
	for _, action := range shortcutActions {
		if action.id != id {
			continue
		}
		mods, key, ok := a.bindingFor(id, action.mods, action.key)
		if !ok {
			return ""
		}
		return (ui.KeyShortcut{Mods: mods, Key: key}).String()
	}
	return ""
}

func (a *App) shortcutBindingRow(action shortcutAction) {
	sig := a.shortcutSigs[action.id]
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Wrap(true),
		s.Padding(7, 2)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(120), s.Gap(2)).Children(func() {
			ui.Text(T(action.label)).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Wrap(true))
		})
		rec := ui.ShortcutRecorder(sig)
		rec.Label(T(action.label))
		rec.Placeholder(T("Press keys…"))
		rec.Style(s.Width(170), s.MinWidth(140), s.Height(36), s.MinHeight(36),
			s.FontSize(16), s.Align(s.Stretch))
		secondaryPillButton("Reset").Style(s.MinHeight(32)).Label(T("Reset shortcut")).
			Tooltip(T("Reset shortcut")).OnClick(func() {
			sig.Set(ui.KeyShortcut{Mods: action.mods, Key: action.key})
		})
	})
}
