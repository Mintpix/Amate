package ui

import (
	"os"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

const round4Markdown = `## Reading code in context

The response keeps ` + "`activeScheme()`" + ` inline so the key detail stays in the sentence.

> Short quotations use a quiet rail and enough room to read without becoming another card.

- First, scan the changed behavior.
- Then, compare the small diff below.

1. Check the state transition.
2. Keep the action label nearby.

` + "```go\n" + `sc := a.activeScheme()
view := editor.DiffView(diff).Style(s.Width(s.Fill), s.Height(s.Fill))
ui.Text("Readable code keeps its natural line breaks")
` + "```" + `

| View | State |
| --- | --- |
| Chat | readable |
| Diff | themed |
`

const round4DiffPatch = `diff --git a/internal/ui/theme.go b/internal/ui/theme.go
index 1111111..2222222 100644
--- a/internal/ui/theme.go
+++ b/internal/ui/theme.go
@@ -10,6 +10,8 @@
-func activeScheme(key string) themeScheme {
+func activeScheme(key string, fallback string) themeScheme {
+	if key == "" {
+		key = fallback
+	}
	return findThemeScheme(key)
 }
+// Keep a longer note readable inside the narrow patch viewport.
`

type round4Viewport struct {
	name   string
	width  float32
	height float32
	mobile bool
}

var round4Viewports = [...]round4Viewport{
	{name: "desktop", width: 1280, height: 800},
	{name: "phone", width: 390, height: 600, mobile: true},
}

func TestRenderRound4VisualShots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for _, theme := range []string{"graphite", "paper"} {
		round4RenderThemeShots(t, dir, theme)
	}
}

func round4RenderThemeShots(t *testing.T, dir, theme string) {
	for _, viewport := range round4Viewports {
		round4RenderMarkdownShot(t, dir, theme, viewport)
		round4RenderCardShot(t, dir, theme, viewport, false)
		round4RenderCardShot(t, dir, theme, viewport, true)
		round4RenderDiffShot(t, dir, theme, viewport, false)
		round4RenderDiffShot(t, dir, theme, viewport, true)
	}
}

func round4RenderMarkdownShot(t *testing.T, dir, theme string, viewport round4Viewport) {
	a, _, tt := round4OpenSession(t, theme, viewport)
	applyShotEvents(t, a, tt, "s-1",
		protocol.Event{Seq: 810, SessionID: "s-1", Type: protocol.EventUserMessage,
			Text: "Can you summarize the state and the patch?"},
		protocol.Event{Seq: 811, SessionID: "s-1", Type: protocol.EventTextDone, Text: round4Markdown},
	)
	waitUI(t, tt, func() bool { return textsHave(tt, "Reading code in context") })
	saveShot(t, tt, dir, "round4-"+theme+"-"+viewport.name+"-markdown.png", int(viewport.width), int(viewport.height))
}

func round4RenderCardShot(t *testing.T, dir, theme string, viewport round4Viewport, expanded bool) {
	state := "collapsed"
	if expanded {
		state = "expanded"
	}
	a, m, tt := round4OpenSession(t, theme, viewport)
	applyShotEvents(t, a, tt, "s-1", round4CardEvents()...)
	markShotSessionRunning(t, a, m, tt, "s-1")
	if expanded {
		for _, row := range a.threadView("s-1").Rows.Peek() {
			if row.Kind == KindThinking || row.ToolName.Get() == "read" {
				row.Expanded.Set(true)
			}
		}
		tt.Frame()
		waitUI(t, tt, func() bool {
			return textsHave(tt, "Thinking details") && textsHave(tt, "Tool arguments") && textsHave(tt, "Tool output")
		})
	} else {
		waitUI(t, tt, func() bool {
			return textsHave(tt, "bash") && textsHave(tt, "edit") && textsHave(tt, "Running bash…")
		})
	}
	saveShot(t, tt, dir, "round4-"+theme+"-"+viewport.name+"-cards-"+state+".png", int(viewport.width), int(viewport.height))
}

func round4RenderDiffShot(t *testing.T, dir, theme string, viewport round4Viewport, expanded bool) {
	state := "collapsed"
	if expanded {
		state = "expanded"
	}
	a, m, tt := round4OpenSession(t, theme, viewport)
	applyShotEvents(t, a, tt, "s-1", protocol.Event{
		Seq: 830, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "Inspect the current workspace patch.",
	})
	m.mu.Lock()
	m.diff = protocol.WorkspaceDiff{
		Cwd: "/repo", Branch: "feat/round-four", IsRepo: true,
		Files: []protocol.DiffFile{{
			Path: "internal/ui/theme.go", Status: "modified", Added: 4, Removed: 1, Patch: round4DiffPatch,
		}},
	}
	m.mu.Unlock()
	if viewport.mobile {
		click(t, tt, "Inspector")
		waitUI(t, tt, func() bool {
			tt.Advance(100 * time.Millisecond)
			r, ok := tt.Find("Diff")
			return ok && r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 &&
				r.X+r.W <= viewport.width && r.Y+r.H <= viewport.height
		})
	}
	click(t, tt, "Diff")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Workspace diff") && textsHave(tt, "internal/ui/theme.go")
	})
	if expanded {
		click(t, tt, "Show")
		waitUI(t, tt, func() bool { return textsHave(tt, "@@ -10,6 +10,8 @@") })
	}
	saveShot(t, tt, dir, "round4-"+theme+"-"+viewport.name+"-diff-"+state+".png", int(viewport.width), int(viewport.height))
}

func round4OpenSession(t *testing.T, theme string, viewport round4Viewport) (*App, *shotMock, *ui.Tester) {
	t.Helper()
	a, m, tt := seedShotApp(t, viewport.width, viewport.height, viewport.mobile)
	if theme != a.currentScheme {
		a.applyTheme("", theme)
		tt.Frame()
	}
	if viewport.mobile {
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
	} else {
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	}
	return a, m, tt
}

func round4CardEvents() []protocol.Event {
	return []protocol.Event{
		{Seq: 820, SessionID: "s-1", Type: protocol.EventUserMessage, Text: "Review the latest visual changes."},
		{Seq: 821, SessionID: "s-1", Type: protocol.EventThinkingDone,
			Thinking: "I checked the typography, card density, and the available width on the phone layout. The remaining changes keep the summary quiet and the details bounded."},
		{Seq: 822, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "card-read", ToolName: "read",
			ToolArgs: []byte(`{"path":"internal/ui/theme.go","offset":120,"limit":80}`)},
		{Seq: 823, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "card-read", ToolName: "read",
			ToolResult: "Read 80 lines from the active theme implementation."},
		{Seq: 824, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "card-edit", ToolName: "edit",
			ToolArgs: []byte(`{"path":"internal/ui/chat.go","edits":2}`)},
		{Seq: 825, SessionID: "s-1", Type: protocol.EventToolEnd, ToolCallID: "card-edit", ToolName: "edit",
			ToolResult: "The targeted edit could not be applied.", IsError: true},
		{Seq: 826, SessionID: "s-1", Type: protocol.EventToolStart, ToolCallID: "card-bash", ToolName: "bash",
			ToolArgs: []byte(`{"command":"go test -count=1 ./internal/ui"}`)},
	}
}
