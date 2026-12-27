//go:build !android && !ios

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"amate/internal/protocol"
)

type captureRuntime struct {
	stubRuntime
	binary string
}

// UpdateAgentPaths only affects HostInfo and new sessions; existing
// adapters keep the binary they were constructed with.
func TestManagerUpdateAgentPathsKeepsExistingRuntime(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, ManagerOptions{
		PiPath:  "old-pi",
		AgyPath: "old-agy",
		NewPiRuntime: func(_ string, cfg PiConfig, sink EventSink) SessionRuntime {
			return &captureRuntime{stubRuntime: stubRuntime{sink: sink}, binary: cfg.Binary}
		},
		NewAgyRuntime: func(_ string, cfg AgyConfig, sink EventSink) SessionRuntime {
			return &captureRuntime{stubRuntime: stubRuntime{sink: sink}, binary: cfg.Binary}
		},
	})
	t.Cleanup(func() { m.Close(context.Background()) })
	mk := func(agent protocol.AgentKind) string {
		t.Helper()
		info, err := m.CreateSession(context.Background(), protocol.CreateSessionRequest{
			Agent: agent, Cwd: t.TempDir(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return info.ID
	}
	oldPi := mk(protocol.AgentPi)
	oldAgy := mk(protocol.AgentAgy)

	m.UpdateAgentPaths("new-pi", "new-agy")
	newPi := mk(protocol.AgentPi)
	newAgy := mk(protocol.AgentAgy)

	binaryOf := func(id string) string {
		m.mu.Lock()
		ms := m.sessions[id]
		m.mu.Unlock()
		if ms == nil {
			t.Fatalf("missing session %s", id)
		}
		return ms.runtime.(*captureRuntime).binary
	}
	if got := binaryOf(oldPi); got != "old-pi" {
		t.Fatalf("existing pi adapter binary = %q, want old-pi", got)
	}
	if got := binaryOf(oldAgy); got != "old-agy" {
		t.Fatalf("existing agy adapter binary = %q, want old-agy", got)
	}
	if got := binaryOf(newPi); got != "new-pi" {
		t.Fatalf("new pi adapter binary = %q, want new-pi", got)
	}
	if got := binaryOf(newAgy); got != "new-agy" {
		t.Fatalf("new agy adapter binary = %q, want new-agy", got)
	}
}

// HostInfo reads both overrides from one locked snapshot, so concurrent
// updates never produce a mixed pi/agy pair.
func TestManagerHostInfoAgentPathsAreConsistentSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix executable permission fixture")
	}
	dir := t.TempDir()
	mkExe := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	piA, agyA := mkExe("pi-a"), mkExe("agy-a")
	piB, agyB := mkExe("pi-b"), mkExe("agy-b")
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, ManagerOptions{PiPath: piA, AgyPath: agyA})
	t.Cleanup(func() { m.Close(context.Background()) })

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				m.UpdateAgentPaths(piB, agyB)
				m.UpdateAgentPaths(piA, agyA)
			}
		}
	}()
	for i := 0; i < 500; i++ {
		info := m.HostInfo()
		switch {
		case info.PiPath == piA && info.AgyPath == agyA:
		case info.PiPath == piB && info.AgyPath == agyB:
		default:
			close(stop)
			wg.Wait()
			t.Fatalf("torn snapshot pi=%q agy=%q (warnings %s)",
				info.PiPath, info.AgyPath, strings.Join(info.Warnings, "; "))
		}
	}
	close(stop)
	wg.Wait()
}
