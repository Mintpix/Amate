// Command amate-app is the MyGo v1 client of Amate: native UI for
// macOS, Windows and Android that talks to amated on the LAN. It holds
// no host-only dependencies: the daemon surface is internal/client
// (pure HTTP+SSE) and the UI is internal/ui.
package main

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"amate/internal/config"
	amateui "amate/internal/ui"
)

// nativeThemeFor picks the native window appearance from the persisted
// scheme: both legacy "light" and the canonical github-light scheme are
// light; all other (dark) schemes keep the dark title bar.
func nativeThemeFor(store *config.Store) mygo.ThemeSource {
	if store != nil && store.ThemeName() == config.ThemeGitHubLight {
		return mygo.ThemeLight
	}
	return mygo.ThemeDark
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--local-daemon" {
		os.Exit(runDetachedLocalDaemon())
	}
	// Dedicated hook argument dispatch happens before MyGo or Local
	// initialization so an agent hook never opens the GUI window.
	if handled, code := maybeForwardHook(os.Args, os.Stdin, os.Stdout); handled {
		os.Exit(code)
	}
	a := amateui.NewApp()
	a.SetPreferredLanguagesSource(mygo.App.PreferredLanguages)
	// Persisted hosts/settings; degrades to memory-only where the
	// platform has no config dir.
	store := config.Open()
	// Host integrations install privacy defaults and the unlock bridge
	// before settings load so a first launch with app lock starts locked.
	configurePlatformIntegrations(a, store)
	a.SetConfigStore(store)
	// LAN connection: an explicit env endpoint wins (tests, kiosks);
	// otherwise the saved active host is used, and with neither the
	// app stays unconfigured — the first-run card asks instead of
	// auto-dialing anything. No QR pairing.
	if url := os.Getenv("AMATE_DAEMON_URL"); url != "" {
		a.SetEndpoint(url, os.Getenv("AMATE_TOKEN"))
	}

	// Desktop Local (This Machine): an in-process amated on
	// 127.0.0.1:0 with a memory-only token — zero config, no port
	// conflicts. Mobile builds get a no-op. Registered as the built-in
	// host; the app auto-connects to it on first run when no env
	// endpoint and no saved host are set.
	piOverride, agyOverride := store.AgentPaths()
	local := newLocalDaemonRunner(a, store, piOverride, agyOverride)
	local.start()
	defer local.close()
	a.SetOnRestartServer(local.restart)
	a.SetOnKeepServerRunning(func(bool) {
		if a.LocalAvailable() {
			local.restart()
		}
	})
	configureOpenAtLogin(a, store)
	configureImagePicker(a)
	configureFileTransferPickers(a)
	a.SetUpdater(newHostUpdater())
	a.SetOnAgentPathsChange(local.updateAgentPaths)

	notifyCtx, cancelNotify := context.WithCancel(context.Background())
	defer cancelNotify()
	a.SetOnNotify(func(id, title, body string) {
		if !mygo.NotificationsSupported() {
			return
		}
		// Show waits for the macOS permission answer; keep it off the
		// UI thread so the first status change never freezes the window.
		go func() {
			err := mygo.NewNotification(mygo.NotificationOptions{
				ID:    id,
				Title: title,
				Body:  body,
				Group: "amate-sessions",
			}).ShowContext(notifyCtx)
			if err == nil || errors.Is(err, mygo.ErrNotificationsDenied) ||
				errors.Is(err, context.Canceled) {
				return
			}
			log.Printf("amate: notification failed: %v", err)
		}()
	})
	mygo.App.OnNotificationClick(func(id string) {
		a.OpenNotificationID(id)
	})
	mygo.App.OnDidBecomeActive(func() {
		mygo.ClearNotifications()
		a.SetAppActive(true)
		a.WindowActivated()
	})
	mygo.App.OnDidResignActive(func() {
		a.SetAppActive(false)
	})
	mygo.Power.OnSuspend(func() { a.SetAppActive(false) })
	mygo.Power.OnResume(func() { a.SetAppActive(true) })
	mygo.Power.OnLockScreen(func() { a.SetAppActive(false) })
	mygo.Power.OnUnlockScreen(func() { a.SetAppActive(true) })
	quitConfirmed := false
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding || quitConfirmed {
			return
		}
		if reason := a.QuitRiskText(); reason != "" {
			e.PreventDefault()
			a.OpenQuitConfirm(reason)
		}
	})
	a.SetOnQuit(func() {
		quitConfirmed = true
		mygo.App.Quit()
	})

	// The saved theme drives the native window's appearance so the
	// title bar and window chrome blend; the in-app toggle follows it
	// live.
	mygo.Theme.SetSource(nativeThemeFor(store))
	a.SetOnThemeChange(func(dark bool) {
		if dark {
			mygo.Theme.SetSource(mygo.ThemeDark)
		} else {
			mygo.Theme.SetSource(mygo.ThemeLight)
		}
	})

	mygo.App.WhenReady(func() {
		// The desktop bridge may load libghostty-vt only on a real
		// window; headless testers keep the pure-Go fallback.
		a.SetLiveWindow(true)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "Amate",
			Width:           1280,
			Height:          720,
			MinWidth:        360,
			MinHeight:       480,
			StateKey:        "main",
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			TitleBarHeight:  38,
			BackgroundColor: "light-dark(#f5f5f7, #0d1117)",
			Content:         ui.View(a.View),
		})
		a.SetContentProtectionHook(func(v bool) { win.SetContentProtection(v) })
	})
	runErr := mygo.App.Run()
	// Always release resources, even when the run returned an error.
	cancelNotify()
	a.Close()
	local.close()
	if runErr != nil {
		log.Printf("amate: %v", runErr)
		os.Exit(1)
	}
}
