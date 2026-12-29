//go:build android || ios

package main

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/biometrics"

	"amate/internal/config"
	amateui "amate/internal/ui"
)

type mobileAppLock struct{}

func (mobileAppLock) Available() bool { return true }

func (mobileAppLock) Unlock(ctx context.Context) error {
	unlockCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return biometrics.Authenticate(unlockCtx, "Unlock Amate")
}

func (mobileAppLock) SetProtected(bool) {}

func configurePlatformIntegrations(a *amateui.App, store *config.Store) {
	_ = store.ApplyInitialPrivacyDefaults()
	a.SetKeepAwakeProvider(func() (func(), error) {
		rel := mygo.Power.KeepAwake("Amate keep awake", false)
		if rel == nil {
			return nil, errors.New("keep awake unavailable")
		}
		return rel, nil
	})
	a.SetIdleTimeSource(func() time.Duration { return mygo.Power.IdleTime() })
	a.SetAppLockController(mobileAppLock{})
	a.SetSSHConfigDiscovery(nil)
}
