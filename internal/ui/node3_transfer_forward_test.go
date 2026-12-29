package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

type node3UIBackend struct {
	Backend
	mu             sync.Mutex
	transfers      map[string]protocol.FileTransferInfo
	uploaded       []byte
	commitReplace  []bool
	conflict       bool
	cancelled      int
	forwardControl *node3LoopbackControl
	cancelledCh    chan string
}

func newNode3UIBackend() *node3UIBackend {
	return &node3UIBackend{
		transfers:   map[string]protocol.FileTransferInfo{},
		cancelledCh: make(chan string, 8),
	}
}

func (b *node3UIBackend) CreateFileTransfer(_ context.Context, sessionID string, req protocol.FileTransferInitRequest) (protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info := protocol.FileTransferInfo{
		ID: fmt.Sprintf("transfer-%d", len(b.transfers)+1), SessionID: sessionID,
		Direction: req.Direction, Path: req.Path, Size: req.Size,
		State: protocol.TransferActive,
	}
	b.transfers[info.ID] = info
	return info, nil
}

func (b *node3UIBackend) ListFileTransfers(_ context.Context, sessionID string) ([]protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]protocol.FileTransferInfo, 0, len(b.transfers))
	for _, info := range b.transfers {
		if info.SessionID == sessionID {
			out = append(out, info)
		}
	}
	return out, nil
}

func (b *node3UIBackend) GetFileTransfer(_ context.Context, _, id string) (protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info, ok := b.transfers[id]
	if !ok {
		return protocol.FileTransferInfo{}, os.ErrNotExist
	}
	return info, nil
}

func (b *node3UIBackend) UploadTransferChunk(_ context.Context, _, id string, offset int64, data []byte) (protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info := b.transfers[id]
	if offset != info.Offset {
		return protocol.FileTransferInfo{}, &client.HTTPError{Status: 409, Body: "offset mismatch"}
	}
	b.uploaded = append(b.uploaded, data...)
	info.Offset += int64(len(data))
	b.transfers[id] = info
	return info, nil
}

func (b *node3UIBackend) CommitFileTransfer(_ context.Context, _, id string, replace bool) (protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.commitReplace = append(b.commitReplace, replace)
	info := b.transfers[id]
	if b.conflict && !replace {
		info.State = protocol.TransferConflict
		info.Error = "file changed on disk: confirm replace"
		b.transfers[id] = info
		return info, &client.HTTPError{Status: 409, Body: info.Error}
	}
	info.State = protocol.TransferCompleted
	info.Offset = info.Size
	b.transfers[id] = info
	return info, nil
}

func (b *node3UIBackend) CancelFileTransfer(_ context.Context, _, id string) (protocol.FileTransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info := b.transfers[id]
	info.State = protocol.TransferCancelled
	b.transfers[id] = info
	b.cancelled++
	select {
	case b.cancelledCh <- id:
	default:
	}
	return info, nil
}

func (b *node3UIBackend) DownloadTransfer(_ context.Context, _, id string, offset int64, dst io.Writer) (int64, error) {
	b.mu.Lock()
	_, ok := b.transfers[id]
	b.mu.Unlock()
	if !ok {
		return 0, os.ErrNotExist
	}
	data := []byte("download bytes")
	if offset > int64(len(data)) {
		return 0, errors.New("offset beyond data")
	}
	n, err := dst.Write(data[offset:])
	return int64(n), err
}

type node3LoopbackControl struct {
	mu     sync.Mutex
	status protocol.LoopbackStatus
	cb     func(protocol.LoopbackStatus)
	done   chan struct{}
	once   sync.Once
}

func (f *node3LoopbackControl) Status() protocol.LoopbackStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}
func (f *node3LoopbackControl) Cancel() {
	f.mu.Lock()
	f.status.State = "stopped"
	st := f.status
	cb := f.cb
	f.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	f.once.Do(func() { close(f.done) })
}
func (f *node3LoopbackControl) Wait() { <-f.done }

func (b *node3UIBackend) StartLoopback(_ context.Context, targetPort int, opts client.LoopbackOptions) (client.LoopbackControl, error) {
	f := &node3LoopbackControl{
		status: protocol.LoopbackStatus{
			ID: "forward-1", TargetPort: targetPort, LocalAddr: "127.0.0.1:42000", State: "active",
		}, cb: opts.OnStatus, done: make(chan struct{}),
	}
	b.mu.Lock()
	b.forwardControl = f
	b.mu.Unlock()
	if opts.OnStatus != nil {
		opts.OnStatus(f.Status())
	}
	return f, nil
}

func TestNode3TransferAndForwardControlsFitNarrowLayout(t *testing.T) {
	backend := newNode3UIBackend()
	app := NewApp()
	app.SetBackend(backend)
	app.started = true
	app.newWorkCtx()
	t.Cleanup(app.Close)
	thread := newThreadView(NewSessionThread(protocol.SessionInfo{ID: "s-ui", Agent: protocol.AgentPi}))
	app.views["s-ui"] = thread
	local := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(local, []byte("transfer payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.SetOnPickUploadFile(func() (string, error) { return local, nil })
	app.SetOnPickDownloadDest(func(string) (string, error) { return filepath.Join(t.TempDir(), "download.bin"), nil })

	tt := newTester(t, func() {
		ui.Column().Style().Children(func() {
			app.transferControls(thread)
			app.portForwardPanel()
		})
	}, 390, 600)
	tt.Frame()
	if !textsHave(tt, "Upload file") || !textsHave(tt, "Loopback port forwards") || !textsHave(tt, "Start forward") {
		t.Fatalf("Node 3 controls missing in narrow layout: %v", tt.Texts())
	}
	click(t, tt, "Upload file")
	tt.Frame()
	backend.mu.Lock()
	if string(backend.uploaded) != "transfer payload" {
		got := string(backend.uploaded)
		backend.mu.Unlock()
		t.Fatalf("uploaded bytes = %q", got)
	}
	var uploaded protocol.FileTransferInfo
	for _, info := range backend.transfers {
		uploaded = info
	}
	backend.mu.Unlock()
	if uploaded.State != protocol.TransferCompleted {
		t.Fatalf("upload state = %+v", uploaded)
	}

	// A conflict remains pending until the visible Replace control is clicked.
	backend.mu.Lock()
	backend.conflict = true
	backend.mu.Unlock()
	if err := os.WriteFile(local, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "Upload file")
	tt.Frame()
	if !textsHave(tt, "File changed; confirm replacement to finish upload.") {
		t.Fatalf("conflict confirmation missing: %v", tt.Texts())
	}
	if err := tt.Click("Replace"); err != nil {
		t.Fatalf("click Replace: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	backend.mu.Lock()
	if len(backend.commitReplace) < 3 || backend.commitReplace[len(backend.commitReplace)-2] || !backend.commitReplace[len(backend.commitReplace)-1] {
		got := append([]bool(nil), backend.commitReplace...)
		backend.mu.Unlock()
		t.Fatalf("replacement confirmations = %v", got)
	}
	backend.mu.Unlock()

	typeInto(t, tt, "Remote port", "8123")
	click(t, tt, "Start forward")
	tt.Frame()
	if !textsHave(tt, "127.0.0.1:42000 → 127.0.0.1:8123") {
		t.Fatalf("forward status missing: %v", tt.Texts())
	}
	click(t, tt, "Stop forward")
	tt.Frame()
	backend.mu.Lock()
	forward := backend.forwardControl
	backend.mu.Unlock()
	if forward == nil || forward.Status().State != "stopped" {
		t.Fatalf("forward was not stopped: %+v", forward)
	}
}

func TestTransferAndForwardLifecycleCleanup(t *testing.T) {
	backend := newNode3UIBackend()
	app := NewApp()
	app.SetBackend(backend)
	forward := &node3LoopbackControl{
		status: protocol.LoopbackStatus{ID: "forward-lifecycle", State: "active"},
		cb:     nil,
		done:   make(chan struct{}),
	}
	app.transferOwners["transfer-lifecycle"] = transferOwner{
		backend: backend, sessionID: "s-ui", transferID: "transfer-lifecycle",
	}
	app.forwardControls[forward.Status().ID] = forward
	app.forwards.Set([]protocol.LoopbackStatus{forward.Status()})

	// stopWork is used for connection-generation resets and App.Close.
	app.stopWork()
	select {
	case id := <-backend.cancelledCh:
		if id != "transfer-lifecycle" {
			t.Fatalf("cancelled transfer = %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("connection reset did not cancel the active transfer")
	}
	if len(app.transferOwners) != 0 || len(app.forwardControls) != 0 || len(app.forwards.Peek()) != 0 {
		t.Fatalf("lifecycle state was not cleared: owners=%d forwards=%d status=%v", len(app.transferOwners), len(app.forwardControls), app.forwards.Peek())
	}
	if forward.Status().State != "stopped" {
		t.Fatalf("connection reset did not stop the forward: %+v", forward.Status())
	}
}

func TestTransferDownloadResumeUsesLocalOffset(t *testing.T) {
	backend := newNode3UIBackend()
	info, err := backend.CreateFileTransfer(context.Background(), "s-ui", protocol.FileTransferInitRequest{
		Direction: protocol.TransferDownload, Path: "source.bin", Size: int64(len("download bytes")),
	})
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "download.bin")
	if err := os.WriteFile(local, []byte("download"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(local)
	if err != nil {
		t.Fatal(err)
	}
	if err := downloadTransferFile(context.Background(), backend, "s-ui", info, local, st.Size(), nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "download bytes" {
		t.Fatalf("resumed download = %q", got)
	}
}

type retryBlockingBackend struct {
	*node3UIBackend
	calls          atomic.Int32
	secondEntered  chan struct{}
	secondCanceled chan struct{}
}

func newRetryBlockingBackend() *retryBlockingBackend {
	return &retryBlockingBackend{
		node3UIBackend: newNode3UIBackend(),
		secondEntered:  make(chan struct{}),
		secondCanceled: make(chan struct{}),
	}
}

func (b *retryBlockingBackend) UploadTransferChunk(ctx context.Context, sessionID, id string, offset int64, data []byte) (protocol.FileTransferInfo, error) {
	if b.calls.Add(1) == 2 {
		close(b.secondEntered)
		<-ctx.Done()
		close(b.secondCanceled)
		return protocol.FileTransferInfo{}, ctx.Err()
	}
	return b.node3UIBackend.UploadTransferChunk(ctx, sessionID, id, offset, data)
}

func TestRetryTransferShowsProgressAndHonorsCancel(t *testing.T) {
	backend := newRetryBlockingBackend()
	app := NewApp()
	app.SetBackend(backend)
	app.SetAsync(true)
	app.started = true
	app.newWorkCtx()
	t.Cleanup(app.Close)
	thread := newThreadView(NewSessionThread(protocol.SessionInfo{ID: "s-retry", Agent: protocol.AgentPi}))
	app.views["s-retry"] = thread
	local := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(local, bytes.Repeat([]byte("a"), 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := backend.CreateFileTransfer(context.Background(), "s-retry", protocol.FileTransferInitRequest{
		Direction: protocol.TransferUpload, Path: "payload.bin", Size: 2 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.transferLocal[info.ID] = local
	thread.Files.Transfers.Set([]protocol.FileTransferInfo{info})
	tt := newTester(t, func() {
		app.ctx = ui.Current()
		app.transferControls(thread)
	}, 390, 600)
	tt.Frame()
	app.retryTransfer(thread, info)
	waitUI(t, tt, func() bool {
		select {
		case <-backend.secondEntered:
			return true
		default:
			return false
		}
	})
	got := thread.Files.Transfers.Peek()
	if len(got) != 1 || got[0].Offset != 1<<20 {
		t.Fatalf("retry progress not reflected in UI: %+v", got)
	}
	if !textsHave(tt, "Cancel transfer") {
		t.Fatalf("retry controls missing: %v", tt.Texts())
	}
	click(t, tt, "Cancel transfer")
	select {
	case <-backend.secondCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("retry upload context was not canceled")
	}
	waitUI(t, tt, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return backend.cancelled == 1
	})
	waitUI(t, tt, func() bool { return len(app.transferCancels) == 0 })
}

func TestRetryTransferCompletesAndReportsErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasFile bool
		wantErr string
	}{
		{name: "completion", hasFile: true},
		{name: "missing local source", wantErr: "local upload source is unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := newNode3UIBackend()
			app := NewApp()
			app.SetBackend(backend)
			app.SetAsync(true)
			app.started = true
			app.newWorkCtx()
			t.Cleanup(app.Close)
			thread := newThreadView(NewSessionThread(protocol.SessionInfo{ID: "s-retry", Agent: protocol.AgentPi}))
			app.views["s-retry"] = thread
			info, err := backend.CreateFileTransfer(context.Background(), "s-retry", protocol.FileTransferInitRequest{
				Direction: protocol.TransferUpload, Path: "payload.bin", Size: 4,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.hasFile {
				local := filepath.Join(t.TempDir(), "payload.bin")
				if err := os.WriteFile(local, []byte("data"), 0o600); err != nil {
					t.Fatal(err)
				}
				app.transferLocal[info.ID] = local
			}
			thread.Files.Transfers.Set([]protocol.FileTransferInfo{info})
			tt := newTester(t, func() {
				app.ctx = ui.Current()
				app.transferControls(thread)
			}, 390, 600)
			tt.Frame()
			app.retryTransfer(thread, info)
			waitUI(t, tt, func() bool {
				if len(app.transferCancels) != 0 {
					return false
				}
				if tc.wantErr != "" {
					return thread.Files.TransferErr.Peek() == tc.wantErr
				}
				if len(app.transferOwners) != 0 {
					return false
				}
				got := thread.Files.Transfers.Peek()
				return len(got) == 1 && got[0].State == protocol.TransferCompleted
			})
			backend.mu.Lock()
			cancelled := backend.cancelled
			backend.mu.Unlock()
			if cancelled != 0 {
				t.Fatalf("completed retry should not remain owned for cancellation: cancelled=%d", cancelled)
			}
		})
	}
}
