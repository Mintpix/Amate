// Connection lifecycle: Connect dials the daemon; connHost renders a
// credential-free host:port for the status capsule.
package ui

import (
	"net/url"
	"strings"

	"amate/internal/client"

	"github.com/egoist/mygo/ui"
)

func (a *App) Connect() {
	if a.closed {
		return
	}
	url := strings.TrimSpace(a.daemonURLIn.Peek())
	if url == "" {
		a.connErr.Set("daemon URL is required")
		return
	}
	// An explicitly cleared token means "no bearer token"; it must not
	// resurrect the previous daemon's credential for a different URL.
	token := strings.TrimSpace(a.tokenIn.Peek())
	a.connURL, a.connToken = url, token
	a.endpointIn.Set(url)
	a.begin(client.New(url, token))
}

// connHost shortens a daemon URL to host[:port] for display, dropping
// any scheme, userinfo, path or query. Unparsable or empty input
// shows a safe placeholder, never the raw URL.
func connHost(rawurl string) string {
	u := strings.TrimSpace(rawurl)
	if u == "" {
		return "daemon"
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Hostname() == "" {
		return "daemon"
	}
	host := parsed.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + portSuffix(parsed.Port())
}

func portSuffix(p string) string {
	if p == "" {
		return ""
	}
	return ":" + p
}

func (a *App) begin(b Backend) {
	a.connGen++
	gen := a.connGen
	a.backend = b
	a.stopWork()
	a.closeAllTerminals()
	a.threads = map[string]*SessionThread{}
	a.views = map[string]*ThreadView{}
	a.drafts = map[string]string{}
	a.sessions.Set(nil)
	a.needsYou.Set(nil)
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.drawerOpen.Set(false)
	a.connErr.Set("")
	a.online.Set(false)
	a.sessionsErr.Set("")
	a.composer.Set("")
	a.approvalIn = map[string]*ui.Signal[string]{}
	a.threadsVer.Set(0)
	a.sessionsSeq = 0
	a.needsSeq = 0

	ctx := a.newWorkCtx()
	a.run(func() {
		_, err := b.Health(ctx)
		a.post(func() {
			if !a.live(gen) {
				return
			}
			if err != nil {
				a.connErr.Set(err.Error())
				return
			}
			a.online.Set(true)
			a.refreshSessions(gen, b)
			a.refreshNeedsYou(gen, b)
			a.startPoll(gen, b)
		})
	})
}
