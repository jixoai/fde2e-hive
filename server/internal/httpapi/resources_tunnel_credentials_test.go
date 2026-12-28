package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// Credential reveal contract (2026-11-13 product decision): the tunnel token
// and the frpc document are sealed at rest and can be re-read at any time by
// the owner (or an admin) through GET /api/tunnels/{id}/credentials. Every
// successful reveal is audited; legacy rows without a sealed copy answer 409.

func createTunnelEndpoint(t *testing.T, env *testEnv, label string) (tunnelID, token, toml string) {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/tunnels", fmt.Sprintf(
		`{"mode":"tunnel","label":%q,"targetHost":"127.0.0.1","targetPort":8788}`, label), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create tunnel %q status = %d, body %s", label, res.status, res.body)
	}
	body := decode(t, res.body)
	endpoint := objectField(t, body, "tunnel")
	token = stringField(t, body, "token")
	if token == "" {
		t.Fatalf("create tunnel %q returned no token", label)
	}
	return stringField(t, endpoint, "id"), token, stringField(t, body, "frpcToml")
}

func revealCredentials(t *testing.T, env *testEnv, tunnelID string) httpResult {
	t.Helper()
	return env.do(t, http.MethodGet, "/api/tunnels/"+tunnelID+"/credentials", "", nil)
}

// TestEndpointCredentialsReveal covers the owner happy path: the plaintext is
// recoverable from the sealed column, the payload is no-store, the frpc
// document matches creation and rotation byte-for-byte, and the reveal is
// audited without any credential material.
func TestEndpointCredentialsReveal(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "cr" + suffix
	password := "credential reveal password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	label := "app-" + suffix
	tunnelID, token, createdToml := createTunnelEndpoint(t, env, label)
	wantSubdomain := label + "-" + username
	if !strings.Contains(createdToml, `subdomain = "`+wantSubdomain+`"`) {
		t.Fatalf("created frpc document subdomain mismatch:\n%s", createdToml)
	}

	// The DB must contain the hash (auth truth) plus a sealed copy, and the
	// plaintext must not appear anywhere in the row.
	var storedHash string
	var sealed []byte
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash, token_sealed FROM tunnel_endpoints WHERE id = $1::uuid`, tunnelID,
	).Scan(&storedHash, &sealed); err != nil {
		t.Fatalf("read sealed token: %v", err)
	}
	if storedHash != sha256HexOf(token) {
		t.Errorf("token_hash = %q, want sha256(token)", storedHash)
	}
	if len(sealed) < 28 {
		t.Fatalf("token_sealed length = %d, want a nonce||ciphertext||tag blob", len(sealed))
	}
	if strings.Contains(string(sealed), token) {
		t.Fatal("token_sealed contains the plaintext token")
	}
	var rowJSON string
	if err := pool.QueryRow(context.Background(),
		`SELECT row_to_json(t)::text FROM (SELECT * FROM tunnel_endpoints WHERE id = $1::uuid) t`, tunnelID,
	).Scan(&rowJSON); err != nil {
		t.Fatalf("dump endpoint row: %v", err)
	}
	if strings.Contains(rowJSON, token) {
		t.Fatalf("endpoint row contains the plaintext token: %s", rowJSON)
	}
	key, err := endpointcrypto.DeriveKey(testAuthSecret)
	if err != nil {
		t.Fatalf("derive test key: %v", err)
	}
	plaintext, err := endpointcrypto.Decrypt(key, sealed, endpointcrypto.TunnelTokenAAD(tunnelID))
	if err != nil || string(plaintext) != token {
		t.Fatalf("sealed token does not decrypt to the minted token: %q, %v", plaintext, err)
	}
	// A header AAD must never open the tunnel token (namespaces stay disjoint).
	if _, err := endpointcrypto.Decrypt(key, sealed, endpointcrypto.HeaderAAD(tunnelID, "tunnel-token")); err == nil {
		t.Fatal("tunnel token opened under the header AAD")
	}

	// Owner reveal: 200, no-store, identical token + frpc document, repeatable.
	for attempt := 0; attempt < 2; attempt++ {
		res := revealCredentials(t, env, tunnelID)
		if res.status != http.StatusOK {
			t.Fatalf("reveal attempt %d status = %d, body %s", attempt, res.status, res.body)
		}
		if cache := res.header.Get("Cache-Control"); cache != "no-store" {
			t.Errorf("reveal Cache-Control = %q, want no-store", cache)
		}
		body := decode(t, res.body)
		if stringField(t, body, "token") != token {
			t.Errorf("reveal attempt %d token mismatch", attempt)
		}
		if stringField(t, body, "frpcToml") != createdToml {
			t.Errorf("reveal attempt %d frpcToml differs from the creation response:\n--- reveal ---\n%s\n--- create ---\n%s",
				attempt, stringField(t, body, "frpcToml"), createdToml)
		}
	}

	// Rotation replaces hash + sealed copy; reveal then returns the new pair.
	rotate := env.do(t, http.MethodPost, "/api/tunnels/"+tunnelID+"/rotate-token", "", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	rotated := decode(t, rotate.body)
	newToken := stringField(t, rotated, "token")
	rotatedToml := stringField(t, rotated, "frpcToml")
	if newToken == token {
		t.Fatal("rotation returned the same token")
	}
	afterRotate := revealCredentials(t, env, tunnelID)
	if afterRotate.status != http.StatusOK {
		t.Fatalf("reveal after rotate status = %d, body %s", afterRotate.status, afterRotate.body)
	}
	afterBody := decode(t, afterRotate.body)
	if stringField(t, afterBody, "token") != newToken {
		t.Errorf("reveal after rotate returned a stale token")
	}
	if stringField(t, afterBody, "frpcToml") != rotatedToml {
		t.Errorf("reveal after rotate frpcToml differs from the rotation response")
	}
	if strings.Contains(string(afterRotate.body), token) {
		t.Error("reveal after rotate leaked the previous token")
	}

	// Audit: one event per successful reveal (3 above), identity metadata only.
	var auditCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'tunnel.credentials.reveal' AND target_id = $1`,
		tunnelID,
	).Scan(&auditCount); err != nil {
		t.Fatalf("count reveal audits: %v", err)
	}
	if auditCount != 3 {
		t.Errorf("reveal audit rows = %d, want 3", auditCount)
	}
	var metaText, actor string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text, actor_name FROM audit_events
		 WHERE event_type = 'tunnel.credentials.reveal' AND target_id = $1
		 ORDER BY id DESC LIMIT 1`, tunnelID,
	).Scan(&metaText, &actor); err != nil {
		t.Fatalf("read reveal audit: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaText), &meta); err != nil {
		t.Fatalf("decode reveal meta: %v", err)
	}
	for _, key := range []string{"tunnelId", "fqdn", "mode"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("reveal meta missing %q: %s", key, metaText)
		}
	}
	if len(meta) != 3 {
		t.Errorf("reveal meta carries extra keys: %s", metaText)
	}
	if meta["tunnelId"] != tunnelID || meta["mode"] != "tunnel" {
		t.Errorf("reveal meta = %v", meta)
	}
	if strings.Contains(metaText, token) || strings.Contains(metaText, newToken) {
		t.Errorf("reveal audit meta contains a token: %s", metaText)
	}
	if actor != username {
		t.Errorf("reveal audit actor = %q, want %q", actor, username)
	}
}

// TestEndpointCredentialsAuthorization pins owner-or-admin visibility, the
// uniform 404, and the proxy 400.
func TestEndpointCredentialsAuthorization(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "co" + suffix
	password := "credential owner password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	tunnelID, _, _ := createTunnelEndpoint(t, env, "own-"+suffix)

	// Unknown id (and a malformed one) are the same uniform 404.
	for _, id := range []string{"11111111-1111-4111-8111-111111111111", "not-a-uuid"} {
		res := revealCredentials(t, env, id)
		if res.status != http.StatusNotFound {
			t.Errorf("reveal %q status = %d, want 404 (body %s)", id, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_NOT_FOUND" {
			t.Errorf("reveal %q code = %v, want E_NOT_FOUND", id, code)
		}
	}

	// Another account sees a 404 (not 403: no existence disclosure).
	other := newTestEnv(t, pool, nil)
	otherName := "cx" + suffix
	otherPassword := "credential other password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherName, Password: otherPassword})
	loginOK(t, other, otherName, otherPassword)
	res := revealCredentials(t, other, tunnelID)
	if res.status != http.StatusNotFound {
		t.Fatalf("non-owner reveal status = %d, want 404 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_NOT_FOUND" {
		t.Errorf("non-owner reveal code = %v, want E_NOT_FOUND", code)
	}
	if strings.Contains(string(res.body), "token") {
		t.Errorf("non-owner 404 body leaks credential vocabulary: %s", res.body)
	}

	// An admin can reveal any account's tunnel credentials.
	admin := newTestEnv(t, pool, nil)
	adminName := "ca" + suffix
	adminPassword := "credential admin password 123"
	adminID := seedAccountWithDefaults(t, pool, accountSeed{Username: adminName, Password: adminPassword})
	promoteToAdmin(t, pool, adminID)
	loginOK(t, admin, adminName, adminPassword)
	adminRes := revealCredentials(t, admin, tunnelID)
	if adminRes.status != http.StatusOK {
		t.Fatalf("admin reveal status = %d, body %s", adminRes.status, adminRes.body)
	}
	if stringField(t, decode(t, adminRes.body), "token") == "" {
		t.Error("admin reveal returned no token")
	}
	var adminAudit int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'tunnel.credentials.reveal' AND target_id = $1 AND actor_name = $2`,
		tunnelID, adminName,
	).Scan(&adminAudit); err != nil {
		t.Fatalf("count admin reveal audit: %v", err)
	}
	if adminAudit != 1 {
		t.Errorf("admin reveal audit rows = %d, want 1 (attributed to the actor)", adminAudit)
	}

	// Proxy endpoints have no credentials to reveal: 400 for the owner.
	proxy := createProxyEndpoint(t, env, "prox-"+suffix, "https://example.com")
	proxyRes := revealCredentials(t, env, stringField(t, proxy, "id"))
	if proxyRes.status != http.StatusBadRequest {
		t.Fatalf("proxy reveal status = %d, want 400 (body %s)", proxyRes.status, proxyRes.body)
	}
	if code := decode(t, proxyRes.body)["code"]; code != "E_VALIDATION" {
		t.Errorf("proxy reveal code = %v, want E_VALIDATION", code)
	}
}

// TestEndpointCredentialsLegacyAndFailures covers the historical-row 409, the
// revoked/expired still-readable rule, and the fail-closed decrypt path.
func TestEndpointCredentialsLegacyAndFailures(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "cl" + suffix
	password := "credential legacy password 123"
	accountID := seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// Legacy row: a tunnel endpoint created before encrypted storage existed.
	legacyLabel := "legacy-" + suffix
	legacyToken := "legacy-plaintext-token-" + suffix
	var legacyID string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_host, target_port, token_hash)
		 VALUES ($1::uuid, $2, $3, 'tunnel', 'http', '127.0.0.1', 8788, $4)
		 RETURNING id::text`,
		accountID, legacyLabel, legacyLabel+".site.fde2e.com", sha256HexOf(legacyToken),
	).Scan(&legacyID); err != nil {
		t.Fatalf("insert legacy endpoint: %v", err)
	}
	legacy := revealCredentials(t, env, legacyID)
	if legacy.status != http.StatusConflict {
		t.Fatalf("legacy reveal status = %d, want 409 (body %s)", legacy.status, legacy.body)
	}
	legacyBody := decode(t, legacy.body)
	if code := legacyBody["code"]; code != "E_CREDENTIAL_NOT_REVEALABLE" {
		t.Errorf("legacy reveal code = %v, want E_CREDENTIAL_NOT_REVEALABLE", code)
	}
	hint, _ := legacyBody["hint"].(string)
	if !strings.Contains(hint, "轮换") {
		t.Errorf("legacy reveal hint = %q, want the rotation guidance", hint)
	}
	if strings.Contains(string(legacy.body), legacyToken) {
		t.Error("legacy 409 body leaked the stored hash secret")
	}
	// Rotating once makes the row revealable.
	rotate := env.do(t, http.MethodPost, "/api/tunnels/"+legacyID+"/rotate-token", "", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("legacy rotate status = %d, body %s", rotate.status, rotate.body)
	}
	rotatedToken := stringField(t, decode(t, rotate.body), "token")
	revealed := revealCredentials(t, env, legacyID)
	if revealed.status != http.StatusOK {
		t.Fatalf("legacy reveal after rotate status = %d, body %s", revealed.status, revealed.body)
	}
	if stringField(t, decode(t, revealed.body), "token") != rotatedToken {
		t.Error("legacy reveal after rotate returned the wrong token")
	}

	// Revoked endpoints keep their configuration readable.
	revokedID, revokedToken, _ := createTunnelEndpoint(t, env, "rev-"+suffix)
	if res := env.do(t, http.MethodPost, "/api/tunnels/"+revokedID+"/revoke", "", nil); res.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", res.status, res.body)
	}
	revokedReveal := revealCredentials(t, env, revokedID)
	if revokedReveal.status != http.StatusOK {
		t.Fatalf("revoked reveal status = %d, want 200 (body %s)", revokedReveal.status, revokedReveal.body)
	}
	if stringField(t, decode(t, revokedReveal.body), "token") != revokedToken {
		t.Error("revoked reveal returned a different token")
	}

	// Expired-but-active rows are readable too; the DTO carries the status.
	expiredID, expiredToken, _ := createTunnelEndpoint(t, env, "exp-"+suffix)
	if _, err := pool.Exec(context.Background(),
		`UPDATE tunnel_endpoints SET expires_at = now() - interval '1 hour' WHERE id = $1::uuid`, expiredID); err != nil {
		t.Fatalf("expire endpoint: %v", err)
	}
	detail := env.do(t, http.MethodGet, "/api/tunnels/"+expiredID, "", nil)
	if detail.status != http.StatusOK {
		t.Fatalf("expired detail status = %d, body %s", detail.status, detail.body)
	}
	if status := stringField(t, objectField(t, decode(t, detail.body), "tunnel"), "status"); status != "expired" {
		t.Errorf("expired endpoint status = %q, want expired", status)
	}
	expiredReveal := revealCredentials(t, env, expiredID)
	if expiredReveal.status != http.StatusOK {
		t.Fatalf("expired reveal status = %d, want 200 (body %s)", expiredReveal.status, expiredReveal.body)
	}
	if stringField(t, decode(t, expiredReveal.body), "token") != expiredToken {
		t.Error("expired reveal returned a different token")
	}

	// Tampered ciphertext fails closed: 500 E_INTERNAL, no detail, no audit.
	tamperedID, tamperedToken, _ := createTunnelEndpoint(t, env, "tam-"+suffix)
	if _, err := pool.Exec(context.Background(),
		`UPDATE tunnel_endpoints SET token_sealed = set_byte(token_sealed, 0, (get_byte(token_sealed, 0) + 1) % 256)
		 WHERE id = $1::uuid`, tamperedID); err != nil {
		t.Fatalf("tamper sealed token: %v", err)
	}
	tampered := revealCredentials(t, env, tamperedID)
	if tampered.status != http.StatusInternalServerError {
		t.Fatalf("tampered reveal status = %d, want 500 (body %s)", tampered.status, tampered.body)
	}
	if code := decode(t, tampered.body)["code"]; code != "E_INTERNAL" {
		t.Errorf("tampered reveal code = %v, want E_INTERNAL", code)
	}
	for _, secret := range []string{tamperedToken, "cipher", "GCM", "decrypt"} {
		if strings.Contains(strings.ToLower(string(tampered.body)), strings.ToLower(secret)) {
			t.Errorf("tampered 500 body leaks %q: %s", secret, tampered.body)
		}
	}
	var tamperedAudits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'tunnel.credentials.reveal' AND target_id = $1`,
		tamperedID,
	).Scan(&tamperedAudits); err != nil {
		t.Fatalf("count tampered audits: %v", err)
	}
	if tamperedAudits != 0 {
		t.Errorf("failed reveal wrote %d audit rows, want 0 (fail closed)", tamperedAudits)
	}
}

// TestEndpointFqdnCarriesUsername pins the address convention on every surface:
// create/detail/list/options plus the frpc subdomain.
func TestEndpointFqdnCarriesUsername(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "fn" + suffix
	password := "fqdn suffix password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	options := env.do(t, http.MethodGet, "/api/tunnels/options", "", nil)
	if options.status != http.StatusOK {
		t.Fatalf("options status = %d, body %s", options.status, options.body)
	}
	optionsBody := decode(t, options.body)
	if optionsBody["labelSuffix"] != "-"+username {
		t.Errorf("options labelSuffix = %v, want -%s", optionsBody["labelSuffix"], username)
	}
	if optionsBody["example"] != "my-app-"+username+".site.fde2e.com" {
		t.Errorf("options example = %v", optionsBody["example"])
	}

	label := "site-" + suffix
	tunnelID, _, _ := createTunnelEndpoint(t, env, label)
	wantFqdn := label + "-" + username + ".site.fde2e.com"

	detail := env.do(t, http.MethodGet, "/api/tunnels/"+tunnelID, "", nil)
	if detail.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.status, detail.body)
	}
	endpoint := objectField(t, decode(t, detail.body), "tunnel")
	if endpoint["fqdn"] != wantFqdn || endpoint["url"] != "https://"+wantFqdn {
		t.Errorf("detail fqdn/url = %v/%v, want %s", endpoint["fqdn"], endpoint["url"], wantFqdn)
	}
	if endpoint["label"] != label {
		t.Errorf("detail label = %v, want the bare segment %q", endpoint["label"], label)
	}

	list := env.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=20", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list status = %d, body %s", list.status, list.body)
	}
	found := false
	for _, raw := range itemsField(t, list.body) {
		item := raw.(map[string]any)
		if stringField(t, item, "id") != tunnelID {
			continue
		}
		found = true
		if item["fqdn"] != wantFqdn || item["label"] != label || item["client"] != "frpc" {
			t.Errorf("list item = %v", item)
		}
	}
	if !found {
		t.Fatal("endpoint missing from the list")
	}

	// A second endpoint with the same label is still a per-account conflict and
	// a different account may reuse the same label (username keeps hosts apart).
	if res := env.do(t, http.MethodPost, "/api/tunnels", fmt.Sprintf(
		`{"mode":"tunnel","label":%q,"targetHost":"127.0.0.1","targetPort":8788}`, label), nil); res.status != http.StatusConflict {
		t.Errorf("duplicate label status = %d, want 409 (body %s)", res.status, res.body)
	}
	other := newTestEnv(t, pool, nil)
	otherName := "fo" + suffix
	otherPassword := "fqdn other password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherName, Password: otherPassword})
	loginOK(t, other, otherName, otherPassword)
	if res := other.do(t, http.MethodPost, "/api/tunnels", fmt.Sprintf(
		`{"mode":"tunnel","label":%q,"targetHost":"127.0.0.1","targetPort":8788}`, label), nil); res.status != http.StatusCreated {
		t.Errorf("cross-account same label status = %d, want 201 (body %s)", res.status, res.body)
	}
}

// TestEndpointFqdnLengthBoundary pins the combined-label bound: the longest
// product label (31) plus the longest product username (30) still fits the DNS
// single-label limit (62 <= 63).
func TestEndpointFqdnLengthBoundary(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	// 30-character username (the product maximum: ^[a-z0-9]{3,30}$).
	username := "z" + strings.Repeat("q", 29-len(suffix)) + suffix
	if len(username) != 30 {
		t.Fatalf("username length = %d, want 30", len(username))
	}
	password := "fqdn length password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	label := "a" + strings.Repeat("b", 30) // 31 chars, the product maximum
	tunnelID, _, toml := createTunnelEndpoint(t, env, label)
	fqdn := label + "-" + username + ".site.fde2e.com"
	if combined := label + "-" + username; len(combined) != 62 {
		t.Fatalf("combined label length = %d, want 62", len(combined))
	}
	detail := env.do(t, http.MethodGet, "/api/tunnels/"+tunnelID, "", nil)
	if detail.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.status, detail.body)
	}
	if got := stringField(t, objectField(t, decode(t, detail.body), "tunnel"), "fqdn"); got != fqdn {
		t.Errorf("fqdn = %q, want %q", got, fqdn)
	}
	if !strings.Contains(toml, `subdomain = "`+label+"-"+username+`"`) {
		t.Errorf("frpc document subdomain mismatch:\n%s", toml)
	}
}
