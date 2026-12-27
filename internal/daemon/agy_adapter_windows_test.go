//go:build windows

package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// Starting an already-started adapter is rejected without touching the
// live ConPTY session.
func TestWindowsAgyRepeatedStartRejected(t *testing.T) {
	a := NewAgyAdapter("agy-repeat", conPTYConfig(t, t.TempDir()), nil).(*agyAdapter)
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
	if err := a.Start(ctx); err == nil || !strings.Contains(err.Error(), "already started") {
		t.Fatalf("second Start = %v, want already started error", err)
	}
	waitConPTYSnapshot(t, a, "agy ready")
}

// Concurrent Start/Close on the same adapter must be serialized and
// bounded, never panic, and leave done closed.
func TestWindowsAgyConcurrentStartCloseBounded(t *testing.T) {
	a := NewAgyAdapter("agy-w", conPTYConfig(t, t.TempDir()), nil).(*agyAdapter)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _ = a.Start(ctx) }()
		go func() { defer wg.Done(); _ = a.Close(ctx) }()
	}
	allDone := make(chan struct{})
	go func() { wg.Wait(); close(allDone) }()
	select {
	case <-allDone:
	case <-time.After(15 * time.Second):
		t.Fatal("concurrent Start/Close did not finish within 15s")
	}
	cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer ccancel()
	if err := a.Close(cctx); err != nil {
		t.Fatalf("final Close: %v", err)
	}
	select {
	case <-a.done:
	default:
		t.Fatal("done channel not closed")
	}
}
