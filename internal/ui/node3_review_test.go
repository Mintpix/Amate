package ui

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"amate/internal/protocol"
	"amate/internal/termemu"
)

func TestChatCompletionInsertion(t *testing.T) {
	a, _, _, _ := seedWorkspaceApp(t)
	a.composer.Set("/he")
	a.refreshCompletion()
	items := a.completionItems.Peek()
	if len(items) != 1 || items[0] != "/help" {
		t.Fatalf("slash completion = %v", items)
	}
	a.insertCompletion("/help")
	if got := a.composer.Peek(); got != "/help " {
		t.Fatalf("composer after slash insert = %q", got)
	}

	a.completionFiles = []string{"README.md", "src/main.go"}
	a.composer.Set("check @ma")
	a.refreshCompletion()
	items = a.completionItems.Peek()
	if len(items) != 1 || items[0] != "@main.go" && items[0] != "@src/main.go" {
		t.Fatalf("file completion = %v", items)
	}
	a.insertCompletion("@src/main.go")
	if got := a.composer.Peek(); got != "check @src/main.go " {
		t.Fatalf("composer after file insert = %q", got)
	}
}

func TestSlashCommandMenuKeyboardTouchAndExecution(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	focus(t, tt, "Message")
	tt.Type("/")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == len(chatSlashCommands) })
	if a.completionIndex.Peek() != 0 {
		t.Fatalf("initial completion index = %d", a.completionIndex.Peek())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.completionIndex.Peek() != 1 {
		t.Fatalf("down completion index = %d", a.completionIndex.Peek())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.completionIndex.Peek() != 0 {
		t.Fatalf("up completion index = %d", a.completionIndex.Peek())
	}
	// Filtering while the menu stays open rebuilds the rendered rows.
	tt.Type("h")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == 2 })
	if _, ok := tt.Find("Insert /new"); ok {
		t.Fatalf("stale completion row remained after filtering: %v", tt.Texts())
	}
	if _, ok := tt.Find("Insert /history"); !ok {
		t.Fatalf("filtered /history row missing: %v", tt.Texts())
	}
	if _, ok := tt.Find("Insert /help"); !ok {
		t.Fatalf("filtered /help row missing: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.completionIndex.Peek() != 1 {
		t.Fatalf("filtered completion index = %d", a.completionIndex.Peek())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	if a.composer.Peek() != "" {
		t.Fatalf("slash command left composer text: %q", a.composer.Peek())
	}
	m.mu.Lock()
	prompts := append([]string(nil), m.prompts...)
	m.mu.Unlock()
	if len(prompts) != 0 {
		t.Fatalf("slash command was sent to agent: %v", prompts)
	}
	click(t, tt, "Close command palette")
	waitUI(t, tt, func() bool { return !a.paletteOpen.Peek() })
	focus(t, tt, "Message")
	tt.Type("/")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == len(chatSlashCommands) })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(a.completionItems.Peek()) != 0 || a.composer.Peek() != "/" {
		t.Fatalf("escape did not dismiss menu: items=%v composer=%q", a.completionItems.Peek(), a.composer.Peek())
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/he")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == 1 })
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
	click(t, tt, "Close command palette")
	waitUI(t, tt, func() bool { return !a.paletteOpen.Peek() })

	focus(t, tt, "Message")
	tt.Type("/n")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == 1 })
	click(t, tt, "Insert /new")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.composer.Peek() == "" })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
	focus(t, tt, "Message")
	tt.Type("/set")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == 1 })
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() && a.composer.Peek() == "" })
}

func TestSlashCommandMenuFitsNarrowScreen(t *testing.T) {
	a, _, _, tt := seedWorkspaceAppAt(t, 390, 600)
	click(t, tt, "Open recent conversation: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	focus(t, tt, "Message")
	tt.Type("/he")
	tt.Frame()
	waitUI(t, tt, func() bool { return len(a.completionItems.Peek()) == 1 })
	r := findRect(t, tt, "Insert /help")
	if !insideWindow(r, 390, 600) || r.H < 32 {
		t.Fatalf("slash row outside narrow viewport: %+v", r)
	}
	click(t, tt, "Insert /help")
	waitUI(t, tt, func() bool { return a.paletteOpen.Peek() })
}

func TestTerminalFindTracksMatchesAndSelection(t *testing.T) {
	emu := termemu.New(40, 10)
	_, _ = emu.Write([]byte("alpha one\r\nerror: bad\r\nerror: worse\r\n"))
	ts := &TerminalViewState{
		Emu:        emu,
		FindOpen:   ui.NewSignal(false),
		FindQuery:  ui.NewSignal("error"),
		FindStatus: ui.NewSignal(""),
		Scroll:     ui.NewScrollState(),
	}
	a := &App{fontSizeSel: ui.NewSignal(float32(14)), codeFontSel: ui.NewSignal(float32(13))}
	lines := terminalFindLines(emu.ScreenText(), "error")
	if len(lines) != 2 {
		t.Fatalf("find lines = %v", lines)
	}
	a.terminalFindStep(ts, 1)
	if ts.findPos != 0 || ts.FindStatus.Peek() == "" {
		t.Fatalf("first match pos=%d status=%q", ts.findPos, ts.FindStatus.Peek())
	}
	a.terminalFindStep(ts, 1)
	if ts.findPos != 1 {
		t.Fatalf("second match pos=%d", ts.findPos)
	}
	a.terminalFindStep(ts, 1)
	if ts.findPos != 0 {
		t.Fatalf("wrapped match pos=%d", ts.findPos)
	}
	ts.FindQuery.Set("missing")
	a.terminalFindStep(ts, 1)
	if ts.FindStatus.Peek() != "No matches" {
		t.Fatalf("no-match status = %q", ts.FindStatus.Peek())
	}
}

func TestShortcutOverridesReadAndDisableBindings(t *testing.T) {
	a, _, store, _ := seedWorkspaceApp(t)
	a.loadShortcutOverrides(store)
	sig := a.shortcutSigs["toggle-sidebar"]
	if sig == nil {
		t.Fatal("toggle-sidebar signal missing")
	}
	if err := store.SetKeybindings(map[string]string{"toggle-sidebar": "Ctrl+Shift+X", "new-session": ""}); err != nil {
		t.Fatal(err)
	}
	a.loadShortcutOverrides(store)
	m, k, ok := a.bindingFor("toggle-sidebar", ui.Cmd, ui.KeyB)
	if !ok || k == ui.KeyB || m == ui.Cmd {
		t.Fatalf("override not applied: mods=%v key=%v ok=%v", m, k, ok)
	}
	if _, _, ok := a.bindingFor("new-session", ui.Cmd, ui.KeyN); ok {
		t.Fatal("empty override should disable the binding")
	}
	sig.Set(ui.KeyShortcut{})
	if _, _, ok := a.bindingFor("toggle-sidebar", ui.Cmd, ui.KeyB); ok {
		t.Fatal("cleared shortcut should disable the binding")
	}
}

func TestAdminSettingsPersistEditorsAndHooks(t *testing.T) {
	a, _, store, _ := seedWorkspaceApp(t)
	a.loadAdminSettings(store)
	a.editorNameIn.Set("MyEdit")
	a.editorCmdIn.Set("myedit {path}")
	a.addEditorFromForm()
	if eds := store.Editors(); len(eds) != 1 || eds[0].Name != "MyEdit" {
		t.Fatalf("editors = %+v", eds)
	}
	a.editorNameIn.Set("MyEdit")
	a.editorCmdIn.Set("other {path}")
	a.addEditorFromForm()
	if len(store.Editors()) != 1 || a.adminNotice.Peek() == "" {
		t.Fatalf("duplicate editor accepted: %+v notice=%q", store.Editors(), a.adminNotice.Peek())
	}
	a.removeEditor("MyEdit")
	if len(store.Editors()) != 0 {
		t.Fatalf("editor not removed: %+v", store.Editors())
	}
	a.fmOpenIn.Set("nautilus {path}")
	a.fmRevealIn.Set("nautilus --select {path}")
	open, reveal := store.FileManagerCommands()
	if open != "nautilus {path}" || reveal != "nautilus --select {path}" {
		t.Fatalf("file manager commands = %q / %q", open, reveal)
	}
	called := false
	a.SetOnOpenAtLogin(func(bool) { called = true })
	a.openAtLogin.Set(true)
	if !store.OpenAtLogin() || !called {
		t.Fatalf("open-at-login store=%v callback=%v", store.OpenAtLogin(), called)
	}
	restarted := false
	a.SetOnRestartServer(func() { restarted = true })
	a.onRestartServer()
	if !restarted {
		t.Fatal("restart callback not called")
	}
	a.keepServerRun.Set(true)
	if !store.KeepServerRunning() {
		t.Fatal("keep-server preference not persisted")
	}
}

func TestChatImageAttachSendThumbnailAndPreview(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return len(a.sessions.Peek()) == 3 })
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	a.SetOnPickImages(func() ([]PickedImage, error) {
		return []PickedImage{{Name: "dot.png", MimeType: "image/png", Data: png}}, nil
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	tt.Frame()
	click(t, tt, "Attach image")
	waitUI(t, tt, func() bool { return len(a.pendingImages.Peek()) == 1 })
	a.composer.Set("look at this")
	tt.Frame()
	click(t, tt, "Send")
	waitUI(t, tt, func() bool { return len(m.prompts) == 1 })
	if len(m.promptImages) != 1 || m.promptImages[0] != 1 {
		t.Fatalf("prompt images = %v", m.promptImages)
	}
	if len(a.pendingImages.Peek()) != 0 {
		t.Fatal("pending images not cleared after send")
	}
	// A user message event with image metadata renders a thumbnail and modal.
	sid := a.activeID.Peek()
	a.threads[sid].ApplyEvent(protocol.Event{Seq: 900, SessionID: sid, Type: protocol.EventUserMessage,
		Text: "look at this", Images: []protocol.ImageAttachment{{ID: "img-1", Name: "dot.png", MimeType: "image/png"}}})
	a.syncThreadByID(sid)
	tt.Frame()
	waitUI(t, tt, func() bool { return textsHave(tt, "Preview image") })
	click(t, tt, "Preview image")
	waitUI(t, tt, func() bool { return textsHave(tt, "Image preview") })
}

func TestChatImageRemoveUploadFailureAndImageOnlySend(t *testing.T) {
	a, m, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return len(a.sessions.Peek()) == 3 })
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	a.SetOnPickImages(func() ([]PickedImage, error) {
		return []PickedImage{{Name: "dot.png", MimeType: "image/png", Data: png}}, nil
	})
	click(t, tt, "Session: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	tt.Frame()
	click(t, tt, "Attach image")
	waitUI(t, tt, func() bool { return len(a.pendingImages.Peek()) == 1 })
	tt.Frame()
	click(t, tt, "Remove image")
	waitUI(t, tt, func() bool { return len(a.pendingImages.Peek()) == 0 })
	click(t, tt, "Attach image")
	waitUI(t, tt, func() bool { return len(a.pendingImages.Peek()) == 1 })
	m.mu.Lock()
	m.uploadImageErr = errors.New("disk full")
	m.mu.Unlock()
	tt.Frame()
	click(t, tt, "Send")
	waitUI(t, tt, func() bool { return len(a.pendingImages.Peek()) == 1 && len(m.prompts) == 0 })
	m.mu.Lock()
	m.uploadImageErr = nil
	m.mu.Unlock()
	tt.Frame()
	click(t, tt, "Send")
	waitUI(t, tt, func() bool { return len(m.prompts) == 1 })
	if len(m.promptImages) == 0 || m.promptImages[len(m.promptImages)-1] != 1 || m.prompts[0] != "s-1:" {
		t.Fatalf("image-only send prompts=%v images=%v", m.prompts, m.promptImages)
	}
}

func TestShortcutHotRebindDispatchesNewChord(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool { return len(a.sessions.Peek()) == 3 })
	a.shortcutSigs["toggle-sidebar"].Set(ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyL})
	tt.Frame()
	before := a.leftOpen.Peek()
	tt.KeyPress(ui.Cmd, ui.KeyB)
	if a.leftOpen.Peek() != before {
		t.Fatal("old chord still dispatches after hot rebind")
	}
	tt.KeyPress(ui.Cmd, ui.KeyL)
	if a.leftOpen.Peek() == before {
		t.Fatal("new chord did not dispatch after hot rebind")
	}
}
