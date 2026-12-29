//go:build !android && !ios

package daemon

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

// loopbackPort parses a strict decimal TCP port in 1..65535.
func loopbackPort(raw string) (int, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return 0, errors.New("invalid port")
	}
	n, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || n == 0 {
		return 0, errors.New("invalid port")
	}
	return int(n), nil
}

type tunnelManager struct {
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

func newTunnelManager() *tunnelManager {
	return &tunnelManager{conns: map[net.Conn]struct{}{}}
}

func (tm *tunnelManager) add(c net.Conn) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if tm.closed {
		return false
	}
	tm.conns[c] = struct{}{}
	return true
}

func (tm *tunnelManager) remove(c net.Conn) {
	tm.mu.Lock()
	delete(tm.conns, c)
	tm.mu.Unlock()
}

func (tm *tunnelManager) closeAll() {
	tm.mu.Lock()
	tm.closed = true
	all := make([]net.Conn, 0, len(tm.conns))
	for c := range tm.conns {
		all = append(all, c)
	}
	tm.conns = map[net.Conn]struct{}{}
	tm.mu.Unlock()
	for _, c := range all {
		_ = c.Close() // best-effort shutdown of active tunnels
	}
}

// portForwardProbe checks only the daemon host's 127.0.0.1 target port.
func (s *Server) portForwardProbe(w http.ResponseWriter, r *http.Request) {
	port, err := loopbackPort(r.URL.Query().Get("port"))
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	d := net.Dialer{Timeout: 750 * time.Millisecond}
	conn, derr := d.DialContext(r.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	res := protocol.PortProbeResponse{Port: port, Reachable: derr == nil}
	if derr != nil {
		res.Error = "target port not reachable"
	} else {
		_ = conn.Close() // probe only checks reachability
	}
	s.writeJSON(w, http.StatusOK, res)
}

// bufferedConn reads through the HTTP hijacked reader so bytes pipelined
// after the upgrade request are forwarded instead of dropped.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// portForwardTunnel upgrades an authenticated HTTP request to a raw TCP
// stream to a daemon-host loopback port. The bearer stays in the
// Authorization header and is never copied into URLs or forwarded data.
func (s *Server) portForwardTunnel(w http.ResponseWriter, r *http.Request) {
	port, err := loopbackPort(r.URL.Query().Get("port"))
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "amate-tcp") {
		s.err(w, http.StatusBadRequest, "upgrade amate-tcp required")
		return
	}
	targetAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	d := net.Dialer{Timeout: 3 * time.Second}
	target, err := d.DialContext(r.Context(), "tcp", targetAddr)
	if err != nil {
		s.err(w, http.StatusBadGateway, "target port not reachable")
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = target.Close()
		s.err(w, http.StatusInternalServerError, "upgrade not supported")
		return
	}
	rawClient, rw, err := hijacker.Hijack()
	if err != nil {
		_ = target.Close()
		return
	}
	if !s.tunnels.add(target) || !s.tunnels.add(rawClient) {
		_ = target.Close()
		_ = rawClient.Close()
		return
	}
	defer func() {
		s.tunnels.remove(target)
		s.tunnels.remove(rawClient)
		_ = target.Close()
		_ = rawClient.Close()
	}()
	if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: amate-tcp\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}
	client := &bufferedConn{Conn: rawClient, r: rw.Reader}
	done := make(chan struct{}, 2)
	copyHalf := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go copyHalf(target, client)
	go copyHalf(client, target)
	<-done
	_ = target.Close()
	_ = rawClient.Close()
	<-done
}
