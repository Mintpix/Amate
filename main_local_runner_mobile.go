//go:build android || ios

package main

import (
	"amate/internal/config"
	amateui "amate/internal/ui"
)

type localDaemonRunner struct{}

func newLocalDaemonRunner(*amateui.App, *config.Store, string, string) *localDaemonRunner {
	return &localDaemonRunner{}
}

func (*localDaemonRunner) start()                          {}
func (*localDaemonRunner) restart()                        {}
func (*localDaemonRunner) close()                          {}
func (*localDaemonRunner) updateAgentPaths(string, string) {}

func configureOpenAtLogin(*amateui.App, *config.Store) {}
