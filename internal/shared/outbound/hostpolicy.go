package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// ErrRedirectBlocked is returned when an outbound webhook or sync request
// receives an HTTP redirect, preventing open-redirect SSRF bypasses.
var ErrRedirectBlocked = errors.New("outbound HTTP redirects are disabled")

// ErrHostNotAllowed is returned when a target URL or resolved IP is outside
// the configured allowlist or resolves to a restricted local address.
var ErrHostNotAllowed = errors.New("target host or IP is not allowed by allowed_hosts policy")

// HostPolicy enforces the outbound allowed_hosts policy at both URL validation
// time and connection dial time (preventing DNS rebinding and redirect SSRF).
type HostPolicy struct {
	enabled         bool
	exactHosts      []hostRule
	wildcardDomains []hostRule
	cidrs           []cidrRule
	lookupIPAddr    func(ctx context.Context, host string) ([]net.IPAddr, error)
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
	p := &HostPolicy{
		lookupIPAddr: net.DefaultResolver.LookupIPAddr,
	}

	for _, raw := range allowedHosts {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		p.enabled = true

		// Support either full URL-like entries accidentally pasted or bare host/CIDR/wildcard patterns.
		host, port, err := splitHostPatternAndPort(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid allowed_hosts entry %q: %w", raw, err)
		}

		// CIDR prefix?
		if strings.Contains(host, "/") {
			pfx, err := netip.ParsePrefix(host)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR in allowed_hosts %q: %w", raw, err)
			}
			pfx = pfx.Masked()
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

		lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
		if strings.HasPrefix(lowerHost, "*.") {
			suffix := strings.TrimPrefix(lowerHost, "*.")
			if suffix == "" || strings.Contains(suffix, "*") {
				return nil, fmt.Errorf("invalid wildcard host in allowed_hosts %q", raw)
			}
			p.wildcardDomains = append(p.wildcardDomains, hostRule{host: suffix, port: port})
			continue
		}
		if strings.Contains(lowerHost, "*") {
			return nil, fmt.Errorf("invalid wildcard syntax in allowed_hosts %q (only leading '*.' is supported)", raw)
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

// ValidateURL validates that rawURL is an http/https URL (without userinfo)
// permitted by this HostPolicy.
func (p *HostPolicy) ValidateURL(rawURL string) error {
	if !p.IsEnabled() {
		return ErrHostNotAllowed
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https")
	}
	if u.User != nil {
		return fmt.Errorf("URL must not contain userinfo credentials")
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

	if addr, err := netip.ParseAddr(host); err == nil {
		return p.matchesAddrPort(addr.Unmap(), port)
	}

	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	for _, rule := range p.exactHosts {
		if lowerHost == rule.host && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	for _, rule := range p.wildcardDomains {
		// *.example.com matches foo.example.com and bar.baz.example.com, not bare example.com.
		if strings.HasSuffix(lowerHost, "."+rule.host) && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	return false
}

func (p *HostPolicy) matchesAddrPort(addr netip.Addr, port string) bool {
	addr = addr.Unmap()
	for _, rule := range p.cidrs {
		if rule.prefix.Contains(addr) && (rule.port == "" || rule.port == port) {
			return true
		}
	}
	return false
}

func isLocalhostName(host string) bool {
	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	return lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost")
}

func isSafeDialIP(addr netip.Addr, allowLoopback, allowLinkLocal bool) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	if addr.IsLoopback() {
		return allowLoopback
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return allowLinkLocal
	}
	return true
}

// NewSafeHTTPClient returns an HTTP client whose DialContext validates both the
// hostname/IP allowlist and resolved IP addresses at connection time, and rejects
// all HTTP redirects.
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

	transport := &http.Transport{
		Proxy:                 nil, // Never bypass host allowlist via ambient HTTP_PROXY
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       maxDuration(timeout, 30*time.Second),
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: minDuration(timeout, 2*time.Second),
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return p.safeDialContext(ctx, dialer, network, addr, idleOnly, timeout)
		},
	}

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectBlocked
		},
	}
	if !idleOnly {
		client.Timeout = timeout
	}
	return client
}

func (p *HostPolicy) safeDialContext(
	ctx context.Context,
	dialer *net.Dialer,
	network string,
	addr string,
	idleOnly bool,
	idleTimeout time.Duration,
) (net.Conn, error) {
	if !p.IsEnabled() {
		return nil, ErrHostNotAllowed
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
	}
	if !p.matchesHostPort(host, port) {
		return nil, fmt.Errorf("%w: host %q", ErrHostNotAllowed, host)
	}

	// Literal IP target: allowed if explicitly matched by a literal IP / CIDR rule (already checked above).
	if parsedIP, parseErr := netip.ParseAddr(host); parseErr == nil {
		unmapped := parsedIP.Unmap()
		if !isSafeDialIP(unmapped, true, true) {
			return nil, fmt.Errorf("%w: resolved IP %s", ErrHostNotAllowed, unmapped.String())
		}
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(unmapped.String(), port))
		if dialErr != nil {
			return nil, dialErr
		}
		return wrapIdleConn(conn, idleOnly, idleTimeout), nil
	}

	// Hostname: resolve DNS once and dial the validated IP directly (prevents DNS rebinding).
	lookup := p.lookupIPAddr
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	ips, err := lookup(ctx, host)
	if err != nil || len(ips) == 0 {
		if err == nil {
			err = errors.New("no addresses resolved")
		}
		return nil, fmt.Errorf("DNS resolution failed for %q: %w", host, err)
	}

	loopbackAllowedForHost := isLocalhostName(host)
	var safeIPs []netip.Addr
	for _, ipAddr := range ips {
		addrVal, ok := netip.AddrFromSlice(ipAddr.IP)
		if !ok {
			continue
		}
		addrVal = addrVal.Unmap()
		if !isSafeDialIP(addrVal, loopbackAllowedForHost, false) {
			return nil, fmt.Errorf("%w: %q resolved to restricted IP %s", ErrHostNotAllowed, host, addrVal.String())
		}
		safeIPs = append(safeIPs, addrVal)
	}
	if len(safeIPs) == 0 {
		return nil, fmt.Errorf("%w: no valid resolved IPs for %q", ErrHostNotAllowed, host)
	}

	var lastErr error
	for _, safeIP := range safeIPs {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(safeIP.String(), port))
		if dialErr == nil {
			return wrapIdleConn(conn, idleOnly, idleTimeout), nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}

func wrapIdleConn(conn net.Conn, idleOnly bool, idleTimeout time.Duration) net.Conn {
	if !idleOnly || idleTimeout <= 0 {
		return conn
	}
	return &idleTimeoutConn{
		Conn:        conn,
		idleTimeout: idleTimeout,
	}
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

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
