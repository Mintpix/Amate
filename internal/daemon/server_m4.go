//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"amate/internal/protocol"
)

// sessionCwd resolves a session's working directory from the live map,
// falling back to persisted metadata so git/files keep working on a
// finished or stopped session.
func (s *Server) sessionCwd(id string) (string, bool) {
	if info, ok := s.mgr.GetSession(id); ok {
		return info.Cwd, true
	}
	if stored, err := s.mgr.Store().LoadSession(id); err == nil {
		return stored.Cwd, true
	}
	return "", false
}

// --- Git -----------------------------------------------------------------

func (s *Server) gitStatus(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	st, err := ReadGitStatus(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) gitLog(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			s.err(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = n
	}
	res, err := ReadGitLog(r.Context(), cwd, limit)
	if err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) gitWorktreeSettingsGet(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	root, err := repoRootForCwd(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	st, err := ReadWorktreeSettings(r.Context(), root)
	if err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) gitWorktreeSettingsPut(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	root, err := repoRootForCwd(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	var st protocol.WorktreeSettings
	if err := s.decode(r, &st); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := WriteWorktreeSettings(r.Context(), root, st); err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) gitBranches(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	res, err := ReadGitBranches(r.Context(), cwd)
	if err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) gitCheckout(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.GitCheckoutRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := GitCheckout(r.Context(), cwd, req.Branch, req.Create); err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "branch": req.Branch})
}

func (s *Server) gitCommitDetail(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	res, err := ReadGitCommitDetail(r.Context(), cwd, r.URL.Query().Get("hash"))
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) gitStage(w http.ResponseWriter, r *http.Request) {
	s.gitPathsOp(w, r, "stage")
}

func (s *Server) gitUnstage(w http.ResponseWriter, r *http.Request) {
	s.gitPathsOp(w, r, "unstage")
}

func (s *Server) gitPathsOp(w http.ResponseWriter, r *http.Request, op string) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.GitPathsRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	var err error
	if op == "stage" {
		err = GitStage(r.Context(), cwd, req.Paths, req.All)
	} else {
		err = GitUnstage(r.Context(), cwd, req.Paths, req.All)
	}
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "op": op})
}

func (s *Server) gitDiscard(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.GitPathsRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if req.All {
		s.err(w, http.StatusBadRequest, "discard requires explicit paths (all is not supported)")
		return
	}
	if err := GitDiscard(r.Context(), cwd, req.Paths); err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "discard"})
}

func (s *Server) gitCommit(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.GitCommitRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	res, err := GitCommit(r.Context(), cwd, req.Message)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

// --- Files ---------------------------------------------------------------

func (s *Server) filesTree(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	rel := r.URL.Query().Get("path")
	res, err := ListFiles(cwd, rel)
	if err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) filesRead(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		s.err(w, http.StatusBadRequest, "path required")
		return
	}
	res, err := ReadFile(cwd, rel, 0)
	if err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) filesWrite(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.FileWriteRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	res, err := WriteFile(cwd, req.Path, req)
	if err != nil {
		if errors.Is(err, ErrFileConflict) {
			s.err(w, http.StatusConflict, err.Error())
			return
		}
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) filesMkdir(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.FileMkdirRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := FileMkdir(cwd, req.Path); err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": posixRel(req.Path)})
}

func (s *Server) filesRename(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	var req protocol.FileRenameRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := FileRename(cwd, req.From, req.To); err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "from": posixRel(req.From), "to": posixRel(req.To)})
}

func (s *Server) filesDelete(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		s.err(w, http.StatusBadRequest, "path required")
		return
	}
	if err := FileDelete(cwd, rel); err != nil {
		s.writePathErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": posixRel(rel)})
}

// writePathErr maps a workspace path error to 404 (missing) or 400
// (escape / invalid / directory misuse).
func (s *Server) writePathErr(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		s.err(w, http.StatusNotFound, err.Error())
		return
	}
	s.err(w, http.StatusBadRequest, err.Error())
}

// --- Host directory browser (v0.2.3) --------------------------------------

// fsDirs lists subdirectories of a host directory for the workspace
// folder picker. Empty path falls back to the host home directory.
func (s *Server) fsDirs(w http.ResponseWriter, r *http.Request) {
	abs, err := resolveFSDirPath(r.URL.Query().Get("path"))
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := listHostSubdirs(abs)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		parent = ""
	}
	s.writeJSON(w, http.StatusOK, protocol.FSDirsResponse{
		Path:    abs,
		Parent:  parent,
		Entries: entries,
		Roots:   quickDirRoots(),
	})
}

// --- Terminals -----------------------------------------------------------

func (s *Server) listTerminals(w http.ResponseWriter, r *http.Request) {
	list := s.mgr.Terminals().List()
	if list == nil {
		list = []protocol.TerminalInfo{}
	}
	s.writeJSON(w, http.StatusOK, protocol.TerminalsResponse{Terminals: list})
}

func (s *Server) createTerminal(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateTerminalRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if req.Kind == protocol.TerminalKindPi && req.SessionID != "" {
		s.err(w, http.StatusConflict, "Pi sessions use their live session PTY")
		return
	}
	defaultCwd := ""
	if req.SessionID != "" {
		cwd, ok := s.sessionCwd(req.SessionID)
		if !ok {
			s.err(w, http.StatusNotFound, "session not found")
			return
		}
		defaultCwd = cwd
	}
	info, err := s.mgr.Terminals().Create(r.Context(), req, defaultCwd)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusCreated, info)
}

func (s *Server) deleteTerminal(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Terminals().Delete(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.err(w, http.StatusNotFound, "terminal not found")
			return
		}
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func terminalErrStatus(err error) int {
	if errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}

func (s *Server) terminalInput(w http.ResponseWriter, r *http.Request) {
	var req protocol.TerminalInputRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.Terminals().Input(r.PathValue("id"), req); err != nil {
		s.err(w, terminalErrStatus(err), err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) terminalResize(w http.ResponseWriter, r *http.Request) {
	var req protocol.TerminalResizeRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.Terminals().Resize(r.PathValue("id"), req.Cols, req.Rows); err != nil {
		s.err(w, terminalErrStatus(err), err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) terminalStream(w http.ResponseWriter, r *http.Request) {
	stream, ok := s.mgr.Terminals().Stream(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "terminal not found")
		return
	}
	s.servePTYStream(w, r, stream)
}

// --- Session PTY attach (agy) --------------------------------------------

func (s *Server) sessionPTYStream(w http.ResponseWriter, r *http.Request) {
	stream, err := s.mgr.SessionPTYStream(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.servePTYStream(w, r, stream)
}

func (s *Server) sessionPTYInput(w http.ResponseWriter, r *http.Request) {
	var req protocol.TerminalInputRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	data, err := decodeTerminalInput(req)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mgr.SessionPTYInput(r.PathValue("id"), data); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) sessionPTYResize(w http.ResponseWriter, r *http.Request) {
	var req protocol.TerminalResizeRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.SessionPTYResize(r.PathValue("id"), req.Cols, req.Rows); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// servePTYStream replays buffered chunks after ?after_seq= then streams
// live chunks as SSE (`event: chunk`, data = TerminalChunk JSON) with
// keepalive pings until the stream closes or the client goes away.
// Write/flush failures end the handler; a Close racing between
// ReadSince and the closed check triggers one final drain so the
// Closed chunk is never missed.
// ptyStreamPingInterval is the SSE keepalive period; a variable so tests
// can exercise the ping flush-error path without waiting 15s.
var ptyStreamPingInterval = 15 * time.Second

func (s *Server) servePTYStream(w http.ResponseWriter, r *http.Request, stream *ptyStream) {
	if _, ok := w.(http.Flusher); !ok {
		s.err(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	// ResponseController.Flush reports FlushError()/Flush() failures; plain
	// http.Flusher.Flush() discards them, so every flush error is checked.
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	last := s.afterSeq(r)
	write := func(chunks []protocol.TerminalChunk) (closed bool, err error) {
		for _, c := range chunks {
			if c.Seq <= last {
				continue
			}
			last = c.Seq
			data, merr := json.Marshal(c)
			if merr != nil {
				return false, merr
			}
			if werr := writeSSEEvent(w, c.Seq, "chunk", data); werr != nil {
				return false, werr
			}
			if c.Closed {
				closed = true
			}
		}
		if ferr := rc.Flush(); ferr != nil {
			return false, ferr
		}
		return closed, nil
	}

	ping := time.NewTicker(ptyStreamPingInterval)
	defer ping.Stop()
	for {
		// Capture Notify() BEFORE reading so chunks appended between
		// the read and the wait still wake the loop.
		n := stream.Notify()
		closed, err := write(stream.ReadSince(last))
		if err != nil || closed {
			return
		}
		// Close may have appended the final chunk after ReadSince but
		// before this check: drain once more before exiting.
		if stream.IsClosed() {
			_, _ = write(stream.ReadSince(last))
			return
		}
		select {
		case <-n:
			continue
		case <-stream.Done():
			_, _ = write(stream.ReadSince(last))
			return
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}
