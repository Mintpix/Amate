//go:build !android && !ios

package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
	"amate/internal/version"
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

	// transfers is shared with Server so Manager.Close also removes any
	// unfinished upload staging files.
	transfers *transferManager

	// checkoutMu serializes new session checkout setup/registration with
	// managed worktree removal so cleanup cannot race a session start.
	checkoutMu sync.Mutex

	// optsMu guards the mutable executable path overrides so HostInfo
	// and CreateSession read one consistent snapshot while existing
	// adapters keep the binary they were constructed with.
	optsMu sync.RWMutex

	mu       sync.Mutex
	sessions map[string]*managedSession
	// starting holds runtimes whose Start/verification is still in
	// progress. Hooks route to them, but public queries and senders do
	// not observe them as live until activation succeeds.
	starting map[string]*managedSession
	subs     map[string]map[*Subscription]struct{}
	hub      *TerminalHub
	closed   bool
	// opsMu/opsCond coordinate Close with in-flight mutations: each
	// mutating method increments inFlight via beginWrite; Close marks
	// closed, cancels in-flight operations, waits for inFlight to reach
	// zero, then shuts runtimes down and drops the lease.
	opsMu       sync.Mutex
	opsCond     *sync.Cond
	opsInFlight int
	closeDone   chan struct{}
	// closeCtx is cancelled when Close starts so blocking operations
	// (hook approvals, runtime calls, git worktree commands) unwind
	// instead of pinning Close past the lease handoff.
	closeCtx    context.Context
	closeCancel context.CancelFunc
	// persistMu lets Close wait for an in-flight runtime broadcast
	// store write before releasing the lease. Broadcasts take RLock
	// and check the closed/session state under mu; Close marks closed,
	// clears live sessions, then briefly takes Lock to drain them.
	persistMu sync.RWMutex
	// leaseRelease drops this manager's data-directory lease on Close.
	leaseRelease func()
	// leaseErr records a failed startup lease claim; production
	// entry points refuse to serve a store they do not own.
	leaseErr error
	// changes wakes global SSE subscribers when the conversation list
	// may have changed.
	changes *sessionChangeBroker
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
	// ReconcileInterrupted lets the startup owner of the data directory
	// mark stored sessions that were left non-stopped by a previous
	// process as interrupted + stopped. Production entry points set it;
	// tests and secondary managers leave it false so they never rewrite
	// another live instance's metadata.
	ReconcileInterrupted bool
	// SkipNativeContextCheck disables the resume-time check that a
	// conversation with saved history still has its native agent
	// context before starting a replacement runtime. Tests using fake
	// runtimes set it; real daemon entry points keep it false.
	SkipNativeContextCheck bool
}

type managedSession struct {
	info    protocol.SessionInfo
	runtime SessionRuntime
	// evMu serializes the whole persist→bookkeep→save pipeline so
	// concurrent broadcasts can never reorder seq assignment, file
	// appends, status updates, and meta writes relative to each other.
	evMu sync.Mutex
	// pending maps approval request ID → request for needs-you.
	pending map[string]*protocol.ApprovalRequest
	// approvedTools records tool names the user allowed for the rest of
	// this session (approval scope "session").
	approvedTools map[string]bool
	// dispatching guards the queue dispatcher while a popped prompt is
	// in flight to the runtime.
	dispatching bool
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
	transferDir := ""
	if store != nil {
		transferDir = filepath.Join(store.Dir(), "transfers")
	}
	m := &Manager{
		store:     store,
		opts:      opts,
		transfers: newTransferManager(transferDir),
		sessions:  map[string]*managedSession{},
		starting:  map[string]*managedSession{},
		subs:      map[string]map[*Subscription]struct{}{},
		hub:       NewTerminalHub(),
		changes:   newSessionChangeBroker(),
	}
	m.opsCond = sync.NewCond(&m.opsMu)
	m.hub.piResolve = func() resolvedExec {
		pi, _ := m.agentPathsSnapshot()
		return resolveAgentExecutable("pi", pi)
	}
	m.closeCtx, m.closeCancel = context.WithCancel(context.Background())
	if opts.ReconcileInterrupted {
		owned, release, err := acquireStoreLease(store.Dir())
		switch {
		case err != nil:
			m.leaseErr = err
			log.Printf("amated: acquire data-directory lease: %v", err)
		case owned:
			m.leaseRelease = release
			if err := m.reconcileInterruptedSessions(); err != nil {
				release()
				m.leaseRelease = nil
				m.leaseErr = err
				log.Printf("amated: reconcile sessions: %v", err)
			}
		default:
			m.leaseErr = leaseBusyError(store.Dir())
		}
	}
	return m
}

// reconcileInterruptedSessions rewrites stored sessions that a previous
// process left non-stopped. Called only while this process holds the
// data-directory lease, so no live instance can lose its metadata.
func (m *Manager) reconcileInterruptedSessions() error {
	sessions, err := m.store.LoadSessionsStrict()
	if err != nil {
		return err
	}
	for _, info := range sessions {
		if info.Status == protocol.StatusStopped {
			continue
		}
		info.Status = protocol.StatusStopped
		info.NeedsYouReason = ""
		info.Interrupted = true
		info.UpdatedAt = time.Now()
		if err := m.store.SaveSession(info); err != nil {
			return err
		}
	}
	return nil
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
		Version:         version.Number,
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
		Capabilities:    []string{"session-events"},
		Addresses:       localNetworkAddresses(),
	}
	if pi.Warning != "" {
		info.Warnings = append(info.Warnings, "pi: "+pi.Warning)
	}
	if agy.Warning != "" {
		info.Warnings = append(info.Warnings, "agy: "+agy.Warning)
	}
	if w := conPTYHostWarning(); w != "" {
		info.Warnings = append(info.Warnings, w)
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
	release, err := m.beginWrite()
	if err != nil {
		return err
	}
	ms := m.session(id)
	if ms == nil {
		release()
		return os.ErrNotExist
	}
	pa, ok := ms.runtime.(ptyAttachable)
	if !ok {
		release()
		return ErrUnsupported
	}
	release()
	return pa.WriteRawPTY(data)
}

// SessionPTYResize resizes a session's live PTY.
func (m *Manager) SessionPTYResize(id string, cols, rows int) error {
	release, err := m.beginWrite()
	if err != nil {
		return err
	}
	ms := m.session(id)
	if ms == nil {
		release()
		return os.ErrNotExist
	}
	pa, ok := ms.runtime.(ptyAttachable)
	if !ok {
		release()
		return ErrUnsupported
	}
	release()
	return pa.ResizePTY(cols, rows)
}

// SaveBrief is the guarded write path for briefs so a manager that
// does not own the data directory (or is closing) cannot mutate it.
func (m *Manager) SaveBrief(b protocol.Brief) error {
	release, err := m.beginWrite()
	if err != nil {
		return err
	}
	defer release()
	return m.store.SaveBrief(b)
}

// broadcast is the compatibility entry point for synthetic manager
// events and tests; runtime sinks are bound to their own managedSession
// so late events from a stopped instance can never be applied to a
// newer resumed instance with the same conversation ID.
func (m *Manager) broadcast(sid string, ev protocol.Event) {
	m.broadcastFor(m.session(sid), sid, ev)
}

// broadcastFor persists ev, fans a wakeup to subscribers, then updates
// session bookkeeping — all serialized per session under ms.evMu so
// seq numbers, file order, status transitions and meta snapshots can
// never interleave. Persistence happens before delivery so a replay
// from any point covers everything subscribers saw. A status.changed
// that would regress a settled session back to running is refused:
// events are append-only truth, so a stale "running" must not be
// persisted at all.
func (m *Manager) broadcastFor(ms *managedSession, sid string, ev protocol.Event) {
	if ms == nil || sid == "" {
		return
	}
	m.persistMu.RLock()
	defer m.persistMu.RUnlock()
	ev.SessionID = sid
	ms.evMu.Lock()
	defer ms.evMu.Unlock()

	m.mu.Lock()
	beforeStatus, beforeReason := ms.info.Status, ms.info.NeedsYouReason
	var autoApprove *protocol.ApprovalRequest
	if !m.ownsSessionLocked(sid, ms) {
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
			case protocol.StatusError, protocol.StatusStopped, protocol.StatusIdle:
				// A settle/abort/exit invalidates any still-pending
				// approvals; otherwise ghost Needs-you items survive.
				ms.pending = map[string]*protocol.ApprovalRequest{}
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
		if stored.Approval.Kind == protocol.ApprovalToolPermission &&
			stored.Approval.ToolName != "" && ms.approvedTools[stored.Approval.ToolName] {
			autoApprove = stored.Approval
		}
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
	listChanged := ms.info.Status != beforeStatus || ms.info.NeedsYouReason != beforeReason
	// Wake subscribers: coalescing signal, they drain the store from
	// their last seq — no event can be lost even under overflow.
	close(ms.notifyCh)
	ms.notifyCh = make(chan struct{})
	snapshot := ms.info
	// A runtime state report completes any in-flight queue dispatch;
	// once settled (or idle) the next queued prompt can be dispatched.
	kick := false
	switch stored.Type {
	case protocol.EventStatusChanged, protocol.EventTurnDone, protocol.EventTurnError, protocol.EventApprovalResolved:
		if stored.Type != protocol.EventStatusChanged || stored.Status != "" {
			ms.dispatching = false
		}
		kick = !ms.dispatching && len(ms.info.Queue) > 0 && !ms.info.QueuePaused &&
			len(ms.pending) == 0 && queueAcceptable(ms.info.Status)
	}
	m.mu.Unlock()
	if err := m.store.SaveSession(snapshot); err != nil {
		log.Printf("amated: save session %s: %v", sid, err)
	}
	if listChanged {
		m.NotifySessionsChanged()
	}
	if kick {
		go m.dispatchQueued(sid, ms)
	}
	if autoApprove != nil {
		go m.autoResolveApproval(sid, ms, autoApprove)
	}
}

// notifyWaitersLocked wakes waiters blocked in WaitForSettled.
func (m *Manager) notifyWaitersLocked(ms *managedSession) {
	close(ms.waitCh)
	ms.waitCh = make(chan struct{})
}

// beginWrite pins the manager open for one mutating operation. Close
// waits for every such guard to release before it drops the store
// lease, so an old manager can never write after a successor owns the
// data directory.
func (m *Manager) beginWrite() (func(), error) {
	m.opsMu.Lock()
	m.mu.Lock()
	closed := m.closed
	leaseErr := m.leaseErr
	if !closed && leaseErr == nil {
		m.opsInFlight++
	}
	m.mu.Unlock()
	m.opsMu.Unlock()
	if closed {
		return nil, errors.New("manager closed")
	}
	if leaseErr != nil {
		return nil, fmt.Errorf("manager does not own the data directory: %w", leaseErr)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			m.opsMu.Lock()
			m.opsInFlight--
			if m.opsInFlight == 0 {
				m.opsCond.Broadcast()
			}
			m.opsMu.Unlock()
		})
	}, nil
}

// operationContext returns a context that is also cancelled when the
// manager closes, so long-running mutations cannot pin Close.
func (m *Manager) operationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.closeCtx, cancel)
	return opCtx, func() {
		stop()
		cancel()
	}
}

// CreateSession registers and starts a session from req.
func (m *Manager) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	release, err := m.beginWrite()
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	defer release()
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	if req.Agent != protocol.AgentPi && req.Agent != protocol.AgentAgy {
		return protocol.SessionInfo{}, fmt.Errorf("unknown agent %q", req.Agent)
	}

	cwd := req.Cwd
	if cwd == "" {
		var err error
		cwd, err = defaultWorkingDir()
		if err != nil {
			return protocol.SessionInfo{}, err
		}
	}
	m.checkoutMu.Lock()
	checkoutHeld := true
	defer func() {
		if checkoutHeld {
			m.checkoutMu.Unlock()
		}
	}()

	cwd, worktreePath, branch, err := m.prepareSessionCheckout(ctx, cwd, req)
	if err != nil {
		return protocol.SessionInfo{}, err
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
	var id string
	for range 5 {
		id, err = newSessionID()
		if err != nil {
			return protocol.SessionInfo{}, err
		}
		info.ID = id
		err = m.store.CreateSession(info)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return protocol.SessionInfo{}, err
		}
		id = ""
	}
	if id == "" {
		return protocol.SessionInfo{}, errors.New("could not reserve a unique session id")
	}

	ms := &managedSession{
		info:     info,
		pending:  map[string]*protocol.ApprovalRequest{},
		waitCh:   make(chan struct{}),
		notifyCh: make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	sink := func(ev protocol.Event) { m.broadcastFor(ms, id, ev) }
	onConversation := func(convID string) { m.recordNativeConversation(ms, id, convID) }

	rt := m.newSessionRuntime(id, req, cwd, mode, sink, "", onConversation)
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
	m.checkoutMu.Unlock()
	checkoutHeld = false

	m.broadcastFor(ms, id, protocol.Event{Type: protocol.EventSessionCreated})

	if err := m.startManagedSession(ctx, id, ms); err != nil {
		m.NotifySessionsChanged()
		return protocol.SessionInfo{}, err
	}
	m.NotifySessionsChanged()
	info, _ = m.store.LoadSession(id)
	return info, nil
}

// newSessionID uses a random suffix so a restart within the same
// second can never reuse an existing ID and overwrite its meta.json
// or splice into its event log.
func newSessionID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session id: %w", err)
	}
	return fmt.Sprintf("s-%d-%s", time.Now().Unix(), hex.EncodeToString(b)), nil
}

// prepareSessionCheckout validates the working directory and creates a
// managed worktree when requested.
func (m *Manager) prepareSessionCheckout(ctx context.Context, cwd string, req protocol.CreateSessionRequest) (string, string, string, error) {
	info, err := os.Stat(cwd)
	if err != nil {
		return "", "", "", fmt.Errorf("working directory %q: %w", cwd, err)
	}
	if !info.IsDir() {
		return "", "", "", fmt.Errorf("working directory %q is not a directory", cwd)
	}
	if req.WorktreeBranch != "" {
		wt, err := CreateWorktree(ctx, cwd, req.WorktreeBranch, req.BaseRef)
		if err != nil {
			return "", "", "", fmt.Errorf("worktree: %w", err)
		}
		return wt, wt, req.WorktreeBranch, nil
	}
	branch := ""
	if d, err := ReadWorkspaceDiff(ctx, cwd); err == nil && d.IsRepo {
		branch = d.Branch
	}
	return cwd, "", branch, nil
}

func (m *Manager) newSessionRuntime(id string, req protocol.CreateSessionRequest, cwd string, mode protocol.ApprovalMode, sink func(protocol.Event), resumeConversationID string, onConversation func(string)) SessionRuntime {
	piOverride, agyOverride := m.agentPathsSnapshot()
	if req.Agent == protocol.AgentPi {
		newRt := m.opts.NewPiRuntime
		if newRt == nil {
			newRt = NewPiAdapter
		}
		return newRt(id, PiConfig{
			Binary: piOverride,
			Args:   piSessionArgs(id),
			Cwd:    cwd,
			Env: []string{
				"AMATE_DAEMON_URL=" + m.opts.DaemonURL,
				"AMATE_SESSION_ID=" + id,
				"AMATE_TOKEN=" + m.opts.Token,
			},
		}, sink)
	}
	newRt := m.opts.NewAgyRuntime
	if newRt == nil {
		newRt = NewAgyAdapter
	}
	var args []string
	if resumeConversationID != "" {
		args = []string{"--conversation", resumeConversationID}
	}
	return newRt(id, AgyConfig{
		Binary:               agyOverride,
		Args:                 args,
		Cwd:                  cwd,
		DaemonURL:            m.opts.DaemonURL,
		Token:                m.opts.Token,
		Env:                  m.opts.AgyEnv,
		ApprovalMode:         mode,
		RegisterHooks:        true,
		HookCommand:          m.opts.AgyHookCommand,
		OnConversation:       onConversation,
		ResumeConversationID: resumeConversationID,
	}, sink)
}

// piSessionArgs launches pi's native RPC mode bound to the Amate
// session ID, so the agent's own conversation store can be reopened
// later with the same ID.
func piSessionArgs(id string) []string {
	return []string{"--mode", "rpc", "--session-id", id}
}

// ErrSessionLive reports an operation that needs the agent stopped.
var ErrSessionLive = errors.New("session is still live")

// ArchiveSession hides (or restores) a finished conversation in the
// default list. The transcript and metadata are kept.
func (m *Manager) ArchiveSession(ctx context.Context, id string, archived bool) (protocol.SessionInfo, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.SessionInfo{}, rerr
	}
	defer release()
	m.checkoutMu.Lock()
	defer m.checkoutMu.Unlock()
	if ms := m.session(id); ms != nil {
		return protocol.SessionInfo{}, fmt.Errorf("%w: stop the agent before archiving it", ErrSessionLive)
	}
	info, err := m.store.LoadSession(id)
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	if info.Archived == archived {
		return info, nil
	}
	info.Archived = archived
	info.UpdatedAt = time.Now()
	if err := m.store.SaveSession(info); err != nil {
		return protocol.SessionInfo{}, err
	}
	m.NotifySessionsChanged()
	return info, nil
}

// ErrResumeUnsupported reports a conversation whose agent has no
// built-in resume path from Amate, or whose native context is missing.
var ErrResumeUnsupported = errors.New("conversation cannot be resumed")

// ErrNativeContextMissing reports that a conversation has stored
// history but its agent-native context cannot be found, so starting a
// fresh runtime would silently create an empty agent conversation.
var ErrNativeContextMissing = errors.New("native agent context is missing")

// recordNativeConversation persists an agy conversation ID reported by
// hook payloads. It is a guarded metadata-only write and never advances
// the event sequence.
func (m *Manager) recordNativeConversation(ms *managedSession, id, convID string) {
	if ms == nil || convID == "" {
		return
	}
	release, err := m.beginWrite()
	if err != nil {
		return
	}
	defer release()
	m.persistMu.RLock()
	defer m.persistMu.RUnlock()
	ms.evMu.Lock()
	defer ms.evMu.Unlock()
	m.mu.Lock()
	if !m.ownsSessionLocked(id, ms) || ms.info.NativeConversationID == convID {
		m.mu.Unlock()
		return
	}
	ms.info.NativeConversationID = convID
	snapshot := ms.info
	m.mu.Unlock()
	if err := m.store.SaveSession(snapshot); err != nil {
		log.Printf("amated: save native conversation %s: %v", id, err)
	}
}

// nativeContextVerifier is implemented by agent runtimes that can ask
// the spawned process to confirm the loaded session identity and real
// conversation messages before Resuming activates it.
type nativeContextVerifier interface {
	VerifyNativeContext(ctx context.Context, id string, requireMessages bool) error
}

// ResumeSession reopens a stored conversation in place: it starts a
// fresh agent runtime bound to the saved agent session identity and
// keeps the conversation ID, transcript, and event sequence. Live
// sessions are returned unchanged (idempotent). While startup and
// native-context verification run, the session is held in the private
// starting map (hooks still route to it) and is not visible to public
// query/send operations. A failed start or verification leaves the
// stored stopped/archived/interrupted metadata and event log untouched.
func (m *Manager) ResumeSession(ctx context.Context, id string) (protocol.SessionInfo, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.SessionInfo{}, rerr
	}
	defer release()
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	m.checkoutMu.Lock()
	defer m.checkoutMu.Unlock()
	m.mu.Lock()
	if live := m.sessions[id]; live != nil {
		liveInfo := live.info
		m.mu.Unlock()
		return liveInfo, nil
	}
	m.mu.Unlock()
	info, err := m.store.LoadSession(id)
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	if info.Agent != protocol.AgentPi && info.Agent != protocol.AgentAgy {
		return protocol.SessionInfo{}, fmt.Errorf("%w: %s conversations stay read-only", ErrResumeUnsupported, info.Agent)
	}
	if info.Cwd == "" {
		return protocol.SessionInfo{}, errors.New("conversation has no working directory")
	}
	events, err := m.store.ReadEventsSince(id, 0)
	if err != nil {
		return protocol.SessionInfo{}, fmt.Errorf("read conversation history: %w", err)
	}
	hasHistory := conversationHasContent(events)
	if info.Agent == protocol.AgentAgy && strings.TrimSpace(info.NativeConversationID) == "" {
		return protocol.SessionInfo{}, fmt.Errorf("%w: %w: agy conversation ID was not recorded for this conversation; start a new conversation with a summary instead", ErrResumeUnsupported, ErrNativeContextMissing)
	}
	if !m.opts.SkipNativeContextCheck && hasHistory && info.Agent == protocol.AgentPi {
		if !piNativeContextPresent(info.Cwd, id) {
			return protocol.SessionInfo{}, fmt.Errorf("%w: %w: pi native context for this conversation was not found; start a new conversation with a summary instead", ErrResumeUnsupported, ErrNativeContextMissing)
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return protocol.SessionInfo{}, errors.New("manager closed")
	}
	if live := m.sessions[id]; live != nil {
		liveInfo := live.info
		m.mu.Unlock()
		return liveInfo, nil
	}
	m.mu.Unlock()

	working := info
	working.Status = protocol.StatusIdle
	working.NeedsYouReason = ""
	working.Interrupted = false
	working.Archived = false
	working.UpdatedAt = time.Now()
	ms := &managedSession{
		info:     working,
		pending:  map[string]*protocol.ApprovalRequest{},
		waitCh:   make(chan struct{}),
		notifyCh: make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	// Buffer runtime events until Start + verification succeed: a
	// failed resume must not write an event or idle metadata over the
	// saved record.
	var bootMu sync.Mutex
	activated := false
	aborted := false
	var buffered []protocol.Event
	var pendingConv string
	sink := func(ev protocol.Event) {
		bootMu.Lock()
		if aborted {
			bootMu.Unlock()
			return
		}
		if !activated {
			buffered = append(buffered, ev)
			bootMu.Unlock()
			return
		}
		bootMu.Unlock()
		m.broadcastFor(ms, id, ev)
	}
	onConversation := func(convID string) {
		if convID == "" {
			return
		}
		bootMu.Lock()
		if aborted {
			bootMu.Unlock()
			return
		}
		if !activated {
			pendingConv = convID
			bootMu.Unlock()
			return
		}
		bootMu.Unlock()
		m.recordNativeConversation(ms, id, convID)
	}
	req := protocol.CreateSessionRequest{Agent: info.Agent, Cwd: info.Cwd, ApprovalMode: info.ApprovalMode}
	resumeConvID := ""
	if info.Agent == protocol.AgentAgy {
		resumeConvID = info.NativeConversationID
	}
	rt := m.newSessionRuntime(id, req, info.Cwd, info.ApprovalMode, sink, resumeConvID, onConversation)
	ms.runtime = rt
	if agy, ok := rt.(*agyAdapter); ok {
		ms.hookAgent = agy
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = rt.Close(ctx)
		return protocol.SessionInfo{}, errors.New("manager closed")
	}
	if live := m.sessions[id]; live != nil {
		liveInfo := live.info
		m.mu.Unlock()
		_ = rt.Close(ctx)
		return liveInfo, nil
	}
	m.starting[id] = ms
	m.mu.Unlock()
	cleanupStart := func() {
		bootMu.Lock()
		aborted = true
		bootMu.Unlock()
		_ = rt.Close(ctx)
		m.mu.Lock()
		if m.starting[id] == ms {
			delete(m.starting, id)
		}
		if m.sessions[id] == ms {
			delete(m.sessions, id)
			delete(m.subs, id)
		}
		m.notifyWaitersLocked(ms)
		ms.closeDone()
		m.mu.Unlock()
	}
	if err := rt.Start(ctx); err != nil {
		cleanupStart()
		return protocol.SessionInfo{}, fmt.Errorf("start session: %w", err)
	}
	if !m.opts.SkipNativeContextCheck {
		if verifier, ok := rt.(nativeContextVerifier); ok {
			if verr := verifier.VerifyNativeContext(ctx, id, hasHistory); verr != nil {
				cleanupStart()
				return protocol.SessionInfo{}, fmt.Errorf("%w: %w: pi native context verification failed: %v", ErrResumeUnsupported, ErrNativeContextMissing, verr)
			}
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cleanupStart()
		return protocol.SessionInfo{}, errors.New("manager closed")
	}
	m.mu.Unlock()
	// Persist the idle transition before replaying Start-time events so
	// a status emitted by Start (for example running) is never overwritten
	// by a stale idle broadcast afterwards. The session is still private
	// in starting while these writes happen; broadcastFor accepts it as
	// owned, then activation publishes it atomically.
	bootMu.Lock()
	if pendingConv != "" {
		m.mu.Lock()
		ms.info.NativeConversationID = pendingConv
		m.mu.Unlock()
		pendingConv = ""
	}
	m.broadcastFor(ms, id, protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusIdle})
	for _, ev := range buffered {
		m.broadcastFor(ms, id, ev)
	}
	buffered = nil
	m.mu.Lock()
	delete(m.starting, id)
	m.sessions[id] = ms
	out := ms.info
	m.mu.Unlock()
	activated = true
	bootMu.Unlock()
	m.NotifySessionsChanged()
	// Queued prompts persisted before a restart resume dispatching once
	// the reopened runtime is live and idle.
	go m.kickQueued(id)
	return out, nil
}

func (m *Manager) startManagedSession(ctx context.Context, id string, ms *managedSession) error {
	if err := ms.runtime.Start(ctx); err != nil {
		// Keep the error history, close the runtime (stops tailers),
		// drop the live record and subscriber map so nothing dangles.
		m.broadcastFor(ms, id, protocol.Event{Type: protocol.EventStatusChanged,
			Status: protocol.StatusError, Detail: "start: " + err.Error()})
		_ = ms.runtime.Close(ctx) // start already failed; close error is secondary
		m.mu.Lock()
		if m.sessions[id] == ms {
			delete(m.sessions, id)
			delete(m.subs, id)
		}
		m.notifyWaitersLocked(ms)
		ms.closeDone()
		m.mu.Unlock()
		return fmt.Errorf("start session: %w", err)
	}
	return nil
}

// session returns the managed live session or nil.
func (m *Manager) session(id string) *managedSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// ownsSessionLocked reports whether ms is the current live or
// still-starting owner of id.
func (m *Manager) ownsSessionLocked(id string, ms *managedSession) bool {
	return m.sessions[id] == ms || m.starting[id] == ms
}

// sessionForHook resolves an agy hook target, including a runtime still
// in its ResumeSession start/verification window so early hooks are not
// dropped.
func (m *Manager) sessionForHook(id string) *managedSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ms := m.sessions[id]; ms != nil {
		return ms
	}
	return m.starting[id]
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
	release, err := m.beginWrite()
	if err != nil {
		return err
	}
	defer release()
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	m.checkoutMu.Lock()
	defer m.checkoutMu.Unlock()
	ms := m.session(id)
	if ms == nil {
		return os.ErrNotExist
	}
	err = ms.runtime.Close(ctx)
	finalized, saveErr := m.finalizeStoppedSession(id, ms)
	if saveErr != nil && err == nil {
		err = saveErr
	}
	if !finalized {
		return err
	}
	// Wake waiters and streams only after `stopped` is on disk — a
	// woken waiter reads the store, never a stale snapshot.
	m.mu.Lock()
	m.notifyWaitersLocked(ms)
	ms.closeDone()
	m.mu.Unlock()
	return err
}

// finalizeStoppedSession removes the live session and persists stopped
// metadata under checkoutMu so worktree removal cannot interleave the
// final metadata write. The bool reports whether this caller finalized it.
func (m *Manager) finalizeStoppedSession(id string, ms *managedSession) (bool, error) {
	ms.evMu.Lock()
	m.mu.Lock()
	if m.sessions[id] != ms {
		m.mu.Unlock()
		ms.evMu.Unlock()
		return false, nil
	}
	delete(m.sessions, id)
	delete(m.subs, id)
	ms.pending = map[string]*protocol.ApprovalRequest{}
	ms.turnSettled = ""
	ms.info.Status = protocol.StatusStopped
	ms.info.NeedsYouReason = ""
	ms.info.UpdatedAt = time.Now()
	snapshot := ms.info
	m.mu.Unlock()
	ms.evMu.Unlock()
	if err := m.store.SaveSession(snapshot); err != nil {
		return true, err
	}
	m.NotifySessionsChanged()
	return true, nil
}

// pathInsideWorktree reports whether p resolves to the worktree or a
// nested path inside it.
func pathInsideWorktree(p, cleanWT string) bool {
	resolved := canonicalCheckoutPath(p)
	if resolved == cleanWT {
		return true
	}
	rel, err := filepath.Rel(cleanWT, resolved)
	return err == nil && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkoutUsesWorktree reports whether cwd or worktreePath resolves to
// the worktree or a nested path inside it.
func checkoutUsesWorktree(cwd, worktreePath, cleanWT string) bool {
	if pathInsideWorktree(cwd, cleanWT) {
		return true
	}
	return worktreePath != "" && pathInsideWorktree(worktreePath, cleanWT)
}

// liveWorktreeUser reports another live session whose checkout is the
// worktree or lives inside it, so cleanup never pulls files out from
// under an active session (including one started from history).
func (m *Manager) liveWorktreeUser(exceptID, worktree string) (string, bool) {
	cleanWT := canonicalCheckoutPath(worktree)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, ms := range m.sessions {
		if id == exceptID {
			continue
		}
		if checkoutUsesWorktree(ms.info.Cwd, ms.info.WorktreePath, cleanWT) {
			return id, true
		}
	}
	return "", false
}

// storedWorktreeUser catches another manager's live session through the
// shared store, since per-manager locking cannot see its runtimes. It
// fails closed when the store cannot be enumerated.
func (m *Manager) storedWorktreeUser(exceptID, worktree string) (string, error) {
	sessions, err := m.store.LoadSessionsStrict()
	if err != nil {
		return "", fmt.Errorf("check stored sessions: %w", err)
	}
	cleanWT := canonicalCheckoutPath(worktree)
	for _, info := range sessions {
		if info.ID == exceptID || info.Status == protocol.StatusStopped {
			continue
		}
		if checkoutUsesWorktree(info.Cwd, info.WorktreePath, cleanWT) {
			return info.ID, nil
		}
	}
	return "", nil
}

// canonicalCheckoutPath resolves symlink aliases so worktree ownership
// checks match the same checkout across alternate path spellings.
func canonicalCheckoutPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(p)
}

// WorktreeRemoveOptions controls managed worktree removal after the
// user has reviewed its preview.
type WorktreeRemoveOptions struct {
	Force        bool
	DeleteBranch bool
	SkipTeardown bool
}

// RemoveWorktree removes the managed worktree belonging to a stopped
// session, updates the stored metadata to point at the repository root,
// and returns the updated info. Live sessions are refused until stopped.
func (m *Manager) RemoveWorktree(ctx context.Context, id string) (protocol.SessionInfo, error) {
	return m.RemoveWorktreeOptions(ctx, id, WorktreeRemoveOptions{})
}

// RemoveWorktreeOptions removes a managed worktree, optionally forcing
// it past local changes and deleting its clean merged branch.
func (m *Manager) RemoveWorktreeOptions(ctx context.Context, id string, opts WorktreeRemoveOptions) (protocol.SessionInfo, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.SessionInfo{}, rerr
	}
	defer release()
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	m.checkoutMu.Lock()
	defer m.checkoutMu.Unlock()
	if ms := m.session(id); ms != nil {
		return protocol.SessionInfo{}, errors.New("stop the session before removing its worktree")
	}
	info, err := m.store.LoadSession(id)
	if err != nil {
		return protocol.SessionInfo{}, err
	}
	if info.Status != protocol.StatusStopped {
		return protocol.SessionInfo{}, fmt.Errorf("session metadata is still %q, not stopped; stop that session from its daemon before removing the worktree", info.Status)
	}
	if info.WorktreePath == "" {
		return protocol.SessionInfo{}, errors.New("session has no managed worktree")
	}
	repoRoot := filepath.Dir(filepath.Dir(info.WorktreePath))
	if filepath.Base(filepath.Dir(info.WorktreePath)) != WorktreesDir {
		return protocol.SessionInfo{}, errors.New("worktree path is not a managed worktree")
	}
	if other, inUse := m.liveWorktreeUser(id, info.WorktreePath); inUse {
		return protocol.SessionInfo{}, fmt.Errorf("worktree is in use by live session %s", other)
	}
	if other, err := m.storedWorktreeUser(id, info.WorktreePath); err != nil {
		return protocol.SessionInfo{}, err
	} else if other != "" {
		return protocol.SessionInfo{}, fmt.Errorf("worktree is in use by session %s", other)
	}
	branch := currentBranch(ctx, info.WorktreePath)
	if opts.DeleteBranch && branch != "" &&
		runGitOK(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch) {
		if n := worktreeUnmergedCount(ctx, repoRoot, branch); n > 0 {
			return protocol.SessionInfo{}, fmt.Errorf("branch %q has %d unmerged commit(s); remove it without deleting the branch", branch, n)
		}
	}
	if !opts.SkipTeardown {
		settings, serr := ReadWorktreeSettings(ctx, repoRoot)
		if serr != nil {
			return protocol.SessionInfo{}, serr
		}
		if terr := runWorktreeCommand(ctx, info.WorktreePath, settings.Teardown); terr != nil {
			return protocol.SessionInfo{}, fmt.Errorf("worktree teardown failed: %w", terr)
		}
	}
	if err := RemoveWorktreeWithOptions(ctx, repoRoot, info.WorktreePath, opts.Force); err != nil {
		return protocol.SessionInfo{}, err
	}
	if opts.DeleteBranch && branch != "" {
		if err := deleteWorktreeBranch(ctx, repoRoot, branch); err != nil {
			return protocol.SessionInfo{}, err
		}
	}
	// Keep custom names; only rewrite the default "agent @ path" label so
	// it no longer points at the removed worktree.
	if info.Name == fmt.Sprintf("%s @ %s", info.Agent, info.WorktreePath) {
		info.Name = fmt.Sprintf("%s @ %s", info.Agent, repoRoot)
	}
	info.WorktreePath = ""
	info.Cwd = repoRoot
	info.UpdatedAt = time.Now()
	if err := m.store.SaveSession(info); err != nil {
		return protocol.SessionInfo{}, err
	}
	m.NotifySessionsChanged()
	return info, nil
}

// SendPrompt forwards a user message.
func (m *Manager) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	return m.SendPromptImages(ctx, id, message, steer, nil)
}

// SendPromptImages stores referenced attachment metadata onto the user
// event and forwards image blocks to runtimes that support them.
func (m *Manager) SendPromptImages(ctx context.Context, id, message string, steer bool, images []protocol.ImageAttachment) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	ms := m.session(id)
	if ms == nil {
		release()
		return os.ErrNotExist
	}
	if len(images) == 0 {
		release()
		return ms.runtime.SendPrompt(ctx, message, steer)
	}
	payload := make([]protocol.ImageAttachment, 0, len(images))
	for _, im := range images {
		p, err := m.store.imagePayload(id, im)
		if err != nil {
			release()
			return err
		}
		payload = append(payload, p)
	}
	ir, ok := ms.runtime.(ImagePromptRuntime)
	if !ok {
		release()
		return ErrUnsupported
	}
	// Release before the runtime call: Close can then cancel the
	// operation via ctx and shut the runtime down without waiting for
	// a potentially blocked PTY/RPC write. Event persistence remains
	// guarded by broadcast/closed.
	release()
	return ir.SendPromptImages(ctx, message, steer, payload)
}

// UploadImage validates and stores one image for the session.
func (m *Manager) UploadImage(id, name, mimeType, data string) (protocol.ImageAttachment, error) {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return protocol.ImageAttachment{}, rerr
	}
	defer release()
	if m.session(id) == nil {
		if _, err := m.store.LoadSession(id); err != nil {
			return protocol.ImageAttachment{}, os.ErrNotExist
		}
	}
	return m.store.saveImage(id, name, mimeType, data)
}

// LoadImage reads a stored image payload for an authenticated viewer.
func (m *Manager) LoadImage(id, imageID string) (protocol.ImageAttachment, []byte, error) {
	return m.store.loadImage(id, imageID)
}

// Abort interrupts the session.
func (m *Manager) Abort(ctx context.Context, id string) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	ms := m.session(id)
	if ms == nil {
		release()
		return os.ErrNotExist
	}
	release()
	return ms.runtime.Abort(ctx)
}

// SendKeys forwards keystrokes.
func (m *Manager) SendKeys(ctx context.Context, id, keys string) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	ms := m.session(id)
	if ms == nil {
		release()
		return os.ErrNotExist
	}
	release()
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

// ResolveApproval routes a decision into the runtime. Form requests are
// validated against their fields before anything reaches the agent, so
// an invalid submission keeps the pending request open for a retry.
func (m *Manager) ResolveApproval(ctx context.Context, requestID string, req protocol.ResolveApprovalRequest) error {
	release, rerr := m.beginWrite()
	if rerr != nil {
		return rerr
	}
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	m.mu.Lock()
	var target *managedSession
	var pending *protocol.ApprovalRequest
	for _, ms := range m.sessions {
		if ap, ok := ms.pending[requestID]; ok {
			target = ms
			pending = ap
			break
		}
	}
	m.mu.Unlock()
	if target == nil {
		release()
		return ErrNoPendingApproval
	}
	if pending != nil && pending.Kind == protocol.ApprovalForm && !req.Cancelled {
		answers, verr := ValidateFormAnswers(pending, req.Answers)
		if verr != nil {
			release()
			return verr
		}
		req.Allow = true
		req.Answers = answers
	}
	d := protocol.ApprovalDecision{
		RequestID: requestID, Allow: req.Allow, Value: req.Value,
		Answers: req.Answers, Scope: req.Scope,
		Cancelled: req.Cancelled, Reason: req.Reason,
	}
	err := target.runtime.ResolveApproval(ctx, d)
	release()
	if err != nil {
		return err
	}
	if pending != nil && pending.Kind == protocol.ApprovalToolPermission &&
		req.Allow && !req.Cancelled && req.Scope == "session" && pending.ToolName != "" {
		m.mu.Lock()
		if target.approvedTools == nil {
			target.approvedTools = map[string]bool{}
		}
		target.approvedTools[pending.ToolName] = true
		m.mu.Unlock()
	}
	return nil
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
	release, rerr := m.beginWrite()
	if rerr != nil {
		return nil, rerr
	}
	ctx, cancelOp := m.operationContext(ctx)
	defer cancelOp()
	ms := m.sessionForHook(sessionID)
	if ms == nil || ms.hookAgent == nil {
		release()
		return nil, os.ErrNotExist
	}
	hookAgent := ms.hookAgent
	release()
	return hookAgent.HandleHook(ctx, event, payload)
}

// Close shuts every runtime down and wakes waiters.
func (m *Manager) Close(ctx context.Context) {
	m.opsMu.Lock()
	m.mu.Lock()
	if m.closed {
		done := m.closeDone
		m.mu.Unlock()
		m.opsMu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
			}
		}
		return
	}
	m.closed = true
	m.closeCancel()
	m.closeDone = make(chan struct{})
	if m.transfers != nil {
		m.transfers.close()
	}
	done := m.closeDone
	m.mu.Unlock()
	for m.opsInFlight > 0 {
		m.opsCond.Wait()
	}
	m.opsMu.Unlock()
	// Taking the persist write lock waits for any broadcast already
	// writing; live sessions were already cleared/closed-marked, so
	// later broadcasts return without touching the store.
	m.persistMu.Lock()
	m.mu.Lock()
	sessions := m.sessions
	for id, ms := range m.starting {
		if _, exists := sessions[id]; !exists {
			sessions[id] = ms
		}
	}
	m.sessions = map[string]*managedSession{}
	m.starting = map[string]*managedSession{}
	m.subs = map[string]map[*Subscription]struct{}{}
	m.mu.Unlock()
	m.persistMu.Unlock()
	if m.changes != nil {
		m.changes.close()
	}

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
			ms.pending = map[string]*protocol.ApprovalRequest{}
			ms.turnSettled = ""
			ms.info.Status = protocol.StatusStopped
			ms.info.NeedsYouReason = ""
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
	if m.leaseRelease != nil {
		m.leaseRelease()
		m.leaseRelease = nil
	}
	close(done)
}
