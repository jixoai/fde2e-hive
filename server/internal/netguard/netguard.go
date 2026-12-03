// Package netguard provides the server's public-address policy for outbound
// requests to operator- or user-supplied URLs.
//
// It is deliberately small: one IP classification function and one dialer
// control hook. Callers that resolve a hostname themselves must reject the whole
// host when any answer is non-public (DNS rebinding); callers that dial a
// hostname should use DialControl so the kernel-visible destination is checked
// after resolution.
package netguard

import (
	"fmt"
	"net"
	"syscall"
)

// IsPublicIP reports whether ip is a globally routable unicast address. Private,
// loopback, link-local, multicast, CGNAT, benchmarking and documentation ranges
// are rejected.
func IsPublicIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0, v4[0] == 10, v4[0] == 127, v4[0] >= 224:
			return false
		case v4[0] == 169 && v4[1] == 254:
			return false
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
			return false
		case v4[0] == 192 && v4[1] == 0 && (v4[2] == 0 || v4[2] == 2):
			return false
		case v4[0] == 198 && (v4[1] == 18 || v4[1] == 19):
			return false
		case v4[0] == 198 && v4[1] == 51 && v4[2] == 100:
			return false
		case v4[0] == 203 && v4[1] == 0 && v4[2] == 113:
			return false
		}
		return true
	}
	if len(ip) == net.IPv6len {
		// Documentation prefix; IsPrivate covers fc00::/7, IsLoopback covers ::1.
		if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 {
			return false
		}
	}
	return true
}

// DialControl is a net.Dialer.Control hook that rejects any connection whose
// resolved destination is not public. address is "ip:port" at this point.
func DialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("netguard: invalid dial address: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !IsPublicIP(ip) {
		return fmt.Errorf("netguard: refusing non-public address %s", host)
	}
	return nil
}
