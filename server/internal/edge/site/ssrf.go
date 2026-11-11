package site

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// ErrBlockedTarget marks a request that the SSRF guard refused because the
// target host (or one of its resolved addresses) is loopback/private/link-local
// /metadata. Errors wrapped around it must never be echoed to the client: the
// gateway answers with a generic branded page instead.
var ErrBlockedTarget = errors.New("site gateway: target address is not allowed")

// ValidateUpstreamTarget is the shared user-supplied proxy target policy: URL
// shape (http/https, absolute host, no userinfo/query/fragment), path safety
// (no dot segments, backslashes or control characters) and the SSRF host policy
// (blocked literal IPs and local name suffixes). maxLength <= 0 disables the
// length bound.
//
// Registration (control plane) and request time (data plane) both call this
// function; the dial-time guard remains the authoritative rebinding-safe gate.
// A blocked host/IP wraps ErrBlockedTarget; structural problems return a plain
// descriptive error. Neither is safe to echo verbatim to end users.
func ValidateUpstreamTarget(raw string, maxLength int) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errors.New("target URL is empty")
	}
	if maxLength > 0 && len(value) > maxLength {
		return nil, fmt.Errorf("target URL exceeds %d characters", maxLength)
	}
	target, err := parseTarget(value)
	if err != nil {
		return nil, err
	}
	if target.User != nil {
		return nil, errors.New("target URL must not contain userinfo")
	}
	if target.RawQuery != "" || target.ForceQuery {
		return nil, errors.New("target URL must not contain a query string")
	}
	if target.Fragment != "" || strings.Contains(value, "#") {
		return nil, errors.New("target URL must not contain a fragment")
	}
	// Screen the configured base path exactly like a request path: a target
	// containing `..`/%2e%2e would otherwise let the gateway build requests
	// outside the operator's intended upstream prefix.
	if _, err := sanitizePath(target.EscapedPath()); err != nil {
		return nil, fmt.Errorf("target URL path is invalid: %w", err)
	}

	host := strings.ToLower(target.Hostname())
	if host == "" {
		return nil, errors.New("target host is empty")
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if blockedIP(ip) {
			return nil, fmt.Errorf("%w: %s", ErrBlockedTarget, host)
		}
		return target, nil
	}
	if blockedHostname(host) {
		return nil, fmt.Errorf("%w: %s", ErrBlockedTarget, host)
	}
	return target, nil
}

// IPResolver resolves a host name to its addresses. *net.Resolver implements
// it; tests inject a fake so the guard matrix does not depend on real DNS.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// defaultDialer is used when allowPrivate is enabled (operator opt-in) or as
// the transport dialer for trusted channel routes.
func defaultDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
}

// blockedIP reports whether ip must never be dialed for a user-supplied
// upstream. The matrix is deliberately conservative: loopback, RFC1918,
// link-local (which covers 169.254.169.254 cloud metadata), IPv6 ULA,
// unspecified, multicast, CGNAT (100.64.0.0/10, which also covers Alibaba's
// 100.100.100.200 metadata address) and IPv4-mapped variants of all of those.
func blockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	// To4 normalises ::ffff:a.b.c.d to the IPv4 form, so a mapped address can
	// never bypass the IPv4 rules below.
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 0: // 0.0.0.0/8: unspecified + "this network"
			return true
		case ip4[0] == 10: // 10.0.0.0/8
			return true
		case ip4[0] == 127: // 127.0.0.0/8
			return true
		case ip4[0] == 169 && ip4[1] == 254: // 169.254.0.0/16 (metadata)
			return true
		case ip4[0] == 172 && ip4[1]&0xf0 == 0x10: // 172.16.0.0/12
			return true
		case ip4[0] == 192 && ip4[1] == 168: // 192.168.0.0/16
			return true
		case ip4[0] == 100 && ip4[1]&0xc0 == 0x40: // 100.64.0.0/10 (CGNAT)
			return true
		case ip4[0] >= 224: // multicast 224/4, reserved 240/4, broadcast
			return true
		}
		return false
	}
	ip16 := ip.To16()
	if ip16 == nil {
		return true
	}
	if ip16.IsUnspecified() || ip16.IsLoopback() || ip16.IsLinkLocalUnicast() || ip16.IsMulticast() {
		return true
	}
	if ip16[0]&0xfe == 0xfc { // fc00::/7 unique local addresses
		return true
	}
	// Deprecated IPv4-compatible (::a.b.c.d) and NAT64 (64:ff9b::/96) forms
	// embed an IPv4 address; screen that address with the IPv4 rules so they
	// cannot smuggle loopback/RFC1918 past the checks above.
	if embedded := embeddedIPv4(ip16); embedded != nil {
		return blockedIP(embedded)
	}
	return false
}

// embeddedIPv4 extracts the IPv4 address carried by IPv4-compatible and NAT64
// IPv6 addresses. It returns nil for every other address.
func embeddedIPv4(ip16 net.IP) net.IP {
	if len(ip16) != net.IPv6len {
		return nil
	}
	// ::a.b.c.d (:: and ::1 are already rejected earlier).
	if allZeroBytes(ip16[:12]) {
		return net.IP(ip16[12:16])
	}
	// 64:ff9b::/96 NAT64 well-known prefix.
	if ip16[0] == 0x00 && ip16[1] == 0x64 && ip16[2] == 0xff && ip16[3] == 0x9b && allZeroBytes(ip16[4:12]) {
		return net.IP(ip16[12:16])
	}
	return nil
}

func allZeroBytes(value []byte) bool {
	for _, b := range value {
		if b != 0 {
			return false
		}
	}
	return true
}

// blockedHostname rejects well-known local/private name suffixes before DNS is
// even consulted. The dial-time IP check remains authoritative.
func blockedHostname(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	switch {
	case host == "localhost":
		return true
	case strings.HasSuffix(host, ".localhost"):
		return true
	case host == "metadata.google.internal":
		return true
	case strings.HasSuffix(host, ".internal"):
		return true
	case strings.HasSuffix(host, ".local"):
		return true
	case strings.HasSuffix(host, ".home.arpa"):
		return true
	}
	return false
}

// guardedDialContext returns a net.Dialer-compatible dial function that
// resolves the target host on every dial, refuses the connection if any
// resolved address is blocked, and then dials the resolved IP directly. Dialing
// the checked IP (instead of the host name) is what closes the DNS-rebinding
// window between validation and connection.
//
// allowPrivate is the operator escape hatch (SITE_ALLOW_PRIVATE_UPSTREAMS) and
// must stay false in production.
func guardedDialContext(allowPrivate bool, timeout time.Duration, resolver IPResolver) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := defaultDialer(timeout)
	return guardedDialContextWithDialer(allowPrivate, timeout, resolver, dialer.DialContext)
}

// guardedDialContextWithDialer is the test seam for guardedDialContext: the
// dial function is injectable so tests can prove which address would be
// contacted without opening real sockets.
func guardedDialContextWithDialer(allowPrivate bool, timeout time.Duration, resolver IPResolver, dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if dial == nil {
		dial = defaultDialer(timeout).DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if allowPrivate {
			return dial(ctx, network, address)
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: malformed dial address", ErrBlockedTarget)
		}
		// Bound DNS resolution too: a hostile authoritative server must not
		// hold the request open longer than the configured dial budget.
		lookupCtx := ctx
		if timeout > 0 {
			var cancel context.CancelFunc
			lookupCtx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		ips, err := resolveGuardIPs(lookupCtx, host, resolver)
		if err != nil {
			return nil, err
		}
		// Reject before dialing anything if any answer is internal: a mixed
		// answer set (one public, one loopback) must never be partially tried.
		for _, ip := range ips {
			if blockedIP(ip) {
				return nil, fmt.Errorf("%w: %s", ErrBlockedTarget, ip)
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
			if ctx.Err() != nil {
				break
			}
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("%w: no addresses", ErrBlockedTarget)
		}
		return nil, lastErr
	}
}

// resolveGuardIPs turns a host into the addresses the guard checks. IP
// literals (including bracketed IPv6) are used as-is; everything else goes
// through the injected resolver.
func resolveGuardIPs(ctx context.Context, host string, resolver IPResolver) ([]net.IP, error) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		ips = append(ips, addr.IP)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w: %s resolved to no addresses", ErrBlockedTarget, host)
	}
	return ips, nil
}
