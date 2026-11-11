package webrtc

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	pionturn "github.com/pion/turn/v5"
)

// freeRelayRange asks the kernel for a currently free UDP port and uses it as
// the base of a small relay range (the TURN server itself binds range ports on
// demand).
func freeRelayRange(t *testing.T) (uint16, uint16) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe free UDP port: %v", err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	if port > 65_500 {
		port = 49_500
	}
	return uint16(port), uint16(port + 16)
}

func startTestTURNServer(t *testing.T, mutate func(*TURNConfig)) *TURNServer {
	t.Helper()
	minPort, maxPort := freeRelayRange(t)
	cfg := TURNConfig{
		Realm:        DefaultTURNRealm,
		Secret:       nodeTestTurnSecret,
		ListenIP:     "127.0.0.1",
		Port:         0,
		RelayIP:      net.ParseIP("127.0.0.1"),
		RelayMinPort: minPort,
		RelayMaxPort: maxPort,
		LogWriter:    io.Discard,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	server, err := NewTURNServer(cfg)
	if err != nil {
		t.Fatalf("NewTURNServer: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

// newTURNClient builds a listening TURN client bound to a loopback socket. The
// client and socket are closed by test cleanup (after any explicit allocation
// cleanup registered later).
func newTURNClient(t *testing.T, server *TURNServer, username, password string) *pionturn.Client {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("client socket: %v", err)
	}
	client, err := pionturn.NewClient(&pionturn.ClientConfig{
		STUNServerAddr: server.UDPAddr().String(),
		TURNServerAddr: server.UDPAddr().String(),
		Username:       username,
		Password:       password,
		Realm:          DefaultTURNRealm,
		Conn:           conn,
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("turn client: %v", err)
	}
	if err := client.Listen(); err != nil {
		client.Close()
		_ = conn.Close()
		t.Fatalf("turn client listen: %v", err)
	}
	t.Cleanup(func() {
		client.Close()
		_ = conn.Close()
	})
	return client
}

// allocate runs a real TURN Allocate against the embedded server. The returned
// cleanup deallocates the relay and must be called before the server closes.
func allocate(t *testing.T, server *TURNServer, username, password string) (net.PacketConn, func(), error) {
	t.Helper()
	client := newTURNClient(t, server, username, password)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	relayed, err := client.AllocateWithContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	return relayed, func() {
		_ = relayed.Close()
	}, nil
}

func TestRESTCredentialAllocation(t *testing.T) {
	server := startTestTURNServer(t, nil)
	credential, err := Mint(nodeTestTurnSecret, "u_demo", 600, time.Now())
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	relayed, cleanup, err := allocate(t, server, credential.Username, credential.Password)
	if err != nil {
		t.Fatalf("Allocate with a REST credential: %v", err)
	}
	defer cleanup()
	if relayed.LocalAddr() == nil {
		t.Fatal("allocation returned no relay address")
	}
	relayAddr, ok := relayed.LocalAddr().(*net.UDPAddr)
	if !ok || !relayAddr.IP.Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("relay address = %v", relayed.LocalAddr())
	}
	if count := server.AllocationCount(); count < 1 {
		t.Fatalf("AllocationCount = %d", count)
	}
}

func TestAllocationReleasesRelayPort(t *testing.T) {
	server := startTestTURNServer(t, nil)
	credential, err := Mint(nodeTestTurnSecret, "u_demo", 600, time.Now())
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	relayed, cleanup, err := allocate(t, server, credential.Username, credential.Password)
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	relayAddr, ok := relayed.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("relay address = %v", relayed.LocalAddr())
	}
	cleanup() // sends Refresh lifetime=0, then closes the client socket

	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, bindErr := net.ListenPacket("udp4", relayAddr.String())
		if bindErr == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay port %s was not released after deallocation: %v", relayAddr, bindErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestExpiredRESTCredentialRejected(t *testing.T) {
	server := startTestTURNServer(t, nil)
	credential, err := Mint(nodeTestTurnSecret, "u_old", 600, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	_, cleanup, err := allocate(t, server, credential.Username, credential.Password)
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("expired credential must not allocate")
	}
}

func TestPeerPolicyDeniesLoopbackPermission(t *testing.T) {
	server := startTestTURNServer(t, nil)
	credential, err := Mint(nodeTestTurnSecret, "u_demo", 600, time.Now())
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	client := newTURNClient(t, server, credential.Username, credential.Password)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.AllocateWithContext(ctx); err != nil {
		t.Fatalf("Allocate: %v", err)
	}

	loopback := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9}
	if err := client.CreatePermission(loopback); err == nil {
		t.Fatal("permission for a loopback peer must be denied by the default policy")
	}
	public := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	if err := client.CreatePermission(public); err != nil {
		t.Fatalf("permission for a public peer should be allowed: %v", err)
	}
}

func TestPeerPolicyAllowsLoopbackWhenConfigured(t *testing.T) {
	server := startTestTURNServer(t, func(cfg *TURNConfig) {
		cfg.Peer.AllowLoopback = true
	})
	credential, err := Mint(nodeTestTurnSecret, "u_demo", 600, time.Now())
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	client := newTURNClient(t, server, credential.Username, credential.Password)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.AllocateWithContext(ctx); err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	loopback := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9}
	if err := client.CreatePermission(loopback); err != nil {
		t.Fatalf("loopback permission should be allowed when configured: %v", err)
	}
}

func TestStaticLongTermCredentialAllocation(t *testing.T) {
	server := startTestTURNServer(t, func(cfg *TURNConfig) {
		cfg.Secret = ""
		cfg.StaticUsername = "turn-ops"
		cfg.StaticPassword = "turn-ops-password"
	})
	_, cleanup, err := allocate(t, server, "turn-ops", "turn-ops-password")
	if err != nil {
		t.Fatalf("Allocate with static credentials: %v", err)
	}
	defer cleanup()
}

func TestWrongPasswordRejected(t *testing.T) {
	server := startTestTURNServer(t, nil)
	credential, err := Mint(nodeTestTurnSecret, "u_demo", 600, time.Now())
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	_, cleanup, err := allocate(t, server, credential.Username, "wrong-password")
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("wrong password must not allocate")
	}
}

func TestServerCloseReleasesPorts(t *testing.T) {
	server := startTestTURNServer(t, nil)
	udpAddr := server.UDPAddr().String()
	tcpAddr := server.TCPAddr()
	if tcpAddr == nil {
		t.Fatal("TCP listener was not started")
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second Close should be a no-op: %v", err)
	}

	udpConn, err := net.ListenPacket("udp4", udpAddr)
	if err != nil {
		t.Fatalf("UDP port %s not released: %v", udpAddr, err)
	}
	_ = udpConn.Close()
	tcpListener, err := net.Listen("tcp4", tcpAddr.String())
	if err != nil {
		t.Fatalf("TCP port %s not released: %v", tcpAddr, err)
	}
	_ = tcpListener.Close()
}

func TestDisableTCP(t *testing.T) {
	server := startTestTURNServer(t, func(cfg *TURNConfig) { cfg.DisableTCP = true })
	if server.TCPAddr() != nil {
		t.Fatalf("TCP listener should be disabled, got %v", server.TCPAddr())
	}
}

func TestProbeSTUNAgainstEmbeddedServer(t *testing.T) {
	server := startTestTURNServer(t, nil)
	port := server.UDPAddr().(*net.UDPAddr).Port
	result := ProbeSTUN(context.Background(), "127.0.0.1", port, time.Second)
	if !result.Reachable {
		t.Fatalf("probe failed: %+v", result)
	}
	if result.RTTMs < 0 {
		t.Fatalf("negative rtt: %+v", result)
	}
}

func TestProbeSTUNUnreachable(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	result := ProbeSTUN(context.Background(), "127.0.0.1", port, 200*time.Millisecond)
	if result.Reachable {
		t.Fatalf("closed port should be unreachable: %+v", result)
	}
}
