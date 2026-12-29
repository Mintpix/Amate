// backend.go defines the daemon-facing surface the UI uses. *client.Client
// implements it; tests supply a fast deterministic mock.
package ui

import (
	"context"
	"io"

	"amate/internal/client"
	"amate/internal/protocol"
)

// Backend is the subset of the amated HTTP/SSE API the UI needs.
// Implementations must be safe for concurrent use; the app calls them
// from background goroutines and delivers results to the UI thread.
type Backend interface {
	Health(ctx context.Context) (map[string]any, error)
	ListSessions(ctx context.Context) ([]protocol.SessionInfo, error)
	ListConversations(ctx context.Context) ([]protocol.SessionInfo, error)
	ListSessionsWithStopped(ctx context.Context) ([]protocol.SessionInfo, error)
	SearchSessions(ctx context.Context, query string, limit, offset int) (protocol.SessionsResponse, error)
	CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error)
	ResumeSession(ctx context.Context, id string) (protocol.SessionInfo, error)
	ArchiveSession(ctx context.Context, id string, archived bool) (protocol.SessionInfo, error)
	DeleteSession(ctx context.Context, id string) error
	RemoveWorktree(ctx context.Context, id string) (protocol.SessionInfo, error)
	RemoveWorktreeOptions(ctx context.Context, id string, force, deleteBranch, skipTeardown bool) (protocol.SessionInfo, error)
	WorktreeSettings(ctx context.Context, sessionID string) (protocol.WorktreeSettings, error)
	SaveWorktreeSettings(ctx context.Context, sessionID string, st protocol.WorktreeSettings) (protocol.WorktreeSettings, error)
	PreviewWorktreeRemoval(ctx context.Context, id string) (protocol.WorktreeRemovalPreview, error)
	Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error)
	// StreamEvents replays events after afterSeq, then streams live
	// ones until the connection ends or ctx is cancelled. Returns the
	// last seq delivered (the resume cursor).
	StreamEvents(ctx context.Context, id string, afterSeq int64, onEvent func(protocol.Event)) (int64, error)
	// StreamEventsOpen behaves like StreamEvents but calls onOpen as
	// soon as the stream is established, so a reconnecting UI can clear
	// its banner even when no new event arrives.
	StreamEventsOpen(ctx context.Context, id string, afterSeq int64, onOpen func(), onEvent func(protocol.Event)) (int64, error)
	SendPrompt(ctx context.Context, id, message string, steer bool) error
	SendPromptImages(ctx context.Context, id, message string, steer bool, images []protocol.ImageAttachment) error
	// Ordered prompt queue and message fork/edit surface.
	EnqueuePrompt(ctx context.Context, id string, req protocol.QueuePromptRequest) (protocol.QueuedMessage, error)
	EditQueuedMessage(ctx context.Context, id, itemID, message string) error
	RemoveQueuedMessage(ctx context.Context, id, itemID string) error
	PauseQueue(ctx context.Context, id string, paused bool, reason string) error
	ForkSession(ctx context.Context, id string, req protocol.ForkSessionRequest) (protocol.SessionInfo, error)
	UploadImage(ctx context.Context, id, name, mimeType, data string) (protocol.ImageAttachment, error)
	GetImage(ctx context.Context, id, imageID string) ([]byte, string, error)
	Abort(ctx context.Context, id string) error
	SendKeys(ctx context.Context, id, keys string) error
	Snapshot(ctx context.Context, id string) (string, error)
	Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error)
	ResolveApproval(ctx context.Context, requestID string, req protocol.ResolveApprovalRequest) error
	NeedsYou(ctx context.Context) ([]protocol.NeedsYouItem, error)
	GetBrief(ctx context.Context, id string) (protocol.Brief, error)
	ListBriefs(ctx context.Context) ([]protocol.Brief, error)
	SaveBrief(ctx context.Context, req protocol.SaveBriefRequest) (protocol.Brief, error)

	// M4 Git surface.
	GitStatus(ctx context.Context, sessionID string) (protocol.GitStatus, error)
	DiffScoped(ctx context.Context, sessionID string, staged bool, path string) (protocol.WorkspaceDiff, error)
	GitStage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error
	GitUnstage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error
	GitDiscard(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error
	GitCommit(ctx context.Context, sessionID, message string) (protocol.GitCommitResult, error)
	GitLog(ctx context.Context, sessionID string, limit int) (protocol.GitLogResponse, error)
	GitBranches(ctx context.Context, sessionID string) (protocol.GitBranchesResponse, error)
	GitCheckout(ctx context.Context, sessionID string, req protocol.GitCheckoutRequest) error
	GitCommitDetail(ctx context.Context, sessionID, hash string) (protocol.GitCommitDetailResponse, error)

	// M4 host diagnostics and workspace folder browsing.
	HostInfo(ctx context.Context) (protocol.HostInfo, error)
	SkillStatus(ctx context.Context) (protocol.SkillStatus, error)
	InstallSkill(ctx context.Context) (protocol.SkillStatus, error)
	FSDirs(ctx context.Context, path string) (protocol.FSDirsResponse, error)
	FSMkdir(ctx context.Context, parent, name string) (protocol.FSMkdirResponse, error)
	GitClone(ctx context.Context, req protocol.GitCloneRequest) (protocol.GitCloneResponse, error)
	OpenTargets(ctx context.Context) ([]protocol.OpenTarget, error)
	OpenPath(ctx context.Context, req protocol.OpenPathRequest) error

	// M4 workspace files.
	FileTree(ctx context.Context, sessionID, path string) (protocol.FileTreeResponse, error)
	ReadFile(ctx context.Context, sessionID, path string) (protocol.FileReadResponse, error)
	WriteFile(ctx context.Context, sessionID string, req protocol.FileWriteRequest) (protocol.FileWriteResponse, error)
	FileMkdir(ctx context.Context, sessionID string, req protocol.FileMkdirRequest) error
	FileRename(ctx context.Context, sessionID string, req protocol.FileRenameRequest) error
	FileDelete(ctx context.Context, sessionID, path string) error

	// M4 interactive terminals.
	ListTerminals(ctx context.Context) ([]protocol.TerminalInfo, error)
	CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error)
	DeleteTerminal(ctx context.Context, id string) error
	StreamTerminal(ctx context.Context, id string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error)
	TerminalInput(ctx context.Context, id string, req protocol.TerminalInputRequest) error
	TerminalResize(ctx context.Context, id string, cols, rows int) error
	StreamSessionPTY(ctx context.Context, sessionID string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error)
	SessionPTYInput(ctx context.Context, sessionID string, req protocol.TerminalInputRequest) error
	SessionPTYResize(ctx context.Context, sessionID string, cols, rows int) error
}

// SessionEventsBackend is implemented by backends that can push a
// coalescing conversation-list change signal over GET /api/v1/events.
// The UI only uses it when HostInfo advertises the "session-events"
// capability; otherwise it falls back to adaptive polling.
type SessionEventsBackend interface {
	StreamSessionsChanged(ctx context.Context, onOpen func(), onChange func()) error
}

// TransferBackend is the optional resumable file-transfer capability.
type TransferBackend interface {
	CreateFileTransfer(ctx context.Context, sessionID string, req protocol.FileTransferInitRequest) (protocol.FileTransferInfo, error)
	ListFileTransfers(ctx context.Context, sessionID string) ([]protocol.FileTransferInfo, error)
	GetFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error)
	UploadTransferChunk(ctx context.Context, sessionID, id string, offset int64, data []byte) (protocol.FileTransferInfo, error)
	CommitFileTransfer(ctx context.Context, sessionID, id string, replace bool) (protocol.FileTransferInfo, error)
	CancelFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error)
	DownloadTransfer(ctx context.Context, sessionID, id string, offset int64, dst io.Writer) (int64, error)
}

// RunConfigBackend is the optional repository run-configuration capability.
type RunConfigBackend interface {
	RunConfigs(ctx context.Context, sessionID string) (protocol.RunConfigsResponse, error)
	RunConfigRun(ctx context.Context, sessionID string, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error)
}

type loopbackControl = client.LoopbackControl

// LoopbackBackend is the optional client-side loopback port forwarding
// capability (implemented only by the real LAN client).
type LoopbackBackend interface {
	StartLoopback(ctx context.Context, targetPort int, opts client.LoopbackOptions) (client.LoopbackControl, error)
}

// Compile-time check: the LAN client is a Backend.
var _ Backend = (*client.Client)(nil)
var _ SessionEventsBackend = (*client.Client)(nil)
var _ TransferBackend = (*client.Client)(nil)
var _ RunConfigBackend = (*client.Client)(nil)
var _ LoopbackBackend = (*client.Client)(nil)
