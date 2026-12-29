//go:build !android && !ios

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"amate/internal/version"
)

func TestCheckUpdateJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("missing User-Agent")
		}
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","body":"notes","html_url":"https://example.test/v9.9.9"}`))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	available, err := checkUpdate(context.Background(), "0.1.0", srv.URL, &buf)
	if err != nil || !available {
		t.Fatalf("available=%v err=%v", available, err)
	}
	var st updateStatus
	if err := json.Unmarshal(buf.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.Latest != "9.9.9" || st.Current != "0.1.0" || st.URL == "" || st.Notes != "notes" {
		t.Fatalf("status = %+v", st)
	}
}

func TestCheckUpdateExitBoundariesAndVersion(t *testing.T) {
	upToDate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v0.1.0"}`))
	}))
	defer upToDate.Close()
	newer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","html_url":"https://example.test/v9.9.9"}`))
	}))
	defer newer.Close()

	oldURL := checkUpdateURL
	defer func() { checkUpdateURL = oldURL }()
	oldStdout := os.Stdout
	capture := func(runFn func() error) (string, error) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		runErr := runFn()
		_ = w.Close()
		os.Stdout = oldStdout
		out, _ := io.ReadAll(r)
		_ = r.Close()
		return string(out), runErr
	}
	stderr := log.New(io.Discard, "", 0)

	checkUpdateURL = upToDate.URL
	out, err := capture(func() error { return run(context.Background(), []string{"--check-update"}, stderr) })
	if err != nil {
		t.Fatalf("up-to-date check-update err=%v", err)
	}
	if !strings.Contains(out, `"available":false`) {
		t.Fatalf("up-to-date output = %q", out)
	}

	checkUpdateURL = newer.URL
	out, err = capture(func() error { return run(context.Background(), []string{"--check-update"}, stderr) })
	if err != errUpdateAvailable {
		t.Fatalf("update-available err=%v, want errUpdateAvailable", err)
	}
	if !strings.Contains(out, `"available":true`) || !strings.Contains(out, `"url":"https://example.test/v9.9.9"`) {
		t.Fatalf("update output = %q", out)
	}

	out, err = capture(func() error { return run(context.Background(), []string{"--version"}, stderr) })
	if err != nil || strings.TrimSpace(out) != version.Number {
		t.Fatalf("--version out=%q err=%v want %q", out, err, version.Number)
	}
}
