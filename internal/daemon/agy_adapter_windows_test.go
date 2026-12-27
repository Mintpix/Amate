//go:build windows

package daemon

import (
	"context"
	"sync"
	"testing"
)

// Concurrent and repeated Start/Close on the Windows stub must never
// double-close the done channel or panic.
func TestWindowsAgyStubStartCloseIdempotent(t *testing.T) {
	a := NewAgyAdapter("agy-w", AgyConfig{}, nil).(*agyAdapter)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _ = a.Start(context.Background()) }()
		go func() { defer wg.Done(); _ = a.Close(context.Background()) }()
	}
	wg.Wait()
	_ = a.Close(context.Background())
	select {
	case <-a.done:
	default:
		t.Fatal("done channel not closed")
	}
}
