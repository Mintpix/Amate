//go:build windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amate/internal/protocol"
)

// TestWindowsCmdShimPiRPCIntegration drives the real Windows launch
// chain through a Scoop-style pi.cmd shim that forwards to node.exe and
// a local JS entry script implementing the pi --mode rpc protocol.
func TestWindowsCmdShimPiRPCIntegration(t *testing.T) {
	dir := t.TempDir()
	js := filepath.Join(dir, "pi-rpc-helper.js")
	script := `
const readline = require("readline");
const rl = readline.createInterface({ input: process.stdin, terminal: false });
let sawMode = process.argv.includes("--mode") && process.argv.includes("rpc");
const emit = (v) => process.stdout.write(JSON.stringify(v) + "\n");
rl.on("line", (line) => {
  const cmd = JSON.parse(line);
  if (cmd.type === "prompt") {
    emit({ id: cmd.id, type: "response", command: "prompt", success: true,
           data: { disposition: "started" } });
    const mode = sawMode ? "rpc-ok" : "rpc-missing-mode";
    emit({ type: "message_update", assistantMessageEvent: {
      type: "text_delta", contentIndex: 0, delta: "shim " + mode + ": " + cmd.message } });
    emit({ type: "message_update", assistantMessageEvent: {
      type: "text_end", contentIndex: 0, content: "shim " + mode + ": " + cmd.message } });
    emit({ type: "agent_settled", aborted: false });
  } else if (cmd.type === "abort") {
    emit({ id: cmd.id, type: "response", command: "abort", success: true, data: null });
  }
});
`
	if err := os.WriteFile(js, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "pi.cmd")
	shimBody := "@echo off\r\n@rem Scoop-style shim forwarding %*\r\nnode \"%~dp0pi-rpc-helper.js\" %*\r\n"
	if err := os.WriteFile(shim, []byte(shimBody), 0o644); err != nil {
		t.Fatal(err)
	}

	resolved := resolveAgentExecutable("pi", shim)
	if !resolved.Found {
		t.Fatalf("pi.cmd shim did not resolve: %+v", resolved)
	}
	if !resolved.IsShim || !resolved.ShimResolved {
		t.Fatalf("expected resolved shim target, got %+v", resolved)
	}
	if !strings.EqualFold(filepath.Base(resolved.CommandPath), "node.exe") {
		t.Fatalf("shim command = %q, want node.exe", resolved.CommandPath)
	}

	cs := &collectSink{}
	a := NewPiAdapter("sess-win-shim", PiConfig{Binary: shim}, cs.sink)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatalf("start via pi.cmd shim: %v", err)
	}
	if err := a.SendPrompt(ctx, "ping", false); err != nil {
		t.Fatalf("prompt via pi.cmd shim: %v", err)
	}
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTextDone && strings.Contains(e.Text, "shim rpc-ok: ping")
	}, "text.done through cmd shim", 10*time.Second)
	cs.waitFor(t, func(e protocol.Event) bool {
		return e.Type == protocol.EventTurnDone
	}, "turn.done through cmd shim", 10*time.Second)
	if err := a.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
}
