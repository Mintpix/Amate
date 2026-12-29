//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

const (
	runConfigFileLimit      = 256 << 10
	runConfigMaxOutput      = 64 << 10
	runConfigDefaultTimeout = 120
	runConfigMaxTimeout     = 600
	runConfigMaxIDLen       = 64
	runConfigMaxNameLen     = 128
	runConfigMaxCommandLen  = 4096
)

type runConfigFileEntry struct {
	ID             string `json:"id"`
	Name           string `json:"name,omitempty"`
	Command        string `json:"command"`
	Cwd            string `json:"cwd,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type runConfigFile struct {
	Configs []runConfigFileEntry `json:"configs"`
}

type runTrustEntry struct {
	Source      string `json:"source"`
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

type runTrustFile struct {
	Trusted []runTrustEntry `json:"trusted"`
}

type runConfigManager struct {
	mu     sync.Mutex
	closed bool
	root   context.Context
	cancel context.CancelFunc
	active map[int]context.CancelFunc
	nextID int
	wg     sync.WaitGroup
}

func newRunConfigManager() *runConfigManager {
	root, cancel := context.WithCancel(context.Background())
	return &runConfigManager{root: root, cancel: cancel, active: map[int]context.CancelFunc{}}
}

func (m *runConfigManager) start(parent context.Context) (context.Context, func(), error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, errors.New("daemon is shutting down")
	}
	id := m.nextID
	m.nextID++
	ctx, cancel := context.WithCancel(parent)
	m.active[id] = cancel
	m.wg.Add(1)
	stopRoot := context.AfterFunc(m.root, cancel)
	m.mu.Unlock()
	cleanup := func() {
		stopRoot()
		cancel()
		m.mu.Lock()
		delete(m.active, id)
		m.mu.Unlock()
		m.wg.Done()
	}
	return ctx, cleanup, nil
}

func (m *runConfigManager) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		m.cancel()
		for _, cancel := range m.active {
			cancel()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func newServerRunConfig(mgr *Manager) (*runConfigManager, string) {
	path := ""
	if mgr != nil {
		if store := mgr.Store(); store != nil {
			path = filepath.Join(store.Dir(), "run-config-trust.json")
		}
	}
	return newRunConfigManager(), path
}

func runConfigRepoPaths(ctx context.Context, cwd string) (string, string, error) {
	root, err := repoRootForCwd(ctx, cwd)
	if err != nil {
		return "", "", err
	}
	common, err := gitCommonDir(ctx, root)
	if err != nil {
		return "", "", err
	}
	return root, common, nil
}

func gitCommonDir(ctx context.Context, repoRoot string) (string, error) {
	out, err := runGit(ctx, repoRoot, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", errors.New("empty git common directory")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repoRoot, dir)
	}
	return filepath.Clean(dir), nil
}

func readRepoRunConfigFile(repoRoot string) ([]runConfigFileEntry, error) {
	realRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(realRoot, ".amate")
	realDir, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !pathWithin(realRoot, realDir) {
		return nil, errors.New("run config directory escapes repository root")
	}
	data, err := readRunConfigFile(filepath.Join(realDir, "run.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseRunConfigFile(data)
}

func readLocalRunConfigFile(commonDir string) ([]runConfigFileEntry, error) {
	realDir, err := filepath.EvalSymlinks(commonDir)
	if err != nil {
		return nil, nil
	}
	data, err := readRunConfigFile(filepath.Join(realDir, "amate-run.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseRunConfigFile(data)
}

func readRunConfigFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	if info.Size() > runConfigFileLimit {
		return nil, fmt.Errorf("%s exceeds %d bytes", filepath.Base(path), runConfigFileLimit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, runConfigFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > runConfigFileLimit {
		return nil, fmt.Errorf("%s exceeds %d bytes", filepath.Base(path), runConfigFileLimit)
	}
	return data, nil
}

func parseRunConfigFile(data []byte) ([]runConfigFileEntry, error) {
	var file runConfigFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse run config: %w", err)
	}
	if len(file.Configs) > 64 {
		return nil, errors.New("too many run configurations")
	}
	return file.Configs, nil
}

func normalizeRunConfigEntry(entry runConfigFileEntry, source string) (protocol.RunConfig, error) {
	id := strings.TrimSpace(entry.ID)
	if id == "" || id != entry.ID || len(id) > runConfigMaxIDLen || !validRunConfigID(id) {
		return protocol.RunConfig{}, fmt.Errorf("invalid run configuration id %q", entry.ID)
	}
	name := strings.TrimSpace(entry.Name)
	if len(name) > runConfigMaxNameLen {
		return protocol.RunConfig{}, fmt.Errorf("run configuration %q name is too long", id)
	}
	command := strings.TrimSpace(entry.Command)
	if command == "" || len(command) > runConfigMaxCommandLen || strings.ContainsAny(command, "\r\n\x00") {
		return protocol.RunConfig{}, fmt.Errorf("run configuration %q command is invalid", id)
	}
	args, err := splitCommandLine(command)
	if err != nil || len(args) == 0 {
		return protocol.RunConfig{}, fmt.Errorf("run configuration %q command is invalid", id)
	}
	cwd, err := normalizeRunConfigCwd(entry.Cwd)
	if err != nil {
		return protocol.RunConfig{}, fmt.Errorf("run configuration %q: %w", id, err)
	}
	timeout := entry.TimeoutSeconds
	if timeout == 0 {
		timeout = runConfigDefaultTimeout
	}
	if timeout < 1 || timeout > runConfigMaxTimeout {
		return protocol.RunConfig{}, fmt.Errorf("run configuration %q timeout must be 1–%d seconds", id, runConfigMaxTimeout)
	}
	cfg := protocol.RunConfig{
		ID: id, Name: name, Source: source, Command: command, Cwd: cwd, TimeoutSeconds: timeout,
	}
	cfg.Fingerprint = runConfigFingerprint(cfg)
	return cfg, nil
}

func validRunConfigID(id string) bool {
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func normalizeRunConfigCwd(raw string) (string, error) {
	cwd := strings.TrimSpace(raw)
	if cwd == "" {
		cwd = "."
	}
	if strings.ContainsRune(cwd, '\x00') || filepath.IsAbs(cwd) || filepath.VolumeName(cwd) != "" {
		return "", errors.New("working directory must stay inside the repository")
	}
	clean := filepath.Clean(cwd)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("working directory must stay inside the repository")
	}
	return clean, nil
}

func runConfigFingerprint(cfg protocol.RunConfig) string {
	h := sha256.New()
	parts := []string{"v1", cfg.Source, cfg.ID, cfg.Name, cfg.Command, cfg.Cwd, strconv.Itoa(cfg.TimeoutSeconds)}
	h.Write([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h.Sum(nil))
}

func effectiveRunConfigs(repoRoot, commonDir string, trust map[string]string) ([]protocol.RunConfig, error) {
	repoEntries, err := readRepoRunConfigFile(repoRoot)
	if err != nil {
		return nil, err
	}
	localEntries, err := readLocalRunConfigFile(commonDir)
	if err != nil {
		return nil, err
	}
	configs := make([]protocol.RunConfig, 0, len(repoEntries)+len(localEntries))
	index := map[string]int{}
	add := func(entries []runConfigFileEntry, source string) error {
		seen := map[string]bool{}
		for _, entry := range entries {
			cfg, err := normalizeRunConfigEntry(entry, source)
			if err != nil {
				return err
			}
			if seen[cfg.ID] {
				return fmt.Errorf("duplicate run configuration id %q in %s config", cfg.ID, source)
			}
			seen[cfg.ID] = true
			cfg.Trusted = trust[runTrustKey(cfg.Source, cfg.ID)] == cfg.Fingerprint
			if pos, ok := index[cfg.ID]; ok {
				configs[pos] = cfg
			} else {
				index[cfg.ID] = len(configs)
				configs = append(configs, cfg)
			}
		}
		return nil
	}
	if err := add(repoEntries, "repo"); err != nil {
		return nil, err
	}
	if err := add(localEntries, "local"); err != nil {
		return nil, err
	}
	return configs, nil
}

func runTrustKey(source, id string) string { return source + "\x00" + id }

func loadRunTrustMap(path string) (map[string]string, error) {
	trusted := map[string]string{}
	if path == "" {
		return trusted, nil
	}
	data, err := readRunConfigFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return trusted, nil
	}
	if err != nil {
		return nil, err
	}
	var file runTrustFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse run config trust store: %w", err)
	}
	for _, entry := range file.Trusted {
		if entry.Source == "" || entry.ID == "" || entry.Fingerprint == "" {
			continue
		}
		trusted[runTrustKey(entry.Source, entry.ID)] = entry.Fingerprint
	}
	return trusted, nil
}

func saveRunTrustMap(path string, trusted map[string]string) error {
	if path == "" {
		return errors.New("run config trust store is unavailable")
	}
	entries := make([]runTrustEntry, 0, len(trusted))
	for key, fingerprint := range trusted {
		source, id, ok := strings.Cut(key, "\x00")
		if !ok || source == "" || id == "" || fingerprint == "" {
			continue
		}
		entries = append(entries, runTrustEntry{Source: source, ID: id, Fingerprint: fingerprint})
	}
	slices.SortFunc(entries, func(a, b runTrustEntry) int {
		if a.Source != b.Source {
			return strings.Compare(a.Source, b.Source)
		}
		return strings.Compare(a.ID, b.ID)
	})
	data, err := json.MarshalIndent(runTrustFile{Trusted: entries}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".run-config-trust-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func runConfigWorkingDir(repoRoot, rel string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(realRoot, rel)
	realDir, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("working directory %q: %w", rel, err)
	}
	if !pathWithin(realRoot, realDir) {
		return "", errors.New("working directory escapes repository root")
	}
	info, err := os.Stat(realDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("working directory %q is not a directory", rel)
	}
	return realDir, nil
}

func (s *Server) loadRunConfigs(ctx context.Context, cwd string) (protocol.RunConfigsResponse, string, string, error) {
	root, common, err := runConfigRepoPaths(ctx, cwd)
	if err != nil {
		return protocol.RunConfigsResponse{}, "", "", err
	}
	s.runTrustMu.Lock()
	trust, err := loadRunTrustMap(s.runTrustPath)
	s.runTrustMu.Unlock()
	if err != nil {
		return protocol.RunConfigsResponse{}, "", "", err
	}
	configs, err := effectiveRunConfigs(root, common, trust)
	if err != nil {
		return protocol.RunConfigsResponse{}, "", "", err
	}
	return protocol.RunConfigsResponse{RepoRoot: root, Configs: configs}, root, common, nil
}

func (s *Server) runConfigs(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	res, _, _, err := s.loadRunConfigs(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) runConfigRun(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.RunConfigRunRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	res, repoRoot, _, err := s.loadRunConfigs(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, ok := findRunConfig(res.Configs, req.Source, req.ID)
	if !ok {
		s.err(w, http.StatusNotFound, "run configuration not found")
		return
	}
	if req.Fingerprint == "" || req.Fingerprint != cfg.Fingerprint {
		s.err(w, http.StatusConflict, "run configuration changed; review and approve again")
		return
	}
	if req.Trust && !req.Approve {
		s.err(w, http.StatusBadRequest, "trusting a run configuration requires explicit approval")
		return
	}
	if !cfg.Trusted && !req.Approve {
		s.err(w, http.StatusForbidden, "run configuration requires explicit approval")
		return
	}
	workDir, err := runConfigWorkingDir(repoRoot, cfg.Cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Trust {
		if err := s.trustRunConfig(cfg); err != nil {
			s.err(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	runCtx, cleanup, err := s.runs.start(r.Context())
	if err != nil {
		s.err(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defer cleanup()
	out := executeRunConfig(runCtx, workDir, cfg)
	s.writeJSON(w, http.StatusOK, out)
}

func findRunConfig(configs []protocol.RunConfig, source, id string) (protocol.RunConfig, bool) {
	for _, cfg := range configs {
		if cfg.Source == source && cfg.ID == id {
			return cfg, true
		}
	}
	return protocol.RunConfig{}, false
}

func (s *Server) trustRunConfig(cfg protocol.RunConfig) error {
	s.runTrustMu.Lock()
	defer s.runTrustMu.Unlock()
	trusted, err := loadRunTrustMap(s.runTrustPath)
	if err != nil {
		return err
	}
	trusted[runTrustKey(cfg.Source, cfg.ID)] = cfg.Fingerprint
	return saveRunTrustMap(s.runTrustPath, trusted)
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		chunk := p
		if len(chunk) > remaining {
			chunk = chunk[:remaining]
		}
		_, _ = b.buf.Write(chunk)
	}
	if len(p) > remaining {
		b.truncated = true
	}
	return len(p), nil
}

func executeRunConfig(parent context.Context, workDir string, cfg protocol.RunConfig) protocol.RunConfigRunResult {
	start := time.Now()
	result := protocol.RunConfigRunResult{
		Source: cfg.Source, ID: cfg.ID, Command: cfg.Command, Cwd: workDir, ExitCode: -1,
	}
	args, err := splitCommandLine(cfg.Command)
	if err != nil || len(args) == 0 {
		result.Output = "invalid run configuration command"
		result.DurationMS = time.Since(start).Milliseconds()
		return result
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = workDir
	configureNoConsole(cmd)
	cmd.WaitDelay = 2 * time.Second
	buf := &cappedBuffer{limit: runConfigMaxOutput}
	cmd.Stdout = buf
	cmd.Stderr = buf
	err = cmd.Run()
	result.Output = buf.buf.String()
	result.Truncated = buf.truncated
	result.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	result.Canceled = parent.Err() != nil && !result.TimedOut
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			result.ExitCode = exitErr.ExitCode()
		}
		if result.ExitCode == -1 && !result.TimedOut && !result.Canceled {
			result.Output = strings.TrimSpace(result.Output + "\n" + err.Error())
		}
	} else {
		result.ExitCode = 0
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result
}
