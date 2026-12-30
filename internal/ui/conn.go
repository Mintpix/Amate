// Connection lifecycle: Connect dials the daemon; connHost renders a
// credential-free host:port for the status capsule.
package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"amate/internal/client"
	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// connectIntent says why a dial happens — it decides what a successful
// Health does to the persisted host list:
//
//	intentTransient — env/test backend: never writes the config.
//	intentHost      — dial an already-saved host (startup re-connect,
//	                  picking a host in Settings, Offline Retry):
//	                  only re-selects it on success.
//	intentSave      — the user asked to add/save this host (first-run
//	                  "Connect & Save"): upsert + activate on success.
type connectIntent int

const (
	intentTransient connectIntent = iota
	intentHost
	intentSave
	// intentLocal dials the built-in Local (This Machine) host — the
	// desktop's in-process daemon. Never written to the config.
	intentLocal
)

// localHostName is the display name of the built-in desktop host.
const localHostName = "Local (This Machine)"

// connectReq is an immutable dial request: every field is captured at
// the moment the user acts, so a half-typed edit in the form can never
// leak into an in-flight or retried connect.
type connectReq struct {
	intent    connectIntent
	hostID    string // saved host id for intentHost / upsert id for intentSave
	name      string
	url       string
	token     string
	discovery *config.SSHHostRecord
}

// Connect dials the form's URL as a save-intent connect (the buttons
// that submit the connect/first-run form).
func (a *App) Connect() {
	if a.closed {
		return
	}
	u := strings.TrimSpace(a.daemonURLIn.Peek())
	if u == "" {
		a.connErr.Set("daemon URL is required")
		a.onboardErr.Set("Daemon URL is required")
		return
	}
	if bad := badHostURL(u); bad != "" {
		a.connErr.Set(bad)
		a.onboardErr.Set(bad)
		return
	}
	a.connectAs(connectReq{
		intent: intentSave,
		// The connect dialog / first-run form is not the Settings host
		// editor: never carry an editHostID from an abandoned edit.
		hostID: "",
		name:   strings.TrimSpace(a.hostNameIn.Peek()),
		url:    u,
		token:  strings.TrimSpace(a.tokenIn.Peek()),
	})
}

// badHostURL rejects URLs carrying userinfo, query or fragment — a
// saved host URL is a clean http(s) base only. Returns "", or a short
// reason for the form.
func badHostURL(u string) string {
	p := u
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	parsed, err := url.Parse(p)
	if err != nil || parsed.Hostname() == "" {
		return "Invalid daemon URL"
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "URL must be a plain host address (no userinfo/query)"
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "URL must be http or https"
	}
	return ""
}

// connectLocal dials the built-in Local (This Machine) host — the
// desktop's in-process daemon. Transient: it never lands in the
// config; a saved remote stays the user's selected host for next run.
func (a *App) connectLocal() {
	if !a.localAvailable() || a.closed {
		return
	}
	// Already connected to Local: activating it again is a true no-op.
	if a.isConnectedURL(a.localURL) {
		return
	}
	a.closeSettings()
	a.connectAs(connectReq{
		intent: intentLocal,
		name:   localHostName,
		url:    a.localURL,
		token:  a.localToken,
	})
}

// isConnectedURL reports whether url is the currently healthy
// connection — the single source of truth for the Active marker and
// the Local status dot. Call it inside reactive bindings/Show.
func (a *App) isConnectedURL(u string) bool {
	return u != "" && a.connState.Get() == "online" && a.connectedURL.Get() == u
}

// RetryHost re-dials the last request's endpoint with its own
// identity — the Offline card's Retry button. It cannot be polluted
// by edits to the form or a different host being typed meanwhile.
func (a *App) RetryHost() {
	req := a.lastReq
	if req.url == "" {
		return
	}
	a.connectAs(req)
}

// connectAs starts a dial for an immutable request.
func (a *App) connectAs(req connectReq) {
	if req.url == "" {
		return
	}
	a.lastReq = req
	a.connURL, a.connToken = req.url, req.token
	a.connectedURL.Set("")
	a.endpointIn.Set(req.url)
	a.hostName.Set(firstNonEmpty(req.name, connHost(req.url)))
	a.connState.Set("connecting")
	a.offlineDetail.Set(false) // new dial re-folds the error details
	mode, proxyURL := "system", ""
	if s := a.cfg(); s != nil {
		mode, proxyURL = s.Proxy()
	}
	c, err := client.NewWithProxy(req.url, req.token, mode, proxyURL)
	if err != nil {
		a.connErr.Set("Invalid proxy configuration")
		a.connDetail.Set("outbound proxy settings are invalid")
		a.connState.Set("offline")
		return
	}
	a.beginWith(c, req)
}

// connFailure classifies a dial failure into a summary and a detail
// line without ever echoing credentials. Auth and HTTP failures are
// named explicitly so a wrong token never looks like an unreachable
// host.
func connFailure(rawurl string, err error) (summary, detail string) {
	host := connHost(rawurl)
	if err != nil {
		if he, ok := errors.AsType[*client.HTTPError](err); ok {
			if he.IsUnauthorized() {
				return "Token rejected by " + host,
					fmt.Sprintf("host answered HTTP %d — the bearer token is missing or wrong", he.Status)
			}
			return fmt.Sprintf("Host %s answered HTTP %d", host, he.Status),
				"the daemon refused the request; check its logs"
		}
	}
	return "Cannot reach " + host, safeDetail(err)
}

// safeDetail returns a short dial-failure reason safe to display —
// never the raw error string, which can echo the URL (with userinfo)
// or the token.
func safeDetail(err error) string {
	if err == nil {
		return "dial failed"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "dial timed out"
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "host not found"
	}
	if ne, ok := errors.AsType[*net.OpError](err); ok {
		if se, ok := errors.AsType[*os.SyscallError](ne.Err); ok {
			return se.Syscall + ": " + se.Err.Error()
		}
		return ne.Op + " failed"
	}
	return "dial failed"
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

// begin wires a backend with the transient intent — used by Start for
// an already-injected backend (env/tests).
func (a *App) begin(b Backend) {
	req := connectReq{intent: intentTransient, url: a.connURL, token: a.connToken}
	if a.localAvailable() && a.connURL == a.localURL {
		req.intent = intentLocal
		req.name = localHostName
	}
	a.beginWith(b, req)
}

func (a *App) beginWith(b Backend, req connectReq) {
	// Host switches invalidate any in-flight notification lookup; keep a
	// pending click only when it targets the host now being dialed.
	targetHost := a.hostKeyForReq(req)
	a.notifySeq++
	if a.pendingOpenSession != "" && a.pendingOpenHost != "" && a.pendingOpenHost != targetHost {
		a.pendingOpenSession = ""
		a.pendingOpenHost = ""
	}
	if a.pendingOpenSession == "" {
		a.pendingOpenHost = ""
	}
	if oldID := a.activeID.Peek(); oldID != "" {
		a.persistActiveDraft()
		a.saveReadingPosition(oldID)
	}
	// Switching (or attempting) a connection clears the previous host's
	// workspace groups immediately; the target host key is published
	// only after Health succeeds so an offline/unconnected window never
	// shows the target host's groups.
	a.hostKey.Set("")
	a.hostInfo.Set(&protocol.HostInfo{})
	a.hostInfoErr.Set("")
	a.skillSeq++
	a.skillInfo.Set(protocol.SkillStatus{})
	a.skillBusy.Set(false)
	a.skillInstalling.Set(false)
	a.skillErr.Set("")
	a.skillNotice.Set("")
	a.setHostTest("", false)
	a.connGen++
	gen := a.connGen
	a.backend = b
	a.stopWork()
	a.closeAllTerminals()
	a.threads = map[string]*SessionThread{}
	a.views = map[string]*ThreadView{}
	a.drafts = map[string]string{}
	a.pendingImages.Set(nil)
	a.resetImageState()
	a.imageRev.Set(a.imageRev.Peek() + 1)
	a.sessions.Set(nil)
	a.needsYou.Set(nil)
	a.activeID.Set("")
	a.inspector.Set(paneNone)
	a.sheetOpen.Set(false)
	a.drawerOpen.Set(false)
	a.retainedHistory = map[string]bool{}
	a.resumeContextMissing = map[string]bool{}
	a.historyOpen.Set(false)
	a.historyList.Set(nil)
	a.historyErr.Set("")
	a.connErr.Set("")
	a.clearActionError()
	a.connDetail.Set("")
	a.hostHealth.Set("unknown")
	a.authState.Set("unknown")
	a.streamState.Set("idle")
	a.online.Set(false)
	a.syncKeepAwake()
	a.connectedURL.Set("")
	a.sessionsErr.Set("")
	a.changeQueued.Store(false)
	a.healthChecking.Store(false)
	a.eventsForGen = 0
	a.eventsDisabled = false
	a.eventsLive = false
	a.loopGen = 0
	a.lastPoll = time.Time{}
	a.lastDraftFlush = time.Time{}
	a.readSeenID, a.readSeenY = "", 0
	a.readSavedID, a.readSavedY = "", 0
	a.composer.Set("")
	a.approvalIn = map[string]*ui.Signal[string]{}
	a.threadsVer.Set(0)
	a.sessionsVer.Set(0)
	a.sidebarMeta = map[string]string{}
	a.notifiedStatus = map[string]protocol.SessionStatus{}
	a.sessionsSeq = 0
	a.needsSeq = 0
	// Switching hosts invalidates every in-flight directory listing and
	// clears the picker + previous host's new-session cwd.
	a.dirSeq++
	a.dirReturnNew = false
	a.dirOpen.Set(false)
	a.dirPath.Set("")
	a.dirEntry.Set("")
	a.dirParent.Set("")
	a.dirFilter.Set("")
	a.dirErr.Set("")
	a.dirEntries.Set(nil)
	a.dirRoots.Set(nil)
	a.dirLoading.Set(false)
	a.dirReady.Set(false)
	a.cwdIn.Set("")
	a.hostInfoBusy.Set(false)
	a.cancelNewSessionRequest()
	a.newSessDlg.Set(false)
	a.newSessErr.Set("")

	ctx := a.newWorkCtx()
	a.run(func() {
		_, err := b.Health(ctx)
		a.post(func() {
			if !a.live(gen) {
				return
			}
			if err != nil {
				// Short summary for the UI; the raw error stays in the
				// expandable detail — never as a red wall in the sidebar.
				summary, detail := connFailure(req.url, err)
				a.connErr.Set(summary)
				a.connDetail.Set(detail)
				if he, ok := errors.AsType[*client.HTTPError](err); ok && he.IsUnauthorized() {
					a.hostHealth.Set("healthy")
					a.authState.Set("rejected")
				} else {
					a.hostHealth.Set("unreachable")
					a.authState.Set("unknown")
				}
				// A never-configured app on mobile stays in setup: the
				// first-run card shows the failure inside the form. An app
				// with a saved host, or a desktop remote dial failing while
				// Local is available (Settings add / env endpoint), goes
				// offline so Switch to Local is always reachable.
				desktopRemote := a.localAvailable() && req.url != a.localURL && req.intent != intentLocal
				if a.hasSavedHost() || desktopRemote {
					a.connState.Set("offline")
				} else {
					a.connState.Set("setup")
					a.onboardErr.Set(summary)
				}
				// The settings host form also surfaces the failure.
				a.hostFormErr.Set(summary)
				return
			}
			a.connErr.Set("")
			a.connDetail.Set("")
			a.onboardErr.Set("")
			a.hostHealth.Set("healthy")
			a.authState.Set("ok")
			a.streamState.Set("idle")
			a.connState.Set("online")
			a.online.Set(true)
			a.connectedURL.Set(req.url)
			a.hostKey.Set(a.hostKeyForReq(req))
			a.applyConnectIntent(req)
			a.refreshSessions(gen, b)
			a.refreshNeedsYou(gen, b)
			a.refreshHostInfo(gen, b)
			a.refreshSkillStatus(gen, b)
			a.startConnectionLoop(gen, b)
		})
		if a.onHealthPosted != nil {
			a.onHealthPosted(gen)
		}
	})
}

// hasSavedHost reports whether any host is configured (an active one,
// or the request itself naming a known host).
func (a *App) hasSavedHost() bool {
	if s := a.cfg(); s != nil {
		if _, ok := s.ActiveHost(); ok {
			return true
		}
		for _, h := range s.Hosts() {
			if h.URL == a.connURL {
				return true
			}
		}
	}
	return false
}

// applyConnectIntent persists what a successful dial should:
// intentSave upserts + activates; intentRetry re-selects the active
// host; intentTransient writes nothing.
func (a *App) applyConnectIntent(req connectReq) {
	s := a.cfg()
	if s == nil {
		return
	}
	switch req.intent {
	case intentSave:
		h, err := s.UpsertAndActivate(config.HostConfig{
			ID:    req.hostID,
			Name:  req.name,
			URL:   req.url,
			Token: req.token,
		})
		if err != nil {
			// The CONNECT succeeded — only persistence failed. The host
			// is dialed now but won't be remembered; say so plainly.
			a.persistErr.Set("Connected, but the host could not be saved — settings won't survive a restart")
			a.hostName.Set(firstNonEmpty(req.name, connHost(req.url)))
		} else {
			a.persistErr.Set("")
			a.hostName.Set(firstNonEmpty(h.Name, connHost(h.URL)))
			a.clearHostForm()
			a.hostFormErr.Set("")
			a.reloadHosts()
			if req.discovery != nil && h.ID != "" {
				a.cfgSave(func(st *config.Store) error { return st.SetHostDiscovery(h.ID, req.discovery) })
				a.reloadHosts()
			}
		}
	case intentHost, intentLocal:
		// Switching hosts abandons any half-finished edit: never let
		// an old token/id ride a later submit.
		a.clearHostForm()
		a.hostFormErr.Set("")
		if req.hostID != "" {
			if cur, ok := s.ActiveHost(); !ok || cur.ID != req.hostID {
				if err := s.SetActiveHost(req.hostID); err != nil {
					a.persistErr.Set("Connected, but the host selection could not be saved")
				} else {
					a.persistErr.Set("")
				}
			}
		}
		// Identity comes from the REQUEST that just dialed — not the
		// stored active host, which may still be a different host when
		// the write above failed.
		if h, ok := s.ActiveHost(); ok && h.ID == req.hostID {
			a.hostName.Set(firstNonEmpty(h.Name, connHost(h.URL)))
		} else {
			a.hostName.Set(firstNonEmpty(req.name, connHost(req.url)))
		}
	case intentTransient:
		// Env / test endpoint: never persist anything, but show the
		// connected endpoint's name if it matches a saved host.
		name := ""
		for _, h := range s.Hosts() {
			if h.URL == req.url {
				name = h.Name
				break
			}
		}
		a.hostName.Set(firstNonEmpty(name, connHost(req.url)))
	}
}
