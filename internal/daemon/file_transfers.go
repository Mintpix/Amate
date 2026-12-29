//go:build !android && !ios

package daemon

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

const (
	maxTransferBytes = 512 << 20
	maxTransferChunk = 8 << 20
	maxTransferTasks = 64
)

var (
	// ErrTransferOffset reports a chunk whose offset is ahead of the
	// authoritative committed upload offset, or an overlapping retry
	// whose bytes disagree with the staged file.
	ErrTransferOffset = errors.New("transfer offset mismatch")
	// ErrTransferState reports an operation that is invalid for the
	// task's current lifecycle state.
	ErrTransferState = errors.New("invalid transfer state")
)

type fileTransfer struct {
	mu      sync.Mutex
	info    protocol.FileTransferInfo
	cwd     string
	part    string
	sha     string
	replace bool
}

type transferManager struct {
	dir string

	mu        sync.Mutex
	transfers map[string]*fileTransfer
	closed    bool
}

func newTransferManager(dir string) *transferManager {
	return &transferManager{dir: dir, transfers: map[string]*fileTransfer{}}
}

func newTransferID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("tr%d", time.Now().UnixNano())
	}
	return "tr" + hex.EncodeToString(buf[:])
}

func (tm *transferManager) pruneLocked() {
	if len(tm.transfers) < maxTransferTasks {
		return
	}
	type candidate struct {
		id string
		at time.Time
	}
	var done []candidate
	for id, t := range tm.transfers {
		t.mu.Lock()
		terminal := t.info.State != protocol.TransferActive && t.info.State != protocol.TransferConflict
		at := t.info.UpdatedAt
		t.mu.Unlock()
		if terminal {
			done = append(done, candidate{id: id, at: at})
		}
	}
	sort.Slice(done, func(i, j int) bool { return done[i].at.Before(done[j].at) })
	for _, c := range done {
		if len(tm.transfers) < maxTransferTasks {
			break
		}
		delete(tm.transfers, c.id)
	}
}

func (tm *transferManager) create(sessionID, cwd string, req protocol.FileTransferInitRequest) (protocol.FileTransferInfo, error) {
	if req.Direction != protocol.TransferUpload && req.Direction != protocol.TransferDownload {
		return protocol.FileTransferInfo{}, errors.New("invalid transfer direction")
	}
	if strings.TrimSpace(req.Path) == "" {
		return protocol.FileTransferInfo{}, errors.New("path required")
	}
	relPath, realRel, err := requireWorkspaceRel(cwd, req.Path)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	now := time.Now().UTC()
	info := protocol.FileTransferInfo{
		ID:          newTransferID(),
		SessionID:   sessionID,
		Direction:   req.Direction,
		Path:        relPath,
		State:       protocol.TransferActive,
		BaseVersion: req.BaseVersion,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	part := ""
	switch req.Direction {
	case protocol.TransferUpload:
		if req.Size < 0 || req.Size > maxTransferBytes {
			return protocol.FileTransferInfo{}, fmt.Errorf("transfer size must be between 0 and %d bytes", maxTransferBytes)
		}
		if err := os.MkdirAll(tm.dir, 0o700); err != nil {
			return protocol.FileTransferInfo{}, err
		}
		part = filepath.Join(tm.dir, info.ID+".part")
		f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(part) // discard unusable staging file
			return protocol.FileTransferInfo{}, err
		}
		info.Size = req.Size
		info.Offset = 0
		info.SHA256 = strings.ToLower(strings.TrimSpace(req.SHA256))
	case protocol.TransferDownload:
		_, resolvedRoot, err := resolveRoot(cwd)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
		osRoot, err := os.OpenRoot(resolvedRoot)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
		defer func() { _ = osRoot.Close() }() // best-effort release
		f, st, err := openRegularInRoot(osRoot, realRel)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
		defer func() { _ = f.Close() }() // best-effort release
		if st.Size() > maxTransferBytes {
			return protocol.FileTransferInfo{}, fmt.Errorf("file exceeds %d bytes", maxTransferBytes)
		}
		version, err := hashReader(f)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
		info.Size = st.Size()
		info.Offset = 0
		info.Version = version
		info.SHA256 = version
	}
	t := &fileTransfer{info: info, cwd: cwd, part: part, sha: info.SHA256, replace: req.Replace}
	tm.mu.Lock()
	if tm.closed {
		tm.mu.Unlock()
		if part != "" {
			_ = os.Remove(part) // best-effort cleanup after shutdown
		}
		return protocol.FileTransferInfo{}, errors.New("server is closing")
	}
	tm.pruneLocked()
	if len(tm.transfers) >= maxTransferTasks {
		tm.mu.Unlock()
		if part != "" {
			_ = os.Remove(part) // best-effort cleanup after capacity rejection
		}
		return protocol.FileTransferInfo{}, errors.New("too many active transfers")
	}
	tm.transfers[info.ID] = t
	tm.mu.Unlock()
	return info, nil
}

func (tm *transferManager) get(sessionID, id string) (*fileTransfer, error) {
	tm.mu.Lock()
	t := tm.transfers[id]
	tm.mu.Unlock()
	if t == nil || t.info.SessionID != sessionID {
		return nil, os.ErrNotExist
	}
	return t, nil
}

func (tm *transferManager) list(sessionID string) []protocol.FileTransferInfo {
	tm.mu.Lock()
	list := make([]*fileTransfer, 0, len(tm.transfers))
	for _, t := range tm.transfers {
		if t.info.SessionID == sessionID {
			list = append(list, t)
		}
	}
	tm.mu.Unlock()
	out := make([]protocol.FileTransferInfo, 0, len(list))
	for _, t := range list {
		out = append(out, transferSnapshot(t))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func transferSnapshot(t *fileTransfer) protocol.FileTransferInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info
}

func (tm *transferManager) info(sessionID, id string) (protocol.FileTransferInfo, error) {
	t, err := tm.get(sessionID, id)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info, nil
}

func (tm *transferManager) uploadChunk(sessionID, id string, offset int64, data []byte) (protocol.FileTransferInfo, error) {
	t, err := tm.get(sessionID, id)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	if t.info.Direction != protocol.TransferUpload {
		return protocol.FileTransferInfo{}, errors.New("transfer is not an upload")
	}
	if len(data) > maxTransferChunk {
		return protocol.FileTransferInfo{}, fmt.Errorf("chunk exceeds %d bytes", maxTransferChunk)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.State == protocol.TransferCompleted {
		if offset <= t.info.Offset {
			return t.info, nil
		}
		return protocol.FileTransferInfo{}, ErrTransferState
	}
	if t.info.State != protocol.TransferActive {
		return protocol.FileTransferInfo{}, ErrTransferState
	}
	if offset < 0 {
		return protocol.FileTransferInfo{}, ErrTransferOffset
	}
	cur := t.info.Offset
	if offset > cur {
		return protocol.FileTransferInfo{}, fmt.Errorf("%w: expected offset %d", ErrTransferOffset, cur)
	}
	var appendData []byte
	appendOffset := cur
	if offset < cur {
		overlap := min(int64(len(data)), cur-offset)
		existing := make([]byte, overlap)
		f, oerr := os.Open(t.part)
		if oerr != nil {
			return protocol.FileTransferInfo{}, oerr
		}
		_, rerr := f.ReadAt(existing, offset)
		cerr := f.Close()
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return protocol.FileTransferInfo{}, rerr
		}
		if cerr != nil {
			return protocol.FileTransferInfo{}, cerr
		}
		if !bytes.Equal(existing, data[:overlap]) {
			return protocol.FileTransferInfo{}, fmt.Errorf("%w: retried bytes differ", ErrTransferOffset)
		}
		if int64(len(data)) <= overlap {
			return t.info, nil
		}
		appendData = data[overlap:]
	} else {
		appendData = data
	}
	if appendOffset+int64(len(appendData)) > t.info.Size {
		return protocol.FileTransferInfo{}, errors.New("chunk exceeds declared transfer size")
	}
	if len(appendData) == 0 {
		return t.info, nil
	}
	f, err := os.OpenFile(t.part, os.O_WRONLY, 0)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	st, serr := f.Stat()
	if serr != nil {
		_ = f.Close()
		return protocol.FileTransferInfo{}, serr
	}
	if st.Size() != appendOffset {
		_ = f.Close()
		return protocol.FileTransferInfo{}, fmt.Errorf("%w: staging size %d", ErrTransferOffset, st.Size())
	}
	if _, err := f.Seek(appendOffset, io.SeekStart); err != nil {
		_ = f.Close()
		return protocol.FileTransferInfo{}, err
	}
	if _, err := f.Write(appendData); err != nil {
		_ = f.Truncate(appendOffset)
		_ = f.Close()
		return protocol.FileTransferInfo{}, err
	}
	if err := f.Close(); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	t.info.Offset = appendOffset + int64(len(appendData))
	t.info.UpdatedAt = time.Now().UTC()
	return t.info, nil
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashStagedFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // best-effort release
	return hashReader(io.LimitReader(f, limit+1))
}

func workspaceFileVersion(osRoot *os.Root, realRel string) (string, error) {
	f, _, err := openRegularInRoot(osRoot, realRel)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // best-effort release
	return hashReader(f)
}

func (tm *transferManager) commit(sessionID, id string, replace bool) (protocol.FileTransferInfo, error) {
	t, err := tm.get(sessionID, id)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	if t.info.Direction != protocol.TransferUpload {
		return protocol.FileTransferInfo{}, errors.New("transfer is not an upload")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.State == protocol.TransferCompleted {
		return t.info, nil
	}
	if t.info.State == protocol.TransferCancelled || t.info.State == protocol.TransferFailed {
		return protocol.FileTransferInfo{}, ErrTransferState
	}
	if t.info.Offset != t.info.Size {
		return protocol.FileTransferInfo{}, errors.New("upload is incomplete")
	}
	relPath, realRel, err := requireWorkspaceRel(t.cwd, t.info.Path)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	_, resolvedRoot, err := resolveRoot(t.cwd)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	defer func() { _ = osRoot.Close() }() // best-effort release
	curVersion := ""
	st, statErr := osRoot.Lstat(realRel)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return protocol.FileTransferInfo{}, statErr
	}
	if exists {
		if !st.Mode().IsRegular() {
			return protocol.FileTransferInfo{}, fmt.Errorf("%q is not a regular file", relPath)
		}
		curVersion, err = workspaceFileVersion(osRoot, realRel)
		if err != nil {
			return protocol.FileTransferInfo{}, err
		}
	}
	if !replace && !t.replace {
		conflict := false
		if exists {
			if t.info.BaseVersion == "" || t.info.BaseVersion != curVersion {
				conflict = true
			}
		} else if t.info.BaseVersion != "" {
			conflict = true
		}
		if conflict {
			t.info.State = protocol.TransferConflict
			t.info.Error = "file changed on disk: confirm replace"
			t.info.UpdatedAt = time.Now().UTC()
			return t.info, fmt.Errorf("%w: confirm replace", ErrFileConflict)
		}
	}
	version, err := hashStagedFile(t.part, t.info.Size)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	if t.sha != "" && t.sha != version {
		t.info.State = protocol.TransferFailed
		t.info.Error = "uploaded checksum does not match"
		t.info.UpdatedAt = time.Now().UTC()
		return t.info, errors.New("uploaded checksum does not match")
	}
	dir := filepath.Dir(realRel)
	if dir != "." && dir != "" {
		if derr := osRoot.MkdirAll(dir, 0o755); derr != nil {
			return protocol.FileTransferInfo{}, derr
		}
	}
	tmp := filepath.Join(dir, ".amate-transfer-"+filepath.Base(realRel)+"-"+randomSuffix())
	dst, err := osRoot.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	src, err := os.Open(t.part)
	if err != nil {
		_ = dst.Close()
		_ = osRoot.Remove(tmp)
		return protocol.FileTransferInfo{}, err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = src.Close()
		_ = dst.Close()
		_ = osRoot.Remove(tmp)
		return protocol.FileTransferInfo{}, err
	}
	srcErr := src.Close()
	dstErr := dst.Close()
	if srcErr != nil || dstErr != nil {
		_ = osRoot.Remove(tmp)
		if srcErr != nil {
			return protocol.FileTransferInfo{}, srcErr
		}
		return protocol.FileTransferInfo{}, dstErr
	}
	if err := osRoot.Rename(tmp, realRel); err != nil {
		_ = osRoot.Remove(tmp)
		return protocol.FileTransferInfo{}, err
	}
	_ = os.Remove(t.part) // staging is no longer needed after the rename
	t.info.State = protocol.TransferCompleted
	t.info.Error = ""
	t.info.Offset = t.info.Size
	t.info.Version = version
	t.info.SHA256 = version
	t.info.UpdatedAt = time.Now().UTC()
	return t.info, nil
}

func (tm *transferManager) cancel(sessionID, id string) (protocol.FileTransferInfo, error) {
	t, err := tm.get(sessionID, id)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.State == protocol.TransferCompleted {
		return t.info, nil
	}
	t.info.State = protocol.TransferCancelled
	t.info.Error = ""
	t.info.UpdatedAt = time.Now().UTC()
	if t.part != "" {
		_ = os.Remove(t.part) // cancellation deletes staging immediately
	}
	return t.info, nil
}

// openDownload validates the task and source version, returning the
// open source file, its metadata, and the requested offset.
func (tm *transferManager) openDownload(sessionID, id string, offset int64) (*fileTransfer, *os.File, protocol.FileTransferInfo, error) {
	t, err := tm.get(sessionID, id)
	if err != nil {
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	if t.info.Direction != protocol.TransferDownload {
		return nil, nil, protocol.FileTransferInfo{}, errors.New("transfer is not a download")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.State != protocol.TransferActive {
		return nil, nil, protocol.FileTransferInfo{}, ErrTransferState
	}
	if offset < 0 || offset > t.info.Size {
		return nil, nil, protocol.FileTransferInfo{}, errors.New("invalid download offset")
	}
	_, realRel, err := requireWorkspaceRel(t.cwd, t.info.Path)
	if err != nil {
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	_, resolvedRoot, err := resolveRoot(t.cwd)
	if err != nil {
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	defer func() { _ = osRoot.Close() }() // best-effort release
	f, st, err := openRegularInRoot(osRoot, realRel)
	if err != nil {
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	if st.Size() != t.info.Size {
		_ = f.Close()
		t.info.State = protocol.TransferConflict
		t.info.Error = "file changed on disk: restart download"
		t.info.UpdatedAt = time.Now().UTC()
		return nil, nil, t.info, ErrFileConflict
	}
	version, err := hashReader(f)
	if err != nil {
		_ = f.Close()
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	if version != t.info.Version {
		_ = f.Close()
		t.info.State = protocol.TransferConflict
		t.info.Error = "file changed on disk: restart download"
		t.info.UpdatedAt = time.Now().UTC()
		return nil, nil, t.info, ErrFileConflict
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, nil, protocol.FileTransferInfo{}, err
	}
	return t, f, t.info, nil
}

func (tm *transferManager) close() {
	tm.mu.Lock()
	tm.closed = true
	all := make([]*fileTransfer, 0, len(tm.transfers))
	for _, t := range tm.transfers {
		all = append(all, t)
	}
	tm.transfers = map[string]*fileTransfer{}
	tm.mu.Unlock()
	for _, t := range all {
		removeTransferStaging(t)
	}
}

func removeTransferStaging(t *fileTransfer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.part != "" {
		_ = os.Remove(t.part) // best-effort staging cleanup on shutdown
	}
}
