//go:build !android && !ios

package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"amate/internal/appupdate"
	"amate/internal/client"
	amateui "amate/internal/ui"
	"amate/internal/version"

	"github.com/egoist/mygo"
)

// desktopUpdater uses MyGo's signed self-updater when the packaged app
// can write its install location, and falls back to the public GitHub
// release check otherwise (development, read-only, package-manager
// installs, or releases without signed update manifests).
type desktopUpdater struct {
	mu      sync.Mutex
	pending *mygo.Update
	checker *appupdate.Checker

	nativeEnabled    func() bool
	nativeCheck      func(context.Context) (*mygo.Update, error)
	nativeRolledBack func() string
	nativeRelaunch   func()
	proxyMode        string
	proxyURL         string
}

func newHostUpdater() amateui.AppUpdater {
	return &desktopUpdater{
		checker:          &appupdate.Checker{Current: version.Number},
		nativeEnabled:    mygo.Updater.Enabled,
		nativeCheck:      mygo.Updater.Check,
		nativeRolledBack: mygo.Updater.RolledBack,
		nativeRelaunch:   func() { mygo.App.Relaunch() },
	}
}

// SetProxy updates the outbound proxy used for public release checks.
func (u *desktopUpdater) SetProxy(mode, proxyURL string) {
	u.mu.Lock()
	u.proxyMode, u.proxyURL = mode, proxyURL
	u.mu.Unlock()
}

func (u *desktopUpdater) RolledBack() string {
	if u.nativeRolledBack != nil {
		return u.nativeRolledBack()
	}
	return mygo.Updater.RolledBack()
}

func (u *desktopUpdater) Check(ctx context.Context) (*amateui.UpdateInfo, error) {
	// A fresh check always invalidates a pending signed update; a fallback
	// discovery is informational and must never leave an old install armed.
	u.mu.Lock()
	u.pending = nil
	u.mu.Unlock()
	if u.nativeEnabled != nil && u.nativeEnabled() {
		check := u.nativeCheck
		if check == nil {
			check = mygo.Updater.Check
		}
		up, err := check(ctx)
		if err == nil {
			if up == nil {
				return nil, nil
			}
			u.mu.Lock()
			u.pending = up
			u.mu.Unlock()
			return &amateui.UpdateInfo{
				Version:    up.Version,
				Notes:      up.Notes,
				Date:       up.Date,
				ReleaseURL: "https://github.com/Mintpix/Amate/releases/tag/v" + up.Version,
				CanInstall: true,
			}, nil
		}
		// Missing signed manifests in the public six-asset release are
		// expected; fall through to public release discovery. The
		// native signature-verified installer stays unarmed.
	}
	u.mu.Lock()
	mode, proxyURL := u.proxyMode, u.proxyURL
	u.mu.Unlock()
	hc, herr := client.HTTPClientFor("https://api.github.com", mode, proxyURL, 10*time.Second, nil)
	if herr != nil {
		return nil, herr
	}
	checker := *u.checker
	checker.Client = hc
	rel, err := checker.Check(ctx)
	if err != nil {
		return nil, err
	}
	if rel == nil {
		return nil, nil
	}
	return &amateui.UpdateInfo{
		Version:    rel.Version,
		Notes:      rel.Notes,
		Date:       rel.PublishedAt,
		ReleaseURL: rel.URL,
		CanInstall: false,
	}, nil
}

func (u *desktopUpdater) Install(ctx context.Context, onProgress func(downloaded, total int64)) error {
	u.mu.Lock()
	up := u.pending
	u.mu.Unlock()
	if up == nil {
		return errors.New("no update is ready to install; check for updates first")
	}
	if err := up.Install(ctx, func(downloaded, total int64) {
		if onProgress != nil {
			onProgress(downloaded, total)
		}
	}); err != nil {
		return err
	}
	u.mu.Lock()
	u.pending = nil
	u.mu.Unlock()
	return nil
}

func (u *desktopUpdater) Relaunch() {
	if u.nativeRelaunch != nil {
		u.nativeRelaunch()
		return
	}
	mygo.App.Relaunch()
}

func (u *desktopUpdater) OpenRelease(url string) error {
	return mygo.Shell.OpenExternal(url)
}
