//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"sync"

	"amate/internal/protocol"
)

// AgyConfig configures an agy PTY subprocess.
type AgyConfig struct {
	// Binary is the agy executable (default "agy").
	Binary string
	// Args are extra arguments (default none).
	Args []string
	// Cwd is the session working directory.
	Cwd string
	// Env carries extra environment entries for the child. The adapter
	// always sets AMATE_DAEMON_URL, AMATE_SESSION_ID, AMATE_TOKEN.
	Env []string
	// DaemonURL is forwarded to the child's hook forwarder.
	DaemonURL string
	// Token is the daemon bearer token forwarded to the child env.
	Token string
	// ApprovalMode is the session's approval policy for PreToolUse.
	ApprovalMode protocol.ApprovalMode
	// RegisterHooks merges amate's hook entry into <Cwd>/.agents/
	// hooks.json before spawn (and removes it on Close). Required for
	// an unmodified agy binary to reach the daemon's hook endpoint.
	RegisterHooks bool
	// OnConversation receives the agy conversation ID from hook
	// payloads (SessionStart and later events) so the daemon can bind
	// it to the stored session for reliable native resume.
	OnConversation func(conversationID string)
	// ResumeConversationID pins a resumed adapter to the recorded
	// conversation identity: mismatched hook identities are rejected
	// and the first transcript bind starts at the current file tail so
	// old rows are not appended again to the Amate event log.
	ResumeConversationID string
	// HookCommand overrides how hooks invoke the forwarder (default:
	// absolute `amate` from PATH, else "amate hook"). Tests inject a
	// script path here.
	HookCommand string
}

// AgyHookRequest is the body the `amate hook` forwarder posts to
// POST /api/v1/hooks/agy.
type AgyHookRequest struct {
	SessionID string          `json:"session_id"`
	Event     string          `json:"event"`
	Payload   json.RawMessage `json:"payload"`
}

// agyHookPayload is the union of fields agy sends to hook commands on
// stdin (see .trellis/spec/protocol.md).
type agyHookPayload struct {
	HookEventName      string           `json:"hookEventName"`
	ConversationID     string           `json:"conversationId"`
	RootConversationID string           `json:"rootConversationId"`
	TranscriptPath     string           `json:"transcriptPath"`
	Cwd                string           `json:"cwd"`
	Error              string           `json:"error"`
	ToolCall           *agyHookToolCall `json:"toolCall"`
}

type agyHookToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// ptyRing is a bounded byte buffer of recent terminal output.
type ptyRing struct {
	mu   sync.Mutex
	buf  []byte
	size int
}

func newPtyRing(size int) *ptyRing { return &ptyRing{size: size} }

func (r *ptyRing) Write(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) >= r.size {
		r.buf = append(r.buf[:0], p[len(p)-r.size:]...)
		return
	}
	if len(r.buf)+len(p) > r.size {
		r.buf = r.buf[len(r.buf)+len(p)-r.size:]
	}
	r.buf = append(r.buf, p...)
}

func (r *ptyRing) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.buf)
}
