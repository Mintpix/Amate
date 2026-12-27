//go:build windows

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"amate/internal/protocol"
)

// errNoPTY is the clean failure for anything needing a real PTY on
// Windows — ConPTY isn't reachable from pure Go, so agy sessions and
// PTY fallbacks degrade explicitly instead of panicking.
var errNoPTY = errors.New("interactive PTY unavailable on windows")

// agyAdapter is the Windows stand-in: agy needs a real PTY, which the
// platform can't provide from pure Go. Every SessionRuntime method is
// implemented; Start fails clearly so the session reports the reason
// instead of crashing.
type agyAdapter struct {
	cfg      AgyConfig
	sink     EventSink
	sid      string
	done     chan struct{}
	doneOnce sync.Once
	stream   *ptyStream
}

// NewAgyAdapter prepares an agy runtime that will fail its Start with
// a clear message on Windows.
func NewAgyAdapter(sessionID string, cfg AgyConfig, sink EventSink) SessionRuntime {
	return &agyAdapter{
		cfg:    cfg,
		sink:   sink,
		sid:    sessionID,
		done:   make(chan struct{}),
		stream: newPTYStream(ptyReplayBytes),
	}
}

func (a *agyAdapter) emit(ev protocol.Event) {
	ev.SessionID = a.sid
	if a.sink != nil {
		a.sink(ev)
	}
}

// markDone closes done exactly once, so concurrent/repeated Start
// and Close never double-close the channel.
func (a *agyAdapter) markDone() { a.doneOnce.Do(func() { close(a.done) }) }

// Start reports the missing PTY through the event stream AND as an
// error, then ends the session channel so nothing waits on a child
// that never ran.
func (a *agyAdapter) Start(ctx context.Context) error {
	a.emit(protocol.Event{
		Type:   protocol.EventStatusChanged,
		Status: protocol.StatusError,
		Detail: "agy needs an interactive PTY, unavailable on windows",
	})
	a.stream.Close()
	a.markDone()
	return errNoPTY
}

func (a *agyAdapter) SendPrompt(ctx context.Context, message string, steer bool) error {
	return errNoPTY
}

func (a *agyAdapter) Abort(ctx context.Context) error { return errNoPTY }

func (a *agyAdapter) ResolveApproval(ctx context.Context, decision protocol.ApprovalDecision) error {
	return errNoPTY
}

func (a *agyAdapter) SendKeys(ctx context.Context, keys string) error {
	return ErrUnsupported
}

// Snapshot explains why there is no screen instead of returning a
// confusing empty frame.
func (a *agyAdapter) Snapshot() string {
	return fmt.Sprintf("agy session %s: interactive PTY unavailable on windows", a.sid)
}

func (a *agyAdapter) Close(ctx context.Context) error {
	a.markDone()
	return nil
}

// HandleHook answers forwarded hook events: PreToolUse denies so an
// agy (which can't run anyway) never silently proceeds; everything
// else no-ops.
func (a *agyAdapter) HandleHook(ctx context.Context, event string, payload json.RawMessage) (any, error) {
	if event == "PreToolUse" {
		return map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       "deny",
				"permissionDecisionReason": "agy PTY unavailable on windows",
			},
		}, nil
	}
	return nil, nil
}

// ptyAttachable surface — a live PTY never exists on Windows, but the
// methods exist so the manager's interface checks stay honest.
func (a *agyAdapter) WriteRawPTY(data []byte) error  { return errNoPTY }
func (a *agyAdapter) ResizePTY(cols, rows int) error { return errNoPTY }
func (a *agyAdapter) PTYStream() *ptyStream          { return a.stream }
