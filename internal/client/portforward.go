package client

import (
	"bufio"
	"context"
	cryptorand "crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"amate/internal/protocol"
)

const (
	DefaultLoopbackProbeBase = 2 * time.Second
	DefaultLoopbackProbeMax  = 30 * time.Second
)

// LoopbackOptions configures one client-side loopback port forwarder.
type LoopbackOptions struct {
	// LocalPort is the desired 127.0.0.1 port; zero picks a free port.
	LocalPort int
	// ProbeBase and ProbeMax override the 2s→30s probe backoff.
	ProbeBase time.Duration
	ProbeMax  time.Duration
	// DialTimeout bounds daemon tunnel handshakes (default 5s).
	DialTimeout time.Duration
	// OnStatus observes state transitions from background goroutines.
	OnStatus func(protocol.LoopbackStatus)

	probe func(ctx context.Context, targetPort int) (bool, string, error)
}

type loopbackForward struct {
	owner      *Client
	id         string
	targetPort int
	listener   net.Listener
	localAddr  string
	ctx        context.Context
	cancel     context.CancelFunc
	opts       LoopbackOptions

	mu      sync.Mutex
	status  protocol.LoopbackStatus
	conns   map[net.Conn]struct{}
	closed  bool
	once    sync.Once
	wg      sync.WaitGroup
	connWG  sync.WaitGroup
	done    chan struct{}
	probeFn func(ctx context.Context, targetPort int) (bool, string, error)
}

// LoopbackForward is an active loopback listener forwarding TCP streams
// through the daemon's authenticated loopback tunnel.
type LoopbackForward = loopbackForward

// LoopbackControl is the UI-facing handle of one running forwarder.
type LoopbackControl interface {
	Status() protocol.LoopbackStatus
	Cancel()
	Wait()
}

// StartLoopback starts a loopback forwarder and returns its control handle.
func (c *Client) StartLoopback(ctx context.Context, targetPort int, opts LoopbackOptions) (LoopbackControl, error) {
	return c.StartLoopbackForward(ctx, targetPort, opts)
}

// ProbePort checks whether a daemon-host loopback port is reachable.
func (c *Client) ProbePort(ctx context.Context, port int) (protocol.PortProbeResponse, error) {
	var res protocol.PortProbeResponse
	path := "/api/v1/port-forwards/probe?port=" + strconv.Itoa(port)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &res); err != nil {
		return protocol.PortProbeResponse{}, err
	}
	return res, nil
}

func loopbackForwardID() string {
	var b [6]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return "fw" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "fw" + hex.EncodeToString(b[:])
}

// NextLoopbackProbeDelay computes the capped exponential probe backoff.
func NextLoopbackProbeDelay(attempt int, base, maxDelay time.Duration) time.Duration {
	if base <= 0 {
		base = DefaultLoopbackProbeBase
	}
	if maxDelay <= 0 {
		maxDelay = DefaultLoopbackProbeMax
	}
	if maxDelay < base {
		maxDelay = base
	}
	d := base
	for i := 1; i < attempt && d < maxDelay; i++ {
		if d > maxDelay/2 {
			return maxDelay
		}
		d *= 2
	}
	if d > maxDelay {
		return maxDelay
	}
	return d
}

// StartLoopbackForward binds 127.0.0.1 (never a LAN/wildcard address),
// probes the daemon-host loopback target with capped 2s→30s backoff,
// and forwards accepted connections through an authenticated HTTP
// upgrade tunnel. The daemon bearer stays only in the Authorization
// header and never appears in statuses or errors.
func (c *Client) StartLoopbackForward(ctx context.Context, targetPort int, opts LoopbackOptions) (*LoopbackForward, error) {
	if targetPort < 1 || targetPort > 65535 {
		return nil, fmt.Errorf("target port out of range")
	}
	if opts.LocalPort < 0 || opts.LocalPort > 65535 {
		return nil, fmt.Errorf("local port out of range")
	}
	if opts.ProbeBase <= 0 {
		opts.ProbeBase = DefaultLoopbackProbeBase
	}
	if opts.ProbeMax <= 0 {
		opts.ProbeMax = DefaultLoopbackProbeMax
	}
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 5 * time.Second
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(opts.LocalPort)))
	if err != nil {
		return nil, fmt.Errorf("bind local loopback port: %w", err)
	}
	fctx, cancel := context.WithCancel(ctx)
	now := time.Now().UTC()
	status := protocol.LoopbackStatus{
		ID: loopbackForwardID(), TargetPort: targetPort,
		LocalAddr: ln.Addr().String(), State: "probing", UpdatedAt: now,
	}
	f := &LoopbackForward{
		owner: c, id: status.ID, targetPort: targetPort, listener: ln, localAddr: status.LocalAddr,
		ctx: fctx, cancel: cancel, opts: opts, status: status,
		conns: map[net.Conn]struct{}{}, done: make(chan struct{}),
	}
	if opts.probe != nil {
		f.probeFn = opts.probe
	} else {
		f.probeFn = f.clientProbe
	}
	f.setStatus(func(s *protocol.LoopbackStatus) { s.State = "probing" })
	f.wg.Add(2)
	go f.probeLoop()
	go f.acceptLoop()
	go func() {
		<-f.ctx.Done()
		f.shutdownResources()
		f.setStatus(func(s *protocol.LoopbackStatus) {
			if s.State != "error" {
				s.State = "stopped"
			}
			s.LastError = ""
		})
	}()
	go func() {
		f.wg.Wait()
		f.connWG.Wait()
		close(f.done)
	}()
	return f, nil
}

func (f *LoopbackForward) clientProbe(ctx context.Context, targetPort int) (bool, string, error) {
	res, err := f.client().ProbePort(ctx, targetPort)
	if err != nil {
		if isAuthHTTPError(err) {
			return false, "host rejected the request", nil
		}
		return false, "daemon unreachable", nil
	}
	if !res.Reachable {
		return false, "target port not reachable", nil
	}
	return true, "", nil
}

func isAuthHTTPError(err error) bool {
	he, ok := err.(*HTTPError)
	return ok && he.IsUnauthorized()
}

// client returns the owning client stored via a private field trick:
// LoopbackForward keeps it explicitly below.
func (f *LoopbackForward) client() *Client { return f.owner }

func (f *LoopbackForward) setStatus(update func(*protocol.LoopbackStatus)) {
	f.mu.Lock()
	update(&f.status)
	f.status.UpdatedAt = time.Now().UTC()
	snap := f.status
	cb := f.opts.OnStatus
	f.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

// Status returns a copy of the forwarder's current state.
func (f *LoopbackForward) Status() protocol.LoopbackStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

// LocalAddr is the bound loopback address.
func (f *LoopbackForward) LocalAddr() string { return f.localAddr }

// Cancel stops the listener, closes all active connections, and exits
// background goroutines. It never blocks the caller.
func (f *LoopbackForward) Cancel() {
	f.once.Do(func() {
		f.cancel()
		f.shutdownResources()
		f.setStatus(func(s *protocol.LoopbackStatus) {
			if s.State != "error" {
				s.State = "stopped"
			}
			s.LastError = ""
		})
	})
}

// Wait blocks until all forwarder goroutines have exited.
func (f *LoopbackForward) Wait() { <-f.done }

// Done is closed once cleanup completes.
func (f *LoopbackForward) Done() <-chan struct{} { return f.done }

func (f *LoopbackForward) shutdownResources() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	conns := make([]net.Conn, 0, len(f.conns))
	for c := range f.conns {
		conns = append(conns, c)
	}
	f.mu.Unlock()
	_ = f.listener.Close()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (f *LoopbackForward) trackConn(c net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	f.conns[c] = struct{}{}
	return true
}

func (f *LoopbackForward) untrackConn(c net.Conn) {
	f.mu.Lock()
	delete(f.conns, c)
	f.mu.Unlock()
}

func (f *LoopbackForward) probeLoop() {
	defer f.wg.Done()
	attempts := 0
	for {
		if f.ctx.Err() != nil {
			return
		}
		reachable, msg, err := f.probeFn(f.ctx, f.targetPort)
		if f.ctx.Err() != nil {
			return
		}
		if err == nil && reachable {
			f.setStatus(func(s *protocol.LoopbackStatus) {
				s.State = "active"
				s.LastError = ""
			})
			return
		}
		attempts++
		if msg == "" {
			if err != nil {
				msg = "probe failed"
			} else {
				msg = "target port not reachable"
			}
		}
		f.setStatus(func(s *protocol.LoopbackStatus) {
			s.State = "retrying"
			s.Attempts = attempts
			s.LastError = msg
		})
		delay := NextLoopbackProbeDelay(attempts, f.opts.ProbeBase, f.opts.ProbeMax)
		timer := time.NewTimer(delay)
		select {
		case <-f.ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		}
	}
}

func (f *LoopbackForward) acceptLoop() {
	defer f.wg.Done()
	for {
		conn, err := f.listener.Accept()
		if err != nil {
			return
		}
		if !f.trackConn(conn) {
			_ = conn.Close()
			continue
		}
		f.connWG.Add(1)
		go f.handleLocal(conn)
	}
}

func (f *LoopbackForward) handleLocal(local net.Conn) {
	defer f.connWG.Done()
	defer f.untrackConn(local)
	defer func() { _ = local.Close() }() // best-effort release
	tunnel, err := f.openTunnel(f.ctx, f.targetPort)
	if err != nil {
		return
	}
	if !f.trackConn(tunnel) {
		_ = tunnel.Close()
		return
	}
	defer f.untrackConn(tunnel)
	defer func() { _ = tunnel.Close() }() // best-effort release
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(tunnel, local)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(local, tunnel)
		done <- struct{}{}
	}()
	<-done
	_ = local.Close()
	_ = tunnel.Close()
	<-done
}

type bufferedClientConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedClientConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (f *LoopbackForward) openTunnel(ctx context.Context, targetPort int) (net.Conn, error) {
	cl := f.owner
	rawURL := normalizeURL("")
	if cl != nil {
		rawURL = normalizeURL(cl.BaseURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid daemon address")
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	dialer := net.Dialer{Timeout: f.opts.DialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("dial daemon: tunnel unavailable")
	}
	conn := raw
	if u.Scheme == "https" {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if cl != nil {
			if tr, ok := cl.httpClient().Transport.(*http.Transport); ok && tr.TLSClientConfig != nil {
				cfg = tr.TLSClientConfig.Clone()
				if cfg.ServerName == "" {
					cfg.ServerName = host
				}
				if cfg.MinVersion == 0 {
					cfg.MinVersion = tls.VersionTLS12
				}
			}
		}
		tconn := tls.Client(raw, cfg)
		hctx, cancel := context.WithTimeout(ctx, f.opts.DialTimeout)
		err := tconn.HandshakeContext(hctx)
		cancel()
		if err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("secure tunnel handshake failed")
		}
		conn = tconn
	}
	_ = conn.SetDeadline(time.Now().Add(f.opts.DialTimeout))
	var hostHeader string
	if u.Port() == "" && ((u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80")) {
		hostHeader = host
	} else {
		hostHeader = net.JoinHostPort(host, port)
	}
	var req strings.Builder
	req.WriteString("GET /api/v1/port-forwards/tunnel?port=")
	req.WriteString(strconv.Itoa(targetPort))
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(hostHeader)
	req.WriteString("\r\nConnection: Upgrade\r\nUpgrade: amate-tcp\r\n")
	if cl != nil && cl.Token != "" {
		req.WriteString("Authorization: Bearer ")
		req.WriteString(cl.Token)
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")
	if _, err := conn.Write([]byte(req.String())); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tunnel handshake failed")
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tunnel handshake failed")
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		_ = conn.Close()
		return nil, fmt.Errorf("tunnel rejected: HTTP %d", resp.StatusCode)
	}
	_ = conn.SetDeadline(time.Time{})
	return &bufferedClientConn{Conn: conn, r: br}, nil
}
