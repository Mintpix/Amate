//go:build !android && !ios

package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"amate/internal/config"
	"amate/internal/sshconfig"
	amateui "amate/internal/ui"
)

// configurePlatformIntegrations wires desktop host capabilities before the
// window opens: keep-awake, idle-time lock checks and explicit SSH metadata
// discovery from ~/.ssh/config. The SSH config is read only after the user
// clicks Discover and never touches private key files.
func configurePlatformIntegrations(a *amateui.App, store *config.Store) {
	_ = store
	a.SetKeepAwakeProvider(func() (func(), error) {
		rel := mygo.Power.KeepAwake("Amate keep awake", false)
		if rel == nil {
			return nil, errors.New("keep awake unavailable")
		}
		return rel, nil
	})
	a.SetIdleTimeSource(func() time.Duration { return mygo.Power.IdleTime() })
	a.SetSSHConfigDiscovery(func() ([]amateui.SSHHostCandidate, error) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return nil, errors.New("home directory unavailable")
		}
		hosts, err := sshconfig.ParseFile(filepath.Join(home, ".ssh", "config"))
		if err != nil {
			return nil, err
		}
		out := make([]amateui.SSHHostCandidate, 0, len(hosts))
		for _, h := range hosts {
			out = append(out, amateui.SSHHostCandidate{
				Alias: h.Alias, HostName: h.HostName, User: h.User, Port: h.Port,
			})
		}
		return out, nil
	})
}
