//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"amate/internal/protocol"
)

func (s *Server) transferInit(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.FileTransferInitRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	info, err := s.transfers.create(r.PathValue("id"), cwd, req)
	if err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) transferList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	s.writeJSON(w, http.StatusOK, protocol.FileTransferListResponse{
		Transfers: s.transfers.list(r.PathValue("id")),
	})
}

func (s *Server) transferGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	info, err := s.transfers.info(r.PathValue("id"), r.PathValue("tid"))
	if err != nil {
		s.writeTransferErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) transferChunk(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		s.err(w, http.StatusBadRequest, "invalid offset")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxTransferChunk+1))
	if err != nil {
		s.err(w, http.StatusBadRequest, "incomplete chunk")
		return
	}
	if len(data) > maxTransferChunk {
		s.err(w, http.StatusRequestEntityTooLarge, "chunk too large")
		return
	}
	info, err := s.transfers.uploadChunk(r.PathValue("id"), r.PathValue("tid"), offset, data)
	if err != nil {
		s.writeTransferErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) transferCommit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.FileTransferCommitRequest
	if r.Body != nil {
		err := json.NewDecoder(r.Body).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
			return
		}
	}
	info, err := s.transfers.commit(r.PathValue("id"), r.PathValue("tid"), req.Replace)
	if err != nil {
		s.writeTransferErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) transferCancel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	info, err := s.transfers.cancel(r.PathValue("id"), r.PathValue("tid"))
	if err != nil {
		s.writeTransferErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) transferContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCwd(r.PathValue("id")); !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	offset := int64(0)
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			s.err(w, http.StatusBadRequest, "invalid offset")
			return
		}
		offset = n
	} else if rng := r.Header.Get("Range"); rng != "" {
		if rest, ok := cutRangePrefix(rng); ok {
			if n, err := strconv.ParseInt(rest, 10, 64); err == nil && n >= 0 {
				offset = n
			} else {
				s.err(w, http.StatusBadRequest, "invalid range")
				return
			}
		} else {
			s.err(w, http.StatusBadRequest, "invalid range")
			return
		}
	}
	t, f, info, err := s.transfers.openDownload(r.PathValue("id"), r.PathValue("tid"), offset)
	if err != nil {
		s.writeTransferErr(w, err)
		return
	}
	defer func() { _ = f.Close() }() // best-effort release
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", `"`+info.Version+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size-offset, 10))
	status := http.StatusOK
	if offset > 0 {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(offset, 10)+"-"+strconv.FormatInt(info.Size-1, 10)+"/"+strconv.FormatInt(info.Size, 10))
	}
	w.WriteHeader(status)
	buf := make([]byte, 32<<10)
	for {
		if r.Context().Err() != nil {
			return
		}
		t.mu.Lock()
		state := t.info.State
		t.mu.Unlock()
		if state == protocol.TransferCancelled {
			return
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			// The response is a binary octet stream, not HTML. Writing bytes directly preserves the file payload.
			// nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
		}
		if rerr != nil {
			return
		}
	}
}

func cutRangePrefix(rng string) (string, bool) {
	const prefix = "bytes="
	if len(rng) <= len(prefix) || rng[:len(prefix)] != prefix {
		return "", false
	}
	rest := rng[len(prefix):]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '-' {
			if i == len(rest)-1 {
				return rest[:i], true
			}
			return "", false
		}
	}
	return "", true
}

func (s *Server) writeTransferErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.err(w, http.StatusNotFound, "transfer not found")
	case errors.Is(err, ErrFileConflict):
		s.err(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrTransferOffset), errors.Is(err, ErrTransferState):
		s.err(w, http.StatusConflict, err.Error())
	default:
		s.writePathErr(w, err)
	}
}
