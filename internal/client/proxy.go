package client

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"amate/internal/config"
)

// NewWithProxy constructs a Client whose HTTP transport applies the configured
// outbound proxy mode. Loopback endpoints always connect directly.
// The client is safe for concurrent requests and never stores credentials in
// proxy errors or request URLs.
func NewWithProxy(baseURL, token, proxyMode, proxyURL string) (*Client, error) {
	c := New(baseURL, token)
	hc, err := HTTPClientFor(baseURL, proxyMode, proxyURL, 30*time.Second, nil)
	if err != nil {
		return nil, err
	}
	c.HTTP = hc
	return c, nil
}

// HTTPClientFor builds an HTTP client for targetURL using mode/proxyURL.
// base controls TLS and dial defaults; nil uses http.DefaultTransport.
// Errors never echo proxy credentials or endpoint URLs.
func HTTPClientFor(targetURL, mode, proxyURL string, timeout time.Duration, base *http.Transport) (*http.Client, error) {
	tr, err := TransportFor(targetURL, mode, proxyURL, base)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: timeout, Transport: tr}, nil
}

// TransportFor returns an HTTP transport configured for targetURL. Loopback
// targets bypass all proxy modes. Manual proxies are validated with
// config.ValidateProxy and rejected without leaking their value.
func TransportFor(targetURL, mode, proxyURL string, base *http.Transport) (*http.Transport, error) {
	var tr *http.Transport
	if base != nil {
		tr = base.Clone()
	} else {
		if def, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = def.Clone()
		} else {
			tr = &http.Transport{}
		}
	}
	mode, proxyURL, err := config.ValidateProxy(mode, proxyURL)
	if err != nil {
		return nil, err
	}
	if isLoopbackTarget(targetURL) {
		tr.Proxy = nil
		return tr, nil
	}
	switch mode {
	case "none":
		tr.Proxy = nil
	case "system":
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if req != nil && isLoopbackTarget(req.URL.String()) {
				return nil, nil
			}
			return http.ProxyFromEnvironment(req)
		}
	case "manual":
		u, perr := url.Parse(proxyURL)
		if perr != nil {
			return nil, errors.New("invalid proxy configuration")
		}
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if req != nil && isLoopbackTarget(req.URL.String()) {
				return nil, nil
			}
			return u, nil
		}
	default:
		return nil, fmt.Errorf("unsupported proxy mode %q", mode)
	}
	return tr, nil
}

func isLoopbackTarget(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
