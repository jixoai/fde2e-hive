package webrtc

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pion/turn/v5"
)

func TestAllocationRegistrySharedBucket(t *testing.T) {
	registry := NewAllocationRegistry()
	registry.SetBandwidth("acct-a", 1) // 125 bytes/s, burst clamped to 64 KiB
	if got := registry.Bandwidth("acct-a"); got != 1 {
		t.Fatalf("Bandwidth = %d, want 1", got)
	}
	if !registry.Allow("acct-a", minBurstBytes) {
		t.Fatal("initial burst was not available")
	}
	if registry.Allow("acct-a", 1) {
		t.Fatal("bucket allowed traffic after the burst was exhausted")
	}
	// A different account has its own bucket.
	if !registry.Allow("acct-b", 1024) {
		t.Fatal("second account shared the first account's bucket")
	}
}

func TestAllocationRegistryWaitNBackpressure(t *testing.T) {
	registry := NewAllocationRegistry()
	registry.SetBandwidth("acct", 1)
	if !registry.Allow("acct", minBurstBytes) {
		t.Fatal("initial burst unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := registry.WaitN(ctx, "acct", maxTCPChunk); err == nil {
		t.Fatal("WaitN did not apply TCP backpressure")
	}
}

func TestAllocationRegistryNoAllocationQuota(t *testing.T) {
	registry := NewAllocationRegistry()
	closers := make([]*fakeCloser, 0, 32)
	for range 32 {
		closer := &fakeCloser{}
		registry.Track("acct", closer)
		closers = append(closers, closer)
	}
	// Bandwidth is the only TURN limit: allocation count is never capped.
	if got := registry.AllocationCount("acct"); got != len(closers) {
		t.Fatalf("allocation count = %d, want %d", got, len(closers))
	}
	if got := registry.CloseAccount("acct"); got != len(closers) {
		t.Fatalf("CloseAccount = %d, want %d", got, len(closers))
	}
	for _, closer := range closers {
		if !closer.closed {
			t.Fatal("CloseAccount did not close every tracked allocation")
		}
	}
}

func TestAllocationRegistryUsernamesCleared(t *testing.T) {
	registry := NewAllocationRegistry()
	registry.RegisterUsername("acct", "user-1")
	closer := &fakeCloser{}
	registry.Track("acct", closer)
	if got := registry.Usernames("acct"); len(got) != 1 || got[0] != "user-1" {
		t.Fatalf("Usernames = %v", got)
	}
	registry.CloseAccount("acct")
	if got := registry.Usernames("acct"); len(got) != 0 {
		t.Fatalf("Usernames after close = %v", got)
	}
}

type fakeCloser struct {
	mu     sync.Mutex
	closed bool
}

func (c *fakeCloser) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

type queuedPacket struct {
	data []byte
	addr net.Addr
}

type fakePacketConn struct {
	mu      sync.Mutex
	packets []queuedPacket
	writes  [][]byte
}

func (c *fakePacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.packets) == 0 {
		return 0, nil, io.EOF
	}
	packet := c.packets[0]
	c.packets = c.packets[1:]
	n := copy(b, packet.data)
	return n, packet.addr, nil
}

func (c *fakePacketConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, append([]byte(nil), b...))
	return len(b), nil
}

func (c *fakePacketConn) Close() error                     { return nil }
func (c *fakePacketConn) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *fakePacketConn) SetDeadline(time.Time) error      { return nil }
func (c *fakePacketConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakePacketConn) SetWriteDeadline(time.Time) error { return nil }

func TestTrackedPacketConnDropsOverBudgetUDP(t *testing.T) {
	registry := NewAllocationRegistry()
	registry.SetBandwidth("acct", 1)
	if !registry.Allow("acct", minBurstBytes-536) {
		t.Fatal("failed to pre-consume the bucket")
	}
	addr := &net.UDPAddr{IP: net.IPv4(203, 0, 113, 1), Port: 9999}
	conn := &fakePacketConn{packets: []queuedPacket{
		{data: make([]byte, 1000), addr: addr},
		{data: []byte("ok"), addr: addr},
	}}
	tracked := &trackedPacketConn{PacketConn: conn, registry: registry, accountID: "acct"}
	buf := make([]byte, 2048)
	n, _, err := tracked.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if n != 2 || string(buf[:n]) != "ok" {
		t.Fatalf("ReadFrom = %q, want the small packet after dropping the over-budget one", buf[:n])
	}

	// Writes over budget are silently dropped (UDP semantics).
	if _, err := tracked.WriteTo(make([]byte, 1000), addr); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if len(conn.writes) != 0 {
		t.Fatalf("over-budget write reached the socket: %d writes", len(conn.writes))
	}
}

func TestLimitedRelayGeneratorTracksConnections(t *testing.T) {
	registry := NewAllocationRegistry()
	base := &fakeRelayGenerator{}
	generator := newLimitedRelayGenerator(base, registry)

	base.packetConn = &fakePacketConn{}
	pc, _, err := generator.AllocatePacketConn(turnAllocateConfig("acct"))
	if err != nil {
		t.Fatalf("AllocatePacketConn: %v", err)
	}
	if registry.AllocationCount("acct") != 1 {
		t.Fatalf("allocation count = %d, want 1", registry.AllocationCount("acct"))
	}
	_ = pc.Close()
	if registry.AllocationCount("acct") != 0 {
		t.Fatalf("allocation count = %d after close, want 0", registry.AllocationCount("acct"))
	}

	base.listener = &fakeListener{}
	listener, _, err := generator.AllocateListener(turnAllocateConfig("acct"))
	if err != nil {
		t.Fatalf("AllocateListener: %v", err)
	}
	if registry.AllocationCount("acct") != 1 {
		t.Fatalf("listener allocation count = %d, want 1", registry.AllocationCount("acct"))
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("listener close: %v", err)
	}
	if registry.AllocationCount("acct") != 0 {
		t.Fatalf("listener allocation count = %d after close, want 0", registry.AllocationCount("acct"))
	}
}

// The generator's config type is the pion alias; a local helper keeps the test
// readable without importing the internal allocation package.
func turnAllocateConfig(userID string) turn.AllocateListenerConfig {
	return turn.AllocateListenerConfig{Network: "udp4", UserID: userID}
}

type fakeRelayGenerator struct {
	packetConn net.PacketConn
	listener   net.Listener
}

func (g *fakeRelayGenerator) Validate() error { return nil }
func (g *fakeRelayGenerator) AllocatePacketConn(turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	return g.packetConn, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50000}, nil
}
func (g *fakeRelayGenerator) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return g.listener, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50000}, nil
}
func (g *fakeRelayGenerator) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) {
	left, _ := net.Pipe()
	return left, nil
}

type fakeListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *fakeListener) Accept() (net.Conn, error) {
	if l.closed == nil {
		l.closed = make(chan struct{})
	}
	<-l.closed
	return nil, net.ErrClosed
}
func (l *fakeListener) Close() error {
	l.once.Do(func() {
		if l.closed == nil {
			l.closed = make(chan struct{})
		}
		close(l.closed)
	})
	return nil
}
func (l *fakeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
