package httpapi

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// TestResourcesTurnCredentialGolden pins the coturn REST formula with a fixed
// secret, account and clock. The expected value was derived with Node's
// createHmac("sha1", secret).update(username).digest("base64") and is copied
// here as a golden fixture (never re-derived in the assertion).
func TestResourcesTurnCredentialGolden(t *testing.T) {
	const (
		secret    = "test-turn-shared-secret"
		accountID = "11111111-2222-3333-4444-555555555555"
		wantUser  = "1794355200:11111111-2222-3333-4444-555555555555"
		wantCred  = "Gh2Vomp6hjL4RCaov1qgxWPzxHs="
	)
	now := time.Unix(1794355200-3600, 0).UTC()
	username, credential, expiresAt := mintTurnCredential(secret, accountID, now, 3600)
	if username != wantUser {
		t.Fatalf("username = %q, want %q", username, wantUser)
	}
	if credential != wantCred {
		t.Errorf("credential = %q, want %q", credential, wantCred)
	}
	if expiresAt.Unix() != 1794355200 || expiresAt.Location() != time.UTC {
		t.Errorf("expiresAt = %v, want unix 1794355200 UTC", expiresAt)
	}

	// Sanity: the function is exactly HMAC-SHA1 + base64.
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(wantUser))
	if got := base64.StdEncoding.EncodeToString(mac.Sum(nil)); got != wantCred {
		t.Errorf("reference HMAC = %q, want %q", got, wantCred)
	}
}

func TestResourcesValidateTargetURL(t *testing.T) {
	const maxLength = 255
	valid := []string{
		"https://example.com",
		"http://127.0.0.1:8788/app",
		"https://example.com/path?q=1",
	}
	for _, raw := range valid {
		got, ok := validateTargetURL(raw, maxLength)
		if !ok || got != raw {
			t.Errorf("validateTargetURL(%q) = (%q, %v), want valid", raw, got, ok)
		}
	}
	invalid := []string{
		"",
		"   ",
		"ftp://example.com",
		"example.com",
		"https://",
		"https://user:pass@example.com",
		"https://example.com#frag",
		"http://169.254.169.254/latest/meta-data",
		"http://metadata.google.internal/",
		"https://example.com/" + strings.Repeat("a", maxLength),
	}
	for _, raw := range invalid {
		if got, ok := validateTargetURL(raw, maxLength); ok {
			t.Errorf("validateTargetURL(%q) = %q, want invalid", raw, got)
		}
	}
}

func TestResourcesValidateTunnelTarget(t *testing.T) {
	validHosts := map[string]string{
		"127.0.0.1":       "127.0.0.1",
		"LOCALHOST":       "localhost",
		"api.Example.com": "api.example.com",
		"my-box":          "my-box",
	}
	for raw, want := range validHosts {
		got, ok := validateTunnelTargetHost(raw)
		if !ok || got != want {
			t.Errorf("validateTunnelTargetHost(%q) = (%q, %v), want %q", raw, got, ok, want)
		}
	}
	invalidHosts := []string{
		"", "   ", "http://localhost", "localhost:8080", "host/path", "user@host",
		".leading", "trailing.", "double..dot", "-bad", "bad-", "has space",
		"研究.example",
	}
	for _, raw := range invalidHosts {
		if got, ok := validateTunnelTargetHost(raw); ok {
			t.Errorf("validateTunnelTargetHost(%q) = %q, want invalid", raw, got)
		}
	}

	for _, port := range []int{1, 80, 8788, 65_535} {
		if !validateTunnelTargetPort(port) {
			t.Errorf("validateTunnelTargetPort(%d) = false, want true", port)
		}
	}
	for _, port := range []int{-1, 0, 65_536} {
		if validateTunnelTargetPort(port) {
			t.Errorf("validateTunnelTargetPort(%d) = true, want false", port)
		}
	}
}

func TestResourcesServiceSlug(t *testing.T) {
	for _, raw := range []string{"app", "web", "docs", "APP", " Web "} {
		got, ok := normalizeServiceSlug(raw)
		if !ok || got != strings.ToLower(strings.TrimSpace(raw)) {
			t.Errorf("normalizeServiceSlug(%q) = (%q, %v)", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "nope", "a", "app2", "registry", "app-extra", "中文"} {
		if got, ok := normalizeServiceSlug(raw); ok {
			t.Errorf("normalizeServiceSlug(%q) = %q, want invalid", raw, got)
		}
	}
}

// TestResourcesRenderFrpcToml pins the one-shot frpc document byte-for-byte.
func TestResourcesRenderFrpcToml(t *testing.T) {
	got := renderFrpcToml(
		"tunnel.fde2e.com", 13790, true,
		"11111111-2222-3333-4444-555555555555", "tunnel-11111111-2222-3333-4444-555555555555",
		"app-alice", "tok\"en\\value", "127.0.0.1", 8788,
	)
	want := strings.Join([]string{
		"# FDE2E 官方通道 frpc 配置（令牌仅本次显示，请妥善保存）",
		`serverAddr = "tunnel.fde2e.com"`,
		"serverPort = 13790",
		"transport.tls.enable = true",
		`metadatas.channelId = "11111111-2222-3333-4444-555555555555"`,
		`metadatas.channelToken = "tok\"en\\value"`,
		"",
		"[[proxies]]",
		`name = "tunnel-11111111-2222-3333-4444-555555555555"`,
		`type = "http"`,
		`localIP = "127.0.0.1"`,
		"localPort = 8788",
		`subdomain = "app-alice"`,
		"",
	}, "\n")
	if got != want {
		t.Errorf("renderFrpcToml mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestResourcesRandomTokenAndHash(t *testing.T) {
	token, err := randomToken(32)
	if err != nil {
		t.Fatalf("randomToken: %v", err)
	}
	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (256-bit base64url)", len(token))
	}
	hash := hashToken(token)
	if len(hash) != 64 || hash == token {
		t.Errorf("hashToken = %q, want 64 hex chars distinct from the token", hash)
	}
	other, err := randomToken(32)
	if err != nil {
		t.Fatalf("randomToken second: %v", err)
	}
	if other == token {
		t.Error("two random tokens are identical")
	}
}
