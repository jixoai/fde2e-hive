package tunnelclient

// Unit tests for the frp-document plumbing that `hive tunnels connect` relies
// on. They intentionally stop at the config layer: the network dial is covered
// by the frps E2E (tasks 6.3). What is asserted here is exactly the part that
// can silently break without a server: the server-rendered TOML parses under
// frp's own loader, one proxy is enforced, and local overrides ride on the
// proxy config rather than inventing routing fields.

import (
	"strings"
	"testing"
)

// serverDocument mirrors what renderFrpcToml emits for an HTTP tunnel.
const serverDocument = `# FDE2E 隧道配置（客户端：FRPC；令牌可在控制台详情页重新查看）
# 带宽：本次下发 4000 kbps（固定预留或弹性份额）；权重/其它隧道/预留变化需重连客户端生效
serverAddr = "tunnel.fde2e.com"
serverPort = 13600
transport.tls.enable = true
transport.heartbeatInterval = 10
transport.heartbeatTimeout = 60
metadatas.channelId = "11111111-2222-3333-4444-555555555555"
metadatas.channelToken = "test-token-value"

[[proxies]]
name = "tunnel-11111111-2222-3333-4444-555555555555"
type = "http"
localIP = "127.0.0.1"
localPort = 8788
subdomain = "tunnel-alice"
`

func TestLoadClientConfigParsesServerDocument(t *testing.T) {
	common, proxies, err := loadClientConfig(serverDocument)
	if err != nil {
		t.Fatalf("loadClientConfig: %v", err)
	}
	if common.ServerAddr != "tunnel.fde2e.com" || common.ServerPort != 13600 {
		t.Fatalf("common = %s:%d", common.ServerAddr, common.ServerPort)
	}
	if common.Metadatas["channelToken"] != "test-token-value" {
		t.Fatalf("channelToken not loaded from the server document")
	}
	if len(proxies) != 1 {
		t.Fatalf("proxies = %d, want 1", len(proxies))
	}
	base := proxies[0].GetBaseConfig()
	if base == nil || base.LocalIP != "127.0.0.1" || base.LocalPort != 8788 {
		t.Fatalf("base = %#v", base)
	}
	if base.Name != "tunnel-11111111-2222-3333-4444-555555555555" {
		t.Fatalf("proxy name = %q (server pins it for frps validation)", base.Name)
	}
}

func TestLoadClientConfigRejectsGarbage(t *testing.T) {
	if _, _, err := loadClientConfig("[[proxies]\nname = broken"); err == nil {
		t.Fatal("malformed TOML must fail")
	}
	if _, _, err := loadClientConfig(""); err == nil {
		t.Fatal("empty document must fail")
	}
}

func TestApplyLocalOverrideReplacesTarget(t *testing.T) {
	_, proxies, err := loadClientConfig(serverDocument)
	if err != nil {
		t.Fatalf("loadClientConfig: %v", err)
	}
	if err := applyLocalOverride(proxies[0], "0.0.0.0", 9090); err != nil {
		t.Fatalf("applyLocalOverride: %v", err)
	}
	base := proxies[0].GetBaseConfig()
	if base.LocalIP != "0.0.0.0" || base.LocalPort != 9090 {
		t.Fatalf("override not applied: %s:%d", base.LocalIP, base.LocalPort)
	}
	// The proxy type and pinned name must survive the override: frps validates
	// both, so a rewrite here would make the tunnel unreachable.
	if base.Type != "http" {
		t.Fatalf("proxy type changed to %q", base.Type)
	}
}

func TestApplyLocalOverrideKeepsServerTargetByDefault(t *testing.T) {
	_, proxies, err := loadClientConfig(serverDocument)
	if err != nil {
		t.Fatalf("loadClientConfig: %v", err)
	}
	if err := applyLocalOverride(proxies[0], "", 0); err != nil {
		t.Fatalf("applyLocalOverride: %v", err)
	}
	base := proxies[0].GetBaseConfig()
	if base.LocalIP != "127.0.0.1" || base.LocalPort != 8788 {
		t.Fatalf("server target not preserved: %s:%d", base.LocalIP, base.LocalPort)
	}
}

func TestApplyLocalOverrideValidatesPort(t *testing.T) {
	_, proxies, err := loadClientConfig(serverDocument)
	if err != nil {
		t.Fatalf("loadClientConfig: %v", err)
	}
	if err := applyLocalOverride(proxies[0], "", 70000); err == nil {
		t.Fatal("out-of-range port must fail")
	}
	if err := applyLocalOverride(proxies[0], "  ", 0); err != nil {
		t.Fatalf("blank host should be ignored: %v", err)
	}
}

func TestRunRejectsEmptyDocumentBeforeDial(t *testing.T) {
	_, err := Run(t.Context(), Options{FrpcToml: "   "})
	if err == nil || !strings.Contains(err.Error(), "frpc 配置") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsMultiProxyDocument(t *testing.T) {
	doc := serverDocument + `
[[proxies]]
name = "extra"
type = "http"
localIP = "127.0.0.1"
localPort = 8080
subdomain = "extra-alice"
`
	_, err := Run(t.Context(), Options{FrpcToml: doc, LocalPort: 8788})
	if err == nil || !strings.Contains(err.Error(), "一个隧道只允许一个") {
		t.Fatalf("err = %v", err)
	}
}
