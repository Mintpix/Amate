// Preference signals and their live persistence: appearance metrics,
// composer/chat defaults, sidebar metadata, motion and reset defaults.
package ui

import (
	"strings"
	"time"

	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (a *App) initPreferenceSignals() {
	a.languageSel = ui.NewSignal(0)
	a.codeFontSel = ui.NewSignal(config.DefaultCodeFontSize)
	a.reduceMotion = ui.NewSignal(false)
	a.notificationsOn = ui.NewSignal(true)
	a.sendShortcutSel = ui.NewSignal(0)
	a.autoScroll = ui.NewSignal(true)
	a.expandThinking = ui.NewSignal(false)
	a.expandTools = ui.NewSignal(false)
	a.showProgress = ui.NewSignal(true)
	a.showBranchStatus = ui.NewSignal(true)
	a.cwdStrategySel = ui.NewSignal(0)
	a.customCwdIn = ui.NewSignal("")
	a.termShellIn = ui.NewSignal("")
	a.termFontIn = ui.NewSignal("")
	a.optionAsMeta = ui.NewSignal(false)
	a.copyOnSelect = ui.NewSignal(false)
	a.resetArmed = ui.NewSignal(false)
	a.settingsNotice = ui.NewSignal("")
	a.hostTesting = ui.NewSignal("")
	a.hostInfoBusy = ui.NewSignal(false)
}

func cwdStrategyIndex(strategy string) int {
	switch strategy {
	case "last":
		return 1
	case "custom":
		return 2
	default:
		return 0
	}
}

func cwdStrategyKey(idx int) string {
	switch idx {
	case 1:
		return "last"
	case 2:
		return "custom"
	default:
		return "home"
	}
}

func densityIndex(density string) int {
	switch density {
	case "compact":
		return 0
	case "spacious":
		return 2
	default:
		return 1
	}
}

func densityKey(idx int) string {
	switch idx {
	case 0:
		return "compact"
	case 2:
		return "spacious"
	default:
		return "comfortable"
	}
}

// systemLanguage picks the first supported language from the user's
// preferred tags; anything unmatched falls back to English.
func systemLanguage(preferred func() []string) string {
	if preferred == nil {
		return LangEnglish
	}
	for _, tag := range preferred() {
		low := strings.ToLower(strings.TrimSpace(tag))
		if low == "" {
			continue
		}
		if strings.HasPrefix(low, "zh") {
			return LangChinese
		}
		if strings.HasPrefix(low, "en") {
			return LangEnglish
		}
	}
	return LangEnglish
}

// loadExtendedPrefs loads the preference fields added after v0.2.9.
func (a *App) loadExtendedPrefs(s *config.Store) {
	lang := s.Language()
	if lang == "" {
		lang = systemLanguage(a.preferredLanguages)
	}
	setUILanguage(lang)
	a.languageSel.Set(languageIndex(lang))
	a.codeFontSel.Set(s.CodeFontSize())
	a.reduceMotion.Set(s.ReduceMotion())
	a.notificationsOn.Set(s.NotificationsEnabled())
	if s.SendShortcut() == "ctrl-enter" {
		a.sendShortcutSel.Set(1)
	} else {
		a.sendShortcutSel.Set(0)
	}
	a.autoScroll.Set(s.AutoScroll())
	a.expandThinking.Set(s.ExpandThinking())
	a.expandTools.Set(s.ExpandTools())
	a.showProgress.Set(s.ShowProgress())
	a.showBranchStatus.Set(s.ShowBranchStatus())
	strategy, custom := s.CwdStrategy()
	a.cwdStrategySel.Set(cwdStrategyIndex(strategy))
	a.customCwdIn.Set(custom)
	shell, fontFamily, optionMeta := s.TerminalPreferences()
	a.termShellIn.Set(shell)
	a.termFontIn.Set(fontFamily)
	a.optionAsMeta.Set(optionMeta)
	a.copyOnSelect.Set(s.TerminalCopyOnSelect())
	a.loadShortcutOverrides(s)
	a.loadAdminSettings(s)
	a.applyCodeFontSize()
}

func (a *App) terminalShell() string {
	if a.termShellIn != nil {
		return strings.TrimSpace(a.termShellIn.Peek())
	}
	return ""
}

func (a *App) terminalFontFamily() string {
	if a.termFontIn != nil {
		if f := strings.TrimSpace(a.termFontIn.Peek()); f != "" {
			return f + ", monospace"
		}
	}
	return "monospace"
}

func (a *App) codeFontSize() float32 {
	if a.codeFontSel == nil {
		return config.DefaultCodeFontSize
	}
	v := a.codeFontSel.Peek()
	if v < config.MinCodeFontSize {
		return config.MinCodeFontSize
	}
	if v > config.MaxCodeFontSize {
		return config.MaxCodeFontSize
	}
	return v
}

func (a *App) adjustCodeFont(delta float32) {
	next := a.codeFontSize() + delta
	if next < config.MinCodeFontSize {
		next = config.MinCodeFontSize
	}
	if next > config.MaxCodeFontSize {
		next = config.MaxCodeFontSize
	}
	a.codeFontSel.Set(next)
}

// uiFontSize is the persisted interface font size (12..18, default 14).
// MyGo's SetZoom scales all layout DIPs by uiFontSize/14, so code
// surfaces divide by that zoom to keep Terminal & code font size an
// independent on-screen size rather than a multiple of the UI font.
func (a *App) uiFontSize() float32 {
	if a.fontSizeSel == nil {
		return config.DefaultFontSize
	}
	v := a.fontSizeSel.Peek()
	if v < config.MinFontSize {
		return config.MinFontSize
	}
	if v > config.MaxFontSize {
		return config.MaxFontSize
	}
	return v
}

// codeFontDIP is the code/terminal font size in pre-zoom layout DIPs.
func (a *App) codeFontDIP() float32 {
	z := a.uiFontSize() / config.DefaultFontSize
	if z <= 0 {
		return a.codeFontSize()
	}
	return a.codeFontSize() / z
}

// buildMarkdownTheme keeps long-form Markdown readable across the app's
// five surfaces while leaving code size independent from interface size.
func (a *App) buildMarkdownTheme() *markdown.Theme {
	sc := a.activeScheme()
	th := &markdown.Theme{
		FontSize:            config.DefaultFontSize,
		CodeSize:            a.codeFontSize() / a.uiFontSize(),
		LineHeight:          1.55,
		CodeLineHeight:      1.42,
		Text:                sc.Text,
		Muted:               sc.Muted,
		Link:                sc.Accent,
		Strong:              sc.Text,
		StrongWeight:        s.Semibold,
		Code:                sc.Text,
		CodeBackground:      sc.Text.Alpha(0.08),
		InlineCodeSize:      0.94,
		InlineCodeMargin:    0.1,
		InlineCodePadding:   0.16,
		BlockSpacing:        0.72,
		ItemSpacing:         0.3,
		ListIndent:          1.5,
		QuoteBar:            sc.Accent.Alpha(0.48),
		QuoteText:           sc.Muted,
		QuoteBarWidth:       2.5,
		CodeBlockBackground: sc.Raised,
		CodeBlockBorder:     sc.Border,
		CodeBlockRadius:     8,
		CodeBlockPadding:    0.82,
		TableHeader:         sc.Raised,
		TableBorder:         sc.Border,
	}
	for i, size := range [...]float32{1.42, 1.24, 1.12, 1.02, 0.96, 0.92} {
		th.Headings[i] = markdown.HeadingStyle{
			Size: size, Weight: s.Semibold, Color: sc.Text, Top: 0.9, Bottom: 0.38,
		}
	}
	th.Headings[5].Color = sc.Muted
	return th
}

// applyCodeFontSize pushes the terminal/code font size into Markdown
// code blocks, the file editor and already-open desktop terminals while
// keeping it independent from the interface font size.
func (a *App) applyCodeFontSize() {
	a.md.Theme = a.buildMarkdownTheme()
	a.applyDesktopTerminalFont(a.codeFontDIP())
}

// breathingDot renders a restrained opacity pulse using MyGo's native
// Loop animation, which rests at full strength while Reduce Motion is
// active (Context.SetMotion).
func breathingDot(size float32, color s.Color) ui.Element {
	pulse := ui.Loop(1200*time.Millisecond, ui.EaseInOut)
	return ui.Box().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(color),
			s.Opacity(0.35+0.65*pulse.Get()))
	}))
}

func (a *App) motionSetting() ui.MotionSetting {
	if a.reduceMotion != nil && a.reduceMotion.Peek() {
		return ui.MotionReduced
	}
	return ui.MotionSystem
}

// watchPreferences binds the new preference signals to persistence and
// live behavior. Initial watch fires reassert loaded values and skip
// writes, matching the appearance watchers.
func (a *App) watchPreferences() {
	if a.ctx != nil {
		a.ctx.SetMotion(a.motionSetting())
	}
	a.watchLanguagePref()
	a.watchAdminSettings()
	termSeen := false
	ui.Watch(a.termShellIn.Get, func(_, _ string) {
		if termSeen {
			a.cfgSave(func(s *config.Store) error {
				return s.SetTerminalPreferences(a.termShellIn.Peek(), a.termFontIn.Peek(), a.optionAsMeta.Peek())
			})
		}
		termSeen = true
	})
	termFontSeen := false
	ui.Watch(a.termFontIn.Get, func(_, _ string) {
		if termFontSeen {
			a.cfgSave(func(s *config.Store) error {
				return s.SetTerminalPreferences(a.termShellIn.Peek(), a.termFontIn.Peek(), a.optionAsMeta.Peek())
			})
			a.applyDesktopTerminalFont(a.codeFontDIP())
		}
		termFontSeen = true
	})
	optionSeen := false
	ui.Watch(a.optionAsMeta.Get, func(_, _ bool) {
		if optionSeen {
			a.cfgSave(func(s *config.Store) error {
				return s.SetTerminalPreferences(a.termShellIn.Peek(), a.termFontIn.Peek(), a.optionAsMeta.Peek())
			})
		}
		optionSeen = true
	})
	copySelSeen := false
	ui.Watch(a.copyOnSelect.Get, func(v, _ bool) {
		if copySelSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetTerminalCopyOnSelect(v) })
			a.applyDesktopTerminalFont(a.codeFontDIP())
		}
		copySelSeen = true
	})
	codeSeen := false
	ui.Watch(a.codeFontSel.Get, func(v, _ float32) {
		if codeSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetCodeFontSize(v) })
			a.applyCodeFontSize()
			if a.themeKey != nil {
				a.themeKey.Set(a.themeKey.Peek() + 1)
			}
		}
		codeSeen = true
	})
	motionSeen := false
	ui.Watch(a.reduceMotion.Get, func(v, _ bool) {
		if motionSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetReduceMotion(v) })
		}
		motionSeen = true
		if a.ctx != nil {
			a.ctx.SetMotion(a.motionSetting())
		}
	})
	shortcutSeen := false
	ui.Watch(a.sendShortcutSel.Get, func(v, _ int) {
		if shortcutSeen {
			mode := "enter"
			if v != 0 {
				mode = "ctrl-enter"
			}
			a.cfgSave(func(s *config.Store) error { return s.SetSendShortcut(mode) })
		}
		shortcutSeen = true
	})
	autoSeen := false
	ui.Watch(a.autoScroll.Get, func(v, _ bool) {
		if autoSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetAutoScroll(v) })
		}
		autoSeen = true
	})
	thinkSeen := false
	ui.Watch(a.expandThinking.Get, func(v, _ bool) {
		if thinkSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetExpandThinking(v) })
		}
		thinkSeen = true
	})
	toolSeen := false
	ui.Watch(a.expandTools.Get, func(v, _ bool) {
		if toolSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetExpandTools(v) })
		}
		toolSeen = true
	})
	progressSeen := false
	ui.Watch(a.showProgress.Get, func(v, _ bool) {
		if progressSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetShowProgress(v) })
		}
		progressSeen = true
	})
	branchSeen := false
	ui.Watch(a.showBranchStatus.Get, func(v, _ bool) {
		if branchSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetShowBranchStatus(v) })
		}
		branchSeen = true
	})
	cwdSeen := false
	ui.Watch(a.cwdStrategySel.Get, func(v, _ int) {
		if cwdSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetCwdStrategy(cwdStrategyKey(v)) })
		}
		cwdSeen = true
	})
	customSeen := false
	ui.Watch(a.customCwdIn.Get, func(v, _ string) {
		if customSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetCustomCwd(v) })
		}
		customSeen = true
	})
	a.watchUpdatePref()
}

// watchLanguagePref persists the interface language and rebuilds the
// view so translated labels update immediately.
func (a *App) watchLanguagePref() {
	langSeen := false
	ui.Watch(a.languageSel.Get, func(sel, _ int) {
		if langSeen {
			code := languageKey(sel)
			a.cfgSave(func(s *config.Store) error { return s.SetLanguage(code) })
			setUILanguage(code)
			if a.themeKey != nil {
				a.themeKey.Set(a.themeKey.Peek() + 1)
			}
		}
		langSeen = true
	})
}

// watchUpdatePref persists the launch update-check toggle without
// writing on the initial watch fire.
func (a *App) watchUpdatePref() {
	updateSeen := false
	ui.Watch(a.autoUpdateCheck.Get, func(v, _ bool) {
		if updateSeen {
			a.cfgSave(func(s *config.Store) error { return s.SetAutoCheckUpdates(v) })
		}
		updateSeen = true
	})
	notifySeen := false
	ui.Watch(a.notificationsOn.Get, func(v, _ bool) {
		if notifySeen {
			a.cfgSave(func(s *config.Store) error { return s.SetNotificationsEnabled(v) })
		}
		notifySeen = true
	})
}

// newSessionCwd returns the default working directory for a new
// session under the configured policy; empty means the daemon's Home.
func (a *App) newSessionCwd() string {
	if a.cwdStrategySel == nil {
		return ""
	}
	switch a.cwdStrategySel.Peek() {
	case 1:
		if store := a.cfg(); store != nil {
			return store.LastCwd(a.currentHostKey())
		}
	case 2:
		return strings.TrimSpace(a.customCwdIn.Peek())
	}
	return ""
}

// restoreDefaults resets preferences after confirmation while keeping
// saved connections, workspaces and last-used directories.
func (a *App) restoreDefaults() {
	store := a.cfg()
	if store != nil {
		if err := store.ResetPreferences(); err != nil {
			a.persistErr.Set("Settings could not be restored — check that the config folder is writable")
			a.resetArmed.Set(false)
			return
		}
	}
	a.resetArmed.Set(false)
	a.settingsNotice.Set("Defaults restored")
	a.applyTheme("", config.ThemeGraphite)
	a.density = ""
	a.applyDensity("comfortable")
	a.fontSel.Set(2)
	a.fontSizeSel.Set(config.DefaultFontSize)
	a.codeFontSel.Set(config.DefaultCodeFontSize)
	a.reduceMotion.Set(false)
	a.notificationsOn.Set(true)
	a.sendShortcutSel.Set(0)
	a.autoScroll.Set(true)
	a.expandThinking.Set(false)
	a.expandTools.Set(false)
	a.showProgress.Set(true)
	a.showBranchStatus.Set(true)
	a.agentSel.Set(0)
	a.manualAppr.Set(false)
	a.sidebarGrouped.Set(true)
	a.showNeedsYou.Set(true)
	a.sidebarWidth.Set(config.DefaultSidebarWidth)
	a.inspWidth.Set(config.DefaultInspectorWidth)
	a.cwdStrategySel.Set(0)
	a.customCwdIn.Set("")
	a.termShellIn.Set("")
	a.termFontIn.Set("")
	a.optionAsMeta.Set(false)
	a.copyOnSelect.Set(false)
	a.autoUpdateCheck.Set(true)
	a.piPathIn.Set("")
	a.agyPathIn.Set("")
	a.agentPathMsg.Set("")
	if a.onAgentPathsChange != nil {
		a.onAgentPathsChange("", "")
	}
	if a.backend != nil && a.connState.Peek() == "online" {
		a.refreshHostInfo(a.connGen, a.backend)
	}
}
