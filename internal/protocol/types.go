// Package protocol defines the unified types shared by the Amate daemon
// (amated) and all MyGo clients. It depends only on the standard library
// and MUST carry no build tags so clients compile on darwin, windows,
// linux, android, and ios. Host-only code (processes, PTY, sockets) lives
// under internal/daemon behind //go:build !android && !ios.
package protocol

import (
	"encoding/json"
	"time"
)

// AgentKind identifies which agent implementation drives a session.
type AgentKind string

const (
	AgentPi  AgentKind = "pi"
	AgentAgy AgentKind = "agy"
)

// SessionStatus is the lifecycle state of a session.
type SessionStatus string

const (
	StatusIdle     SessionStatus = "idle"
	StatusRunning  SessionStatus = "running"
	StatusNeedsYou SessionStatus = "needs_you"
	StatusDone     SessionStatus = "done"
	StatusError    SessionStatus = "error"
	StatusStopped  SessionStatus = "stopped"
)

// Settled reports whether the status is terminal for WaitForSettled:
// the session is no longer making unattended progress.
func (s SessionStatus) Settled() bool {
	switch s {
	case StatusDone, StatusNeedsYou, StatusError, StatusStopped:
		return true
	}
	return false
}

// ApprovalMode controls how agent tool-permission requests are handled.
type ApprovalMode string

const (
	// ApprovalAuto lets the daemon answer agent approval requests itself.
	ApprovalAuto ApprovalMode = "auto"
	// ApprovalManual forwards every approval request to the user and
	// blocks the agent until a decision arrives.
	ApprovalManual ApprovalMode = "manual"
)

// EventType enumerates every record the daemon emits on a session's
// event stream.
type EventType string

const (
	EventSessionCreated    EventType = "session.created"
	EventStatusChanged     EventType = "status.changed"
	EventUserMessage       EventType = "user.message"
	EventTextDelta         EventType = "text.delta"
	EventTextDone          EventType = "text.done"
	EventThinkingDelta     EventType = "thinking.delta"
	EventThinkingDone      EventType = "thinking.done"
	EventToolStart         EventType = "tool.start"
	EventToolUpdate        EventType = "tool.update"
	EventToolEnd           EventType = "tool.end"
	EventApprovalRequested EventType = "approval.requested"
	EventApprovalResolved  EventType = "approval.resolved"
	EventPtySnapshot       EventType = "pty.snapshot"
	EventTurnDone          EventType = "turn.done"
	EventTurnError         EventType = "turn.error"
)

// Event is one record on a session's event stream. Seq is a monotonic,
// per-session sequence number assigned by the daemon's Store when the
// event is persisted; consumers replay with ?after_seq=<last seen>.
//
// Not every field is meaningful for every Type: deltas carry Delta,
// tool lifecycle events carry ToolCallID/ToolName/ToolArgs/ToolResult,
// approval events carry Approval/Decision, and Raw optionally preserves
// the source record for debugging.
type Event struct {
	Seq        int64             `json:"seq"`
	SessionID  string            `json:"session_id"`
	Type       EventType         `json:"type"`
	Timestamp  time.Time         `json:"timestamp"`
	Text       string            `json:"text,omitempty"`
	Delta      string            `json:"delta,omitempty"`
	Thinking   string            `json:"thinking,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	ToolName   string            `json:"tool_name,omitempty"`
	ToolArgs   json.RawMessage   `json:"tool_args,omitempty"`
	ToolResult string            `json:"tool_result,omitempty"`
	IsError    bool              `json:"is_error,omitempty"`
	Status     SessionStatus     `json:"status,omitempty"`
	Detail     string            `json:"detail,omitempty"`
	Approval   *ApprovalRequest  `json:"approval,omitempty"`
	Decision   *ApprovalDecision `json:"decision,omitempty"`
	Images     []ImageAttachment `json:"images,omitempty"`
	Raw        json.RawMessage   `json:"raw,omitempty"`
}

// SessionInfo is the persisted metadata of one session.
type SessionInfo struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Agent           AgentKind     `json:"agent"`
	Cwd             string        `json:"cwd"`
	Branch          string        `json:"branch,omitempty"`
	WorktreePath    string        `json:"worktree_path,omitempty"`
	ParentSessionID string        `json:"parent_session_id,omitempty"`
	BriefID         string        `json:"brief_id,omitempty"`
	ApprovalMode    ApprovalMode  `json:"approval_mode"`
	Status          SessionStatus `json:"status"`
	NeedsYouReason  string        `json:"needs_you_reason,omitempty"`
	// Interrupted marks a conversation whose agent stopped without a
	// clean shutdown (daemon restart or crash). Resuming clears it.
	Interrupted bool `json:"interrupted,omitempty"`
	// Archived hides a finished conversation from the default list until
	// the user explicitly opens history for it again.
	Archived bool `json:"archived,omitempty"`
	// NativeConversationID stores an agent-native conversation ID when
	// the runtime can bind a reliable resume identity (agy hook
	// SessionStart). Pi uses the stable Amate session ID directly.
	NativeConversationID string    `json:"native_conversation_id,omitempty"`
	LastSeq              int64     `json:"last_seq"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// ApprovalRequestKind names the interaction shape an agent asked for.
type ApprovalRequestKind string

const (
	ApprovalConfirm        ApprovalRequestKind = "confirm"
	ApprovalSelect         ApprovalRequestKind = "select"
	ApprovalInput          ApprovalRequestKind = "input"
	ApprovalEditor         ApprovalRequestKind = "editor"
	ApprovalToolPermission ApprovalRequestKind = "tool_permission"
)

// ApprovalRequest is a question the agent needs the user to answer
// before it can continue.
type ApprovalRequest struct {
	ID        string              `json:"id"`
	SessionID string              `json:"session_id"`
	Kind      ApprovalRequestKind `json:"kind"`
	Title     string              `json:"title,omitempty"`
	Message   string              `json:"message,omitempty"`
	Options   []string            `json:"options,omitempty"`
	ToolName  string              `json:"tool_name,omitempty"`
	ToolArgs  json.RawMessage     `json:"tool_args,omitempty"`
	CreatedAt time.Time           `json:"created_at"`
}

// ApprovalDecision is the user's answer to an ApprovalRequest.
type ApprovalDecision struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
	// Value carries the selected option (select), entered text
	// (input/editor), or is empty for confirm/tool_permission.
	Value     string `json:"value,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Brief is a structured plan handed to or produced by a session.
type Brief struct {
	ID                 string    `json:"id"`
	Title              string    `json:"title"`
	Goal               string    `json:"goal,omitempty"`
	PlanMarkdown       string    `json:"plan_markdown,omitempty"`
	AcceptanceCriteria []string  `json:"acceptance_criteria,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// DiffFile is one changed file in a workspace diff.
type DiffFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // "added" | "modified" | "deleted" | "renamed" | "untracked"
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Patch   string `json:"patch,omitempty"`
}

// WorkspaceDiff summarizes the git state of a session's working
// directory. IsRepo false means Cwd is not inside a git repository.
type WorkspaceDiff struct {
	Cwd    string     `json:"cwd"`
	Branch string     `json:"branch,omitempty"`
	IsRepo bool       `json:"is_repo"`
	Clean  bool       `json:"clean"`
	Files  []DiffFile `json:"files,omitempty"`
}

// --- Git operations (M4) -------------------------------------------------

// GitFileEntry is one changed path in a structured git status. Status
// is "added" | "modified" | "deleted" | "renamed" | "untracked" |
// "conflicted"; OrigPath carries the old name for renames. Staged
// marks whether the entry sits in the index.
type GitFileEntry struct {
	Path     string `json:"path"`
	OrigPath string `json:"orig_path,omitempty"`
	Status   string `json:"status"`
	Staged   bool   `json:"staged"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
}

// GitStatus is the full structured state of a session's repository:
// branch tracking plus four file buckets (staged, unstaged,
// untracked, conflicted). A path may appear in both Staged and
// Unstaged when it has staged content plus further worktree edits.
// Clean is true when every bucket is empty. IsRepo false means Cwd is
// not inside a repo.
type GitStatus struct {
	Cwd        string         `json:"cwd"`
	Branch     string         `json:"branch,omitempty"`
	IsRepo     bool           `json:"is_repo"`
	Clean      bool           `json:"clean"`
	Ahead      int            `json:"ahead"`
	Behind     int            `json:"behind"`
	Staged     []GitFileEntry `json:"staged"`
	Unstaged   []GitFileEntry `json:"unstaged"`
	Untracked  []GitFileEntry `json:"untracked"`
	Conflicted []GitFileEntry `json:"conflicted"`
}

// GitPathsRequest selects paths for stage/unstage/discard. All=true
// applies to every path (stage/unstage only — discard always takes
// explicit paths so nothing is deleted by accident).
type GitPathsRequest struct {
	Paths []string `json:"paths,omitempty"`
	All   bool     `json:"all,omitempty"`
}

// GitCommitRequest commits the staged index. Message is required.
type GitCommitRequest struct {
	Message string `json:"message"`
}

// GitCommitResult reports the commit just created.
type GitCommitResult struct {
	Hash      string `json:"hash"`
	ShortHash string `json:"short_hash"`
	Summary   string `json:"summary"`
}

// GitLogEntry is one commit in a git log listing.
type GitLogEntry struct {
	Hash      string    `json:"hash"`
	ShortHash string    `json:"short_hash"`
	Parents   []string  `json:"parents,omitempty"`
	Author    string    `json:"author"`
	Date      time.Time `json:"date"`
	Subject   string    `json:"subject"`
	Refs      []string  `json:"refs,omitempty"`
}

// GitLogResponse lists commits of the session repository.
type GitLogResponse struct {
	Cwd     string        `json:"cwd"`
	Branch  string        `json:"branch,omitempty"`
	IsRepo  bool          `json:"is_repo"`
	Commits []GitLogEntry `json:"commits"`
}

// GitBranchesResponse lists local and remote branches.
type GitBranchesResponse struct {
	Cwd     string   `json:"cwd"`
	Branch  string   `json:"branch,omitempty"`
	IsRepo  bool     `json:"is_repo"`
	Local   []string `json:"local"`
	Remotes []string `json:"remotes"`
}

// GitCheckoutRequest switches the session repository to Branch.
type GitCheckoutRequest struct {
	Branch string `json:"branch"`
	Create bool   `json:"create,omitempty"`
}

// GitCommitDetailResponse describes one commit and its patch.
type GitCommitDetailResponse struct {
	Commit GitLogEntry `json:"commit"`
	Files  []DiffFile  `json:"files"`
	Patch  string      `json:"patch,omitempty"`
}

// --- Workspace files (M4) ------------------------------------------------

// FileEntry is one child in a workspace directory listing. Path is a
// workspace-relative POSIX path.
type FileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

// FileTreeResponse lists the direct children of one directory.
type FileTreeResponse struct {
	Cwd     string      `json:"cwd"`
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

// FileReadResponse returns a text file's content, marked Binary when
// the content is not printable text (Content empty then), and
// Truncated when the file exceeded the read cap. Version identifies
// the exact content snapshot for conflict-checked saves.
type FileReadResponse struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	LineCount int    `json:"line_count"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	Version   string `json:"version,omitempty"`
}

// FileWriteRequest saves a text file. BaseVersion must match the file's
// current version unless Force is set; Create refuses overwriting an
// existing file.
type FileWriteRequest struct {
	Path        string `json:"path"`
	Content     string `json:"content"`
	BaseVersion string `json:"base_version,omitempty"`
	Create      bool   `json:"create,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

// FileWriteResponse reports the saved file's new version and size.
type FileWriteResponse struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Version string `json:"version"`
}

// FileMkdirRequest creates one directory inside a workspace. Path is
// workspace-relative.
type FileMkdirRequest struct {
	Path string `json:"path"`
}

// FileRenameRequest renames or moves one workspace-relative path.
type FileRenameRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// FileDeleteRequest deletes one workspace-relative file or directory.
type FileDeleteRequest struct {
	Path string `json:"path"`
}

// FileSearchResponse lists workspace files whose path matches Query.
type FileSearchResponse struct {
	Query   string      `json:"query"`
	Entries []FileEntry `json:"entries"`
}

// --- Interactive terminal (M4) -------------------------------------------

// TerminalInfo describes one standalone interactive PTY.
type TerminalInfo struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id,omitempty"`
	Name      string    `json:"name"`
	Cwd       string    `json:"cwd"`
	Cols      int       `json:"cols"`
	Rows      int       `json:"rows"`
	Alive     bool      `json:"alive"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateTerminalRequest spawns a standalone shell PTY. SessionID
// optionally links the terminal to a session; Cwd defaults to the
// session's (or daemon's) working directory. Cols/Rows default to
// 120x40 when zero.
type CreateTerminalRequest struct {
	SessionID string `json:"session_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Shell     string `json:"shell,omitempty"`
	Cols      int    `json:"cols,omitempty"`
	Rows      int    `json:"rows,omitempty"`
}

// TerminalsResponse lists terminals.
type TerminalsResponse struct {
	Terminals []TerminalInfo `json:"terminals"`
}

// TerminalChunk is one sequenced slice of raw PTY bytes. Data is
// base64 so arbitrary ANSI/binary/UTF-8 survives JSON and SSE
// cleanly. Closed marks the terminal's last chunk.
type TerminalChunk struct {
	Seq    int64  `json:"seq"`
	Data   string `json:"data"`
	Closed bool   `json:"closed,omitempty"`
}

// TerminalInputRequest writes input to a PTY. Data is base64-encoded
// raw bytes; Text is a UTF-8 convenience used when Data is empty.
type TerminalInputRequest struct {
	Data string `json:"data,omitempty"`
	Text string `json:"text,omitempty"`
}

// TerminalResizeRequest changes a PTY's window size.
type TerminalResizeRequest struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// NeedsYouItem is one entry of the aggregated needs-you list: a session
// waiting on a human decision.
type NeedsYouItem struct {
	SessionID   string           `json:"session_id"`
	SessionName string           `json:"session_name"`
	Agent       AgentKind        `json:"agent"`
	Status      SessionStatus    `json:"status"`
	Reason      string           `json:"reason,omitempty"`
	Approval    *ApprovalRequest `json:"approval,omitempty"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// --- HTTP API request/response types (amated /api/v1) ---

// CreateSessionRequest creates a session. Agent is required; when Cwd
// is empty the daemon's working directory is used.
type CreateSessionRequest struct {
	Agent        AgentKind    `json:"agent"`
	Name         string       `json:"name,omitempty"`
	Cwd          string       `json:"cwd,omitempty"`
	ApprovalMode ApprovalMode `json:"approval_mode,omitempty"`
	// WorktreeBranch, when set, creates an isolated git worktree under
	// <cwd>/.amate-worktrees/ from BaseRef (default HEAD) and runs the
	// session inside it.
	WorktreeBranch  string `json:"worktree_branch,omitempty"`
	BaseRef         string `json:"base_ref,omitempty"`
	BriefID         string `json:"brief_id,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
}

// SendPromptRequest sends a user message to the session. Steer queues
// the message while the agent is streaming (pi) or is ignored by agents
// without steering support (agy).
type SendPromptRequest struct {
	Message string            `json:"message"`
	Steer   bool              `json:"steer,omitempty"`
	Images  []ImageAttachment `json:"images,omitempty"`
}

// ImageUploadRequest uploads one base64 image to a session's store.
type ImageUploadRequest struct {
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

// ImageAttachment is a stored chat image. Data is only populated on
// upload payloads and runtime prompt blocks.
type ImageAttachment struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size,omitempty"`
	Data     string `json:"data,omitempty"`
}

// SendKeysRequest sends raw keystrokes or a named key to a PTY-backed
// session. Keys may be literal text or one of the names understood by
// the adapter (e.g. "Enter", "Esc", "Ctrl-C", "y", "n", "1", "2").
type SendKeysRequest struct {
	Keys string `json:"keys"`
}

// WaitRequest blocks until the session reaches a settled status or the
// timeout elapses. TimeoutMS <= 0 waits indefinitely (bounded by the
// HTTP request context).
type WaitRequest struct {
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// WaitResponse reports the session status observed when the wait
// returned. Settled is true when the status is a settled state, false
// on timeout/cancellation.
type WaitResponse struct {
	SessionID string        `json:"session_id"`
	Status    SessionStatus `json:"status"`
	Settled   bool          `json:"settled"`
	Session   *SessionInfo  `json:"session,omitempty"`
}

// ResolveApprovalRequest answers a pending ApprovalRequest. The path
// parameter is the request ID; the body mirrors ApprovalDecision
// without RequestID.
type ResolveApprovalRequest struct {
	Allow     bool   `json:"allow"`
	Value     string `json:"value,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// SaveBriefRequest creates or updates a Brief. ID is assigned by the
// daemon when empty.
type SaveBriefRequest struct {
	ID                 string   `json:"id,omitempty"`
	Title              string   `json:"title"`
	Goal               string   `json:"goal,omitempty"`
	PlanMarkdown       string   `json:"plan_markdown,omitempty"`
	AcceptanceCriteria []string `json:"acceptance_criteria,omitempty"`
}

// SnapshotResponse returns the PTY-backed session's recent terminal
// text, or the event-stream status for non-PTY sessions.
type SnapshotResponse struct {
	SessionID string `json:"session_id"`
	Snapshot  string `json:"snapshot"`
	Status    string `json:"status,omitempty"`
}

// SessionsResponse lists sessions.
type SessionsResponse struct {
	Sessions []SessionInfo `json:"sessions"`
	Total    int           `json:"total,omitempty"`
	HasMore  bool          `json:"has_more,omitempty"`
	// Incomplete is true when stored session metadata on the daemon
	// could not all be read; callers must not treat missing rows as
	// deletions based on an incomplete listing.
	Incomplete bool `json:"incomplete,omitempty"`
}

// EventsResponse returns persisted events after a cursor.
type EventsResponse struct {
	SessionID string  `json:"session_id"`
	Events    []Event `json:"events"`
	LastSeq   int64   `json:"last_seq"`
}

// NeedsYouResponse aggregates sessions waiting on a user.
type NeedsYouResponse struct {
	Items []NeedsYouItem `json:"items"`
}

// BriefsResponse lists briefs.
type BriefsResponse struct {
	Briefs []Brief `json:"briefs"`
}

// ErrorResponse is the uniform error body for /api/v1 failures.
type ErrorResponse struct {
	Error string `json:"error"`
}

// --- Host info and directory browsing (v0.2.3) ---

// HostInfo reports the host environment and resolved agent command
// entries. Found indicates a resolved entry command path (possibly a
// shell fallback); it does not confirm that a session actually started.
type HostInfo struct {
	OS              string   `json:"os"`
	Arch            string   `json:"arch"`
	HomeDir         string   `json:"home_dir"`
	DefaultRoot     string   `json:"default_root"`
	PiPath          string   `json:"pi_path"`
	PiFound         bool     `json:"pi_found"`
	PiIsShim        bool     `json:"pi_is_shim"`
	PiShimResolved  bool     `json:"pi_shim_resolved,omitempty"`
	AgyPath         string   `json:"agy_path"`
	AgyFound        bool     `json:"agy_found"`
	AgyIsShim       bool     `json:"agy_is_shim,omitempty"`
	AgyShimResolved bool     `json:"agy_shim_resolved,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
	// Capabilities advertises optional daemon features so clients can
	// probe support without guessing (for example "session-events" for
	// the global GET /api/v1/events change stream).
	Capabilities []string `json:"capabilities,omitempty"`
	// Addresses lists non-loopback interface addresses on the daemon
	// host so clients can show candidate LAN host URLs without network
	// scanning (sorted, deduplicated).
	Addresses []string `json:"addresses,omitempty"`
}

// SkillStatus reports the bundled agent skill's state on a host.
// Status is "installed", "outdated" or "missing".
type SkillStatus struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// DirRoot is a quick location in the directory browser.
type DirRoot struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// DirEntry is one child directory in the directory browser.
type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsGit bool   `json:"is_git"`
}

// FSDirsResponse lists subdirectories of one host directory.
type FSDirsResponse struct {
	Path    string     `json:"path"`
	Parent  string     `json:"parent"`
	Entries []DirEntry `json:"entries"`
	Roots   []DirRoot  `json:"roots"`
}

// FSMkdirRequest creates a new directory under Parent.
type FSMkdirRequest struct {
	Parent string `json:"parent"`
	Name   string `json:"name"`
}

// FSMkdirResponse returns the created directory's absolute path.
type FSMkdirResponse struct {
	Path string `json:"path"`
}

// GitCloneRequest clones URL into Parent/Name.
type GitCloneRequest struct {
	URL    string `json:"url"`
	Parent string `json:"parent"`
	Name   string `json:"name,omitempty"`
}

// GitCloneResponse returns the cloned repository path.
type GitCloneResponse struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// OpenTarget is one detected way to open a directory on the host.
type OpenTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OpenTargetsResponse lists built-in open-in choices.
type OpenTargetsResponse struct {
	Targets []OpenTarget `json:"targets"`
}

// OpenPathRequest launches a host command for Path. Command is an
// optional custom command line; built-in targets use TargetID.
type OpenPathRequest struct {
	Path     string `json:"path"`
	TargetID string `json:"target_id,omitempty"`
	Command  string `json:"command,omitempty"`
	Reveal   bool   `json:"reveal,omitempty"`
}

// WorktreeRemovalPreview describes what removing one managed worktree
// would discard and whether its branch can be deleted safely.
type WorktreeRemovalPreview struct {
	SessionID          string     `json:"session_id"`
	Path               string     `json:"path"`
	RepoRoot           string     `json:"repo_root"`
	Branch             string     `json:"branch,omitempty"`
	Changes            []DiffFile `json:"changes"`
	Unmerged           int        `json:"unmerged"`
	CanRemove          bool       `json:"can_remove"`
	Reason             string     `json:"reason,omitempty"`
	IsLive             bool       `json:"is_live,omitempty"`
	Dirty              bool       `json:"dirty,omitempty"`
	BranchBusy         bool       `json:"branch_busy,omitempty"`
	TeardownConfigured bool       `json:"teardown_configured,omitempty"`
}

// WorktreeSettings configures managed worktree creation and removal for
// one repository. Include lists repository-relative files copied into new
// worktrees; Setup and Teardown are shell-free command lines.
type WorktreeSettings struct {
	Include  []string `json:"include,omitempty"`
	Setup    string   `json:"setup,omitempty"`
	Teardown string   `json:"teardown,omitempty"`
}
