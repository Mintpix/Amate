//go:build !android && !ios

package daemon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"sync"

	"amate/internal/protocol"
)

// ptyReplayBytes bounds a ptyStream's replay buffer: switching Chat ↔
// Terminal or reconnecting replays the recent screen without unbounded
// memory growth.
const ptyReplayBytes = 256 << 10

// Default terminal dimensions when a request leaves them zero.
const (
	defaultTermCols = 120
	defaultTermRows = 40
)

// validTermSize enforces sane PTY window bounds.
func validTermSize(cols, rows int) error {
	if cols < 20 || cols > 500 || rows < 5 || rows > 300 {
		return fmt.Errorf("invalid terminal size %dx%d", cols, rows)
	}
	return nil
}

// decodeTerminalInput turns TerminalInputRequest into raw bytes
// (base64 Data wins over UTF-8 Text).
func decodeTerminalInput(req protocol.TerminalInputRequest) ([]byte, error) {
	switch {
	case req.Data != "":
		b, err := base64.StdEncoding.DecodeString(req.Data)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 data: %w", err)
		}
		return b, nil
	case req.Text != "":
		return []byte(req.Text), nil
	default:
		return nil, errors.New("empty terminal input")
	}
}

// ptyStream buffers sequenced, base64-encoded PTY output for replay
// and fans out wakeup notifications to live SSE consumers. Both
// standalone shell terminals and an agy session's live PTY share it.
type ptyStream struct {
	mu       sync.Mutex
	chunks   []protocol.TerminalChunk
	bytes    int
	maxBytes int
	seq      int64
	closed   bool
	notifyCh chan struct{}
	done     chan struct{}
}

func newPTYStream(maxBytes int) *ptyStream {
	if maxBytes <= 0 {
		maxBytes = ptyReplayBytes
	}
	return &ptyStream{
		maxBytes: maxBytes,
		notifyCh: make(chan struct{}),
		done:     make(chan struct{}),
	}
}

func (s *ptyStream) signalLocked() {
	close(s.notifyCh)
	s.notifyCh = make(chan struct{})
}

// Append records one read of terminal output as the next sequenced
// chunk, evicting whole oldest chunks past the replay bound.
func (s *ptyStream) Append(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.seq++
	s.chunks = append(s.chunks, protocol.TerminalChunk{
		Seq:  s.seq,
		Data: base64.StdEncoding.EncodeToString(p),
	})
	s.bytes += len(s.chunks[len(s.chunks)-1].Data)
	for s.bytes > s.maxBytes && len(s.chunks) > 1 {
		s.bytes -= len(s.chunks[0].Data)
		s.chunks = s.chunks[1:]
	}
	s.signalLocked()
}

// Close marks the stream ended with one final Closed chunk (empty
// data) and wakes every consumer. Idempotent.
func (s *ptyStream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.seq++
	s.chunks = append(s.chunks, protocol.TerminalChunk{Seq: s.seq, Closed: true})
	s.signalLocked()
	close(s.done)
}

// ReadSince returns the buffered chunks with Seq > seq (oldest first).
func (s *ptyStream) ReadSince(seq int64) []protocol.TerminalChunk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.TerminalChunk
	for _, c := range s.chunks {
		if c.Seq > seq {
			out = append(out, c)
		}
	}
	return out
}

// Notify returns a channel closed on the next Append/Close. Capture
// it BEFORE ReadSince so nothing between drain and wait is missed.
func (s *ptyStream) Notify() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notifyCh
}

// Done closes when the stream has ended.
func (s *ptyStream) Done() <-chan struct{} { return s.done }

// IsClosed reports whether the stream has ended.
func (s *ptyStream) IsClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// LastSeq returns the highest chunk sequence assigned so far.
func (s *ptyStream) LastSeq() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}
