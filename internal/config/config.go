// Package config persists the client's settings and saved LAN hosts.
//
// The store is pure Go and portable: Linux, macOS, Windows, Android
// and iOS all work through os.UserConfigDir with an atomic-write file
// under <config>/amate/config.json. When the platform has no config
// dir (or writes fail), the store degrades to memory-only so the app
// still runs and simply forgets its settings on exit.
//
// Permissions: the amate directory is 0700 and the file 0600 — the
// file holds bearer tokens. Writes are atomic: temp file in the same
// directory, write+close, then rename — a failed write leaves the old
// file untouched and is reported to the caller.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"amate/internal/hostpath"
)

// SSHHostRecord is a discovered OpenSSH host metadata entry. It is intentionally
// separate from HostConfig and never persists credentials or key paths.
type SSHHostRecord struct {
	Alias          string `json:"alias"`
	HostName       string `json:"host_name,omitempty"`
	User           string `json:"user,omitempty"`
	Port           string `json:"port,omitempty"`
	Source         string `json:"source,omitempty"`
	LastDiscovered string `json:"last_discovered,omitempty"`
}

// HostConfig is one saved LAN daemon endpoint.
type HostConfig struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
	// LastDiscovery is display-only metadata for the last explicit SSH
	// metadata discovery that prefilled this host; it is never used as auth.
	LastDiscovery *SSHHostRecord `json:"last_discovery,omitempty"`
}

// WorkspaceConfig is one sidebar workspace folder: a host path the
// user added through the directory browser, plus its collapse state.
type WorkspaceConfig struct {
	Host      string `json:"host,omitempty"` // stable host key: "local", "host:h1", "url:host:port"
	Path      string `json:"path"`
	Name      string `json:"name,omitempty"`
	Collapsed bool   `json:"collapsed,omitempty"`
	Pinned    bool   `json:"pinned,omitempty"`
}

// PaneLayout stores the optional two-surface workspace split. Slots use
// stable names so saved layouts survive changes to the UI implementation.
type PaneLayout struct {
	Split         string    `json:"split,omitempty"`
	Ratio         float32   `json:"ratio,omitempty"`
	Slots         [2]string `json:"slots,omitempty"`
	InspectorSide string    `json:"inspector_side,omitempty"`
}

// DefaultPaneLayout returns the unsplit, right-inspector layout.
func DefaultPaneLayout() PaneLayout {
	return PaneLayout{Split: "none", Ratio: 0.5, Slots: [2]string{"chat", "terminal"}, InspectorSide: "right"}
}

// Normalize clamps saved layout values to the supported set.
func (p PaneLayout) Normalize() PaneLayout {
	defaults := DefaultPaneLayout()
	switch p.Split {
	case "", "none":
		p.Split = "none"
	case "horizontal", "vertical":
	default:
		p.Split = "none"
	}
	if p.Ratio == 0 {
		p.Ratio = defaults.Ratio
	} else if math.IsNaN(float64(p.Ratio)) || math.IsInf(float64(p.Ratio), 0) {
		p.Ratio = defaults.Ratio
	} else {
		p.Ratio = max(float32(0.25), min(float32(0.75), p.Ratio))
	}
	validSlot := func(slot string) bool {
		switch slot {
		case "chat", "terminal", "files", "git", "diff", "brief", "pty":
			return true
		default:
			return false
		}
	}
	if !validSlot(p.Slots[0]) || !validSlot(p.Slots[1]) || p.Slots[0] == p.Slots[1] {
		p.Slots = defaults.Slots
	}
	switch p.InspectorSide {
	case "", "right":
		p.InspectorSide = "right"
	case "left":
	default:
		p.InspectorSide = "right"
	}
	return p
}

// ProxyModeNormalized returns the supported outbound proxy mode.
func ProxyModeNormalized(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "none":
		return "none"
	case "manual":
		return "manual"
	default:
		return "system"
	}
}

// ValidateProxy validates and normalizes outbound proxy settings without
// echoing secret material in errors.
func ValidateProxy(mode, rawURL string) (string, string, error) {
	mode = ProxyModeNormalized(mode)
	rawURL = strings.TrimSpace(rawURL)
	if mode != "manual" {
		return mode, "", nil
	}
	if rawURL == "" {
		return mode, "", errors.New("manual proxy requires a URL")
	}
	if len(rawURL) > 2048 || strings.ContainsAny(rawURL, "\x00\r\n\t") {
		return mode, "", errors.New("proxy URL is invalid")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return mode, "", errors.New("proxy URL is invalid")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "socks5" {
		return mode, "", errors.New("proxy URL must use http, https, or socks5")
	}
	if u.Hostname() == "" || u.User != nil {
		return mode, "", errors.New("proxy URL must contain a host and no credentials")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return mode, "", errors.New("proxy URL must not contain a path, query, or fragment")
	}
	return mode, rawURL, nil
}

// EditorConfig is one external editor command configured by the user.
// The path replaces {path} in Command, or is appended when absent.
type EditorConfig struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// Config is everything the client persists between runs.
type Config struct {
	Hosts             []HostConfig      `json:"hosts,omitempty"`
	Workspaces        []WorkspaceConfig `json:"workspaces,omitempty"`
	ActiveHostID      string            `json:"active_host_id,omitempty"`
	Theme             string            `json:"theme,omitempty"`    // legacy "dark"/"light" or a scheme key
	Language          string            `json:"language,omitempty"` // en | zh-CN
	Density           string            `json:"density,omitempty"`  // compact | comfortable | spacious
	FontSize          float32           `json:"font_size,omitempty"`
	CodeFontSize      float32           `json:"code_font_size,omitempty"`
	ReduceMotion      bool              `json:"reduce_motion,omitempty"`
	SidebarWidth      float32           `json:"sidebar_width,omitempty"`
	InspectorWidth    float32           `json:"inspector_width,omitempty"`
	PaneLayout        PaneLayout        `json:"pane_layout,omitzero"`
	SidebarFlat       bool              `json:"sidebar_flat,omitempty"`
	HideNeedsYou      bool              `json:"hide_needs_you,omitempty"`
	HideNotifications bool              `json:"hide_notifications,omitempty"`
	HideBranches      bool              `json:"hide_branch_status,omitempty"`
	DefaultAgent      string            `json:"default_agent,omitempty"` // pi | agy
	ApprovalMode      string            `json:"approval_mode,omitempty"` // auto | manual
	PiPath            string            `json:"pi_path,omitempty"`
	AgyPath           string            `json:"agy_path,omitempty"`
	SendShortcut      string            `json:"send_shortcut,omitempty"` // enter | ctrl-enter
	DisableAutoScroll bool              `json:"disable_auto_scroll,omitempty"`
	ExpandThinking    bool              `json:"expand_thinking,omitempty"`
	ExpandTools       bool              `json:"expand_tools,omitempty"`
	HideProgress      bool              `json:"hide_progress,omitempty"`
	CwdStrategy       string            `json:"cwd_strategy,omitempty"` // home | last | custom
	CustomCwd         string            `json:"custom_cwd,omitempty"`
	LastCwds          map[string]string `json:"last_cwds,omitempty"`
	// LastSessions remembers the selected conversation per host so a
	// restart reopens where the user left off.
	LastSessions map[string]string `json:"last_sessions,omitempty"`
	// Drafts keeps unsent composer text per host+conversation key
	// (hostKey + "\x00" + session ID) across restarts and crashes.
	Drafts map[string]string `json:"drafts,omitempty"`
	// ReadSeqs remembers the last visible event seq per host+conversation
	// (hostKey + "\x00" + session ID) so reopening restores reading
	// position instead of always jumping to the newest message.
	ReadSeqs          map[string]int64 `json:"read_seqs,omitempty"`
	DisableAutoUpdate bool             `json:"disable_auto_update_check,omitempty"`

	TerminalShell          string            `json:"terminal_shell,omitempty"`
	TerminalFontFamily     string            `json:"terminal_font_family,omitempty"`
	OptionAsMeta           bool              `json:"option_as_meta,omitempty"`
	CopyOnSelect           bool              `json:"copy_on_select,omitempty"`
	Editors                []EditorConfig    `json:"editors,omitempty"`
	FileManagerOpen        string            `json:"file_manager_open,omitempty"`
	FileManagerReveal      string            `json:"file_manager_reveal,omitempty"`
	Keybindings            map[string]string `json:"keybindings,omitempty"`
	OpenAtLogin            bool              `json:"open_at_login,omitempty"`
	KeepServerRunning      bool              `json:"keep_server_running,omitempty"`
	ProxyMode              string            `json:"proxy_mode,omitempty"` // system | none | manual
	ProxyURL               string            `json:"proxy_url,omitempty"`  // manual http/https/socks5 endpoint
	SSHHosts               []SSHHostRecord   `json:"ssh_hosts,omitempty"`
	KeepAwake              bool              `json:"keep_awake,omitempty"`
	AppLockEnabled         bool              `json:"app_lock_enabled,omitempty"`
	AutoLockMinutes        int               `json:"auto_lock_minutes,omitempty"`
	PrivacyOnBackground    bool              `json:"privacy_on_background,omitempty"`
	PrivacyDefaultsApplied bool              `json:"privacy_defaults_applied,omitempty"`
}

// Canonical theme scheme keys. Older persisted keys are normalized
// through legacyThemeKeys so existing profiles keep their palette.
const (
	ThemeGraphite = "graphite"
	ThemeMidnight = "midnight"
	ThemeDusk     = "dusk"  // legacy alias for ThemeMidnight
	ThemeAmber    = "amber" // legacy alias for ThemeGraphite
	ThemePaper    = "paper"
	ThemeLatte    = "latte"
)

var legacyThemeKeys = map[string]string{
	"dark":             ThemeGraphite,
	"github-dark":      ThemeGraphite,
	"tokyo-night":      ThemeMidnight,
	"dusk":             ThemeMidnight,
	"catppuccin-mocha": ThemeMidnight,
	"amber":            ThemeGraphite,
	"gruvbox-dark":     ThemeGraphite,
	"catppuccin-latte": ThemeLatte,
	"light":            ThemePaper,
	"github-light":     ThemePaper,
}

func canonicalTheme(theme string) string {
	if mapped, ok := legacyThemeKeys[theme]; ok {
		return mapped
	}
	switch theme {
	case ThemeGraphite, ThemeMidnight, ThemePaper, ThemeLatte:
		return theme
	}
	return ThemeGraphite
}

// Defaults and clamps shared with the UI.
const (
	DefaultFontSize       = float32(14)
	MinFontSize           = float32(12)
	MaxFontSize           = float32(18)
	DefaultCodeFontSize   = float32(13)
	MinCodeFontSize       = float32(10)
	MaxCodeFontSize       = float32(22)
	DefaultSidebarWidth   = float32(240)
	DefaultInspectorWidth = float32(320)
)

// Store owns the config file. All mutating methods clone the config,
// apply the change to the clone, write it atomically, and only then
// replace the in-memory state — a failed write returns an error and
// changes nothing on disk. Every method is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	path    string // empty means memory-only
	cfg     Config
	loadErr error // non-nil when the file could not be read/parsed
	lastErr error // non-nil after the last failed mutation
}

// Open loads (or creates) the store at the default location
// <UserConfigDir>/amate/config.json. When the platform gives no config
// dir the store runs memory-only — never an error.
func Open() *Store {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return &Store{}
	}
	return OpenPath(filepath.Join(dir, "amate", "config.json"))
}

// OpenPath loads the store at an explicit path; used by tests so they
// never touch the real user config dir. A missing file is a fresh
// config; an unreadable or corrupt one leaves LoadError set and the
// in-memory config at defaults — it is NOT overwritten until a real
// mutation succeeds.
func OpenPath(path string) *Store {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// fresh install
	case err != nil:
		s.loadErr = fmt.Errorf("read config: %w", err)
	case len(data) > 0:
		var cfg Config
		if jerr := json.Unmarshal(data, &cfg); jerr != nil {
			s.loadErr = fmt.Errorf("parse config: %w", jerr)
		} else {
			s.cfg = cfg
		}
	}
	return s
}

// LoadError reports why the on-disk config could not be used
// (unreadable or corrupt). A fresh install returns nil.
func (s *Store) LoadError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

// WriteError reports the last failed mutation, or nil.
func (s *Store) WriteError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// cloneConfig deep-copies the slice fields so mutations never share
// backing arrays with a Snapshot or the live store.
func cloneConfig(cfg Config) Config {
	out := cfg
	out.Hosts = append([]HostConfig(nil), cfg.Hosts...)
	out.Workspaces = append([]WorkspaceConfig(nil), cfg.Workspaces...)
	out.LastCwds = maps.Clone(cfg.LastCwds)
	out.LastSessions = maps.Clone(cfg.LastSessions)
	out.Drafts = maps.Clone(cfg.Drafts)
	out.ReadSeqs = maps.Clone(cfg.ReadSeqs)
	out.Editors = append([]EditorConfig(nil), cfg.Editors...)
	out.Keybindings = maps.Clone(cfg.Keybindings)
	return out
}

// Snapshot returns a copy of the whole config.
func (s *Store) Snapshot() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(s.cfg)
}

// update clones the config, lets fn mutate the clone, then writes it
// atomically and commits it on success only. Memory-only stores just
// apply the mutation.
func (s *Store) update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cfg)
	fn(&next)
	if s.path == "" {
		s.cfg = next
		return nil
	}
	if err := writeAtomic(s.path, &next); err != nil {
		s.lastErr = err
		return err
	}
	s.cfg = next
	s.lastErr = nil
	return nil
}

// writeAtomic writes cfg to path via a sibling temp file + rename.
func writeAtomic(path string, cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// upsertLocked inserts or replaces a host inside a Config clone
// (matched by ID, or by URL when ID is empty — a new ID is then
// assigned). Returns the stored host.
func upsertLocked(cfg *Config, h HostConfig) HostConfig {
	for i, old := range cfg.Hosts {
		if (h.ID != "" && old.ID == h.ID) || (h.ID == "" && old.URL == h.URL) {
			if h.ID == "" {
				h.ID = old.ID
			}
			cfg.Hosts[i] = h
			return h
		}
	}
	if h.ID == "" {
		h.ID = nextHostID(cfg.Hosts)
	}
	cfg.Hosts = append(cfg.Hosts, h)
	return h
}

// UpsertHost inserts or replaces a host and saves. Returns the stored
// host (with its assigned ID) or an error when the write failed.
func (s *Store) UpsertHost(h HostConfig) (HostConfig, error) {
	var stored HostConfig
	err := s.update(func(c *Config) { stored = upsertLocked(c, h) })
	if err != nil {
		return HostConfig{}, err
	}
	return stored, nil
}

// UpsertAndActivate inserts/replaces a host AND marks it active in a
// single atomic write — the add-and-connect path uses this so a host
// is never half-saved.
func (s *Store) UpsertAndActivate(h HostConfig) (HostConfig, error) {
	var stored HostConfig
	err := s.update(func(c *Config) {
		stored = upsertLocked(c, h)
		c.ActiveHostID = stored.ID
	})
	if err != nil {
		return HostConfig{}, err
	}
	return stored, nil
}

// nextHostID picks a small unused id like "h3".
func nextHostID(hosts []HostConfig) string {
	for i := 1; ; i++ {
		id := "h" + strconv.Itoa(i)
		used := false
		for _, h := range hosts {
			if h.ID == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
	}
}

// DeleteHost removes a host by ID; a deleted active host clears the
// active selection. Reports whether a host existed and any write error.
func (s *Store) DeleteHost(id string) (bool, error) {
	found := false
	err := s.update(func(c *Config) {
		for i, h := range c.Hosts {
			if h.ID == id {
				c.Hosts = append(c.Hosts[:i], c.Hosts[i+1:]...)
				if c.ActiveHostID == id {
					c.ActiveHostID = ""
				}
				if key := hostKeyForURL(h.URL); key != "" {
					delete(c.LastCwds, key)
				}
				found = true
				return
			}
		}
	})
	return found, err
}

// Hosts returns the saved hosts in stable order (by name, then URL).
func (s *Store) Hosts() []HostConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts := append([]HostConfig(nil), s.cfg.Hosts...)
	sort.SliceStable(hosts, func(i, j int) bool {
		if hosts[i].Name != hosts[j].Name {
			return hosts[i].Name < hosts[j].Name
		}
		return hosts[i].URL < hosts[j].URL
	})
	return hosts
}

// ActiveHost returns the selected host, or false when none is saved
// or the selection points at a deleted host.
func (s *Store) ActiveHost() (HostConfig, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.cfg.Hosts {
		if h.ID == s.cfg.ActiveHostID {
			return h, true
		}
	}
	return HostConfig{}, false
}

// SetActiveHost selects the active host by ID ("" clears). Writing
// the ID already selected is a true no-op — no disk churn on startup
// re-connects.
func (s *Store) SetActiveHost(id string) error {
	s.mu.Lock()
	same := s.cfg.ActiveHostID == id
	s.mu.Unlock()
	if same {
		return nil
	}
	return s.update(func(c *Config) { c.ActiveHostID = id })
}

// Theme returns the normalized scheme key for the current theme.
func (s *Store) Theme() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return canonicalTheme(s.cfg.Theme)
}

// ThemeName returns the canonical scheme key for the current theme.
func (s *Store) ThemeName() string { return s.Theme() }

// SetTheme persists a theme scheme key. Older keys remain accepted so
// existing profiles can be saved without losing their appearance.
func (s *Store) SetTheme(theme string) error {
	canonical, ok := legacyThemeKeys[theme]
	if !ok {
		switch theme {
		case ThemeGraphite, ThemeMidnight, ThemePaper, ThemeLatte:
			canonical = theme
		default:
			return fmt.Errorf("unknown theme %q", theme)
		}
	}
	return s.update(func(c *Config) { c.Theme = canonical })
}

// Density returns "compact", "comfortable" (the default) or "spacious".
func (s *Store) Density() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.cfg.Density {
	case "compact", "spacious":
		return s.cfg.Density
	}
	return "comfortable"
}

// SetDensity persists a density choice.
func (s *Store) SetDensity(density string) error {
	if density != "compact" && density != "comfortable" && density != "spacious" {
		return fmt.Errorf("unknown density %q", density)
	}
	return s.update(func(c *Config) { c.Density = density })
}

// AgentDefaults returns the persisted default agent kind and approval
// mode, normalized to valid values.
func (s *Store) AgentDefaults() (agent, approval string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, approval = s.cfg.DefaultAgent, s.cfg.ApprovalMode
	if agent != "agy" {
		agent = "pi"
	}
	if approval != "manual" {
		approval = "auto"
	}
	return agent, approval
}

// SetDefaultAgent persists the default agent kind ("pi" or "agy").
func (s *Store) SetDefaultAgent(agent string) error {
	if agent != "pi" && agent != "agy" {
		return fmt.Errorf("unknown agent %q", agent)
	}
	return s.update(func(c *Config) { c.DefaultAgent = agent })
}

// SetApprovalMode persists the default approval mode ("auto" or "manual").
func (s *Store) SetApprovalMode(mode string) error {
	if mode != "auto" && mode != "manual" {
		return fmt.Errorf("unknown approval mode %q", mode)
	}
	return s.update(func(c *Config) { c.ApprovalMode = mode })
}

// AgentPaths returns the persisted pi/agy executable overrides.
func (s *Store) AgentPaths() (pi, agy string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.PiPath, s.cfg.AgyPath
}

// SetAgentPaths persists executable overrides for pi and agy.
func (s *Store) SetAgentPaths(pi, agy string) error {
	return s.update(func(c *Config) {
		c.PiPath = pi
		c.AgyPath = agy
	})
}

// FontSize returns the persisted size clamped to 12..18, or 14.
func (s *Store) FontSize() float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clampFont(s.cfg.FontSize)
}

// SetFontSize persists a font size clamped to 12..18.
func (s *Store) SetFontSize(v float32) error {
	return s.update(func(c *Config) { c.FontSize = clampFont(v) })
}

func clampFont(v float32) float32 {
	if v <= 0 {
		return DefaultFontSize
	}
	if v < MinFontSize {
		return MinFontSize
	}
	if v > MaxFontSize {
		return MaxFontSize
	}
	return v
}

// CodeFontSize returns the persisted terminal/code font size clamped
// to 10..22 DIPs, or 13.
func (s *Store) CodeFontSize() float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clampCodeFont(s.cfg.CodeFontSize)
}

// SetCodeFontSize persists a terminal/code font size.
func (s *Store) SetCodeFontSize(v float32) error {
	return s.update(func(c *Config) { c.CodeFontSize = clampCodeFont(v) })
}

func clampCodeFont(v float32) float32 {
	if v <= 0 {
		return DefaultCodeFontSize
	}
	if v < MinCodeFontSize {
		return MinCodeFontSize
	}
	if v > MaxCodeFontSize {
		return MaxCodeFontSize
	}
	return v
}

// ReduceMotion reports the explicit reduced-motion preference.
func (s *Store) ReduceMotion() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.ReduceMotion
}

// SetReduceMotion persists the reduced-motion preference.
func (s *Store) SetReduceMotion(v bool) error {
	return s.update(func(c *Config) { c.ReduceMotion = v })
}

// SendShortcut returns "enter" (default) or "ctrl-enter".
func (s *Store) SendShortcut() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.SendShortcut == "ctrl-enter" {
		return "ctrl-enter"
	}
	return "enter"
}

// SetSendShortcut persists the composer send shortcut mode.
func (s *Store) SetSendShortcut(v string) error {
	if v != "enter" && v != "ctrl-enter" {
		return fmt.Errorf("unknown send shortcut %q", v)
	}
	return s.update(func(c *Config) { c.SendShortcut = v })
}

// AutoScroll reports whether the chat follows new output (default true).
func (s *Store) AutoScroll() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.DisableAutoScroll
}

// SetAutoScroll persists the auto-scroll preference.
func (s *Store) SetAutoScroll(v bool) error {
	return s.update(func(c *Config) { c.DisableAutoScroll = !v })
}

// ExpandThinking reports whether new thinking cards start expanded.
func (s *Store) ExpandThinking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.ExpandThinking
}

// SetExpandThinking persists the thinking-card default.
func (s *Store) SetExpandThinking(v bool) error {
	return s.update(func(c *Config) { c.ExpandThinking = v })
}

// ExpandTools reports whether new tool cards start expanded.
func (s *Store) ExpandTools() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.ExpandTools
}

// SetExpandTools persists the tool-card default.
func (s *Store) SetExpandTools(v bool) error {
	return s.update(func(c *Config) { c.ExpandTools = v })
}

// ShowProgress reports whether the live progress strip is shown (default true).
func (s *Store) ShowProgress() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.HideProgress
}

// SetShowProgress persists the live-progress preference.
func (s *Store) SetShowProgress(v bool) error {
	return s.update(func(c *Config) { c.HideProgress = !v })
}

// ShowBranchStatus reports whether sidebar branch/status badges show (default true).
func (s *Store) ShowBranchStatus() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.HideBranches
}

// SetShowBranchStatus persists the sidebar badge preference.
func (s *Store) SetShowBranchStatus(v bool) error {
	return s.update(func(c *Config) { c.HideBranches = !v })
}

// CwdStrategy returns "home" (default), "last" or "custom" and the
// configured custom directory.
func (s *Store) CwdStrategy() (strategy, custom string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.cfg.CwdStrategy {
	case "last", "custom":
		strategy = s.cfg.CwdStrategy
	default:
		strategy = "home"
	}
	return strategy, s.cfg.CustomCwd
}

// SetCwdStrategy persists the new-session working directory policy.
func (s *Store) SetCwdStrategy(strategy string) error {
	if strategy != "home" && strategy != "last" && strategy != "custom" {
		return fmt.Errorf("unknown cwd strategy %q", strategy)
	}
	return s.update(func(c *Config) { c.CwdStrategy = strategy })
}

// SetCustomCwd persists the custom new-session directory.
func (s *Store) SetCustomCwd(path string) error {
	return s.update(func(c *Config) { c.CustomCwd = path })
}

// Language returns the persisted interface language ("en" or "zh-CN"),
// or "" when the user has not chosen one yet so first run can follow the
// system preferred languages.
func (s *Store) Language() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Language == "zh-CN" {
		return "zh-CN"
	}
	if s.cfg.Language == "en" {
		return "en"
	}
	return ""
}

// HasLanguage reports whether the interface language was explicitly saved.
func (s *Store) HasLanguage() bool { return s.Language() != "" }

// SetLanguage persists the interface language.
func (s *Store) SetLanguage(v string) error {
	if v != "en" && v != "zh-CN" {
		return fmt.Errorf("unknown language %q", v)
	}
	return s.update(func(c *Config) { c.Language = v })
}

// TerminalPreferences returns the configured shell override and font
// family, plus whether Option acts as Meta in the terminal.
func (s *Store) TerminalPreferences() (shell, fontFamily string, optionMeta bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.cfg.TerminalShell), strings.TrimSpace(s.cfg.TerminalFontFamily), s.cfg.OptionAsMeta
}

// SetTerminalPreferences persists terminal shell/font/key preferences.
func (s *Store) SetTerminalPreferences(shell, fontFamily string, optionMeta bool) error {
	return s.update(func(c *Config) {
		c.TerminalShell = strings.TrimSpace(shell)
		c.TerminalFontFamily = strings.TrimSpace(fontFamily)
		c.OptionAsMeta = optionMeta
	})
}

// TerminalCopyOnSelect reports whether selecting terminal text copies it.
func (s *Store) TerminalCopyOnSelect() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.CopyOnSelect
}

// SetTerminalCopyOnSelect persists the terminal copy-on-select preference.
func (s *Store) SetTerminalCopyOnSelect(v bool) error {
	return s.update(func(c *Config) { c.CopyOnSelect = v })
}

// OpenAtLogin reports whether the app should start at login.
func (s *Store) OpenAtLogin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.OpenAtLogin
}

// SetOpenAtLogin persists the start-at-login preference.
func (s *Store) SetOpenAtLogin(v bool) error {
	return s.update(func(c *Config) { c.OpenAtLogin = v })
}

// KeepServerRunning reports whether the local daemon should outlive the UI.
func (s *Store) KeepServerRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.KeepServerRunning
}

// SetKeepServerRunning persists the keep-server-running preference.
func (s *Store) SetKeepServerRunning(v bool) error {
	return s.update(func(c *Config) { c.KeepServerRunning = v })
}

// Editors returns the user-defined external editor commands.
func (s *Store) Editors() []EditorConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]EditorConfig(nil), s.cfg.Editors...)
}

// SetEditors replaces the configured external editor list.
func (s *Store) SetEditors(list []EditorConfig) error {
	return s.update(func(c *Config) { c.Editors = append([]EditorConfig(nil), list...) })
}

// FileManagerCommands returns optional custom file-manager commands.
func (s *Store) FileManagerCommands() (open, reveal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.FileManagerOpen, s.cfg.FileManagerReveal
}

// SetFileManagerCommands persists custom file-manager commands.
func (s *Store) SetFileManagerCommands(open, reveal string) error {
	return s.update(func(c *Config) {
		c.FileManagerOpen = strings.TrimSpace(open)
		c.FileManagerReveal = strings.TrimSpace(reveal)
	})
}

// Keybindings returns a copy of user shortcut overrides.
func (s *Store) Keybindings() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.cfg.Keybindings)
}

// SetKeybindings persists shortcut overrides.
func (s *Store) SetKeybindings(bindings map[string]string) error {
	return s.update(func(c *Config) { c.Keybindings = maps.Clone(bindings) })
}

// AutoCheckUpdates reports whether the app checks for updates on launch
// (default true).
func (s *Store) AutoCheckUpdates() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.DisableAutoUpdate
}

// SetAutoCheckUpdates persists the launch update-check preference.
func (s *Store) SetAutoCheckUpdates(v bool) error {
	return s.update(func(c *Config) { c.DisableAutoUpdate = !v })
}

// LastCwd returns the last successful new-session directory for hostKey.
func (s *Store) LastCwd(hostKey string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.LastCwds[hostKey]
}

// SetLastCwd records the last successful new-session directory for a host.
func (s *Store) SetLastCwd(hostKey, path string) error {
	if hostKey == "" || path == "" {
		return nil
	}
	s.mu.Lock()
	if s.cfg.LastCwds[hostKey] == path {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.update(func(c *Config) {
		if c.LastCwds == nil {
			c.LastCwds = map[string]string{}
		}
		c.LastCwds[hostKey] = path
	})
}

// LastSession returns the remembered conversation ID for hostKey.
func (s *Store) LastSession(hostKey string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.LastSessions[hostKey]
}

// SetLastSession remembers the selected conversation for hostKey; an
// empty session ID clears the entry.
func (s *Store) SetLastSession(hostKey, id string) error {
	if hostKey == "" {
		return nil
	}
	s.mu.Lock()
	if s.cfg.LastSessions[hostKey] == id {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.update(func(c *Config) {
		if id == "" {
			delete(c.LastSessions, hostKey)
			return
		}
		if c.LastSessions == nil {
			c.LastSessions = map[string]string{}
		}
		c.LastSessions[hostKey] = id
	})
}

func draftStorageKey(hostKey, sessionID string) string {
	return hostKey + "\x00" + sessionID
}

// Draft returns the persisted unsent draft for one conversation.
func (s *Store) Draft(hostKey, sessionID string) string {
	if hostKey == "" || sessionID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Drafts[draftStorageKey(hostKey, sessionID)]
}

// SetDraft persists (or clears, when text is empty) the unsent draft.
func (s *Store) SetDraft(hostKey, sessionID, text string) error {
	if hostKey == "" || sessionID == "" {
		return nil
	}
	key := draftStorageKey(hostKey, sessionID)
	s.mu.Lock()
	if s.cfg.Drafts[key] == text {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.update(func(c *Config) {
		if text == "" {
			delete(c.Drafts, key)
			return
		}
		if c.Drafts == nil {
			c.Drafts = map[string]string{}
		}
		c.Drafts[key] = text
	})
}

// DraftsFor lists the persisted drafts of one host keyed by session ID.
func (s *Store) DraftsFor(hostKey string) map[string]string {
	out := map[string]string{}
	if hostKey == "" {
		return out
	}
	prefix := hostKey + "\x00"
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, text := range s.cfg.Drafts {
		if sid, ok := strings.CutPrefix(key, prefix); ok && sid != "" {
			out[sid] = text
		}
	}
	return out
}

// ReadSeq returns the persisted last visible event sequence for one
// conversation, or 0 when none was saved.
func (s *Store) ReadSeq(hostKey, sessionID string) int64 {
	if hostKey == "" || sessionID == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.ReadSeqs[draftStorageKey(hostKey, sessionID)]
}

// SetReadSeq persists the last visible event sequence for one
// conversation; zero clears the entry.
func (s *Store) SetReadSeq(hostKey, sessionID string, seq int64) error {
	if hostKey == "" || sessionID == "" {
		return nil
	}
	key := draftStorageKey(hostKey, sessionID)
	s.mu.Lock()
	if s.cfg.ReadSeqs[key] == seq {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.update(func(c *Config) {
		if seq <= 0 {
			delete(c.ReadSeqs, key)
			return
		}
		if c.ReadSeqs == nil {
			c.ReadSeqs = map[string]int64{}
		}
		c.ReadSeqs[key] = seq
	})
}

// ResetPreferences restores default preferences while preserving user
// data: saved connections, workspace folders, last-used directories,
// remembered conversations, drafts and reading positions.
func (s *Store) ResetPreferences() error {
	return s.update(func(c *Config) {
		last := c.LastCwds
		lastSessions := c.LastSessions
		drafts := c.Drafts
		readSeqs := c.ReadSeqs
		hosts := append([]HostConfig(nil), c.Hosts...)
		workspaces := append([]WorkspaceConfig(nil), c.Workspaces...)
		sshHosts := append([]SSHHostRecord(nil), c.SSHHosts...)
		privacyDefaults := c.PrivacyDefaultsApplied
		active := c.ActiveHostID
		*c = Config{Hosts: hosts, Workspaces: workspaces, ActiveHostID: active,
			LastCwds: last, LastSessions: lastSessions, Drafts: drafts, ReadSeqs: readSeqs,
			SSHHosts: sshHosts, PrivacyDefaultsApplied: privacyDefaults}
	})
}

// Proxy returns normalized outbound proxy settings. Invalid saved manual
// URLs fall back to system mode instead of leaking into requests.
func (s *Store) Proxy() (mode, proxyURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mode = ProxyModeNormalized(s.cfg.ProxyMode)
	if mode != "manual" {
		return mode, ""
	}
	validMode, validURL, err := ValidateProxy(mode, s.cfg.ProxyURL)
	if err != nil {
		return "system", ""
	}
	return validMode, validURL
}

// SetProxy validates and persists outbound proxy settings.
func (s *Store) SetProxy(mode, proxyURL string) error {
	mode, proxyURL, err := ValidateProxy(mode, proxyURL)
	if err != nil {
		return err
	}
	return s.update(func(c *Config) {
		c.ProxyMode = mode
		c.ProxyURL = proxyURL
	})
}

// AddSSHHost records explicit SSH metadata discovery for replay in the
// Connections panel. Records are metadata-only and never saved as HostConfigs.
func (s *Store) AddSSHHost(rec SSHHostRecord) error {
	rec.Alias = strings.TrimSpace(rec.Alias)
	if rec.Alias == "" {
		return nil
	}
	return s.update(func(c *Config) {
		out := make([]SSHHostRecord, 0, len(c.SSHHosts)+1)
		for _, h := range c.SSHHosts {
			if h.Alias != rec.Alias || h.HostName != rec.HostName || h.User != rec.User || h.Port != rec.Port {
				out = append(out, h)
			}
		}
		out = append([]SSHHostRecord{rec}, out...)
		if len(out) > 64 {
			out = out[:64]
		}
		c.SSHHosts = out
	})
}

// SSHHosts returns persisted metadata-only SSH discoveries.
func (s *Store) SSHHosts() []SSHHostRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SSHHostRecord(nil), s.cfg.SSHHosts...)
}

// SetHostDiscovery stores display-only discovery metadata on a saved host.
func (s *Store) SetHostDiscovery(hostID string, rec *SSHHostRecord) error {
	if hostID == "" {
		return nil
	}
	return s.update(func(c *Config) {
		for i := range c.Hosts {
			if c.Hosts[i].ID == hostID {
				c.Hosts[i].LastDiscovery = rec
				return
			}
		}
	})
}

// KeepAwake reports whether the host should prevent sleep while active.
func (s *Store) KeepAwake() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.KeepAwake
}

// SetKeepAwake persists the keep-awake preference.
func (s *Store) SetKeepAwake(v bool) error {
	return s.update(func(c *Config) { c.KeepAwake = v })
}

// AutoLockMinutes returns the configured app-lock inactivity timeout.
func (s *Store) AutoLockMinutes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return normalizeAutoLock(s.cfg.AutoLockMinutes)
}

// SetAutoLockMinutes persists the app-lock timeout (0 disables timed lock).
func (s *Store) SetAutoLockMinutes(v int) error {
	return s.update(func(c *Config) { c.AutoLockMinutes = normalizeAutoLock(v) })
}

func normalizeAutoLock(v int) int {
	if v < 0 {
		return 0
	}
	if v > 240 {
		return 240
	}
	return v
}

// AppLockEnabled reports whether the biometric/passcode curtain is enabled.
func (s *Store) AppLockEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.AppLockEnabled
}

// SetAppLockEnabled persists the application lock preference.
func (s *Store) SetAppLockEnabled(v bool) error {
	return s.update(func(c *Config) { c.AppLockEnabled = v })
}

// ApplyInitialPrivacyDefaults enables mobile app lock and background masking
// once on first launch, preserving later user changes.
func (s *Store) ApplyInitialPrivacyDefaults() error {
	s.mu.Lock()
	applied := s.cfg.PrivacyDefaultsApplied
	s.mu.Unlock()
	if applied {
		return nil
	}
	return s.update(func(c *Config) {
		if c.PrivacyDefaultsApplied {
			return
		}
		c.AppLockEnabled = true
		c.PrivacyOnBackground = true
		c.PrivacyDefaultsApplied = true
	})
}

// PrivacyOnBackground reports whether content protection/masking is enabled
// whenever the app is not active.
func (s *Store) PrivacyOnBackground() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.PrivacyOnBackground
}

// SetPrivacyOnBackground persists background privacy masking.
func (s *Store) SetPrivacyOnBackground(v bool) error {
	return s.update(func(c *Config) { c.PrivacyOnBackground = v })
}

func hostKeyForURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	p, err := url.Parse(u)
	if err != nil || p.Hostname() == "" {
		return ""
	}
	return "endpoint:" + strings.ToLower(p.Scheme) + "://" +
		strings.ToLower(p.Host) + strings.TrimRight(p.Path, "/")
}

// PaneWidths returns the persisted split widths, or the defaults.
func (s *Store) PaneWidths() (sidebar, inspector float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	side, insp := s.cfg.SidebarWidth, s.cfg.InspectorWidth
	if side <= 0 {
		side = DefaultSidebarWidth
	}
	if insp <= 0 {
		insp = DefaultInspectorWidth
	}
	return side, insp
}

// SetPaneWidths persists the split widths.
func (s *Store) SetPaneWidths(sidebar, inspector float32) error {
	return s.update(func(c *Config) {
		c.SidebarWidth = sidebar
		c.InspectorWidth = inspector
	})
}

// PaneLayout returns the saved layout with unsupported values normalized.
func (s *Store) PaneLayout() PaneLayout {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.PaneLayout.Normalize()
}

// SetPaneLayout persists a normalized workspace pane layout.
func (s *Store) SetPaneLayout(layout PaneLayout) error {
	layout = layout.Normalize()
	return s.update(func(c *Config) { c.PaneLayout = layout })
}

// SetPaneLayoutRatio persists the current divider position without changing
// the split direction or slot assignment.
func (s *Store) SetPaneLayoutRatio(ratio float32) error {
	return s.update(func(c *Config) {
		layout := c.PaneLayout.Normalize()
		layout.Ratio = ratio
		c.PaneLayout = layout.Normalize()
	})
}

// Load re-reads the file from disk, replacing in-memory state — used
// when another process may have written the config. Returns the load
// error, if any (a fresh/missing file is nil).
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.cfg = Config{}
		s.loadErr = nil
	case err != nil:
		s.loadErr = fmt.Errorf("read config: %w", err)
		return s.loadErr
	case len(data) > 0:
		var cfg Config
		if jerr := json.Unmarshal(data, &cfg); jerr != nil {
			s.loadErr = fmt.Errorf("parse config: %w", jerr)
			return s.loadErr
		}
		s.cfg = cfg
		s.loadErr = nil
	default:
		s.cfg = Config{}
		s.loadErr = nil
	}
	return nil
}

// Save forces the current in-memory config to disk atomically — the
// normal path is through the mutators, but a caller that handed the
// store a Snapshot-edited Config can round-trip it through
// ReplaceWith + Save.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	if err := writeAtomic(s.path, &s.cfg); err != nil {
		s.lastErr = err
		return err
	}
	s.lastErr = nil
	return nil
}

// ReplaceWith swaps the whole in-memory config and saves it — a
// bulk-edit escape hatch for callers that take a Snapshot().
func (s *Store) ReplaceWith(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg = cloneConfig(cfg)
	if s.path != "" {
		if err := writeAtomic(s.path, &cfg); err != nil {
			s.lastErr = err
			return err
		}
	}
	s.cfg = cfg
	s.lastErr = nil
	return nil
}

// Workspaces returns the saved workspace folders in order.
func (s *Store) Workspaces() []WorkspaceConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]WorkspaceConfig(nil), s.cfg.Workspaces...)
}

// AddWorkspace adds a folder (or keeps the existing record for the
// same host + path) and saves it atomically.
func (s *Store) AddWorkspace(ws WorkspaceConfig) error {
	if ws.Path == "" {
		return fmt.Errorf("workspace path is required")
	}
	return s.update(func(c *Config) {
		host := workspaceHost(ws.Host)
		for i, old := range c.Workspaces {
			if workspaceHost(old.Host) == host && hostpath.Equal(old.Path, ws.Path) {
				if ws.Name != "" {
					c.Workspaces[i].Name = ws.Name
				}
				c.Workspaces[i].Collapsed = false
				return
			}
		}
		c.Workspaces = append(c.Workspaces, ws)
	})
}

func workspaceHost(host string) string {
	if host == "" {
		return "local"
	}
	return host
}

// RemoveWorkspace removes a folder group by host key + path.
func (s *Store) RemoveWorkspace(host, path string) error {
	host = workspaceHost(host)
	return s.update(func(c *Config) {
		for i, old := range c.Workspaces {
			if workspaceHost(old.Host) == host && hostpath.Equal(old.Path, path) {
				c.Workspaces = append(c.Workspaces[:i], c.Workspaces[i+1:]...)
				return
			}
		}
	})
}

// SetWorkspaceCollapsed persists one folder group's collapse state.
func (s *Store) SetWorkspaceCollapsed(host, path string, collapsed bool) error {
	host = workspaceHost(host)
	return s.update(func(c *Config) {
		for i, old := range c.Workspaces {
			if workspaceHost(old.Host) == host && hostpath.Equal(old.Path, path) {
				c.Workspaces[i].Collapsed = collapsed
				return
			}
		}
	})
}

// RenameWorkspace persists a custom display name for one workspace.
// An empty name restores the directory basename.
func (s *Store) RenameWorkspace(host, path, name string) error {
	host = workspaceHost(host)
	return s.update(func(c *Config) {
		for i, old := range c.Workspaces {
			if workspaceHost(old.Host) == host && hostpath.Equal(old.Path, path) {
				c.Workspaces[i].Name = strings.TrimSpace(name)
				return
			}
		}
	})
}

// SetWorkspacePinned persists one workspace's pinned state.
func (s *Store) SetWorkspacePinned(host, path string, pinned bool) error {
	host = workspaceHost(host)
	return s.update(func(c *Config) {
		for i, old := range c.Workspaces {
			if workspaceHost(old.Host) == host && hostpath.Equal(old.Path, path) {
				c.Workspaces[i].Pinned = pinned
				return
			}
		}
	})
}

// SidebarGrouped reports whether sessions are grouped by workspace
// folder (the default).
func (s *Store) SidebarGrouped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.SidebarFlat
}

// SetSidebarGrouped persists the grouped vs flat sidebar choice.
func (s *Store) SetSidebarGrouped(grouped bool) error {
	return s.update(func(c *Config) { c.SidebarFlat = !grouped })
}

// ShowNeedsYou reports whether the sidebar Needs you section is shown.
func (s *Store) ShowNeedsYou() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.HideNeedsYou
}

// SetShowNeedsYou persists the Needs you section visibility.
func (s *Store) SetShowNeedsYou(show bool) error {
	return s.update(func(c *Config) { c.HideNeedsYou = !show })
}

// NotificationsEnabled reports whether background session alerts are
// shown as desktop notifications (the default).
func (s *Store) NotificationsEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.cfg.HideNotifications
}

// SetNotificationsEnabled persists the desktop notification toggle.
func (s *Store) SetNotificationsEnabled(v bool) error {
	return s.update(func(c *Config) { c.HideNotifications = !v })
}

// Persisted reports whether the store actually writes to disk
// (memory-only stores never persist).
func (s *Store) Persisted() bool { return s.path != "" }

// ErrNotConfigured marks "no daemon configured yet" — the first-run
// state callers must render as onboarding, never as an error.
var ErrNotConfigured = errors.New("amate: no daemon host configured")
