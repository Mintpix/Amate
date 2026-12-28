//go:build !android && !ios

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"amate/internal/daemon"
)

// startLocalDaemon boots the in-process amated for the desktop Local
// (This Machine) host: bound to 127.0.0.1:0 (no port conflicts), a
// one-shot random bearer token that lives only in memory, data under
// the user cache dir. The returned stop func shuts it down when the
// window closes.
func startLocalDaemon(ctx context.Context) (url, token string, stop func(), err error) {
	u, t, _, s, e := startLocalDaemonManaged(ctx, "", "")
	return u, t, s, e
}

// startLocalDaemonManaged boots the Local daemon and returns an
// updatePaths callback that atomically updates the existing manager's
// overrides without restarting the endpoint, changing its token, or
// interrupting live sessions.
func startLocalDaemonManaged(ctx context.Context, piPath, agyPath string) (url, token string, updatePaths func(pi, agy string), stop func(), err error) {
	daemon.BootstrapDesktopPath(ctx)
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return "", "", nil, nil, fmt.Errorf("local token: %w", err)
	}
	token = hex.EncodeToString(tok)

	dataDir, tempRoot, err := resolveLocalDataDir()
	if err != nil {
		return "", "", nil, nil, err
	}

	store, err := daemon.NewStore(dataDir)
	if err != nil {
		if tempRoot != "" {
			_ = os.RemoveAll(tempRoot)
		}
		return "", "", nil, nil, fmt.Errorf("local store: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		if tempRoot != "" {
			_ = os.RemoveAll(tempRoot)
		}
		return "", "", nil, nil, fmt.Errorf("local listen: %w", err)
	}
	// The bound address is already 127.0.0.1 — advertise it directly.
	daemonURL := "http://" + ln.Addr().String()

	mgr := daemon.NewManager(store, daemon.ManagerOptions{
		DaemonURL:            daemonURL,
		Token:                token,
		PiPath:               piPath,
		AgyPath:              agyPath,
		AgyHookCommand:       localAgyHookCommand(),
		ReconcileInterrupted: true,
	})
	if err := mgr.LeaseError(); err != nil {
		_ = ln.Close()
		if tempRoot != "" {
			_ = os.RemoveAll(tempRoot)
		}
		return "", "", nil, nil, err
	}
	srv := daemon.NewServer(mgr, token)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	serveDone := make(chan error, 1)

	var stopOnce sync.Once
	stopped := make(chan struct{})
	stop = func() {
		stopOnce.Do(func() {
			defer close(stopped)
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			mgr.Close(shutdownCtx)
			if err := httpSrv.Shutdown(shutdownCtx); err != nil {
				_ = httpSrv.Close()
			}
			if err := <-serveDone; err != nil && err != http.ErrServerClosed {
				_ = err // shutdown already forced; Serve's error adds nothing
			}
			if tempRoot != "" {
				_ = os.RemoveAll(tempRoot)
			}
		})
	}
	go func() {
		err := httpSrv.Serve(ln)
		serveDone <- err
		if err != nil && err != http.ErrServerClosed {
			// Serve failed before the window closed: reclaim the lease,
			// temp root and listener instead of stranding them.
			stop()
		}
	}()
	// Honor the caller's context: cancellation shuts the daemon down
	// with the same idempotent stop path.
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				stop()
			case <-stopped:
			}
		}()
	}
	updatePaths = func(pi, agy string) { mgr.UpdateAgentPaths(pi, agy) }
	return daemonURL, token, updatePaths, stop, nil
}

// localAgyHookCommand points agy hooks at this desktop executable
// with the dedicated hook argument; on Windows this avoids relying on
// PATH resolution of the case-insensitively identical GUI binary.
func localAgyHookCommand() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	return daemon.HookCommandForExecutable(exe)
}

// resolveLocalDataDir picks the persistent Local-mode data directory:
// the user cache dir when available, otherwise a private per-daemon
// temp root (never a shared fixed /tmp path). tempRoot is non-empty
// when that fallback was used and must be removed on shutdown.
func resolveLocalDataDir() (dataDir, tempRoot string, err error) {
	cacheDir, cerr := os.UserCacheDir()
	if cerr != nil || cacheDir == "" {
		if cfgDir, cfgErr := os.UserConfigDir(); cfgErr == nil {
			cacheDir = cfgDir
		}
	}
	if cacheDir != "" {
		return filepath.Join(cacheDir, "amate", "local"), "", nil
	}
	td, terr := os.MkdirTemp("", "amate-local-")
	if terr != nil {
		return "", "", fmt.Errorf("local data dir: %w", terr)
	}
	return filepath.Join(td, "local"), td, nil
}
