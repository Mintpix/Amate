//go:build !android && !ios

package daemon

import (
	"net/http"
	"os"

	"amate/internal/protocol"
)

func (s *Server) fsMkdir(w http.ResponseWriter, r *http.Request) {
	var req protocol.FSMkdirRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	path, err := MkdirHost(req.Parent, req.Name)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusCreated, protocol.FSMkdirResponse{Path: path})
}

func (s *Server) openTargets(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, protocol.OpenTargetsResponse{Targets: DetectOpenTargets()})
}

func (s *Server) gitClone(w http.ResponseWriter, r *http.Request) {
	var req protocol.GitCloneRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	res, err := CloneRepository(r.Context(), req.URL, req.Parent, req.Name)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusCreated, res)
}

func (s *Server) openPath(w http.ResponseWriter, r *http.Request) {
	var req protocol.OpenPathRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := OpenHostPath(r.Context(), req); err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) previewWorktree(w http.ResponseWriter, r *http.Request) {
	preview, err := s.mgr.PreviewWorktreeRemoval(r.Context(), r.PathValue("id"))
	if err != nil {
		if os.IsNotExist(err) {
			s.err(w, http.StatusNotFound, "session not found")
			return
		}
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, preview)
}
