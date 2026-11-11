package webrtc

import (
	"net"
	"net/netip"
	"testing"
)

func TestPeerPolicyTable(t *testing.T) {
	public := DefaultPeerPolicy()
	loopbackAllowed := PeerPolicy{AllowLoopback: true}
	privateAllowed := PeerPolicy{AllowPrivate: true, AllowLoopback: true}

	cases := []struct {
		name   string
		policy PeerPolicy
		ip     string
		want   bool
	}{
		{"public v4", public, "8.8.8.8", true},
		{"public v4 alt", public, "1.1.1.1", true},
		{"public v6", public, "2606:4700:4700::1111", true},
		{"loopback v4 denied", public, "127.0.0.1", false},
		{"loopback v6 denied", public, "::1", false},
		{"loopback allowed by policy", loopbackAllowed, "127.0.0.1", true},
		{"rfc1918 10 denied", public, "10.1.2.3", false},
		{"rfc1918 172 denied", public, "172.16.0.1", false},
		{"rfc1918 192 denied", public, "192.168.1.1", false},
		{"rfc1918 allowed by policy", privateAllowed, "10.1.2.3", true},
		{"ula denied", public, "fd00::1", false},
		{"ula allowed by policy", privateAllowed, "fd00::1", true},
		{"link-local v4", public, "169.254.1.1", false},
		{"link-local v6", public, "fe80::1", false},
		{"multicast v4", public, "224.0.0.1", false},
		{"multicast v6", public, "ff02::1", false},
		{"unspecified v4", public, "0.0.0.0", false},
		{"unspecified v6", public, "::", false},
		{"this-network 0/8", public, "0.1.2.3", false},
		{"cgnat", public, "100.64.0.1", false},
		{"benchmark", public, "198.18.0.1", false},
		{"documentation v4", public, "203.0.113.9", false},
		{"documentation v6", public, "2001:db8::1", false},
		{"reserved 240/4", public, "240.0.0.1", false},
		{"ipv4-mapped private is unmapped and denied", public, "::ffff:10.0.0.1", false},
		{"explicit allow overrides private deny", PeerPolicy{Allowed: []netip.Prefix{netip.MustParsePrefix("10.1.2.0/24")}}, "10.1.2.9", true},
		{"explicit allow overrides loopback deny", PeerPolicy{Allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}, "127.0.0.1", true},
		{"explicit deny wins", PeerPolicy{Denied: []netip.Prefix{netip.MustParsePrefix("8.8.8.8/32")}}, "8.8.8.8", false},
		{"explicit deny wins over allow", PeerPolicy{
			Allowed: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			Denied:  []netip.Prefix{netip.MustParsePrefix("10.9.9.9/32")},
		}, "10.9.9.9", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.policy.AllowPeer(net.ParseIP(tc.ip)); got != tc.want {
				t.Fatalf("AllowPeer(%s) = %v, want %v", tc.ip, got, tc.want)
			}
		})
	}

	if public.AllowPeer(nil) {
		t.Fatal("nil IP must not be allowed")
	}
	if public.AllowPeer(net.IP{1, 2, 3}) {
		t.Fatal("malformed IP must not be allowed")
	}
}

func TestParsePrefixes(t *testing.T) {
	prefixes, err := ParsePrefixes([]string{"10.0.0.0/8", " 192.168.1.1 ", ""})
	if err != nil {
		t.Fatalf("ParsePrefixes: %v", err)
	}
	if len(prefixes) != 2 || prefixes[0].String() != "10.0.0.0/8" || prefixes[1].String() != "192.168.1.1/32" {
		t.Fatalf("prefixes = %v", prefixes)
	}
	if _, err := ParsePrefixes([]string{"not-a-cidr"}); err == nil {
		t.Fatal("expected an error for an invalid CIDR")
	}
}
