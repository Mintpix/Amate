// Package sshconfig parses metadata-only host entries from an explicit
// OpenSSH client configuration path. It never reads private key files or
// key-related directives.
package sshconfig

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	maxFileBytes = 256 << 10
	maxHosts     = 512
	maxValueLen  = 256
)

// Host is one concrete SSH config alias and its connection metadata.
type Host struct {
	Alias    string `json:"alias"`
	HostName string `json:"host_name,omitempty"`
	User     string `json:"user,omitempty"`
	Port     string `json:"port,omitempty"`
	Source   string `json:"source,omitempty"`
}

// ParseFile reads metadata-only host entries from an explicit regular file
// path with a 256 KiB cap.
func ParseFile(path string) ([]Host, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("ssh config path is empty")
	}
	if hasDotTraversal(path) {
		return nil, errors.New("ssh config path must not contain dot components")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat ssh config: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("ssh config must be a regular file")
	}
	if info.Size() > maxFileBytes {
		return nil, errors.New("ssh config exceeds size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ssh config: %w", err)
	}
	hosts, parseErr := Parse(io.LimitReader(f, maxFileBytes+1), path)
	if closeErr := f.Close(); parseErr == nil && closeErr != nil {
		return nil, fmt.Errorf("close ssh config: %w", closeErr)
	}
	return hosts, parseErr
}

// Parse parses concrete Host blocks from r. Wildcard/negated Host patterns,
// Match/Include directives and options after an unsupported Host line are
// skipped. Only HostName, User and Port metadata are retained.
func Parse(r io.Reader, source string) ([]Host, error) {
	limited := &limitedReader{r: r, remaining: maxFileBytes}
	sc := bufio.NewScanner(limited)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	var hosts []Host
	var cur *Host
	activeBlock := false
	flush := func() {
		if cur != nil && activeBlock {
			if len(hosts) < maxHosts {
				hosts = append(hosts, *cur)
			}
		}
		cur = nil
	}
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := splitDirective(line)
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "host":
			flush()
			alias, concrete := concreteAlias(value)
			if !concrete {
				activeBlock = false
				continue
			}
			activeBlock = true
			cur = &Host{Alias: alias, Source: source}
		case "match", "include":
			// Unsupported matching/include directives end the active block;
			// included files are never followed, even if configured.
			flush()
			activeBlock = false
		case "hostname":
			if cur != nil && activeBlock {
				if v, ok := cleanValue(value); ok {
					cur.HostName = v
				}
			}
		case "user":
			if cur != nil && activeBlock {
				if v, ok := cleanValue(value); ok {
					cur.User = v
				}
			}
		case "port":
			if cur != nil && activeBlock {
				if v, ok := cleanPort(value); ok {
					cur.Port = v
				}
			}
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read ssh config: %w", err)
	}
	if limited.exceeded {
		return nil, errors.New("ssh config exceeds size limit")
	}
	if lineNo == 0 {
		return nil, nil
	}
	return hosts, nil
}

type limitedReader struct {
	r         io.Reader
	remaining int
	exceeded  bool
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		l.exceeded = true
		return 0, io.EOF
	}
	if len(p) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.r.Read(p)
	l.remaining -= n
	return n, err
}

func hasDotTraversal(path string) bool {
	normalized := strings.ReplaceAll(path, "\\", "/")
	for part := range strings.SplitSeq(normalized, "/") {
		if part == "." || part == ".." {
			return true
		}
	}
	return false
}

func splitDirective(line string) (string, string, bool) {
	idx := strings.IndexAny(line, " \t=")
	if idx < 0 {
		return line, "", true
	}
	key := line[:idx]
	rest := strings.TrimSpace(line[idx:])
	rest = strings.TrimLeft(rest, "=")
	rest = strings.TrimSpace(rest)
	return key, rest, key != ""
}

func concreteAlias(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "*?!") {
		return "", false
	}
	// Multiple aliases on one Host line are ambiguous for form prefill.
	if strings.ContainsAny(value, " \t") {
		return "", false
	}
	if len(value) > maxValueLen || strings.ContainsAny(value, "\x00\r\n") {
		return "", false
	}
	return value, true
}

func cleanValue(value string) (string, bool) {
	v := strings.TrimSpace(value)
	if v == "" || len(v) > maxValueLen || strings.ContainsAny(v, "\x00\r\n\"'") {
		return "", false
	}
	// Reject whitespace-bearing values; metadata values must be single tokens.
	if strings.ContainsAny(v, " \t") {
		return "", false
	}
	return v, true
}

func cleanPort(value string) (string, bool) {
	v := strings.TrimSpace(value)
	if v == "" || len(v) > 5 || strings.ContainsAny(v, "\x00\r\n") {
		return "", false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}
