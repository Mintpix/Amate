//go:build windows

package daemon

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"amate/internal/protocol"
)

// TestHelperTerminalConPTY runs inside the standalone terminal child and
// reports console membership/size, echoes input, and exits on QUIT or
// Ctrl+C. It proves the terminal uses a real ConPTY, not plain pipes.
func TestHelperTerminalConPTY(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_TERM_CONPTY") != "1" {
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
	fmt.Print("shell ready\r\n")
	if os.Getenv("GO_AMATE_FAKE_TERM_NOREAD") == "1" {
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

func winStreamText(s *ptyStream, seq int64) (string, int64, bool) {
	var sb strings.Builder
	last := seq
	closed := false
	for _, c := range s.ReadSince(seq) {
		if c.Seq <= last {
			continue
		}
		last = c.Seq
		if c.Closed {
			closed = true
			continue
		}
		b, err := base64.StdEncoding.DecodeString(c.Data)
		if err != nil {
			return sb.String(), last, closed
		}
		sb.Write(b)
	}
	return sb.String(), last, closed
}

func waitWinStreamText(t *testing.T, s *ptyStream, since int64, want string) (string, int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var text string
	last := since
	for time.Now().Before(deadline) {
		text, last, _ = winStreamText(s, since)
		if strings.Contains(text, want) {
			return text, last
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("stream text %q never contained %q", text, want)
	return "", last
}

func waitWinStreamClosed(t *testing.T, s *ptyStream) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range s.ReadSince(0) {
			if c.Closed {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("terminal stream never closed")
}

func testConPTYHub(t *testing.T) *TerminalHub {
	t.Helper()
	h := NewTerminalHub()
	h.Shell = os.Args[0]
	h.ShellArgs = []string{"-test.run", "TestHelperTerminalConPTY"}
	h.ExtraEnv = []string{"GO_AMATE_FAKE_TERM_CONPTY=1"}
	t.Cleanup(func() { h.CloseAll(context.Background()) })
	return h
}

func waitConPTYTermDead(t *testing.T, h *TerminalHub, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Get(id); ok && !info.Alive {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("terminal %s still alive", id)
}

func TestTerminalConPTYWin32CtrlCInputEncoding(t *testing.T) {
	read := func(win32 bool, input string) string {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		p := &winAgyProcess{inputWrite: w}
		p.win32Input.Store(win32)
		if err := p.WriteInput([]byte(input)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	if got := read(false, "a\x03b"); got != "a\x03b" {
		t.Fatalf("pre-win32 input = %q", got)
	}
	if got := read(true, "a\x03b"); got != "a"+win32CtrlC+"b" {
		t.Fatalf("win32 input = %q", got)
	}
}

func TestTerminalConPTYConsoleInputResizeExit(t *testing.T) {
	h := testConPTYHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cwd := t.TempDir()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cols: 80, Rows: 24, Cwd: cwd}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, ok := h.Stream(info.ID)
	if !ok {
		t.Fatal("terminal stream missing")
	}
	_, cur := waitWinStreamText(t, s, 0, "console stdin=true stdout=true")
	waitWinStreamText(t, s, 0, "shell ready")
	if got, _ := h.Get(info.ID); got.Cwd != cwd || got.Cols != 80 || got.Rows != 24 {
		t.Fatalf("terminal info = %+v", got)
	}

	if err := h.Resize(info.ID, 100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "SIZE\r"}); err != nil {
		t.Fatal(err)
	}
	resizeBase := cur
	deadline := time.Now().Add(15 * time.Second)
	resized := false
	var text string
	for time.Now().Before(deadline) {
		text, _, _ = winStreamText(s, resizeBase)
		if strings.Contains(text, "buf:100x30") || strings.Contains(text, "win:100x30") {
			resized = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !resized {
		t.Fatalf("resize not reflected in console: %q", text)
	}
	if got, _ := h.Get(info.ID); got.Cols != 100 || got.Rows != 30 {
		t.Fatalf("resized info = %+v", got)
	}

	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "hello\r"}); err != nil {
		t.Fatal(err)
	}
	_, _ = waitWinStreamText(t, s, 0, "echo: hello")

	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "QUIT\r"}); err != nil {
		t.Fatal(err)
	}
	waitWinStreamClosed(t, s)
	waitConPTYTermDead(t, h, info.ID)
}

func TestTerminalConPTYCtrlC(t *testing.T) {
	h := testConPTYHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitWinStreamText(t, s, 0, "shell ready")
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "ping\r"}); err != nil {
		t.Fatal(err)
	}
	_, _ = waitWinStreamText(t, s, 0, "echo: ping")
	// Ctrl+C must interrupt the foreground console process. The Go
	// runtime's default Windows console handler terminates it on
	// CTRL_C_EVENT; wait for the stream to close and the terminal to
	// become dead instead of racing a pre-exit stdout line.
	if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: "\x03"}); err != nil {
		t.Fatal(err)
	}
	waitWinStreamClosed(t, s)
	waitConPTYTermDead(t, h, info.ID)
}

func TestTerminalConPTYBlockedWriteBounded(t *testing.T) {
	h := testConPTYHub(t)
	h.ExtraEnv = append(h.ExtraEnv, "GO_AMATE_FAKE_TERM_NOREAD=1")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := h.Stream(info.ID)
	waitWinStreamText(t, s, 0, "shell ready")
	chunk := strings.Repeat("x", 1<<20)
	writeDone := make(chan error, 1)
	go func() {
		for i := 0; i < 16; i++ {
			if err := h.Input(info.ID, protocol.TerminalInputRequest{Text: chunk}); err != nil {
				writeDone <- err
				return
			}
		}
		writeDone <- nil
	}()
	select {
	case err := <-writeDone:
		t.Fatalf("input to a non-reading child did not block: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	deleteDone := make(chan error, 1)
	go func() { deleteDone <- h.Delete(ctx, info.ID) }()
	select {
	case err := <-deleteDone:
		if err != nil {
			t.Fatalf("Delete with blocked input: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Delete blocked by an in-flight input write")
	}
	select {
	case <-writeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("blocked input write did not return")
	}
	waitWinStreamClosed(t, s)
}

func TestTerminalConPTYConcurrentCreateCloseAll(t *testing.T) {
	for iter := 0; iter < 3; iter++ {
		h := testConPTYHub(t)
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, ""); err != nil && !strings.Contains(err.Error(), "terminal hub closed") {
					errs <- err
				}
			}()
		}
		time.Sleep(20 * time.Millisecond)
		closeDone := make(chan struct{})
		go func() {
			h.CloseAll(ctx)
			close(closeDone)
		}()
		select {
		case <-closeDone:
		case <-time.After(15 * time.Second):
			cancel()
			t.Fatalf("iter %d CloseAll did not return within 15s", iter)
		}
		wg.Wait()
		cancel()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("iter %d Create: %v", iter, err)
			}
		}
	}
}

func TestTerminalConPTYDeleteBounded(t *testing.T) {
	h := testConPTYHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for iter := 0; iter < 3; iter++ {
		info, err := h.Create(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()}, "")
		if err != nil {
			t.Fatal(err)
		}
		s, _ := h.Stream(info.ID)
		waitWinStreamText(t, s, 0, "shell ready")
		done := make(chan error, 1)
		go func() { done <- h.Delete(ctx, info.ID) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("iter %d Delete: %v", iter, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("iter %d Delete did not return within 10s", iter)
		}
		waitWinStreamClosed(t, s)
	}
}
