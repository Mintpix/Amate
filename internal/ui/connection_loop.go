// Connection health, adaptive conversation refresh, and global
// session-change streaming.
package ui

import (
	"context"
	"errors"
	"net"
	"net/url"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
)

// connectionStateKey derives the single status-light value from three
// independent states: host reachability, bearer auth acceptance, and
// the active session stream state.
func (a *App) connectionStateKey() string {
	if a.authState != nil && a.authState.Get() == "rejected" {
		return "token-rejected"
	}
	hh := ""
	if a.hostHealth != nil {
		hh = a.hostHealth.Get()
	}
	if hh == "unreachable" {
		return "offline"
	}
	if hh == "healthy" {
		if a.streamState != nil {
			switch a.streamState.Get() {
			case "reconnecting", "failed":
				return "reconnecting"
			}
		}
		switch a.connState.Get() {
		case "setup":
			return "setup"
		case "connecting":
			return "connecting"
		case "offline":
			return "offline"
		default:
			return "online"
		}
	}
	switch a.connState.Get() {
	case "setup":
		return "setup"
	case "connecting":
		return "connecting"
	case "offline":
		return "offline"
	case "online":
		return "online"
	}
	return "setup"
}

func connectionStatusColor(key string) s.Attr {
	switch key {
	case "online":
		return s.TextColor(successColor)
	case "reconnecting", "offline", "token-rejected":
		return s.TextColor(warningColor)
	default:
		return s.TextColor(s.Palette.TextMuted)
	}
}

func (a *App) connectionStatusText() string {
	switch a.connectionStateKey() {
	case "online":
		return T("online")
	case "reconnecting":
		return T("reconnecting")
	case "offline":
		return T("offline")
	case "token-rejected":
		return T("token rejected")
	case "connecting":
		return T("connecting")
	default:
		return T("setup")
	}
}

func (a *App) hasSessionEventsCapability() bool {
	if a.eventsDisabled {
		return false
	}
	info := a.hostInfo.Peek()
	if info == nil {
		return false
	}
	for _, cap := range info.Capabilities {
		if cap == "session-events" {
			return true
		}
	}
	return false
}

func isNetworkError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if _, ok := errors.AsType[*client.HTTPError](err); ok {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	_, ok := errors.AsType[net.Error](err)
	return ok
}

// noteBackendError classifies a failed backend call into auth vs host
// reachability without clearing a healthy host for application errors
// such as an incomplete conversation snapshot.
func (a *App) noteBackendError(err error) {
	if err == nil {
		return
	}
	if he, ok := errors.AsType[*client.HTTPError](err); ok {
		if he.IsUnauthorized() {
			a.applyAuthRejected(err)
		}
		return
	}
	if isNetworkError(err) {
		a.applyUnreachable(err)
	}
}

func (a *App) applyAuthRejected(err error) {
	summary, detail := connFailure(a.connURL, err)
	a.hostHealth.Set("healthy")
	a.authState.Set("rejected")
	a.online.Set(false)
	a.syncKeepAwake()
	a.connectedURL.Set("")
	if st := a.connState.Peek(); st == "online" || st == "connecting" {
		a.connState.Set("offline")
	}
	a.connErr.Set(summary)
	a.connDetail.Set(detail)
	a.hostFormErr.Set(summary)
}

func (a *App) applyUnreachable(err error) {
	summary, detail := connFailure(a.connURL, err)
	a.hostHealth.Set("unreachable")
	a.authState.Set("unknown")
	a.online.Set(false)
	a.syncKeepAwake()
	a.connectedURL.Set("")
	if st := a.connState.Peek(); st == "online" || st == "connecting" {
		a.connState.Set("offline")
	}
	a.connErr.Set(summary)
	a.connDetail.Set(detail)
}

func (a *App) applyHealthResult(gen int, b Backend, err error) {
	if err == nil {
		wasOnline := a.online.Peek()
		a.hostHealth.Set("healthy")
		a.authState.Set("ok")
		a.online.Set(true)
		a.syncKeepAwake()
		a.connState.Set("online")
		if a.connURL != "" {
			a.connectedURL.Set(a.connURL)
		}
		if a.hostKey.Peek() == "" {
			req := a.lastReq
			if req.url == "" {
				req.url = a.connURL
			}
			if req.url != "" {
				a.hostKey.Set(a.hostKeyForReq(req))
			}
		}
		if !wasOnline {
			a.connErr.Set("")
			a.connDetail.Set("")
			a.onboardErr.Set("")
			a.hostFormErr.Set("")
			a.refreshSessions(gen, b)
			a.refreshNeedsYou(gen, b)
		}
		return
	}
	if he, ok := errors.AsType[*client.HTTPError](err); ok && he.IsUnauthorized() {
		a.applyAuthRejected(err)
		return
	}
	a.applyUnreachable(err)
}

func (a *App) checkConnectionHealth(gen int, b Backend) {
	if b == nil || !a.live(gen) || a.workCtx == nil {
		return
	}
	if !a.healthChecking.CompareAndSwap(false, true) {
		return
	}
	ctx := a.workCtx
	a.run(func() {
		_, err := b.Health(ctx)
		a.post(func() {
			a.healthChecking.Store(false)
			if !a.live(gen) {
				return
			}
			a.applyHealthResult(gen, b, err)
		})
	})
}

// startConnectionLoop runs one adaptive loop per connection: a quiet
// health probe, draft/reading-position debounce, and fallback polling
// only when the daemon does not advertise global session events.
func (a *App) startConnectionLoop(gen int, b Backend) {
	if !a.async || a.workCtx == nil || a.loopGen == gen {
		return
	}
	a.loopGen = gen
	a.lastPoll = time.Now()
	ctx := a.workCtx
	tick := a.connTick
	if tick <= 0 {
		tick = time.Second
	}
	healthEvery := a.connHealthTick
	if healthEvery <= 0 {
		healthEvery = 10 * time.Second
	}
	go func() {
		tickT := time.NewTicker(tick)
		defer tickT.Stop()
		healthT := time.NewTicker(healthEvery)
		defer healthT.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tickT.C:
				a.post(func() {
					if a.live(gen) {
						a.connectionTick(gen, b)
					}
				})
			case <-healthT.C:
				a.post(func() {
					if a.live(gen) {
						a.checkConnectionHealth(gen, b)
					}
				})
			}
		}
	}()
}

func (a *App) connectionTick(gen int, b Backend) {
	a.checkAutoLock()
	if !a.online.Peek() {
		return
	}
	now := time.Now()
	if a.lastDraftFlush.IsZero() || now.Sub(a.lastDraftFlush) >= 5*time.Second {
		a.lastDraftFlush = now
		a.persistActiveDraft()
	}
	a.debounceReadingPosition()
	if a.hasSessionEventsCapability() && a.eventsLive {
		return
	}
	interval := a.connIdlePoll
	if interval <= 0 {
		interval = 30 * time.Second
	}
	for _, si := range a.sessions.Peek() {
		if si.Status == protocol.StatusRunning || si.Status == protocol.StatusNeedsYou {
			interval = a.connActivePoll
			if interval <= 0 {
				interval = 5 * time.Second
			}
			break
		}
	}
	if a.lastPoll.IsZero() || now.Sub(a.lastPoll) >= interval {
		a.lastPoll = now
		a.refreshSessions(gen, b)
		a.refreshNeedsYou(gen, b)
	}
}

// debounceReadingPosition saves the reading anchor only after the
// scroll position has been stable for one tick and any glide ended.
func (a *App) debounceReadingPosition() {
	id := a.activeID.Peek()
	if id == "" {
		return
	}
	tv := a.views[id]
	if tv == nil {
		return
	}
	if tv.ChatScroll.Scrolling() {
		a.readSeenID = ""
		return
	}
	y := tv.ChatScroll.Y()
	if a.readSeenID != id || a.readSeenY != y {
		a.readSeenID, a.readSeenY = id, y
		return
	}
	if a.readSavedID == id && a.readSavedY == y {
		return
	}
	a.saveReadingPosition(id)
	a.readSavedID, a.readSavedY = id, y
}

// openSessionEvents marks the stream confirmed-live on the UI thread
// and refreshes once; polling is skipped only while this flag is true.
func (a *App) openSessionEvents(gen int, b Backend) {
	a.post(func() {
		if !a.live(gen) {
			return
		}
		a.eventsLive = true
		a.queueChangeRefresh(gen, b)
	})
}

// closeSessionEvents clears the confirmed-live flag when the stream
// returns, so adaptive polling covers the reconnect window.
func (a *App) closeSessionEvents(gen int) {
	a.post(func() {
		if a.live(gen) {
			a.eventsLive = false
		}
	})
}

func (a *App) queueChangeRefresh(gen int, b Backend) {
	if !a.changeQueued.CompareAndSwap(false, true) {
		return
	}
	a.post(func() {
		a.changeQueued.Store(false)
		if !a.live(gen) {
			return
		}
		a.lastPoll = time.Now()
		a.refreshSessions(gen, b)
		a.refreshNeedsYou(gen, b)
	})
}

// startSessionEvents subscribes to the daemon's global change stream
// when capability-probed. It retries transient disconnects, and after
// three consecutive failures falls back to adaptive polling for this
// connection.
func (a *App) startSessionEvents(gen int, b Backend) {
	if !a.async || a.workCtx == nil || a.eventsForGen == gen || a.eventsDisabled {
		return
	}
	if !a.hasSessionEventsCapability() {
		return
	}
	eb, ok := b.(SessionEventsBackend)
	if !ok {
		return
	}
	a.eventsForGen = gen
	ctx := a.workCtx
	go func() {
		backoff := time.Second
		failures := 0
		for {
			if ctx.Err() != nil {
				return
			}
			_ = eb.StreamSessionsChanged(ctx, func() {
				failures = 0
				backoff = time.Second
				a.openSessionEvents(gen, b)
			}, func() {
				failures = 0
				backoff = time.Second
				a.openSessionEvents(gen, b)
			})
			if ctx.Err() != nil {
				return
			}
			a.closeSessionEvents(gen)
			failures++
			if failures >= 3 {
				a.post(func() {
					if a.live(gen) {
						a.eventsDisabled = true
					}
				})
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff *= 2; backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}()
}

// WindowActivated refreshes the visible host state when the window
// regains focus, without waiting for the next background tick.
func (a *App) WindowActivated() {
	a.post(func() {
		a.checkAutoLock()
		if a.closed || !a.started || a.backend == nil {
			return
		}
		gen, b := a.connGen, a.backend
		if !a.online.Peek() {
			a.checkConnectionHealth(gen, b)
			return
		}
		a.lastPoll = time.Now()
		a.refreshSessions(gen, b)
		a.refreshNeedsYou(gen, b)
		a.checkConnectionHealth(gen, b)
	})
}
