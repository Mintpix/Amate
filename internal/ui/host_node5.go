// Host integration for Node 5: outbound proxy, SSH metadata discovery,
// keep-awake, daemon upgrade boundary, and application privacy lock.
package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// AppLockController is the host-provided device authentication bridge.
type AppLockController interface {
	Available() bool
	Unlock(ctx context.Context) error
	SetProtected(bool)
}

// SSHHostCandidate is metadata read from an explicit user action; it never
// contains key paths or credentials.
type SSHHostCandidate struct {
	Alias    string
	HostName string
	User     string
	Port     string
}

func (a *App) initNode5Signals() {
	a.proxyModeSel = ui.NewSignal(0)
	a.proxyURLIn = ui.NewSignal("")
	a.proxyErr = ui.NewSignal("")
	a.proxyNotice = ui.NewSignal("")
	a.sshHosts = ui.NewSignalFunc([]config.SSHHostRecord(nil), nil)
	a.sshErr = ui.NewSignal("")
	a.sshBusy = ui.NewSignal(false)
	a.sshHint = ui.NewSignal("")
	a.keepAwake = ui.NewSignal(false)
	a.keepAwakeErr = ui.NewSignal("")
	a.appLockEnabled = ui.NewSignal(false)
	a.appLocked = ui.NewSignal(false)
	a.privacyOnBackground = ui.NewSignal(false)
	a.autoLockIn = ui.NewSignal("0")
	a.privacyMask = ui.NewSignal(false)
	a.appLockBusy = ui.NewSignal(false)
	a.appLockErr = ui.NewSignal("")
	a.appActive = true
}

func (a *App) loadNode5Settings(store *config.Store) {
	if store == nil {
		return
	}
	mode, proxyURL := store.Proxy()
	switch mode {
	case "none":
		a.proxyModeSel.Set(1)
	case "manual":
		a.proxyModeSel.Set(2)
	default:
		a.proxyModeSel.Set(0)
	}
	a.proxyURLIn.Set(proxyURL)
	a.sshHosts.Set(store.SSHHosts())
	a.keepAwake.Set(store.KeepAwake())
	a.appLockEnabled.Set(store.AppLockEnabled())
	a.privacyOnBackground.Set(store.PrivacyOnBackground())
	a.autoLockIn.Set(intString(store.AutoLockMinutes()))
	if a.appLockCtrl != nil && store.AppLockEnabled() && a.appLockCtrl.Available() {
		a.appLocked.Set(true)
		a.syncPrivacy()
	}
}

func intString(v int) string {
	if v <= 0 {
		return "0"
	}
	const digits = "0123456789"
	var buf [8]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = digits[v%10]
		v /= 10
	}
	return string(buf[i:])
}

// SetAppLockController attaches the platform unlock bridge.
func (a *App) SetAppLockController(c AppLockController) {
	a.appLockCtrl = c
	if c != nil && a.appLockEnabled.Peek() && c.Available() {
		a.appLocked.Set(true)
	}
	a.syncPrivacy()
}

// SetContentProtectionHook lets the host hide window content from screen
// capture when the privacy curtain is visible.
func (a *App) SetContentProtectionHook(fn func(bool)) {
	a.contentProtect = fn
	if fn != nil {
		fn(a.privacyRequired())
	}
}

// SetSSHConfigDiscovery injects the host-only explicit SSH metadata reader.
func (a *App) SetSSHConfigDiscovery(fn func() ([]SSHHostCandidate, error)) {
	a.sshDiscover = fn
}

// SetKeepAwakeProvider injects the host keep-awake acquire function.
func (a *App) SetKeepAwakeProvider(fn func() (func(), error)) {
	a.keepAwakeProvider = fn
}

// SetIdleTimeSource injects an optional OS idle-time source for auto lock.
func (a *App) SetIdleTimeSource(fn func() time.Duration) {
	a.idleTime = fn
}

func (a *App) proxyModeValue() string {
	switch a.proxyModeSel.Peek() {
	case 1:
		return "none"
	case 2:
		return "manual"
	default:
		return "system"
	}
}

// SaveProxySettings validates and persists the outbound proxy and updates
// the updater transport immediately.
func (a *App) SaveProxySettings() {
	mode := a.proxyModeValue()
	raw := strings.TrimSpace(a.proxyURLIn.Peek())
	_, normalized, err := config.ValidateProxy(mode, raw)
	if err != nil {
		a.proxyErr.Set(T("Enter a valid http, https, or socks5 proxy URL without credentials."))
		a.proxyNotice.Set("")
		return
	}
	store := a.cfg()
	if store == nil {
		a.proxyErr.Set(T("Settings are not persisted on this platform"))
		return
	}
	if err := store.SetProxy(mode, normalized); err != nil {
		a.proxyErr.Set(T("Proxy settings could not be saved"))
		a.proxyNotice.Set("")
		return
	}
	a.proxyErr.Set("")
	a.proxyURLIn.Set(normalized)
	a.proxyNotice.Set(T("Proxy settings saved. New connections use this proxy."))
	a.applyProxyToUpdater(mode, normalized)
}

func (a *App) applyProxyToUpdater(mode, proxyURL string) {
	if u, ok := a.updater.(interface{ SetProxy(string, string) }); ok {
		u.SetProxy(mode, proxyURL)
	}
}

func (a *App) discoverSSHHosts() {
	if a.sshDiscover == nil || a.sshBusy.Peek() {
		return
	}
	a.sshBusy.Set(true)
	a.sshErr.Set("")
	a.sshHint.Set("")
	fn := a.sshDiscover
	var candidates []SSHHostCandidate
	var err error
	a.run(func() {
		candidates, err = fn()
		a.post(func() {
			a.sshBusy.Set(false)
			if a.closed {
				return
			}
			if err != nil {
				a.sshErr.Set(T("Could not read SSH host metadata."))
				return
			}
			records := make([]config.SSHHostRecord, 0, len(candidates))
			now := time.Now().UTC().Format(time.RFC3339)
			for _, c := range candidates {
				if strings.TrimSpace(c.Alias) == "" {
					continue
				}
				rec := config.SSHHostRecord{
					Alias:          strings.TrimSpace(c.Alias),
					HostName:       strings.TrimSpace(c.HostName),
					User:           strings.TrimSpace(c.User),
					Port:           strings.TrimSpace(c.Port),
					Source:         "ssh-config",
					LastDiscovered: now,
				}
				records = append(records, rec)
				if store := a.cfg(); store != nil {
					_ = store.AddSSHHost(rec)
				}
				if len(records) >= 64 {
					break
				}
			}
			a.sshHosts.Set(records)
			if len(records) == 0 {
				a.sshHint.Set(T("No concrete SSH host entries were found."))
			} else {
				a.sshHint.Set(Tf("Discovered %d SSH host entries.", len(records)))
			}
		})
	})
}

func (a *App) fillHostFromSSH(rec config.SSHHostRecord) {
	a.editHostID.Set("")
	a.hostFormName.Set(rec.Alias)
	a.hostFormURL.Set("")
	a.hostFormToken.Set("")
	a.hostFormErr.Set("")
	a.pendingSSH = &rec
	a.hostTest.Set(T("SSH metadata filled the host name. Enter the LAN amated URL and token; nothing was connected or saved."))
}

func sshMetaText(rec *config.SSHHostRecord) string {
	if rec == nil {
		return ""
	}
	host := rec.HostName
	if rec.Port != "" && rec.Port != "22" {
		if host != "" {
			host += ":" + rec.Port
		} else {
			host = "port " + rec.Port
		}
	}
	parts := []string{"SSH"}
	if host != "" {
		parts = append(parts, host)
	}
	if rec.User != "" {
		parts = append(parts, rec.User)
	}
	return strings.Join(parts, " · ")
}

func (a *App) releaseKeepAwake() {
	if a.keepAwakeRelease != nil {
		rel := a.keepAwakeRelease
		a.keepAwakeRelease = nil
		a.keepAwakeHeld = false
		rel()
	}
}

func (a *App) setKeepAwakeSetting(enable bool) error {
	if !enable {
		a.releaseKeepAwake()
		a.keepAwakeErr.Set("")
		return nil
	}
	if a.keepAwakeHeld {
		return nil
	}
	if a.keepAwakeProvider == nil {
		return errors.New("keep awake unavailable")
	}
	rel, err := a.keepAwakeProvider()
	if err != nil || rel == nil {
		return errors.New("keep awake failed")
	}
	a.keepAwakeRelease = rel
	a.keepAwakeHeld = true
	a.keepAwakeErr.Set("")
	return nil
}

func (a *App) applyInitialKeepAwake() {
	if a.keepAwake == nil || !a.keepAwake.Peek() || a.keepAwakeInitialized {
		return
	}
	a.keepAwakeInitialized = true
	if a.appActive && a.online.Peek() && a.hasRunningSession() {
		if err := a.setKeepAwakeSetting(true); err != nil {
			a.rollbackKeepAwake()
		}
	}
}

func (a *App) hasRunningSession() bool {
	seen := make(map[string]bool, len(a.sessions.Peek()))
	for _, info := range a.sessions.Peek() {
		seen[info.ID] = true
		status := info.Status
		if th := a.threads[info.ID]; th != nil {
			status = th.Info.Status
		}
		if status == protocol.StatusRunning || status == protocol.StatusNeedsYou {
			return true
		}
	}
	for id, th := range a.threads {
		if seen[id] || th == nil {
			continue
		}
		if th.Info.Status == protocol.StatusRunning || th.Info.Status == protocol.StatusNeedsYou {
			return true
		}
	}
	return false
}

// syncKeepAwake holds the host sleep lease only while the preference is on,
// the app is foregrounded and online, and at least one session is active.
func (a *App) syncKeepAwake() {
	if a.keepAwake == nil || a.closed || a.keepAwakeApplying {
		return
	}
	if !a.keepAwake.Peek() || !a.appActive || !a.online.Peek() || !a.hasRunningSession() {
		a.releaseKeepAwake()
		return
	}
	if a.keepAwakeHeld {
		return
	}
	if err := a.setKeepAwakeSetting(true); err != nil {
		a.rollbackKeepAwake()
	}
}

func (a *App) rollbackKeepAwake() {
	a.keepAwakeApplying = true
	a.keepAwakeRollback = true
	a.keepAwake.Set(false)
	a.cfgSave(func(store *config.Store) error { return store.SetKeepAwake(false) })
	a.keepAwakeApplying = false
	a.keepAwakeErr.Set(T("Keep awake is unavailable on this device; the setting was turned off."))
}

func (a *App) privacyRequired() bool {
	return a.appLocked.Peek() || (a.privacyOnBackground.Peek() && !a.appActive)
}

func (a *App) syncPrivacy() {
	required := a.privacyRequired()
	a.privacyMask.Set(required)
	if a.appLockCtrl != nil {
		a.appLockCtrl.SetProtected(required)
	}
	if a.contentProtect != nil {
		a.contentProtect(required)
	}
}

// SetAppActive tracks foreground/background transitions without stopping
// network work. Backgrounding with app lock enabled immediately covers content.
func (a *App) SetAppActive(active bool) {
	a.appActive = active
	if !active && a.appLockEnabled.Peek() && a.appLockIsUsable() {
		a.appLocked.Set(true)
		a.appLockErr.Set("")
	}
	if !active {
		a.releaseKeepAwake()
	} else {
		a.syncKeepAwake()
	}
	a.syncPrivacy()
}

func (a *App) appLockIsUsable() bool {
	return a.appLockCtrl != nil && a.appLockCtrl.Available()
}

// LockNow covers the UI and requires device authentication to resume.
func (a *App) LockNow() {
	if !a.appLockEnabled.Peek() || !a.appLockIsUsable() {
		return
	}
	a.appLocked.Set(true)
	a.appLockErr.Set("")
	a.syncPrivacy()
}

func (a *App) requestUnlock() {
	if !a.appLocked.Peek() || a.appLockBusy.Peek() {
		return
	}
	if a.appLockCtrl == nil {
		a.appLockErr.Set(T("App lock is unavailable on this device."))
		return
	}
	a.appLockBusy.Set(true)
	a.appLockErr.Set("")
	a.appLockSeq++
	seq := a.appLockSeq
	ctrl := a.appLockCtrl
	ctx := a.workCtxOrBG()
	var err error
	a.run(func() {
		err = ctrl.Unlock(ctx)
		a.post(func() {
			if a.closed || seq != a.appLockSeq {
				return
			}
			a.appLockBusy.Set(false)
			if err != nil {
				a.appLockErr.Set(T("Unlock was canceled or failed."))
				return
			}
			a.appLocked.Set(false)
			a.syncPrivacy()
		})
	})
}

func (a *App) checkAutoLock() {
	if !a.appLockEnabled.Peek() || a.appLocked.Peek() || a.idleTime == nil {
		return
	}
	raw := strings.TrimSpace(a.autoLockIn.Peek())
	minutes := 0
	for _, r := range raw {
		if r < '0' || r > '9' || minutes > 240 {
			minutes = 0
			break
		}
		minutes = minutes*10 + int(r-'0')
	}
	if minutes <= 0 || minutes > 240 {
		return
	}
	if idle := a.idleTime(); idle >= time.Duration(minutes)*time.Minute {
		a.LockNow()
	}
}

// privacyCurtain is the topmost opaque layer; it never stops the connection
// loop, so unlocking resumes the existing stream without reconnecting.
func (a *App) privacyCurtain() {
	ui.DialogBase(a.privacyMask, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Of(s.Width(s.Fill), s.Height(s.Fill),
			s.Background(s.Palette.Background), s.Align(s.Center), s.Justify(s.Center), s.Padding(20)))
		panel.Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
			s.Justify(s.Center), s.Gap(12), s.Padding(20), s.Background(s.Palette.Background)))
		iconTile(iconPty, s.Palette.Accent, 48, 24)
		ui.Text("Amate").Style(s.FontSize(20), s.FontWeight(s.Bold))
		ui.Show(a.appLocked.Get, func() {
			ui.Text(T("Amate is locked")).Style(s.FontSize(15), s.FontWeight(s.Medium))
			ui.Text(T("Unlock to view your conversations and terminals.")).Style(smallMuted)
			ui.Show(func() bool { return a.appLockErr.Get() != "" }, func() {
				ui.Text(a.appLockErr).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
			})
			primaryButton("Unlock").Disabled(a.appLockBusy.Get).OnClick(a.requestUnlock)
		}, func() {
			ui.Text(T("Content hidden while the app is in the background")).Style(smallMuted)
		})
	})
}
