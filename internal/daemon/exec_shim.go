//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"
)

// shimLookup supplies tools for Windows shim resolution; tests inject
// fixed paths while the Windows resolver consults the trusted system
// cmd.exe and an absolute-PATH node.exe scan.
type shimLookup struct {
	Node func() string
	Cmd  func() string
}

type shimCall struct {
	program string
	args    []string
}

var (
	shimBatchSetRE = regexp.MustCompile(`(?i)^@?set\s+(.*)$`)
	shimPSAssignRE = regexp.MustCompile(`^\s*\$([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:"([^"]*)"|'([^']*)')\s*$`)
	shimBatchVarRE = regexp.MustCompile(`%([A-Za-z_][A-Za-z0-9_]*)%`)
	shimPSVarRE    = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)
)

// resolveWindowsShim parses a .cmd/.bat/.ps1 shim, recognizes actual
// invocation statements that forward arguments (%* / $args), and tries
// to unwrap a verified real .exe or node.exe + script target. Unknown
// statements are never guessed at. Unresolved batch shims fall back to
// a validated, quoted cmd.exe /d /s /c invocation; unresolved ps1
// shims fail explicitly (configure a real executable path).
func resolveWindowsShim(shimPath string, content []byte, look shimLookup) resolvedExec {
	shimAbs, err := filepath.Abs(shimPath)
	if err == nil {
		shimPath = shimAbs
	}
	if !isLocalAbsolutePath(shimPath) {
		return notFoundExec("agent", shimPath,
			"shim path is not an absolute local path; configure the real executable path in Settings → Agents")
	}
	ext := strings.ToLower(filepath.Ext(shimPath))
	vars := shimVars(content, shimPath, ext)
	calls := parseShimCalls(shimPath, string(content), ext, vars)
	for _, call := range calls {
		if res, ok := resolveShimCall(shimPath, ext, call, look); ok {
			return res
		}
	}

	if ext == ".ps1" {
		return notFoundExec("agent", shimPath,
			"PowerShell shim "+shimPath+" does not contain a verifiable invocation target; configure the real executable path in Settings → Agents")
	}
	if err := validateWindowsShellArg(shimPath); err != nil {
		return notFoundExec("agent", shimPath,
			"batch shim "+shimPath+" cannot be safely invoked via cmd.exe: "+err.Error()+"; configure the real executable path in Settings → Agents")
	}
	cmd := ""
	if look.Cmd != nil {
		cmd = look.Cmd()
	}
	if cmd == "" {
		return notFoundExec("agent", shimPath,
			"batch shim "+shimPath+" target not resolved and trusted cmd.exe not found")
	}
	return resolvedExec{
		Path:        shimPath,
		CommandPath: cmd,
		CmdShim:     shimPath,
		Found:       true,
		IsShim:      true,
		Warning:     "shim target not resolved; safely invoking via trusted cmd.exe /d /s /c",
	}
}

func shimVars(content []byte, shimPath, ext string) map[string]string {
	shimDir := filepath.Dir(shimPath)
	vars := map[string]string{
		"dp0": shimDir + string(os.PathSeparator),
		"exe": ".exe",
	}
	text := string(content)
	if runtime.GOOS != "windows" {
		text = strings.ReplaceAll(text, `\`, "/")
	}
	if ext == ".ps1" {
		for line := range strings.SplitSeq(text, "\n") {
			m := shimPSAssignRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			val := m[2]
			if m[3] != "" || (m[2] == "" && strings.Contains(line, "'")) {
				val = m[3]
			}
			vars[strings.ToLower(m[1])] = expandShimValue(val, vars, shimDir, ext)
		}
		return vars
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		m := shimBatchSetRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		body := strings.TrimSpace(m[1])
		body = strings.Trim(body, `"`)
		eq := strings.IndexByte(body, '=')
		if eq <= 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(body[:eq]))
		val := expandShimValue(body[eq+1:], vars, shimDir, ext)
		vars[name] = val
	}
	return vars
}

func parseShimCalls(shimPath, content, ext string, vars map[string]string) []shimCall {
	shimDir := filepath.Dir(shimPath)
	text := content
	if runtime.GOOS != "windows" {
		text = strings.ReplaceAll(text, `\`, "/")
	}
	var calls []shimCall
	for rawLine := range strings.SplitSeq(text, "\n") {
		calls = append(calls, parseShimLine(rawLine, ext, vars, shimDir)...)
	}
	return calls
}

func parseShimLine(rawLine, ext string, vars map[string]string, shimDir string) []shimCall {
	line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
	if line == "" {
		return nil
	}
	lower := strings.ToLower(line)
	if strings.HasPrefix(lower, "rem ") || strings.HasPrefix(lower, "::") ||
		strings.HasPrefix(line, "#") {
		return nil
	}
	expanded := expandShimLine(line, vars, shimDir, ext)
	var out []shimCall
	for _, seg := range splitShimSegments(expanded) {
		if call, ok := parseShimSegment(seg, ext); ok {
			out = append(out, call)
		}
	}
	return out
}

func parseShimSegment(seg, ext string) (shimCall, bool) {
	seg = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(seg), "@"))
	tokens := tokenizeShimSegment(seg)
	if len(tokens) == 0 {
		return shimCall{}, false
	}
	tokens = normalizeShimTokens(tokens, ext)
	if len(tokens) == 0 || isShimInternalKeyword(tokens[0]) {
		return shimCall{}, false
	}
	if !validateShimMarkerPlacement(tokens, ext) {
		return shimCall{}, false
	}
	program, args, ok := shimCallArgs(tokens, ext)
	if !ok {
		return shimCall{}, false
	}
	return shimCall{program: cleanShimProgramToken(program), args: args}, true
}

func normalizeShimTokens(tokens []string, ext string) []string {
	if ext == ".ps1" {
		return stripShimKeyword(tokens, "&")
	}
	tokens = stripShimKeyword(tokens, "call")
	if len(tokens) > 0 && strings.HasPrefix(tokens[0], ":") {
		return nil
	}
	return tokens
}

func shimCallArgs(tokens []string, ext string) (string, []string, bool) {
	program := tokens[0]
	if program == "" || hasUnresolvedShimVar(program) || strings.ContainsAny(program, `&|<>`) {
		return "", nil, false
	}
	args := make([]string, 0, len(tokens))
	for _, tok := range tokens[1:] {
		if isShimRedirection(tok) || isShimMarker(tok, ext) {
			continue
		}
		if hasUnresolvedShimVar(tok) {
			return "", nil, false
		}
		args = append(args, tok)
	}
	return program, args, true
}

func resolveShimCall(shimPath, ext string, call shimCall, look shimLookup) (resolvedExec, bool) {
	if call.program == "" {
		return resolvedExec{}, false
	}
	base := strings.ToLower(filepath.Base(call.program))
	if base == "node" || base == "node.exe" || base == "node.com" {
		return resolveShimNodeCall(shimPath, call, look)
	}
	switch strings.ToLower(filepath.Ext(call.program)) {
	case ".exe", ".com":
		if !isLocalAbsolutePath(call.program) || !isExecutableFile(call.program) {
			return resolvedExec{}, false
		}
		return resolvedExec{
			Path:         shimPath,
			CommandPath:  call.program,
			PrefixArgs:   append([]string(nil), call.args...),
			Found:        true,
			IsShim:       true,
			ShimResolved: true,
		}, true
	case ".ps1":
		if ext != ".ps1" {
			return resolvedExec{}, false
		}
	}
	return resolvedExec{}, false
}

func resolveShimNodeCall(shimPath string, call shimCall, look shimLookup) (resolvedExec, bool) {
	nodePath := resolveShimNode(call.program, filepath.Dir(shimPath), look)
	if !isLocalAbsolutePath(nodePath) || !isExecutableFile(nodePath) {
		return resolvedExec{}, false
	}
	if len(call.args) == 0 {
		return resolvedExec{}, false
	}
	entry := cleanShimProgramToken(call.args[0])
	if !isLocalAbsolutePath(entry) || !isNodeScript(entry) || !isRegularFile(entry) {
		return resolvedExec{}, false
	}
	prefix := make([]string, 0, len(call.args))
	prefix = append(prefix, entry)
	prefix = append(prefix, call.args[1:]...)
	return resolvedExec{
		Path:         shimPath,
		CommandPath:  nodePath,
		PrefixArgs:   prefix,
		Found:        true,
		IsShim:       true,
		ShimResolved: true,
	}, true
}

func isNodeScript(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".mjs", ".cjs":
		return true
	}
	return false
}

func resolveShimNode(program, shimDir string, look shimLookup) string {
	base := strings.ToLower(filepath.Base(program))
	explicitPath := strings.ContainsAny(program, `/\`)
	if explicitPath {
		if isLocalAbsolutePath(program) && isExecutableFile(program) {
			return filepath.Clean(program)
		}
		return ""
	}
	adjacent := filepath.Join(shimDir, base)
	if base == "node" {
		adjacent = filepath.Join(shimDir, "node.exe")
	}
	if isLocalAbsolutePath(adjacent) && isExecutableFile(adjacent) {
		return adjacent
	}
	if look.Node != nil {
		nodePath := look.Node()
		if isLocalAbsolutePath(nodePath) && isExecutableFile(nodePath) {
			return nodePath
		}
	}
	return ""
}

func cleanShimProgramToken(tok string) string {
	if tok == "" || strings.ContainsAny(tok, "%$") {
		return tok
	}
	if strings.ContainsAny(tok, `/\`) {
		// Keep relative explicit tokens (./node.exe, tools\pi.exe)
		// distinguishable from bare commands so resolution rejects
		// them instead of treating them as a PATH/adjacent lookup.
		if isLocalAbsolutePath(tok) {
			return filepath.Clean(tok)
		}
		return tok
	}
	return tok
}

func expandShimValue(s string, vars map[string]string, shimDir, ext string) string {
	if runtime.GOOS != "windows" {
		s = strings.ReplaceAll(s, `\`, "/")
	}
	// %~dp0 includes a trailing separator by cmd definition.
	s = replaceAllFold(s, `%~dp0`, shimDir+string(os.PathSeparator))
	s = replaceAllFold(s, `${psscriptroot}`, shimDir)
	s = replaceAllFold(s, `$psscriptroot`, shimDir)
	s = replaceAllFold(s, `$basedir`, shimDir)
	if ext == ".ps1" {
		s = shimPSVarRE.ReplaceAllStringFunc(s, func(m string) string {
			name := strings.ToLower(m[1:])
			if v, ok := vars[name]; ok {
				return v
			}
			return m
		})
		return s
	}
	s = shimBatchVarRE.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.ToLower(m[1 : len(m)-1])
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
	return s
}

func expandShimLine(line string, vars map[string]string, shimDir, ext string) string {
	s := expandShimValue(line, vars, shimDir, ext)
	if runtime.GOOS != "windows" {
		s = strings.ReplaceAll(s, `\`, "/")
	}
	return s
}

func splitShimSegments(line string) []string {
	var segs []string
	start := 0
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '&' || c == '|' || c == ';' {
			segs = append(segs, line[start:i])
			start = i + 1
		}
	}
	segs = append(segs, line[start:])
	return segs
}

func tokenizeShimSegment(seg string) []string {
	var out []string
	var b strings.Builder
	started := false
	var quote byte
	flush := func() {
		if started || b.Len() > 0 {
			out = append(out, b.String())
		}
		b.Reset()
		started = false
	}
	for _, r := range seg {
		if quote != 0 {
			if byte(r) == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = byte(r)
			started = true
			continue
		}
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		b.WriteRune(r)
	}
	flush()
	return out
}

func stripShimKeyword(tokens []string, keyword string) []string {
	for len(tokens) > 0 && strings.EqualFold(tokens[0], keyword) {
		tokens = tokens[1:]
	}
	return tokens
}

func isShimInternalKeyword(tok string) bool {
	switch strings.ToLower(tok) {
	case "if", "for", "goto", "title", "echo", "set", "setlocal", "endlocal", "exit", "rem":
		return true
	}
	return false
}

func isShimRedirection(tok string) bool {
	if strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, "<") {
		return true
	}
	lower := strings.ToLower(tok)
	return strings.HasPrefix(lower, "1>") || strings.HasPrefix(lower, "2>")
}

func isShimMarker(tok, ext string) bool {
	if ext == ".ps1" {
		return tok == "$args" || tok == "@args"
	}
	return tok == "%*"
}

// validateShimMarkerPlacement accepts exactly one complete forwarding
// marker (%*, $args, or @args) with no fixed arguments after it, so
// caller arguments are always appended after shim fixed args in the
// same order as the original invocation. Redirections may follow.
func validateShimMarkerPlacement(tokens []string, ext string) bool {
	seen := false
	for _, tok := range tokens[1:] {
		if isShimRedirection(tok) {
			continue
		}
		if isShimMarker(tok, ext) {
			if seen {
				return false
			}
			seen = true
			continue
		}
		if seen {
			return false
		}
	}
	return seen
}

func hasUnresolvedShimVar(tok string) bool {
	return strings.ContainsAny(tok, "%$")
}
