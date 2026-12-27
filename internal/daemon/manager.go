//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync"
	"time"

	"amate/internal/protocol"
)

// Manager owns live sessions: it constructs SessionRuntimes, persists
// every emitted event through the Store, fans events out to live
// subscribers, aggregates needs-you items, and coordinates shutdown.
//
// Locking contract: callbacks into runtimes and subscriber sends never
// happen under m.mu.
type Manager struct {
	store *Store
	opts  ManagerOptions

	// optsMu guards the mutable executable path overrides so HostInfo
	// and CreateSession read one consistent snapshot while existing
	// adapters keep the binary they were constructed with.
	optsMu sync.RWMutex

	mu       sync.Mutex
	sessions map[string]*managedSession
	subs     map[string]map[*Subscription]struct{}
	hub      *TerminalHub
	idSeq    int
	closed   bool
}

// ManagerOptions configures session construction.
type ManagerOptions struct {
	DaemonURL string
	Token     string
	// Pi/Agy factories allow tests to inject fake runtimes; nil uses
	// the real adapters.
	NewPiRuntime  func(sessionID string, cfg PiConfig, sink EventSink) SessionRuntime
	NewAgyRuntime func(sessionID string, cfg AgyConfig, sink EventSink) SessionRuntime
	// AgyEnv supplies extra env entries for agy children (hook wiring).
	AgyEnv []string
	// AgyHookCommand overrides the hook forwarder command written into
	// .agents/hooks.json (empty = `amate hook` resolved via PATH).
	AgyHookCommand string
	// PiPath / AgyPath override executable discovery (explicit config
	// paths). Empty falls back to AMATE_PI_BIN / AMATE_AGY_BIN, then PATH.
	PiPath  string
	AgyPath string
}

type managedSession struct {
	info    protocol.SessionInfo
	runtime SessionRuntime
	// evMu serializes the whole persist→bookkeep→save pipeline so
	// concurrent broadcasts can never reorder seq assignment, file
	// appends, status updates, and meta writes relative to each other.
	evMu sync.Mutex
	// pending maps approval request ID → request for needs-you.
	pending     map[string]*protocol.ApprovalRequest
	turnSettled protocol.SessionStatus // done/error recorded while waiting on approval
	waitCh      chan struct{}          // closed & recreated on each status change
	notifyCh    chan struct{}          // closed & recreated on each persisted event
	doneCh      chan struct{}          // closed once when the session is deleted/shut down
	doneOnce    sync.Once
	hookAgent   *agyAdapter // non-nil for agy runtimes (hook routing)
}

func (ms *managedSession) closeDone() {
	ms.doneOnce.Do(func() { close(ms.doneCh) })
}

func NewManager(store *Store, opts ManagerOptions) *Manager {
	return &Manager{
		store:    store,
		opts:     opts,
		sessions: map[string]*managedSession{},
		subs:     map[string]map[*Subscription]struct{}{},
		hub:      NewTerminalHub(),
	}
}

// Store exposes the underlying store (read paths for the server).
func (m *Manager) Store() *Store { return m.store }

// UpdateAgentPaths atomically updates the executable overrides used by
// HostInfo and newly created sessions. It never restarts the manager,
// rebinds the endpoint, or touches running adapters.
func (m *Manager) UpdateAgentPaths(piPath, agyPath string) {
	m.optsMu.Lock()
	m.opts.PiPath = piPath
	m.opts.AgyPath = agyPath
	m.optsMu.Unlock()
}

// agentPathsSnapshot returns the consistent pair of configured path
// overrides shared by HostInfo and new session construction.
func (m *Manager) agentPathsSnapshot() (pi, agy string) {
	m.optsMu.RLock()
	defer m.optsMu.RUnlock()
	return m.opts.PiPath, m.opts.AgyPath
}

// HostInfo reports OS/arch, default directories, and resolved agent
// executable diagnostics for GET /api/v1/host/info.
func (m *Manager) HostInfo() protocol.HostInfo {
	home, _ := os.UserHomeDir()
	piOverride, agyOverride := m.agentPathsSnapshot()
	pi := resolveAgentExecutable("pi", piOverride)
	agy := resolveAgentExecutable("agy", agyOverride)
	info := protocol.HostInfo{
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		HomeDir:         home,
		DefaultRoot:     home,
		PiPath:          pi.Path,
		PiFound:         pi.Found,
		PiIsShim:        pi.IsShim,
		PiShimResolved:  pi.ShimResolved,
		AgyPath:         agy.Path,
		AgyFound:        agy.Found,
		AgyIsShim:       agy.IsShim,
		AgyShimResolved: agy.ShimResolved,
	}
	if pi.Warning != "" {
		info.Warnings = append(info.Warnings, "pi: "+pi.Warning)
	}
	if agy.Warning != "" {
		info.Warnings = append(info.Warnings, "agy: "+agy.Warning)
	}
	if runtime.GOOS == "windows" {
		info.Warnings = append(info.Warnings, "agy: interactive PTY unavailable on windows; agy sessions cannot start on this host")
	}
	return info
}

// Terminals exposes the hub of standalone interactive terminals.
func (m *Manager) Terminals() *TerminalHub { return m.hub }

// SessionPTYStream returns the live PTY output stream of a session
// runtime that has one (agy). Non-PTY agents return ErrUnsupported.
func (m *Manager) SessionPTYStream(id string) (*ptyStream, error) {
	ms := m.session(id)
	if ms == nil {
		return nil, os.ErrNotExist
	}
	pa, ok := ms.runtime.(ptyAttachable)
	if !ok {
		return nil, ErrUnsupported
	}
	return pa.PTYStream(), nil
}

// SessionPTYInput writes raw bytes to a session's live PTY.
func (m *Manager) SessionPTYInput(id string, data []byte) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	pa, ok := ms.runtime.(ptyAttachable)
	if !ok {
		return ErrUnsupported
	}
	return pa.WriteRawPTY(data)
}

// SessionPTYResize resizes a session's live PTY.
func (m *Manager) SessionPTYResize(id string, cols, rows int) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	pa, ok := ms.runtime.(ptyAttachable)
	if !ok {
		return ErrUnsupported
	}
	return pa.ResizePTY(cols, rows)
}

// broadcast persists ev, fans a wakeup to subscribers, then updates
// session bookkeeping — all serialized per session under ms.evMu so
// seq numbers, file order, status transitions and meta snapshots can
// never interleave. Persistence happens before delivery so a replay
// from any point covers everything subscribers saw. A status.changed
// that would regress a settled session back to running is refused:
// events are append-only truth, so a stale "running" must not be
// persisted at all.
func (m *Manager) broadcast(sid string, ev protocol.Event) {
	ev.SessionID = sid
	ms := m.session(sid)
	if ms == nil {
		return
	}
	ms.evMu.Lock()
	defer ms.evMu.Unlock()

	m.mu.Lock()
	if m.sessions[sid] != ms {
		m.mu.Unlock()
		return // session deleted between lookup and lock
	}
	m.mu.Unlock()

	stored, err := m.store.AppendEvent(ev)
	if err != nil {
		log.Printf("amated: persist event for %s: %v", sid, err)
		return
	}
	m.mu.Lock()
	if stored.Type == protocol.EventTurnDone {
		if ms.info.Status == protocol.StatusNeedsYou {
			ms.turnSettled = protocol.StatusDone
		} else {
			// The adapter emits status.changed done right after; marking
			// here too keeps /wait consistent between the two events.
			ms.info.Status = protocol.StatusDone
			ms.turnSettled = ""
			m.notifyWaitersLocked(ms)
		}
	}
	if stored.Type == protocol.EventTurnError {
		if ms.info.Status == protocol.StatusNeedsYou {
			ms.turnSettled = protocol.StatusError
		} else {
			ms.info.Status = protocol.StatusError
			ms.turnSettled = ""
			m.notifyWaitersLocked(ms)
		}
	}
	if stored.Type == protocol.EventStatusChanged && stored.Status != "" {
		// Drop a stale status.changed: needs_you arriving after all
		// pending approvals have already been resolved.
		if stored.Status == protocol.StatusNeedsYou && len(ms.pending) == 0 {
			// ignore stale needs_you
		} else {
			ms.info.Status = stored.Status
			ms.info.UpdatedAt = stored.Timestamp
			switch stored.Status {
			case protocol.StatusNeedsYou:
				ms.info.NeedsYouReason = stored.Detail
			case protocol.StatusRunning:
				ms.turnSettled = ""
				ms.info.NeedsYouReason = ""
			}
			m.notifyWaitersLocked(ms)
		}
	}
	if stored.Type == protocol.EventApprovalRequested && stored.Approval != nil {
		ms.pending[stored.Approval.ID] = stored.Approval
		ms.info.Status = protocol.StatusNeedsYou
		if stored.Approval.Title != "" && ms.info.NeedsYouReason == "" {
			ms.info.NeedsYouReason = stored.Approval.Title
		}
		m.notifyWaitersLocked(ms)
	}
	if stored.Type == protocol.EventApprovalResolved && stored.Decision != nil {
		delete(ms.pending, stored.Decision.RequestID)
		// Resolving the last pending approval of a needs_you session
		// restores the recorded terminal turn outcome (if turn.done or
		// turn.error landed while waiting), otherwise restores running.
		if len(ms.pending) == 0 && ms.info.Status == protocol.StatusNeedsYou {
			if ms.turnSettled != "" {
				ms.info.Status = ms.turnSettled
			} else {
				ms.info.Status = protocol.StatusRunning
			}
			ms.turnSettled = ""
			ms.info.NeedsYouReason = ""
			m.notifyWaitersLocked(ms)
		}
	}
	ms.info.LastSeq = stored.Seq
	// Wake subscribers: coalescing signal, they drain the store from
	// their last seq — no event can be lost even under overflow.
	close(ms.notifyCh)
	ms.notifyCh = make(chan struct{})
	snapshot := ms.info
	m.mu.Unlock()
	if err := m.store.SaveSession(snapshot); err != nil {
		log.Printf("amated: save session %s: %v", sid, err)
	}
}

// notifyWaitersLocked wakes waiters blocked in WaitForSettled.
func (m *Manager) notifyWaitersLocked(ms *managedSession) {
	close(ms.waitCh)
	ms.waitCh = make(chan struct{})
}

// CreateSession registers and starts a session from req.
func (m *Manager) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	if req.Agent != protocol.AgentPi && req.Agent != protocol.AgentAgy {
		return protocol.SessionInfo{}, fmt.Errorf("unknown agent %q", req.Agent)
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return protocol.SessionInfo{}, errors.New("manager closed")
	}
	m.mu.Unlock()

	cwd := req.Cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return protocol.SessionInfo{}, err
		}
	}

	m.mu.Lock()
	m.idSeq++
	id := fmt.Sprintf("s-%d-%d", time.Now().Unix(), m.idSeq)
	m.mu.Unlock()

	// Optional worktree isolation.
	var worktreePath, branch string
	if req.WorktreeBranch != "" {
		wt, err := CreateWorktree(ctx, cwd, req.WorktreeBranch, req.BaseRef)
		if err != nil {
			return protocol.SessionInfo{}, fmt.Errorf("worktree: %w", err)
		}
		worktreePath, branch = wt, req.WorktreeBranch
		cwd = wt
	} else if d, err := ReadWorkspaceDiff(ctx, cwd); err == nil && d.IsRepo {
		branch = d.Branch
	}

	mode := req.ApprovalMode
	if mode == "" {
		mode = protocol.ApprovalAuto
	}
	name := req.Name
	if name == "" {
		name = fmt.Sprintf("%s @ %s", req.Agent, cwd)
	}

	info := protocol.SessionInfo{
		ID:              id,
		Name:            name,
		Agent:           req.Agent,
		Cwd:             cwd,
		Branch:          branch,
		WorktreePath:    worktreePath,
		ParentSessionID: req.ParentSessionID,
		BriefID:         req.BriefID,
		ApprovalMode:    mode,
		Status:          protocol.StatusIdle,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	if err := m.store.SaveSession(info); err != nil {
		return protocol.SessionInfo{}, err
	}

	ms := &managedSession{
		info:     info,
		pending:  map[string]*protocol.ApprovalRequest{},
		waitCh:   make(chan struct{}),
		notifyCh: make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	sink := func(ev protocol.Event) { m.broadcast(id, ev) }

	piOverride, agyOverride := m.agentPathsSnapshot()
	var rt SessionRuntime
	switch req.Agent {
	case protocol.AgentPi:
		newRt := m.opts.NewPiRuntime
		if newRt == nil {
			newRt = NewPiAdapter
		}
		rt = newRt(id, PiConfig{
			Binary: piOverride,
			Cwd:    cwd,
			Env: []string{
				"AMATE_DAEMON_URL=" + m.opts.DaemonURL,
				"AMATE_SESSION_ID=" + id,
				"AMATE_TOKEN=" + m.opts.Token,
			},
		}, sink)
	case protocol.AgentAgy:
		newRt := m.opts.NewAgyRuntime
		if newRt == nil {
			newRt = NewAgyAdapter
		}
		rt = newRt(id, AgyConfig{
			Binary:        agyOverride,
			Cwd:           cwd,
			DaemonURL:     m.opts.DaemonURL,
			Token:         m.opts.Token,
			Env:           m.opts.AgyEnv,
			ApprovalMode:  mode,
			RegisterHooks: true,
			HookCommand:   m.opts.AgyHookCommand,
		}, sink)
	}
	ms.runtime = rt
	if agy, ok := rt.(*agyAdapter); ok {
		ms.hookAgent = agy
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = rt.Close(ctx) // shutdown teardown; a close error cannot undo it
		return protocol.SessionInfo{}, errors.New("manager closed")
	}
	m.sessions[id] = ms
	m.mu.Unlock()

	m.broadcast(id, protocol.Event{Type: protocol.EventSessionCreated})

	if err := rt.Start(ctx); err != nil {
		// Keep the error history, close the runtime (stops tailers),
		// drop the live record and subscriber map so nothing dangles.
		m.broadcast(id, protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusError, Detail: "start: " + err.Error()})
		_ = rt.Close(ctx) // start already failed; close error is secondary
		m.mu.Lock()
		if m.sessions[id] == ms {
			delete(m.sessions, id)
			delete(m.subs, id)
		}
		m.notifyWaitersLocked(ms)
		ms.closeDone()
		m.mu.Unlock()
		return protocol.SessionInfo{}, fmt.Errorf("start session: %w", err)
	}
	info, _ = m.store.LoadSession(id)
	return info, nil
}

// session returns the managed session or nil.
func (m *Manager) session(id string) *managedSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// ListSessions returns live session info.
func (m *Manager) ListSessions() []protocol.SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.SessionInfo, 0, len(m.sessions))
	for _, ms := range m.sessions {
		out = append(out, ms.info)
	}
	return out
}

// GetSession returns one session's info.
func (m *Manager) GetSession(id string) (protocol.SessionInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.sessions[id]
	if !ok {
		return protocol.SessionInfo{}, false
	}
	return ms.info, true
}

// DeleteSession stops the runtime and marks the session stopped; the
// stored history remains readable. It wakes waiters and SSE streams
// only after the persisted status is `stopped`.
func (m *Manager) DeleteSession(ctx context.Context, id string) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	err := ms.runtime.Close(ctx)

	ms.evMu.Lock()
	m.mu.Lock()
	if m.sessions[id] != ms {
		// Another deleter or Manager.Close already finalized it.
		m.mu.Unlock()
		ms.evMu.Unlock()
		return err
	}
	delete(m.sessions, id)
	delete(m.subs, id)
	ms.info.Status = protocol.StatusStopped
	ms.info.UpdatedAt = time.Now()
	snapshot := ms.info
	m.mu.Unlock()
	ms.evMu.Unlock()

	if serr := m.store.SaveSession(snapshot); serr != nil && err == nil {
		err = serr
	}
	// Wake waiters and streams only after `stopped` is on disk — a
	// woken waiter reads the store, never a stale snapshot.
	m.mu.Lock()
	m.notifyWaitersLocked(ms)
	ms.closeDone()
	m.mu.Unlock()
	return err
}

// SendPrompt forwards a user message.
func (m *Manager) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	return ms.runtime.SendPrompt(ctx, message, steer)
}

// Abort interrupts the session.
func (m *Manager) Abort(ctx context.Context, id string) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	return ms.runtime.Abort(ctx)
}

// SendKeys forwards keystrokes.
func (m *Manager) SendKeys(ctx context.Context, id, keys string) error {
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	return ms.runtime.SendKeys(ctx, keys)
}

// Snapshot returns the runtime's recent state text.
func (m *Manager) Snapshot(id string) (string, error) {
	ms := m.session(id)
	if ms == nil {
		return "", os.ErrNotExist
	}
	return ms.runtime.Snapshot(), nil
}

// ResolveApproval routes a decision into the runtime.
func (m *Manager) ResolveApproval(ctx context.Context, requestID string, req protocol.ResolveApprovalRequest) error {
	m.mu.Lock()
	var target *managedSession
	for _, ms := range m.sessions {
		if _, ok := ms.pending[requestID]; ok {
			target = ms
			break
		}
	}
	m.mu.Unlock()
	if target == nil {
		return ErrNoPendingApproval
	}
	d := protocol.ApprovalDecision{
		RequestID: requestID, Allow: req.Allow, Value: req.Value,
		Cancelled: req.Cancelled, Reason: req.Reason,
	}
	return target.runtime.ResolveApproval(ctx, d)
}

// NeedsYou aggregates sessions with outstanding approvals or
// needs_you status.
func (m *Manager) NeedsYou() []protocol.NeedsYouItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []protocol.NeedsYouItem
	for _, ms := range m.sessions {
		if ms.info.Status != protocol.StatusNeedsYou && len(ms.pending) == 0 {
			continue
		}
		for _, ap := range ms.pending {
			out = append(out, protocol.NeedsYouItem{
				SessionID:   ms.info.ID,
				SessionName: ms.info.Name,
				Agent:       ms.info.Agent,
				Status:      ms.info.Status,
				Reason:      ms.info.NeedsYouReason,
				Approval:    ap,
				UpdatedAt:   ms.info.UpdatedAt,
			})
		}
		if len(ms.pending) == 0 && ms.info.Status == protocol.StatusNeedsYou {
			out = append(out, protocol.NeedsYouItem{
				SessionID:   ms.info.ID,
				SessionName: ms.info.Name,
				Agent:       ms.info.Agent,
				Status:      ms.info.Status,
				Reason:      ms.info.NeedsYouReason,
				UpdatedAt:   ms.info.UpdatedAt,
			})
		}
	}
	return out
}

// WaitForSettled returns immediately when the session is settled;
// otherwise it blocks until the next status change or ctx ends.
func (m *Manager) WaitForSettled(ctx context.Context, id string) (protocol.SessionInfo, error) {
	for {
		m.mu.Lock()
		ms := m.sessions[id]
		if ms == nil {
			m.mu.Unlock()
			// Fall back to persisted info for finished sessions.
			info, err := m.store.LoadSession(id)
			if err != nil {
				return protocol.SessionInfo{}, os.ErrNotExist
			}
			if info.Status.Settled() {
				return info, nil
			}
			return info, errors.New("session not active")
		}
		if ms.info.Status.Settled() {
			info := ms.info
			m.mu.Unlock()
			return info, nil
		}
		ch := ms.waitCh
		m.mu.Unlock()

		select {
		case <-ch:
			continue
		case <-ctx.Done():
			m.mu.Lock()
			ms := m.sessions[id]
			var info protocol.SessionInfo
			if ms != nil {
				info = ms.info
			}
			m.mu.Unlock()
			return info, ctx.Err()
		}
	}
}

// Subscription is a wakeup handle for one SSE/consumer stream. It
// never carries events itself — consumers read the persisted log via
// ReadEventsSince(lastSeq), so nothing is ever dropped or duplicated.
type Subscription struct {
	m  *Manager
	id string
	ms *managedSession
}

// Notify returns a channel closed on the next persisted event. Take a
// fresh Notify() after each drain; events persisted between the
// capture and the drain are covered by the drain itself.
func (s *Subscription) Notify() <-chan struct{} {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return s.ms.notifyCh
}

// Done closes when the session ends (delete or manager shutdown).
func (s *Subscription) Done() <-chan struct{} { return s.ms.doneCh }

// Cancel detaches the subscription. Idempotent.
func (s *Subscription) Cancel() {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if set, ok := s.m.subs[s.id]; ok {
		delete(set, s)
		if len(set) == 0 {
			delete(s.m.subs, s.id)
		}
	}
}

// Subscribe registers a wakeup subscription for session id. Returns
// nil for unknown or already-finished sessions.
func (m *Manager) Subscribe(id string) *Subscription {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms := m.sessions[id]
	if ms == nil || m.closed {
		return nil
	}
	sub := &Subscription{m: m, id: id, ms: ms}
	set := m.subs[id]
	if set == nil {
		set = map[*Subscription]struct{}{}
		m.subs[id] = set
	}
	set[sub] = struct{}{}
	return sub
}

// HandleAgyHook routes a hook event to the agy runtime of sessionID.
func (m *Manager) HandleAgyHook(ctx context.Context, sessionID, event string, payload []byte) (any, error) {
	ms := m.session(sessionID)
	if ms == nil || ms.hookAgent == nil {
		return nil, os.ErrNotExist
	}
	return ms.hookAgent.HandleHook(ctx, event, payload)
}

// Close shuts every runtime down and wakes waiters.
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	sessions := m.sessions
	m.sessions = map[string]*managedSession{}
	m.subs = map[string]map[*Subscription]struct{}{}
	m.mu.Unlock()

	m.hub.CloseAll(ctx)
	var wg sync.WaitGroup
	for _, ms := range sessions {
		wg.Add(1)
		go func(ms *managedSession) {
			defer wg.Done()
			if err := ms.runtime.Close(ctx); err != nil {
				log.Printf("amated: close runtime %s: %v", ms.info.ID, err)
			}
			// Persist terminal state, then release waiters and streams.
			ms.evMu.Lock()
			ms.info.Status = protocol.StatusStopped
			ms.info.UpdatedAt = time.Now()
			snapshot := ms.info
			ms.evMu.Unlock()
			if err := m.store.SaveSession(snapshot); err != nil {
				log.Printf("amated: save session %s on close: %v", ms.info.ID, err)
			}
			m.mu.Lock()
			m.notifyWaitersLocked(ms)
			ms.closeDone()
			m.mu.Unlock()
		}(ms)
	}
	wg.Wait()
}
