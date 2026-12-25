//go:build android || ios

package ui

// Mobile targets use the shared pure-Go VT100 renderer. The desktop
// libghostty-vt bridge is compiled out entirely.
func (a *App) renderTerminalPlatform(ts *TerminalViewState) {
	a.renderPureTerminal(ts)
}
