//go:build !android && !ios

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
	"amate/internal/skillinstall"
)

// Server is the amated HTTP/SSE API surface.
type Server struct {
	mgr          *Manager
	token        string
	mux          *http.ServeMux
	start        time.Time
	transfers    *transferManager
	tunnels      *tunnelManager
	runs         *runConfigManager
	runTrustMu   sync.Mutex
	runTrustPath string
}

// NewServer builds the handler. An empty token disables auth.
func NewServer(mgr *Manager, token string) *Server {
	transfers := newTransferManager("")
	if mgr != nil && mgr.transfers != nil {
		transfers = mgr.transfers
	}
	runs, trustPath := newServerRunConfig(mgr)
	s := &Server{
		mgr: mgr, token: token, mux: http.NewServeMux(), start: time.Now(),
		transfers: transfers, tunnels: newTunnelManager(), runs: runs, runTrustPath: trustPath,
	}
	s.routes()
	return s
}

// Close releases active transfer staging files and hijacked tunnels.
func (s *Server) Close() {
	if s.transfers != nil {
		s.transfers.close()
	}
	if s.tunnels != nil {
		s.tunnels.closeAll()
	}
	s.runs.close()
}

// Handler returns the root handler with auth applied.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// M0 contract: /healthz rejects non-GET with 405 before auth.
		if r.URL.Path == "/healthz" && r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			s.err(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.authorized(r) {
			s.err(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

// isStreamTokenPath matches the SSE routes allowed to authenticate via
// ?token= (GET only): /api/v1/sessions/{id}/stream,
// /api/v1/sessions/{id}/pty/stream and /api/v1/terminals/{id}/stream —
// each with strict non-empty single-segment IDs.
func isStreamTokenPath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	segs := strings.Split(p[1:], "/")
	validID := func(s string) bool { return s != "" && s != "." && s != ".." }
	switch {
	case len(segs) == 5 && segs[0] == "api" && segs[1] == "v1" &&
		segs[2] == "sessions" && validID(segs[3]) && segs[4] == "stream":
		return true
	case len(segs) == 6 && segs[0] == "api" && segs[1] == "v1" &&
		segs[2] == "sessions" && validID(segs[3]) && segs[4] == "pty" && segs[5] == "stream":
		return true
	case len(segs) == 5 && segs[0] == "api" && segs[1] == "v1" &&
		segs[2] == "terminals" && validID(segs[3]) && segs[4] == "stream":
		return true
	}
	return false
}

func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	if r.Header.Get("Authorization") == "Bearer "+s.token {
		return true
	}
	// M0 contract: /healthz requires the bearer too when a token is
	// configured. The ?token= fallback exists ONLY for the SSE stream
	// routes — clients that cannot set headers — nowhere else.
	return r.Method == http.MethodGet &&
		isStreamTokenPath(r.URL.Path) &&
		r.URL.Query().Get("token") == s.token
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /api/v1/events", s.globalEvents)
	s.mux.HandleFunc("GET /api/v1/sessions", s.listSessions)
	s.mux.HandleFunc("GET /api/v1/host/info", s.hostInfo)
	s.mux.HandleFunc("GET /api/v1/skill/status", s.skillStatus)
	s.mux.HandleFunc("POST /api/v1/skill/install", s.installSkill)
	s.mux.HandleFunc("GET /api/v1/fs/dirs", s.fsDirs)
	s.mux.HandleFunc("POST /api/v1/fs/mkdir", s.fsMkdir)
	s.mux.HandleFunc("GET /api/v1/fs/open-targets", s.openTargets)
	s.mux.HandleFunc("POST /api/v1/git/clone", s.gitClone)
	s.mux.HandleFunc("POST /api/v1/open", s.openPath)
	s.mux.HandleFunc("POST /api/v1/sessions", s.createSession)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}", s.getSession)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.deleteSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/resume", s.resumeSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/archive", s.archiveSession)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/worktree", s.previewWorktree)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}/worktree", s.removeWorktree)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/events", s.sessionEvents)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/stream", s.sessionStream)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/prompt", s.sendPrompt)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/queue", s.enqueuePrompt)
	s.mux.HandleFunc("PUT /api/v1/sessions/{id}/queue/{itemID}", s.editQueuedMessage)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}/queue/{itemID}", s.removeQueuedMessage)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/queue/pause", s.pauseQueue)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/fork", s.forkSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/images", s.uploadImage)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/images/{imageID}", s.getImage)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/abort", s.abortSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/keys", s.sendKeys)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/snapshot", s.snapshot)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/diff", s.diff)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/git/status", s.gitStatus)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/git/log", s.gitLog)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/git/branches", s.gitBranches)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/git/checkout", s.gitCheckout)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/git/commit", s.gitCommitDetail)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/git/worktree-settings", s.gitWorktreeSettingsGet)
	s.mux.HandleFunc("PUT /api/v1/sessions/{id}/git/worktree-settings", s.gitWorktreeSettingsPut)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/git/stage", s.gitStage)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/git/unstage", s.gitUnstage)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/git/discard", s.gitDiscard)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/git/commit", s.gitCommit)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/run-configs", s.runConfigs)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/run-configs/run", s.runConfigRun)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/files/tree", s.filesTree)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/files/read", s.filesRead)
	s.mux.HandleFunc("PUT /api/v1/sessions/{id}/files/write", s.filesWrite)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/files/mkdir", s.filesMkdir)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/files/rename", s.filesRename)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}/files/delete", s.filesDelete)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/files/transfers", s.transferInit)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/files/transfers", s.transferList)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/files/transfers/{tid}", s.transferGet)
	s.mux.HandleFunc("PUT /api/v1/sessions/{id}/files/transfers/{tid}/chunk", s.transferChunk)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/files/transfers/{tid}/commit", s.transferCommit)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}/files/transfers/{tid}", s.transferCancel)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/files/transfers/{tid}/content", s.transferContent)
	s.mux.HandleFunc("GET /api/v1/port-forwards/probe", s.portForwardProbe)
	s.mux.HandleFunc("GET /api/v1/port-forwards/tunnel", s.portForwardTunnel)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/pty/stream", s.sessionPTYStream)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/pty/input", s.sessionPTYInput)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/pty/resize", s.sessionPTYResize)
	s.mux.HandleFunc("GET /api/v1/terminals", s.listTerminals)
	s.mux.HandleFunc("POST /api/v1/terminals", s.createTerminal)
	s.mux.HandleFunc("DELETE /api/v1/terminals/{id}", s.deleteTerminal)
	s.mux.HandleFunc("GET /api/v1/terminals/{id}/stream", s.terminalStream)
	s.mux.HandleFunc("POST /api/v1/terminals/{id}/input", s.terminalInput)
	s.mux.HandleFunc("POST /api/v1/terminals/{id}/resize", s.terminalResize)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/wait", s.waitSession)
	s.mux.HandleFunc("POST /api/v1/approvals/{requestID}", s.resolveApproval)
	s.mux.HandleFunc("GET /api/v1/needs-you", s.needsYou)
	s.mux.HandleFunc("POST /api/v1/hooks/agy", s.hookAgy)
	s.mux.HandleFunc("GET /api/v1/briefs", s.listBriefs)
	s.mux.HandleFunc("POST /api/v1/briefs", s.saveBrief)
	s.mux.HandleFunc("GET /api/v1/briefs/{id}", s.getBrief)
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("amated: encode response: %v", err)
	}
}

func (s *Server) err(w http.ResponseWriter, code int, msg string) {
	s.writeJSON(w, code, protocol.ErrorResponse{Error: msg})
}

func (s *Server) decode(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	defer func() { _ = r.Body.Close() }() // response body close is best-effort
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"service":   "amated",
		"uptime_ms": time.Since(s.start).Milliseconds(),
	})
}

func (s *Server) hostInfo(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, s.mgr.HostInfo())
}

func (s *Server) skillStatus(w http.ResponseWriter, r *http.Request) {
	st, err := skillinstall.Status("")
	if err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) installSkill(w http.ResponseWriter, r *http.Request) {
	st, err := skillinstall.Install("")
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) archiveSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Archived bool `json:"archived"`
	}
	if r.ContentLength != 0 {
		if err := s.decode(r, &req); err != nil {
			s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
			return
		}
	} else {
		req.Archived = true
	}
	info, err := s.mgr.ArchiveSession(r.Context(), r.PathValue("id"), req.Archived)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			s.err(w, http.StatusNotFound, "session not found")
		case errors.Is(err, ErrSessionLive):
			s.err(w, http.StatusConflict, err.Error())
		default:
			s.err(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	sessions := s.mgr.ListSessions()
	incomplete := false
	if r.URL.Query().Get("include_stopped") == "1" {
		stored, bad, err := s.mgr.Store().LoadSessionsChecked()
		if err != nil {
			s.err(w, http.StatusInternalServerError, err.Error())
			return
		}
		incomplete = bad
		sessions = mergeHistorySessions(sessions, stored)
	}
	if r.URL.Query().Get("include_archived") != "1" {
		kept := sessions[:0]
		for _, info := range sessions {
			if info.Archived {
				continue
			}
			kept = append(kept, info)
		}
		sessions = kept
	}
	q := r.URL.Query()
	if query := strings.ToLower(strings.TrimSpace(q.Get("q"))); query != "" {
		filtered := sessions[:0]
		for _, info := range sessions {
			haystack := strings.ToLower(info.Name + " " + string(info.Agent) + " " +
				info.Cwd + " " + info.ID + " " + string(info.Status) + " " + info.Branch)
			if strings.Contains(haystack, query) {
				filtered = append(filtered, info)
			}
		}
		sessions = filtered
	}
	if cwd := strings.TrimSpace(q.Get("cwd")); cwd != "" {
		filtered := sessions[:0]
		for _, info := range sessions {
			if strings.TrimSpace(info.Cwd) == cwd {
				filtered = append(filtered, info)
			}
		}
		sessions = filtered
	}
	total := len(sessions)
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	if offset > total {
		offset = total
	}
	end := offset + limit
	end = min(end, total)
	sessions = sessions[offset:end]
	if sessions == nil {
		sessions = []protocol.SessionInfo{}
	}
	s.writeJSON(w, http.StatusOK, protocol.SessionsResponse{
		Sessions: sessions, Total: total, HasMore: end < total, Incomplete: incomplete,
	})
}

// normalizeStoredSession reports a persisted non-live session as stopped
// even if its last snapshot was written while still running.
func normalizeStoredSession(info protocol.SessionInfo) protocol.SessionInfo {
	info.Status = protocol.StatusStopped
	info.NeedsYouReason = ""
	return info
}

// mergeHistorySessions adds stored sessions that are not live right now,
// keeping live state authoritative and ordering newest activity first.
func mergeHistorySessions(live, stored []protocol.SessionInfo) []protocol.SessionInfo {
	out := make([]protocol.SessionInfo, 0, len(live)+len(stored))
	seen := make(map[string]bool, len(live))
	for _, info := range live {
		out = append(out, info)
		seen[info.ID] = true
	}
	for _, info := range stored {
		if info.ID == "" || seen[info.ID] {
			continue
		}
		seen[info.ID] = true
		out = append(out, normalizeStoredSession(info))
	}
	sort.SliceStable(out, func(i, j int) bool {
		ti := out[i].UpdatedAt
		if ti.IsZero() {
			ti = out[i].CreatedAt
		}
		tj := out[j].UpdatedAt
		if tj.IsZero() {
			tj = out[j].CreatedAt
		}
		if ti.Equal(tj) {
			return out[i].ID > out[j].ID
		}
		return ti.After(tj)
	})
	return out
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateSessionRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	info, err := s.mgr.CreateSession(r.Context(), req)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusCreated, info)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	info, ok := s.mgr.GetSession(r.PathValue("id"))
	if !ok {
		// Fall back to persisted metadata for finished/stopped sessions.
		if stored, err := s.mgr.Store().LoadSession(r.PathValue("id")); err == nil {
			s.writeJSON(w, http.StatusOK, normalizeStoredSession(stored))
			return
		}
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) resumeSession(w http.ResponseWriter, r *http.Request) {
	info, err := s.mgr.ResumeSession(r.Context(), r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			s.err(w, http.StatusNotFound, "session not found")
		case errors.Is(err, ErrResumeUnsupported):
			s.err(w, http.StatusConflict, err.Error())
		default:
			s.err(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.DeleteSession(r.Context(), r.PathValue("id")); err != nil {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeWorktree(w http.ResponseWriter, r *http.Request) {
	opts := WorktreeRemoveOptions{
		Force:        r.URL.Query().Get("force") == "1",
		DeleteBranch: r.URL.Query().Get("delete_branch") == "1",
		SkipTeardown: r.URL.Query().Get("skip_teardown") == "1",
	}
	info, err := s.mgr.RemoveWorktreeOptions(r.Context(), r.PathValue("id"), opts)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.err(w, http.StatusNotFound, "session not found")
			return
		}
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) afterSeq(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	return n
}

// globalEvents streams coalescing `sessions.changed` notifications so
// clients can refresh the conversation list without fixed full polls.
func (s *Server) globalEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.err(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	changes, cancel := s.mgr.SubscribeSessionsChanged()
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case _, ok := <-changes:
			if !ok {
				return
			}
			if _, err := io.WriteString(w, "event: sessions.changed\ndata: {}\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) sessionEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	evs, err := s.mgr.Store().ReadEventsSince(id, s.afterSeq(r))
	if err != nil {
		s.err(w, http.StatusNotFound, err.Error())
		return
	}
	if evs == nil {
		evs = []protocol.Event{}
	}
	last := s.afterSeq(r)
	if len(evs) > 0 {
		last = evs[len(evs)-1].Seq
	}
	s.writeJSON(w, http.StatusOK, protocol.EventsResponse{
		SessionID: id, Events: evs, LastSeq: last})
}

// sessionStream replays persisted events with seq > after_seq, then
// streams live events as SSE, with keepalive comments.
func (s *Server) sessionStream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.err(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	// Subscribe BEFORE reading history so nothing slips between replay
	// and live delivery. The subscription only signals; every event is
	// read back from the persisted log, so a slow consumer can never
	// lose or duplicate events.
	sub := s.mgr.Subscribe(id)
	if sub == nil {
		// Unknown or finished session: one-shot replay honoring
		// after_seq — a session that exists but has no new events
		// gets a (possibly empty) 200, never a 404 for real history.
		if _, err := s.mgr.Store().LoadSession(id); err != nil {
			s.err(w, http.StatusNotFound, "session not found")
			return
		}
		evs, err := s.mgr.Store().ReadEventsSince(id, s.afterSeq(r))
		if err != nil {
			s.err(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, ev := range evs {
			data, _ := json.Marshal(ev)
			if err := writeSSEEvent(w, ev.Seq, string(ev.Type), data); err != nil {
				return // client gone
			}
		}
		flusher.Flush()
		return
	}
	defer sub.Cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	last := s.afterSeq(r)
	var writeErr error
	drain := func() {
		evs, err := s.mgr.Store().ReadEventsSince(id, last)
		if err != nil {
			return
		}
		for _, ev := range evs {
			last = ev.Seq
			data, _ := json.Marshal(ev)
			if err := writeSSEEvent(w, ev.Seq, string(ev.Type), data); err != nil {
				writeErr = err
				return
			}
		}
		flusher.Flush()
	}

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		// Capture the wakeup channel BEFORE draining: an event
		// persisted between Notify() and drain() still closes this
		// channel, so the loop wakes immediately for the next drain —
		// the last event can never be missed, even without a ping.
		n := sub.Notify()
		drain()
		if writeErr != nil {
			log.Printf("amated: session %s stream write: %v", id, writeErr)
			return
		}
		select {
		case <-n:
			continue
		case <-sub.Done():
			drain() // final tail: persist happens before doneCh closes
			return
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return // client gone
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func writeSSEEvent(w io.Writer, seq int64, event string, data []byte) error {
	_, err := io.WriteString(w, fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", seq, event, data))
	return err
}

func (s *Server) sendPrompt(w http.ResponseWriter, r *http.Request) {
	var req protocol.SendPromptRequest
	if err := s.decode(r, &req); err != nil || (req.Message == "" && len(req.Images) == 0) {
		s.err(w, http.StatusBadRequest, "message required")
		return
	}
	if err := s.mgr.SendPromptImages(r.Context(), r.PathValue("id"), req.Message, req.Steer, req.Images); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) enqueuePrompt(w http.ResponseWriter, r *http.Request) {
	var req protocol.QueuePromptRequest
	if err := s.decode(r, &req); err != nil || (req.Message == "" && len(req.Images) == 0) {
		s.err(w, http.StatusBadRequest, "message required")
		return
	}
	item, err := s.mgr.EnqueuePrompt(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, item)
}

func (s *Server) editQueuedMessage(w http.ResponseWriter, r *http.Request) {
	var req protocol.EditQueuedMessageRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.EditQueuedMessage(r.Context(), r.PathValue("id"), r.PathValue("itemID"), req.Message); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) removeQueuedMessage(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.RemoveQueuedMessage(r.Context(), r.PathValue("id"), r.PathValue("itemID")); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) pauseQueue(w http.ResponseWriter, r *http.Request) {
	var req protocol.QueueControlRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.PauseQueue(r.Context(), r.PathValue("id"), req.Paused, req.Reason); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) forkSession(w http.ResponseWriter, r *http.Request) {
	var req protocol.ForkSessionRequest
	if r.Body != nil {
		if err := s.decode(r, &req); err != nil && !errors.Is(err, io.EOF) {
			s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
			return
		}
	}
	info, err := s.mgr.ForkSession(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

func (s *Server) abortSession(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Abort(r.Context(), r.PathValue("id")); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) sendKeys(w http.ResponseWriter, r *http.Request) {
	var req protocol.SendKeysRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.SendKeys(r.Context(), r.PathValue("id"), req.Keys); err != nil {
		s.writeErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	text, err := s.mgr.Snapshot(id)
	if err != nil {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	status := ""
	if info, ok := s.mgr.GetSession(id); ok {
		status = string(info.Status)
	}
	s.writeJSON(w, http.StatusOK, protocol.SnapshotResponse{
		SessionID: id, Snapshot: text, Status: status})
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.sessionCwd(r.PathValue("id"))
	if !ok {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	q := r.URL.Query()
	// Legacy unparameterized calls keep the combined diff; the
	// presence of staged (including staged=false) or path selects the
	// scoped staged/unstaged diff.
	_, hasStaged := q["staged"]
	filePath := q.Get("path")
	var (
		d   protocol.WorkspaceDiff
		err error
	)
	if hasStaged || filePath != "" {
		staged := false
		if hasStaged {
			sv := q.Get("staged")
			b, perr := strconv.ParseBool(sv)
			if perr != nil {
				s.err(w, http.StatusBadRequest, "invalid staged: "+sv)
				return
			}
			staged = b
		}
		d, err = ReadWorkspaceDiffScoped(r.Context(), cwd, staged, filePath)
	} else {
		d, err = ReadWorkspaceDiff(r.Context(), cwd)
	}
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, d)
}

func (s *Server) waitSession(w http.ResponseWriter, r *http.Request) {
	var req protocol.WaitRequest
	// An empty body means defaults; a malformed one is a 400.
	if r.Body != nil {
		if err := s.decode(r, &req); err != nil && err != io.EOF {
			s.err(w, http.StatusBadRequest, "invalid wait request: "+err.Error())
			return
		}
	}
	ctx := r.Context()
	if req.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	info, err := s.mgr.WaitForSettled(ctx, r.PathValue("id"))
	resp := protocol.WaitResponse{
		SessionID: r.PathValue("id"),
		Status:    info.Status,
		Settled:   info.Status.Settled(),
		Session:   &info,
	}
	if errors.Is(err, os.ErrNotExist) {
		s.err(w, http.StatusNotFound, "session not found")
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Server) resolveApproval(w http.ResponseWriter, r *http.Request) {
	var req protocol.ResolveApprovalRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.mgr.ResolveApproval(r.Context(), r.PathValue("requestID"), req); err != nil {
		if errors.Is(err, ErrNoPendingApproval) {
			s.err(w, http.StatusNotFound, "no pending approval")
			return
		}
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) needsYou(w http.ResponseWriter, r *http.Request) {
	items := s.mgr.NeedsYou()
	if items == nil {
		items = []protocol.NeedsYouItem{}
	}
	s.writeJSON(w, http.StatusOK, protocol.NeedsYouResponse{Items: items})
}

func (s *Server) hookAgy(w http.ResponseWriter, r *http.Request) {
	var req AgyHookRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	res, err := s.mgr.HandleAgyHook(r.Context(), req.SessionID, req.Event, req.Payload)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.err(w, http.StatusNotFound, "session not found")
			return
		}
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) listBriefs(w http.ResponseWriter, r *http.Request) {
	briefs, err := s.mgr.Store().ListBriefs()
	if err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	if briefs == nil {
		briefs = []protocol.Brief{}
	}
	s.writeJSON(w, http.StatusOK, protocol.BriefsResponse{Briefs: briefs})
}

func (s *Server) saveBrief(w http.ResponseWriter, r *http.Request) {
	var req protocol.SaveBriefRequest
	if err := s.decode(r, &req); err != nil || req.Title == "" {
		s.err(w, http.StatusBadRequest, "title required")
		return
	}
	id := req.ID
	if id == "" {
		id = fmt.Sprintf("b-%d", time.Now().UnixNano())
	}
	b := protocol.Brief{
		ID: id, Title: req.Title, Goal: req.Goal,
		PlanMarkdown: req.PlanMarkdown, AcceptanceCriteria: req.AcceptanceCriteria,
	}
	if prev, err := s.mgr.Store().GetBrief(id); err == nil {
		b.CreatedAt = prev.CreatedAt
	}
	if err := s.mgr.SaveBrief(b); err != nil {
		s.err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, b)
}

func (s *Server) getBrief(w http.ResponseWriter, r *http.Request) {
	b, err := s.mgr.Store().GetBrief(r.PathValue("id"))
	if err != nil {
		s.err(w, http.StatusNotFound, "brief not found")
		return
	}
	s.writeJSON(w, http.StatusOK, b)
}

// writeErr maps common manager errors to status codes.
func (s *Server) writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.err(w, http.StatusNotFound, "session not found")
	case errors.Is(err, ErrUnsupported):
		s.err(w, http.StatusBadRequest, err.Error())
	default:
		s.err(w, http.StatusBadRequest, err.Error())
	}
}
