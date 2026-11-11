package webrtc

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// PeerPolicy decides which peer IPs a TURN allocation may relay to. pion's
// default permission handler admits everything, which would let any tenant
// probe the host's private network (SSRF). The default policy denies loopback,
// private, link-local, multicast, unspecified, CGNAT and documentation /
// benchmark ranges; operators can relax it for self-hosted deployments with
// AllowPrivate/AllowLoopback and the explicit allow list.
type PeerPolicy struct {
	// AllowLoopback permits relaying to 127.0.0.0/8 and ::1.
	AllowLoopback bool
	// AllowPrivate permits relaying to RFC1918 and IPv6 ULA addresses.
	AllowPrivate bool
	// Allowed is an explicit allow list; a match overrides the default denies.
	Allowed []netip.Prefix
	// Denied is an explicit deny list; a match overrides everything.
	Denied []netip.Prefix
}

// DefaultPeerPolicy is the public deployment posture (coturn's
// --no-multicast-peers plus private/loopback hardening).
func DefaultPeerPolicy() PeerPolicy {
	return PeerPolicy{}
}

var defaultDeniedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved (incl. broadcast)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("fc00::/7"),        // IPv6 ULA
	netip.MustParsePrefix("fe80::/10"),       // link-local
	netip.MustParsePrefix("ff00::/8"),        // multicast
}

// AllowPeer reports whether a peer IP may be granted a TURN permission.
func (p PeerPolicy) AllowPeer(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	for _, prefix := range p.Denied {
		if prefix.Contains(addr) {
			return false
		}
	}
	for _, prefix := range p.Allowed {
		if prefix.Contains(addr) {
			return true
		}
	}
	if addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	if addr.IsLoopback() {
		return p.AllowLoopback
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	if addr.IsPrivate() {
		return p.AllowPrivate
	}
	for _, prefix := range defaultDeniedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// ParsePrefixes parses a CIDR list (config/env). Bare IPs get a full-length
// prefix.
func ParsePrefixes(raw []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(raw))
	for _, item := range raw {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(value); err == nil {
			prefixes = append(prefixes, prefix)
			continue
		}
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return nil, fmt.Errorf("invalid peer CIDR %q", value)
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}
