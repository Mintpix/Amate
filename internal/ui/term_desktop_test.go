//go:build !android && !ios

package ui

import (
	"encoding/base64"
	"io"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestDesktopPTYConnBridgesTerminal(t *testing.T) {
	m := newMock()
	pa := NewApp()
	pa.SetBackend(m)
	pa.started = true
	t.Cleanup(pa.Close)
	pa.newWorkCtx()
	m.termChunks["t-1"] = []protocol.TerminalChunk{{Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("hi"))}}
	ts := &TerminalViewState{Key: "terminal:t-1", TerminalID: "t-1", SessionID: "s-1"}
	conn := pa.newDesktopConn(ts)
	conn.start()
	defer conn.Close()
	type readResult struct {
		n   int
		err error
	}
	got := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 16)
		n, err := conn.Read(buf)
		got <- readResult{n: n, err: err}
	}()
	select {
	case r := <-got:
		if r.err != nil || r.n != 2 {
			t.Fatalf("read = %d/%v", r.n, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("desktop conn read never returned")
	}
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := conn.Resize(100, 30); err != nil {
		t.Fatalf("resize: %v", err)
	}
	m.mu.Lock()
	inputs := len(m.termInputs["t-1"])
	resizes := len(m.termResizes["t-1"])
	m.mu.Unlock()
	if inputs != 1 || resizes != 1 {
		t.Fatalf("inputs/resizes = %d/%d", inputs, resizes)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestDesktopPTYConnDrainsFinalChunkAndDropsDuplicate(t *testing.T) {
	m := newMock()
	pa := NewApp()
	pa.SetBackend(m)
	pa.started = true
	t.Cleanup(pa.Close)
	pa.newWorkCtx()
	m.termChunks["t-final"] = []protocol.TerminalChunk{
		{Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("a"))},
		{Seq: 1, Data: base64.StdEncoding.EncodeToString([]byte("dup"))},
		{Seq: 2, Data: base64.StdEncoding.EncodeToString([]byte("b"))},
		{Seq: 3, Closed: true},
	}
	ts := &TerminalViewState{Key: "terminal:t-final", TerminalID: "t-final", SessionID: "s-1"}
	conn := pa.newDesktopConn(ts)
	conn.start()
	defer conn.Close()
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(conn)
		done <- b
	}()
	select {
	case b := <-done:
		if string(b) != "ab" {
			t.Fatalf("read = %q, want %q", b, "ab")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("desktop conn did not drain and close")
	}
}
