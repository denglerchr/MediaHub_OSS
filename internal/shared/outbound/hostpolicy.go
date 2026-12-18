package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"
)

// ErrHostNotAllowed is returned when a target URL or host is outside the configured
// allowed_hosts policy.
var ErrHostNotAllowed = errors.New("target host is not allowed by allowed_hosts policy")

// HostPolicy enforces the outbound allowed_hosts policy for webhook and sync targets.
type HostPolicy struct {
	enabled         bool
	allowAllPorts   []string // optional port restrictions for wildcard "*" rules; "" matches any port
	exactHosts      []hostRule
	wildcardDomains []hostRule // host pre-prefixed with "." (e.g. ".example.com")
	globHosts       []hostRule
	cidrs           []cidrRule
}

type hostRule struct {
	host string // lowercase without brackets or trailing dot
	port string // optional; empty matches any port
}

type cidrRule struct {
	prefix netip.Prefix
	port   string // optional; empty matches any port
}

// NewHostPolicy parses an allowed_hosts list into an immutable HostPolicy.
// An empty list produces a disabled policy (IsEnabled() == false).
func NewHostPolicy(allowedHosts []string) (*HostPolicy, error) {
	p := &HostPolicy{}

	for _, raw := range allowedHosts {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		p.enabled = true

		// Support either exact hosts, CIDR prefixes, IP literals, wildcard subdomains, "*", or glob patterns.
		host, port, err := splitHostPatternAndPort(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid allowed_hosts entry %q: %w", raw, err)
		}

		// Bare "*" (or "*:port") allows all hosts.
		if host == "*" {
			p.allowAllPorts = append(p.allowAllPorts, port)
			continue
		}

		// CIDR prefix?
		if strings.Contains(host, "/") {
			pfx, err := netip.ParsePrefix(host)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR in allowed_hosts %q: %w", raw, err)
			}
			pfx = pfx.Masked()
			if pfx.Addr().Is4In6() && pfx.Bits() >= 96 {
				pfx = netip.PrefixFrom(pfx.Addr().Unmap(), pfx.Bits()-96).Masked()
			}
			p.cidrs = append(p.cidrs, cidrRule{prefix: pfx, port: port})
			continue
		}

		// Single IP?
		if addr, err := netip.ParseAddr(host); err == nil {
			addr = addr.Unmap()
			bits := addr.BitLen()
			p.cidrs = append(p.cidrs, cidrRule{prefix: netip.PrefixFrom(addr, bits), port: port})
			continue
		}

		rawLowerHost := strings.ToLower(host)
		if strings.HasPrefix(rawLowerHost, "*.") {
			suffix := strings.TrimSuffix(strings.TrimPrefix(rawLowerHost, "*."), ".")
			if suffix == "" {
				return nil, fmt.Errorf("invalid wildcard host in allowed_hosts %q", raw)
			}
			if !strings.Contains(suffix, "*") {
				p.wildcardDomains = append(p.wildcardDomains, hostRule{host: "." + suffix, port: port})
				continue
			}
		}
		lowerHost := strings.TrimSuffix(rawLowerHost, ".")
		if lowerHost == "*" {
			return nil, fmt.Errorf("invalid wildcard host in allowed_hosts %q", raw)
		}
		if strings.Contains(lowerHost, "*") {
			if _, err := path.Match(lowerHost, ""); err != nil {
				return nil, fmt.Errorf("invalid wildcard pattern in allowed_hosts %q: %w", raw, err)
			}
			p.globHosts = append(p.globHosts, hostRule{host: lowerHost, port: port})
			continue
		}

		p.exactHosts = append(p.exactHosts, hostRule{host: lowerHost, port: port})
	}

	return p, nil
}

func splitHostPatternAndPort(entry string) (string, string, error) {
	// Reject schemes/paths in allowlist patterns to keep config unambiguous.
	if strings.Contains(entry, "://") {
		return "", "", fmt.Errorf("must not include URL scheme")
	}

	// Bracketed IPv6 with optional port: [::1]:8080 or [::1]
	if strings.HasPrefix(entry, "[") {
		closeIdx := strings.Index(entry, "]")
		if closeIdx <= 1 {
			return "", "", fmt.Errorf("malformed IPv6 bracket")
		}
		host := entry[1:closeIdx]
		rest := entry[closeIdx+1:]
		if rest == "" {
			return host, "", nil
		}
		if !strings.HasPrefix(rest, ":") || len(rest) == 1 {
			return "", "", fmt.Errorf("invalid port suffix %q", rest)
		}
		return host, rest[1:], nil
	}

	// If there is exactly one colon, treat suffix as port (handles CIDR:port and host:port; unbracketed IPv6 has >1 colons).
	if strings.Count(entry, ":") == 1 {
		h, port, err := net.SplitHostPort(entry)
		if err != nil {
			return "", "", err
		}
		if h == "" || port == "" {
			return "", "", fmt.Errorf("empty host or port")
		}
		return h, port, nil
	}

	return entry, "", nil
}

// IsEnabled reports whether at least one allowed_hosts rule is configured.
func (p *HostPolicy) IsEnabled() bool {
	return p != nil && p.enabled
}

// ValidateURL validates that rawURL is an http/https URL permitted by this HostPolicy.
func (p *HostPolicy) ValidateURL(rawURL string) error {
	if !p.IsEnabled() {
		return ErrHostNotAllowed
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	return p.validateParsedURL(u)
}

func (p *HostPolicy) validateParsedURL(u *url.URL) error {
	if !p.IsEnabled() {
		return ErrHostNotAllowed
	}
	if u == nil {
		return fmt.Errorf("invalid outbound HTTP request")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("URL must include a hostname")
	}
	port := effectivePort(scheme, u.Port())
	if !p.matchesHostPort(host, port) {
		return fmt.Errorf("%w: host %q", ErrHostNotAllowed, host)
	}
	return nil
}

func effectivePort(scheme, explicitPort string) string {
	if explicitPort != "" {
		return explicitPort
	}
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func (p *HostPolicy) matchesHostPort(host, port string) bool {
	if !p.IsEnabled() {
		return false
	}

	for _, allowedPort := range p.allowAllPorts {
		if allowedPort == "" || allowedPort == port {
			return true
		}
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		for _, rule := range p.cidrs {
			if rule.prefix.Contains(addr) && (rule.port == "" || rule.port == port) {
				return true
			}
		}
		return false
	}

	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	for _, rule := range p.exactHosts {
		if lowerHost == rule.host && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	for _, rule := range p.wildcardDomains {
		// *.example.com matches foo.example.com and bar.baz.example.com, not bare example.com or leading ".example.com".
		if len(lowerHost) > len(rule.host) && strings.HasSuffix(lowerHost, rule.host) && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	for _, rule := range p.globHosts {
		if matched, err := path.Match(rule.host, lowerHost); err == nil && matched && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	return false
}

type policyRoundTripper struct {
	policy *HostPolicy
	base   http.RoundTripper
}

func (rt *policyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("invalid outbound HTTP request")
	}
	if err := rt.policy.validateParsedURL(req.URL); err != nil {
		return nil, err
	}
	return rt.base.RoundTrip(req)
}

// NewSafeHTTPClient returns an HTTP client configured with allowed_hosts request/redirect
// validation, environment proxy support, and timeouts.
//
// When idleOnly is true (used for Sync uploads), Client.Timeout is left 0 so
// streaming large media over slow connections is never aborted mid-transfer;
// instead, dial, TLS handshake, response headers, and socket Read/Write idle
// intervals each enforce timeout.
func (p *HostPolicy) NewSafeHTTPClient(timeout time.Duration, idleOnly bool) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}

	dialFn := dialer.DialContext
	if idleOnly {
		dialFn = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &idleTimeoutConn{
				Conn:        conn,
				idleTimeout: timeout,
			}, nil
		}
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       max(timeout, 30*time.Second),
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: min(timeout, 2*time.Second),
		DialContext:           dialFn,
	}

	client := &http.Client{
		Transport: &policyRoundTripper{
			policy: p,
			base:   transport,
		},
	}
	if !idleOnly {
		client.Timeout = timeout
	}
	return client
}

// idleTimeoutConn refreshes read/write socket deadlines on each I/O call so an
// active slow stream continues indefinitely while a stalled connection fails.
type idleTimeoutConn struct {
	net.Conn
	idleTimeout time.Duration
}

func (c *idleTimeoutConn) Read(b []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.idleTimeout))
	n, err := c.Conn.Read(b)
	if n > 0 {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.idleTimeout))
	}
	return n, err
}

func (c *idleTimeoutConn) Write(b []byte) (int, error) {
	deadline := time.Now().Add(c.idleTimeout)
	_ = c.Conn.SetWriteDeadline(deadline)
	// Advance read deadline too so net/http's background readLoop Peek(1) does not
	// abort slow active POST uploads before headers arrive from the server.
	_ = c.Conn.SetReadDeadline(deadline)
	n, err := c.Conn.Write(b)
	if n > 0 {
		deadline = time.Now().Add(c.idleTimeout)
		_ = c.Conn.SetWriteDeadline(deadline)
		_ = c.Conn.SetReadDeadline(deadline)
	}
	return n, err
}
