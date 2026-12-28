//go:build !android && !ios

package daemon

import "sync"

// sessionChangeBroker fans out coalescing wakeups whenever the
// conversation list can have changed (create, stop, archive, resume,
// status/needs-you transitions). Subscribers receive at most one
// pending signal: they list the authoritative store/manager instead of
// consuming deltas from the notification.
type sessionChangeBroker struct {
	mu     sync.Mutex
	subs   map[chan struct{}]struct{}
	closed bool
}

func newSessionChangeBroker() *sessionChangeBroker {
	return &sessionChangeBroker{subs: map[chan struct{}]struct{}{}}
}

// NotifySessionsChanged wakes global /api/v1/events subscribers. It is
// safe to call with no subscribers and while manager locks are held
// (the broker only takes its own mutex and never blocks on sends).
func (m *Manager) NotifySessionsChanged() {
	if m != nil && m.changes != nil {
		m.changes.notify()
	}
}

// SubscribeSessionsChanged registers a coalescing change signal.
func (m *Manager) SubscribeSessionsChanged() (<-chan struct{}, func()) {
	if m == nil || m.changes == nil {
		ch := make(chan struct{})
		close(ch)
		return ch, func() {}
	}
	return m.changes.subscribe()
}

func (b *sessionChangeBroker) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.closed {
		close(ch)
		b.mu.Unlock()
		return ch, func() {}
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			b.mu.Unlock()
		})
	}
	return ch, cancel
}

func (b *sessionChangeBroker) notify() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (b *sessionChangeBroker) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.subs {
		close(ch)
		delete(b.subs, ch)
	}
}
