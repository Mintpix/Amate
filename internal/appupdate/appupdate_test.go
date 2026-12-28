package appupdate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCheckNewerAndUpToDate(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("missing User-Agent")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := &Checker{Client: srv.Client(), APIURL: srv.URL, Current: "0.2.12"}
	body = `{"tag_name":"v0.2.14","body":"Fixes and polish","html_url":"https://example.test/v0.2.14","published_at":"2026-12-27T10:00:00Z"}`
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("newer check = %+v err=%v", rel, err)
	}
	if rel.Version != "0.2.14" || rel.Notes != "Fixes and polish" ||
		rel.URL != "https://example.test/v0.2.14" || !rel.PublishedAt.Equal(time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("release = %+v", rel)
	}
	c.Current = "0.2.14"
	rel, err = c.Check(context.Background())
	if err != nil || rel != nil {
		t.Fatalf("equal version should be up to date: %+v err=%v", rel, err)
	}
}

func TestCheckSkipsPrereleaseAndReportsHTTPError(t *testing.T) {
	var body string
	var status = http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := &Checker{Client: srv.Client(), APIURL: srv.URL, Current: "0.2.12"}
	body = `{"tag_name":"v9.9.9","prerelease":true}`
	if rel, err := c.Check(context.Background()); err != nil || rel != nil {
		t.Fatalf("prerelease must be ignored: %+v err=%v", rel, err)
	}
	status = http.StatusForbidden
	body = `{"message":"rate limit"}`
	if _, err := c.Check(context.Background()); err == nil {
		t.Fatal("expected HTTP error")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.13", "0.2.12", 1},
		{"v0.2.12", "0.2.12", 0},
		{"0.2.9", "0.2.10", -1},
		{"0.10.0", "0.9.9", 1},
		{"0.2.13-rc1", "0.2.13", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
