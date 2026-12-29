// Package client implements the pure-Go HTTP and SSE client for amated.
// It depends only on the standard library and internal/protocol so it
// compiles cleanly on macOS, Windows, Linux, Android, and iOS.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"amate/internal/protocol"
)

// Client talks to an amated daemon over LAN HTTP + SSE.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New constructs a Client targeting baseURL (e.g. "http://192.168.1.10:7777").
// A bare "host:port" is normalized to "http://host:port".
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: normalizeURL(baseURL),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

func normalizeURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "http://127.0.0.1:7777"
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return strings.TrimRight(s, "/")
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) streamClient() *http.Client {
	// Streams must not inherit a short request timeout.
	base := c.httpClient()
	cp := *base
	cp.Timeout = 0
	return &cp
}

func (c *Client) endpoint(path string) string {
	return normalizeURL(c.BaseURL) + path
}

// HTTPError is a non-2xx daemon response with the status code kept
// intact, so callers can tell an auth rejection from an unreachable
// host instead of collapsing every failure into one message.
type HTTPError struct {
	Method string
	Path   string
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	msg := strings.TrimSpace(e.Body)
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("%s %s: %d: %s", e.Method, e.Path, e.Status, msg)
}

// IsUnauthorized reports a rejected token (401/403).
func (e *HTTPError) IsUnauthorized() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// IsNativeContextMissing reports a 409 from resume when the agent's
// native conversation context cannot be found or is empty despite saved
// history. Callers should offer an explicit recovery path instead of a
// dead-end retry.
func IsNativeContextMissing(err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusConflict {
		return false
	}
	body := strings.ToLower(strings.TrimSpace(he.Body))
	return strings.Contains(body, "native agent context is missing") ||
		strings.Contains(body, "context is missing") ||
		strings.Contains(body, "has no messages")
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody, out any) error {
	return c.doJSONWithHTTP(ctx, c.httpClient(), method, path, reqBody, out)
}

func (c *Client) doJSONWithHTTP(ctx context.Context, hc *http.Client, method, path string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release

	if resp.StatusCode >= 400 {
		var er protocol.ErrorResponse
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if json.Unmarshal(raw, &er) == nil && er.Error != "" {
			return &HTTPError{Method: method, Path: path, Status: resp.StatusCode, Body: er.Error}
		}
		return &HTTPError{Method: method, Path: path, Status: resp.StatusCode, Body: string(raw)}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Health checks GET /healthz.
func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	if err := c.doJSON(ctx, http.MethodGet, "/healthz", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SkillStatus reports the bundled agent skill state on the host.
func (c *Client) SkillStatus(ctx context.Context) (protocol.SkillStatus, error) {
	var st protocol.SkillStatus
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/skill/status", nil, &st); err != nil {
		return protocol.SkillStatus{}, err
	}
	return st, nil
}

// InstallSkill installs or updates the bundled agent skill on the host.
func (c *Client) InstallSkill(ctx context.Context) (protocol.SkillStatus, error) {
	var st protocol.SkillStatus
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/skill/install", nil, &st); err != nil {
		return protocol.SkillStatus{}, err
	}
	return st, nil
}

// ListSessions fetches all active sessions.
func (c *Client) ListSessions(ctx context.Context) ([]protocol.SessionInfo, error) {
	var res protocol.SessionsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions", nil, &res); err != nil {
		return nil, err
	}
	return res.Sessions, nil
}

// ListSessionsWithStopped fetches live sessions plus stored history.
func (c *Client) ListSessionsWithStopped(ctx context.Context) ([]protocol.SessionInfo, error) {
	var res protocol.SessionsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions?include_stopped=1", nil, &res); err != nil {
		return nil, err
	}
	return res.Sessions, nil
}

// ListConversations returns every active conversation (live plus
// stored, non-archived) page by page, so the list never loses rows to
// the server's default page cap. Success requires the final page to
// report no more rows and the deduplicated count to match total. If
// the server's total changes, a duplicate appears, or a page makes no
// progress (a concurrent create/delete shifted offsets), paging
// retries from the start; an incomplete store (corrupt metadata)
// returns an error immediately without retry. Any failure returns an
// error instead of a truncated slice, so callers never treat missing
// rows as deleted conversations.
func (c *Client) ListConversations(ctx context.Context) ([]protocol.SessionInfo, error) {
	const (
		pageSize   = 200
		maxPages   = 10000
		maxRetries = 3
	)
	var lastErr error
	for range maxRetries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out := make([]protocol.SessionInfo, 0)
		seen := make(map[string]bool)
		total := -1
		offset := 0
		completed := false
		for range maxPages {
			q := url.Values{}
			q.Set("include_stopped", "1")
			q.Set("limit", strconv.Itoa(pageSize))
			if offset > 0 {
				q.Set("offset", strconv.Itoa(offset))
			}
			var res protocol.SessionsResponse
			if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions?"+q.Encode(), nil, &res); err != nil {
				return nil, err
			}
			if res.Incomplete {
				return nil, errors.New("daemon session store is incomplete")
			}
			if total < 0 {
				total = res.Total
			} else if res.Total != total {
				break
			}
			duplicate := false
			for _, info := range res.Sessions {
				if info.ID == "" {
					continue
				}
				if seen[info.ID] {
					duplicate = true
					continue
				}
				seen[info.ID] = true
				out = append(out, info)
			}
			if duplicate {
				break
			}
			if len(res.Sessions) == 0 {
				if !res.HasMore && len(out) == total {
					completed = true
				}
				break
			}
			offset += len(res.Sessions)
			if !res.HasMore {
				if len(out) == total {
					completed = true
				}
				break
			}
		}
		if completed {
			return out, nil
		}
		lastErr = errors.New("conversation list changed while paging; retry")
	}
	if lastErr == nil {
		lastErr = errors.New("conversation list changed while paging; retry")
	}
	return nil, lastErr
}

// SearchSessions queries live plus stored history with pagination,
// including archived conversations so they stay reachable from the
// history browser.
func (c *Client) SearchSessions(ctx context.Context, query string, limit, offset int) (protocol.SessionsResponse, error) {
	q := url.Values{}
	q.Set("include_stopped", "1")
	q.Set("include_archived", "1")
	if strings.TrimSpace(query) != "" {
		q.Set("q", query)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var res protocol.SessionsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions?"+q.Encode(), nil, &res); err != nil {
		return protocol.SessionsResponse{}, err
	}
	if res.Incomplete {
		return protocol.SessionsResponse{}, errors.New("daemon session store is incomplete")
	}
	return res, nil
}

// CreateSession spawns a new pi or agy session on amated.
func (c *Client) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions", req, &info); err != nil {
		return protocol.SessionInfo{}, err
	}
	return info, nil
}

// ResumeSession reopens a stored conversation in place on the daemon.
func (c *Client) ResumeSession(ctx context.Context, id string) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/resume", nil, &info); err != nil {
		return protocol.SessionInfo{}, err
	}
	return info, nil
}

// ArchiveSession hides or restores a finished conversation.
func (c *Client) ArchiveSession(ctx context.Context, id string, archived bool) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	body := map[string]bool{"archived": archived}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/archive", body, &info); err != nil {
		return protocol.SessionInfo{}, err
	}
	return info, nil
}

// GetSession returns one session's metadata.
func (c *Client) GetSession(ctx context.Context, id string) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(id), nil, &info); err != nil {
		return protocol.SessionInfo{}, err
	}
	return info, nil
}

// DeleteSession stops a live session.
func (c *Client) DeleteSession(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(id), nil, nil)
}

// RemoveWorktree removes a stopped session's managed worktree and
// returns the updated session metadata.
func (c *Client) RemoveWorktree(ctx context.Context, id string) (protocol.SessionInfo, error) {
	var info protocol.SessionInfo
	path := "/api/v1/sessions/" + url.PathEscape(id) + "/worktree"
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &info); err != nil {
		return protocol.SessionInfo{}, err
	}
	return info, nil
}

// Events fetches persisted events with seq > afterSeq.
func (c *Client) Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error) {
	var res protocol.EventsResponse
	path := fmt.Sprintf("/api/v1/sessions/%s/events?after_seq=%d", url.PathEscape(id), afterSeq)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &res); err != nil {
		return protocol.EventsResponse{}, err
	}
	return res, nil
}

// SendPrompt sends a user message to a session.
func (c *Client) SendPrompt(ctx context.Context, id, message string, steer bool) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/prompt",
		protocol.SendPromptRequest{Message: message, Steer: steer}, nil)
}

// SendPromptImages sends a user prompt with stored image attachments.
func (c *Client) SendPromptImages(ctx context.Context, id, message string, steer bool, images []protocol.ImageAttachment) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/prompt",
		protocol.SendPromptRequest{Message: message, Steer: steer, Images: images}, nil)
}

// EnqueuePrompt appends one prompt to the session's ordered queue.
func (c *Client) EnqueuePrompt(ctx context.Context, id string, req protocol.QueuePromptRequest) (protocol.QueuedMessage, error) {
	var out protocol.QueuedMessage
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/queue", req, &out)
	return out, err
}

// EditQueuedMessage replaces the text of one queued prompt.
func (c *Client) EditQueuedMessage(ctx context.Context, id, itemID, message string) error {
	path := "/api/v1/sessions/" + url.PathEscape(id) + "/queue/" + url.PathEscape(itemID)
	return c.doJSON(ctx, http.MethodPut, path, protocol.EditQueuedMessageRequest{Message: message}, nil)
}

// RemoveQueuedMessage deletes one queued prompt.
func (c *Client) RemoveQueuedMessage(ctx context.Context, id, itemID string) error {
	path := "/api/v1/sessions/" + url.PathEscape(id) + "/queue/" + url.PathEscape(itemID)
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// PauseQueue pauses or resumes automatic queue dispatch.
func (c *Client) PauseQueue(ctx context.Context, id string, paused bool, reason string) error {
	path := "/api/v1/sessions/" + url.PathEscape(id) + "/queue/pause"
	return c.doJSON(ctx, http.MethodPost, path, protocol.QueueControlRequest{Paused: paused, Reason: reason}, nil)
}

// ForkSession starts a new session from one user message of an existing
// session, optionally replacing its text.
func (c *Client) ForkSession(ctx context.Context, id string, req protocol.ForkSessionRequest) (protocol.SessionInfo, error) {
	var out protocol.SessionInfo
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/fork", req, &out)
	return out, err
}

// UploadImage validates and stores one base64 image for a session.
func (c *Client) UploadImage(ctx context.Context, id, name, mimeType, data string) (protocol.ImageAttachment, error) {
	var res protocol.ImageAttachment
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/images",
		protocol.ImageUploadRequest{Name: name, MimeType: mimeType, Data: data}, &res)
	return res, err
}

// GetImage fetches stored image bytes for thumbnail and preview rendering.
func (c *Client) GetImage(ctx context.Context, id, imageID string) ([]byte, string, error) {
	urlPath := "/api/v1/sessions/" + url.PathEscape(id) + "/images/" + url.PathEscape(imageID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(urlPath), nil)
	if err != nil {
		return nil, "", err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("image %s: HTTP %d", imageID, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 9<<20))
	return raw, resp.Header.Get("Content-Type"), err
}

// Abort interrupts an active session turn.
func (c *Client) Abort(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/abort", nil, nil)
}

// SendKeys forwards named keys or literal bytes to a PTY-backed session.
func (c *Client) SendKeys(ctx context.Context, id, keys string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/keys",
		protocol.SendKeysRequest{Keys: keys}, nil)
}

// Snapshot fetches the recent raw PTY output for a session.
func (c *Client) Snapshot(ctx context.Context, id string) (string, error) {
	var res protocol.SnapshotResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(id)+"/snapshot", nil, &res); err != nil {
		return "", err
	}
	return res.Snapshot, nil
}

// Diff fetches the read-only git workspace diff for a session.
func (c *Client) Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error) {
	var res protocol.WorkspaceDiff
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(id)+"/diff", nil, &res); err != nil {
		return protocol.WorkspaceDiff{}, err
	}
	return res, nil
}

// Wait blocks until session id settles or timeoutMS elapses.
func (c *Client) Wait(ctx context.Context, id string, timeoutMS int64) (protocol.WaitResponse, error) {
	var res protocol.WaitResponse
	var body any
	if timeoutMS > 0 {
		body = protocol.WaitRequest{TimeoutMS: timeoutMS}
	} else {
		body = protocol.WaitRequest{}
	}
	// Use streamClient (no short 30s timeout) so long waits respect ctx.
	data, err := json.Marshal(body)
	if err != nil {
		return protocol.WaitResponse{}, err
	}
	path := "/api/v1/sessions/" + url.PathEscape(id) + "/wait"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(path), bytes.NewReader(data))
	if err != nil {
		return protocol.WaitResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return protocol.WaitResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return protocol.WaitResponse{}, fmt.Errorf("POST %s: %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return protocol.WaitResponse{}, err
	}
	return res, nil
}

// ResolveApproval answers a pending approval request.
func (c *Client) ResolveApproval(ctx context.Context, requestID string, req protocol.ResolveApprovalRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/approvals/"+url.PathEscape(requestID), req, nil)
}

// NeedsYou fetches all sessions waiting on human attention.
func (c *Client) NeedsYou(ctx context.Context) ([]protocol.NeedsYouItem, error) {
	var res protocol.NeedsYouResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/needs-you", nil, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// ListBriefs returns all persisted briefs.
func (c *Client) ListBriefs(ctx context.Context) ([]protocol.Brief, error) {
	var res protocol.BriefsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/briefs", nil, &res); err != nil {
		return nil, err
	}
	return res.Briefs, nil
}

// SaveBrief creates or updates a brief.
func (c *Client) SaveBrief(ctx context.Context, req protocol.SaveBriefRequest) (protocol.Brief, error) {
	var b protocol.Brief
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/briefs", req, &b); err != nil {
		return protocol.Brief{}, err
	}
	return b, nil
}

// GetBrief fetches a single brief by ID.
func (c *Client) GetBrief(ctx context.Context, id string) (protocol.Brief, error) {
	var b protocol.Brief
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/briefs/"+url.PathEscape(id), nil, &b); err != nil {
		return protocol.Brief{}, err
	}
	return b, nil
}

// StreamEvents subscribes to a session's SSE stream starting after
// afterSeq and invokes onEvent for each decoded protocol.Event until
// the stream ends or ctx is cancelled. It returns the last seen Seq.
func (c *Client) StreamEvents(ctx context.Context, id string, afterSeq int64, onEvent func(protocol.Event)) (int64, error) {
	return c.StreamEventsOpen(ctx, id, afterSeq, nil, onEvent)
}

// StreamEventsOpen streams events and reports when the connection is
// established through onOpen, before any event is read.
func (c *Client) StreamEventsOpen(ctx context.Context, id string, afterSeq int64, onOpen func(), onEvent func(protocol.Event)) (int64, error) {
	path := fmt.Sprintf("/api/v1/sessions/%s/stream?after_seq=%d", url.PathEscape(id), afterSeq)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(path), nil)
	if err != nil {
		return afterSeq, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return afterSeq, err
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return afterSeq, fmt.Errorf("GET %s: %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if onOpen != nil {
		onOpen()
	}

	lastSeq := afterSeq
	br := bufio.NewReaderSize(resp.Body, 64*1024)
	var dataBuf bytes.Buffer
	var idStr string

	// flush decodes one complete SSE record (terminated by a blank
	// line). A malformed record kills the stream — continuing would
	// hide a gap the caller can't see.
	flush := func() error {
		if dataBuf.Len() == 0 {
			idStr = ""
			return nil
		}
		data := dataBuf.Bytes()
		dataBuf.Reset()
		var ev protocol.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			idStr = ""
			return fmt.Errorf("malformed event at seq %d: %w", lastSeq, err)
		}
		if ev.Seq == 0 && idStr != "" {
			if parsed, perr := strconv.ParseInt(idStr, 10, 64); perr == nil {
				ev.Seq = parsed
			}
		}
		idStr = ""
		// Replayed/already-applied seqs are dropped, never re-delivered
		// and never regress the cursor.
		if ev.Seq > 0 && ev.Seq <= lastSeq {
			return nil
		}
		if ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
		if onEvent != nil {
			onEvent(ev)
		}
		return nil
	}

	// readLine returns one line without the newline. ReadSlice bounds
	// the allocation: a line beyond the reader buffer is accumulated in
	// chunks and still capped at maxEventBytes, so a runaway peer can't
	// make us allocate an unbounded single line first.
	var lineBuf bytes.Buffer
	readLine := func() (string, error) {
		lineBuf.Reset()
		for {
			frag, err := br.ReadSlice('\n')
			lineBuf.Write(frag)
			if lineBuf.Len() > maxEventBytes {
				return "", fmt.Errorf("line larger than %d bytes", maxEventBytes)
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			return strings.TrimRight(lineBuf.String(), "\r\n"), err
		}
	}

	for {
		line, err := readLine()
		if len(line) > 0 {
			switch {
			case strings.HasPrefix(line, ":"):
				// SSE comment / heartbeat
			case strings.HasPrefix(line, "id:"):
				idStr = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			case strings.HasPrefix(line, "data:"):
				if dataBuf.Len() > 0 {
					dataBuf.WriteByte('\n')
				}
				dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
				if dataBuf.Len() > maxEventBytes {
					return lastSeq, fmt.Errorf("event larger than %d bytes", maxEventBytes)
				}
			}
		} else if err == nil {
			// Blank line: end of record.
			if ferr := flush(); ferr != nil {
				return lastSeq, ferr
			}
		}
		if err != nil {
			// A record split by the disconnect is NOT delivered — the
			// next connect replays it from the cursor instead. Delivering
			// an unterminated tail could push a truncated event and
			// advance the cursor past unseen data.
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return lastSeq, ctx.Err()
			}
			return lastSeq, err
		}
	}
}

// streamIdleTimeout bounds a silently half-open global events stream.
// The daemon pings every 15s, so 45s without any line means a dead
// connection that must surface as an error for retry/fallback.
var streamIdleTimeout = 45 * time.Second

// StreamSessionsChanged subscribes to GET /api/v1/events, a global
// SSE stream that emits `sessions.changed` whenever the conversation
// list may have changed. onOpen runs once the stream is established;
// onChange runs for each awake notification (coalescing is handled by
// the daemon and the caller).
func (c *Client) StreamSessionsChanged(ctx context.Context, onOpen func(), onChange func()) error {
	const path = "/api/v1/events"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(path), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &HTTPError{Method: http.MethodGet, Path: path, Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	if onOpen != nil {
		onOpen()
	}
	idle := make(chan struct{})
	idleTimeout := streamIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 45 * time.Second
	}
	timer := time.AfterFunc(idleTimeout, func() {
		close(idle)
		_ = resp.Body.Close()
	})
	defer timer.Stop()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	eventName := ""
	for sc.Scan() {
		timer.Reset(idleTimeout)
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			if eventName == "sessions.changed" && onChange != nil {
				onChange()
			}
			eventName = ""
			continue
		}
		if name, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(name)
		}
	}
	if !timer.Stop() {
		select {
		case <-idle:
			return fmt.Errorf("events stream idle for %s", idleTimeout)
		default:
		}
	}
	select {
	case <-idle:
		return fmt.Errorf("events stream idle for %s", idleTimeout)
	default:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

// maxEventBytes mirrors the daemon's 16MiB record bound: a data frame
// past it is a runaway peer, not an event.
const maxEventBytes = 16 << 20
