//go:build !android && !ios

package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// Store is a file-backed, thread-safe record of sessions, their event
// streams, and briefs under dataDir:
//
//	<dataDir>/sessions/<id>/meta.json     — SessionInfo
//	<dataDir>/sessions/<id>/events.jsonl  — one protocol.Event per line
//	<dataDir>/briefs/<id>.json            — Brief
//
// Per-session event Seq is recovered from events.jsonl itself on first
// use, never from meta.json, so it survives a crash between the event
// append and the metadata write.
type Store struct {
	dir string

	mu    sync.Mutex
	seq   map[string]int64
	locks map[string]*sync.Mutex // per-session append serializers
}

// NewStore opens (creating if needed) the store under dataDir.
func NewStore(dataDir string) (*Store, error) {
	for _, sub := range []string{"sessions", "briefs"} {
		if err := os.MkdirAll(filepath.Join(dataDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create store dir: %w", err)
		}
	}
	return &Store{dir: dataDir, seq: map[string]int64{}, locks: map[string]*sync.Mutex{}}, nil
}

// Dir returns the store root.
func (s *Store) Dir() string { return s.dir }

// validID rejects IDs that could escape the store layout.
func validID(id string) error {
	if id == "" || len(id) > 128 {
		return fmt.Errorf("invalid id %q", id)
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return fmt.Errorf("invalid id %q: bad character %q", id, r)
		}
	}
	if strings.HasPrefix(id, ".") {
		return fmt.Errorf("invalid id %q: leading dot", id)
	}
	return nil
}

func (s *Store) sessionDir(id string) (string, error) {
	if err := validID(id); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "sessions", id), nil
}

// writeFileAtomicMode writes data via a temp file + rename inside
// dir, with an explicit file mode (temp files start at 0600; callers
// needing group/world read — e.g. hook configs consumed by another
// user's agent — must say so).
func writeFileAtomicMode(dir, name string, data []byte, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-"+name+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName) // discard the half-written temp file
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, name))
}

// lastSeq scans events.jsonl for the greatest recorded Seq. A trailing
// partial line (interrupted write) is ignored.
func lastSeq(path string) (int64, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }() // best-effort release

	var max int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20) // tolerate multi-MB events
	for sc.Scan() {
		var head struct {
			Seq int64 `json:"seq"`
		}
		if json.Unmarshal(sc.Bytes(), &head) == nil && head.Seq > max {
			max = head.Seq
		}
	}
	return max, sc.Err()
}

// seqFor returns (and caches) the next sequence number's base for id.
func (s *Store) seqFor(id string) (int64, error) {
	if cur, ok := s.seq[id]; ok {
		return cur, nil
	}
	dir, err := s.sessionDir(id)
	if err != nil {
		return 0, err
	}
	max, err := lastSeq(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return 0, fmt.Errorf("recover seq for session %s: %w", id, err)
	}
	s.seq[id] = max
	return max, nil
}

// AppendEvent assigns ev.Seq (monotonic per session), defaults
// ev.Timestamp, and appends the event as one JSON line to
// events.jsonl. It returns the stored event.
func (s *Store) AppendEvent(ev protocol.Event) (protocol.Event, error) {
	dir, err := s.sessionDir(ev.SessionID)
	if err != nil {
		return ev, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ev, err
	}

	// Serialize seq assignment and the file append per session so
	// events.jsonl can never interleave out of order.
	s.mu.Lock()
	lk := s.locks[ev.SessionID]
	if lk == nil {
		lk = &sync.Mutex{}
		s.locks[ev.SessionID] = lk
	}
	s.mu.Unlock()
	lk.Lock()
	defer lk.Unlock()

	s.mu.Lock()
	cur, err := s.seqFor(ev.SessionID)
	if err != nil {
		s.mu.Unlock()
		return ev, err
	}
	ev.Seq = cur + 1
	// seq committed only after a successful append (see below)
	s.mu.Unlock()

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return ev, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return ev, err
	}
	_, werr := f.Write(append(data, '\n'))
	cerr := f.Close()
	if werr != nil {
		return ev, werr
	}
	if cerr != nil {
		return ev, cerr
	}
	// Commit the seq only once the line is durably on disk — a failed
	// write must not burn a sequence number (log must stay gap-free).
	s.mu.Lock()
	s.seq[ev.SessionID] = ev.Seq
	s.mu.Unlock()
	return ev, nil
}

// ReadEventsSince returns every persisted event of sessionID with
// Seq > afterSeq, in order.
func (s *Store) ReadEventsSince(sessionID string, afterSeq int64) ([]protocol.Event, error) {
	dir, err := s.sessionDir(sessionID)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // best-effort release

	var out []protocol.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev protocol.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			// Tolerate a torn tail line from an interrupted write.
			continue
		}
		if ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	return out, sc.Err()
}

// SaveSession writes meta.json for info.ID atomically.
func (s *Store) SaveSession(info protocol.SessionInfo) error {
	dir, err := s.sessionDir(info.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomicMode(dir, "meta.json", data, 0o600)
}

// CreateSession reserves a fresh session directory and writes its
// initial meta.json. It refuses to reuse an existing directory, so a
// generated ID collision can never overwrite an older conversation.
func (s *Store) CreateSession(info protocol.SessionInfo) error {
	dir, err := s.sessionDir(info.ID)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if err := s.SaveSession(info); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

// LoadSession reads one session's meta.json. It returns
// os.ErrNotExist-wrapped error when the session is unknown.
func (s *Store) LoadSession(id string) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	dir, err := s.sessionDir(id)
	if err != nil {
		return info, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return info, err
	}
	if info.ID != id {
		return protocol.SessionInfo{}, fmt.Errorf("session %q metadata id %q does not match its directory", id, info.ID)
	}
	return info, nil
}

// LoadSessions lists every stored session, ordered by ID.
func (s *Store) LoadSessions() ([]protocol.SessionInfo, error) {
	ents, err := os.ReadDir(filepath.Join(s.dir, "sessions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []protocol.SessionInfo
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		info, err := s.LoadSession(e.Name())
		if err != nil {
			continue // skip corrupted/foreign entries
		}
		out = append(out, info)
	}
	return out, nil
}

// LoadSessionsChecked lists readable stored sessions and reports
// whether any session directory had unreadable/malformed metadata.
// Callers that treat absence as deletion must fail closed when
// incomplete is true instead of assuming missing rows were deleted.
func (s *Store) LoadSessionsChecked() (sessions []protocol.SessionInfo, incomplete bool, err error) {
	ents, err := os.ReadDir(filepath.Join(s.dir, "sessions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		info, err := s.LoadSession(e.Name())
		if err != nil {
			incomplete = true
			continue
		}
		sessions = append(sessions, info)
	}
	return sessions, incomplete, nil
}

// LoadSessionsStrict is like LoadSessions but fails on malformed or
// unreadable session metadata so safety checks can fail closed.
func (s *Store) LoadSessionsStrict() ([]protocol.SessionInfo, error) {
	ents, err := os.ReadDir(filepath.Join(s.dir, "sessions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []protocol.SessionInfo
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		info, err := s.LoadSession(e.Name())
		if err != nil {
			return nil, fmt.Errorf("load session %s: %w", e.Name(), err)
		}
		out = append(out, info)
	}
	return out, nil
}

// SaveBrief writes briefs/<id>.json atomically, stamping UpdatedAt.
func (s *Store) SaveBrief(b protocol.Brief) error {
	if err := validID(b.ID); err != nil {
		return err
	}
	b.UpdatedAt = time.Now()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = b.UpdatedAt
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomicMode(filepath.Join(s.dir, "briefs"), b.ID+".json", data, 0o600)
}

// GetBrief reads one brief.
func (s *Store) GetBrief(id string) (protocol.Brief, error) {
	var b protocol.Brief
	if err := validID(id); err != nil {
		return b, err
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "briefs", id+".json"))
	if err != nil {
		return b, err
	}
	return b, json.Unmarshal(data, &b)
}

// ListBriefs returns every stored brief.
func (s *Store) ListBriefs() ([]protocol.Brief, error) {
	ents, err := os.ReadDir(filepath.Join(s.dir, "briefs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []protocol.Brief
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := s.GetBrief(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		out = append(out, b)
	}
	return out, nil
}
