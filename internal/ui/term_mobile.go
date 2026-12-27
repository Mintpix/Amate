//go:build android || ios

package ui

// Mobile targets use the shared pure-Go VT100 renderer. The desktop
// libghostty-vt bridge is compiled out entirely.
func (a *App) renderTerminalPlatform(ts *TerminalViewState) {
	a.renderPureTerminal(ts)
}

// applyDesktopTerminalFont is a no-op on mobile targets where the
// pure-Go terminal reads the persisted size directly when rendering.
func (a *App) applyDesktopTerminalFont(float32) {}
