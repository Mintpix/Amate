//go:build !android && !ios

package daemon

import (
	"testing"

	"amate/internal/protocol"
)

// Persisted non-live sessions must report stopped even when the last
// snapshot on disk was written while the process was still running.
func TestStoredHistoryReportsStoppedStatus(t *testing.T) {
	ts, mgr := testServer(t, "")
	info := mustCreateSessionAt(t, ts.URL+"/api/v1/sessions", map[string]any{
		"agent": "pi", "cwd": t.TempDir(),
	})
	mustStopSession(t, ts.URL, info.ID)
	stale := info
	stale.Status = protocol.StatusRunning
	stale.NeedsYouReason = "tool approval"
	if err := mgr.Store().SaveSession(stale); err != nil {
		t.Fatal(err)
	}
	var one protocol.SessionInfo
	if code := getJSON(t, ts.URL+"/api/v1/sessions/"+info.ID, "", &one); code != 200 {
		t.Fatalf("get stored session status = %d", code)
	}
	if one.Status != protocol.StatusStopped || one.NeedsYouReason != "" {
		t.Fatalf("single history = %+v", one)
	}
	var list protocol.SessionsResponse
	if code := getJSON(t, ts.URL+"/api/v1/sessions?include_stopped=1", "", &list); code != 200 {
		t.Fatalf("list history status = %d", code)
	}
	found := false
	for _, s := range list.Sessions {
		if s.ID != info.ID {
			continue
		}
		found = true
		if s.Status != protocol.StatusStopped || s.NeedsYouReason != "" {
			t.Fatalf("listed history = %+v", s)
		}
	}
	if !found {
		t.Fatal("stopped session missing from include_stopped list")
	}
}
