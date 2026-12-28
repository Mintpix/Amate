package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"amate/internal/protocol"
)

// ListConversations must page past the old 20,000-row cutoff rather
// than silently truncating a large store.
func TestListConversationsPagesBeyondOldCutoff(t *testing.T) {
	const total = 20150
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		end := min(offset+limit, total)
		rows := make([]protocol.SessionInfo, 0, end-offset)
		for i := offset; i < end; i++ {
			rows = append(rows, protocol.SessionInfo{ID: fmt.Sprintf("s-%05d", i), Agent: protocol.AgentPi})
		}
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: rows, Total: total, HasMore: end < total,
		})
	}))
	defer ts.Close()
	rows, err := New(ts.URL, "").ListConversations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != total {
		t.Fatalf("got %d rows, want %d", len(rows), total)
	}
	if rows[len(rows)-1].ID != fmt.Sprintf("s-%05d", total-1) {
		t.Fatalf("last row = %q", rows[len(rows)-1].ID)
	}
}

// A collection that shifts while paging must not return a list with a
// hole: the client retries, then errors so the caller keeps the prior
// snapshot instead of interpreting missing rows as deletions.
func TestListConversationsRejectsUnstableSnapshot(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		total := 10
		if offset > 0 {
			total = 11 // shift between pages
		}
		rows := []protocol.SessionInfo{{ID: fmt.Sprintf("s-%d-%d", offset, calls)}}
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: rows, Total: total, HasMore: offset == 0,
		})
	}))
	defer ts.Close()
	if _, err := New(ts.URL, "").ListConversations(context.Background()); err == nil {
		t.Fatal("unstable pagination returned a snapshot")
	}
}

// A server that claims more rows but returns an empty page must be an
// error, never an empty/truncated success that clears the sidebar.
func TestListConversationsRejectsEmptyHasMorePage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: []protocol.SessionInfo{}, Total: 3, HasMore: true,
		})
	}))
	defer ts.Close()
	if _, err := New(ts.URL, "").ListConversations(context.Background()); err == nil {
		t.Fatal("empty HasMore page returned a snapshot")
	}
}

// An overlapping/duplicate page triggers a retry; if the retry is
// stable the complete list is returned.
func TestListConversationsRetriesOnDuplicatePage(t *testing.T) {
	attempt := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset == 0 {
			attempt++
		}
		var rows []protocol.SessionInfo
		if offset == 0 {
			rows = []protocol.SessionInfo{{ID: "a"}, {ID: "b"}}
		} else if attempt == 1 {
			rows = []protocol.SessionInfo{{ID: "b"}, {ID: "c"}}
		} else {
			rows = []protocol.SessionInfo{{ID: "c"}}
		}
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: rows, Total: 3, HasMore: offset == 0,
		})
	}))
	defer ts.Close()
	rows, err := New(ts.URL, "").ListConversations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || attempt != 2 {
		t.Fatalf("rows=%d attempt=%d, want 3 and 2", len(rows), attempt)
	}
}

// Same total but overlapping page contents must not be accepted even
// though the deduplicated count could otherwise equal total.
func TestListConversationsRejectsSameTotalOverlap(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var rows []protocol.SessionInfo
		if offset == 0 {
			rows = []protocol.SessionInfo{{ID: "a"}, {ID: "b"}}
		} else {
			rows = []protocol.SessionInfo{{ID: "a"}, {ID: "c"}}
		}
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: rows, Total: 3, HasMore: offset == 0,
		})
	}))
	defer ts.Close()
	if _, err := New(ts.URL, "").ListConversations(context.Background()); err == nil {
		t.Fatal("same-total overlap returned a snapshot")
	}
}

// Changing total between pages retries from the start and succeeds
// once the collection is stable.
func TestListConversationsRetriesAfterTotalChange(t *testing.T) {
	attempt := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset == 0 {
			attempt++
		}
		if attempt == 1 {
			if offset == 0 {
				_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
					Sessions: []protocol.SessionInfo{{ID: "a"}}, Total: 2, HasMore: true,
				})
			} else {
				_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
					Sessions: []protocol.SessionInfo{{ID: "c"}}, Total: 3, HasMore: false,
				})
			}
			return
		}
		var rows []protocol.SessionInfo
		if offset == 0 {
			rows = []protocol.SessionInfo{{ID: "a"}}
		} else {
			rows = []protocol.SessionInfo{{ID: "b"}}
		}
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: rows, Total: 2, HasMore: offset == 0,
		})
	}))
	defer ts.Close()
	rows, err := New(ts.URL, "").ListConversations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" || attempt != 2 {
		t.Fatalf("rows=%+v attempt=%d, want a,b on attempt 2", rows, attempt)
	}
}

// Incomplete daemon metadata must surface as an error, not a list that
// looks like missing conversations were deleted.
func TestListConversationsRejectsIncompleteStore(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.SessionsResponse{
			Sessions: []protocol.SessionInfo{{ID: "a"}}, Total: 1, Incomplete: true,
		})
	}))
	defer ts.Close()
	if _, err := New(ts.URL, "").ListConversations(context.Background()); err == nil {
		t.Fatal("incomplete store returned a snapshot")
	}
}
