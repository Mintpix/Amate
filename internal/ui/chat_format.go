package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"amate/internal/protocol"
)

// cleanAssistantText trims trailing spaces and collapses whitespace-only
// placeholder lines while preserving a single blank Markdown separator.
func cleanAssistantText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		if strings.Trim(line, " \t\u200b\ufeff") == "" {
			if len(out) == 0 || blank {
				continue
			}
			blank = true
			out = append(out, "")
			continue
		}
		blank = false
		out = append(out, strings.TrimRight(line, " \t"))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// toolArgPreview returns a short human-readable summary of a tool call
// for the collapsed card header. JSON objects surface their primary
// command/path/pattern instead of raw braces.
func toolArgPreview(toolName, raw string) string {
	_ = toolName
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	obj := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &obj); err == nil && obj != nil {
		if v := firstScalar(obj, "command", "cmd", "script", "shell"); v != "" {
			return collapseOneLine(v)
		}
		pattern := firstScalar(obj, "pattern", "query", "regex", "search")
		path := firstScalar(obj, "path", "file_path", "filePath", "file", "target", "notebook_path")
		if pattern != "" {
			if path != "" {
				return collapseOneLine(pattern + " in " + path)
			}
			return collapseOneLine(pattern)
		}
		if path != "" {
			return collapseOneLine(path)
		}
		if v := firstScalar(obj, "url", "uri"); v != "" {
			return collapseOneLine(v)
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, 2)
		for _, k := range keys {
			v, ok := scalarString(obj[k])
			if !ok {
				continue
			}
			parts = append(parts, k+"="+collapseOneLine(v))
			if len(parts) == 2 {
				break
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " · ")
		}
		return "…"
	}
	if strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "{") {
		return "…"
	}
	return collapseOneLine(raw)
}

// prettyToolArgs formats JSON args for the expanded tool card and the
// tool-permission preview; non-JSON text is trimmed and kept readable.
func prettyToolArgs(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "(no arguments)"
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err == nil {
		return buf.String()
	}
	return raw
}

func firstScalar(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := scalarString(obj[key]); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return fmt.Sprintf("%g", x), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case nil:
		return "", false
	default:
		return "", false
	}
}

func collapseOneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// approvalKindLabel separates agent questions from tool permission
// requests in both pending cards and the answered timeline trace.
func approvalKindLabel(kind protocol.ApprovalRequestKind) string {
	switch kind {
	case protocol.ApprovalToolPermission:
		return "Tool permission"
	case protocol.ApprovalForm:
		return "Question form"
	case protocol.ApprovalPlanReview:
		return "Plan review"
	}
	return "Agent question"
}

// approvalQuestionSummary picks a concise title for a pending question
// or its answered history record.
func approvalQuestionSummary(req *protocol.ApprovalRequest) string {
	if req == nil {
		return "Question"
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		return title
	}
	switch req.Kind {
	case protocol.ApprovalSelect:
		return "Choose an option"
	case protocol.ApprovalConfirm:
		return "Confirm action"
	case protocol.ApprovalInput:
		return "Answer the agent"
	case protocol.ApprovalEditor:
		return "Write a response"
	case protocol.ApprovalToolPermission:
		if name := strings.TrimSpace(req.ToolName); name != "" {
			return "Allow tool " + name + "?"
		}
		return "Tool permission"
	case protocol.ApprovalForm:
		return "Answer the questions"
	case protocol.ApprovalPlanReview:
		return "Review the plan"
	default:
		return "Agent question"
	}
}

// approvalAnswerText renders the user's decision in a compact,
// human-readable form for the answered timeline record.
func approvalAnswerText(kind protocol.ApprovalRequestKind, allow bool, value string, cancelled bool) string {
	if cancelled {
		return "Cancelled"
	}
	switch kind {
	case protocol.ApprovalConfirm:
		if allow {
			return "Yes"
		}
		return "No"
	case protocol.ApprovalToolPermission:
		if allow {
			return "Allowed"
		}
		return "Denied"
	default:
		if v := strings.TrimSpace(value); v != "" {
			return v
		}
		if allow {
			return "Answered"
		}
		return "Declined"
	}
}
