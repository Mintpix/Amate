//go:build !android && !ios

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMaybeForwardHookDispatches(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/hooks/agy" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"decision":"allow"}`))
	}))
	defer ts.Close()
	t.Setenv("AMATE_DAEMON_URL", ts.URL)
	t.Setenv("AMATE_SESSION_ID", "s1")
	t.Setenv("AMATE_TOKEN", "")
	var out bytes.Buffer
	handled, code := maybeForwardHook(
		[]string{"Amate.exe", "hook"},
		strings.NewReader(`{"hookEventName":"PreToolUse","toolCall":{"id":"k","name":"read"}}`),
		&out,
	)
	if !handled || code != 0 {
		t.Fatalf("handled=%v code=%d, want true/0", handled, code)
	}
	if !strings.Contains(out.String(), `"decision":"allow"`) {
		t.Fatalf("forwarded output = %q", out.String())
	}
}

func TestMaybeForwardHookIgnoresNormalLaunch(t *testing.T) {
	var out bytes.Buffer
	handled, _ := maybeForwardHook([]string{os.Args[0]}, strings.NewReader(""), &out)
	if handled {
		t.Fatal("normal launch was treated as hook dispatch")
	}
}

func TestLocalAgyHookCommand(t *testing.T) {
	got := localAgyHookCommand()
	if !strings.HasSuffix(got, " hook") {
		t.Fatalf("local hook command = %q, want executable + hook", got)
	}
	if len(got) <= len(" hook") {
		t.Fatalf("local hook command missing executable: %q", got)
	}
}
