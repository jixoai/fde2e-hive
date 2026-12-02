package tunnelclient_test

// Local frps E2E: runs `tunnelclient.Run` against a real frps v0.62.1 binary
// (no plugin/auth config, TLS off) and asserts the tunnel actually carries HTTP
// traffic. Gated by HIVE_TUNNEL_E2E=1 plus HIVE_FRPS_BIN pointing at a frps
// binary, so the default unit run stays hermetic and the CLI module does not
// pull in the server-side (prometheus) dependency graph.
//
// Evidence for tasks 6.3: the frps binary is built from
// github.com/fatedier/frp@v0.62.1, the same version the deployment runs
// (fatedier/frps:v0.62.1).

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/cli/internal/tunnelclient"
)

func TestRunAgainstLocalFrps(t *testing.T) {
	if os.Getenv("HIVE_TUNNEL_E2E") != "1" {
		t.Skip("set HIVE_TUNNEL_E2E=1 to run the local frps E2E")
	}

	controlPort := freePort(t)
	vhostPort := freePort(t)
	startFrps(t, controlPort, vhostPort)

	// The local service the tunnel should reach.
	local := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "tunnel-e2e-ok")
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local: %v", err)
	}
	localAddr := ln.Addr().(*net.TCPAddr)
	go func() { _ = local.Serve(ln) }()
	t.Cleanup(func() { _ = local.Close() })

	document := fmt.Sprintf(`serverAddr = "127.0.0.1"
serverPort = %d
transport.tls.enable = false
metadatas.channelId = "11111111-2222-3333-4444-555555555555"
metadatas.channelToken = "e2e-token"

[[proxies]]
name = "tunnel-11111111-2222-3333-4444-555555555555"
type = "http"
localIP = "127.0.0.1"
localPort = %d
subdomain = "e2e-alice"
`, controlPort, localAddr.Port)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out := &safeBuffer{}
	logOut := &safeBuffer{}
	done := make(chan error, 1)
	var result tunnelclient.Result
	go func() {
		var runErr error
		result, runErr = tunnelclient.Run(ctx, tunnelclient.Options{
			Fqdn:           "e2e-alice.site.fde2e.com",
			PublicURL:      fmt.Sprintf("http://e2e-alice.site.fde2e.com:%d", vhostPort),
			FrpcToml:       document,
			ProxyName:      "tunnel-11111111-2222-3333-4444-555555555555",
			EffectiveHost:  "127.0.0.1",
			EffectivePort:  localAddr.Port,
			StatusInterval: 200 * time.Millisecond,
			ReadyTimeout:   12 * time.Second,
			Out:            out,
			LogOut:         logOut,
		})
		done <- runErr
	}()

	// 1) proxy reaches running
	waitFor(t, 15*time.Second, func() bool { return strings.Contains(out.String(), "已连接") })

	// 2) real HTTP through the vhost reaches the local service
	client := &http.Client{Timeout: 5 * time.Second}
	var body string
	waitFor(t, 15*time.Second, func() bool {
		req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", vhostPort), nil)
		req.Host = "e2e-alice.site.fde2e.com"
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		payload, _ := io.ReadAll(resp.Body)
		body = string(payload)
		return resp.StatusCode == http.StatusOK && body == "tunnel-e2e-ok"
	})
	if body != "tunnel-e2e-ok" {
		t.Fatalf("tunnel body = %q, want tunnel-e2e-ok\nstdout:\n%s\nfrp log:\n%s", body, out.String(), logOut.String())
	}

	if strings.Contains(out.String()+logOut.String(), "e2e-token") {
		t.Fatal("token leaked into output")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
		// Result is written by the Run goroutine; read it only after it exits.
		if !result.Connected {
			t.Errorf("result.Connected = false after a successful tunnel")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	t.Logf("stdout:\n%s", out.String())
}

func startFrps(t *testing.T, controlPort, vhostPort int) {
	t.Helper()
	bin := os.Getenv("HIVE_FRPS_BIN")
	if bin == "" {
		t.Skip("HIVE_FRPS_BIN is not set; build frps from github.com/fatedier/frp@v0.62.1")
	}
	// frps does not read FRPS_* environment variables; it needs a real TOML
	// config. subDomainHost must match the client's subdomain so the vhost
	// router accepts the proxy.
	configPath := filepath.Join(t.TempDir(), "frps.toml")
	config := fmt.Sprintf("bindPort = %d\nvhostHTTPPort = %d\nsubDomainHost = \"site.fde2e.com\"\n", controlPort, vhostPort)
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write frps config: %v", err)
	}
	cmd := exec.Command(bin, "-c", configPath)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start frps: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
			}
		}
	})
	waitFor(t, 5*time.Second, func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", controlPort), 200*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func waitFor(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

// safeBuffer is a minimal concurrency-safe writer (the CLI writes from frp's
// goroutines while the test reads).
type safeBuffer struct {
	mu  chan struct{}
	buf []byte
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	if b.mu == nil {
		b.mu = make(chan struct{}, 1)
	}
	b.mu <- struct{}{}
	b.buf = append(b.buf, p...)
	<-b.mu
	return len(p), nil
}

func (b *safeBuffer) String() string {
	if b.mu == nil {
		b.mu = make(chan struct{}, 1)
	}
	b.mu <- struct{}{}
	defer func() { <-b.mu }()
	return string(b.buf)
}
