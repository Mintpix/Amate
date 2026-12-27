// Package mcp implements Amate's built-in MCP server: a minimal,
// spec-compliant JSON-RPC 2.0 server over stdio exposing the six
// collaboration primitives as tools. It depends only on the standard
// library plus internal/client — no external MCP SDK.
//
// Framing: LF-delimited JSON-RPC messages (the convention used by
// pi's and agy's MCP stdio servers). Records are read with
// bufio.Reader.ReadBytes so there is no 64KB token cap. Protocol
// frames go to stdout ONLY — diagnostics never touch it.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"amate/internal/client"
	"amate/internal/protocol"
	"amate/internal/version"
)

// ServerName / ServerVersion are the serverInfo fields.
const (
	ServerName      = "amate"
	ServerVersion   = version.Number
	ProtocolVersion = "2024-11-05"
)

// JSON-RPC 2.0 error codes (spec range).
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// Backend is the daemon surface tools need — *client.Client satisfies it.
type Backend interface {
	ListSessions(ctx context.Context) ([]protocol.SessionInfo, error)
	CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionInfo, error)
	SendPrompt(ctx context.Context, id, message string, steer bool) error
	Wait(ctx context.Context, id string, timeoutMS int64) (protocol.WaitResponse, error)
	SummarizeSession(ctx context.Context, id string, afterSeq int64) (*client.TurnSummary, error)
	Diff(ctx context.Context, id string) (protocol.WorkspaceDiff, error)
	Events(ctx context.Context, id string, afterSeq int64) (protocol.EventsResponse, error)
	SaveBrief(ctx context.Context, req protocol.SaveBriefRequest) (protocol.Brief, error)
	GetBrief(ctx context.Context, id string) (protocol.Brief, error)
	ListBriefs(ctx context.Context) ([]protocol.Brief, error)
}

// request is one incoming JSON-RPC message.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// response is one outgoing JSON-RPC message. ID is copied verbatim
// from the request — preserving its raw JSON type (number/string/null)
// is part of the JSON-RPC contract.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server handles one stdio MCP session.
type Server struct {
	b Backend
}

// New builds a Server on top of a Backend.
func New(b Backend) *Server { return &Server{b: b} }

// Serve reads LF-delimited JSON-RPC messages from in until EOF or ctx
// cancel and writes responses to out. Notifications (no id, and the
// initialized notification) never produce output. A malformed line
// gets a single parse-error response with a null id.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	br := bufio.NewReaderSize(in, 64*1024)
	bw := bufio.NewWriter(out)
	for {
		line, err := br.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			if herr := s.handle(ctx, strings.TrimRight(string(line), "\r\n"), bw); herr != nil {
				return fmt.Errorf("write stdout: %w", herr)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				if ferr := bw.Flush(); ferr != nil {
					return fmt.Errorf("write stdout: %w", ferr)
				}
				return nil
			}
			return fmt.Errorf("read stdin: %w", err)
		}
	}
}

// handle parses one line and writes the response (when any).
// Returns a non-nil error ONLY when the response could not be
// written — protocol errors are answered, not fatal.
//
// Error taxonomy: -32700 only when the line is not valid JSON at
// all (json.Valid fails). Any syntactically valid JSON that is not
// a proper request object — a scalar, array, missing jsonrpc, a
// non-string method, a non-echoable id, or non-object params — is
// -32600. Notifications (no id) never produce a response and never
// execute side effects.
func (s *Server) handle(ctx context.Context, line string, out *bufio.Writer) error {
	if !json.Valid([]byte(line)) {
		return s.reply(out, response{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`null`),
			Error:   &rpcError{Code: codeParseError, Message: "parse error"},
		})
	}
	// Must be a JSON object before we even decode fields —
	// checked via map[string]json.RawMessage so a huge numeric
	// id never round-trips through float64.
	if !isJSONObject(json.RawMessage(line)) {
		return s.invalidRequest(out, nil)
	}
	var req request
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		// Field type errors (e.g. "method": 123) → -32600.
		return s.invalidRequest(out, nil)
	}
	id := req.ID
	isNotification := len(id) == 0
	if req.JSONRPC != "2.0" || req.Method == "" || !validID(id) {
		return s.invalidRequest(out, id)
	}
	if isNotification {
		return nil // valid notification: never a response, never a side effect
	}
	var result any
	var rerr *rpcError
	switch req.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": ServerName, "version": ServerVersion},
		}
	case "notifications/initialized":
		return nil // defined notification shape
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": toolDefs()}
	case "tools/call":
		// params MUST be an object ({"name":…,"arguments":…}) —
		// null/absent/other types are -32600 invalid request.
		if !isJSONObject(req.Params) {
			return s.invalidRequest(out, req.ID)
		}
		result, rerr = s.callTool(ctx, req.Params)
	default:
		rerr = &rpcError{Code: codeMethodNotFound,
			Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	res := response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
	return s.reply(out, res)
}

// isJSONObject reports whether raw is a JSON object ({} or
// {"...":...}); absent, null, scalars, arrays are not.
func isJSONObject(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v map[string]json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

// invalidRequest answers -32600 with the request id when echoable.
func (s *Server) invalidRequest(out *bufio.Writer, id json.RawMessage) error {
	if !validID(id) {
		id = json.RawMessage(`null`)
	}
	return s.reply(out, response{JSONRPC: "2.0", ID: id,
		Error: &rpcError{Code: codeInvalidRequest, Message: "invalid request"}})
}

// validID accepts the JSON-RPC id types we can echo verbatim:
// string ("..."), number (leading digit or '-'), absent, or null —
// without round-tripping through float64 (a huge integer id keeps
// its exact raw form). Objects, arrays, booleans are rejected.
func validID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	s := strings.TrimSpace(string(raw))
	if s == "null" {
		return true
	}
	c := s[0]
	return c == '"' || (c >= '0' && c <= '9') || c == '-'
}

// reply serializes one frame and flushes; marshal/write/flush
// errors all propagate to Serve via handle's return.
func (s *Server) reply(out *bufio.Writer, res response) error {
	data, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		return err
	}
	if err := out.WriteByte('\n'); err != nil {
		return err
	}
	return out.Flush()
}

// callTool executes one tools/call. A tool EXECUTION failure is not
// a protocol error: it returns result with isError true (MCP spec).
func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid tools/call params"}
	}
	fn, ok := s.tools()[p.Name]
	if !ok {
		return nil, &rpcError{Code: codeInvalidParams,
			Message: fmt.Sprintf("unknown tool %q", p.Name)}
	}
	args := map[string]json.RawMessage{}
	if len(p.Arguments) > 0 {
		// An explicitly provided arguments MUST be an object —
		// null/array/scalar is -32602.
		if !isJSONObject(p.Arguments) {
			return nil, &rpcError{Code: codeInvalidParams, Message: "arguments must be an object"}
		}
		if err := json.Unmarshal(p.Arguments, &args); err != nil {
			// isJSONObject already accepted the bytes, so a failure
			// here means a params shape we cannot honor — report it
			// instead of serving an empty args map.
			return nil, &rpcError{Code: codeInvalidParams,
				Message: fmt.Sprintf("invalid arguments: %v", err)}
		}
	}
	payload, err := fn(ctx, args)
	if err != nil {
		// Argument VALIDATION failures are protocol params errors
		// (-32602); real backend EXECUTION failures are MCP tool
		// errors carried as isError results.
		var argErr *argError
		if errors.As(err, &argErr) {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return toolResult(err.Error(), true), nil
	}
	return toolResult(payload, false), nil
}

// argError marks a tool-argument validation failure (never a
// backend error): callTool maps it to -32602.
type argError struct{ msg string }

func (e *argError) Error() string { return e.msg }

func argErrf(format string, args ...any) error {
	return &argError{msg: fmt.Sprintf(format, args...)}
}

// toolResult wraps a text payload in the MCP content array.
func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

// toolFunc runs one tool and returns the JSON text payload.
type toolFunc func(ctx context.Context, args map[string]json.RawMessage) (string, error)

// param decodes one argument into out (a pointer). The key absent
// leaves out untouched; an EXPLICIT JSON null is rejected — a
// caller that passes null means something different from omitting
// the field, and silently treating it as absent hides bugs.
// Decode failures are argErrors → -32602.
func param(args map[string]json.RawMessage, name string, out any) error {
	raw, ok := args[name]
	if !ok {
		return nil
	}
	if string(raw) == "null" {
		return argErrf("argument %q: null is not allowed", name)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return argErrf("argument %q: %v", name, err)
	}
	return nil
}

func marshalText(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// tools maps tool names to implementations.
func (s *Server) tools() map[string]toolFunc {
	return map[string]toolFunc{
		"session_list":  s.toolSessionList,
		"session_spawn": s.toolSessionSpawn,
		"session_send":  s.toolSessionSend,
		"session_wait":  s.toolSessionWait,
		"session_read":  s.toolSessionRead,
		"brief_save":    s.toolBriefSave,
		"brief_get":     s.toolBriefGet,
		"brief_list":    s.toolBriefList,
	}
}

func (s *Server) toolSessionList(ctx context.Context, _ map[string]json.RawMessage) (string, error) {
	list, err := s.b.ListSessions(ctx)
	if err != nil {
		return "", err
	}
	return marshalText(list)
}

func (s *Server) toolSessionSpawn(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var (
		agent, name, cwd, worktree, baseRef, briefID, prompt, parent string
		wait                                                         bool
		timeout                                                      int64
	)
	// Omitted approval_mode defaults to auto; an explicit ""
	// is NOT the enum and errors below.
	approval := "auto"
	for _, p := range []struct {
		key string
		dst any
	}{
		{"agent", &agent}, {"name", &name}, {"cwd", &cwd},
		{"worktree_branch", &worktree}, {"base_ref", &baseRef},
		{"brief_id", &briefID}, {"approval_mode", &approval},
		{"parent_session_id", &parent}, {"prompt", &prompt},
		{"wait", &wait}, {"timeout_ms", &timeout},
	} {
		if err := param(args, p.key, p.dst); err != nil {
			return "", err
		}
	}
	switch protocol.AgentKind(agent) {
	case protocol.AgentPi, protocol.AgentAgy:
	default:
		return "", argErrf("agent must be pi|agy, got %q", agent)
	}
	if timeout < 0 {
		return "", argErrf("timeout_ms must be >= 0, got %d", timeout)
	}
	var mode protocol.ApprovalMode
	switch approval {
	case "auto":
		mode = protocol.ApprovalAuto
	case "manual":
		mode = protocol.ApprovalManual
	default:
		return "", argErrf("approval_mode must be auto|manual, got %q", approval)
	}
	// An explicitly provided but blank prompt errors BEFORE create —
	// a typo must not leave an orphan session.
	if raw, ok := args["prompt"]; ok && string(raw) != "null" && strings.TrimSpace(prompt) == "" {
		return "", argErrf("prompt is blank")
	}
	// MCP parent defaults to the caller's own session env, like the CLI.
	if parent == "" {
		parent = os.Getenv("AMATE_SESSION_ID")
	}
	info, err := s.b.CreateSession(ctx, protocol.CreateSessionRequest{
		Agent:           protocol.AgentKind(agent),
		Name:            name,
		Cwd:             cwd,
		ApprovalMode:    mode,
		WorktreeBranch:  worktree,
		BaseRef:         baseRef,
		BriefID:         briefID,
		ParentSessionID: parent,
	})
	if err != nil {
		return "", err
	}
	// prompt is taken literally — the string "-" is NOT stdin here:
	// the MCP stdin channel carries protocol frames only.
	if prompt != "" {
		if err := s.b.SendPrompt(ctx, info.ID, prompt, false); err != nil {
			return "", fmt.Errorf("spawned %s but prompt failed: %w", info.ID, err)
		}
	}
	if wait {
		res, err := s.b.Wait(ctx, info.ID, timeout)
		if err != nil {
			return "", fmt.Errorf("spawned %s but wait failed: %w", info.ID, err)
		}
		return marshalText(map[string]any{"session": info, "wait": res})
	}
	return marshalText(info)
}

func (s *Server) toolSessionSend(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var (
		id, message string
		steer, wait bool
		timeout     int64
	)
	for _, p := range []struct {
		key string
		dst any
	}{
		{"session_id", &id}, {"message", &message},
		{"steer", &steer}, {"wait", &wait}, {"timeout_ms", &timeout},
	} {
		if err := param(args, p.key, p.dst); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(message) == "" {
		return "", argErrf("session_id and message are required and must not be blank")
	}
	if timeout < 0 {
		return "", argErrf("timeout_ms must be >= 0, got %d", timeout)
	}
	if err := s.b.SendPrompt(ctx, id, message, steer); err != nil {
		return "", err
	}
	if wait {
		res, err := s.b.Wait(ctx, id, timeout)
		if err != nil {
			return "", err
		}
		return marshalText(map[string]any{"sent": true, "wait": res})
	}
	return marshalText(map[string]any{"sent": true})
}

func (s *Server) toolSessionWait(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var (
		id      string
		timeout int64
	)
	if err := param(args, "session_id", &id); err != nil {
		return "", err
	}
	if err := param(args, "timeout_ms", &timeout); err != nil {
		return "", err
	}
	if strings.TrimSpace(id) == "" {
		return "", argErrf("session_id is required")
	}
	if timeout < 0 {
		return "", argErrf("timeout_ms must be >= 0, got %d", timeout)
	}
	res, err := s.b.Wait(ctx, id, timeout)
	if err != nil {
		return "", err
	}
	return marshalText(res)
}

func (s *Server) toolSessionRead(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var (
		id       string
		mode     = "summary"
		afterSeq int64
	)
	if err := param(args, "session_id", &id); err != nil {
		return "", err
	}
	if err := param(args, "mode", &mode); err != nil {
		return "", err
	}
	if err := param(args, "after_seq", &afterSeq); err != nil {
		return "", err
	}
	if strings.TrimSpace(id) == "" {
		return "", argErrf("session_id is required")
	}
	if afterSeq < 0 {
		return "", argErrf("after_seq must be >= 0, got %d", afterSeq)
	}
	switch mode {
	case "summary":
		sum, err := s.b.SummarizeSession(ctx, id, afterSeq)
		if err != nil {
			return "", err
		}
		return marshalText(sum)
	case "diff":
		d, err := s.b.Diff(ctx, id)
		if err != nil {
			return "", err
		}
		return marshalText(d)
	case "full":
		res, err := s.b.Events(ctx, id, afterSeq)
		if err != nil {
			return "", err
		}
		return marshalText(res)
	default:
		return "", argErrf("mode must be summary|diff|full, got %q", mode)
	}
}

func (s *Server) toolBriefSave(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var req protocol.SaveBriefRequest
	if err := param(args, "id", &req.ID); err != nil {
		return "", err
	}
	if err := param(args, "title", &req.Title); err != nil {
		return "", err
	}
	if err := param(args, "goal", &req.Goal); err != nil {
		return "", err
	}
	if err := param(args, "plan_markdown", &req.PlanMarkdown); err != nil {
		return "", err
	}
	if err := param(args, "acceptance_criteria", &req.AcceptanceCriteria); err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Title) == "" {
		return "", argErrf("title is required")
	}
	b, err := s.b.SaveBrief(ctx, req)
	if err != nil {
		return "", err
	}
	return marshalText(b)
}

func (s *Server) toolBriefGet(ctx context.Context, args map[string]json.RawMessage) (string, error) {
	var id string
	if err := param(args, "id", &id); err != nil {
		return "", err
	}
	if strings.TrimSpace(id) == "" {
		return "", argErrf("id is required")
	}
	b, err := s.b.GetBrief(ctx, id)
	if err != nil {
		return "", err
	}
	return marshalText(b)
}

func (s *Server) toolBriefList(ctx context.Context, _ map[string]json.RawMessage) (string, error) {
	list, err := s.b.ListBriefs(ctx)
	if err != nil {
		return "", err
	}
	return marshalText(list)
}

// toolDefs is the tools/list payload — input schemas mirror the
// argument parsing above exactly.
func toolDefs() []map[string]any {
	obj := func(props map[string]any, required []string) map[string]any {
		// "required" is a JSON-Schema array — never null.
		if required == nil {
			required = []string{}
		}
		return map[string]any{
			"type":       "object",
			"properties": props,
			"required":   required,
		}
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	enum := func(desc string, vals ...string) map[string]any {
		e := []any{}
		for _, v := range vals {
			e = append(e, v)
		}
		return map[string]any{"type": "string", "enum": e, "description": desc}
	}
	boolean := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
	// Non-negative integer (wait timeouts, seq cursors).
	integer := func(desc string) map[string]any {
		return map[string]any{"type": "integer", "minimum": 0, "description": desc}
	}
	strs := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}

	return []map[string]any{
		{"name": "session_list", "description": "List all agent sessions on this amated daemon.",
			"inputSchema": obj(map[string]any{}, nil)},
		{"name": "session_spawn", "description": "Create a pi or agy session; pass worktree_branch to isolate parallel writers. Optionally send an initial prompt and wait for settle.",
			"inputSchema": obj(map[string]any{
				"agent":             enum("pi|agy (required)", "pi", "agy"),
				"name":              str("display name"),
				"cwd":               str("working directory"),
				"worktree_branch":   str("create an isolated git worktree — REQUIRED for parallel writers"),
				"base_ref":          str("worktree base ref, default HEAD"),
				"brief_id":          str("attach a saved brief"),
				"approval_mode":     enum("auto|manual", "auto", "manual"),
				"parent_session_id": str("parent session id"),
				"prompt":            str("initial user message"),
				"wait":              boolean("block until settled"),
				"timeout_ms":        integer("wait timeout"),
			}, []string{"agent"})},
		{"name": "session_send", "description": "Send a user message to a session (steer to queue mid-run).",
			"inputSchema": obj(map[string]any{
				"session_id": str("session id"),
				"message":    str("user message"),
				"steer":      boolean("queue while streaming"),
				"wait":       boolean("block until settled"),
				"timeout_ms": integer("wait timeout"),
			}, []string{"session_id", "message"})},
		{"name": "session_wait", "description": "Block until a session settles (done/needs_you/error/stopped) or timeout.",
			"inputSchema": obj(map[string]any{
				"session_id": str("session id"),
				"timeout_ms": integer("wait timeout"),
			}, []string{"session_id"})},
		{"name": "session_read", "description": "Read a session: summary (last turn + diff stat), diff (workspace), or full (persisted events).",
			"inputSchema": obj(map[string]any{
				"session_id": str("session id"),
				"mode":       enum("summary|diff|full", "summary", "diff", "full"),
				"after_seq":  integer("event cursor for summary|full"),
			}, []string{"session_id"})},
		{"name": "brief_save", "description": "Create/update a brief: structured plan + acceptance criteria for handoffs.",
			"inputSchema": obj(map[string]any{
				"id":                  str("brief id (server assigns when empty)"),
				"title":               str("required"),
				"goal":                str("goal statement"),
				"plan_markdown":       str("plan body"),
				"acceptance_criteria": strs("acceptance criteria"),
			}, []string{"title"})},
		{"name": "brief_get", "description": "Fetch one brief by id.",
			"inputSchema": obj(map[string]any{"id": str("brief id")}, []string{"id"})},
		{"name": "brief_list", "description": "List all briefs.",
			"inputSchema": obj(map[string]any{}, nil)},
	}
}
