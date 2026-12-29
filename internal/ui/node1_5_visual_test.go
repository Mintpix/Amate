package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"testing"
	"time"

	"amate/internal/config"
	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

type nodeShotTransferBackend struct {
	*shotMock
	tb *node3UIBackend
}

func (b *nodeShotTransferBackend) CreateFileTransfer(ctx context.Context, sessionID string, req protocol.FileTransferInitRequest) (protocol.FileTransferInfo, error) {
	return b.tb.CreateFileTransfer(ctx, sessionID, req)
}
func (b *nodeShotTransferBackend) ListFileTransfers(ctx context.Context, sessionID string) ([]protocol.FileTransferInfo, error) {
	return b.tb.ListFileTransfers(ctx, sessionID)
}
func (b *nodeShotTransferBackend) GetFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error) {
	return b.tb.GetFileTransfer(ctx, sessionID, id)
}
func (b *nodeShotTransferBackend) UploadTransferChunk(ctx context.Context, sessionID, id string, offset int64, data []byte) (protocol.FileTransferInfo, error) {
	return b.tb.UploadTransferChunk(ctx, sessionID, id, offset, data)
}
func (b *nodeShotTransferBackend) CommitFileTransfer(ctx context.Context, sessionID, id string, replace bool) (protocol.FileTransferInfo, error) {
	return b.tb.CommitFileTransfer(ctx, sessionID, id, replace)
}
func (b *nodeShotTransferBackend) CancelFileTransfer(ctx context.Context, sessionID, id string) (protocol.FileTransferInfo, error) {
	return b.tb.CancelFileTransfer(ctx, sessionID, id)
}
func (b *nodeShotTransferBackend) DownloadTransfer(ctx context.Context, sessionID, id string, offset int64, dst io.Writer) (int64, error) {
	return b.tb.DownloadTransfer(ctx, sessionID, id, offset, dst)
}

type nodeShotRunBackend struct {
	*nodeShotTransferBackend
	rc *node4RunConfigBackend
}

func (b *nodeShotRunBackend) RunConfigs(ctx context.Context, sessionID string) (protocol.RunConfigsResponse, error) {
	if b.rc == nil {
		return protocol.RunConfigsResponse{}, nil
	}
	return b.rc.RunConfigs(ctx, sessionID)
}
func (b *nodeShotRunBackend) RunConfigRun(ctx context.Context, sessionID string, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error) {
	if b.rc == nil {
		return protocol.RunConfigRunResult{}, nil
	}
	return b.rc.RunConfigRun(ctx, sessionID, req)
}

func nodeShotChatState(t *testing.T, tt *ui.Tester, a *App) {
	t.Helper()
	if a.activeID.Peek() != "s-1" {
		click(t, tt, "Session: pi @ amate — UI polish")
	}
	waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
	th := a.threads["s-1"]
	th.ApplyEvent(protocol.Event{
		Seq: 20, SessionID: "s-1", Type: protocol.EventQueueChanged,
		Queue: &protocol.QueueState{Items: []protocol.QueuedMessage{
			{ID: "q-1", Message: "Also check the narrow phone layout after the sidebar change."},
			{ID: "q-2", Message: "Then run the release checklist."},
		}},
	})
	th.ApplyEvent(protocol.Event{
		Seq: 21, SessionID: "s-1", Type: protocol.EventApprovalRequested,
		Approval: &protocol.ApprovalRequest{
			ID: "form-shot", SessionID: "s-1", Kind: protocol.ApprovalForm,
			Title: "Release details", Message: "Fill in the release targets before continuing.",
			Fields: []protocol.FormField{
				{ID: "name", Prompt: "Release name", Kind: protocol.FormFieldText, Required: true},
				{ID: "count", Prompt: "Build count", Kind: protocol.FormFieldNumber, Required: true},
				{ID: "target", Prompt: "Target", Kind: protocol.FormFieldSelect,
					Options: []string{"staging", "production"}, Required: true},
				{ID: "confirm", Prompt: "Confirm release", Kind: protocol.FormFieldConfirm, Required: true},
			},
		},
	})
	a.syncThreadByID("s-1")
	tt.Frame()
}

func nodeShotScrollPaneToLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	content, ok := tt.Find("Inspector content")
	if !ok {
		t.Fatalf("inspector scroll viewport missing: %v", tt.Texts())
	}
	for range 80 {
		el, found := tt.Find(label)
		if found && el.H > 0 && el.Y >= content.Y-0.5 && el.Y+el.H <= content.Y+content.H+0.5 {
			return
		}
		if found && el.Y < content.Y {
			tt.Scroll(ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2}, 0, -24)
		} else {
			tt.Scroll(ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2}, 0, 24)
		}
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into the inspector viewport", label)
}

func nodeShotPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 160; x++ {
			c := color.RGBA{R: 40, G: 90, B: 150, A: 255}
			if x/20%2 == y/15%2 {
				c = color.RGBA{R: 90, G: 160, B: 220, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func nodeShotOpenPhoneSession(t *testing.T, tt *ui.Tester, label, id string, a *App) {
	t.Helper()
	openPhoneDrawer(t, tt)
	clickPhoneSession(t, tt, label)
	waitUI(t, tt, func() bool { return a.activeID.Peek() == id })
}

func TestRenderNode1To5Shots(t *testing.T) {
	dir := os.Getenv(shotEnv)
	if dir == "" {
		t.Skipf("set %s to render UI screenshots", shotEnv)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}

	// 1) Node 1 desktop chat: queue bar, approval form and handoff bar.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		nodeShotChatState(t, tt, a)
		waitUI(t, tt, func() bool {
			return textsHave(tt, "Queued") && textsHave(tt, "Release details") &&
				textsHave(tt, "Hand off to terminal")
		})
		tt.Frame()
		saveShot(t, tt, dir, "n1-desktop-chat-queue-form.png", 1280, 800)
	}

	// 2) Node 1 narrow chat at 390x600.
	{
		a, _, tt := fullShotSeed(t, 390, 600, true, nil)
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
		nodeShotChatState(t, tt, a)
		waitUI(t, tt, func() bool { return textsHave(tt, "Release details") })
		tt.Frame()
		saveShot(t, tt, dir, "n1-phone-chat-queue-form.png", 390, 600)
	}

	// 2b) Slash command menu on desktop and narrow screens.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		focus(t, tt, "Message")
		tt.Type("/")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Slash commands") })
		saveShot(t, tt, dir, "n1-desktop-chat-slash-menu.png", 1280, 800)
	}
	{
		a, _, tt := fullShotSeed(t, 390, 600, true, nil)
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
		focus(t, tt, "Message")
		tt.Type("/")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Slash commands") })
		saveShot(t, tt, dir, "n1-phone-chat-slash-menu.png", 390, 600)
	}

	// 3) Node 2 terminal: inline graphic strip, soft keys and IME preedit.
	{
		a, _, tt := fullShotSeed(t, 1280, 800, false, nil)
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Terminal")
		waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
		ts := a.terminalWorkspace("s-1").active()
		shotWriteTerminal(t, tt, ts,
			"repo $ go test ./internal/ui\r\nok  \tamate/internal/ui\t0.82s\r\n\r\nrepo $ ")
		seq := "\x1b]1337;File=inline=1:" + nodeShotPNG(t) + "\x1b\\"
		if _, err := ts.Emu.Write([]byte(seq)); err != nil {
			t.Fatal(err)
		}
		ts.Rev.Set(ts.Rev.Peek() + 1)
		ts.Preedit.Set("zhu'ti")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Clear images") && textsHave(tt, "Composition") })
		tt.Frame()
		saveShot(t, tt, dir, "n2-desktop-terminal-ime-graphics.png", 1280, 800)
		click(t, tt, "Terminal actions")
		waitUI(t, tt, func() bool { return textsHave(tt, "Hand off to chat") })
		saveShot(t, tt, dir, "n2-desktop-terminal-actions.png", 1280, 800)
	}

	// 4) Node 2 narrow terminal at 390x600.
	{
		a, _, tt := fullShotSeed(t, 390, 600, true, nil)
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
		click(t, tt, "Terminal")
		waitUI(t, tt, func() bool { return textsHave(tt, "Pi") })
		ts := a.terminalWorkspace("s-1").active()
		shotWriteTerminal(t, tt, ts, "repo $ go test ./internal/ui\r\nok  \tamate/internal/ui\t0.82s\r\n\r\nrepo $ ")
		ts.Preedit.Set("zhong")
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Composition") })
		tt.Frame()
		saveShot(t, tt, dir, "n2-phone-terminal-ime.png", 390, 600)
	}

	// 5) Node 3 Files: transfer rows and port forwards.
	{
		a, m, tt := fullShotSeed(t, 1280, 800, false, nil)
		tb := newNode3UIBackend()
		tb.transfers["tr-1"] = protocol.FileTransferInfo{
			ID: "tr-1", SessionID: "s-1", Direction: protocol.TransferUpload,
			Path: "assets/release.tar.gz", Size: 4 << 20, Offset: 1 << 20, State: protocol.TransferActive,
		}
		tb.transfers["tr-2"] = protocol.FileTransferInfo{
			ID: "tr-2", SessionID: "s-1", Direction: protocol.TransferDownload,
			Path: "build/notes.txt", Size: 1024, Offset: 1024, State: protocol.TransferConflict,
		}
		a.SetBackend(&nodeShotRunBackend{nodeShotTransferBackend: &nodeShotTransferBackend{shotMock: m, tb: tb}})
		a.SetOnPickUploadFile(func() (string, error) { return "/tmp/release.tar.gz", nil })
		fc := &node3LoopbackControl{
			status: protocol.LoopbackStatus{ID: "fwd-1", TargetPort: 5432, LocalAddr: "127.0.0.1:42000", State: "active"},
			done:   make(chan struct{}),
		}
		a.forwards.Set([]protocol.LoopbackStatus{fc.Status()})
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "assets/release.tar.gz") && textsHave(tt, "Port forwards") })
		tt.Frame()
		saveShot(t, tt, dir, "n3-desktop-files-transfers.png", 1280, 800)
		click(t, tt, "Port forwards")
		waitUI(t, tt, func() bool { return textsHave(tt, "Loopback port forwards") })
		tt.Frame()
		saveShot(t, tt, dir, "n3-desktop-files-transfers-forwards.png", 1280, 800)
	}

	// 6) Node 3 narrow Files sheet at 390x600.
	{
		a, m, tt := fullShotSeed(t, 390, 600, true, nil)
		tb := newNode3UIBackend()
		tb.transfers["tr-1"] = protocol.FileTransferInfo{
			ID: "tr-1", SessionID: "s-1", Direction: protocol.TransferUpload,
			Path: "assets/release.tar.gz", Size: 4 << 20, Offset: 1 << 20, State: protocol.TransferActive,
		}
		a.SetBackend(&nodeShotRunBackend{nodeShotTransferBackend: &nodeShotTransferBackend{shotMock: m, tb: tb}})
		a.SetOnPickUploadFile(func() (string, error) { return "/tmp/release.tar.gz", nil })
		a.forwards.Set([]protocol.LoopbackStatus{{ID: "fwd-1", TargetPort: 5432, LocalAddr: "127.0.0.1:42000", State: "active"}})
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
		click(t, tt, "Inspector")
		waitUI(t, tt, func() bool {
			tt.Advance(100 * time.Millisecond)
			_, ok := tt.Find("Files")
			return ok
		})
		click(t, tt, "Files")
		waitUI(t, tt, func() bool { return textsHave(tt, "assets/release.tar.gz") && textsHave(tt, "Port forwards") })
		tt.Frame()
		saveShot(t, tt, dir, "n3-phone-files-transfers.png", 390, 600)
		nodeShotScrollPaneToLabel(t, tt, "Port forwards")
		click(t, tt, "Port forwards")
		waitUI(t, tt, func() bool { return textsHave(tt, "Loopback port forwards") })
		tt.Frame()
		saveShot(t, tt, dir, "n3-phone-files-transfers-forwards.png", 390, 600)
	}

	// 7) Node 4 Git: run configs and flattened history graph.
	{
		a, m, tt := fullShotSeed(t, 1280, 800, false, nil)
		rc := &node4RunConfigBackend{configs: []protocol.RunConfig{
			{ID: "build", Name: "Build", Source: "repo", Command: "go test ./...", Cwd: ".", TimeoutSeconds: 120, Fingerprint: "fp-build"},
			{ID: "serve", Name: "Serve", Source: "local", Command: "go run .", Cwd: ".", TimeoutSeconds: 0, Fingerprint: "fp-serve", Trusted: true},
		}}
		a.SetBackend(&nodeShotRunBackend{nodeShotTransferBackend: &nodeShotTransferBackend{shotMock: m, tb: newNode3UIBackend()}, rc: rc})
		commits := make([]protocol.GitLogEntry, 35)
		for i := range commits {
			parents := []string{}
			if i+1 < len(commits) {
				parents = []string{commits[i+1].Hash}
			}
			subj := "Polish UI layout"
			if i == 0 {
				subj = "Merge branch 'ui-polish'"
				parents = []string{commits[1].Hash, commits[2].Hash}
			}
			if i == 2 {
				parents = []string{commits[3].Hash}
			}
			refs := []string{}
			if i == 0 {
				refs = []string{"main"}
			}
			commits[i] = protocol.GitLogEntry{
				Hash: "c" + string(rune('a'+i%26)) + string(rune('0'+i/26)), ShortHash: "c" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
				Parents: parents, Subject: subj, Author: "mp", Refs: refs,
				Date: time.Date(2026, 12, 29-i/24, 12-i%24, 0, 0, 0, time.UTC),
			}
		}
		m.mu.Lock()
		m.gitLog = protocol.GitLogResponse{IsRepo: true, Commits: commits}
		m.mu.Unlock()
		click(t, tt, "Session: pi @ amate — UI polish")
		waitUI(t, tt, func() bool { return a.activeID.Peek() == "s-1" })
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "Run configurations") && textsHave(tt, "Run Build") })
		click(t, tt, "History")
		waitUI(t, tt, func() bool { return textsHave(tt, "Load more commits") })
		tt.Frame()
		saveShot(t, tt, dir, "n4-desktop-git-runconfigs-history.png", 1280, 800)
	}

	// 8) Node 4 narrow Git history in the phone sheet.
	{
		a, m, tt := fullShotSeed(t, 390, 600, true, nil)
		commits := []protocol.GitLogEntry{
			{Hash: "c3", ShortHash: "c3", Parents: []string{"c2", "s1"}, Subject: "Merge branch ui", Author: "mp", Refs: []string{"main"}, Date: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)},
			{Hash: "c2", ShortHash: "c2", Parents: []string{"c1"}, Subject: "Polish composer", Author: "mp", Date: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)},
			{Hash: "s1", ShortHash: "s1", Parents: []string{"c1"}, Subject: "Fix inspector", Author: "mp", Date: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)},
			{Hash: "c1", ShortHash: "c1", Subject: "Initial commit", Author: "mp", Date: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)},
		}
		m.mu.Lock()
		m.gitLog = protocol.GitLogResponse{IsRepo: true, Commits: commits}
		m.mu.Unlock()
		nodeShotOpenPhoneSession(t, tt, "Session: pi @ amate — UI polish", "s-1", a)
		click(t, tt, "Inspector")
		waitUI(t, tt, func() bool {
			tt.Advance(100 * time.Millisecond)
			_, ok := tt.Find("Git")
			return ok
		})
		click(t, tt, "Git")
		waitUI(t, tt, func() bool { return textsHave(tt, "History") })
		click(t, tt, "History")
		waitUI(t, tt, func() bool { return textsHave(tt, "c3 Merge branch ui") })
		tt.Frame()
		saveShot(t, tt, dir, "n4-phone-git-history.png", 390, 600)
	}

	// 9) Node 5 Connections settings on desktop with proxy, SSH and protection.
	{
		a, m, tt := fullShotSeed(t, 1280, 800, false, nil)
		store := a.cfg()
		_ = store.AddSSHHost(config.SSHHostRecord{Alias: "devbox", HostName: "192.168.1.40", User: "mp", Port: "22", Source: "~/.ssh/config"})
		_ = store.AddSSHHost(config.SSHHostRecord{Alias: "build", HostName: "build.lan", User: "ci", Port: "2222", Source: "~/.ssh/config"})
		a.SetSSHConfigDiscovery(func() ([]SSHHostCandidate, error) { return nil, nil })
		a.loadNode5Settings(store)
		a.proxyModeSel.Set(2)
		a.proxyURLIn.Set("socks5://127.0.0.1:1080")
		_ = m
		click(t, tt, "Settings")
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		tt.Frame()
		saveShot(t, tt, dir, "n5-desktop-settings-connections.png", 1280, 800)
		scrollSettingsToLabel(t, tt, "Fill connection form for devbox")
		waitUI(t, tt, func() bool { return textsHave(tt, "Fill connection form for devbox") })
		tt.Frame()
		saveShot(t, tt, dir, "n5-desktop-settings-ssh.png", 1280, 800)
		scrollSettingsToLabel(t, tt, "Hide content when the app is in the background")
		tt.Frame()
		saveShot(t, tt, dir, "n5-desktop-settings-device.png", 1280, 800)
	}

	// 10) Node 5 narrow Connections page at 390x600.
	{
		a, _, tt := fullShotSeed(t, 390, 600, true, nil)
		store := a.cfg()
		_ = store.AddSSHHost(config.SSHHostRecord{Alias: "devbox", HostName: "192.168.1.40", User: "mp", Port: "22", Source: "~/.ssh/config"})
		a.SetSSHConfigDiscovery(func() ([]SSHHostCandidate, error) { return nil, nil })
		a.loadNode5Settings(store)
		openPhoneDrawer(t, tt)
		click(t, tt, "Settings")
		for range 4 {
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
		}
		waitUI(t, tt, func() bool { return textsHave(tt, "Connections") })
		scrollSettingsToLabel(t, tt, "Save proxy")
		tt.Frame()
		saveShot(t, tt, dir, "n5-phone-settings-proxy.png", 390, 600)
		scrollSettingsToLabel(t, tt, "Hide content when the app is in the background")
		tt.Frame()
		saveShot(t, tt, dir, "n5-phone-settings-device.png", 390, 600)
	}

	// 11) Node 5 mobile privacy curtain.
	{
		store := config.OpenPath(t.TempDir() + "/config.json")
		if err := store.SetAppLockEnabled(true); err != nil {
			t.Fatal(err)
		}
		m := newMock()
		m.sessions = []protocol.SessionInfo{{ID: "s-1", Name: "Repo", Agent: protocol.AgentPi, Cwd: "/repo", Status: protocol.StatusIdle}}
		a := NewApp()
		a.SetConfigStore(store)
		a.SetAppLockController(&node5Lock{available: true})
		a.SetEndpoint("http://127.0.0.1:7777", "tok")
		a.SetBackend(m)
		a.newWorkCtx()
		t.Cleanup(a.Close)
		tt := newTester(t, a.View, 390, 600)
		tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true})
		tt.Frame()
		waitUI(t, tt, func() bool { return textsHave(tt, "Amate is locked") })
		tt.Frame()
		saveShot(t, tt, dir, "n5-phone-app-lock-curtain.png", 390, 600)
	}
}
