//go:build windows

package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"amate/internal/protocol"
)

// TestHelperAgyConPTY runs inside the ConPTY child and reports console
// membership, current buffer/window size, and echoes input lines.
func TestHelperAgyConPTY(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_AGY_CONPTY") != "1" {
		return
	}
	inH := windows.Handle(os.Stdin.Fd())
	outH := windows.Handle(os.Stdout.Fd())
	var mode uint32
	inOK := windows.GetConsoleMode(inH, &mode) == nil
	outOK := windows.GetConsoleMode(outH, &mode) == nil
	fmt.Printf("console stdin=%v stdout=%v\r\n", inOK, outOK)
	printSize := func() {
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(outH, &info); err != nil {
			fmt.Printf("size-err: %v\r\n", err)
			return
		}
		winCols := info.Window.Right - info.Window.Left + 1
		winRows := info.Window.Bottom - info.Window.Top + 1
		fmt.Printf("size buf:%dx%d win:%dx%d\r\n",
			info.Size.X, info.Size.Y, winCols, winRows)
	}
	printSize()
	fmt.Print("agy ready\r\n")
	if os.Getenv("GO_AMATE_FAKE_AGY_CONPTY_MODE") == "noread" {
		time.Sleep(10 * time.Minute)
		return
	}
	buf := make([]byte, 1)
	var line []byte
	for {
		if _, err := os.Stdin.Read(buf); err != nil {
			os.Exit(0)
		}
		c := buf[0]
		if c == '\r' || c == '\n' {
			s := string(line)
			line = line[:0]
			switch s {
			case "QUIT":
				os.Exit(0)
			case "SIZE":
				printSize()
			default:
				fmt.Printf("echo: %s\r\n", s)
			}
			continue
		}
		line = append(line, c)
	}
}

func conPTYConfig(t *testing.T, cwd string, extraEnv ...string) AgyConfig {
	t.Helper()
	return AgyConfig{
		Binary:        os.Args[0],
		Args:          []string{"-test.run", "TestHelperAgyConPTY"},
		Env:           append([]string{"GO_AMATE_FAKE_AGY_CONPTY=1"}, extraEnv...),
		DaemonURL:     "http://127.0.0.1:1",
		ApprovalMode:  protocol.ApprovalAuto,
		Cwd:           cwd,
		RegisterHooks: true,
		HookCommand:   HookCommandForExecutable(os.Args[0]),
	}
}

func waitConPTYSnapshot(t *testing.T, a *agyAdapter, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var snap string
	for time.Now().Before(deadline) {
		snap = a.Snapshot()
		if strings.Contains(snap, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("ConPTY snapshot never contained %q: %q", want, snap)
}

func conPTYStreamText(s *ptyStream, seq int64) (string, int64, bool) {
	var sb strings.Builder
	last := seq
	closed := false
	for _, c := range s.ReadSince(seq) {
		if c.Seq > last {
			last = c.Seq
		}
		if c.Closed {
			closed = true
			continue
		}
		b, err := base64.StdEncoding.DecodeString(c.Data)
		if err != nil {
			continue
		}
		sb.Write(b)
	}
	return sb.String(), last, closed
}

func waitConPTYStreamText(t *testing.T, s *ptyStream, seq int64, want string) (string, int64) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var text string
	last := seq
	for time.Now().Before(deadline) {
		text, last, _ = conPTYStreamText(s, seq)
		if strings.Contains(text, want) {
			return text, last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("ConPTY stream never contained %q: %q", want, text)
	return "", last
}

func waitConPTYClosed(t *testing.T, s *ptyStream) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, closed := conPTYStreamText(s, 0); closed {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("ConPTY stream never marked closed")
}

func TestHookCommandWindowsQuotesWithSpaces(t *testing.T) {
	got := HookCommandForExecutable(`C:\Program Files\Amate\Amate.exe`)
	want := `"C:\Program Files\Amate\Amate.exe" hook`
	if got != want {
		t.Fatalf("hook command = %q, want %q", got, want)
	}
}

func TestHookCommandWindowsDoesNotUseHostBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got, err := hookCommand(AgyConfig{}); err == nil {
		t.Fatalf("default hook command = %q, want explicit CLI lookup failure", got)
	}
	override := `"C:\Program Files\Amate\Amate.exe" hook`
	if got, err := hookCommand(AgyConfig{HookCommand: override}); err != nil || got != override {
		t.Fatalf("explicit override = %q, %v", got, err)
	}
}

func TestBuildWindowsEnvBlockValidationAndCmdEnviron(t *testing.T) {
	for _, bad := range []string{"NOVALUE", "=NOVALUE", "A=1\x00B"} {
		if _, err := buildWindowsEnvBlock([]string{bad}); err == nil {
			t.Fatalf("invalid env %q accepted", bad)
		}
	}
	for _, raw := range []string{"SUPER_SECRET_NOVALUE", "SUPER_SECRET=bad\x00value", "=SUPER_SECRET"} {
		cmd := exec.Command(os.Args[0], "-test.run", "^$")
		cmd.Env = []string{"GOOD=1", raw}
		_, _, _, _, err := prepareConPTYCommand(cmd)
		if err == nil {
			t.Fatalf("prepareConPTYCommand accepted invalid raw env")
		}
		if strings.Contains(err.Error(), "SUPER_SECRET") {
			t.Fatalf("environment error echoed invalid value: %v", err)
		}
	}
	valid := exec.Command(os.Args[0], "-test.run", "^$")
	valid.Env = []string{"GOOD=1"}
	_, _, _, block, err := prepareConPTYCommand(valid)
	if err != nil {
		t.Fatalf("valid prepareConPTYCommand: %v", err)
	}
	if len(block) < 2 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatalf("environment block missing double NUL: %v", block)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(cmd.Environ(), "AMATE_DUP_ENV=first", "amate_dup_env=second")
	envBlock, err := buildWindowsEnvBlock(cmd.Environ())
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	start := 0
	for i, u := range envBlock {
		if u != 0 {
			continue
		}
		if i == start {
			break
		}
		entries = append(entries, windows.UTF16ToString(envBlock[start:i]))
		start = i + 1
	}
	count := 0
	var value string
	for _, e := range entries {
		key, _, ok := strings.Cut(e, "=")
		if !ok || !strings.EqualFold(key, "AMATE_DUP_ENV") {
			if !ok {
				t.Fatalf("decoded invalid env entry %q", e)
			}
			continue
		}
		count++
		value = strings.TrimPrefix(e[len(key):], "=")
	}
	if count != 1 || value != "second" {
		t.Fatalf("duplicate env entries = %d value %q, want 1 last-wins second", count, value)
	}
}

func TestConPTYProbeAndHostWarning(t *testing.T) {
	missing := windows.NewLazySystemDLL("kernel32.dll").NewProc("AmateMissingConPTYProc")
	if err := checkConPTYProcs([]*windows.LazyProc{missing}); err == nil {
		t.Fatal("missing ConPTY procedure probe returned nil")
	}
	if err := conPTYAvailable(); err != nil {
		t.Fatalf("windows-latest should provide ConPTY: %v", err)
	}
	if got := conPTYHostWarning(); got != "" {
		t.Fatalf("supported Windows ConPTY warning = %q, want empty", got)
	}
}

func TestAgyAdapterConPTY(t *testing.T) {
	cwd := t.TempDir()
	cs := &collectSink{}
	a := NewAgyAdapter("agy-conpty", conPTYConfig(t, cwd), cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ad := a.(*agyAdapter)
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ad.Close(cctx)
	})
	s := ad.PTYStream()
	if s == nil {
		t.Fatal("agy PTY stream nil")
	}

	hooksFile := filepath.Join(cwd, ".agents", "hooks.json")
	if data, err := os.ReadFile(hooksFile); err != nil {
		t.Fatalf("hooks.json not registered: %v", err)
	} else if !strings.Contains(string(data), " hook") {
		t.Fatalf("hooks.json missing quoted hook command: %s", data)
	}

	waitConPTYSnapshot(t, ad, "console stdin=true stdout=true")
	waitConPTYSnapshot(t, ad, "agy ready")
	waitConPTYStreamText(t, s, 0, "console stdin=true stdout=true")
	waitConPTYStreamText(t, s, 0, "agy ready")
	_, cur := waitConPTYStreamText(t, s, 0, "size buf:")

	if err := ad.ResizePTY(100, 30); err != nil {
		t.Fatalf("ResizePTY: %v", err)
	}
	if err := ad.SendPrompt(ctx, "SIZE", false); err != nil {
		t.Fatal(err)
	}
	resizeBase := cur
	deadline := time.Now().Add(15 * time.Second)
	resized := false
	var text string
	for time.Now().Before(deadline) {
		text, _, _ = conPTYStreamText(s, resizeBase)
		if strings.Contains(text, "buf:100x30") || strings.Contains(text, "win:100x30") {
			resized = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !resized {
		t.Fatalf("resize not reflected in console: %q", text)
	}

	if err := ad.WriteRawPTY([]byte("raw input\r")); err != nil {
		t.Fatal(err)
	}
	waitConPTYStreamText(t, s, 0, "echo: raw input")
	if err := ad.SendKeys(ctx, "key"); err != nil {
		t.Fatal(err)
	}
	if err := ad.SendKeys(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	waitConPTYStreamText(t, s, 0, "echo: key")

	res, err := ad.HandleHook(ctx, "PreToolUse", json.RawMessage(`{"toolCall":{"id":"k1","name":"read"}}`))
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["decision"] != "allow" {
		t.Fatalf("PreToolUse result = %#v", res)
	}

	// Natural exit: the child quits, the final replay carries the Closed
	// marker, and no explicit Close was needed to end the stream.
	if err := ad.SendPrompt(ctx, "QUIT", false); err != nil {
		t.Fatal(err)
	}
	waitConPTYClosed(t, s)
	replay, _, closed := conPTYStreamText(s, 0)
	if !closed || !strings.Contains(replay, "agy ready") || !strings.Contains(replay, "echo: raw input") {
		t.Fatalf("final replay missing output/marker: closed=%v text=%q", closed, replay)
	}
	chunks := s.ReadSince(0)
	if len(chunks) == 0 || !chunks[len(chunks)-1].Closed {
		t.Fatalf("final chunk is not Closed: %+v", chunks)
	}
	if err := ad.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := ad.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := os.Stat(hooksFile); !os.IsNotExist(err) {
		t.Fatalf("hooks.json not cleaned up: %v", err)
	}
}

func TestAgyAdapterConPTYStartCloseBounded(t *testing.T) {
	for iter := 0; iter < 4; iter++ {
		cs := &collectSink{}
		cfg := conPTYConfig(t, t.TempDir())
		a := NewAgyAdapter(fmt.Sprintf("agy-fast-%d", iter), cfg, cs.sink)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := a.Start(ctx); err != nil {
			cancel()
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- a.Close(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				cancel()
				t.Fatalf("iter %d close: %v", iter, err)
			}
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatalf("iter %d Close did not return within 10s", iter)
		}
		cancel()
	}
}

func TestAgyAdapterConPTYBlockedWriteShutdownBounded(t *testing.T) {
	cfg := conPTYConfig(t, t.TempDir(), "GO_AMATE_FAKE_AGY_CONPTY_MODE=noread")
	a := NewAgyAdapter("agy-blocked", cfg, nil).(*agyAdapter)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = a.Close(cctx)
	})
	waitConPTYSnapshot(t, a, "agy ready")

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- a.WriteRawPTY(bytes.Repeat([]byte("x"), 8<<20))
	}()
	select {
	case err := <-writeDone:
		t.Fatalf("large write returned before shutdown: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- a.Close(ctx) }()
	select {
	case err := <-writeDone:
		if err == nil {
			t.Error("blocked write succeeded after termination")
		}
	case <-time.After(5 * time.Second):
		t.Error("blocked write did not return within 5s of close")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return within 10s with blocked write")
	}
}

func TestAgyAdapterConPTYConcurrentResizeClose(t *testing.T) {
	for iter := 0; iter < 4; iter++ {
		cfg := conPTYConfig(t, t.TempDir())
		a := NewAgyAdapter(fmt.Sprintf("agy-resize-%d", iter), cfg, nil).(*agyAdapter)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := a.Start(ctx); err != nil {
			cancel()
			t.Fatal(err)
		}
		waitConPTYSnapshot(t, a, "agy ready")
		var wg sync.WaitGroup
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				for k := 0; k < 20; k++ {
					_ = a.ResizePTY(80+n, 24)
				}
			}(j)
		}
		closeDone := make(chan error, 1)
		go func() { closeDone <- a.Close(ctx) }()
		resizeDone := make(chan struct{})
		go func() { wg.Wait(); close(resizeDone) }()
		select {
		case <-resizeDone:
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatal("concurrent resize did not finish")
		}
		select {
		case err := <-closeDone:
			if err != nil {
				cancel()
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatal("Close did not finish with concurrent resize")
		}
		cancel()
	}
}
