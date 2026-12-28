//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"
)

func TestStoreAppendAndRead(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		ev, err := s.AppendEvent(protocol.Event{
			SessionID: "s1", Type: protocol.EventTextDelta, Delta: fmt.Sprintf("d%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		if ev.Seq != int64(i+1) {
			t.Fatalf("seq = %d, want %d", ev.Seq, i+1)
		}
		if ev.Timestamp.IsZero() {
			t.Fatal("timestamp not stamped")
		}
	}
	evs, err := s.ReadEventsSince("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 5 {
		t.Fatalf("got %d events, want 5", len(evs))
	}
	evs, err = s.ReadEventsSince("s1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Seq != 4 || evs[1].Seq != 5 {
		t.Fatalf("after_seq=3 got %+v", evs)
	}
}

func TestStoreSeqRecoveryAfterReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := s.AppendEvent(protocol.Event{SessionID: "sx", Type: protocol.EventTextDelta, Delta: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	// Reopen a fresh Store: seq must recover from events.jsonl itself.
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s2.AppendEvent(protocol.Event{SessionID: "sx", Type: protocol.EventTextDelta, Delta: "y"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Seq != 4 {
		t.Fatalf("seq after reopen = %d, want 4", ev.Seq)
	}
}

func TestStoreConcurrentAppend(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const n = 32
	var wg sync.WaitGroup
	seen := make(chan int64, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ev, err := s.AppendEvent(protocol.Event{
				SessionID: "conc", Type: protocol.EventTextDelta,
				Delta: fmt.Sprint(i)})
			if err != nil {
				t.Error(err)
				return
			}
			seen <- ev.Seq
		}(i)
	}
	wg.Wait()
	close(seen)
	got := map[int64]bool{}
	for seq := range seen {
		got[seq] = true
	}
	if len(got) != n {
		t.Fatalf("got %d unique seqs, want %d", len(got), n)
	}
	for i := int64(1); i <= n; i++ {
		if !got[i] {
			t.Fatalf("missing seq %d", i)
		}
	}
	evs, _ := s.ReadEventsSince("conc", 0)
	if len(evs) != n {
		t.Fatalf("persisted %d events, want %d", len(evs), n)
	}
}

func TestStoreLongLines(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 2<<20) // 2 MiB single event
	if _, err := s.AppendEvent(protocol.Event{
		SessionID: "big", Type: protocol.EventTextDone, Text: big}); err != nil {
		t.Fatal(err)
	}
	evs, err := s.ReadEventsSince("big", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Text != big {
		t.Fatalf("long line round-trip failed: %d events", len(evs))
	}
}

func TestStoreSessionMeta(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.SessionInfo{
		ID: "sess-1", Name: "test", Agent: protocol.AgentPi,
		Status: protocol.StatusRunning, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := s.SaveSession(info); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSession("sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "test" || got.Agent != protocol.AgentPi || got.Status != protocol.StatusRunning {
		t.Fatalf("meta round-trip: %+v", got)
	}
	all, err := s.LoadSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != "sess-1" {
		t.Fatalf("LoadSessions: %+v", all)
	}
}

func TestStoreBriefs(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := protocol.Brief{ID: "b1", Title: "Plan", AcceptanceCriteria: []string{"a", "b"}}
	if err := s.SaveBrief(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBrief("b1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Plan" || len(got.AcceptanceCriteria) != 2 {
		t.Fatalf("brief round-trip: %+v", got)
	}
	// Update bumps UpdatedAt.
	time.Sleep(time.Millisecond)
	b.Title = "Plan v2"
	if err := s.SaveBrief(b); err != nil {
		t.Fatal(err)
	}
	got2, _ := s.GetBrief("b1")
	if got2.Title != "Plan v2" || !got2.UpdatedAt.After(got.UpdatedAt) {
		t.Fatalf("brief update: %+v vs %+v", got2, got)
	}
	list, err := s.ListBriefs()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListBriefs: %v %+v", err, list)
	}
}

func TestStoreRejectsBadIDs(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../x", "a/b", ".hidden", "a b", strings.Repeat("x", 200)} {
		if _, err := s.AppendEvent(protocol.Event{SessionID: id, Type: protocol.EventTextDelta}); err == nil {
			t.Errorf("AppendEvent(%q) accepted", id)
		}
		if err := s.SaveSession(protocol.SessionInfo{ID: id}); err == nil {
			t.Errorf("SaveSession(%q) accepted", id)
		}
		if err := s.SaveBrief(protocol.Brief{ID: id}); err == nil {
			t.Errorf("SaveBrief(%q) accepted", id)
		}
	}
}

func TestStoreCreateSessionRefusesExistingID(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orig := protocol.SessionInfo{ID: "s-dup", Name: "Original", Agent: protocol.AgentPi,
		Status: protocol.StatusStopped}
	if err := s.CreateSession(orig); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(protocol.SessionInfo{ID: "s-dup", Name: "Overwrite"}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second CreateSession err = %v, want os.ErrExist", err)
	}
	got, err := s.LoadSession("s-dup")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Original" {
		t.Fatalf("existing session overwritten: %+v", got)
	}
}

func TestStoreLoadSessionRejectsMismatchedMetadataID(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(protocol.SessionInfo{ID: "s-real", Name: "real", Agent: protocol.AgentPi}); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(s.Dir(), "sessions", "s-other")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(protocol.SessionInfo{ID: "s-real", Name: "spoofed", Agent: protocol.AgentPi})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "meta.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSession("s-other"); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("LoadSession mismatch err = %v, want metadata-id rejection", err)
	}
	rows, incomplete, err := s.LoadSessionsChecked()
	if err != nil {
		t.Fatal(err)
	}
	if !incomplete {
		t.Fatal("mismatched metadata was not reported as incomplete")
	}
	if len(rows) != 1 || rows[0].ID != "s-real" {
		t.Fatalf("checked rows = %+v, want only the real session", rows)
	}
}

func TestStoreLoadSessionsCheckedReportsCorruptEntry(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(protocol.SessionInfo{ID: "s-ok", Name: "ok", Agent: protocol.AgentPi}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir(), "sessions", "s-bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "sessions", "s-bad", "meta.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, incomplete, err := s.LoadSessionsChecked()
	if err != nil {
		t.Fatal(err)
	}
	if !incomplete || len(rows) != 1 || rows[0].ID != "s-ok" {
		t.Fatalf("checked load = rows %+v incomplete %v", rows, incomplete)
	}
}
