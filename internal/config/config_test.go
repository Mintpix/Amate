package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "amate", "config.json")
	s := OpenPath(path)

	h, _ := s.UpsertHost(HostConfig{Name: "nixos-box", URL: "http://192.168.1.10:7777", Token: "tok"})
	if h.ID == "" {
		t.Fatal("UpsertHost did not assign an ID")
	}
	_ = s.SetActiveHost(h.ID)
	_ = s.SetTheme("light")
	_ = s.SetFontSize(16)
	_ = s.SetPaneWidths(260, 400)

	s2 := OpenPath(path)
	act, ok := s2.ActiveHost()
	if !ok || act.URL != "http://192.168.1.10:7777" || act.Name != "nixos-box" || act.Token != "tok" {
		t.Fatalf("ActiveHost = %+v ok=%v", act, ok)
	}
	if s2.Theme() != ThemePaper {
		t.Fatalf("Theme = %q", s2.Theme())
	}
	if s2.FontSize() != 16 {
		t.Fatalf("FontSize = %v", s2.FontSize())
	}
	side, insp := s2.PaneWidths()
	if side != 260 || insp != 400 {
		t.Fatalf("PaneWidths = %v,%v", side, insp)
	}
}

func TestLegacyThemeKeysNormalizeWithoutError(t *testing.T) {
	cases := []struct {
		key  string
		want string
	}{
		{"dark", ThemeGraphite}, {"github-dark", ThemeGraphite},
		{"amber", ThemeGraphite}, {"gruvbox-dark", ThemeGraphite},
		{"dusk", ThemeMidnight}, {"catppuccin-mocha", ThemeMidnight}, {"tokyo-night", ThemeMidnight},
		{"light", ThemePaper}, {"github-light", ThemePaper},
		{"catppuccin-latte", ThemeLatte},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			data, err := json.Marshal(Config{Theme: tc.key})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			store := OpenPath(path)
			if got := store.Theme(); got != tc.want {
				t.Fatalf("loaded %q as %q, want %q", tc.key, got, tc.want)
			}
			if err := store.SetTheme(tc.key); err != nil {
				t.Fatalf("SetTheme(%q): %v", tc.key, err)
			}
			if got := OpenPath(path).Theme(); got != tc.want {
				t.Fatalf("persisted %q as %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestWorkspacesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: "/repo", Name: "amate"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: "/docs", Name: "docs"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "host:h1", Path: "/repo", Name: "remote"}))
	must(s.SetWorkspaceCollapsed("local", "/repo", true))
	ws := OpenPath(path).Workspaces()
	if len(ws) != 3 || ws[0].Path != "/repo" || !ws[0].Collapsed || ws[0].Name != "amate" {
		t.Fatalf("workspaces = %+v", ws)
	}
	must(s.RemoveWorkspace("local", "/repo"))
	if ws := OpenPath(path).Workspaces(); len(ws) != 2 || ws[0].Host != "local" || ws[0].Path != "/docs" {
		t.Fatalf("workspace removal = %+v", ws)
	}
}

func TestWorkspacePathIdentityDedupe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Windows identity ignores case/separators; the original path bytes
	// stay intact for future FSDirs requests.
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: `C:\Repo`, Name: "first"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: `c:/repo/`, Name: "second"}))
	must(s.SetWorkspaceCollapsed("local", `c:/REPO`, true))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: `C:\文档\项目 一`, Name: "unicode"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: `c:/文档/项目 一/`, Name: "unicode-dup"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: `C:\文档\项目 一 `, Name: "unicode-space"}))
	ws := OpenPath(path).Workspaces()
	if len(ws) != 3 || ws[0].Path != `C:\Repo` || !ws[0].Collapsed {
		t.Fatalf("windows dedupe = %+v", ws)
	}
	if ws[1].Path != `C:\文档\项目 一` || ws[1].Name != "unicode-dup" || ws[2].Name != "unicode-space" {
		t.Fatalf("windows unicode workspace identity = %+v", ws)
	}
	// Unix identity is case-sensitive and keeps trailing spaces distinct.
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: "/repo"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: "/Repo"}))
	must(s.AddWorkspace(WorkspaceConfig{Host: "local", Path: "/repo "}))
	ws = OpenPath(path).Workspaces()
	if len(ws) != 6 {
		t.Fatalf("unix distinct workspaces = %d, want 6: %+v", len(ws), ws)
	}
	must(s.RemoveWorkspace("local", `C:\REPO\`))
	if ws := OpenPath(path).Workspaces(); len(ws) != 5 {
		t.Fatalf("windows remove by identity = %+v", ws)
	}
}

func TestSettingsThemeAndAgentPrefsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	if s.ThemeName() != ThemeGraphite || s.Density() != "comfortable" || s.FontSize() != 14 {
		t.Fatalf("defaults = %s/%s/%v", s.ThemeName(), s.Density(), s.FontSize())
	}
	if a, m := s.AgentDefaults(); a != "pi" || m != "auto" {
		t.Fatalf("agent defaults = %s/%s", a, m)
	}
	if pi, agy := s.AgentPaths(); pi != "" || agy != "" {
		t.Fatalf("path defaults = %q/%q", pi, agy)
	}
	for _, bad := range []func() error{
		func() error { return s.SetTheme("no-such") },
		func() error { return s.SetDensity("cozy") },
		func() error { return s.SetDefaultAgent("unknown-agent") },
		func() error { return s.SetApprovalMode("sometimes") },
	} {
		if err := bad(); err == nil {
			t.Fatal("invalid setting accepted")
		}
	}
	if err := s.SetTheme(ThemeMidnight); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDensity("compact"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFontSize(30); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDefaultAgent("agy"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetApprovalMode("manual"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgentPaths(`C:\\bin\\pi.exe`, "/opt/agy"); err != nil {
		t.Fatal(err)
	}
	r := OpenPath(path)
	if r.ThemeName() != ThemeMidnight || r.Density() != "compact" || r.FontSize() != 18 {
		t.Fatalf("reloaded = %s/%s/%v", r.ThemeName(), r.Density(), r.FontSize())
	}
	if a, m := r.AgentDefaults(); a != "agy" || m != "manual" {
		t.Fatalf("reloaded defaults = %s/%s", a, m)
	}
	if pi, agy := r.AgentPaths(); pi != `C:\\bin\\pi.exe` || agy != "/opt/agy" {
		t.Fatalf("reloaded paths = %q/%q", pi, agy)
	}
}

func TestSidebarPrefsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	if !s.SidebarGrouped() || !s.ShowNeedsYou() {
		t.Fatal("sidebar defaults must be grouped + Needs you shown")
	}
	if err := s.SetSidebarGrouped(false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetShowNeedsYou(false); err != nil {
		t.Fatal(err)
	}
	if s2 := OpenPath(path); s2.SidebarGrouped() || s2.ShowNeedsYou() {
		t.Fatal("sidebar prefs did not persist")
	}
}

func TestStoreDefaults(t *testing.T) {
	s := OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if s.Theme() != ThemeGraphite {
		t.Fatalf("Theme default = %q", s.Theme())
	}
	if s.FontSize() != DefaultFontSize {
		t.Fatalf("FontSize default = %v", s.FontSize())
	}
	side, insp := s.PaneWidths()
	if side != DefaultSidebarWidth || insp != DefaultInspectorWidth {
		t.Fatalf("PaneWidths default = %v,%v", side, insp)
	}
	if _, ok := s.ActiveHost(); ok {
		t.Fatal("ActiveHost on empty store")
	}
}

func TestPaneLayoutRoundTripAndNormalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := OpenPath(path)
	want := PaneLayout{Split: "vertical", Ratio: 0.64, Slots: [2]string{"chat", "git"}, InspectorSide: "left"}
	if err := store.SetPaneLayout(want); err != nil {
		t.Fatal(err)
	}
	got := OpenPath(path).PaneLayout()
	if got != want {
		t.Fatalf("PaneLayout round trip = %+v, want %+v", got, want)
	}
	if err := store.SetPaneLayout(PaneLayout{Split: "horizontal", Ratio: 9, Slots: [2]string{"terminal", "files"}, InspectorSide: "right"}); err != nil {
		t.Fatal(err)
	}
	if got := store.PaneLayout(); got.Ratio != 0.75 {
		t.Fatalf("PaneLayout ratio = %v, want 0.75", got.Ratio)
	}
	invalid := (PaneLayout{Split: "diagonal", Ratio: float32(math.NaN()), Slots: [2]string{"chat", "chat"}, InspectorSide: "outside"}).Normalize()
	if invalid != DefaultPaneLayout() {
		t.Fatalf("invalid PaneLayout normalized to %+v", invalid)
	}
	if err := store.SetPaneWidths(280, 360); err != nil {
		t.Fatal(err)
	}
	if side, inspector := store.PaneWidths(); side != 280 || inspector != 360 {
		t.Fatalf("PaneWidths compatibility = %v,%v", side, inspector)
	}
}

func TestFontClamp(t *testing.T) {
	s := OpenPath(filepath.Join(t.TempDir(), "config.json"))
	_ = s.SetFontSize(9)
	if s.FontSize() != MinFontSize {
		t.Fatalf("clamp low = %v", s.FontSize())
	}
	_ = s.SetFontSize(30)
	if s.FontSize() != MaxFontSize {
		t.Fatalf("clamp high = %v", s.FontSize())
	}
	_ = s.SetFontSize(0)
	if s.FontSize() != DefaultFontSize {
		t.Fatalf("zero font = %v", s.FontSize())
	}
}

func TestUpsertAndDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	h1, _ := s.UpsertHost(HostConfig{URL: "http://a:7777"})
	h2, _ := s.UpsertHost(HostConfig{URL: "http://b:7777"})
	// Same URL with empty ID updates in place.
	h1b, _ := s.UpsertHost(HostConfig{URL: "http://a:7777", Name: "alpha"})
	if h1b.ID != h1.ID {
		t.Fatalf("re-upsert got new ID %q", h1b.ID)
	}
	if len(s.Hosts()) != 2 {
		t.Fatalf("hosts = %+v", s.Hosts())
	}
	_ = s.SetActiveHost(h1.ID)
	if ok, _ := s.DeleteHost(h1.ID); !ok {
		t.Fatal("DeleteHost h1")
	}
	if _, ok := s.ActiveHost(); ok {
		t.Fatal("active not cleared after delete")
	}
	if ok, _ := s.DeleteHost("nope"); ok {
		t.Fatal("DeleteHost unknown id reported change")
	}
	s2 := OpenPath(path)
	if len(s2.Hosts()) != 1 || s2.Hosts()[0].ID != h2.ID {
		t.Fatalf("hosts after reload = %+v", s2.Hosts())
	}
}

func TestPermissionsAndAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "amate", "config.json")
	s := OpenPath(path)
	_, _ = s.UpsertHost(HostConfig{Name: "x", URL: "http://h:1"})

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file not written: %v", err)
	}
	// POSIX permissions are only meaningful off Windows; the token-
	// holding file must still be written atomically there.
	if runtime.GOOS != "windows" {
		if fi.Mode().Perm() != 0600 {
			t.Fatalf("config perm = %o, want 600", fi.Mode().Perm())
		}
		di, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("config dir missing: %v", err)
		}
		if di.Mode().Perm() != 0700 {
			t.Fatalf("dir perm = %o, want 700", di.Mode().Perm())
		}
	}
	// JSON must be well-formed on disk.
	var cfg Config
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.Hosts) != 1 {
		t.Fatalf("on-disk config bad: %v %v", err, cfg)
	}
	// Consecutive replaces keep one valid file and no temp litter.
	_ = s.SetTheme("light")
	_ = s.SetFontSize(15)
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("dir litter: %v", entries)
	}
	s2 := OpenPath(path)
	if s2.Theme() != ThemePaper || s2.FontSize() != 15 {
		t.Fatalf("second save lost: theme=%q font=%v", s2.Theme(), s2.FontSize())
	}
}

func TestMemoryOnlyStore(t *testing.T) {
	s := &Store{} // no path: memory-only
	if s.Persisted() {
		t.Fatal("memory store claims persisted")
	}
	_, _ = s.UpsertHost(HostConfig{Name: "m", URL: "http://m:1"})
	if len(s.Hosts()) != 1 {
		t.Fatal("memory store lost hosts")
	}
}

func TestCorruptFileRecovers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.MkdirAll(dir, 0700)
	os.WriteFile(path, []byte("{not json"), 0600)
	s := OpenPath(path)
	if len(s.Hosts()) != 0 || s.Theme() != ThemeGraphite {
		t.Fatal("corrupt file did not recover to defaults")
	}
	if s.LoadError() == nil {
		t.Fatal("corrupt file did not set LoadError")
	}
	// A successful save clears writeErr and produces a clean file.
	if err := s.SetTheme("light"); err != nil {
		t.Fatalf("save after corrupt failed: %v", err)
	}
	if s.WriteError() != nil {
		t.Fatalf("save after corrupt failed: %v", s.WriteError())
	}
	if s2 := OpenPath(path); s2.Theme() != ThemePaper || s2.LoadError() != nil {
		t.Fatal("file not repaired after save")
	}
}

func TestUnwritablePathReportsError(t *testing.T) {
	dir := t.TempDir()
	// A directory where the file should be → write must fail.
	path := filepath.Join(dir, "config.json")
	os.Mkdir(path, 0700)
	s := OpenPath(path)
	if err := s.SetTheme("light"); err == nil {
		t.Fatal("write into a directory path reported success")
	}
	if s.WriteError() == nil {
		t.Fatal("WriteError not recorded")
	}
}

func TestMissingFileIsFresh(t *testing.T) {
	s := OpenPath(filepath.Join(t.TempDir(), "none", "config.json"))
	if s.LoadError() != nil {
		t.Fatalf("fresh install reported LoadError %v", s.LoadError())
	}
}

func TestPreferenceCenterFieldsPersistAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	if s.CodeFontSize() != DefaultCodeFontSize || !s.AutoScroll() ||
		!s.ShowProgress() || !s.ShowBranchStatus() || s.SendShortcut() != "enter" ||
		s.ExpandThinking() || s.ExpandTools() || s.ReduceMotion() {
		t.Fatal("unexpected fresh preference defaults")
	}
	if err := s.SetDensity("spacious"); err != nil {
		t.Fatalf("SetDensity(spacious): %v", err)
	}
	if err := s.SetCodeFontSize(30); err != nil || s.CodeFontSize() != MaxCodeFontSize {
		t.Fatalf("code font clamp = %v, %v", s.CodeFontSize(), err)
	}
	if err := s.SetCodeFontSize(4); err != nil || s.CodeFontSize() != MinCodeFontSize {
		t.Fatalf("code font low clamp = %v, %v", s.CodeFontSize(), err)
	}
	if err := s.SetCodeFontSize(16); err != nil {
		t.Fatal(err)
	}
	_ = s.SetReduceMotion(true)
	if err := s.SetSendShortcut("ctrl-enter"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSendShortcut("bogus"); err == nil {
		t.Fatal("accepted unknown send shortcut")
	}
	_ = s.SetAutoScroll(false)
	_ = s.SetExpandThinking(true)
	_ = s.SetExpandTools(true)
	_ = s.SetShowProgress(false)
	_ = s.SetShowBranchStatus(false)
	if err := s.SetCwdStrategy("custom"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCwdStrategy("bogus"); err == nil {
		t.Fatal("accepted unknown cwd strategy")
	}
	_ = s.SetCustomCwd("/work/custom")
	h, _ := s.UpsertHost(HostConfig{Name: "box", URL: "http://192.168.1.10:7777"})
	_ = s.SetActiveHost(h.ID)
	_ = s.AddWorkspace(WorkspaceConfig{Host: "endpoint:http://192.168.1.10:7777", Path: "/repo", Name: "repo"})
	_ = s.SetLastCwd("endpoint:http://192.168.1.10:7777", "/repo/sub")
	_ = s.SetLastCwd("endpoint:http://192.168.1.20:7777", "/other/proj")
	s2 := OpenPath(path)
	if s2.Density() != "spacious" || s2.CodeFontSize() != 16 || !s2.ReduceMotion() ||
		s2.SendShortcut() != "ctrl-enter" || s2.AutoScroll() || !s2.ExpandThinking() ||
		!s2.ExpandTools() || s2.ShowProgress() || s2.ShowBranchStatus() {
		t.Fatalf("preferences did not round-trip: %+v", s2.cfg)
	}
	strategy, custom := s2.CwdStrategy()
	if strategy != "custom" || custom != "/work/custom" {
		t.Fatalf("cwd prefs = %q %q", strategy, custom)
	}
	if got := s2.LastCwd("endpoint:http://192.168.1.10:7777"); got != "/repo/sub" {
		t.Fatalf("last cwd = %q", got)
	}
	if err := s2.ResetPreferences(); err != nil {
		t.Fatal(err)
	}
	s3 := OpenPath(path)
	if s3.Density() != "comfortable" || s3.CodeFontSize() != DefaultCodeFontSize ||
		s3.ReduceMotion() || s3.SendShortcut() != "enter" || !s3.AutoScroll() ||
		s3.ExpandThinking() || s3.ExpandTools() || !s3.ShowProgress() || !s3.ShowBranchStatus() {
		t.Fatalf("reset left preferences: %+v", s3.cfg)
	}
	if len(s3.Hosts()) != 1 || len(s3.Workspaces()) != 1 {
		t.Fatalf("reset dropped user data: hosts=%v ws=%v", s3.Hosts(), s3.Workspaces())
	}
	if active, ok := s3.ActiveHost(); !ok || active.ID != h.ID {
		t.Fatalf("reset dropped active host: %+v ok=%v", active, ok)
	}
	if got := s3.LastCwd("endpoint:http://192.168.1.10:7777"); got != "/repo/sub" {
		t.Fatalf("reset dropped last cwd: %q", got)
	}
	if got := s3.LastCwd("endpoint:http://192.168.1.20:7777"); got != "/other/proj" {
		t.Fatalf("reset dropped other host last cwd: %q", got)
	}
	pi, agy := s3.AgentPaths()
	if pi != "" || agy != "" {
		t.Fatalf("reset kept path overrides: %q %q", pi, agy)
	}
	_, _ = s3.DeleteHost(h.ID)
	if got := s3.LastCwd("endpoint:http://192.168.1.10:7777"); got != "" {
		t.Fatalf("DeleteHost kept last cwd: %q", got)
	}
	if got := s3.LastCwd("endpoint:http://192.168.1.20:7777"); got != "/other/proj" {
		t.Fatalf("DeleteHost dropped other host last cwd: %q", got)
	}
}

func TestReadSeqPersistsPerHostSessionAndSurvivesReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := OpenPath(path)
	if err := s.SetReadSeq("host:a", "s-1", 42); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReadSeq("host:b", "s-1", 7); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReadSeq("host:a", "s-2", 99); err != nil {
		t.Fatal(err)
	}
	s2 := OpenPath(path)
	if got := s2.ReadSeq("host:a", "s-1"); got != 42 {
		t.Fatalf("host:a/s-1 read seq = %d, want 42", got)
	}
	if got := s2.ReadSeq("host:b", "s-1"); got != 7 {
		t.Fatalf("host:b/s-1 read seq = %d, want 7", got)
	}
	if got := s2.ReadSeq("host:a", "s-2"); got != 99 {
		t.Fatalf("host:a/s-2 read seq = %d, want 99", got)
	}
	if err := s2.ResetPreferences(); err != nil {
		t.Fatal(err)
	}
	s3 := OpenPath(path)
	if got := s3.ReadSeq("host:a", "s-1"); got != 42 {
		t.Fatalf("reset dropped read seq: %d", got)
	}
	if err := s3.SetReadSeq("host:a", "s-1", 0); err != nil {
		t.Fatal(err)
	}
	if got := OpenPath(path).ReadSeq("host:a", "s-1"); got != 0 {
		t.Fatalf("cleared read seq = %d, want 0", got)
	}
}
