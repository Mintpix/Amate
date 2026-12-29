//go:build !android && !ios

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"
)

func newTransferTestServer(t *testing.T) (*Store, *Manager, *httptest.Server, *client.Client, string, string) {
	t.Helper()
	const token = "transfer-secret-token"
	root := t.TempDir()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSession(protocol.SessionInfo{ID: "s-transfer", Agent: protocol.AgentPi, Cwd: root}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(st, ManagerOptions{DaemonURL: "http://127.0.0.1", Token: token})
	srv := NewServer(mgr, token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
		mgr.Close(context.Background())
	})
	return st, mgr, ts, client.New(ts.URL, token), root, token
}

func TestManagerCloseRemovesTransferStaging(t *testing.T) {
	st, mgr, _, cl, _, _ := newTransferTestServer(t)
	info, err := cl.CreateFileTransfer(context.Background(), "s-transfer", protocol.FileTransferInitRequest{
		Direction: protocol.TransferUpload, Path: "pending.bin", Size: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UploadTransferChunk(context.Background(), "s-transfer", info.ID, 0, []byte("part")); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(st.Dir(), "transfers", info.ID+".part")
	if _, err := os.Stat(staging); err != nil {
		t.Fatalf("staging file missing before close: %v", err)
	}
	mgr.Close(context.Background())
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Fatalf("Manager.Close left staging file behind: %v", err)
	}
}

func TestUploadTransferResumeIdempotenceConflictAndCancel(t *testing.T) {
	st, _, _, cl, root, _ := newTransferTestServer(t)
	ctx := context.Background()
	const sid = "s-transfer"

	// Resumed upload with duplicate and overlapping chunks must not duplicate bytes.
	info, err := cl.CreateFileTransfer(ctx, sid, protocol.FileTransferInitRequest{
		Direction: protocol.TransferUpload, Path: "sub/hello.txt", Size: 11,
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err = cl.UploadTransferChunk(ctx, sid, info.ID, 0, []byte("hello "))
	if err != nil || info.Offset != 6 {
		t.Fatalf("first chunk info=%+v err=%v", info, err)
	}
	// Replaying the full committed chunk is idempotent.
	info, err = cl.UploadTransferChunk(ctx, sid, info.ID, 0, []byte("hello "))
	if err != nil || info.Offset != 6 {
		t.Fatalf("duplicate chunk info=%+v err=%v", info, err)
	}
	// An overlapping retry verifies the overlap and appends only the tail.
	info, err = cl.UploadTransferChunk(ctx, sid, info.ID, 3, []byte("lo world"))
	if err != nil || info.Offset != 11 {
		t.Fatalf("overlap chunk info=%+v err=%v", info, err)
	}
	// Ahead offset is rejected without modifying state.
	if _, err := cl.UploadTransferChunk(ctx, sid, info.ID, 12, []byte("x")); !client.IsFileConflict(err) {
		t.Fatalf("ahead offset err = %v", err)
	}
	// Overlap with mismatched bytes is rejected.
	bad, err := cl.UploadTransferChunk(ctx, sid, info.ID, 0, []byte("HELLO "))
	if !client.IsFileConflict(err) {
		t.Fatalf("mismatch overlap err=%v info=%+v", err, bad)
	}
	final, err := cl.CommitFileTransfer(ctx, sid, info.ID, false)
	if err != nil || final.State != protocol.TransferCompleted || final.SHA256 == "" {
		t.Fatalf("commit info=%+v err=%v", final, err)
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "hello.txt"))
	if err != nil || string(got) != "hello world" {
		t.Fatalf("uploaded file = %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(st.Dir(), "transfers", info.ID+".part")); !os.IsNotExist(err) {
		t.Fatalf("staging file should be removed after commit: %v", err)
	}

	// Explicit conflict: existing content stays untouched until replace=true.
	if err := os.WriteFile(filepath.Join(root, "old.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	conf, err := cl.CreateFileTransfer(ctx, sid, protocol.FileTransferInitRequest{
		Direction: protocol.TransferUpload, Path: "old.txt", Size: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UploadTransferChunk(ctx, sid, conf.ID, 0, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CommitFileTransfer(ctx, sid, conf.ID, false); !client.IsFileConflict(err) {
		t.Fatalf("conflict commit err = %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "old.txt")); string(data) != "old" {
		t.Fatalf("file overwritten before explicit confirm: %q", data)
	}
	pending, err := cl.GetFileTransfer(ctx, sid, conf.ID)
	if err != nil || pending.State != protocol.TransferConflict || pending.Offset != 3 {
		t.Fatalf("conflict task = %+v err=%v", pending, err)
	}
	replaced, err := cl.CommitFileTransfer(ctx, sid, conf.ID, true)
	if err != nil || replaced.State != protocol.TransferCompleted {
		t.Fatalf("replace commit = %+v err=%v", replaced, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "old.txt")); string(data) != "new" {
		t.Fatalf("file after replace = %q", data)
	}

	// Cancellation removes staging immediately and rejects further chunks.
	cancelled, err := cl.CreateFileTransfer(ctx, sid, protocol.FileTransferInitRequest{
		Direction: protocol.TransferUpload, Path: "cancel.bin", Size: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UploadTransferChunk(ctx, sid, cancelled.ID, 0, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(st.Dir(), "transfers", cancelled.ID+".part")
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("staging should exist before cancel: %v", err)
	}
	if _, err := cl.CancelFileTransfer(ctx, sid, cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("staging should be removed on cancel: %v", err)
	}
	if _, err := cl.UploadTransferChunk(ctx, sid, cancelled.ID, 3, []byte("de")); !client.IsFileConflict(err) {
		t.Fatalf("chunk after cancel err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "cancel.bin")); !os.IsNotExist(err) {
		t.Fatalf("cancelled upload must not create target: %v", err)
	}
}

func TestUploadTransferPathProtections(t *testing.T) {
	_, _, _, cl, root, _ := newTransferTestServer(t)
	ctx := context.Background()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../escape.txt", "/abs.txt", ".git/config", "escape/nested.txt"} {
		if _, err := cl.CreateFileTransfer(ctx, "s-transfer", protocol.FileTransferInitRequest{
			Direction: protocol.TransferUpload, Path: p, Size: 1,
		}); err == nil {
			t.Fatalf("upload path %q accepted", p)
		}
	}
	for _, p := range []string{"../x", ".git/config", "escape/nested.txt"} {
		if _, err := cl.CreateFileTransfer(ctx, "s-transfer", protocol.FileTransferInitRequest{
			Direction: protocol.TransferDownload, Path: p,
		}); err == nil {
			t.Fatalf("download path %q accepted", p)
		}
	}
}

type failAfterWriter struct {
	w         io.Writer
	remaining int
	err       error
}

func (f *failAfterWriter) Write(p []byte) (int, error) {
	if f.remaining <= 0 {
		return 0, f.err
	}
	if len(p) > f.remaining {
		n, werr := f.w.Write(p[:f.remaining])
		f.remaining = 0
		if werr != nil {
			return n, werr
		}
		return n, f.err
	}
	n, err := f.w.Write(p)
	f.remaining -= n
	return n, err
}

func TestDownloadTransferResumeRangeAndVersionConflict(t *testing.T) {
	_, _, ts, cl, root, token := newTransferTestServer(t)
	ctx := context.Background()
	const sid = "s-transfer"
	src := []byte("0123456789")
	if err := os.WriteFile(filepath.Join(root, "source.bin"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := cl.CreateFileTransfer(ctx, sid, protocol.FileTransferInitRequest{
		Direction: protocol.TransferDownload, Path: "source.bin",
	})
	if err != nil || info.Size != int64(len(src)) || info.Version == "" {
		t.Fatalf("download init info=%+v err=%v", info, err)
	}
	local := filepath.Join(t.TempDir(), "downloaded.bin")
	f, err := os.Create(local)
	if err != nil {
		t.Fatal(err)
	}
	disconnect := errors.New("simulated disconnect")
	n, derr := cl.DownloadTransfer(ctx, sid, info.ID, 0, &failAfterWriter{w: f, remaining: 4, err: disconnect})
	if !errors.Is(derr, disconnect) || n != 4 {
		t.Fatalf("partial download n=%d err=%v", n, derr)
	}
	if _, err := f.Seek(n, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	more, err := cl.DownloadTransfer(ctx, sid, info.ID, n, f)
	if err != nil || more != int64(len(src))-n {
		t.Fatalf("resume download n=%d err=%v", more, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(local)
	if !bytes.Equal(got, src) {
		t.Fatalf("resumed download = %q want %q", got, src)
	}

	// Range header also resumes from an offset with 206/Content-Range.
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/sessions/"+sid+"/files/transfers/"+info.ID+"/content", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=4-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "456789" ||
		!strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes 4-9/10") ||
		resp.Header.Get("ETag") == "" {
		t.Fatalf("range status=%d body=%q cr=%q etag=%q", resp.StatusCode, body, resp.Header.Get("Content-Range"), resp.Header.Get("ETag"))
	}

	// Changing the source after init rejects the resumed range instead of mixing versions.
	changed := filepath.Join(root, "change.bin")
	if err := os.WriteFile(changed, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	chInfo, err := cl.CreateFileTransfer(ctx, sid, protocol.FileTransferInitRequest{
		Direction: protocol.TransferDownload, Path: "change.bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	var sink bytes.Buffer
	if _, err := cl.DownloadTransfer(ctx, sid, chInfo.ID, 0, &sink); !client.IsFileConflict(err) {
		t.Fatalf("changed source download err=%v", err)
	}
	if sink.Len() != 0 {
		t.Fatalf("changed source leaked bytes: %q", sink.Bytes())
	}
}

func TestTransferHTTPMappingsAndList(t *testing.T) {
	_, _, ts, cl, _, token := newTransferTestServer(t)
	ctx := context.Background()
	base := ts.URL + "/api/v1"
	if code := rawStatus(t, http.MethodPost, base+"/sessions/s-transfer/files/transfers", token,
		protocol.FileTransferInitRequest{Direction: protocol.TransferUpload, Path: "a.bin", Size: 1}); code != http.StatusOK {
		t.Fatalf("valid init status = %d", code)
	}
	if code := rawStatus(t, http.MethodPost, base+"/sessions/missing/files/transfers", token,
		protocol.FileTransferInitRequest{Direction: protocol.TransferUpload, Path: "a.bin", Size: 1}); code != http.StatusNotFound {
		t.Fatalf("missing session status = %d", code)
	}
	if code := rawStatus(t, http.MethodPost, base+"/sessions/s-transfer/files/transfers", token,
		protocol.FileTransferInitRequest{Direction: "sideways", Path: "a.bin"}); code != http.StatusBadRequest {
		t.Fatalf("invalid direction status = %d", code)
	}
	if code := rawStatus(t, http.MethodGet, base+"/sessions/s-transfer/files/transfers/nope", token, nil); code != http.StatusNotFound {
		t.Fatalf("missing transfer status = %d", code)
	}
	list, err := cl.ListFileTransfers(ctx, "s-transfer")
	if err != nil || len(list) != 1 || list[0].Path != "a.bin" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
}

func TestPortForwardProbeAndTunnelAuth(t *testing.T) {
	_, _, ts, cl, _, token := newTransferTestServer(t)
	ctx := context.Background()
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			c, err := target.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}(c)
		}
	}()
	_, portStr, _ := net.SplitHostPort(target.Addr().String())
	port, _ := strconv.Atoi(portStr)
	res, err := cl.ProbePort(ctx, port)
	if err != nil || !res.Reachable || res.Port != port {
		t.Fatalf("probe reachable = %+v err=%v", res, err)
	}
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort, _ := strconv.Atoi(strings.TrimPrefix(closed.Addr().String(), "127.0.0.1:"))
	_ = closed.Close()
	res, err = cl.ProbePort(ctx, closedPort)
	if err != nil || res.Reachable || res.Error == "" {
		t.Fatalf("probe closed = %+v err=%v", res, err)
	}
	base := ts.URL + "/api/v1"
	if code := rawStatus(t, http.MethodGet, base+"/port-forwards/probe?port=0", token, nil); code != http.StatusBadRequest {
		t.Fatalf("invalid probe port status = %d", code)
	}
	// Query-string bearer must never authenticate non-stream routes.
	req, _ := http.NewRequest(http.MethodGet, base+"/port-forwards/tunnel?port="+portStr+"&token="+token, nil)
	req.Header.Set("Upgrade", "amate-tcp")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query-token tunnel status = %d", resp.StatusCode)
	}
	// Missing upgrade header rejects after auth.
	if code := rawStatus(t, http.MethodGet, base+"/port-forwards/tunnel?port="+portStr, token, nil); code != http.StatusBadRequest {
		t.Fatalf("missing upgrade status = %d", code)
	}
	// Real upgraded tunnel round-trip.
	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Send auth header directly to prove token stays out of URL.
	_, err = io.WriteString(conn, "GET /api/v1/port-forwards/tunnel?port="+portStr+" HTTP/1.1\r\nHost: test\r\nConnection: Upgrade\r\nUpgrade: amate-tcp\r\nAuthorization: Bearer "+token+"\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("upgrade status=%q err=%v", status, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("tunnel echo=%q err=%v", buf, err)
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
}
