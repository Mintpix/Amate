// Command amate-app is the MyGo v1 client of Amate: native UI for
// macOS, Windows and Android that talks to amated on the LAN. It holds
// no host-only dependencies: the daemon surface is internal/client
// (pure HTTP+SSE) and the UI is internal/ui.
package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	amateui "amate/internal/ui"
)

func main() {
	a := amateui.NewApp()
	// LAN connection: env-configurable, overridable live in the app's
	// connect bar. No QR pairing.
	url := os.Getenv("AMATE_DAEMON_URL")
	if url == "" {
		url = "http://127.0.0.1:7777"
	}
	a.SetEndpoint(url, os.Getenv("AMATE_TOKEN"))

	// The app's own dark UI drives the native window's appearance so
	// the title bar and window chrome blend with the dark theme; the
	// in-app toggle stays live and follows the user anyway.
	mygo.Theme.SetSource(mygo.ThemeDark)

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
			BackgroundColor: "#0d1117",
			Content:         ui.View(a.View),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	a.Close()
}
