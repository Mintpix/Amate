package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"
)

func TestHostLineRoundTripAndValidation(t *testing.T) {
	line := encodeHostLine("NixOS box", "192.168.1.20:7777", "tok-secret")
	if !strings.HasPrefix(line, "amate connect ") || strings.Contains(line, "amate://") {
		t.Fatalf("encoded line = %q", line)
	}
	name, url, token, ok := parseHostLine(line)
	if !ok || name != "NixOS box" || url != "http://192.168.1.20:7777" || token != "tok-secret" {
		t.Fatalf("round trip = (%q,%q,%q,%v)", name, url, token, ok)
	}
	if _, _, _, ok := parseHostLine("not a connection line"); ok {
		t.Fatal("garbage accepted as connection line")
	}
	if _, _, _, ok := parseHostLine(`amate connect {"url":"http://x:7777","token":"t","extra":1}`); ok {
		t.Fatal("unknown field accepted")
	}
	if _, _, _, ok := parseHostLine(`amate connect {"url":"http://user:pw@x:7777","token":"t"}`); ok {
		t.Fatal("userinfo URL accepted")
	}
	if _, _, _, ok := parseHostLine(`amate connect {"url":"http://x:7777?token=t","token":"t"}`); ok {
		t.Fatal("query URL accepted")
	}
	if _, _, _, ok := parseHostLine("amate connect {\"url\":\"http://x:7777\",\"token\":\"a\\nb\"}"); ok {
		t.Fatal("control char token accepted")
	}
}

func TestSavedHostCopyThenFirstRunPaste(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	h, err := store.UpsertHost(config.HostConfig{Name: "nixos-box", URL: "http://192.168.1.20:7777", Token: "tok-secret"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SetActiveHost(h.ID)

	a := NewApp()
	a.SetConfigStore(store)
	a.SetBackend(newMock())
	a.SetAsync(true)
	a.started = true
	a.connGen = 1
	a.connURL = h.URL
	a.connToken = h.Token
	a.connState.Set("online")
	a.hostHealth.Set("healthy")
	a.authState.Set("ok")
	a.online.Set(true)
	a.connectedURL.Set(h.URL)
	a.hostKey.Set(endpointIdentity(h.URL))
	a.settingsOpen.Set(true)
	a.settingsTab.Set(0)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 900, 700)
	tt.Frame()

	click(t, tt, "Copy connection details for nixos-box")
	code := tt.Clipboard()
	if !strings.HasPrefix(code, "amate connect ") {
		t.Fatalf("clipboard = %q", code)
	}
	if strings.Contains(code, "http://user") {
		t.Fatalf("unexpected URL in code: %q", code)
	}
	if parsedName, parsedURL, parsedToken, ok := parseHostLine(code); !ok ||
		parsedName != "nixos-box" || parsedURL != h.URL || parsedToken != h.Token {
		t.Fatalf("copied code did not parse: %q", code)
	}

	// A fresh app on the "phone" pastes the explicit connection line
	// into first-run fields without dialing.
	fresh := NewApp()
	fresh.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "fresh.json")))
	fresh.SetAsync(true)
	fresh.newWorkCtx()
	t.Cleanup(fresh.Close)
	ftt := newTester(t, fresh.View, 800, 600)
	ftt.Frame()
	ftt.SetClipboard(code)
	click(t, ftt, "Paste connection details")
	if fresh.daemonURLIn.Peek() != h.URL || fresh.tokenIn.Peek() != h.Token ||
		fresh.hostNameIn.Peek() != "nixos-box" {
		t.Fatalf("pasted fields = (%q,%q,%q)", fresh.hostNameIn.Peek(), fresh.daemonURLIn.Peek(), fresh.tokenIn.Peek())
	}
	if fresh.connState.Peek() != "setup" || fresh.backend != nil {
		t.Fatalf("paste dialed unexpectedly: state=%q backend=%v", fresh.connState.Peek(), fresh.backend)
	}

	ftt.SetClipboard("garbage with tok-secret")
	click(t, ftt, "Paste connection details")
	if !strings.Contains(fresh.onboardErr.Peek(), "not an Amate connection") {
		t.Fatalf("bad paste error = %q", fresh.onboardErr.Peek())
	}
	if strings.Contains(fresh.onboardErr.Peek(), "tok-secret") {
		t.Fatalf("bad paste echoed token: %q", fresh.onboardErr.Peek())
	}
}

func TestSettingsHostFormPastesConnectionDetailsWithoutDialing(t *testing.T) {
	a := NewApp()
	a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
	a.SetAsync(true)
	a.started = true
	a.connGen = 1
	a.settingsOpen.Set(true)
	a.settingsTab.Set(0)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 900, 700)
	tt.Frame()

	line := encodeHostLine("lab-box", "http://192.168.1.44:7777", "tok-lab")
	tt.SetClipboard(line)
	click(t, tt, "Paste connection details")
	if a.hostFormName.Peek() != "lab-box" || a.hostFormURL.Peek() != "http://192.168.1.44:7777" ||
		a.hostFormToken.Peek() != "tok-lab" || a.editHostID.Peek() != "" {
		t.Fatalf("host form = (%q,%q,%q) edit=%q", a.hostFormName.Peek(), a.hostFormURL.Peek(),
			a.hostFormToken.Peek(), a.editHostID.Peek())
	}
	if a.backend != nil || a.connState.Peek() != "setup" {
		t.Fatalf("paste dialed: backend=%v state=%q", a.backend, a.connState.Peek())
	}

	tt.SetClipboard("not-a-line tok-lab")
	click(t, tt, "Paste connection details")
	if a.hostFormURL.Peek() != "http://192.168.1.44:7777" {
		t.Fatal("invalid paste overwrote host form URL")
	}
	if !strings.Contains(a.hostFormErr.Peek(), "not an Amate connection") {
		t.Fatalf("invalid paste error = %q", a.hostFormErr.Peek())
	}
}

func TestFirstRunSecondaryActionsStayCentered(t *testing.T) {
	for _, viewport := range []struct {
		name string
		w, h float32
	}{
		{name: "phone", w: 390, h: 600},
		{name: "desktop", w: 1280, h: 800},
	} {
		t.Run(viewport.name, func(t *testing.T) {
			a := NewApp()
			a.SetConfigStore(config.OpenPath(filepath.Join(t.TempDir(), "config.json")))
			a.SetAsync(true)
			t.Cleanup(a.Close)
			tt := newTester(t, a.View, viewport.w, viewport.h)
			tt.Frame()

			primary, ok := tt.Find("Connect & Save")
			if !ok {
				t.Fatalf("first-run primary button missing: %v", tt.Texts())
			}
			wantCenter := primary.X + primary.W/2
			for _, label := range []string{"Paste connection details", "Use local daemon"} {
				button, ok := tt.Find(label)
				if !ok {
					t.Fatalf("first-run secondary button %q missing: %v", label, tt.Texts())
				}
				center := button.X + button.W/2
				if delta := center - wantCenter; delta < -1 || delta > 1 {
					t.Errorf("%s center x=%0.1f, primary center x=%0.1f", label, center, wantCenter)
				}
			}
		})
	}
}

func TestLocalCardHidesLANAddressesAndCopiesCommandOnDemand(t *testing.T) {
	url := "http://127.0.0.1:51234"
	store := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	m := newMock()
	m.hostInfo = protocol.HostInfo{
		OS: "linux", Arch: "amd64", Addresses: []string{"10.0.0.5", "192.168.1.20"},
	}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint(url, "loctok")
	a.SetEndpoint(url, "loctok")
	a.SetBackend(m)
	a.SetAsync(true)
	a.started = true
	a.connGen = 1
	a.connURL = url
	a.connToken = "loctok"
	a.connState.Set("online")
	a.hostHealth.Set("healthy")
	a.authState.Set("ok")
	a.online.Set(true)
	a.connectedURL.Set(url)
	a.hostKey.Set("local")
	hi := m.hostInfo
	a.hostInfo.Set(&hi)
	a.settingsOpen.Set(true)
	a.settingsTab.Set(0)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 900, 700)
	tt.Frame()

	all := strings.Join(tt.Texts(), "\n")
	if strings.Contains(all, "This machine's LAN addresses") ||
		strings.Contains(all, "http://10.0.0.5:7777") || strings.Contains(all, "http://192.168.1.20:7777") {
		t.Fatalf("LAN addresses must stay hidden by default: %q", tt.Texts())
	}
	if _, ok := tt.Find("Copy amated command"); ok {
		t.Fatal("Copy amated command must live behind Advanced")
	}
	scrollSettingsToLabel(t, tt, "Advanced")
	click(t, tt, "Advanced")
	waitUI(t, tt, func() bool { return textsHave(tt, "Server administration") })
	scrollSettingsToLabel(t, tt, "Copy amated command")
	click(t, tt, "Copy amated command")
	first := tt.Clipboard()
	const prefix = "amated --addr 0.0.0.0:7777 --token "
	if !strings.HasPrefix(first, prefix) {
		t.Fatalf("copied command = %q", first)
	}
	tok1 := strings.TrimPrefix(first, prefix)
	if len(tok1) != 48 {
		t.Fatalf("generated token length = %d", len(tok1))
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), tok1) {
		t.Fatal("generated token leaked into visible UI text")
	}
	scrollSettingsToLabel(t, tt, "Copy amated command")
	click(t, tt, "Copy amated command")
	second := tt.Clipboard()
	if second == first || !strings.HasPrefix(second, prefix) {
		t.Fatalf("second command should use a fresh token: %q", second)
	}
}
