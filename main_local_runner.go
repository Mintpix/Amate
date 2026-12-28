//go:build !android && !ios

package main

import (
	"context"
	"log"
	"sync"

	"github.com/egoist/mygo"

	"amate/internal/config"
	amateui "amate/internal/ui"
)

// localDaemonRunner owns the Local daemon lifecycle for main: in-process
// by default, or a detached background process when keep-server is on.
type localDaemonRunner struct {
	app      *amateui.App
	store    *config.Store
	mu       sync.Mutex
	pi       string
	agy      string
	cancel   context.CancelFunc
	stop     func()
	update   func(string, string)
	active   bool
	detached bool
}

var (
	startDetachedFn = startDetachedLocalDaemon
	killDetachedFn  = killDetachedEndpoint
)

func newLocalDaemonRunner(app *amateui.App, store *config.Store, piPath, agyPath string) *localDaemonRunner {
	return &localDaemonRunner{app: app, store: store, pi: piPath, agy: agyPath}
}

func (r *localDaemonRunner) start() { r.startMode(false) }

func (r *localDaemonRunner) restart() { r.startMode(true) }

func (r *localDaemonRunner) startMode(forceRestart bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
	if r.store.KeepServerRunning() {
		if forceRestart {
			killDetachedFn()
		}
		url, token, stop, err := startDetachedFn(r.pi, r.agy)
		if err == nil {
			r.stop = stop
			r.update = nil
			r.active = true
			r.detached = true
			r.app.UpdateLocalEndpoint(url, token)
			return
		}
		log.Printf("amate: detached local daemon unavailable, using in-process: %v", err)
	}
	killDetachedFn()
	ctx, cancel := context.WithCancel(context.Background())
	url, token, update, stop, err := startLocalDaemonManaged(ctx, r.pi, r.agy)
	if err != nil {
		cancel()
		log.Printf("amate: local daemon unavailable: %v", err)
		return
	}
	r.cancel = cancel
	r.stop = stop
	r.update = update
	r.active = true
	r.detached = false
	r.app.UpdateLocalEndpoint(url, token)
}

func (r *localDaemonRunner) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}

func (r *localDaemonRunner) updateAgentPaths(piPath, agyPath string) {
	r.mu.Lock()
	r.pi, r.agy = piPath, agyPath
	update := r.update
	detached := r.detached
	r.mu.Unlock()
	if update != nil {
		update(piPath, agyPath)
		return
	}
	if detached {
		r.restart()
	}
}

func configureOpenAtLogin(a *amateui.App, store *config.Store) {
	a.SetOnOpenAtLogin(func(enabled bool) {
		if err := mygo.App.SetOpenAtLogin(enabled); err != nil {
			log.Printf("amate: open at login: %v", err)
		}
	})
	if store.OpenAtLogin() != mygo.App.OpenAtLogin() {
		if err := mygo.App.SetOpenAtLogin(store.OpenAtLogin()); err != nil {
			log.Printf("amate: open at login: %v", err)
		}
	}
}
