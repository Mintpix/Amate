// Explicit host connection transfer: a single copyable text line and
// local LAN candidate addresses. No clipboard read happens except from
// an explicit click handler; tokens never enter logs or URLs.
package ui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"strings"

	"amate/internal/config"
)

const (
	hostLinePrefix = "amate connect "
	maxHostLineLen = 16 << 10
)

type hostLinePayload struct {
	Name  string `json:"name,omitempty"`
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// encodeHostLine builds the plain text line shared between devices. It
// deliberately uses no custom URL scheme so the token cannot end up in
// browser history or an OS URL handler.
func encodeHostLine(name, rawURL, token string) string {
	b, err := json.Marshal(hostLinePayload{
		Name:  strings.TrimSpace(name),
		URL:   strings.TrimSpace(rawURL),
		Token: strings.TrimSpace(token),
	})
	if err != nil {
		return ""
	}
	return hostLinePrefix + string(b)
}

func hostTextHasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func normalizeHostURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u != "" && !strings.Contains(u, "://") {
		u = "http://" + u
	}
	return u
}

// parseHostLine validates a pasted connection line without echoing its
// contents in errors. Invalid input returns ok=false.
func parseHostLine(text string) (name, rawURL, token string, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxHostLineLen || !strings.HasPrefix(text, hostLinePrefix) {
		return "", "", "", false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(text, hostLinePrefix))
	if raw == "" {
		return "", "", "", false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var payload hostLinePayload
	if err := dec.Decode(&payload); err != nil {
		return "", "", "", false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", "", "", false
	}
	name = strings.TrimSpace(payload.Name)
	rawURL = normalizeHostURL(payload.URL)
	token = strings.TrimSpace(payload.Token)
	if rawURL == "" || badHostURL(rawURL) != "" {
		return "", "", "", false
	}
	if len(name) > 200 || len(token) > 4096 || hostTextHasControl(name) || hostTextHasControl(token) {
		return "", "", "", false
	}
	return name, rawURL, token, true
}

// generateAmatedLANCommand creates a fresh one-shot bearer token and
// returns a shell command to run a LAN-reachable amated. The token is
// only placed in the returned command (copied to the clipboard on an
// explicit click), never persisted or logged by Amate.
func generateAmatedLANCommand() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "amated --addr 0.0.0.0:7777 --token " + hex.EncodeToString(b), nil
}

func candidateHostURL(host, port string) string {
	return "http://" + net.JoinHostPort(host, port)
}

func (a *App) clipboardText() string {
	if a.ctx == nil {
		return ""
	}
	return a.ctx.Clipboard().Text()
}

func (a *App) writeClipboard(text string) bool {
	if a.ctx == nil || text == "" {
		return false
	}
	a.ctx.WriteClipboard(text)
	return true
}

func (a *App) copyHostConnection(h config.HostConfig) {
	line := encodeHostLine(h.Name, h.URL, h.Token)
	if !a.writeClipboard(line) {
		a.hostTest.Set(T("Could not copy connection details"))
		return
	}
	label := firstNonEmpty(h.Name, connHost(h.URL))
	a.hostTest.Set(Tf("Connection details copied for %s", label))
}

// pasteConnectionDetailsFirstRun fills the first-run (or connect
// dialog) fields from the clipboard on explicit user action.
func (a *App) pasteConnectionDetailsFields() {
	name, url, token, ok := parseHostLine(a.clipboardText())
	if !ok {
		a.onboardErr.Set(T("That is not an Amate connection line"))
		a.connErr.Set(T("That is not an Amate connection line"))
		return
	}
	a.hostNameIn.Set(name)
	a.daemonURLIn.Set(url)
	a.tokenIn.Set(token)
	a.onboardErr.Set("")
	a.connErr.Set("")
}

// pasteConnectionDetailsHostForm fills the Settings add-host form and
// exits edit mode so the pasted host adds as a new record.
func (a *App) pasteConnectionDetailsHostForm() {
	name, url, token, ok := parseHostLine(a.clipboardText())
	if !ok {
		a.hostFormErr.Set(T("That is not an Amate connection line"))
		return
	}
	a.editHostID.Set("")
	a.hostFormName.Set(name)
	a.hostFormURL.Set(url)
	a.hostFormToken.Set(token)
	a.hostFormErr.Set("")
	a.hostTest.Set(T("Connection details pasted — review and save"))
}

func (a *App) copyAmatedLANCommand() {
	cmd, err := generateAmatedLANCommand()
	if err != nil || !a.writeClipboard(cmd) {
		a.hostTest.Set(T("Could not generate the LAN command"))
		return
	}
	a.hostTest.Set(T("LAN command copied — run it on this machine, then add that host and share its details"))
}
