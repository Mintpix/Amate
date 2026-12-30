//go:build !android && !ios

package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestHelperPiInteractivePTY(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_PI_TUI") != "1" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		os.Exit(2)
	}
	sid := os.Getenv("AMATE_SESSION_ID")
	base := os.Getenv("PI_CODING_AGENT_SESSION_DIR")
	path := filepath.Join(piProjectSessionDir(base, cwd), "helper_"+sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		os.Exit(2)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := appendPiTestJSONL(path, map[string]any{
			"type": "session", "version": 3, "id": sid, "cwd": cwd,
		}); err != nil {
			os.Exit(2)
		}
	}
	if pidFile := os.Getenv("GO_AMATE_FAKE_PI_PIDFILE"); pidFile != "" {
		_ = os.WriteFile(pidFile, fmt.Append(nil, os.Getpid()), 0o600)
	}
	fmt.Fprint(os.Stdout, "pi-ready\r\n")
	inputFile := os.Getenv("GO_AMATE_FAKE_PI_INPUTFILE")
	var seq int
	var pending []byte
	buf := make([]byte, 2048)
	for {
		n, readErr := os.Stdin.Read(buf)
		for _, ch := range buf[:n] {
			pending = append(pending, ch)
			if ch != '\r' && ch != '\n' {
				continue
			}
			line := string(pending)
			if strings.HasPrefix(line, "\x1b[200~") && !strings.Contains(line, "\x1b[201~") {
				continue
			}
			text := strings.TrimSuffix(strings.TrimSuffix(line, "\r"), "\n")
			pending = pending[:0]
			text = strings.TrimPrefix(text, "\x1b[200~")
			text = strings.TrimSuffix(text, "\x1b[201~")
			if inputFile != "" {
				_ = appendPiTestJSONL(inputFile, text)
			}
			if text != "" {
				seq++
				prefix := fmt.Sprintf("%d-%d", os.Getpid(), seq)
				_ = appendPiTestJSONL(path, map[string]any{
					"type": "message", "id": "user-" + prefix,
					"message": map[string]any{"role": "user", "content": text},
				})
				_ = appendPiTestJSONL(path, map[string]any{
					"type": "message", "id": "assistant-" + prefix,
					"message": map[string]any{
						"role": "assistant", "content": []map[string]string{{"type": "text", "text": "reply: " + text}},
						"stopReason": "stop",
					},
				})
			}
			fmt.Fprint(os.Stdout, "accepted\r\n")
		}
		if readErr != nil {
			return
		}
	}
}

func appendPiTestJSONL(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestManagerPiPTYChatAndTerminalInputsShareOneProcess(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
	cwd := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "pi.pid")
	inputFile := filepath.Join(t.TempDir(), "pi-input.jsonl")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var configuredArgs []string
	m := NewManager(store, ManagerOptions{
		NewPiRuntime: func(id string, cfg PiConfig, sink EventSink) SessionRuntime {
			configuredArgs = append([]string(nil), cfg.Args...)
			cfg.Binary = os.Args[0]
			cfg.Resolved = &resolvedExec{Found: true, Path: os.Args[0], CommandPath: os.Args[0]}
			cfg.Args = []string{"-test.run=^TestHelperPiInteractivePTY$"}
			cfg.Env = append(cfg.Env,
				"GO_AMATE_FAKE_PI_TUI=1",
				"GO_AMATE_FAKE_PI_PIDFILE="+pidFile,
				"GO_AMATE_FAKE_PI_INPUTFILE="+inputFile,
			)
			return NewPiPTYAdapter(id, cfg, sink)
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer m.Close(context.Background())
	info, err := m.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--session-id", info.ID}; !reflect.DeepEqual(configuredArgs, want) {
		t.Fatalf("Pi session argv = %v, want %v", configuredArgs, want)
	}
	stream, err := m.SessionPTYStream(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "pi-ready")
	pid := waitPiPID(t, pidFile)

	if err := m.SessionPTYInput(info.ID, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "accepted")
	assertNoPiRunningEvents(t, store, info.ID)

	storedImage, err := m.UploadImage(info.ID, "dot.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SendPromptImages(ctx, info.ID, "look at this", false, []protocol.ImageAttachment{storedImage}); err != ErrUnsupported {
		t.Fatalf("Pi PTY image prompt error = %v, want %v", err, ErrUnsupported)
	}
	if err := m.SendPrompt(ctx, info.ID, "", false); err != nil {
		t.Fatal(err)
	}
	assertNoPiRunningEvents(t, store, info.ID)

	chatText := "你好\n第二行"
	if err := m.SendPrompt(ctx, info.ID, chatText, false); err != nil {
		t.Fatal(err)
	}
	waitPiUserThenRunning(t, store, info.ID, chatText, 1)
	if err := m.SessionPTYResize(info.ID, 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := m.SessionPTYInput(info.ID, []byte("terminal input\r")); err != nil {
		t.Fatal(err)
	}
	waitPiUserThenRunning(t, store, info.ID, "terminal input", 2)
	if got := waitPiPID(t, pidFile); got != pid {
		t.Fatalf("Pi process changed during Chat/terminal use: before=%d after=%d", pid, got)
	}

	f, err := os.Open(inputFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var gotInputs []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var text string
		if err := json.Unmarshal(scanner.Bytes(), &text); err != nil {
			t.Fatal(err)
		}
		gotInputs = append(gotInputs, text)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"", "", chatText, "terminal input"}; !reflect.DeepEqual(gotInputs, want) {
		t.Fatalf("Pi PTY input = %#v, want %#v", gotInputs, want)
	}
	if got := countPiUserEvents(t, store, info.ID); got != 2 {
		t.Fatalf("user events = %d, want exactly two", got)
	}
}

func TestManagerPiPTYResumeSeedsTranscriptTail(t *testing.T) {
	base, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
	pidFile := filepath.Join(t.TempDir(), "pi-resume.pid")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var resumeFlags []bool
	m := NewManager(store, ManagerOptions{
		NewPiRuntime: func(id string, cfg PiConfig, sink EventSink) SessionRuntime {
			resumeFlags = append(resumeFlags, cfg.Resume)
			cfg.Binary = os.Args[0]
			cfg.Resolved = &resolvedExec{Found: true, Path: os.Args[0], CommandPath: os.Args[0]}
			cfg.Args = []string{"-test.run=^TestHelperPiInteractivePTY$"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_PI_TUI=1", "GO_AMATE_FAKE_PI_PIDFILE="+pidFile)
			return NewPiPTYAdapter(id, cfg, sink)
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer m.Close(context.Background())

	info, err := m.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.SessionPTYStream(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "pi-ready")
	if err := m.SendPrompt(ctx, info.ID, "existing resume history", false); err != nil {
		t.Fatal(err)
	}
	waitPiUserEvent(t, store, info.ID, "existing resume history", 1)
	if err := m.DeleteSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := m.ResumeSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	stream, err = m.SessionPTYStream(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "pi-ready")
	if !reflect.DeepEqual(resumeFlags, []bool{false, true}) {
		t.Fatalf("Pi runtime resume flags = %v, want [false true]", resumeFlags)
	}
	time.Sleep(300 * time.Millisecond)
	if got := countPiUserEvents(t, store, info.ID); got != 1 {
		t.Fatalf("resume replayed old transcript rows: user events = %d, want 1", got)
	}

	if err := m.SendPrompt(ctx, info.ID, "new after resume", false); err != nil {
		t.Fatal(err)
	}
	waitPiUserEvent(t, store, info.ID, "new after resume", 2)
	time.Sleep(300 * time.Millisecond)
	if got := countPiUserEvents(t, store, info.ID); got != 2 {
		t.Fatalf("new resumed transcript row count = %d, want exactly 2 total", got)
	}
}

func TestManagerPiPTYResolvesSymlinkedCwdAndResumes(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
	workspaceRoot := t.TempDir()
	realCwd := filepath.Join(workspaceRoot, "real")
	if err := os.Mkdir(realCwd, 0o700); err != nil {
		t.Fatal(err)
	}
	linkCwd := filepath.Join(workspaceRoot, "link")
	if err := os.Symlink(realCwd, linkCwd); err != nil {
		t.Skipf("create cwd symlink: %v", err)
	}
	resolvedCwd, err := filepath.EvalSymlinks(linkCwd)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(resolvedCwd) == filepath.Clean(linkCwd) {
		t.Fatal("symlinked cwd did not resolve to a distinct path")
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, ManagerOptions{
		NewPiRuntime: func(id string, cfg PiConfig, sink EventSink) SessionRuntime {
			cfg.Binary = os.Args[0]
			cfg.Resolved = &resolvedExec{Found: true, Path: os.Args[0], CommandPath: os.Args[0]}
			cfg.Args = []string{"-test.run=^TestHelperPiInteractivePTY$"}
			cfg.Env = append(cfg.Env, "GO_AMATE_FAKE_PI_TUI=1")
			return NewPiPTYAdapter(id, cfg, sink)
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer m.Close(context.Background())

	info, err := m.CreateSession(ctx, protocol.CreateSessionRequest{Agent: protocol.AgentPi, Cwd: linkCwd})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.SessionPTYStream(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "pi-ready")

	const firstPrompt = "symlinked workspace history"
	if err := m.SendPrompt(ctx, info.ID, firstPrompt, false); err != nil {
		t.Fatal(err)
	}
	waitPiUserThenRunning(t, store, info.ID, firstPrompt, 1)
	path := piNativeSessionPath(linkCwd, info.ID)
	if path == "" || !piNativeSessionHasMessages(path, linkCwd, info.ID) {
		t.Fatalf("Pi native context not found through cwd symlink: path=%q", path)
	}

	if err := m.DeleteSession(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ResumeSession(ctx, info.ID); err != nil {
		t.Fatalf("resume Pi session through cwd symlink: %v", err)
	}
	stream, err = m.SessionPTYStream(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitPiStreamText(t, stream, "pi-ready")
	time.Sleep(300 * time.Millisecond)
	if got := countPiUserEvents(t, store, info.ID); got != 1 {
		t.Fatalf("resume replayed symlinked transcript history: user events = %d, want 1", got)
	}

	const secondPrompt = "after symlinked resume"
	if err := m.SendPrompt(ctx, info.ID, secondPrompt, false); err != nil {
		t.Fatal(err)
	}
	waitPiUserThenRunning(t, store, info.ID, secondPrompt, 2)
}

func TestPiTranscriptTailerCompleteLinesAndDeduplicates(t *testing.T) {
	base, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", base)
	const sid = "tail-session"
	dir := piProjectSessionDir(base, cwd)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "history_"+sid+".jsonl")
	if err := appendPiTestJSONL(path, map[string]any{"type": "session", "version": 3, "id": sid, "cwd": cwd}); err != nil {
		t.Fatal(err)
	}
	old := map[string]any{"type": "message", "id": "old-user", "message": map[string]any{"role": "user", "content": "old"}}
	if err := appendPiTestJSONL(path, old); err != nil {
		t.Fatal(err)
	}
	events := make(chan protocol.Event, 16)
	tailer := newPiTranscriptTailer(cwd, sid, func(ev protocol.Event) { events <- ev })
	if err := tailer.seedAtEnd(); err != nil {
		t.Fatal(err)
	}
	tailer.start()
	defer tailer.stop()

	partial := `{"type":"message","id":"new-user","message":{"role":"user","content":"new"}}`
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(partial); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	assertNoPiTailEvent(t, events, 250*time.Millisecond)
	f, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n")
	_ = f.Close()
	waitPiTailEvent(t, events, protocol.Event{Type: protocol.EventUserMessage, Text: "new"})
	waitPiTailEvent(t, events, protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})

	if err := appendPiTestJSONL(path, old); err != nil {
		t.Fatal(err)
	}
	newRow := map[string]any{"type": "message", "id": "newer-user", "message": map[string]any{"role": "user", "content": "newer"}}
	if err := appendPiTestJSONL(path, newRow); err != nil {
		t.Fatal(err)
	}
	waitPiTailEvent(t, events, protocol.Event{Type: protocol.EventUserMessage, Text: "newer"})
	waitPiTailEvent(t, events, protocol.Event{Type: protocol.EventStatusChanged, Status: protocol.StatusRunning})
	assertNoPiTailEvent(t, events, 250*time.Millisecond)
}

func assertNoPiRunningEvents(t *testing.T, store *Store, sid string) {
	t.Helper()
	events, err := store.ReadEventsSince(sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Type == protocol.EventStatusChanged && ev.Status == protocol.StatusRunning {
			t.Fatalf("empty Enter marked Pi as running: %+v", events)
		}
	}
}

func waitPiUserThenRunning(t *testing.T, store *Store, sid, text string, count int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, err := store.ReadEventsSince(sid, 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, ev := range events {
			if ev.Type == protocol.EventUserMessage && ev.Text == text && countPiUserEventsFrom(events) >= count && i+1 < len(events) {
				next := events[i+1]
				if next.Type == protocol.EventStatusChanged && next.Status == protocol.StatusRunning {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Pi user event %q was not followed by running status", text)
}

func waitPiTailEvent(t *testing.T, events <-chan protocol.Event, want protocol.Event) {
	t.Helper()
	select {
	case got := <-events:
		if got.Type != want.Type || (want.Text != "" && got.Text != want.Text) ||
			(want.Status != "" && got.Status != want.Status) {
			t.Fatalf("Pi transcript event = %+v, want %+v", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for Pi transcript event %+v", want)
	}
}

func assertNoPiTailEvent(t *testing.T, events <-chan protocol.Event, timeout time.Duration) {
	t.Helper()
	select {
	case ev := <-events:
		t.Fatalf("unexpected Pi transcript event: %+v", ev)
	case <-time.After(timeout):
	}
}

func waitPiStreamText(t *testing.T, stream *ptyStream, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, chunk := range stream.ReadSince(0) {
			data, err := base64.StdEncoding.DecodeString(chunk.Data)
			if err == nil && strings.Contains(string(data), want) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Pi PTY stream never contained %q", want)
}

func waitPiPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			var pid int
			if _, err := fmt.Sscan(string(data), &pid); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Pi helper did not write PID file %s", path)
	return 0
}

func waitPiUserEvent(t *testing.T, store *Store, sid, text string, count int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, err := store.ReadEventsSince(sid, 0)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, ev := range events {
			if ev.Type == protocol.EventUserMessage && ev.Text == text {
				seen++
			}
		}
		if seen == 1 && countPiUserEventsFrom(events) >= count {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Pi user event %q was not persisted", text)
}

func countPiUserEvents(t *testing.T, store *Store, sid string) int {
	t.Helper()
	events, err := store.ReadEventsSince(sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	return countPiUserEventsFrom(events)
}

func countPiUserEventsFrom(events []protocol.Event) int {
	count := 0
	for _, ev := range events {
		if ev.Type == protocol.EventUserMessage {
			count++
		}
	}
	return count
}
