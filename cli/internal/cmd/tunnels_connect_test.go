package cmd

// `hive tunnels connect` contract tests. They pin the pre-flight decisions that
// do not need a live frps: proxy refuse, status refuse, missing target, dry-run
// plan, and the "token never reaches terminal" rule. The actual frp dial is
// covered by the frps E2E (see tasks 6.3) and the tunnelclient package tests.

import (
	"net/http"
	"strings"
	"testing"
)

const connectTunnelFixture = `{
  "id": "` + tunnelIDFixture + `",
  "userId": "acct-1",
  "username": "alice",
  "label": "tunnel-alice",
  "fqdn": "tunnel-alice.site.fde2e.com",
  "url": "https://tunnel-alice.site.fde2e.com",
  "publicUrl": "https://tunnel-alice.site.fde2e.com",
  "mode": "tunnel",
  "protocol": "http",
  "client": "frpc",
  "status": "active",
  "targetUrl": null,
  "upstreamPathMode": "prefix",
  "targetHost": "127.0.0.1",
  "targetPort": 8788,
  "remotePort": null,
  "headerNames": null,
  "bandwidthKbps": 4000,
  "bandwidthMode": "fixed",
  "bandwidthWeight": 1,
  "effectiveBandwidthKbps": 4000,
  "expiresAt": null,
  "createdAt": "2026-01-01T00:00:00Z",
  "revokedAt": null,
  "lastSeenAt": null,
  "frpc": {
    "serverAddr": "127.0.0.1",
    "serverPort": 1,
    "tls": true,
    "protocol": "http",
    "fqdn": "tunnel-alice.site.fde2e.com",
    "subdomain": "tunnel-alice",
    "subdomainHost": "site.fde2e.com",
    "proxyName": "tunnel-` + tunnelIDFixture + `",
    "targetHost": "127.0.0.1",
    "targetPort": 8788,
    "publicUrl": "https://tunnel-alice.site.fde2e.com",
    "bandwidthKbps": 4000
  }
}`

func TestTunnelsConnectDryRunPrintsPlanWithoutNetwork(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("--dry-run connect must not reach the server")
		return http.StatusOK, "{}"
	})
	code, stdout, stderr := runCLI(t, app, "", "--dry-run", "tunnels", "connect", tunnelIDFixture)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("dry run wrote to stdout: %q", stdout)
	}
	mustContain(t, stderr, "只打印计划", "dry-run hint")
	mustContain(t, stderr, tunnelIDFixture, "dry-run plan id")
	if len(log.snapshot()) != 0 {
		t.Fatalf("calls = %d, want 0", len(log.snapshot()))
	}
}

func TestTunnelsConnectRefusesProxyTunnel(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"tunnel":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "tunnels", "connect", tunnelIDFixture)
	if code == 0 {
		t.Fatalf("proxy connect must fail\nstderr=%s", stderr)
	}
	mustContain(t, stderr, "HTTP 隧道", "proxy refuse")
	mustContain(t, stderr, "没有客户端", "proxy refuse reason")
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Path != "/api/tunnels/"+tunnelIDFixture {
		t.Fatalf("calls = %#v, want one detail read only", calls)
	}
}

func TestTunnelsConnectRefusesInactiveTunnel(t *testing.T) {
	for _, status := range []string{"revoked", "expired"} {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			detail := strings.Replace(connectTunnelFixture, `"status": "active"`, `"status": "`+status+`"`, 1)
			return http.StatusOK, `{"tunnel":` + detail + `}`
		})
		code, _, stderr := runCLI(t, app, "", "tunnels", "connect", tunnelIDFixture)
		if code == 0 {
			t.Fatalf("%s connect must fail\nstderr=%s", status, stderr)
		}
		mustContain(t, stderr, "不能连接", status+" refuse")
		mustContain(t, stderr, "hive tunnels get "+tunnelIDFixture, status+" next step")
		if calls := log.snapshot(); len(calls) != 1 {
			t.Fatalf("%s calls = %d, want 1 (detail only)", status, len(calls))
		}
	}
}

func TestTunnelsConnectRequiresLocalTarget(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		detail := strings.Replace(connectTunnelFixture, `"targetPort": 8788,`, `"targetPort": null,`, 1)
		return http.StatusOK, `{"tunnel":` + detail + `}`
	})
	code, _, stderr := runCLI(t, app, "", "tunnels", "connect", tunnelIDFixture)
	if code == 0 {
		t.Fatalf("connect without a target must fail\nstderr=%s", stderr)
	}
	mustContain(t, stderr, "没有登记本机目标", "missing target")
	mustContain(t, stderr, "--local-port", "missing target next step")
}

func TestTunnelsConnectValidatesLocalPort(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("invalid flags must not reach the server")
		return http.StatusOK, "{}"
	})
	code, _, stderr := runCLI(t, app, "", "tunnels", "connect", tunnelIDFixture, "--local-port", "70000")
	if code != 2 {
		t.Fatalf("exit = %d, want usage error 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "1-65535", "port range")
	if len(log.snapshot()) != 0 {
		t.Fatalf("calls = %d, want 0", len(log.snapshot()))
	}
}

func TestTunnelsConnectNeverPrintsToken(t *testing.T) {
	const token = "hive_tunnel_secret_value"
	app, log := newCallLogApp(t, func(_ int, call httpCall) (int, string) {
		switch call.Path {
		case "/api/tunnels/" + tunnelIDFixture:
			return http.StatusOK, `{"tunnel":` + connectTunnelFixture + `}`
		case "/api/tunnels/" + tunnelIDFixture + "/credentials":
			// The frpc document carries the token; the CLI must not echo it.
			payload := `{"token":"` + token + `","frpcToml":"serverAddr = \"127.0.0.1\"\nserverPort = 1\nmetadatas.channelToken = \"` + token + `\"\n"}`
			return http.StatusOK, payload
		}
		t.Fatalf("unexpected path %s", call.Path)
		return http.StatusNotFound, "{}"
	})
	// A short connect attempt: the frp client will fail to reach a real frps,
	// but every pre-flight line must already be printed without the token.
	code, stdout, stderr := runCLI(t, app, "", "tunnels", "connect", tunnelIDFixture, "--local-port", "8788")
	if code == 0 {
		t.Fatalf("connect against a non-frps origin should fail, not hang\nstderr=%s", stderr)
	}
	for _, stream := range []string{stdout, stderr} {
		mustNotContain(t, stream, token, "connect output")
	}
	calls := log.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want detail + credentials", len(calls))
	}
	if calls[0].Path != "/api/tunnels/"+tunnelIDFixture || calls[1].Path != "/api/tunnels/"+tunnelIDFixture+"/credentials" {
		t.Fatalf("call order = %s then %s", calls[0].Path, calls[1].Path)
	}
}
