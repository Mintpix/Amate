//go:build !android && !ios

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"amate/internal/daemon"
)

type detachedEndpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func detachedEndpointPath() (string, error) {
	dir, _, err := resolveLocalDataDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "local-daemon.json"), nil
}

func readDetachedEndpoint() (detachedEndpoint, bool) {
	path, err := detachedEndpointPath()
	if err != nil {
		return detachedEndpoint{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return detachedEndpoint{}, false
	}
	var ep detachedEndpoint
	if json.Unmarshal(raw, &ep) != nil || ep.URL == "" || ep.Token == "" {
		return detachedEndpoint{}, false
	}
	return ep, true
}

func writeDetachedEndpoint(ep detachedEndpoint) error {
	path, err := detachedEndpointPath()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(ep)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func removeDetachedEndpoint() {
	if path, err := detachedEndpointPath(); err == nil {
		_ = os.Remove(path)
	}
}

func detachedAlive(ep detachedEndpoint) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.URL+"/healthz", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func killDetachedEndpoint() {
	ep, ok := readDetachedEndpoint()
	if !ok {
		return
	}
	// Only signal the recorded PID if that daemon still answers with
	// its token, so a recycled PID is never killed blindly.
	if ep.PID > 0 && detachedAlive(ep) {
		if proc, err := os.FindProcess(ep.PID); err == nil {
			detachedTerminate(proc)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) && detachedAlive(ep) {
				time.Sleep(80 * time.Millisecond)
			}
			if detachedAlive(ep) {
				_ = proc.Kill()
				deadline = time.Now().Add(time.Second)
				for time.Now().Before(deadline) && detachedAlive(ep) {
					time.Sleep(50 * time.Millisecond)
				}
			}
		}
	}
	removeDetachedEndpoint()
}

// runDetachedLocalDaemon is the hidden child mode started by the desktop
// app when "Keep server running after quit" is enabled. It serves the
// Local daemon independently of the GUI process lifetime.
func runDetachedLocalDaemon() int {
	token := os.Getenv("AMATE_DETACHED_TOKEN")
	if token == "" {
		return 2
	}
	daemon.BootstrapDesktopPath(context.Background())
	dataDir, _, err := resolveLocalDataDir()
	if err != nil {
		return 1
	}
	store, err := daemon.NewStore(dataDir)
	if err != nil {
		return 1
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	daemonURL := "http://" + ln.Addr().String()
	mgr := daemon.NewManager(store, daemon.ManagerOptions{
		DaemonURL:            daemonURL,
		Token:                token,
		PiPath:               os.Getenv("AMATE_DETACHED_PI"),
		AgyPath:              os.Getenv("AMATE_DETACHED_AGY"),
		AgyHookCommand:       localAgyHookCommand(),
		ReconcileInterrupted: true,
	})
	if err := mgr.LeaseError(); err != nil {
		_ = ln.Close()
		return 1
	}
	srv := daemon.NewServer(mgr, token)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- httpSrv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(ctx)
		if err := httpSrv.Shutdown(ctx); err != nil {
			_ = httpSrv.Close()
		}
	}()
	if err := writeDetachedEndpoint(detachedEndpoint{URL: daemonURL, Token: token, PID: os.Getpid()}); err != nil {
		return 1
	}
	defer removeDetachedEndpoint()
	sig := make(chan os.Signal, 1)
	notifyDetachedSignals(sig)
	select {
	case <-sig:
	case err := <-serveDone:
		_ = err
	}
	return 0
}

func startDetachedLocalDaemon(piPath, agyPath string) (url, token string, stop func(), err error) {
	if ep, ok := readDetachedEndpoint(); ok && detachedAlive(ep) {
		return ep.URL, ep.Token, func() {}, nil
	}
	removeDetachedEndpoint()
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return "", "", nil, fmt.Errorf("local token: %w", err)
	}
	token = hex.EncodeToString(tok)
	exe, err := os.Executable()
	if err != nil {
		return "", "", nil, err
	}
	cmd := exec.Command(exe, "--local-daemon")
	cmd.SysProcAttr = detachedSysProcAttr()
	cmd.Env = append(os.Environ(),
		"AMATE_DETACHED_TOKEN="+token,
		"AMATE_DETACHED_PI="+piPath,
		"AMATE_DETACHED_AGY="+agyPath,
	)
	if err := cmd.Start(); err != nil {
		return "", "", nil, err
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ep, ok := readDetachedEndpoint(); ok && ep.Token == token && detachedAlive(ep) {
			return ep.URL, ep.Token, func() {}, nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return "", "", nil, errors.New("detached local daemon did not become ready")
}
