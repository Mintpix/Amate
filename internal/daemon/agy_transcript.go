//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"amate/internal/protocol"
)

// transcriptTailer incrementally reads an agy transcript file (the full
// transcript_full.jsonl preferred over transcriptPath) and converts new
// rows into chat events.
//
// Semantics:
//   - Rows are processed in file order; a partial trailing line is kept
//     for the next poll instead of being parsed wrongly.
//   - Rows are deduplicated by step_index (transcripts may rewrite rows).
//   - PLANNER_RESPONSE.tool_calls emit tool.start; following GENERIC
//     rows are paired FIFO as their tool.end results.
//   - USER_INPUT emits user.message; PLANNER_RESPONSE.thinking emits
//     thinking.done; PLANNER_RESPONSE.content emits text.done; a row
//     carrying error or status ERROR emits turn.error.
type transcriptTailer struct {
	emit func(protocol.Event)

	mu      sync.Mutex
	path    string
	offset  int64
	pending []byte // unterminated tail line
	seen    map[int64]bool
	// pendingCalls queues tool calls awaiting their GENERIC result rows.
	pendingCalls []pendingCall
	notify       chan struct{}
	done         chan struct{}
	stopped      bool
	// openErr suppresses repeated warnings for a not-yet-created file.
	openErrLogged bool
}

type pendingCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

// transcriptRow mirrors the transcript_full.jsonl line schema.
type transcriptRow struct {
	StepIndex int64          `json:"step_index"`
	Source    string         `json:"source"`
	Type      string         `json:"type"`
	Status    string         `json:"status"`
	CreatedAt string         `json:"created_at"`
	Content   string         `json:"content"`
	Thinking  string         `json:"thinking"`
	ToolCalls []transcriptTC `json:"tool_calls"`
	Error     string         `json:"error"`
}

type transcriptTC struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

func newTranscriptTailer(emit func(protocol.Event)) *transcriptTailer {
	t := &transcriptTailer{
		emit:   emit,
		seen:   map[int64]bool{},
		notify: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	return t
}

// resolveTranscriptPath prefers transcript_full.jsonl alongside the
// reported transcript path, then the path itself.
func resolveTranscriptPath(transcriptPath string) string {
	if transcriptPath == "" {
		return ""
	}
	full := filepath.Join(filepath.Dir(transcriptPath), "transcript_full.jsonl")
	if _, err := os.Stat(full); err == nil {
		return full
	}
	return transcriptPath
}

// bind points the tailer at the transcript file and wakes the poll
// loop. Called on SessionStart and whenever a hook carries a
// transcriptPath.
func (t *transcriptTailer) bind(transcriptPath string) {
	t.bindMode(transcriptPath, false)
}

// bindMode binds only the first transcript path for this runtime. A
// resumed conversation uses fromEnd=true so existing rows are skipped
// instead of being appended again to the Amate event log; later paths
// from child hooks are ignored to keep transcript association stable.
func (t *transcriptTailer) bindMode(transcriptPath string, fromEnd bool) {
	p := resolveTranscriptPath(transcriptPath)
	if p == "" {
		return
	}
	t.mu.Lock()
	if t.path == "" {
		t.path = p
		if fromEnd {
			if fi, err := os.Stat(p); err == nil {
				t.offset = fi.Size()
			}
		}
	}
	t.mu.Unlock()
	t.wake()
}

func (t *transcriptTailer) wake() {
	select {
	case t.notify <- struct{}{}:
	default:
	}
}

// poll performs one incremental read right now.
func (t *transcriptTailer) poll() { t.readNew() }

// stop terminates the background poller.
func (t *transcriptTailer) stop() {
	t.mu.Lock()
	if !t.stopped {
		t.stopped = true
		close(t.done)
	}
	t.mu.Unlock()
}

// start runs the background poller: poll on wake, plus a slow periodic
// sweep so rows arriving between hook events still surface.
func (t *transcriptTailer) start() {
	go func() {
		timer := time.NewTicker(500 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-t.done:
				return
			case <-t.notify:
				t.readNew()
			case <-timer.C:
				t.mu.Lock()
				has := t.path != ""
				t.mu.Unlock()
				if has {
					t.readNew()
				}
			}
		}
	}()
}

// readNew appends any new bytes since offset and parses complete lines.
func (t *transcriptTailer) readNew() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.path == "" {
		return
	}
	f, err := os.Open(t.path)
	if err != nil {
		if !t.openErrLogged && !os.IsNotExist(err) {
			t.openErrLogged = true
			t.emit(protocol.Event{Type: protocol.EventStatusChanged,
				Detail: "transcript open: " + err.Error()})
		}
		return
	}
	defer func() { _ = f.Close() }() // best-effort release

	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	chunk, err := io.ReadAll(f)
	if err != nil || len(chunk) == 0 {
		return
	}
	t.offset += int64(len(chunk))

	data := append(t.pending, chunk...)
	start := 0
	for i, b := range data {
		if b != '\n' {
			continue
		}
		line := data[start:i]
		start = i + 1
		if len(line) == 0 {
			continue
		}
		t.processLine(line)
	}
	// Keep the unterminated tail for the next poll.
	if start < len(data) {
		t.pending = append(t.pending[:0], data[start:]...)
	} else {
		t.pending = t.pending[:0]
	}
}

// processLine maps one transcript row into events.
func (t *transcriptTailer) processLine(line []byte) {
	var row transcriptRow
	if err := json.Unmarshal(line, &row); err != nil {
		return
	}
	if t.seen[row.StepIndex] {
		return
	}
	t.seen[row.StepIndex] = true

	if row.Error != "" || row.Status == "ERROR" {
		t.emit(protocol.Event{Type: protocol.EventTurnError,
			IsError: true, Detail: firstOf(row.Error, row.Content)})
	}

	switch row.Type {
	case "USER_INPUT":
		t.emit(protocol.Event{Type: protocol.EventUserMessage,
			Text: row.Content})
	case "PLANNER_RESPONSE":
		if row.Thinking != "" {
			t.emit(protocol.Event{Type: protocol.EventThinkingDone,
				Thinking: row.Thinking})
		}
		for i, tc := range row.ToolCalls {
			id := fmt.Sprintf("step-%d-%d", row.StepIndex, i)
			t.pendingCalls = append(t.pendingCalls, pendingCall{
				ID: id, Name: tc.Name, Args: tc.Args})
			t.emit(protocol.Event{Type: protocol.EventToolStart,
				ToolCallID: id, ToolName: tc.Name, ToolArgs: tc.Args})
		}
		if row.Content != "" {
			t.emit(protocol.Event{Type: protocol.EventTextDone,
				Text: row.Content})
		}
	case "GENERIC":
		// Result rows pair FIFO with the pending tool calls.
		if len(t.pendingCalls) > 0 {
			call := t.pendingCalls[0]
			t.pendingCalls = t.pendingCalls[1:]
			t.emit(protocol.Event{Type: protocol.EventToolEnd,
				ToolCallID: call.ID, ToolName: call.Name,
				ToolResult: row.Content, IsError: row.Status == "ERROR"})
		}
	}
}
