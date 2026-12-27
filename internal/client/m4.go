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

	"amate/internal/protocol"
)

// --- Host info and directory browsing (v0.2.3) ---------------------------

// HostInfo fetches host OS/arch and detected pi/agy executable paths.
func (c *Client) HostInfo(ctx context.Context) (protocol.HostInfo, error) {
	var info protocol.HostInfo
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/host/info", nil, &info); err != nil {
		return protocol.HostInfo{}, err
	}
	return info, nil
}

// FSDirs lists host subdirectories for the workspace folder picker.
// Empty path falls back to the daemon host's home directory.
func (c *Client) FSDirs(ctx context.Context, path string) (protocol.FSDirsResponse, error) {
	p := "/api/v1/fs/dirs"
	if path != "" {
		p += "?path=" + url.QueryEscape(path)
	}
	var res protocol.FSDirsResponse
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &res); err != nil {
		return protocol.FSDirsResponse{}, err
	}
	return res, nil
}

// --- Git operations (M4) -------------------------------------------------

// GitStatus fetches the structured git status of a session's cwd.
func (c *Client) GitStatus(ctx context.Context, sessionID string) (protocol.GitStatus, error) {
	var st protocol.GitStatus
	if err := c.doJSON(ctx, http.MethodGet,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/git/status", nil, &st); err != nil {
		return protocol.GitStatus{}, err
	}
	return st, nil
}

// DiffScoped fetches a staged/unstaged workspace diff, optionally
// filtered to one workspace-relative path.
func (c *Client) DiffScoped(ctx context.Context, sessionID string, staged bool, filePath string) (protocol.WorkspaceDiff, error) {
	q := url.Values{}
	// Always send staged explicitly (true or false) so the server can
	// distinguish a scoped unstaged diff from the legacy combined diff.
	q.Set("staged", strconv.FormatBool(staged))
	if filePath != "" {
		q.Set("path", filePath)
	}
	p := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/diff"
	if enc := q.Encode(); enc != "" {
		p += "?" + enc
	}
	var d protocol.WorkspaceDiff
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &d); err != nil {
		return protocol.WorkspaceDiff{}, err
	}
	return d, nil
}

// GitStage adds paths (or everything with All) to the index.
func (c *Client) GitStage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/git/stage", req, nil)
}

// GitUnstage removes paths (or everything with All) from the index.
func (c *Client) GitUnstage(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/git/unstage", req, nil)
}

// GitDiscard restores tracked paths and deletes untracked paths.
func (c *Client) GitDiscard(ctx context.Context, sessionID string, req protocol.GitPathsRequest) error {
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/git/discard", req, nil)
}

// GitCommit commits the staged index with message.
func (c *Client) GitCommit(ctx context.Context, sessionID, message string) (protocol.GitCommitResult, error) {
	var res protocol.GitCommitResult
	if err := c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/git/commit",
		protocol.GitCommitRequest{Message: message}, &res); err != nil {
		return protocol.GitCommitResult{}, err
	}
	return res, nil
}

// GitLog lists up to limit commits (0 = daemon default 30).
func (c *Client) GitLog(ctx context.Context, sessionID string, limit int) (protocol.GitLogResponse, error) {
	p := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/git/log"
	if limit > 0 {
		p += "?limit=" + strconv.Itoa(limit)
	}
	var res protocol.GitLogResponse
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &res); err != nil {
		return protocol.GitLogResponse{}, err
	}
	return res, nil
}

// --- Workspace files (M4) ------------------------------------------------

// FileTree lists the direct children of rel (workspace root when empty).
func (c *Client) FileTree(ctx context.Context, sessionID, rel string) (protocol.FileTreeResponse, error) {
	p := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/tree"
	if rel != "" {
		p += "?path=" + url.QueryEscape(rel)
	}
	var res protocol.FileTreeResponse
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &res); err != nil {
		return protocol.FileTreeResponse{}, err
	}
	return res, nil
}

// ReadFile reads one workspace-relative file (text content, binary
// flag, truncation, line count).
func (c *Client) ReadFile(ctx context.Context, sessionID, rel string) (protocol.FileReadResponse, error) {
	p := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/read?path=" + url.QueryEscape(rel)
	var res protocol.FileReadResponse
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &res); err != nil {
		return protocol.FileReadResponse{}, err
	}
	return res, nil
}

// --- Interactive terminals (M4) ------------------------------------------

// ListTerminals lists standalone terminals.
func (c *Client) ListTerminals(ctx context.Context) ([]protocol.TerminalInfo, error) {
	var res protocol.TerminalsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/terminals", nil, &res); err != nil {
		return nil, err
	}
	return res.Terminals, nil
}

// CreateTerminal spawns a standalone shell PTY.
func (c *Client) CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	var info protocol.TerminalInfo
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/terminals", req, &info); err != nil {
		return protocol.TerminalInfo{}, err
	}
	return info, nil
}

// DeleteTerminal terminates and removes a terminal.
func (c *Client) DeleteTerminal(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/terminals/"+url.PathEscape(id), nil, nil)
}

// TerminalInput writes base64 Data or UTF-8 Text to a terminal.
func (c *Client) TerminalInput(ctx context.Context, id string, req protocol.TerminalInputRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/terminals/"+url.PathEscape(id)+"/input", req, nil)
}

// TerminalResize changes a terminal's PTY window size.
func (c *Client) TerminalResize(ctx context.Context, id string, cols, rows int) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/terminals/"+url.PathEscape(id)+"/resize",
		protocol.TerminalResizeRequest{Cols: cols, Rows: rows}, nil)
}

// StreamTerminal subscribes to a terminal's SSE chunk stream starting
// after afterSeq and invokes onChunk for each new chunk until the
// stream ends or ctx is cancelled. Returns the last seen Seq.
func (c *Client) StreamTerminal(ctx context.Context, id string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error) {
	p := fmt.Sprintf("/api/v1/terminals/%s/stream?after_seq=%d", url.PathEscape(id), afterSeq)
	return c.streamChunks(ctx, p, afterSeq, onChunk)
}

// SessionPTYInput writes base64 Data or UTF-8 Text to a session's live
// PTY (agy).
func (c *Client) SessionPTYInput(ctx context.Context, sessionID string, req protocol.TerminalInputRequest) error {
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/pty/input", req, nil)
}

// SessionPTYResize changes a session's live PTY window size.
func (c *Client) SessionPTYResize(ctx context.Context, sessionID string, cols, rows int) error {
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/sessions/"+url.PathEscape(sessionID)+"/pty/resize",
		protocol.TerminalResizeRequest{Cols: cols, Rows: rows}, nil)
}

// StreamSessionPTY subscribes to an agy session's live PTY chunk
// stream starting after afterSeq. Returns the last seen Seq.
func (c *Client) StreamSessionPTY(ctx context.Context, sessionID string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error) {
	p := fmt.Sprintf("/api/v1/sessions/%s/pty/stream?after_seq=%d", url.PathEscape(sessionID), afterSeq)
	return c.streamChunks(ctx, p, afterSeq, onChunk)
}

// streamChunks reads an SSE chunk stream: bounded line reads, complete
// records only (a tail cut by disconnect is not delivered), dedupe by
// seq against the cursor, and cursor advancement only for delivered
// chunks. Malformed records abort with an error.
func (c *Client) streamChunks(ctx context.Context, path string, afterSeq int64, onChunk func(protocol.TerminalChunk)) (int64, error) {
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

	lastSeq := afterSeq
	br := bufio.NewReaderSize(resp.Body, 64*1024)
	var dataBuf bytes.Buffer
	var idStr string

	flush := func() error {
		if dataBuf.Len() == 0 {
			idStr = ""
			return nil
		}
		data := dataBuf.Bytes()
		dataBuf.Reset()
		var ch protocol.TerminalChunk
		if err := json.Unmarshal(data, &ch); err != nil {
			idStr = ""
			return fmt.Errorf("malformed terminal chunk at seq %d: %w", lastSeq, err)
		}
		if ch.Seq == 0 && idStr != "" {
			if parsed, perr := strconv.ParseInt(idStr, 10, 64); perr == nil {
				ch.Seq = parsed
			}
		}
		idStr = ""
		if ch.Seq > 0 && ch.Seq <= lastSeq {
			return nil
		}
		if ch.Seq > lastSeq {
			lastSeq = ch.Seq
		}
		if onChunk != nil {
			onChunk(ch)
		}
		return nil
	}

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
			if ferr := flush(); ferr != nil {
				return lastSeq, ferr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return lastSeq, ctx.Err()
			}
			return lastSeq, err
		}
	}
}
