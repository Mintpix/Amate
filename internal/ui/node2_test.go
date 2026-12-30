package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
	"amate/internal/termemu"

	"github.com/egoist/mygo/ui"
)

const testTinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestImageCacheLRUAndByteEviction(t *testing.T) {
	c := newImageCache(2, 100)
	bm := &ui.Bitmap{}
	c.put("a", bm, 40)
	c.put("b", bm, 40)
	if c.get("a") == nil {
		t.Fatal("a missing")
	}
	c.put("c", bm, 40) // evicts least-recent b
	if c.get("b") != nil {
		t.Fatal("b should have been evicted")
	}
	if c.get("a") == nil || c.get("c") == nil {
		t.Fatal("recent entries evicted")
	}
	if n, b := c.stats(); n != 2 || b != 80 {
		t.Fatalf("stats = %d/%d, want 2/80", n, b)
	}
	c.put("huge", bm, 200) // larger than budget: not stored
	if n, _ := c.stats(); n != 2 {
		t.Fatalf("oversized entry stored: %d", n)
	}
	if c.put("huge2", bm, 200) {
		t.Fatal("oversized put reported stored")
	}
	c2 := newImageCache(10, 100)
	c2.put("big", bm, 80)
	c2.put("small", bm, 30) // byte eviction drops big
	if c2.get("big") != nil || c2.get("small") == nil {
		t.Fatal("byte eviction failed")
	}
	c2.clear()
	if n, b := c2.stats(); n != 0 || b != 0 {
		t.Fatalf("clear stats = %d/%d", n, b)
	}
}

type gatedImageBackend struct {
	*mockBackend
	mu       sync.Mutex
	active   int
	max      int
	started  chan string
	gate     chan struct{}
	blockCtx bool
	raw      []byte
	err      error
}

func newGatedImageBackend(t *testing.T) *gatedImageBackend {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(testTinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	return &gatedImageBackend{
		mockBackend: newMock(),
		started:     make(chan string, 32),
		gate:        make(chan struct{}),
		raw:         raw,
	}
}

func (b *gatedImageBackend) GetImage(ctx context.Context, id, imageID string) ([]byte, string, error) {
	b.mu.Lock()
	b.active++
	if b.active > b.max {
		b.max = b.active
	}
	b.mu.Unlock()
	b.started <- imageID
	defer func() {
		b.mu.Lock()
		b.active--
		b.mu.Unlock()
	}()
	if b.blockCtx {
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	select {
	case <-b.gate:
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	b.mu.Lock()
	raw, err := b.raw, b.err
	b.mu.Unlock()
	if err != nil {
		return nil, "", err
	}
	return raw, "image/png", nil
}

func newImageFetchApp(t *testing.T, b Backend) (*App, *ui.Tester) {
	t.Helper()
	a := NewApp()
	a.SetBackend(b)
	a.SetAsync(true)
	a.connGen = 1
	a.newWorkCtx()
	tt := newTester(t, a.View, 640, 480)
	tt.Frame()
	t.Cleanup(a.Close)
	return a, tt
}

func TestImageFetchConcurrencyCapAndCancellation(t *testing.T) {
	b := newGatedImageBackend(t)
	a, tt := newImageFetchApp(t, b)
	for i := 0; i < 6; i++ {
		a.ensureImage("s-1", protocol.ImageAttachment{ID: "im-" + string(rune('a'+i))})
	}
	deadline := time.After(3 * time.Second)
	for started := 0; started < imageMaxConcurrentFetches; started++ {
		select {
		case <-b.started:
		case <-deadline:
			t.Fatalf("only %d fetches started", started)
		}
	}
	select {
	case id := <-b.started:
		t.Fatalf("fetch %s exceeded concurrency cap", id)
	case <-time.After(80 * time.Millisecond):
	}
	b.mu.Lock()
	maxSeen := b.max
	b.mu.Unlock()
	if maxSeen > imageMaxConcurrentFetches {
		t.Fatalf("max concurrent = %d, cap = %d", maxSeen, imageMaxConcurrentFetches)
	}
	close(b.gate)
	waitUI(t, tt, func() bool {
		total := 0
		for i := 0; i < 6; i++ {
			total += len(a.imageCache.order)
		}
		return len(a.imageCache.order) == 6
	})
	done := make(chan struct{})
	go func() { a.imageWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("image fetch goroutines leaked after completion")
	}

	// Reconnect-style cancellation while fetches are blocked on ctx.
	b2 := newGatedImageBackend(t)
	b2.blockCtx = true
	a2, tt2 := newImageFetchApp(t, b2)
	for i := 0; i < 5; i++ {
		a2.ensureImage("s-1", protocol.ImageAttachment{ID: "blocked-" + string(rune('a'+i))})
	}
	tt2.Frame()
	time.Sleep(30 * time.Millisecond)
	a2.newWorkCtx()
	done2 := make(chan struct{})
	go func() { a2.imageWG.Wait(); close(done2) }()
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled image goroutines leaked")
	}
	if len(a2.imageLoading) != 0 || len(a2.imageInflight) != 0 {
		t.Fatalf("stale image maps after cancel: loading=%d inflight=%d", len(a2.imageLoading), len(a2.imageInflight))
	}
}

func TestStagePickedImageNormalizationAndRetryError(t *testing.T) {
	a := NewApp()
	if err := a.StagePickedImage(PickedImage{Name: "../photo.jpg", MimeType: "", Data: testTinyPNG}); err != nil {
		t.Fatal(err)
	}
	got := a.pendingImages.Peek()
	if len(got) != 1 || got[0].Name != "photo.png" || got[0].MimeType != "image/png" {
		t.Fatalf("staged = %+v", got)
	}
	if err := a.StagePickedImage(PickedImage{Name: "x.png", MimeType: "image/jpeg", Data: testTinyPNG}); err == nil {
		t.Fatal("mismatched declared mime accepted")
	}
	if err := a.StagePickedImage(PickedImage{Name: "x.png", MimeType: "image/png", Data: "not-base64"}); err == nil {
		t.Fatal("bad base64 accepted")
	}
	raw, _ := base64.StdEncoding.DecodeString(testTinyPNG)
	if err := a.StagePickedImage(PickedImage{Name: "x.png", MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(raw[:len(raw)-6])}); err == nil {
		t.Fatal("truncated PNG accepted")
	}
	if len(a.pendingImages.Peek()) != 1 {
		t.Fatal("invalid image changed pending attachments")
	}
	if err := validatePickedDims(6000, 6000); err == nil {
		t.Fatal("6000x6000 image exceeded pixel cap but passed")
	}
	if err := validatePickedDims(100, 100); err != nil {
		t.Fatalf("valid dimensions rejected: %v", err)
	}

	// Failed fetch appears as retryable error and succeeds after retry.
	b := newGatedImageBackend(t)
	b.err = errors.New("boom")
	a2, tt := newImageFetchApp(t, b)
	close(b.gate)
	a2.ensureImage("s-1", protocol.ImageAttachment{ID: "retry-me"})
	waitUI(t, tt, func() bool {
		key := imageKey("s-1", protocol.ImageAttachment{ID: "retry-me"})
		return a2.imageErr[key]
	})
	b.mu.Lock()
	b.err = nil
	b.mu.Unlock()
	a2.retryImage("s-1", protocol.ImageAttachment{ID: "retry-me"})
	waitUI(t, tt, func() bool {
		key := imageKey("s-1", protocol.ImageAttachment{ID: "retry-me"})
		return a2.imageCache.get(key) != nil
	})

	// A decoded bitmap over the cache byte budget becomes a retryable error,
	// never a permanent loading placeholder.
	b3 := newGatedImageBackend(t)
	a3, tt3 := newImageFetchApp(t, b3)
	close(b3.gate)
	a3.imageCache = newImageCache(4, 1)
	a3.ensureImage("s-1", protocol.ImageAttachment{ID: "huge-bitmap"})
	waitUI(t, tt3, func() bool {
		key := imageKey("s-1", protocol.ImageAttachment{ID: "huge-bitmap"})
		return a3.imageErr[key] && !a3.imageLoading[key]
	})
}

func newPureTerminalHarness(t *testing.T) (*App, *mockBackend, *ui.Tester, *TerminalViewState) {
	t.Helper()
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	ts := &TerminalViewState{
		Key:        "terminal:t-pure",
		TerminalID: "t-pure",
		SessionID:  "s-1",
		Emu:        termemu.New(20, 4),
		InputLine:  ui.NewSignal(""),
		Err:        ui.NewSignal(""),
		Alive:      ui.NewSignal(true),
		Rev:        ui.NewSignal(0),
		Copied:     ui.NewSignal(false),
		Preedit:    ui.NewSignal(""),
		CtrlSticky: ui.NewSignal(false),
		Selection:  ui.NewSignal(""),
		FindOpen:   ui.NewSignal(false),
		FindQuery:  ui.NewSignal(""),
		FindStatus: ui.NewSignal(""),
		Scroll:     ui.NewScrollState(),
		Cols:       20,
		Rows:       4,
	}
	tt := newTester(t, func() { a.ctx = ui.Current(); a.renderPureTerminal(ts) }, 640, 480)
	tt.Frame()
	t.Cleanup(a.Close)
	return a, m, tt, ts
}

func TestTerminalIMEPreeditCommitCancelAndNoPTYWrite(t *testing.T) {
	a, m, tt, ts := newPureTerminalHarness(t)
	focus(t, tt, "Terminal input")
	c := tt.TextInputState().Client
	if c == nil {
		t.Fatal("no text input client")
	}
	c.SetMarkedText(nil, "zhu'ti", ui.TextInputRange{Start: 6, End: 6})
	if got := ts.Preedit.Peek(); got != "zhu'ti" {
		t.Fatalf("preedit = %q", got)
	}
	m.mu.Lock()
	writes := len(m.termInputs["t-pure"]) + len(m.ptyInputs["s-1"])
	m.mu.Unlock()
	if writes != 0 {
		t.Fatalf("composition wrote %d PTY inputs", writes)
	}
	c.ReplaceText(nil, "主题")
	c.UnmarkText()
	tt.Frame()
	if got := ts.Preedit.Peek(); got != "" {
		t.Fatalf("preedit after commit = %q", got)
	}
	if got := ts.InputLine.Peek(); got != "主题" {
		t.Fatalf("committed input line = %q", got)
	}
	// Cancel path: composing then Escape clears pre-edit without PTY input.
	focus(t, tt, "Terminal input")
	c.SetMarkedText(nil, "zhong", ui.TextInputRange{Start: 5, End: 5})
	if got := ts.Preedit.Peek(); got != "zhong" {
		t.Fatalf("second preedit = %q", got)
	}
	tt.Key(ui.Ctrl, ui.KeyEscape)
	tt.Frame()
	if got := ts.Preedit.Peek(); got != "" {
		t.Fatalf("preedit after cancel = %q", got)
	}
	m.mu.Lock()
	writes = len(m.termInputs["t-pure"]) + len(m.ptyInputs["s-1"])
	m.mu.Unlock()
	if writes != 0 {
		t.Fatalf("cancel wrote %d PTY inputs", writes)
	}
	// Real IME cancellation: an empty composition ends pre-edit without
	// touching the input line or PTY.
	c.SetMarkedText(nil, "zhong", ui.TextInputRange{Start: 5, End: 5})
	tt.Compose("zhong", 5)
	if ts.Preedit.Peek() == "" {
		t.Fatal("preedit not active before empty composition")
	}
	tt.Compose("", 0)
	if got := ts.Preedit.Peek(); got != "" {
		t.Fatalf("preedit after empty composition = %q", got)
	}
	if ts.InputLine.Peek() != "主题" {
		t.Fatalf("empty composition changed input = %q", ts.InputLine.Peek())
	}
	// Cancel-composition button clears pre-edit locally.
	tt.Compose("abc", 3)
	tt.Frame()
	if ts.Preedit.Peek() != "abc" {
		t.Fatalf("preedit before button = %q", ts.Preedit.Peek())
	}
	click(t, tt, "Cancel composition")
	tt.Frame()
	if got := ts.Preedit.Peek(); got != "" {
		t.Fatalf("preedit after cancel button = %q", got)
	}
	if ts.InputLine.Peek() != "主题" {
		t.Fatalf("cancel button changed input = %q", ts.InputLine.Peek())
	}
	m.mu.Lock()
	writes = len(m.termInputs["t-pure"]) + len(m.ptyInputs["s-1"])
	m.mu.Unlock()
	if writes != 0 {
		t.Fatalf("composition cancel wrote %d PTY inputs", writes)
	}
	// Committed line still sends on submit.
	ts.InputLine.Set("ls")
	a.sendTerminalText(ts)
	m.mu.Lock()
	inputs := append([]protocol.TerminalInputRequest(nil), m.termInputs["t-pure"]...)
	m.mu.Unlock()
	if len(inputs) != 1 {
		t.Fatalf("inputs = %d", len(inputs))
	}
	raw, _ := base64.StdEncoding.DecodeString(inputs[0].Data)
	if string(raw) != "ls\r" {
		t.Fatalf("sent = %q", raw)
	}
	_ = a
}

func TestAppComposerIMERegression(t *testing.T) {
	a, m := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	focus(t, tt, "Message")
	tt.Compose("nihao", 5)
	if got := a.composer.Peek(); got != "" {
		t.Fatalf("composition leaked into composer: %q", got)
	}
	c := tt.TextInputState().Client
	if c == nil {
		t.Fatal("no text input client for composer")
	}
	c.SetMarkedText(nil, "nihao", ui.TextInputRange{Start: 5, End: 5})
	c.ReplaceText(nil, "你好")
	c.UnmarkText()
	tt.Frame()
	if got := a.composer.Peek(); got != "你好" {
		t.Fatalf("committed composer = %q", got)
	}
	if len(m.prompts) != 0 {
		t.Fatalf("composition sent early: %+v", m.prompts)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(m.prompts) != 1 || !strings.HasSuffix(m.prompts[0], "你好") {
		t.Fatalf("committed send = %+v", m.prompts)
	}
}

func TestTerminalSoftKeysCtrlToggleSelectionAndGraphics(t *testing.T) {
	_, m, tt, ts := newPureTerminalHarness(t)
	click(t, tt, "PgUp")
	click(t, tt, "Ctrl")
	if !ts.CtrlSticky.Peek() {
		t.Fatal("Ctrl sticky not enabled")
	}
	ts.InputLine.Set("c")
	tt.Frame()
	click(t, tt, "Send")
	tt.Frame()
	if ts.CtrlSticky.Peek() {
		t.Fatal("Ctrl sticky not cleared after send")
	}
	m.mu.Lock()
	reqs := append([]protocol.TerminalInputRequest(nil), m.termInputs["t-pure"]...)
	m.mu.Unlock()
	if len(reqs) < 2 {
		t.Fatalf("soft key inputs = %d", len(reqs))
	}
	var all string
	for _, req := range reqs {
		raw, _ := base64.StdEncoding.DecodeString(req.Data)
		all += string(raw)
	}
	if !strings.Contains(all, "\x1b[5~") || !strings.Contains(all, "\x03") {
		t.Fatalf("soft key bytes = %q", all)
	}
}

func TestTerminalSelectionAndGraphicsRendering(t *testing.T) {
	a, m, tt, ts := newPureTerminalHarness(t)
	_, _ = ts.Emu.Write([]byte("hello world\r\n"))
	ts.Rev.Set(ts.Rev.Peek() + 1)
	tt.Frame()
	charW := a.codeFontDIP() * 0.62
	lineH := a.codeFontDIP() * 1.45
	a.observeTerminalPointer(ts, ui.InputEvent{
		Kind: ui.InputPointerDown, Button: 0, X: 6 + 0.5*charW, Y: 6 + 0.5*lineH,
	})
	a.observeTerminalPointer(ts, ui.InputEvent{
		Kind: ui.InputPointerUp, Button: 0, X: 6 + 4.5*charW, Y: 6 + 0.5*lineH,
	})
	if got := ts.Selection.Peek(); got != "hello" {
		t.Fatalf("selection = %q", got)
	}
	if got := tt.Clipboard(); got != "hello" {
		t.Fatalf("clipboard = %q", got)
	}

	// Mouse tracking mode forwards SGR reports instead of copying selection.
	_, _ = ts.Emu.Write([]byte("\x1b[?1000h\x1b[?1006h"))
	tt.SetClipboard("")
	ts.Selection.Set("")
	pt := ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 6 + 2.5*charW, Y: 6 + 0.5*lineH}
	a.observeTerminalPointer(ts, pt)
	pt.Kind = ui.InputPointerUp
	a.observeTerminalPointer(ts, pt)
	m.mu.Lock()
	reqs := append([]protocol.TerminalInputRequest(nil), m.termInputs["t-pure"]...)
	m.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("mouse reports = %d, want 2", len(reqs))
	}
	press, _ := base64.StdEncoding.DecodeString(reqs[0].Data)
	release, _ := base64.StdEncoding.DecodeString(reqs[1].Data)
	if string(press) != "\x1b[<0;3;1M" || string(release) != "\x1b[<0;3;1m" {
		t.Fatalf("mouse reports = %q / %q", press, release)
	}
	if ts.Selection.Peek() != "" || tt.Clipboard() != "" {
		t.Fatal("mouse mode also copied a selection")
	}
	_, _ = ts.Emu.Write([]byte("\x1b[?1000l\x1b[?1006l"))
	a.observeTerminalPointer(ts, ui.InputEvent{
		Kind: ui.InputPointerDown, Button: 0, X: 6 + 0.5*charW, Y: 6 + 0.5*lineH,
	})
	a.observeTerminalPointer(ts, ui.InputEvent{
		Kind: ui.InputPointerUp, Button: 0, X: 6 + 4.5*charW, Y: 6 + 0.5*lineH,
	})
	if got := tt.Clipboard(); got != "hello" {
		t.Fatalf("selection copy after mouse mode off = %q", got)
	}

	raw, _ := base64.StdEncoding.DecodeString(testTinyPNG)
	seq := "\x1b]1337;File=inline=1:" + base64.StdEncoding.EncodeToString(raw) + "\x1b\\"
	_, _ = ts.Emu.Write([]byte(seq))
	ts.Rev.Set(ts.Rev.Peek() + 1)
	tt.Frame()
	if got := len(ts.Emu.Graphics()); got != 1 {
		t.Fatalf("graphics = %d", got)
	}
	find(t, tt, "Clear images")
	click(t, tt, "Clear images")
	tt.Frame()
	if got := len(ts.Emu.Graphics()); got != 0 {
		t.Fatalf("graphics after clear = %d", got)
	}
}

func TestHandoffTerminalToChatSuccessAndFailureRollback(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	sid := "s-handoff"
	a.threads[sid] = &SessionThread{Info: protocol.SessionInfo{ID: sid, Cwd: "/repo", Agent: protocol.AgentAgy}}
	a.activeID.Set(sid)
	a.composer.Set("existing draft")
	img := protocol.ImageAttachment{ID: "img-1", Name: "a.png", MimeType: "image/png"}
	a.pendingImages.Set([]protocol.ImageAttachment{img})
	ws := a.terminalWorkspace(sid)
	ws.Mode.Set(1)
	ts := &TerminalViewState{
		Key: "terminal:t-1", TerminalID: "t-1", SessionID: sid, Cwd: "/repo",
		Emu: termemu.New(20, 4), InputLine: ui.NewSignal(""), Err: ui.NewSignal(""),
		Alive: ui.NewSignal(true), Rev: ui.NewSignal(0), Copied: ui.NewSignal(false),
		Cols: 20, Rows: 4,
	}
	ws.Tabs.Set([]*TerminalViewState{ts})
	ws.Active.Set(ts.Key)
	_, _ = ts.Emu.Write([]byte("$ go test ./...\r\nok  amate\r\n"))

	a.HandOffToChat(sid)
	if phase, _ := a.HandoffPhase(); phase != "" {
		t.Fatalf("phase after success = %q", phase)
	}
	if ws.Mode.Peek() != 0 {
		t.Fatalf("mode after handoff = %d", ws.Mode.Peek())
	}
	draft := a.composer.Peek()
	if !strings.Contains(draft, "existing draft") || !strings.Contains(draft, "go test") || !strings.Contains(draft, "/repo") {
		t.Fatalf("handoff draft = %q", draft)
	}
	if len(a.pendingImages.Peek()) != 1 || a.pendingImages.Peek()[0].ID != "img-1" {
		t.Fatalf("pending images changed: %+v", a.pendingImages.Peek())
	}
	if len(m.prompts) != 0 {
		t.Fatalf("handoff auto-sent prompts: %v", m.prompts)
	}

	// Failure rollback: empty terminal output fails and preserves prior state.
	ts.Emu = termemu.New(20, 4)
	ws.Mode.Set(1)
	a.activeID.Set(sid)
	a.composer.Set("draft two")
	a.pendingImages.Set([]protocol.ImageAttachment{img})
	a.HandOffToChat(sid)
	if phase, dir := a.HandoffPhase(); phase != "failed" || dir != HandoffToChat {
		t.Fatalf("failed phase = %q/%q", phase, dir)
	}
	if ws.Mode.Peek() != 1 || a.composer.Peek() != "draft two" || len(a.pendingImages.Peek()) != 1 || a.activeID.Peek() != sid {
		t.Fatalf("rollback state mode=%d composer=%q images=%d active=%q",
			ws.Mode.Peek(), a.composer.Peek(), len(a.pendingImages.Peek()), a.activeID.Peek())
	}
	a.DismissHandoffError()
	if phase, _ := a.HandoffPhase(); phase != "" {
		t.Fatalf("dismiss phase = %q", phase)
	}
}

func TestHandoffChatToTerminalSuccessCancelAndFailure(t *testing.T) {
	a := NewApp()
	m := newMock()
	a.SetBackend(m)
	a.connGen = 1
	a.newWorkCtx()
	sid := "s-handoff2"
	a.threads[sid] = &SessionThread{Info: protocol.SessionInfo{ID: sid, Cwd: "/repo", Agent: protocol.AgentAgy}}
	a.activeID.Set(sid)
	a.composer.Set("keep draft")
	img := protocol.ImageAttachment{ID: "img-2", Name: "b.png", MimeType: "image/png"}
	a.pendingImages.Set([]protocol.ImageAttachment{img})

	// Success attaches the shared agent PTY and keeps the independent shell path available.
	a.HandOffToTerminal(sid)
	ws := a.terminalWorkspace(sid)
	if ws.Mode.Peek() != 1 {
		t.Fatalf("mode = %d", ws.Mode.Peek())
	}
	if len(ws.Tabs.Peek()) != 1 || ws.Tabs.Peek()[0].Key != termKeySession(sid) || len(m.createTerms) != 0 {
		t.Fatalf("tabs=%+v creates=%d", ws.Tabs.Peek(), len(m.createTerms))
	}
	if a.composer.Peek() != "keep draft" || len(a.pendingImages.Peek()) != 1 {
		t.Fatal("successful handoff lost draft or images")
	}

	// Failure rollback restores mode, active terminal, draft, images.
	ws.Mode.Set(0)
	ws.Active.Set("")
	ws.Tabs.Set(nil)
	a.composer.Set("draft before fail")
	a.handoffPrepare = func(context.Context, handoffRequest) (handoffPlan, error) {
		return handoffPlan{}, errors.New("terminal denied")
	}
	a.HandOffToTerminal(sid)
	if phase, _ := a.HandoffPhase(); phase != "failed" {
		t.Fatalf("phase = %q", phase)
	}
	if ws.Mode.Peek() != 0 || a.composer.Peek() != "draft before fail" ||
		len(a.pendingImages.Peek()) != 1 || a.activeID.Peek() != sid {
		t.Fatalf("rollback failed: mode=%d composer=%q images=%d active=%q",
			ws.Mode.Peek(), a.composer.Peek(), len(a.pendingImages.Peek()), a.activeID.Peek())
	}
	a.DismissHandoffError()

	// Cancellation while negotiating restores snapshot and stops goroutine.
	a.SetAsync(true)
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	a.handoffPrepare = func(ctx context.Context, req handoffRequest) (handoffPlan, error) {
		close(entered)
		defer close(done)
		<-ctx.Done()
		return handoffPlan{}, ctx.Err()
	}
	a.HandOffToTerminal(sid)
	<-entered
	if phase, _ := a.HandoffPhase(); phase != "negotiating" {
		t.Fatalf("phase = %q", phase)
	}
	// Simulate edits during negotiation that must be reverted on cancel.
	a.composer.Set("changed mid-flight")
	ws.Mode.Set(1)
	a.pendingImages.Set(nil)
	a.CancelHandoff()
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled handoff goroutine did not exit")
	}
	if ws.Mode.Peek() != 0 || a.composer.Peek() != "draft before fail" ||
		len(a.pendingImages.Peek()) != 1 || a.activeID.Peek() != sid {
		t.Fatalf("cancel rollback failed: mode=%d composer=%q images=%d active=%q",
			ws.Mode.Peek(), a.composer.Peek(), len(a.pendingImages.Peek()), a.activeID.Peek())
	}
	if phase, _ := a.HandoffPhase(); phase != "" {
		t.Fatalf("phase after cancel = %q", phase)
	}
}

func TestTerminalModeHandoffStatusCancelAndFailureUI(t *testing.T) {
	a, _ := seedApp(t)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-2")
	a.SetTerminalMode("s-2", 1)
	if a.sessionReadOnly("s-2") {
		t.Fatal("fixture session unexpectedly read-only")
	}
	tt.Frame()
	click(t, tt, "Terminal actions")
	find(t, tt, "Hand off to chat")

	// Failure from an empty terminal shows the failure strip in Terminal mode.
	a.SetAsync(true)
	click(t, tt, "Hand off to chat")
	waitUI(t, tt, func() bool {
		phase, _ := a.HandoffPhase()
		return phase == "failed"
	})
	tt.Frame()
	find(t, tt, "Dismiss")
	foundFailure := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Handoff failed: terminal has no output to hand off") {
			foundFailure = true
			break
		}
	}
	if !foundFailure {
		t.Fatalf("terminal-mode failure strip missing: %q", tt.Texts())
	}
	click(t, tt, "Dismiss")
	tt.Frame()
	if phase, _ := a.HandoffPhase(); phase != "" {
		t.Fatalf("phase after dismiss = %q", phase)
	}
	click(t, tt, "Terminal actions")
	find(t, tt, "Hand off to chat")

	// Negotiating state exposes Cancel handoff in Terminal mode and restores
	// terminal mode when cancelled.
	entered := make(chan struct{})
	done := make(chan struct{})
	a.handoffPrepare = func(ctx context.Context, req handoffRequest) (handoffPlan, error) {
		close(entered)
		defer close(done)
		<-ctx.Done()
		return handoffPlan{}, ctx.Err()
	}
	click(t, tt, "Hand off to chat")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("negotiation did not start")
	}
	tt.Frame()
	find(t, tt, "Cancel handoff")
	find(t, tt, "Handing off between chat and terminal…")
	click(t, tt, "Cancel handoff")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled negotiation goroutine did not exit")
	}
	tt.Frame()
	if ws := a.terminalWorkspace("s-2"); ws.Mode.Peek() != 1 {
		t.Fatalf("mode after cancelled terminal handoff = %d", ws.Mode.Peek())
	}
	if _, ok := tt.Find("Handoff failed"); ok {
		t.Fatal("cancelled handoff shown as failed")
	}
}
