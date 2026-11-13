package httpapi_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/edge/site"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// Resources slice contract tests (endpoints / TURN). They run against the
// isolated Go dev database and clean up through seedAccount's cascade.

func promoteToAdmin(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("promote account %s to admin: %v", accountID, err)
	}
}

// stringField and numberField live in accounts_test.go (same package); the
// slice files must not redeclare them.

func itemsField(t *testing.T, body []byte) []any {
	t.Helper()
	items, ok := decode(t, body)["items"].([]any)
	if !ok {
		t.Fatalf("response has no items array: %s", body)
	}
	return items
}

const testAuthSecret = "test-auth-secret-0123456789abcdef"

func resourceSettingsEnv(t *testing.T) {
	t.Helper()
	t.Setenv("FRPS_SUBDOMAIN_HOST", "site.fde2e.com")
	t.Setenv("TARGET_MAX_LENGTH", "2048")
	t.Setenv("TUNNEL_FRPS_SERVER_ADDR", "tunnel.fde2e.com")
	t.Setenv("TUNNEL_FRPS_SERVER_PORT", "13790")
	t.Setenv("TUNNEL_FRPS_TLS", "true")
	t.Setenv("TUNNEL_DEFAULT_TARGET_HOST", "127.0.0.1")
	t.Setenv("TUNNEL_DEFAULT_TARGET_PORT", "8788")
	t.Setenv("AUTH_SECRET", testAuthSecret)
}

// doToken sends a request with a personal API token and no session cookie.
func (e *testEnv) doToken(t *testing.T, method, path, body, token string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build token request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s (token): %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read token response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func createProxyEndpoint(t *testing.T, env *testEnv, label, target string) map[string]any {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":%q}`, label, target), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create proxy endpoint status = %d, body %s", res.status, res.body)
	}
	return objectField(t, decode(t, res.body), "endpoint")
}

// TestResourcesAuthAndScope covers the fail-closed session gate and the
// admin-only widening rules for the endpoints list.
func TestResourcesAuthAndScope(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)

	anonymous := newTestEnv(t, pool, nil)
	id := "11111111-1111-4111-8111-111111111111"
	anonymousPaths := []struct{ method, path string }{
		{http.MethodGet, "/api/endpoints/options"},
		{http.MethodGet, "/api/endpoints"},
		{http.MethodPost, "/api/endpoints"},
		{http.MethodGet, "/api/endpoints/" + id},
		{http.MethodPatch, "/api/endpoints/" + id},
		{http.MethodPost, "/api/endpoints/" + id + "/revoke"},
		{http.MethodPost, "/api/endpoints/" + id + "/release"},
		{http.MethodPost, "/api/endpoints/" + id + "/rotate-token"},
		{http.MethodGet, "/api/endpoints/bandwidth"},
		{http.MethodPut, "/api/endpoints/bandwidth"},
	}
	for _, tc := range anonymousPaths {
		res := anonymous.do(t, tc.method, tc.path, "", nil)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s %s without session status = %d, want 401 (body %s)", tc.method, tc.path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != apierrCodeUnauthenticated {
			t.Errorf("%s %s code = %v, want E_UNAUTHENTICATED", tc.method, tc.path, code)
		}
	}

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "r" + suffix
	password := "resources scope password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	for _, path := range []string{
		"/api/endpoints?page=1&pageSize=20&all=true",
		fmt.Sprintf("/api/endpoints?page=1&pageSize=20&userId=%s", accountID),
	} {
		res := env.do(t, http.MethodGet, path, "", nil)
		if res.status != http.StatusForbidden {
			t.Errorf("%s status = %d, want 403 (body %s)", path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
			t.Errorf("%s code = %v, want E_FORBIDDEN", path, code)
		}
	}
	for _, query := range []string{"status=bogus", "mode=bogus"} {
		if res := env.do(t, http.MethodGet, "/api/endpoints?page=1&pageSize=20&"+query, "", nil); res.status != http.StatusBadRequest {
			t.Errorf("invalid %s status = %d, want 400 (body %s)", query, res.status, res.body)
		}
	}

	adminName := "a" + suffix
	adminPassword := "resources admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPassword})
	promoteToAdmin(t, pool, adminID)
	loginOK(t, env, adminName, adminPassword)

	all := env.do(t, http.MethodGet, "/api/endpoints?page=1&pageSize=5&all=true", "", nil)
	if all.status != http.StatusOK {
		t.Fatalf("admin all=true status = %d, body %s", all.status, all.body)
	}
}

// TestEndpointProxyLifecycle covers creation validation, encrypted headers,
// listing/filtering, PATCH semantics and revoke/release.
func TestEndpointProxyLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "p" + suffix
	password := "endpoint proxy password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	options := env.do(t, http.MethodGet, "/api/endpoints/options", "", nil)
	if options.status != http.StatusOK {
		t.Fatalf("options status = %d, body %s", options.status, options.body)
	}
	optionsBody := decode(t, options.body)
	if optionsBody["siteDomain"] != "site.fde2e.com" || optionsBody["defaultBandwidthKbps"] != float64(4000) {
		t.Errorf("options = %v", optionsBody)
	}
	if optionsBody["accountBandwidthKbps"] != float64(20000) || optionsBody["turnBandwidthKbps"] != float64(2000) {
		t.Errorf("options bandwidth = %v", optionsBody)
	}
	if reserved, ok := optionsBody["reservedLabels"].([]any); !ok || len(reserved) == 0 {
		t.Errorf("reservedLabels missing: %v", optionsBody["reservedLabels"])
	}

	label := "docs-" + suffix
	createBody := fmt.Sprintf(`{
		"mode":"proxy",
		"label":%q,
		"targetUrl":"https://example.com/api",
		"upstreamPathMode":"strip",
		"headers":{"X-Api-Key":"super-secret","X-Project-ID":"proj-1"},
		"bandwidthKbps":5000,
		"expiresAt":%q
	}`, label, time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339))
	created := env.do(t, http.MethodPost, "/api/endpoints", createBody, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", created.status, created.body)
	}
	if cache := created.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("create Cache-Control = %q, want no-store", cache)
	}
	endpoint := objectField(t, decode(t, created.body), "endpoint")
	endpointID := stringField(t, endpoint, "id")
	wantFqdn := label + "-" + username + ".site.fde2e.com"
	if endpoint["fqdn"] != wantFqdn || endpoint["url"] != "https://"+wantFqdn {
		t.Errorf("fqdn/url = %v/%v, want %s", endpoint["fqdn"], endpoint["url"], wantFqdn)
	}
	if endpoint["label"] != label {
		t.Errorf("label = %v, want the bare user segment %q", endpoint["label"], label)
	}
	if endpoint["client"] != "" {
		t.Errorf("proxy client = %v, want an empty client", endpoint["client"])
	}
	if endpoint["mode"] != "proxy" || endpoint["protocol"] != "https" ||
		endpoint["status"] != "active" || endpoint["upstreamPathMode"] != "strip" {
		t.Errorf("endpoint fields = %v", endpoint)
	}
	if endpoint["userId"] != accountID || endpoint["username"] != username {
		t.Errorf("owner = %v/%v", endpoint["userId"], endpoint["username"])
	}
	if endpoint["targetUrl"] != "https://example.com/api" || endpoint["bandwidthKbps"] != float64(5000) {
		t.Errorf("target/bandwidth = %v/%v", endpoint["targetUrl"], endpoint["bandwidthKbps"])
	}
	if _, leaked := endpoint["token"]; leaked {
		t.Error("proxy creation leaked a token")
	}
	headerNames, _ := endpoint["headerNames"].([]any)
	if len(headerNames) != 2 || headerNames[0] != "x-api-key" || headerNames[1] != "x-project-id" {
		t.Errorf("headerNames = %v", headerNames)
	}
	if strings.Contains(string(created.body), "super-secret") {
		t.Error("API response leaked the header value")
	}

	// At-rest encryption: ciphertext only, decryptable with the derived key.
	var stored []byte
	if err := pool.QueryRow(context.Background(), `
		SELECT value_enc FROM endpoint_headers
		WHERE endpoint_id = $1::uuid AND name = 'x-api-key'`, endpointID).Scan(&stored); err != nil {
		t.Fatalf("read stored header: %v", err)
	}
	if strings.Contains(string(stored), "super-secret") {
		t.Error("header value is stored in plaintext")
	}
	key, err := endpointcrypto.DeriveKey(testAuthSecret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	plaintext, err := endpointcrypto.Decrypt(key, stored, endpointcrypto.HeaderAAD(endpointID, "x-api-key"))
	if err != nil || string(plaintext) != "super-secret" {
		t.Fatalf("decrypt stored header = %q, %v", plaintext, err)
	}

	// Detail/list never carry the value; both expose the sorted names.
	detail := env.do(t, http.MethodGet, "/api/endpoints/"+endpointID, "", nil)
	if detail.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.status, detail.body)
	}
	if strings.Contains(string(detail.body), "super-secret") {
		t.Error("detail response leaked the header value")
	}
	listed := env.do(t, http.MethodGet, "/api/endpoints?page=1&pageSize=20&search="+suffix, "", nil)
	if listed.status != http.StatusOK || len(itemsField(t, listed.body)) != 1 {
		t.Fatalf("list = %d %s", listed.status, listed.body)
	}

	// Validation failures.
	invalidBodies := []string{
		fmt.Sprintf(`{"mode":"proxy","label":%q,"targetUrl":"https://example.com"}`, "www"),
		fmt.Sprintf(`{"mode":"proxy","label":%q,"targetUrl":"https://example.com"}`, label),
		`{"mode":"proxy","label":"valid-label","targetUrl":"ftp://example.com"}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"https://example.com/x?q=1"}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"https://example.com/../admin"}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"http://127.0.0.1:8080"}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"http://169.254.169.254/latest/meta-data"}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"https://example.com","headers":{"Host":"evil"}}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"https://example.com","headers":{"X-Api-Key":"a\r\nInjected: 1"}}`,
		`{"mode":"proxy","label":"valid-label","targetUrl":"https://example.com","expiresAt":"2000-01-01T00:00:00Z"}`,
	}
	for _, body := range invalidBodies {
		res := env.do(t, http.MethodPost, "/api/endpoints", body, nil)
		if res.status != http.StatusBadRequest && res.status != http.StatusConflict {
			t.Errorf("invalid create %s status = %d, want 400/409 (body %s)", body, res.status, res.body)
		}
	}
	duplicate := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com"}`, label), nil)
	if duplicate.status != http.StatusConflict {
		t.Errorf("duplicate label status = %d, want 409 (body %s)", duplicate.status, duplicate.body)
	}

	// PATCH: target + path mode + bandwidth + expiry; headers replace whole set.
	patch := env.do(t, http.MethodPatch, "/api/endpoints/"+endpointID, fmt.Sprintf(`{
		"targetUrl":"https://example.org/v2",
		"upstreamPathMode":"prefix",
		"bandwidthKbps":6000,
		"headers":{"X-New-Header":"value"},
		"expiresAt":null
	}`), nil)
	if patch.status != http.StatusOK {
		t.Fatalf("patch status = %d, body %s", patch.status, patch.body)
	}
	patched := objectField(t, decode(t, patch.body), "endpoint")
	if patched["targetUrl"] != "https://example.org/v2" || patched["upstreamPathMode"] != "prefix" ||
		patched["bandwidthKbps"] != float64(6000) || patched["expiresAt"] != nil {
		t.Errorf("patched endpoint = %v", patched)
	}
	names, _ := patched["headerNames"].([]any)
	if len(names) != 1 || names[0] != "x-new-header" {
		t.Errorf("patched headerNames = %v", names)
	}
	if res := env.do(t, http.MethodPatch, "/api/endpoints/"+endpointID,
		`{"targetUrl":"http://127.0.0.1"}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("patch to an internal target status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPatch, "/api/endpoints/"+endpointID,
		`{"protocol":"http"}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("protocol/scheme mismatch status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Revoke stops resolution immediately (in-process hook) and is idempotent.
	var invalidated []string
	env2 := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.OnEndpointRouteChanged = func(fqdn string) { invalidated = append(invalidated, fqdn) }
	})
	loginOK(t, env2, username, password)
	if res := env2.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/revoke", "", nil); res.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", res.status, res.body)
	} else if revoked := decode(t, res.body); revoked["revoked"] != true {
		t.Errorf("revoke body = %v", revoked)
	}
	if len(invalidated) != 1 || invalidated[0] != wantFqdn {
		t.Errorf("route invalidation hook = %v, want [%s]", invalidated, wantFqdn)
	}
	again := env2.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/release", "", nil)
	if again.status != http.StatusOK {
		t.Fatalf("release after revoke status = %d, body %s", again.status, again.body)
	}
	if body := decode(t, again.body); body["ok"] != true || body["revoked"] != false {
		t.Errorf("release after revoke = %v, want ok=true revoked=false", body)
	}
	if res := env2.do(t, http.MethodPatch, "/api/endpoints/"+endpointID, `{"bandwidthKbps":100}`, nil); res.status != http.StatusConflict {
		t.Errorf("patch after revoke status = %d, want 409 (body %s)", res.status, res.body)
	}

	// The data-plane resolver sees no route for a revoked endpoint.
	queries := sqlcgen.New(pool)
	resolver := site.NewPgResolver(queries, "http://127.0.0.1:18080", nil)
	route, resolveErr := resolver.Resolve(context.Background(), wantFqdn)
	if resolveErr != nil || route != nil {
		t.Fatalf("resolver after revoke = %+v, %v; want no route", route, resolveErr)
	}
}

// TestEndpointTunnelLifecycle covers the one-shot token, rotation and the
// tunnel-specific validation.
func TestEndpointTunnelLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TUNNEL_TCP_ENABLED", "true")
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "t" + suffix
	password := "endpoint tunnel password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	label := "app-" + suffix
	created := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(`{
		"mode":"tunnel","label":%q,"targetHost":"127.0.0.1","targetPort":8788
	}`, label), nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create tunnel status = %d, body %s", created.status, created.body)
	}
	if cache := created.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("tunnel create Cache-Control = %q, want no-store", cache)
	}
	body := decode(t, created.body)
	endpoint := objectField(t, body, "endpoint")
	endpointID := stringField(t, endpoint, "id")
	token := stringField(t, body, "token")
	if token == "" {
		t.Fatal("tunnel creation returned no token")
	}
	if endpoint["mode"] != "tunnel" || endpoint["protocol"] != "http" ||
		endpoint["targetHost"] != "127.0.0.1" || endpoint["targetPort"] != float64(8788) {
		t.Errorf("tunnel endpoint = %v", endpoint)
	}
	wantSubdomain := label + "-" + username
	if endpoint["fqdn"] != wantSubdomain+".site.fde2e.com" {
		t.Errorf("tunnel fqdn = %v, want %s.site.fde2e.com", endpoint["fqdn"], wantSubdomain)
	}
	if endpoint["client"] != "frpc" || endpoint["protocol"] != "http" {
		t.Errorf("client/protocol = %v/%v, want frpc/http", endpoint["client"], endpoint["protocol"])
	}
	frpc := objectField(t, endpoint, "frpc")
	if frpc["subdomain"] != wantSubdomain || frpc["subdomainHost"] != "site.fde2e.com" ||
		frpc["proxyName"] != "tunnel-"+endpointID {
		t.Errorf("frpc = %v", frpc)
	}
	toml := stringField(t, body, "frpcToml")
	if !strings.Contains(toml, token) || !strings.Contains(toml, wantSubdomain) {
		t.Errorf("frpc toml missing token/subdomain:\n%s", toml)
	}
	if !strings.Contains(toml, "FRPC") {
		t.Errorf("frpc toml does not name the FRPC client:\n%s", toml)
	}

	// The auth path stores only the sha256 hash; the sealed copy is for the
	// controlled reveal (see resources_credentials_test.go).
	var storedHash string
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash FROM endpoints WHERE id = $1::uuid`, endpointID).Scan(&storedHash); err != nil {
		t.Fatalf("read token hash: %v", err)
	}
	sum := sha256HexOf(token)
	if storedHash != sum {
		t.Errorf("stored token_hash = %q, want sha256 %q", storedHash, sum)
	}
	if storedHash == token {
		t.Error("token stored in plaintext")
	}

	// Detail/list never replay the token or the frpc document.
	detail := env.do(t, http.MethodGet, "/api/endpoints/"+endpointID, "", nil)
	if detail.status != http.StatusOK || strings.Contains(string(detail.body), token) {
		t.Fatalf("detail leaked the token: %d %s", detail.status, detail.body)
	}
	list := env.do(t, http.MethodGet, "/api/endpoints?page=1&pageSize=20&mode=tunnel", "", nil)
	if list.status != http.StatusOK || strings.Contains(string(list.body), token) {
		t.Fatalf("list leaked the token: %d %s", list.status, list.body)
	}

	// Tunnel bandwidth changes need an frpc reconnect (frps builds the limiter
	// at NewProxy registration); the PATCH response says so explicitly.
	patched := env.do(t, http.MethodPatch, "/api/endpoints/"+endpointID, `{"bandwidthKbps":3000}`, nil)
	if patched.status != http.StatusOK {
		t.Fatalf("patch tunnel status = %d, body %s", patched.status, patched.body)
	}
	if required, _ := decode(t, patched.body)["clientRestartRequired"].(bool); !required {
		t.Errorf("patch tunnel response did not set clientRestartRequired: %s", patched.body)
	}

	// Rotation issues a new token, invalidates the old hash and returns no-store.
	rotate := env.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/rotate-token", "", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	if cache := rotate.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("rotate Cache-Control = %q, want no-store", cache)
	}
	rotated := decode(t, rotate.body)
	newToken := stringField(t, rotated, "token")
	if newToken == "" || newToken == token {
		t.Fatalf("rotated token = %q, want a fresh secret", newToken)
	}
	if !strings.Contains(string(rotate.body), "frpcToml") {
		t.Error("rotation did not return the frpc configuration")
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash FROM endpoints WHERE id = $1::uuid`, endpointID).Scan(&storedHash); err != nil {
		t.Fatalf("read rotated hash: %v", err)
	}
	if storedHash != sha256HexOf(newToken) || storedHash == sha256HexOf(token) {
		t.Errorf("rotated hash = %q, want the new token's sha256", storedHash)
	}

	// Rotation only exists for active tunnel endpoints.
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/rotate-token", "", nil); res.status != http.StatusOK {
		t.Errorf("second rotate status = %d, body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/revoke", "", nil); res.status != http.StatusOK {
		t.Fatalf("revoke status = %d", res.status)
	}
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+endpointID+"/rotate-token", "", nil); res.status != http.StatusConflict {
		t.Errorf("rotate after revoke status = %d, want 409 (body %s)", res.status, res.body)
	}

	// Proxy endpoints have no token to rotate.
	proxy := createProxyEndpoint(t, env, "proxy-"+suffix, "https://example.com")
	proxyID := stringField(t, proxy, "id")
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+proxyID+"/rotate-token", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("rotate on proxy status = %d, want 400 (body %s)", res.status, res.body)
	}

	// TCP tunnel: the server allocates the remote port; the client never picks it.
	tcpLabel := "tcp-" + suffix
	tcpCreated := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
		`{"mode":"tunnel","label":%q,"protocol":"tcp","targetHost":"127.0.0.1","targetPort":8788}`, tcpLabel), nil)
	if tcpCreated.status != http.StatusCreated {
		t.Fatalf("create tcp tunnel status = %d, body %s", tcpCreated.status, tcpCreated.body)
	}
	tcpBody := decode(t, tcpCreated.body)
	tcpEndpoint := objectField(t, tcpBody, "endpoint")
	tcpID := stringField(t, tcpEndpoint, "id")
	remotePort := int(numberField(t, tcpEndpoint, "remotePort"))
	if tcpEndpoint["protocol"] != "tcp" || remotePort < 20000 || remotePort > 20999 {
		t.Errorf("tcp endpoint = %v", tcpEndpoint)
	}
	wantTCPURL := fmt.Sprintf("tcp://tunnel.fde2e.com:%d", remotePort)
	if tcpEndpoint["publicUrl"] != wantTCPURL || tcpEndpoint["url"] != wantTCPURL {
		t.Errorf("tcp publicUrl/url = %v / %v, want %s", tcpEndpoint["publicUrl"], tcpEndpoint["url"], wantTCPURL)
	}
	tcpFrpc := objectField(t, tcpEndpoint, "frpc")
	if tcpFrpc["protocol"] != "tcp" || int(numberField(t, tcpFrpc, "remotePort")) != remotePort || tcpFrpc["subdomain"] != "" {
		t.Errorf("tcp frpc = %v", tcpFrpc)
	}
	tcpToml := stringField(t, tcpBody, "frpcToml")
	if !strings.Contains(tcpToml, `type = "tcp"`) || !strings.Contains(tcpToml, fmt.Sprintf("remotePort = %d", remotePort)) {
		t.Errorf("tcp frpc toml = %s", tcpToml)
	}
	if strings.Contains(tcpToml, "subdomain") {
		t.Errorf("tcp frpc toml contains a subdomain:\n%s", tcpToml)
	}

	// List rows use a separate mapping and must carry the same TCP fields.
	tcpList := env.do(t, http.MethodGet, "/api/endpoints?page=1&pageSize=20&mode=tunnel", "", nil)
	if tcpList.status != http.StatusOK {
		t.Fatalf("tcp list status = %d, body %s", tcpList.status, tcpList.body)
	}
	found := false
	for _, raw := range itemsField(t, tcpList.body) {
		item := raw.(map[string]any)
		if stringField(t, item, "id") != tcpID {
			continue
		}
		found = true
		if int(numberField(t, item, "remotePort")) != remotePort ||
			item["publicUrl"] != wantTCPURL || item["protocol"] != "tcp" {
			t.Errorf("tcp list item = %v", item)
		}
	}
	if !found {
		t.Fatal("tcp endpoint missing from the tunnel list")
	}

	// TCP does not traverse the site HTTP vhost: the resolver must return no
	// route even though the row is active.
	resolver := site.NewPgResolver(sqlcgen.New(pool), "http://127.0.0.1:18080", nil)
	if route, err := resolver.Resolve(context.Background(), stringField(t, tcpEndpoint, "fqdn")); err != nil || route != nil {
		t.Errorf("tcp endpoint resolved as a site route: %+v, err %v", route, err)
	}

	// Revoking frees the port; the next TCP endpoint reuses the lowest free one.
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+tcpID+"/revoke", "", nil); res.status != http.StatusOK {
		t.Fatalf("revoke tcp status = %d, body %s", res.status, res.body)
	}
	tcpReused := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
		`{"mode":"tunnel","label":%q,"protocol":"tcp","targetHost":"127.0.0.1","targetPort":8788}`, tcpLabel+"-2"), nil)
	if tcpReused.status != http.StatusCreated {
		t.Fatalf("recreate tcp status = %d, body %s", tcpReused.status, tcpReused.body)
	}
	reusedPort := int(numberField(t, objectField(t, decode(t, tcpReused.body), "endpoint"), "remotePort"))
	if reusedPort != remotePort {
		t.Errorf("reused tcp port = %d, want freed %d", reusedPort, remotePort)
	}

	// Tunnel validation: target must be sane.
	for _, body := range []string{
		fmt.Sprintf(`{"mode":"tunnel","label":"bad-%s","targetHost":"http://localhost","targetPort":8788}`, suffix),
		fmt.Sprintf(`{"mode":"tunnel","label":"bad2-%s","targetHost":"127.0.0.1","targetPort":70000}`, suffix),
		fmt.Sprintf(`{"mode":"tunnel","label":"bad3-%s","targetUrl":"https://example.com","targetHost":"127.0.0.1"}`, suffix),
	} {
		if res := env.do(t, http.MethodPost, "/api/endpoints", body, nil); res.status != http.StatusBadRequest {
			t.Errorf("invalid tunnel create %s status = %d, want 400 (body %s)", body, res.status, res.body)
		}
	}
	// Unknown protocols are rejected by the huma enum before the handler.
	udp := env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
		`{"mode":"tunnel","label":"bad4-%s","protocol":"udp","targetHost":"127.0.0.1","targetPort":8788}`, suffix), nil)
	if udp.status != http.StatusUnprocessableEntity {
		t.Errorf("udp tunnel status = %d, want 422 (body %s)", udp.status, udp.body)
	}
	if count := countRows(t, pool, `SELECT count(*) FROM endpoints WHERE account_id = $1::uuid AND label LIKE 'bad-%'`, accountID); count != 0 {
		t.Errorf("invalid tunnel rows were persisted: %d", count)
	}
}

// TestEndpointTCPPortExhaustion pins the allocator's range exhaustion and the
// active-set uniqueness contract.
func TestEndpointTCPPortExhaustion(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TUNNEL_TCP_ENABLED", "true")
	t.Setenv("TUNNEL_TCP_PORT_MIN", "21000")
	t.Setenv("TUNNEL_TCP_PORT_MAX", "21001")
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "p" + suffix
	password := "tcp port exhaustion password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	create := func(label string) httpResult {
		return env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
			`{"mode":"tunnel","label":%q,"protocol":"tcp","targetHost":"127.0.0.1","targetPort":8788,"bandwidthKbps":100}`, label), nil)
	}
	first := create("tcp-a-" + suffix)
	second := create("tcp-b-" + suffix)
	if first.status != http.StatusCreated || second.status != http.StatusCreated {
		t.Fatalf("first two tcp creates = %d/%d, bodies %s / %s", first.status, second.status, first.body, second.body)
	}
	third := create("tcp-c-" + suffix)
	if third.status != http.StatusConflict {
		t.Fatalf("third tcp create status = %d, want 409 (body %s)", third.status, third.body)
	}
	if code := decode(t, third.body)["code"]; code != "E_CONFLICT" {
		t.Errorf("third code = %v, want E_CONFLICT", code)
	}

	firstID := stringField(t, objectField(t, decode(t, first.body), "endpoint"), "id")
	if res := env.do(t, http.MethodPost, "/api/endpoints/"+firstID+"/revoke", "", nil); res.status != http.StatusOK {
		t.Fatalf("revoke first tcp status = %d", res.status)
	}
	retry := create("tcp-c-" + suffix)
	if retry.status != http.StatusCreated {
		t.Fatalf("create after revoke status = %d, body %s", retry.status, retry.body)
	}
	port := int(numberField(t, objectField(t, decode(t, retry.body), "endpoint"), "remotePort"))
	if port != 21000 {
		t.Errorf("reused port = %d, want 21000", port)
	}
}

// TestEndpointBandwidth covers the account pool: GET/PUT and the 409 code.
func TestEndpointBandwidth(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "b" + suffix
	password := "endpoint bandwidth password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// Shrink the pool and drop the TURN reservation for a deterministic check.
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET bandwidth_kbps = 10000, turn_bandwidth_kbps = 0 WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("shrink account bandwidth: %v", err)
	}

	create := func(label string, kbps int) httpResult {
		return env.do(t, http.MethodPost, "/api/endpoints", fmt.Sprintf(
			`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthKbps":%d}`, label, kbps), nil)
	}
	if res := create("first-"+suffix, 6000); res.status != http.StatusCreated {
		t.Fatalf("first create status = %d, body %s", res.status, res.body)
	}
	over := create("second-"+suffix, 6000)
	if over.status != http.StatusConflict {
		t.Fatalf("over-allocation status = %d, want 409 (body %s)", over.status, over.body)
	}
	overBody := decode(t, over.body)
	if overBody["code"] != "E_BANDWIDTH_EXHAUSTED" {
		t.Errorf("over-allocation code = %v, want E_BANDWIDTH_EXHAUSTED", overBody["code"])
	}

	bandwidth := env.do(t, http.MethodGet, "/api/endpoints/bandwidth", "", nil)
	if bandwidth.status != http.StatusOK {
		t.Fatalf("bandwidth status = %d, body %s", bandwidth.status, bandwidth.body)
	}
	bandwidthBody := decode(t, bandwidth.body)
	if bandwidthBody["limitKbps"] != float64(10000) || bandwidthBody["allocatedKbps"] != float64(6000) ||
		bandwidthBody["turnKbps"] != float64(0) || bandwidthBody["availableKbps"] != float64(4000) {
		t.Errorf("bandwidth = %v", bandwidthBody)
	}

	// Raising the TURN reservation beyond the remaining pool is a 409.
	reserveOver := env.do(t, http.MethodPut, "/api/endpoints/bandwidth", `{"turnBandwidthKbps":5000}`, nil)
	if reserveOver.status != http.StatusConflict {
		t.Fatalf("turn reservation over status = %d, want 409 (body %s)", reserveOver.status, reserveOver.body)
	}
	if code := decode(t, reserveOver.body)["code"]; code != "E_BANDWIDTH_EXHAUSTED" {
		t.Errorf("turn reservation code = %v", code)
	}
	reserve := env.do(t, http.MethodPut, "/api/endpoints/bandwidth", `{"turnBandwidthKbps":2000}`, nil)
	if reserve.status != http.StatusOK {
		t.Fatalf("turn reservation status = %d, body %s", reserve.status, reserve.body)
	}
	if body := decode(t, reserve.body); body["turnKbps"] != float64(2000) || body["availableKbps"] != float64(2000) {
		t.Errorf("bandwidth after reservation = %v", body)
	}
	if res := env.do(t, http.MethodPut, "/api/endpoints/bandwidth", `{"turnBandwidthKbps":-1}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("negative reservation status = %d, want 400 (body %s)", res.status, res.body)
	}
}

// TestEndpointTokenScopes proves the endpoints:* machine-credential gate.
func TestEndpointTokenScopes(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "s" + suffix
	password := "endpoint scope password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	readToken := env.do(t, http.MethodPost, "/api/tokens",
		`{"name":"read-only","scopes":["endpoints:read"]}`, nil)
	if readToken.status != http.StatusCreated {
		t.Fatalf("create read token status = %d, body %s", readToken.status, readToken.body)
	}
	readSecret := stringField(t, decode(t, readToken.body), "token")
	if res := env.doToken(t, http.MethodGet, "/api/endpoints", "", readSecret); res.status != http.StatusOK {
		t.Errorf("read token list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := env.doToken(t, http.MethodPost, "/api/endpoints",
		fmt.Sprintf(`{"mode":"proxy","label":"scope-%s","targetUrl":"https://example.com"}`, suffix), readSecret); res.status != http.StatusForbidden {
		t.Errorf("read token create status = %d, want 403 (body %s)", res.status, res.body)
	}

	writeToken := env.do(t, http.MethodPost, "/api/tokens",
		`{"name":"writer","scopes":["endpoints:write"]}`, nil)
	if writeToken.status != http.StatusCreated {
		t.Fatalf("create write token status = %d, body %s", writeToken.status, writeToken.body)
	}
	writeSecret := stringField(t, decode(t, writeToken.body), "token")
	if res := env.doToken(t, http.MethodPost, "/api/endpoints",
		fmt.Sprintf(`{"mode":"proxy","label":"scope-%s","targetUrl":"https://example.com"}`, suffix), writeSecret); res.status != http.StatusCreated {
		t.Errorf("write token create status = %d, want 201 (body %s)", res.status, res.body)
	}
}

// TestResourcesWebrtcIce covers the coturn REST credential, the quota leases,
// the audit fact and the cross-site guard.
func TestResourcesWebrtcIce(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "turn-secret-for-tests-0123456789")
	t.Setenv("TURN_HOST", "turn.test.fde2e.com")
	t.Setenv("TURN_PORT", "3479")
	t.Setenv("TURN_USER_QUOTA", "12")
	t.Setenv("TURN_DEFAULT_CONCURRENT_LIMIT", "12")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "w" + suffix
	password := "webrtc password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// Cross-site browser requests are refused before consuming quota.
	crossSite := env.do(t, http.MethodGet, "/api/webrtc/ice", "", map[string]string{"Sec-Fetch-Site": "cross-site"})
	if crossSite.status != http.StatusForbidden {
		t.Fatalf("cross-site ice status = %d, want 403 (body %s)", crossSite.status, crossSite.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM turn_leases WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("cross-site request consumed leases: %d", n)
	}

	ice := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if ice.status != http.StatusOK {
		t.Fatalf("ice status = %d, body %s", ice.status, ice.body)
	}
	if cache := ice.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("ice Cache-Control = %q, want no-store", cache)
	}
	iceBody := decode(t, ice.body)

	servers, ok := iceBody["iceServers"].([]any)
	if !ok || len(servers) != 2 {
		t.Fatalf("iceServers = %v", iceBody["iceServers"])
	}
	stunServer := servers[0].(map[string]any)
	stunURLs, ok := stunServer["urls"].([]any)
	if !ok || len(stunURLs) != 1 || stunURLs[0] != "stun:turn.test.fde2e.com:3479" {
		t.Fatalf("stun server = %v", stunServer)
	}
	server := servers[1].(map[string]any)
	urls, ok := server["urls"].([]any)
	if !ok || len(urls) != 2 {
		t.Fatalf("ice server urls = %v", server["urls"])
	}
	if urls[0] != "turn:turn.test.fde2e.com:3479?transport=udp" ||
		urls[1] != "turn:turn.test.fde2e.com:3479?transport=tcp" {
		t.Errorf("ice urls = %v", urls)
	}

	turnUsername := stringField(t, server, "username")
	parts := strings.Split(turnUsername, ":")
	if len(parts) != 3 || parts[1] != accountID || parts[2] == "" {
		t.Fatalf("turn username = %q, want <long-expiry>:%s:<nonce>", turnUsername, accountID)
	}
	if parts[0] != "4102444800" {
		t.Errorf("turn username expiry = %q, want 4102444800 (2100-01-01)", parts[0])
	}
	credential := stringField(t, server, "credential")
	mac := hmac.New(sha1.New, []byte("turn-secret-for-tests-0123456789"))
	mac.Write([]byte(turnUsername))
	wantCredential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if credential != wantCredential {
		t.Errorf("credential = %q, want %q", credential, wantCredential)
	}
	if iceBody["mode"] != "long" {
		t.Errorf("mode = %v, want long", iceBody["mode"])
	}

	expiresAt, err := time.Parse(time.RFC3339, stringField(t, iceBody, "expiresAt"))
	if err != nil {
		t.Fatalf("expiresAt = %v: %v", iceBody["expiresAt"], err)
	}
	if expiresAt.Unix() != 4102444800 {
		t.Errorf("expiresAt = %d, want 4102444800", expiresAt.Unix())
	}
	ttl, ok := iceBody["ttl"].(float64)
	if !ok || ttl < float64(expiresAt.Unix()-time.Now().Unix()-5) {
		t.Errorf("ttl = %v, want a long-lived value", iceBody["ttl"])
	}

	quota := objectField(t, iceBody, "quota")
	if quota["used"] != float64(1) || quota["limit"] != float64(12) ||
		quota["concurrentUsed"] != float64(1) || quota["concurrentLimit"] != float64(12) ||
		quota["bandwidthKbps"] != float64(2000) || quota["accountBandwidthKbps"] != float64(20000) ||
		quota["allocatedKbps"] != float64(0) || quota["availableKbps"] != float64(18000) ||
		quota["activeCredentials"] != float64(1) {
		t.Errorf("first quota = %v", quota)
	}

	second := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if second.status != http.StatusOK {
		t.Fatalf("second ice status = %d, body %s", second.status, second.body)
	}
	secondBody := decode(t, second.body)
	secondServer := secondBody["iceServers"].([]any)[1].(map[string]any)
	if stringField(t, secondServer, "username") != turnUsername {
		t.Errorf("second issuance minted a new username; long-lived credentials should be reused")
	}
	secondQuota := objectField(t, secondBody, "quota")
	if secondQuota["used"] != float64(2) || secondQuota["concurrentUsed"] != float64(1) ||
		secondQuota["activeCredentials"] != float64(1) {
		t.Errorf("second quota = %v", secondQuota)
	}

	usage := env.do(t, http.MethodGet, "/api/webrtc/usage", "", nil)
	if usage.status != http.StatusOK {
		t.Fatalf("usage status = %d, body %s", usage.status, usage.body)
	}
	usageBody := decode(t, usage.body)
	if usageBody["used"] != float64(2) || usageBody["limit"] != float64(12) ||
		usageBody["concurrentUsed"] != float64(1) || usageBody["concurrentLimit"] != float64(12) ||
		usageBody["bandwidthKbps"] != float64(2000) || usageBody["accountBandwidthKbps"] != float64(20000) ||
		usageBody["availableKbps"] != float64(18000) || usageBody["activeCredentials"] != float64(1) {
		t.Errorf("usage = %v", usageBody)
	}
	active := objectField(t, usageBody, "activeCredential")
	if active["username"] != turnUsername {
		t.Errorf("usage activeCredential = %v", active)
	}
	if _, leaked := active["credential"]; leaked {
		t.Error("usage activeCredential leaked the password")
	}

	var dailyUsed, concurrentLeases, auditCount, credentialRows int
	if err := pool.QueryRow(context.Background(), `
		SELECT COALESCE(sum(used), 0) FROM turn_leases
		WHERE account_id = $1::uuid AND kind = 'daily'`, accountID).Scan(&dailyUsed); err != nil {
		t.Fatalf("read daily lease: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM turn_leases
		WHERE account_id = $1::uuid AND kind = 'concurrent'`, accountID).Scan(&concurrentLeases); err != nil {
		t.Fatalf("read concurrent leases: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND event_type = 'webrtc.credential.issue'`, accountID).Scan(&auditCount); err != nil {
		t.Fatalf("count webrtc audits: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM turn_credentials
		WHERE account_id = $1::uuid AND revoked_at IS NULL AND password_hash IS NOT NULL`,
		accountID).Scan(&credentialRows); err != nil {
		t.Fatalf("count persisted turn credentials: %v", err)
	}
	if dailyUsed != 2 || concurrentLeases != 0 || auditCount != 2 || credentialRows != 1 {
		t.Errorf("leases daily=%d concurrent=%d audits=%d credentialRows=%d, want 2/0/2/1",
			dailyUsed, concurrentLeases, auditCount, credentialRows)
	}

	var leaked int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND meta::text ILIKE '%credential%'`, accountID).Scan(&leaked); err != nil {
		t.Fatalf("check audit meta: %v", err)
	}
	if leaked != 0 {
		t.Errorf("audit meta mentions credential in %d rows", leaked)
	}
}

// TestResourcesWebrtcRevoke pins the self-service revoke path: the active
// credential is revoked, usage immediately reflects it and the next claim
// mints a fresh username.
func TestResourcesWebrtcRevoke(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "turn-secret-for-tests-0123456789")
	t.Setenv("TURN_USER_QUOTA", "12")
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "v" + suffix
	password := "webrtc revoke password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	first := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if first.status != http.StatusOK {
		t.Fatalf("first ice status = %d, body %s", first.status, first.body)
	}
	firstServer := decode(t, first.body)["iceServers"].([]any)[1].(map[string]any)
	firstUsername := stringField(t, firstServer, "username")

	revoke := env.do(t, http.MethodPost, "/api/webrtc/credentials/revoke", "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoke.status, revoke.body)
	}
	if revoked := numberField(t, decode(t, revoke.body), "revoked"); revoked != 1 {
		t.Errorf("revoked = %v, want 1", revoked)
	}

	usage := env.do(t, http.MethodGet, "/api/webrtc/usage", "", nil)
	usageBody := decode(t, usage.body)
	if usage.status != http.StatusOK || usageBody["activeCredentials"] != float64(0) {
		t.Fatalf("usage after revoke = %d %s", usage.status, usage.body)
	}
	if _, present := usageBody["activeCredential"]; present {
		t.Error("usage after revoke still returns an activeCredential")
	}

	second := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if second.status != http.StatusOK {
		t.Fatalf("second ice status = %d, body %s", second.status, second.body)
	}
	secondServer := decode(t, second.body)["iceServers"].([]any)[1].(map[string]any)
	if stringField(t, secondServer, "username") == firstUsername {
		t.Error("reissue after revoke reused the revoked username")
	}

	var revokedRows, activeRows, revokeAudits int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM turn_credentials
		WHERE account_id = $1::uuid AND revoked_at IS NOT NULL`, accountID).Scan(&revokedRows); err != nil {
		t.Fatalf("count revoked credentials: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM turn_credentials
		WHERE account_id = $1::uuid AND revoked_at IS NULL`, accountID).Scan(&activeRows); err != nil {
		t.Fatalf("count active credentials: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND event_type = 'webrtc.credential.revoke'`, accountID).Scan(&revokeAudits); err != nil {
		t.Fatalf("count revoke audits: %v", err)
	}
	if revokedRows != 1 || activeRows != 1 || revokeAudits != 1 {
		t.Errorf("revoked=%d active=%d audits=%d, want 1/1/1", revokedRows, activeRows, revokeAudits)
	}
}

// TestResourcesWebrtcQuota pins the 429 path for the daily/concurrent cap.
func TestResourcesWebrtcQuota(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "turn-secret-for-tests-0123456789")
	t.Setenv("TURN_USER_QUOTA", "1")
	t.Setenv("TURN_DEFAULT_CONCURRENT_LIMIT", "1")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "z" + suffix
	password := "webrtc quota password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	if first := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil); first.status != http.StatusOK {
		t.Fatalf("first ice status = %d, body %s", first.status, first.body)
	}
	second := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if second.status != http.StatusTooManyRequests {
		t.Errorf("second ice status = %d, want 429 (body %s)", second.status, second.body)
	}
	if code := decode(t, second.body)["code"]; code != "E_RATE_LIMITED" {
		t.Errorf("second ice code = %v, want E_RATE_LIMITED", code)
	}
	if retryAfter := second.header.Get("Retry-After"); retryAfter == "" {
		t.Error("second ice response has no Retry-After header")
	}
}

// TestResourcesWebrtcUnconfigured: a missing TURN_SECRET is a 503, never an
// HMAC derived from an empty secret.
func TestResourcesWebrtcUnconfigured(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "u" + suffix
	password := "webrtc unconfigured password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	ice := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if ice.status != http.StatusServiceUnavailable {
		t.Errorf("ice without TURN_SECRET status = %d, want 503 (body %s)", ice.status, ice.body)
	}
	if code := decode(t, ice.body)["code"]; code != "E_UNAVAILABLE" {
		t.Errorf("ice code = %v, want E_UNAVAILABLE", code)
	}
}
