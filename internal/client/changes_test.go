package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A half-open events stream that stops sending lines must surface as a
// timeout error instead of silently disabling refreshes forever.
func TestStreamSessionsChangedIdleTimeout(t *testing.T) {
	old := streamIdleTimeout
	streamIdleTimeout = 120 * time.Millisecond
	t.Cleanup(func() { streamIdleTimeout = old })

	opened := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(opened)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cli := New(srv.URL, "")
	errCh := make(chan error, 1)
	go func() {
		errCh <- cli.StreamSessionsChanged(ctx, nil, nil)
	}()
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("stream never opened")
	}
	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "idle") {
			t.Fatalf("stream error = %v, want idle timeout", err)
		}
	case <-ctx.Done():
		t.Fatal("stalled events stream did not time out")
	}
}
