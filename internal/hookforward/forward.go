// Package hookforward implements the agent hook stdio forwarder used by
// both the CLI and the desktop executable's early hook dispatch.
package hookforward

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Forward reads one hook event JSON document from in, posts it to the
// daemon, and writes the daemon's result to out. It always follows the
// hook exit-code contract: callers exit 0 even when the result is an
// explicit deny, because a non-zero exit fails open.
//
// Env (injected by the agy session adapter):
//
//	AMATE_DAEMON_URL — daemon base URL, e.g. http://127.0.0.1:7777
//	AMATE_SESSION_ID — owning session
//	AMATE_TOKEN      — bearer token (optional)
//
// writeLine writes one hook response line. A stdout write failure cannot
// change the exit-0 hook contract.
func writeLine(out io.Writer, s string) {
	_, _ = io.WriteString(out, s+"\n")
}

func Forward(in io.Reader, out io.Writer) {
	daemonURL := os.Getenv("AMATE_DAEMON_URL")
	sessionID := os.Getenv("AMATE_SESSION_ID")
	token := os.Getenv("AMATE_TOKEN")

	payload, err := io.ReadAll(in)
	if err != nil {
		// Read was interrupted mid-event: we cannot know whether
		// this was a PreToolUse, so fail closed (deny) — never
		// emit "{}" for a partial event.
		writeLine(out, `{"decision":"deny","reason":"hook input read failed"}`)
		return
	}
	if len(bytes.TrimSpace(payload)) == 0 {
		writeLine(out, "{}")
		return
	}

	// The agy event name lives inside the payload as hookEventName.
	var head struct {
		Event string `json:"hookEventName"`
	}
	parseOK := json.Unmarshal(payload, &head) == nil
	isPreTool := head.Event == "PreToolUse" || !parseOK

	writeFailClosed := func(reason string) {
		if isPreTool {
			res, _ := json.Marshal(map[string]any{
				"decision": "deny", "reason": reason})
			writeLine(out, string(res))
		} else {
			writeLine(out, "{}")
		}
	}

	if !parseOK {
		// Cannot read the event name — it may be a PreToolUse. Fail
		// closed (deny) BEFORE forwarding anything to the daemon.
		writeFailClosed("unparseable hook payload")
		return
	}

	if daemonURL == "" {
		writeFailClosed("AMATE_DAEMON_URL unset")
		return
	}

	body := map[string]any{
		"session_id": sessionID,
		"event":      head.Event,
		"payload":    json.RawMessage(payload),
	}
	data, err := json.Marshal(body)
	if err != nil {
		writeFailClosed(err.Error())
		return
	}

	req, err := http.NewRequest("POST", daemonURL+"/api/v1/hooks/agy", bytes.NewReader(data))
	if err != nil {
		writeFailClosed(err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// PreToolUse in manual mode blocks on a human decision, so allow a
	// long but bounded wait (hooks.json gives the command 600s).
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		writeFailClosed("daemon unreachable: " + err.Error())
		return
	}
	defer func() { _ = resp.Body.Close() }() // best-effort release
	resBody, err := io.ReadAll(resp.Body)
	if err != nil {
		writeFailClosed(err.Error())
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeFailClosed(fmt.Sprintf("daemon status %d", resp.StatusCode))
		return
	}
	resBody = bytes.TrimSpace(resBody)
	if !ValidHookResult(resBody, head.Event == "PreToolUse") {
		writeFailClosed("daemon returned an invalid hook result")
		return
	}
	writeLine(out, string(resBody))
}

// ValidHookResult checks the daemon answered with a JSON object, and
// for PreToolUse that it carries a usable `decision` enum — anything
// else would fail open inside agy.
func ValidHookResult(body []byte, isPreTool bool) bool {
	res := map[string]any{}
	if err := json.Unmarshal(body, &res); err != nil {
		return false
	}
	if res == nil { // JSON `null`
		return false
	}
	if !isPreTool {
		return true
	}
	switch res["decision"] {
	case "allow", "deny", "ask", "force_ask":
		return true
	}
	return false
}
