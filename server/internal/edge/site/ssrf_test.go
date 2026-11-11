package site

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// fakeIPResolver is the DNS seam for the SSRF guard tests. answers are fixed
// per host; seq overrides them with a per-lookup sequence (DNS rebinding).
type fakeIPResolver struct {
	mu      sync.Mutex
	answers map[string][]string
	seq     map[string][][]string
	calls   map[string]int
	all     []string
}

func newFakeIPResolver(answers map[string][]string) *fakeIPResolver {
	return &fakeIPResolver{
		answers: answers,
		seq:     map[string][][]string{},
		calls:   map[string]int{},
	}
}

func (f *fakeIPResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[host]++
	f.all = append(f.all, host)
	if sequence := f.seq[host]; len(sequence) > 0 {
		answers := sequence[0]
		f.seq[host] = sequence[1:]
		return parseIPAddrs(answers), nil
	}
	answers, ok := f.answers[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return parseIPAddrs(answers), nil
}

func (f *fakeIPResolver) setSequence(host string, sequence ...[]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq[host] = sequence
}

func (f *fakeIPResolver) callCount(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[host]
}

func parseIPAddrs(raw []string) []net.IPAddr {
	addrs := make([]net.IPAddr, 0, len(raw))
	for _, value := range raw {
		if ip := net.ParseIP(value); ip != nil {
			addrs = append(addrs, net.IPAddr{IP: ip})
		}
	}
	return addrs
}

// stubDial records the address it would connect to and returns an inert
// in-memory connection so no real socket is opened.
func stubDial(recorded *[]string) func(context.Context, string, string) (net.Conn, error) {
	return func(_ context.Context, _, address string) (net.Conn, error) {
		*recorded = append(*recorded, address)
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
}

func TestBlockedIPMatrix(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.255.255.254",
		"10.0.0.1", "10.255.255.255",
		"172.16.0.1", "172.31.255.254",
		"192.168.0.1", "192.168.255.255",
		"169.254.169.254", "169.254.1.1",
		"100.64.0.1", "100.127.255.255", "100.100.100.200",
		"0.0.0.0", "0.1.2.3",
		"::1", "::", "fc00::1", "fd00:ec2::254", "fe80::1", "ff02::1",
		"224.0.0.1", "239.255.255.255", "255.255.255.255",
		// IPv4-mapped forms must not bypass the IPv4 rules.
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
		// Deprecated IPv4-compatible and NAT64 forms embed an IPv4 address.
		"::127.0.0.1", "::10.0.0.1", "64:ff9b::7f00:1", "64:ff9b::a00:1",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("test bug: %q is not an IP", raw)
		}
		if !blockedIP(ip) {
			t.Errorf("blockedIP(%s) = false, want true", raw)
		}
	}

	allowed := []string{
		"1.1.1.1", "8.8.8.8", "93.184.216.34", "172.32.0.1", "100.128.0.1",
		"192.0.2.1", "198.51.100.7", "203.0.113.9",
		"2606:4700:4700::1111", "2001:4860:4860::8888", "64:ff9b::808:808",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("test bug: %q is not an IP", raw)
		}
		if blockedIP(ip) {
			t.Errorf("blockedIP(%s) = true, want false", raw)
		}
	}
}

func TestBlockedHostname(t *testing.T) {
	for _, host := range []string{"localhost", "LOCALHOST", "app.localhost", "metadata.google.internal", "api.internal", "printer.local", "host.home.arpa"} {
		if !blockedHostname(host) {
			t.Errorf("blockedHostname(%q) = false", host)
		}
	}
	for _, host := range []string{"example.com", "api.example.com", "localhost.example.com", "internal.example.com"} {
		if blockedHostname(host) {
			t.Errorf("blockedHostname(%q) = true", host)
		}
	}
}

func TestGuardedDialRejectsInternalResolvedHosts(t *testing.T) {
	resolver := newFakeIPResolver(map[string][]string{
		"api":         {"127.0.0.1"},
		"pg":          {"10.1.2.3"},
		"frps":        {"172.20.0.2"},
		"dataplane":   {"192.168.1.5"},
		"metadata":    {"169.254.169.254"},
		"cgnat":       {"100.64.0.1"},
		"loopback6":   {"::1"},
		"ula":         {"fc00::1"},
		"mixed":       {"93.184.216.34", "127.0.0.1"},
		"unspecified": {"0.0.0.0"},
	})
	var dialed []string
	dial := guardedDialContextWithDialer(false, time.Second, resolver, stubDial(&dialed))

	addresses := []string{
		"api:8804", "pg:5432", "frps:18080", "dataplane:8807",
		"metadata:80", "cgnat:80", "loopback6:80", "ula:8080",
		"mixed:443", "unspecified:80",
		// Literal addresses never reach the resolver.
		"127.0.0.1:8804", "[::1]:8804", "169.254.169.254:80", "100.64.0.1:80", "0.0.0.0:80",
	}
	for _, address := range addresses {
		conn, err := dial(context.Background(), "tcp", address)
		if err == nil {
			conn.Close()
			t.Errorf("dial(%q) succeeded, want blocked", address)
			continue
		}
		if !errors.Is(err, ErrBlockedTarget) {
			t.Errorf("dial(%q) error = %v, want ErrBlockedTarget", address, err)
		}
	}
	if len(dialed) != 0 {
		t.Fatalf("guard dialed %v before rejecting", dialed)
	}
}

func TestGuardedDialDialsResolvedPublicIP(t *testing.T) {
	resolver := newFakeIPResolver(map[string][]string{
		"public.example": {"93.184.216.34"},
		"v6.example":     {"2606:4700:4700::1111"},
	})
	var dialed []string
	dial := guardedDialContextWithDialer(false, time.Second, resolver, stubDial(&dialed))

	conn, err := dial(context.Background(), "tcp", "public.example:443")
	if err != nil {
		t.Fatalf("public dial: %v", err)
	}
	conn.Close()

	conn, err = dial(context.Background(), "tcp", "v6.example:8443")
	if err != nil {
		t.Fatalf("v6 dial: %v", err)
	}
	conn.Close()

	conn, err = dial(context.Background(), "tcp", "93.184.216.34:80")
	if err != nil {
		t.Fatalf("literal dial: %v", err)
	}
	conn.Close()

	want := []string{"93.184.216.34:443", "[2606:4700:4700::1111]:8443", "93.184.216.34:80"}
	if len(dialed) != len(want) {
		t.Fatalf("dialed = %v, want %v", dialed, want)
	}
	for i := range want {
		if dialed[i] != want[i] {
			t.Errorf("dial[%d] = %q, want %q", i, dialed[i], want[i])
		}
	}
}

func TestGuardedDialBlocksDNSRebinding(t *testing.T) {
	resolver := newFakeIPResolver(nil)
	resolver.setSequence("rebind.example", []string{"93.184.216.34"}, []string{"127.0.0.1"})
	var dialed []string
	dial := guardedDialContextWithDialer(false, time.Second, resolver, stubDial(&dialed))

	conn, err := dial(context.Background(), "tcp", "rebind.example:443")
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	conn.Close()

	if _, err := dial(context.Background(), "tcp", "rebind.example:443"); !errors.Is(err, ErrBlockedTarget) {
		t.Fatalf("second dial error = %v, want ErrBlockedTarget", err)
	}
	if calls := resolver.callCount("rebind.example"); calls != 2 {
		t.Fatalf("resolver calls = %d, want 2 (every dial must re-resolve)", calls)
	}
	if len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Fatalf("dialed = %v, want only the first public address", dialed)
	}
}

func TestGuardedDialAllowPrivateBypassesGuard(t *testing.T) {
	resolver := newFakeIPResolver(map[string][]string{"api": {"127.0.0.1"}})
	var dialed []string
	dial := guardedDialContextWithDialer(true, time.Second, resolver, stubDial(&dialed))

	conn, err := dial(context.Background(), "tcp", "api:8804")
	if err != nil {
		t.Fatalf("allow-private dial: %v", err)
	}
	conn.Close()
	if len(dialed) != 1 || dialed[0] != "api:8804" {
		t.Fatalf("dialed = %v, want the original host name", dialed)
	}
	if resolver.callCount("api") != 0 {
		t.Fatalf("allow-private must not pre-resolve")
	}
}

func TestGuardedDialRejectsHostWithoutAddresses(t *testing.T) {
	resolver := newFakeIPResolver(map[string][]string{"empty.example": {}})
	var dialed []string
	dial := guardedDialContextWithDialer(false, time.Second, resolver, stubDial(&dialed))
	if _, err := dial(context.Background(), "tcp", "empty.example:443"); !errors.Is(err, ErrBlockedTarget) {
		t.Fatalf("error = %v, want ErrBlockedTarget", err)
	}
	if len(dialed) != 0 {
		t.Fatalf("dialed = %v, want none", dialed)
	}
}
