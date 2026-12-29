package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"amate/internal/protocol"
)

// IsFileConflict reports a transfer conflict (HTTP 409) that requires an
// explicit replace confirmation or a fresh download.
func IsFileConflict(err error) bool {
	if err == nil {
		return false
	}
	if he, ok := errors.AsType[*HTTPError](err); ok {
		return he.Status == http.StatusConflict
	}
	return false
}

func (c *Client) transferHeaders(req *http.Request) {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
}

func parseTransferResponse(method, path string, resp *http.Response, out any) error {
	defer func() { _ = resp.Body.Close() }() // best-effort release
	if resp.StatusCode >= 400 {
		var er protocol.ErrorResponse
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if json.Unmarshal(raw, &er) == nil && er.Error != "" {
			return &HTTPError{Method: method, Path: path, Status: resp.StatusCode, Body: er.Error}
		}
		return &HTTPError{Method: method, Path: path, Status: resp.StatusCode, Body: string(raw)}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// CreateFileTransfer starts a resumable upload or download task.
func (c *Client) CreateFileTransfer(ctx context.Context, sessionID string, req protocol.FileTransferInitRequest) (protocol.FileTransferInfo, error) {
	var info protocol.FileTransferInfo
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers"
	if err := c.doJSON(ctx, http.MethodPost, path, req, &info); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	return info, nil
}

// ListFileTransfers returns all transfer tasks owned by a session.
func (c *Client) ListFileTransfers(ctx context.Context, sessionID string) ([]protocol.FileTransferInfo, error) {
	var res protocol.FileTransferListResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	return res.Transfers, nil
}

// GetFileTransfer reads one task's authoritative offset and state.
func (c *Client) GetFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error) {
	var info protocol.FileTransferInfo
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers/" + url.PathEscape(id)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &info); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	return info, nil
}

// UploadTransferChunk appends bytes at offset. Replaying an already
// committed offset is idempotent; mismatched offsets return HTTP 409.
func (c *Client) UploadTransferChunk(ctx context.Context, sessionID, id string, offset int64, data []byte) (protocol.FileTransferInfo, error) {
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers/" + url.PathEscape(id) + "/chunk?offset=" + strconv.FormatInt(offset, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.endpoint(path), bytes.NewReader(data))
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	c.transferHeaders(req)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return protocol.FileTransferInfo{}, err
	}
	var info protocol.FileTransferInfo
	if err := parseTransferResponse(http.MethodPut, path, resp, &info); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	return info, nil
}

// CommitFileTransfer finalizes a fully uploaded task. With replace false
// a conflicting target returns a conflict error and keeps staging for an
// explicit replace=true confirmation.
func (c *Client) CommitFileTransfer(ctx context.Context, sessionID, id string, replace bool) (protocol.FileTransferInfo, error) {
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers/" + url.PathEscape(id) + "/commit"
	var info protocol.FileTransferInfo
	if err := c.doJSON(ctx, http.MethodPost, path, protocol.FileTransferCommitRequest{Replace: replace}, &info); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	return info, nil
}

// CancelFileTransfer cancels a task and immediately deletes its staging
// file.
func (c *Client) CancelFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error) {
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers/" + url.PathEscape(id)
	var info protocol.FileTransferInfo
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &info); err != nil {
		return protocol.FileTransferInfo{}, err
	}
	return info, nil
}

// DownloadTransfer streams one task's bytes starting at offset into dst
// and returns the number of bytes actually written. Callers persist
// offset for resume and may retry the same task at the returned offset.
func (c *Client) DownloadTransfer(ctx context.Context, sessionID, id string, offset int64, dst io.Writer) (int64, error) {
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/files/transfers/" + url.PathEscape(id) + "/content?offset=" + strconv.FormatInt(offset, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(path), nil)
	if err != nil {
		return 0, err
	}
	c.transferHeaders(req)
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release
	if resp.StatusCode >= 400 {
		return 0, parseTransferResponse(http.MethodGet, path, resp, nil)
	}
	var total int64
	buf := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			nw, werr := dst.Write(buf[:n])
			total += int64(nw)
			if werr != nil {
				return total, werr
			}
			if nw != n {
				return total, fmt.Errorf("short write: %d of %d bytes", nw, n)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return total, nil
			}
			return total, rerr
		}
	}
}
