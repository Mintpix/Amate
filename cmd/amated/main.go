//go:build !android && !ios

// Command amated is the headless Amate daemon. It runs on a headless
// host, manages agent sessions (Pi PTY+JSONL, agy PTY+hooks) and serves the
// HTTP/SSE API described in .trellis/spec/protocol.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"amate/internal/daemon"
	"amate/internal/version"
)

// defaultDataDir resolves the session data directory:
// $XDG_DATA_HOME/amate or ~/.local/share/amate.
func defaultDataDir() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "amate")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "amate-data"
	}
	return filepath.Join(home, ".local", "share", "amate")
}

// run parses args, starts the daemon, and blocks until ctx is done
// (SIGINT/SIGTERM from main), then shuts down gracefully.
func run(ctx context.Context, args []string, stderr *log.Logger) error {
	fs := flag.NewFlagSet("amated", flag.ContinueOnError)
	fs.SetOutput(stderr.Writer())
	addr := fs.String("addr", "127.0.0.1:7777", "address the HTTP/SSE server listens on")
	token := fs.String("token", "", "bearer token required on /api requests, empty disables auth")
	dataDir := fs.String("data-dir", defaultDataDir(), "session data directory")
	showVersion := fs.Bool("version", false, "print version and exit")
	checkUpd := fs.Bool("check-update", false, "check the public release feed for a newer amated and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		_, err := os.Stdout.WriteString(version.Number + "\n")
		return err
	}
	if *checkUpd {
		available, err := checkUpdate(ctx, version.Number, checkUpdateURL, os.Stdout)
		if err != nil {
			return err
		}
		if available {
			return errUpdateAvailable
		}
		return nil
	}

	store, err := daemon.NewStore(*dataDir)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *addr, err)
	}
	// Build the callback URL from the bound address so --addr :0 and
	// wildcard binds advertise something actually reachable.
	daemonURL := "http://" + ln.Addr().String()
	if host, port, err := net.SplitHostPort(ln.Addr().String()); err == nil {
		if host == "" || host == "0.0.0.0" || host == "::" {
			daemonURL = "http://127.0.0.1:" + port
		}
	}
	mgr := daemon.NewManager(store, daemon.ManagerOptions{
		DaemonURL:            daemonURL,
		Token:                *token,
		ReconcileInterrupted: true,
	})
	if err := mgr.LeaseError(); err != nil {
		_ = ln.Close()
		return err
	}
	if addrs := mgr.HostInfo().Addresses; len(addrs) > 0 {
		stderr.Printf("amated LAN addresses: %s (bind --addr 0.0.0.0:<port> to accept LAN clients)", strings.Join(addrs, ", "))
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(shutdownCtx)
	}()
	srv := daemon.NewServer(mgr, *token)
	defer srv.Close()

	httpSrv := &http.Server{
		Handler: srv.Handler(),
		// A connection accepted but never sending its request header
		// sits in StateNew and is exempted from idle reaping for a
		// hardcoded 5s — keep the header deadline under that so
		// Shutdown's grace window is not eaten by stragglers.
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       30 * time.Second, // reap dead keep-alive connections
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- httpSrv.Serve(ln) }()

	stderr.Printf("amated listening on %s (data %s)", ln.Addr(), store.Dir())
	select {
	case err := <-serveDone:
		// Serve returns http.ErrServerClosed on graceful shutdown.
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	case <-ctx.Done():
		// ctx is already done, so the shutdown deadline must not
		// inherit its cancellation.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		mgr.Close(shutdownCtx) // terminate agent sessions first
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			// A straggler connection (accepted but never sent a
			// request) can outlast the grace window — force-close
			// rather than fail the shutdown.
			stderr.Printf("graceful shutdown incomplete (%v); forcing close", err)
			_ = httpSrv.Close() // shutdown already failed; a close error adds nothing
		}
		if err := <-serveDone; err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stderr := log.New(os.Stderr, "amated: ", 0)
	if err := run(ctx, os.Args[1:], stderr); err != nil {
		if errors.Is(err, errUpdateAvailable) {
			os.Exit(1)
		}
		stderr.Fatal(err)
	}
}
