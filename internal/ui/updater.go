// In-app update check, self-install and relaunch surface.
package ui

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"amate/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// UpdateInfo describes an available update.
type UpdateInfo struct {
	Version    string
	Notes      string
	Date       time.Time
	ReleaseURL string
	CanInstall bool
}

// AppUpdater is the host updater bridge: packaged desktop builds
// self-install signed updates; mobile and read-only installs fall back
// to the public release page.
type AppUpdater interface {
	RolledBack() string
	Check(ctx context.Context) (*UpdateInfo, error)
	Install(ctx context.Context, onProgress func(downloaded, total int64)) error
	Relaunch()
	OpenRelease(url string) error
}

func (a *App) initUpdateSignals() {
	a.autoUpdateCheck = ui.NewSignal(true)
	a.updateBusy = ui.NewSignal(false)
	a.updateErr = ui.NewSignal("")
	a.updateInfo = ui.NewSignal((*UpdateInfo)(nil))
	a.updateState = ui.NewSignal("")
	a.updateProgress = ui.NewSignal("")
	a.updateRolledBack = ui.NewSignal("")
}

// SetUpdater injects the host updater bridge before View/Start.
func (a *App) SetUpdater(u AppUpdater) {
	a.updater = u
	if u != nil {
		a.updateRolledBack.Set(u.RolledBack())
		if s := a.cfg(); s != nil {
			mode, proxyURL := s.Proxy()
			a.applyProxyToUpdater(mode, proxyURL)
		}
	}
}

func (a *App) maybeAutoCheckUpdates() {
	if a.updater == nil || a.startedUpdateCheck {
		return
	}
	auto := true
	if store := a.cfg(); store != nil {
		auto = store.AutoCheckUpdates()
	}
	if a.autoUpdateCheck != nil && !a.autoUpdateCheck.Peek() {
		auto = false
	}
	if !auto {
		return
	}
	a.startedUpdateCheck = true
	a.checkForUpdates(false)
}

// checkForUpdates asks the updater for a newer version. automatic
// checks stay quiet on network failure so startup never shows errors;
// manual checks surface errors with a retry path.
func (a *App) checkForUpdates(manual bool) {
	if a.updater == nil {
		if manual {
			a.updateErr.Set("Update checking is not available in this build.")
			a.updateState.Set("error")
		}
		return
	}
	if a.updateBusy.Peek() || a.updateState.Peek() == "ready" {
		return
	}
	a.updateBusy.Set(true)
	a.updateErr.Set("")
	a.updateProgress.Set("")
	// Drop the previous result before asking again: a failed refresh must
	// not leave an old "Download & install" button armed with no pending
	// update behind the updater.
	a.updateInfo.Set((*UpdateInfo)(nil))
	a.updateState.Set("checking")
	a.updateCheckSeq++
	seq := a.updateCheckSeq
	u := a.updater
	ctx := a.workCtxOrBG()
	var info *UpdateInfo
	var err error
	a.run(func() {
		info, err = u.Check(ctx)
		a.post(func() {
			if a.closed || seq != a.updateCheckSeq {
				return
			}
			a.updateBusy.Set(false)
			if err != nil {
				if manual {
					a.updateErr.Set("Could not check for updates: " + err.Error())
					a.updateState.Set("error")
				} else {
					a.updateState.Set("")
				}
				return
			}
			if info == nil {
				a.updateInfo.Set((*UpdateInfo)(nil))
				a.updateState.Set("uptodate")
				return
			}
			a.updateInfo.Set(info)
			a.updateState.Set("available")
		})
	})
}

// downloadAndInstall downloads the available update and installs it;
// the app resumes with "Restart to update" afterwards.
func (a *App) downloadAndInstall() {
	if a.updater == nil || a.updateBusy.Peek() {
		return
	}
	info := a.updateInfo.Peek()
	if info == nil {
		return
	}
	a.updateBusy.Set(true)
	a.updateErr.Set("")
	a.updateState.Set("downloading")
	a.updateProgress.Set("Starting download…")
	u := a.updater
	ctx := a.workCtxOrBG()
	seq := a.updateCheckSeq
	var err error
	a.run(func() {
		err = u.Install(ctx, func(downloaded, total int64) {
			msg := "Downloading…"
			if total > 0 {
				msg = fmt.Sprintf("Downloading… %d%% (%s / %s)",
					downloaded*100/total, updateSizeLabel(downloaded), updateSizeLabel(total))
			} else if downloaded > 0 {
				msg = "Downloading… " + updateSizeLabel(downloaded)
			}
			a.post(func() {
				if a.closed || seq != a.updateCheckSeq {
					return
				}
				a.updateProgress.Set(msg)
			})
		})
		a.post(func() {
			if a.closed || seq != a.updateCheckSeq {
				return
			}
			a.updateBusy.Set(false)
			if err != nil {
				a.updateErr.Set("Could not install the update: " + err.Error())
				a.updateState.Set("available")
				return
			}
			a.updateState.Set("ready")
			a.updateProgress.Set("")
		})
	})
}

func updateSizeLabel(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func (a *App) relaunchForUpdate() {
	if a.updater == nil {
		return
	}
	a.updater.Relaunch()
}

func (a *App) openReleasePage() {
	info := a.updateInfo.Peek()
	if a.updater == nil || info == nil || info.ReleaseURL == "" {
		return
	}
	u := a.updater
	url := info.ReleaseURL
	a.run(func() {
		if err := u.OpenRelease(url); err != nil {
			a.post(func() { a.updateErr.Set("Could not open release page: " + err.Error()) })
		}
	})
}

// updatePill is the compact clickable title-bar indicator shown when
// an update is available or installed and waiting for a restart.
func (a *App) updatePill() {
	ui.Show(func() bool {
		info := a.updateInfo.Get()
		if info == nil {
			return false
		}
		st := a.updateState.Get()
		return st == "available" || st == "downloading" || st == "ready"
	}, func() {
		ui.ButtonBase().Label(T("Update available")).Style(s.Of(ghostPillStyle,
			s.Padding(3, 9), s.Background(accentSoftColor), s.TextColor(s.Palette.Accent),
			s.FontWeight(s.Medium))).Tooltip(T("Open update settings")).
			OnClick(func() { a.openSettings(6) }).Children(func() {
			if a.updateState.Get() == "ready" {
				ui.Icon(iconCheck).Style(s.Width(10), s.Height(10), s.TextColor(s.Palette.Accent))
			}
			ui.Dynamic(func() {
				info := a.updateInfo.Get()
				if info == nil {
					return
				}
				label := Tf("Update v%s", info.Version)
				if a.updateState.Get() == "ready" {
					label = T("Restart to apply")
				}
				ui.Text(label).Style(s.SingleLine(true), s.FontSize(11), s.FontWeight(s.Medium))
			})
		})
	})
}

// updateText is the human-readable status line in Settings -> About.
func (a *App) updateText() string {
	switch a.updateState.Get() {
	case "checking":
		return T("Checking for updates…")
	case "uptodate":
		return Tf("Amate %s is up to date.", appVersion)
	case "available":
		info := a.updateInfo.Get()
		if info == nil {
			return ""
		}
		if info.CanInstall {
			return Tf("Update available: v%s", info.Version)
		}
		return Tf("Update available: v%s — manual update required for this install.", info.Version)
	case "downloading":
		if p := a.updateProgress.Get(); p != "" {
			return p
		}
		return T("Downloading update…")
	case "ready":
		if info := a.updateInfo.Get(); info != nil {
			return Tf("Update v%s is ready. Restart to finish updating.", info.Version)
		}
		return T("Update ready. Restart to finish updating.")
	case "error":
		if e := a.updateErr.Get(); e != "" {
			return e
		}
	}
	if e := a.updateErr.Get(); e != "" {
		return e
	}
	return ""
}

// updatesCard is rendered in Settings -> About.
func (a *App) updatesCard() {
	ui.Column().Style(surfaceCard(14, 14), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(T("Updates")).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text(Tf("Amate %s · current version", appVersion)).Style(smallMuted)
		ui.Switch(a.autoUpdateCheck, T("Check for updates automatically on launch"))
		ui.Show(func() bool { return a.updateRolledBack.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(warningSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(warningColor))
				ui.Text(Tf("The previous update (v%s) was rolled back after a failed start.", a.updateRolledBack.Get())).
					Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		a.updateActionButtons()
		ui.Show(func() bool {
			return a.updateErr.Get() != ""
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(6, 8),
				s.Radius(8), s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
				ui.Text(a.updateErr).Style(s.FontSize(12), s.Wrap(true), s.Grow(1), s.MinWidth(0),
					s.TextColor(s.Palette.Danger))
			})
		})
		ui.Show(func() bool {
			return a.updateText() != "" && a.updateState.Get() != "error"
		}, func() {
			ui.Text(func() string { return a.updateText() }).Style(s.FontSize(12), s.Wrap(true),
				s.Dynamic(func() s.Attr {
					switch a.updateState.Get() {
					case "available":
						return s.TextColor(s.Palette.Accent)
					case "ready", "uptodate":
						return s.TextColor(successColor)
					default:
						return s.TextColor(s.Palette.TextMuted)
					}
				}))
		})
		ui.Show(func() bool {
			info := a.updateInfo.Get()
			return info != nil && info.Notes != "" && a.updateState.Get() != "uptodate"
		}, func() {
			ui.Text(func() string {
				info := a.updateInfo.Get()
				if info == nil {
					return ""
				}
				return updateNotesPreview(info.Notes)
			}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
		})
	})
}

// updateNotesPreview trims long release notes at a rune boundary so a
// multi-byte character is never split into invalid UTF-8.
func updateNotesPreview(notes string) string {
	const limit = 600
	if len(notes) <= limit {
		return notes
	}
	end := limit
	for end > 0 && !utf8.RuneStart(notes[end]) {
		end--
	}
	return notes[:end] + "…"
}

// updateActionButtons renders the context-appropriate update action.
func (a *App) updateActionButtons() {
	ui.Dynamic(func() {
		info := a.updateInfo.Get()
		st := a.updateState.Get()
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			if info != nil && st != "checking" && st != "uptodate" {
				secondaryPillButton("Check for updates").Disabled(func() bool {
					return a.updateBusy.Get() || a.updateState.Get() == "ready"
				}).OnClick(func() { a.checkForUpdates(true) })
			} else {
				primaryButton("Check for updates").Disabled(func() bool {
					return a.updateBusy.Get() || a.updateState.Get() == "ready"
				}).OnClick(func() { a.checkForUpdates(true) })
			}
			if info == nil || st == "checking" || st == "uptodate" {
				return
			}
			if st == "ready" {
				primaryButton("Restart to update").OnClick(a.relaunchForUpdate)
				return
			}
			if info.CanInstall {
				primaryButton("Download & install").
					Disabled(func() bool { return a.updateBusy.Get() }).
					OnClick(a.downloadAndInstall)
				return
			}
			primaryButton("Open release page").OnClick(a.openReleasePage)
		})
	})
}

func (a *App) loadAutoUpdatePref(s *config.Store) {
	if a.autoUpdateCheck != nil {
		a.autoUpdateCheck.Set(s.AutoCheckUpdates())
	}
}
