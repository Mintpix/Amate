//go:build !android && !ios

package daemon

import (
	"context"

	"amate/internal/protocol"
)

// EventSink receives events produced by a session runtime. The Manager
// persists them to the Store and broadcasts them to subscribers, so an
// adapter must emit strictly through the sink and never mutate an Event
// after passing it on.
type EventSink func(protocol.Event)

// SessionRuntime is one live agent process behind a session. Methods
// must be safe for concurrent use; the Manager never calls Close twice.
type SessionRuntime interface {
	// Start launches the agent and begins producing events. It returns
	// once the process is running, not when it settles.
	Start(ctx context.Context) error

	// SendPrompt delivers a user message. steer queues it while the
	// agent is streaming when the agent supports steering.
	SendPrompt(ctx context.Context, message string, steer bool) error

	// Abort interrupts the agent's current work without killing the
	// process.
	Abort(ctx context.Context) error

	// ResolveApproval answers a pending approval request previously
	// emitted as an approval.requested event. It returns an error when
	// no such request is outstanding.
	ResolveApproval(ctx context.Context, decision protocol.ApprovalDecision) error

	// SendKeys forwards raw input to agents with an interactive
	// terminal (PTY). Non-terminal agents return ErrUnsupported.
	SendKeys(ctx context.Context, keys string) error

	// Snapshot returns recent human-readable state (PTY screen text
	// when available) for the fallback view.
	Snapshot() string

	// Close terminates the agent gracefully with a bounded escalation
	// to force.
	Close(ctx context.Context) error
}

// ImagePromptRuntime is implemented by runtimes that accept image
// blocks alongside a prompt (pi RPC).
type ImagePromptRuntime interface {
	SendPromptImages(ctx context.Context, message string, steer bool, images []protocol.ImageAttachment) error
}

// HandlerStub errors shared by adapters.
var (
	// ErrUnsupported is returned when an operation does not apply to
	// the agent kind (e.g. SendKeys to a non-PTY agent).
	ErrUnsupported = errConst("operation not supported by this agent")
	// ErrNoPendingApproval is returned when ResolveApproval finds no
	// matching outstanding request.
	ErrNoPendingApproval = errConst("no pending approval with that id")
)

type errConst string

func (e errConst) Error() string { return string(e) }
