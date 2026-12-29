package ui

import (
	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) currentPaneLayout() config.PaneLayout {
	layout := a.paneLayout.Peek()
	layout.Ratio = a.layoutSplitPct.Peek() / 100
	return layout.Normalize()
}

func (a *App) setPaneLayout(layout config.PaneLayout) {
	layout = layout.Normalize()
	a.paneLayout.Set(layout)
	a.layoutSplitPct.Set(layout.Ratio * 100)
	if a.cfgStore != nil {
		a.cfgSave(func(store *config.Store) error { return store.SetPaneLayout(layout) })
	}
	if layout.Split != "none" {
		a.loadLayoutPanes(layout)
	}
}

func (a *App) resetPaneLayout() {
	a.setPaneLayout(config.DefaultPaneLayout())
}

func (a *App) splitWorkspace(direction string) {
	layout := a.currentPaneLayout()
	if direction != "horizontal" && direction != "vertical" {
		return
	}
	if layout.Split == "none" {
		layout.Slots = [2]string{"chat", "terminal"}
	}
	layout.Split = direction
	a.setPaneLayout(layout)
}

func (a *App) swapWorkspacePanes() {
	layout := a.currentPaneLayout()
	layout.Slots[0], layout.Slots[1] = layout.Slots[1], layout.Slots[0]
	a.setPaneLayout(layout)
}

func (a *App) moveInspectorIntoWorkspace() {
	pane := a.inspector.Peek()
	name := layoutNameForPane(pane)
	if name == "" {
		return
	}
	layout := a.currentPaneLayout()
	if layout.Split == "none" {
		layout.Split = "horizontal"
		layout.Slots = [2]string{"chat", "terminal"}
	}
	if layout.Slots[0] == name {
		layout.Slots[0] = "chat"
	}
	layout.Slots[1] = name
	a.inspector.Set(paneNone)
	a.setPaneLayout(layout)
}

func (a *App) moveWorkspacePaneToInspector(index int) {
	if index < 0 || index > 1 {
		return
	}
	layout := a.currentPaneLayout()
	pane, ok := layoutPaneForName(layout.Slots[index])
	if !ok || !a.paneValidFor(pane) {
		return
	}
	a.inspector.Set(pane)
	if index == 0 {
		layout.Slots[index] = "chat"
	} else {
		layout.Slots[index] = "terminal"
	}
	if layout.Slots[0] == layout.Slots[1] {
		layout.Slots[index] = "chat"
		if index == 0 {
			layout.Slots[0] = "terminal"
		}
	}
	a.setPaneLayout(layout)
	a.loadPane(pane)
}

func (a *App) moveInspectorSide(side string) {
	layout := a.currentPaneLayout()
	if side != "left" && side != "right" {
		return
	}
	layout.InspectorSide = side
	a.setPaneLayout(layout)
}

func layoutNameForPane(pane inspectorPane) string {
	switch pane {
	case paneFiles:
		return "files"
	case paneGit:
		return "git"
	case paneDiff:
		return "diff"
	case paneBrief:
		return "brief"
	case panePTY:
		return "pty"
	default:
		return ""
	}
}

func layoutPaneForName(name string) (inspectorPane, bool) {
	switch name {
	case "files":
		return paneFiles, true
	case "git":
		return paneGit, true
	case "diff":
		return paneDiff, true
	case "brief":
		return paneBrief, true
	case "pty":
		return panePTY, true
	default:
		return paneNone, false
	}
}

func (a *App) layoutHasPane(layout config.PaneLayout, pane inspectorPane) bool {
	name := layoutNameForPane(pane)
	return name != "" && (layout.Slots[0] == name || layout.Slots[1] == name)
}

func (a *App) loadLayoutPanes(layout config.PaneLayout) {
	if a.activeID.Peek() == "" {
		return
	}
	loaded := map[inspectorPane]bool{}
	for _, slot := range layout.Slots {
		pane, ok := layoutPaneForName(slot)
		if !ok || loaded[pane] || !a.paneValidFor(pane) {
			continue
		}
		loaded[pane] = true
		a.loadPane(pane)
	}
	for _, slot := range layout.Slots {
		if slot == "terminal" && !a.activeReadOnly() {
			a.SetTerminalMode(a.activeID.Peek(), 1)
			break
		}
	}
}

func (a *App) reloadWorkspacePanes() {
	layout := a.paneLayout.Peek().Normalize()
	if layout.Split != "none" {
		a.loadLayoutPanes(layout)
	}
	if pane := a.inspector.Peek(); pane != paneNone {
		if layout.Split == "none" || !a.layoutHasPane(layout, pane) {
			a.loadPane(pane)
		}
		return
	}
	if a.sheetOpen.Peek() && a.sheetPane.Peek() != paneNone {
		a.loadPane(a.sheetPane.Peek())
	}
}

func (a *App) workspaceLayoutFits(layout config.PaneLayout) bool {
	if layout.Split == "none" || a.activeID.Get() == "" || !a.online.Get() || a.settingsOpen.Get() {
		return false
	}
	window := a.winSize.Get()
	if !Wide(window.Width) {
		return false
	}
	if layout.Split == "vertical" {
		return window.Height >= 440
	}
	available := window.Width - 40
	if a.leftOpen.Get() {
		available -= a.sidebarWidth.Get() + 1
	}
	if pane := a.inspector.Get(); pane != paneNone && !a.layoutHasPane(layout, pane) {
		available -= a.inspWidth.Get() + 1
	}
	return available >= 481
}

func (a *App) workspaceSplit(layout config.PaneLayout) {
	first := func() { a.layoutSurface(layout.Slots[0]) }
	second := func() { a.layoutSurface(layout.Slots[1]) }
	var split *ui.SplitElement
	if layout.Split == "vertical" {
		split = ui.SplitVerticalPercent(a.layoutSplitPct, first, second).
			Reset(50).Label(T("Workspace split ratio")).
			Limits(ui.SplitLimits{FirstMin: 180, SecondMin: 180})
	} else {
		split = ui.SplitPercent(a.layoutSplitPct, first, second).
			Reset(50).Label(T("Workspace split ratio")).
			Limits(ui.SplitLimits{FirstMin: 240, SecondMin: 240})
	}
	split.Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
}

func (a *App) layoutSurface(slot string) {
	switch slot {
	case "chat":
		a.chatBody()
	case "terminal":
		if a.activeReadOnly() {
			a.chatBody()
			return
		}
		a.terminalBody()
	default:
		pane, ok := layoutPaneForName(slot)
		if !ok || !a.paneValidFor(pane) {
			a.chatBody()
			return
		}
		a.layoutInspectorSurface(pane)
	}
}

func (a *App) layoutInspectorSurface(pane inspectorPane) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(chromeColor)).Children(func() {
		ui.Row().Style(paneHeaderStyle).Children(func() {
			ui.Icon(paneIcon(pane)).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
			ui.Text(T(paneLabel(pane))).Style(s.FontWeight(s.Medium), s.SingleLine(true))
			a.inspectorHeaderMeta(func() inspectorPane { return pane }, false)
			iconButton(iconRefresh, "Reload pane").Tooltip(T("Reload")).
				OnClick(func() { a.loadPane(pane) })
		})
		ui.ScrollView().Style(s.Grow(1), s.Padding(10)).Children(func() {
			ui.DynamicOn(a.activeID.Get, func(id string) {
				if id != "" {
					a.inspectorView(pane)
				}
			})
		})
	})
}

func (a *App) paneLayoutMenuActions() []paletteItem {
	return []paletteItem{
		paletteAction("layout-split-horizontal", "Split workspace horizontally", "Show two workspace surfaces side by side", "Layout", "pane split side by side", func() {
			a.splitWorkspace("horizontal")
		}),
		paletteAction("layout-split-vertical", "Split workspace vertically", "Show two workspace surfaces above and below", "Layout", "pane split stack", func() {
			a.splitWorkspace("vertical")
		}),
		paletteAction("layout-swap", "Swap workspace panes", "Exchange the two workspace surfaces", "Layout", "pane move swap", a.swapWorkspacePanes),
		paletteAction("layout-move-inspector", "Move inspector into workspace split", "Place the open inspector in the second workspace slot", "Layout", "pane move", a.moveInspectorIntoWorkspace),
		paletteAction("layout-inspector-from-primary", "Move primary workspace pane to inspector", "Move the first split surface into the inspector", "Layout", "pane move", a.moveWorkspacePrimaryToInspector),
		paletteAction("layout-inspector-from-secondary", "Move secondary workspace pane to inspector", "Move the second split surface into the inspector", "Layout", "pane move", a.moveWorkspaceSecondaryToInspector),
		paletteAction("layout-inspector-left", "Move inspector left", "Place the inspector before the workspace", "Layout", "pane move left", func() {
			a.moveInspectorSide("left")
		}),
		paletteAction("layout-inspector-right", "Move inspector right", "Place the inspector after the workspace", "Layout", "pane move right", func() {
			a.moveInspectorSide("right")
		}),
		paletteAction("layout-reset", "Reset workspace layout", "Restore the default single workspace and right inspector", "Layout", "pane reset default", a.resetPaneLayout),
	}
}

func (a *App) moveWorkspacePrimaryToInspector()   { a.moveWorkspacePaneToInspector(0) }
func (a *App) moveWorkspaceSecondaryToInspector() { a.moveWorkspacePaneToInspector(1) }
