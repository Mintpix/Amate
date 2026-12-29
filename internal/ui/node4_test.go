package ui

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

func runNode4LayoutAction(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	click(t, tt, "Open command palette")
	focus(t, tt, "Search commands and settings")
	tt.Type(title)
	tt.Frame()
	click(t, tt, "Run: "+title)
}

func TestNode4LayoutCommandsPersistAndMovePanes(t *testing.T) {
	a, _, store, _, tt := seedSettingsApp(t, nil)
	click(t, tt, "Session: Repo one")

	runNode4LayoutAction(t, tt, "Split workspace horizontally")
	waitUI(t, tt, func() bool {
		return a.paneLayout.Peek().Split == "horizontal" && textsHave(tt, "Workspace split ratio")
	})
	if got := store.PaneLayout(); got.Split != "horizontal" || got.Slots != [2]string{"chat", "terminal"} {
		t.Fatalf("horizontal split did not persist: %+v", got)
	}

	a.openPane(paneGit)
	tt.Frame()
	runNode4LayoutAction(t, tt, "Move inspector into workspace split")
	waitUI(t, tt, func() bool {
		layout := a.paneLayout.Peek()
		return layout.Slots == [2]string{"chat", "git"} && a.inspector.Peek() == paneNone
	})
	runNode4LayoutAction(t, tt, "Swap workspace panes")
	waitUI(t, tt, func() bool {
		return a.paneLayout.Peek().Slots == [2]string{"git", "chat"}
	})
	runNode4LayoutAction(t, tt, "Move primary workspace pane to inspector")
	waitUI(t, tt, func() bool {
		return a.inspector.Peek() == paneGit && a.paneLayout.Peek().Slots == [2]string{"terminal", "chat"}
	})
	runNode4LayoutAction(t, tt, "Move inspector left")
	waitUI(t, tt, func() bool { return a.paneLayout.Peek().InspectorSide == "left" })
	if got := store.PaneLayout(); got.InspectorSide != "left" {
		t.Fatalf("inspector side did not persist: %+v", got)
	}
}

func TestNode4LayoutNarrowResizeAndStartupRestore(t *testing.T) {
	a, _, store, path, tt := seedSettingsApp(t, nil)
	click(t, tt, "Session: Repo one")
	layout := config.PaneLayout{
		Split: "horizontal", Ratio: 0.62, Slots: [2]string{"chat", "terminal"}, InspectorSide: "left",
	}
	a.setPaneLayout(layout)
	layout = layout.Normalize()
	waitUI(t, tt, func() bool {
		return store.PaneLayout() == layout && textsHave(tt, "Workspace split ratio") && textsHave(tt, "Workspace Shell")
	})

	tt.Resize(390, 600)
	tt.Frame()
	if _, ok := tt.Find("Workspace split ratio"); ok {
		t.Fatal("phone rendered the saved wide split")
	}
	if got := a.paneLayout.Peek(); got != layout {
		t.Fatalf("narrow resize overwrote in-memory layout: %+v", got)
	}
	if got := store.PaneLayout(); got != layout {
		t.Fatalf("narrow resize overwrote persisted layout: %+v", got)
	}
	if _, ok := tt.Find("Inspector"); !ok {
		t.Fatalf("phone inspector entry missing: %q", tt.Texts())
	}

	tt.Resize(1280, 800)
	tt.Frame()
	if _, ok := tt.Find("Workspace split ratio"); !ok {
		t.Fatalf("wide split did not return after resize: %q", tt.Texts())
	}

	restored := NewApp()
	restored.SetConfigStore(config.OpenPath(filepath.Clean(path)))
	if got := restored.currentPaneLayout(); got != layout {
		t.Fatalf("startup layout = %+v, want %+v", got, layout)
	}
	restored.Close()
}

func TestNode4GitGraphBoundsLanesAndFilters(t *testing.T) {
	commits := []protocol.GitLogEntry{
		{Hash: "c3", ShortHash: "c3", Parents: []string{"c2", "side1"}, Subject: "merge branch", Author: "Ao", Refs: []string{"main"}, Date: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)},
		{Hash: "c2", ShortHash: "c2", Parents: []string{"c1"}, Subject: "feature work", Author: "Bo", Date: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)},
		{Hash: "side1", ShortHash: "side1", Parents: []string{"c1"}, Subject: "side fix", Author: "Ao", Date: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)},
		{Hash: "c1", ShortHash: "c1", Subject: "root", Author: "Ao", Date: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)},
	}
	rows := projectGitGraph(commits)
	if len(rows) != 4 || rows[0].Lane != 0 || len(rows[0].ParentLanes) != 2 || rows[0].ParentLanes[0] != 0 || rows[0].ParentLanes[1] != 1 {
		t.Fatalf("merge graph rows = %+v", rows)
	}
	if rows[2].Lane != 1 || rows[3].Lane != 0 {
		t.Fatalf("side branch lanes = %+v", rows)
	}
	if glyphs := gitGraphGlyphs(rows[0]); glyphs != "●╲" {
		t.Fatalf("merge glyphs = %q", glyphs)
	}
	for _, row := range rows {
		if row.Lane < 0 || row.Lane >= gitGraphMaxLanes || row.LaneCount > gitGraphMaxLanes {
			t.Fatalf("row exceeds graph lane bound: %+v", row)
		}
	}

	many := make([]protocol.GitLogEntry, gitLogMaxRows+25)
	for i := range many {
		hash := fmt.Sprintf("h%03d", i)
		parents := []string{}
		if i+1 < len(many) {
			parents = []string{fmt.Sprintf("h%03d", i+1)}
		}
		many[i] = protocol.GitLogEntry{Hash: hash, ShortHash: hash, Subject: "commit", Parents: parents}
	}
	bounded := projectGitGraph(many)
	if len(bounded) != gitLogMaxRows {
		t.Fatalf("graph rows = %d, want %d", len(bounded), gitLogMaxRows)
	}
	for _, row := range bounded {
		if row.LaneCount > gitGraphMaxLanes || len(row.ParentLanes) > gitGraphMaxLanes || len([]rune(gitGraphGlyphs(row))) > gitGraphMaxLanes {
			t.Fatalf("wide graph exceeded lane cap: %+v", row)
		}
	}

	for _, test := range []struct {
		query string
		want  []string
	}{
		{"c2", []string{"c2"}},
		{"FEATURE", []string{"c2"}},
		{"ao", []string{"c3", "side1", "c1"}},
		{"2026-12-27", []string{"side1"}},
		{"main", []string{"c3"}},
		{"missing", nil},
	} {
		filtered := filterGitLog(commits, test.query)
		if len(filtered) != len(test.want) {
			t.Fatalf("filter %q = %+v, want %v", test.query, filtered, test.want)
		}
		for i := range test.want {
			if filtered[i].Hash != test.want[i] {
				t.Fatalf("filter %q[%d] = %q, want %q", test.query, i, filtered[i].Hash, test.want[i])
			}
		}
	}
	if nextGitLogLimit(30) != 60 || nextGitLogLimit(490) != 500 {
		t.Fatalf("unexpected log paging limits: %d %d", nextGitLogLimit(30), nextGitLogLimit(490))
	}
	cc := make([]protocol.GitLogEntry, gitGraphMaxLanes+5)
	for i := range cc {
		cc[i] = protocol.GitLogEntry{Hash: fmt.Sprintf("cc%d", i), Parents: []string{fmt.Sprintf("other%d", i)}}
	}
	for _, row := range projectGitGraph(cc) {
		if row.Lane < 0 || row.Lane >= gitGraphMaxLanes || row.LaneCount > gitGraphMaxLanes || len([]rune(gitGraphGlyphs(row))) > gitGraphMaxLanes {
			t.Fatalf("concurrent graph exceeded lane cap: %+v", row)
		}
	}
}

func TestNode4GitHistoryFilterAndIncrementalLoad(t *testing.T) {
	a, m := seedApp(t)
	commits := make([]protocol.GitLogEntry, 65)
	for i := range commits {
		parents := []string{}
		if i+1 < len(commits) {
			parents = []string{fmt.Sprintf("hash%02d", i+1)}
		}
		subject := "commit " + fmt.Sprint(i)
		if i == 42 {
			subject = "special commit"
		}
		commits[i] = protocol.GitLogEntry{Hash: fmt.Sprintf("hash%02d", i), ShortHash: fmt.Sprintf("h%02d", i), Parents: parents, Subject: subject, Author: "mp", Date: time.Unix(1700000000-int64(i)*60, 0).UTC()}
	}
	m.mu.Lock()
	m.gitLog = protocol.GitLogResponse{IsRepo: true, Commits: commits}
	m.mu.Unlock()
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	waitUI(t, tt, func() bool { return textsHave(tt, "History") })
	click(t, tt, "History")
	waitUI(t, tt, func() bool { return textsHave(tt, "h00 commit 0") && textsHave(tt, "Load more commits") })
	if !textsHave(tt, "●") {
		t.Fatalf("graph glyph missing: %v", tt.Texts())
	}
	click(t, tt, "Load more commits")
	waitUI(t, tt, func() bool { return textsHave(tt, "h59 commit 59") })
	m.mu.Lock()
	limits := append([]int(nil), m.gitLogLimits...)
	m.mu.Unlock()
	if len(limits) < 2 || limits[0] != 30 || limits[1] != 60 {
		t.Fatalf("GitLog limits = %v, want [30 60]", limits)
	}
	focus(t, tt, "Filter commits by subject, hash, ref, author, or date")
	tt.Type("special")
	tt.Frame()
	if !textsHave(tt, "h42 special commit") || textsHave(tt, "h00 commit 0") {
		t.Fatalf("filtered history wrong: %v", tt.Texts())
	}
	click(t, tt, "Open commit h42")
	waitUI(t, tt, func() bool { return textsHave(tt, "main.go") })
	if textsHave(tt, "h00 commit 0") {
		t.Fatal("filter did not keep commit list narrowed")
	}
	_ = m
}
