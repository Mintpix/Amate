// Command amate-app is the MyGo v1 client of Amate: native UI for
// macOS, Windows and Android that talks to amated on the LAN. It holds
// no host-only dependencies: the daemon surface is internal/client
// (pure HTTP+SSE) and the UI is internal/ui.
package main

import (
	"context"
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
	// Dedicated hook argument dispatch happens before MyGo or Local
	// initialization so an agent hook never opens the GUI window.
	if handled, code := maybeForwardHook(os.Args, os.Stdin, os.Stdout); handled {
		os.Exit(code)
	}
	a := amateui.NewApp()
	// Persisted hosts/settings; degrades to memory-only where the
	// platform has no config dir.
	store := config.Open()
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
	localCtx, cancelLocal := context.WithCancel(context.Background())
	defer cancelLocal()
	var stopLocal func()
	var updateLocalPaths func(string, string)
	piOverride, agyOverride := store.AgentPaths()
	localURL, localToken, update, stop, lerr := startLocalDaemonManaged(localCtx, piOverride, agyOverride)
	if lerr != nil {
		log.Printf("amate: local daemon unavailable: %v", lerr)
	} else {
		stopLocal = stop
		updateLocalPaths = update
		a.SetLocalEndpoint(localURL, localToken)
	}
	a.SetOnAgentPathsChange(func(piPath, agyPath string) {
		// Update the running Local manager in place: endpoint, token and
		// live sessions stay intact; only HostInfo and new sessions see
		// the new executable paths.
		if updateLocalPaths != nil {
			updateLocalPaths(piPath, agyPath)
		}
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
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "Amate",
			Width:           1280,
			Height:          720,
			MinWidth:        360,
			MinHeight:       480,
			StateKey:        "main",
			BackgroundColor: "light-dark(#f5f5f7, #0d1117)",
			Content:         ui.View(a.View),
		})
	})
	runErr := mygo.App.Run()
	// Always release resources, even when the run returned an error.
	a.Close()
	cancelLocal()
	if stopLocal != nil {
		stopLocal()
	}
	if runErr != nil {
		log.Printf("amate: %v", runErr)
		os.Exit(1)
	}
}
