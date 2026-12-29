package ui

import (
	"path/filepath"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"
)

// First run follows the system preferred languages until the user
// explicitly picks a language, then the explicit choice wins.
func TestFirstLanguageFollowsSystemAndPersistsChoice(t *testing.T) {
	old := currentLanguage()
	t.Cleanup(func() { setUILanguage(old) })

	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	a := NewApp()
	a.SetPreferredLanguagesSource(func() []string { return []string{"fr-FR", "zh-Hans-CN"} })
	a.SetConfigStore(store)
	m := newMock()
	m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo", Agent: protocol.AgentPi,
		Status: protocol.StatusIdle}}
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })

	if got := currentLanguage(); got != LangChinese {
		t.Fatalf("first language = %q, want %q", got, LangChinese)
	}
	if store.Language() != "" {
		t.Fatalf("system-detected language was persisted: %q", store.Language())
	}
	if a.languageSel.Peek() != 1 {
		t.Fatalf("language selector = %d, want 1", a.languageSel.Peek())
	}

	a.openSettings(1)
	tt.Frame()
	click(t, tt, "English")
	waitUI(t, tt, func() bool {
		return currentLanguage() == LangEnglish && store.Language() == LangEnglish
	})
	if store.Language() != LangEnglish || config.OpenPath(path).Language() != LangEnglish {
		t.Fatalf("explicit English choice not persisted: %q", store.Language())
	}
}

// The desktop empty state surfaces workspaces and recent
// conversations as primary entry points.
func TestDesktopEmptyStateShowsWorkspacesAndRecentConversations(t *testing.T) {
	a, _, _, tt := seedWorkspaceApp(t)
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Recent conversations") && textsHave(tt, "Workspaces")
	})
	click(t, tt, "Start session in amate")
	waitUI(t, tt, func() bool { return a.newSessDlg.Peek() && a.cwdIn.Peek() == "/repo" })
	click(t, tt, "Cancel")
	waitUI(t, tt, func() bool { return !a.newSessDlg.Peek() })
	click(t, tt, "Open recent conversation: Repo one")
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
}

// Connections keeps rare server and external-app controls collapsed
// under Advanced, while settings search expands the block when it
// jumps to one of them.
func TestAdvancedSettingsCollapsedAndSearchExpands(t *testing.T) {
	a, _, _, _, tt := seedSettingsApp(t, nil)
	click(t, tt, "Settings")
	waitUI(t, tt, func() bool { return a.settingsOpen.Peek() })
	if textsHave(tt, "Server administration") {
		t.Fatal("advanced server administration should start collapsed")
	}
	scrollSettingsToLabel(t, tt, "Advanced")
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return !textsHave(tt, "Server administration") })

	a.openSettingsControl(0, "server-admin")
	waitUI(t, tt, func() bool {
		return a.advancedOpen.Peek() && textsHave(tt, "Server administration")
	})
}
