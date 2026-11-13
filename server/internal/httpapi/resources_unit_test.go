package httpapi

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/edge/site"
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

func TestResourcesValidateUpstreamTarget(t *testing.T) {
	const maxLength = 255
	valid := []string{
		"https://example.com",
		"https://example.com/api/v1",
		"http://example.com:8080/app",
	}
	for _, raw := range valid {
		if _, err := site.ValidateUpstreamTarget(raw, maxLength); err != nil {
			t.Errorf("ValidateUpstreamTarget(%q) error = %v, want valid", raw, err)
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
		"https://example.com/path?q=1",
		"https://example.com/../admin",
		"https://example.com/%2e%2e/admin",
		"http://169.254.169.254/latest/meta-data",
		"http://metadata.google.internal/",
		"http://127.0.0.1:8788/app",
		"http://10.0.0.5/",
		"http://192.168.1.10/",
		"http://[::1]/",
		"http://localhost:3000/",
		"http://db.internal/",
		"https://example.com/" + strings.Repeat("a", maxLength),
	}
	for _, raw := range invalid {
		if _, err := site.ValidateUpstreamTarget(raw, maxLength); err == nil {
			t.Errorf("ValidateUpstreamTarget(%q) accepted an unsafe target", raw)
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

func TestResourcesValidateHeaders(t *testing.T) {
	headers, err := validateEndpointHeaderSet(map[string]string{
		"X-Api-Key":    "secret",
		"X-Project-ID": "project",
	})
	if err != nil {
		t.Fatalf("validateEndpointHeaderSet: %v", err)
	}
	if len(headers) != 2 || headers[0].Name != "x-api-key" || headers[1].Name != "x-project-id" {
		t.Fatalf("headers = %+v, want normalized lowercase names in sorted order", headers)
	}

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{"forbidden host", map[string]string{"Host": "evil"}},
		{"forbidden authorization", map[string]string{"Authorization": "Bearer x"}},
		{"forbidden cookie", map[string]string{"Cookie": "a=b"}},
		{"forbidden forwarded", map[string]string{"X-Forwarded-For": "1.2.3.4"}},
		{"forbidden content-length", map[string]string{"Content-Length": "10"}},
		{"illegal name", map[string]string{"X Bad": "v"}},
		{"empty value", map[string]string{"X-Empty": ""}},
		{"crlf value", map[string]string{"X-CRLF": "a\r\nInjected: 1"}},
	}
	for _, tc := range cases {
		if _, err := validateEndpointHeaderSet(tc.headers); err == nil {
			t.Errorf("%s: accepted %v", tc.name, tc.headers)
		}
	}

	// Normalised duplicates are rejected (JSON allows both spellings).
	if _, err := validateEndpointHeaderSet(map[string]string{
		"X-Api-Key": "a", "x-api-key": "b",
	}); err == nil {
		t.Error("case-insensitive duplicate headers were accepted")
	}
}

func TestResourcesBandwidthError(t *testing.T) {
	err := bandwidthExhaustedError(20000, 18000, 4000, 2000)
	if err.Code != apierr.CodeBandwidthExhausted || err.Status() != 409 {
		t.Fatalf("bandwidth error = %+v, want 409 E_BANDWIDTH_EXHAUSTED", err)
	}
	if !strings.Contains(err.Hint, "18000") {
		t.Errorf("hint = %q, want the allocation breakdown", err.Hint)
	}
}

// TestResourcesRenderFrpcToml pins the frpc document byte-for-byte.
func TestResourcesRenderFrpcToml(t *testing.T) {
	got := renderFrpcToml(
		"tunnel.fde2e.com", 13790, true,
		"11111111-2222-3333-4444-555555555555", "tunnel-11111111-2222-3333-4444-555555555555",
		"app-alice-hiveowner", "tok\"en\\value", "127.0.0.1", 8788, "http", 0, 4000,
	)
	want := strings.Join([]string{
		"# FDE2E 接入点配置（客户端：FRPC；令牌可在控制台详情页重新查看）",
		"# 带宽：本次下发 4000 kbps（固定预留或弹性份额）；权重/其它接入点/预留变化需重连 frpc 生效",
		`serverAddr = "tunnel.fde2e.com"`,
		"serverPort = 13790",
		"transport.tls.enable = true",
		"transport.heartbeatInterval = 10",
		"transport.heartbeatTimeout = 60",
		`metadatas.channelId = "11111111-2222-3333-4444-555555555555"`,
		`metadatas.channelToken = "tok\"en\\value"`,
		"",
		"[[proxies]]",
		`name = "tunnel-11111111-2222-3333-4444-555555555555"`,
		`type = "http"`,
		`localIP = "127.0.0.1"`,
		"localPort = 8788",
		`subdomain = "app-alice-hiveowner"`,
		"",
	}, "\n")
	if got != want {
		t.Errorf("renderFrpcToml mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}

	tcp := renderFrpcToml(
		"tunnel.fde2e.com", 13790, true,
		"11111111-2222-3333-4444-555555555555", "tunnel-11111111-2222-3333-4444-555555555555",
		"app-alice-hiveowner", "tok\"en\\value", "10.0.0.5", 5432, "tcp", 20001, 2500,
	)
	wantTCP := strings.Join([]string{
		"# FDE2E 接入点配置（客户端：FRPC；令牌可在控制台详情页重新查看）",
		"# 带宽：本次下发 2500 kbps（固定预留或弹性份额）；权重/其它接入点/预留变化需重连 frpc 生效",
		`serverAddr = "tunnel.fde2e.com"`,
		"serverPort = 13790",
		"transport.tls.enable = true",
		"transport.heartbeatInterval = 10",
		"transport.heartbeatTimeout = 60",
		`metadatas.channelId = "11111111-2222-3333-4444-555555555555"`,
		`metadatas.channelToken = "tok\"en\\value"`,
		"",
		"[[proxies]]",
		`name = "tunnel-11111111-2222-3333-4444-555555555555"`,
		`type = "tcp"`,
		`localIP = "10.0.0.5"`,
		"localPort = 5432",
		"remotePort = 20001",
		"",
	}, "\n")
	if tcp != wantTCP {
		t.Errorf("renderFrpcToml(tcp) mismatch:\n--- got ---\n%s\n--- want ---\n%s", tcp, wantTCP)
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

// TestResourcesEndpointFqdn pins the `<label>-<username>` address convention
// introduced on 2026-11-13 and its DNS single-label bound.
func TestResourcesEndpointFqdn(t *testing.T) {
	if got := endpointLabelSuffix(""); got != "" {
		t.Errorf("endpointLabelSuffix(\"\") = %q, want empty", got)
	}
	if got := endpointLabelSuffix("  HiveOwner "); got != "-hiveowner" {
		t.Errorf("endpointLabelSuffix normalisation = %q, want -hiveowner", got)
	}
	fqdn, err := buildEndpointFqdn("bing", "hiveowner", "site.fde2e.com")
	if err != nil || fqdn != "bing-hiveowner.site.fde2e.com" {
		t.Fatalf("buildEndpointFqdn = %q, %v", fqdn, err)
	}
	// The longest product inputs (31 + 1 + 30) stay within the DNS label bound.
	if _, err := buildEndpointFqdn(strings.Repeat("a", 31), strings.Repeat("b", 30), "site.fde2e.com"); err != nil {
		t.Errorf("max-length buildEndpointFqdn error = %v, want accepted", err)
	}
	// A legacy over-long username is rejected with actionable guidance instead
	// of producing an unparseable 64+ character first label.
	_, tooLong := buildEndpointFqdn("my-app", strings.Repeat("u", 60), "site.fde2e.com")
	if tooLong == nil || tooLong.Status() != 400 || tooLong.Code != apierr.CodeValidation {
		t.Fatalf("over-long buildEndpointFqdn = %v, want 400 E_VALIDATION", tooLong)
	}
	if !strings.Contains(tooLong.Hint, "63") {
		t.Errorf("over-long hint = %q, want the DNS bound", tooLong.Hint)
	}

	for fqdn, want := range map[string]string{
		"bing-hiveowner.site.fde2e.com": "bing-hiveowner",
		"plain":                         "plain",
		"":                              "",
	} {
		if got := endpointSubdomain(fqdn); got != want {
			t.Errorf("endpointSubdomain(%q) = %q, want %q", fqdn, got, want)
		}
	}
}
