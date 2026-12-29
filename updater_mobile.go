//go:build android || ios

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

// mobileUpdater checks the public release feed and opens the release
// page in the system browser; mobile installs are updated through the
// platform package flow rather than in place.
type mobileUpdater struct {
	checker *appupdate.Checker

	mu        sync.Mutex
	proxyMode string
	proxyURL  string
}

// SetProxy updates the outbound proxy used for release checks.
func (u *mobileUpdater) SetProxy(mode, proxyURL string) {
	u.mu.Lock()
	u.proxyMode, u.proxyURL = mode, proxyURL
	u.mu.Unlock()
}

func newHostUpdater() amateui.AppUpdater {
	return &mobileUpdater{checker: &appupdate.Checker{Current: version.Number}}
}

func (u *mobileUpdater) RolledBack() string { return "" }

func (u *mobileUpdater) Check(ctx context.Context) (*amateui.UpdateInfo, error) {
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
	if err != nil || rel == nil {
		return nil, err
	}
	return &amateui.UpdateInfo{
		Version:    rel.Version,
		Notes:      rel.Notes,
		Date:       rel.PublishedAt,
		ReleaseURL: rel.URL,
		CanInstall: false,
	}, nil
}

func (u *mobileUpdater) Install(_ context.Context, _ func(int64, int64)) error {
	return errors.New("open the release page to download this update")
}

func (u *mobileUpdater) Relaunch() {}

func (u *mobileUpdater) OpenRelease(url string) error {
	return mygo.Shell.OpenExternal(url)
}
