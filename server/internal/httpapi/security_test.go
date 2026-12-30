package httpapi_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

// ---------------------------------------------------------------------------
// helpers local to the security slice
// ---------------------------------------------------------------------------

// securityTestSchema keeps this slice's invite/token/audit rows out of the
// shared public schema: `internal/db` asserts global invite count deltas, and
// parallel `go test ./...` would otherwise see our short-lived rows and flake.
// The schema is recreated once per test process and migrated in place.
const securityTestSchema = "hive_security_test"

var (
	securityDBOnce sync.Once
	securityDBPool *pgxpool.Pool
)

// requireSecurityDatabase prefers an isolated schema on the configured test
// database and falls back to the shared database when the role cannot create
// schemas (the slice gate only runs this package, so the fallback is still
// correct; only cross-package parallelism may then race on global counters).
func requireSecurityDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	securityDBOnce.Do(func() {
		pool, err := openSecuritySchemaPool(context.Background())
		if err != nil {
			t.Logf("isolated security schema unavailable (%v); using the shared test database", err)
			return
		}
		securityDBPool = pool
	})
	if securityDBPool != nil {
		return securityDBPool
	}
	return requireDatabase(t)
}

func openSecuritySchemaPool(ctx context.Context) (*pgxpool.Pool, error) {
	base := testDatabaseURL()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return nil, err
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, `DROP SCHEMA IF EXISTS `+securityTestSchema+` CASCADE`); err != nil {
		return nil, err
	}
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+securityTestSchema); err != nil {
		return nil, err
	}

	parsed, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	query := parsed.Query()
	query.Set("search_path", securityTestSchema)
	parsed.RawQuery = query.Encode()
	schemaURL := parsed.String()

	if _, err := db.Migrate(ctx, schemaURL); err != nil {
		return nil, err
	}
	return db.Open(ctx, db.Options{URL: schemaURL, MaxConns: 6, ApplicationName: "hive-security-test"})
}

// doAnon performs a request with a cookie-less client (the exchange leg and
// Bearer-token checks must not inherit the browser session).
func (e *testEnv) doAnon(t *testing.T, method, path, body string, headers map[string]string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build anonymous request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create empty cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s (anon): %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read anonymous response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func sha256HexOf(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func findItems(t *testing.T, body []byte, key string) []map[string]any {
	t.Helper()
	raw, ok := decode(t, body)[key].([]any)
	if !ok {
		t.Fatalf("%s is not an array: %s", key, body)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.(map[string]any))
	}
	return out
}

func findInviteByID(items []map[string]any, id string) map[string]any {
	for _, item := range items {
		if item["id"] == id {
			return item
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// tokens
// ---------------------------------------------------------------------------

func TestSecurityTokensLifecycle(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security token password 123"
	username := "tok" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	otherID := seedAccount(t, pool, accountSeed{Username: "tokother" + suffix, Password: password})

	loginOK(t, env, username, password)

	empty := env.do(t, http.MethodGet, "/api/tokens", "", nil)
	if empty.status != http.StatusOK {
		t.Fatalf("empty list status = %d, body %s", empty.status, empty.body)
	}
	emptyBody := decode(t, empty.body)
	if emptyBody["total"].(float64) != 0 {
		t.Errorf("empty total = %v, want 0", emptyBody["total"])
	}
	if _, ok := emptyBody["items"].([]any); !ok {
		t.Errorf("empty items is not an array: %s", empty.body)
	}

	// Invalid scope -> 400 E_VALIDATION (never silently dropped).
	badScope := env.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "bad", "scopes": []string{"tunnels:read", "admin:everything"}}), nil)
	if badScope.status != http.StatusBadRequest {
		t.Fatalf("invalid scope status = %d, want 400 (body %s)", badScope.status, badScope.body)
	}
	if code := decode(t, badScope.body)["code"]; code != "E_VALIDATION" {
		t.Errorf("invalid scope code = %v, want E_VALIDATION", code)
	}
	if !strings.Contains(string(badScope.body), "admin:everything") {
		t.Errorf("invalid scope error should name the offending scope: %s", badScope.body)
	}

	// Name/expiry validation.
	if res := env.do(t, http.MethodPost, "/api/tokens", `{"name":"   "}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("blank name status = %d, want 400", res.status)
	}
	if res := env.do(t, http.MethodPost, "/api/tokens", `{"name":"too-long","expiresInDays":91}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("expiresInDays=91 status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/tokens", `{"name":"zero","expiresInDays":0}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("expiresInDays=0 status = %d, want 400", res.status)
	}

	created := env.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{
			"name":          "  ci token  ",
			"scopes":        []string{"tokens:read", "tunnels:read"},
			"expiresInDays": 7,
		}), nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body %s)", created.status, created.body)
	}
	if cc := created.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("create Cache-Control = %q, want no-store", cc)
	}
	createdBody := decode(t, created.body)
	plaintext, _ := createdBody["token"].(string)
	if !strings.HasPrefix(plaintext, "hive_") || len(plaintext) < len("hive_")+32 {
		t.Fatalf("token = %q, want hive_ + 32+ random chars", plaintext)
	}
	apiKey := createdBody["apiKey"].(map[string]any)
	tokenID := apiKey["id"].(string)
	if apiKey["name"] != "ci token" {
		t.Errorf("apiKey.name = %v, want trimmed name", apiKey["name"])
	}
	if apiKey["start"] != plaintext[:12] {
		t.Errorf("apiKey.start = %v, want first 12 chars of the token", apiKey["start"])
	}
	wantScopes := []any{"tunnels:read", "tokens:read"}
	gotScopes := apiKey["scopes"].([]any)
	if len(gotScopes) != len(wantScopes) || gotScopes[0] != wantScopes[0] || gotScopes[1] != wantScopes[1] {
		t.Errorf("scopes = %v, want whitelist order %v", gotScopes, wantScopes)
	}
	expiresAt, ok := apiKey["expiresAt"].(string)
	if !ok {
		t.Fatalf("expiresAt missing: %v", apiKey)
	}
	expiry, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil {
		t.Fatalf("parse expiresAt %q: %v", expiresAt, err)
	}
	if delta := time.Until(expiry); delta < 6*24*time.Hour || delta > 8*24*time.Hour {
		t.Errorf("expiresAt delta = %v, want ~7 days", delta)
	}

	// Storage: only the sha256 hash plus the non-secret prefix.
	var storedHash, storedPrefix, storedName string
	var storedScopes []string
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash, prefix, name, scopes FROM api_tokens WHERE id = $1::text::uuid`, tokenID,
	).Scan(&storedHash, &storedPrefix, &storedName, &storedScopes); err != nil {
		t.Fatalf("load stored token: %v", err)
	}
	if storedHash != sha256HexOf(plaintext) || len(storedHash) != 64 || strings.Contains(storedHash, plaintext) {
		t.Errorf("stored hash does not match sha256(plaintext)")
	}
	if storedPrefix != plaintext[:12] || storedName != "ci token" {
		t.Errorf("stored prefix/name = %q/%q", storedPrefix, storedName)
	}
	if len(storedScopes) != 2 || storedScopes[0] != "tunnels:read" || storedScopes[1] != "tokens:read" {
		t.Errorf("stored scopes = %v", storedScopes)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE token_hash = $1`, plaintext); n != 0 {
		t.Errorf("plaintext token found in token_hash column (%d rows)", n)
	}

	// List: metadata only, never plaintext or hash.
	listed := env.do(t, http.MethodGet, "/api/tokens", "", nil)
	if listed.status != http.StatusOK {
		t.Fatalf("list status = %d, body %s", listed.status, listed.body)
	}
	if strings.Contains(string(listed.body), plaintext) || strings.Contains(string(listed.body), storedHash) {
		t.Error("token list leaks the plaintext or hash")
	}
	listedBody := decode(t, listed.body)
	if listedBody["total"].(float64) != 1 {
		t.Errorf("list total = %v, want 1", listedBody["total"])
	}
	item := findItems(t, listed.body, "items")[0]
	if item["id"] != tokenID || item["start"] != plaintext[:12] {
		t.Errorf("list item = %v", item)
	}
	if _, hasHash := item["tokenHash"]; hasHash {
		t.Error("list item exposes tokenHash")
	}

	// token.create audit exists without credential material.
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'token.create'`, accountID,
	).Scan(&auditMeta); err != nil {
		t.Fatalf("load token.create audit: %v", err)
	}
	if strings.Contains(auditMeta, "hive_") || strings.Contains(auditMeta, storedHash) {
		t.Errorf("token.create audit leaks credential material: %s", auditMeta)
	}
	if !strings.Contains(auditMeta, tokenID) {
		t.Errorf("token.create audit missing tokenId: %s", auditMeta)
	}

	// Scope gate: the new token can read tokens (tokens:read)...
	asToken := env.doAnon(t, http.MethodGet, "/api/tokens", "", map[string]string{"Authorization": "Bearer " + plaintext})
	if asToken.status != http.StatusOK {
		t.Fatalf("token list with scoped token status = %d, body %s", asToken.status, asToken.body)
	}
	// ...but a narrower token is refused by the scope gate.
	narrow := env.do(t, http.MethodPost, "/api/tokens", `{"name":"narrow","scopes":["tunnels:read"]}`, nil)
	if narrow.status != http.StatusCreated {
		t.Fatalf("create narrow status = %d, body %s", narrow.status, narrow.body)
	}
	narrowToken := decode(t, narrow.body)["token"].(string)
	narrowList := env.doAnon(t, http.MethodGet, "/api/tokens", "", map[string]string{"Authorization": "Bearer " + narrowToken})
	if narrowList.status != http.StatusForbidden {
		t.Fatalf("narrow token list status = %d, want 403 (body %s)", narrowList.status, narrowList.body)
	}
	if code := decode(t, narrowList.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("narrow token code = %v, want E_FORBIDDEN", code)
	}

	// Another account's token: existence must not leak (404).
	var otherTokenID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::text::uuid, 'other', 'hive_other', $2, '{tokens:read}')
		RETURNING id::text`, otherID, sha256HexOf("other-token-"+suffix)).Scan(&otherTokenID); err != nil {
		t.Fatalf("insert other account token: %v", err)
	}
	if res := env.do(t, http.MethodDelete, "/api/tokens/"+otherTokenID, "", nil); res.status != http.StatusNotFound {
		t.Errorf("foreign token revoke status = %d, want 404 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NULL`, otherTokenID); n != 1 {
		t.Error("foreign token was revoked")
	}
	if res := env.do(t, http.MethodDelete, "/api/tokens/not-a-uuid", "", nil); res.status != http.StatusNotFound {
		t.Errorf("malformed token id status = %d, want 404", res.status)
	}

	// Revoke own token: idempotent, audited.
	revoked := env.do(t, http.MethodDelete, "/api/tokens/"+tokenID, "", nil)
	if revoked.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoked.status, revoked.body)
	}
	revokedBody := decode(t, revoked.body)
	if revokedBody["ok"] != true || revokedBody["revoked"] != true {
		t.Errorf("revoke body = %v, want ok/revoked true", revokedBody)
	}
	if apiKey := revokedBody["apiKey"].(map[string]any); apiKey["id"] != tokenID {
		t.Errorf("revoke apiKey = %v", apiKey)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NOT NULL`, tokenID); n != 1 {
		t.Error("token is not marked revoked")
	}
	again := env.do(t, http.MethodDelete, "/api/tokens/"+tokenID, "", nil)
	if again.status != http.StatusOK {
		t.Fatalf("second revoke status = %d, want 200", again.status)
	}
	againBody := decode(t, again.body)
	if againBody["revoked"] != false || againBody["apiKey"] != nil {
		t.Errorf("second revoke body = %v, want revoked=false apiKey=null", againBody)
	}

	// Revoked token no longer authenticates.
	afterRevoke := env.doAnon(t, http.MethodGet, "/api/tokens", "", map[string]string{"Authorization": "Bearer " + plaintext})
	if afterRevoke.status != http.StatusUnauthorized {
		t.Errorf("revoked token status = %d, want 401", afterRevoke.status)
	}

	// The list no longer shows the revoked token.
	finalList := decode(t, env.do(t, http.MethodGet, "/api/tokens", "", nil).body)
	if finalList["total"].(float64) != 1 {
		t.Errorf("list after revoke total = %v, want 1 (the narrow token)", finalList["total"])
	}

	var revokeAudits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'token.revoke'`, accountID,
	).Scan(&revokeAudits); err != nil {
		t.Fatalf("count token.revoke audits: %v", err)
	}
	if revokeAudits != 2 {
		t.Errorf("token.revoke audits = %d, want 2 (revoked + idempotent retry)", revokeAudits)
	}
}

// ---------------------------------------------------------------------------
// invite registrations
// ---------------------------------------------------------------------------

func TestSecurityInvites(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security invite password 123"
	adminName := "adm" + suffix
	userName := "usr" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password, Kind: "personal"})
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	// Promote the admin through SQL: seedAccount creates role 'user'.
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE username = $1`, adminName); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	slugA := "test.a" + suffix
	slugB := "test.b" + suffix
	seedCapabilityDefinition(t, pool, slugA, "能力 A", "test")
	seedCapabilityDefinition(t, pool, slugB, "能力 B", "test")

	loginOK(t, env, userName, password)
	if res := env.do(t, http.MethodGet, "/api/admin/invite-registrations", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations", `{}`, nil); res.status != http.StatusForbidden {
		t.Errorf("non-admin create status = %d, want 403", res.status)
	}

	loginOK(t, env, adminName, password)

	future := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	created := env.do(t, http.MethodPost, "/api/admin/invite-registrations", mustJSON(t, map[string]any{
		"note":      "  hello invite  ",
		"maxUses":   2,
		"expiresAt": future,
		"grants":    []string{slugA, slugB},
	}), nil)
	if created.status != http.StatusOK {
		t.Fatalf("create invite status = %d, body %s", created.status, created.body)
	}
	createdBody := decode(t, created.body)
	invite := createdBody["inviteRegistration"].(map[string]any)
	inviteID := invite["id"].(string)
	plainCode := invite["code"].(string)
	// Creation is the one place the redeemable plaintext appears: canonical
	// `XXXX-XXXX-XXXX-XXXX` Crockford base32 (19 chars, 3 hyphens).
	if len(plainCode) != 19 || strings.Count(plainCode, "-") != 3 || strings.ToUpper(plainCode) != plainCode {
		t.Errorf("invite.code = %q, want the canonical one-time plaintext code", plainCode)
	}
	if invite["note"] != "hello invite" || invite["maxUses"].(float64) != 2 || invite["usedCount"].(float64) != 0 {
		t.Errorf("invite fields = %v", invite)
	}
	if invite["status"] != "active" {
		t.Errorf("invite.status = %v, want active", invite["status"])
	}
	if grants := invite["grants"].([]any); len(grants) != 2 || grants[0] != slugA || grants[1] != slugB {
		t.Errorf("invite.grants = %v", grants)
	}
	if invite["revokedAt"] != nil {
		t.Errorf("invite.revokedAt = %v, want null", invite["revokedAt"])
	}

	var storedHash, storedHint, storedNote string
	var storedGrants []string
	if err := pool.QueryRow(context.Background(),
		`SELECT code_hash, code_hint, COALESCE(note, ''), grant_slugs FROM invite_registrations WHERE id = $1::text::uuid`, inviteID,
	).Scan(&storedHash, &storedHint, &storedNote, &storedGrants); err != nil {
		t.Fatalf("load stored invite: %v", err)
	}
	// The stored hash must be sha256 of the normalized plaintext — exactly what
	// slice A computes when redeeming.
	if storedHash != sha256HexOf(plainCode) {
		t.Errorf("stored code_hash = %q, want sha256(plaintext)", storedHash)
	}
	rawCode := strings.ReplaceAll(plainCode, "-", "")
	wantHint := "****" + strings.ToLower(rawCode[len(rawCode)-4:])
	if storedHint != wantHint || storedHint == plainCode {
		t.Errorf("stored code_hint = %q, want %q (never the plaintext)", storedHint, wantHint)
	}
	if storedNote != "hello invite" {
		t.Errorf("stored note = %q, want hello invite", storedNote)
	}
	if len(storedGrants) != 2 || storedGrants[0] != slugA {
		t.Errorf("stored grants = %v", storedGrants)
	}

	// Invalid inputs.
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations",
		mustJSON(t, map[string]any{"grants": []string{"not.in.catalog." + suffix}}), nil); res.status != http.StatusBadRequest {
		t.Errorf("unknown grant status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations", `{"maxUses":101}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("maxUses=101 status = %d, want 400", res.status)
	}
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations",
		mustJSON(t, map[string]any{"expiresAt": past}), nil); res.status != http.StatusBadRequest {
		t.Errorf("past expiresAt status = %d, want 400", res.status)
	}

	// List: our row is present with its display hint, the page is newest-first,
	// and the plaintext never appears. The invite_registrations table is shared with other
	// packages' tests in the same database, so assertions anchor on our id
	// instead of a global count (which concurrent suites may change).
	listed := env.do(t, http.MethodGet, "/api/admin/invite-registrations?page=1&pageSize=100", "", nil)
	if listed.status != http.StatusOK {
		t.Fatalf("list invite registrations status = %d, body %s", listed.status, listed.body)
	}
	listedBody := decode(t, listed.body)
	if listedBody["total"].(float64) < 1 {
		t.Errorf("invite total = %v, want at least our row", listedBody["total"])
	}
	listedItems := findItems(t, listed.body, "items")
	found := findInviteByID(listedItems, inviteID)
	if found == nil || found["status"] != "active" || found["code"] != storedHint {
		t.Errorf("listed invite = %v, want active with display hint %q", found, storedHint)
	}
	var previous time.Time
	for _, item := range listedItems {
		created, err := time.Parse(time.RFC3339Nano, item["createdAt"].(string))
		if err != nil {
			t.Fatalf("parse listed createdAt: %v", err)
		}
		if !previous.IsZero() && created.After(previous) {
			t.Errorf("invite list is not newest-first: %v after %v", created, previous)
			break
		}
		previous = created
	}
	if strings.Contains(string(listed.body), plainCode) {
		t.Error("invite list leaks the redeemable plaintext code")
	}
	paged := env.do(t, http.MethodGet, "/api/admin/invite-registrations?page=1&pageSize=1", "", nil)
	pagedBody := decode(t, paged.body)
	if len(findItems(t, paged.body, "items")) != 1 || pagedBody["pageSize"].(float64) != 1 || pagedBody["page"].(float64) != 1 {
		t.Errorf("page=1&pageSize=1 envelope = %v", pagedBody)
	}

	// Derived status: exhausted, then expired (simulated redemption effects).
	if _, err := pool.Exec(context.Background(),
		`UPDATE invite_registrations SET used_count = max_uses WHERE id = $1::text::uuid`, inviteID); err != nil {
		t.Fatalf("exhaust invite: %v", err)
	}
	exhaustedRes := env.do(t, http.MethodGet, "/api/admin/invite-registrations?page=1&pageSize=100", "", nil)
	exhaustedBody := decode(t, exhaustedRes.body)
	if got := findInviteByID(findItems(t, exhaustedRes.body, "items"), inviteID); got == nil || got["status"] != "exhausted" {
		t.Errorf("exhausted invite status = %v (total %v)", got, exhaustedBody["total"])
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE invite_registrations SET expires_at = now() - interval '1 minute' WHERE id = $1::text::uuid`, inviteID); err != nil {
		t.Fatalf("expire invite: %v", err)
	}
	expiredRes := env.do(t, http.MethodGet, "/api/admin/invite-registrations?page=1&pageSize=100", "", nil)
	expiredBody := decode(t, expiredRes.body)
	if got := findInviteByID(findItems(t, expiredRes.body, "items"), inviteID); got == nil || got["status"] != "expired" {
		t.Errorf("expired invite status = %v (total %v)", got, expiredBody["total"])
	}

	// Revoke: 200 with status revoked, then 409 on retry.
	revoked := env.do(t, http.MethodPost, "/api/admin/invite-registrations/"+inviteID+"/revoke", "", nil)
	if revoked.status != http.StatusOK {
		t.Fatalf("revoke invite status = %d, body %s", revoked.status, revoked.body)
	}
	revokedBody := decode(t, revoked.body)
	revokedInvite := revokedBody["inviteRegistration"].(map[string]any)
	if revokedBody["ok"] != true || revokedInvite["status"] != "revoked" || revokedInvite["revokedAt"] == nil {
		t.Errorf("revoke response = %v", revokedBody)
	}
	if revokedInvite["code"] != storedHint {
		t.Errorf("revoke code = %v, want the display hint %q", revokedInvite["code"], storedHint)
	}
	if strings.Contains(string(revoked.body), plainCode) {
		t.Error("revoke response leaks the redeemable plaintext code")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM invite_registrations WHERE id = $1::text::uuid AND status = 'revoked'`, inviteID); n != 1 {
		t.Error("invite is not stored as revoked")
	}
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations/"+inviteID+"/revoke", "", nil); res.status != http.StatusConflict {
		t.Errorf("second revoke status = %d, want 409 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations/00000000-0000-0000-0000-000000000000/revoke", "", nil); res.status != http.StatusNotFound {
		t.Errorf("missing invite revoke status = %d, want 404", res.status)
	}
	if res := env.do(t, http.MethodPost, "/api/admin/invite-registrations/not-a-uuid/revoke", "", nil); res.status != http.StatusNotFound {
		t.Errorf("malformed invite id status = %d, want 404", res.status)
	}

	var createAudits, revokeAudits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'invite.create' AND meta->>'inviteId' = $1`, inviteID,
	).Scan(&createAudits); err != nil {
		t.Fatalf("count invite.create audits: %v", err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'invite.revoke' AND meta->>'inviteId' = $1`, inviteID,
	).Scan(&revokeAudits); err != nil {
		t.Fatalf("count invite.revoke audits: %v", err)
	}
	if createAudits != 1 || revokeAudits != 1 {
		t.Errorf("invite audits = create:%d revoke:%d, want 1/1", createAudits, revokeAudits)
	}

	// Minimal invite: no note/expiry/grants must work (zero-value binding).
	minimal := env.do(t, http.MethodPost, "/api/admin/invite-registrations", `{}`, nil)
	if minimal.status != http.StatusOK {
		t.Fatalf("minimal invite status = %d, body %s", minimal.status, minimal.body)
	}
	minimalInvite := decode(t, minimal.body)["inviteRegistration"].(map[string]any)
	if minimalInvite["expiresAt"] != nil || minimalInvite["note"] != nil || minimalInvite["maxUses"].(float64) != 1 {
		t.Errorf("minimal invite = %v, want null expiry/note and maxUses 1", minimalInvite)
	}
	if grants, ok := minimalInvite["grants"].([]any); !ok || len(grants) != 0 {
		t.Errorf("minimal invite grants = %v, want []", minimalInvite["grants"])
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, `DELETE FROM invite_registrations WHERE created_by = $1::text::uuid`, adminID); err != nil {
			t.Logf("cleanup invite registrations for %s: %v", adminID, err)
		}
	})
}

// ---------------------------------------------------------------------------
// audit read
// ---------------------------------------------------------------------------

func TestSecurityAuditRead(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security audit password 123"
	adminName := "aud" + suffix
	userName := "aur" + suffix
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote audit admin: %v", err)
	}

	prefix := "sec." + suffix
	ctx := context.Background()
	insertEvent := func(accountID, actor, eventType, summary string, meta string, minutesAgo int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO audit_events (account_id, actor_name, event_type, summary, severity, meta, created_at)
			VALUES ($1::text::uuid, $2, $3, $4, 'info', $5::jsonb, now() - ($6::int * interval '1 minute'))`,
			accountID, actor, eventType, summary, meta, minutesAgo); err != nil {
			t.Fatalf("insert audit event %s: %v", eventType, err)
		}
	}
	insertEvent(userID, userName, prefix+".alpha", "事件 A",
		`{"reason":"expired","count":{"count":2,"apiKey":"hive_leak"},"apiKey":"hive_secret","nested":{"token":"t"}}`,
		3)
	insertEvent(userID, userName, prefix+".beta", "事件 B", `{"scopes":["tokens:read"],"tokenId":"t1"}`, 2)
	insertEvent(userID, userName, prefix+".gamma", "事件 C", `{"method":"POST"}`, 1)
	insertEvent(adminID, adminName, prefix+".alpha", "管理员事件 A", `{"reason":"manual"}`, 3)
	insertEvent(adminID, adminName, prefix+".beta", "管理员事件 B", `{"reason":"manual"}`, 2)

	loginOK(t, env, userName, password)

	normal := env.do(t, http.MethodGet, "/api/audit?type="+prefix, "", nil)
	if normal.status != http.StatusOK {
		t.Fatalf("normal audit status = %d, body %s", normal.status, normal.body)
	}
	if cc := normal.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("audit Cache-Control = %q, want no-store", cc)
	}
	normalBody := decode(t, normal.body)
	if normalBody["total"].(float64) != 3 {
		t.Errorf("normal total = %v, want 3 (own events only)", normalBody["total"])
	}
	items := findItems(t, normal.body, "items")
	if len(items) != 3 || items[0]["type"] != prefix+".gamma" {
		t.Fatalf("normal items = %v, want newest-first own events", items)
	}
	for _, item := range items {
		actor, ok := item["actor"].(map[string]any)
		if !ok || actor["id"] != userID || actor["username"] != userName {
			t.Errorf("actor = %v, want own account", item["actor"])
		}
		if _, ok := item["createdAt"].(string); !ok {
			t.Errorf("createdAt missing: %v", item)
		}
	}
	// Meta read allowlist: keep facts, drop credential-looking keys.
	alpha := items[2]["meta"].(map[string]any)
	if alpha["reason"] != "expired" {
		t.Errorf("meta.reason = %v, want expired", alpha["reason"])
	}
	if _, leaked := alpha["apiKey"]; leaked {
		t.Errorf("meta leaked apiKey: %v", alpha)
	}
	if _, leaked := alpha["nested"]; leaked {
		t.Errorf("meta leaked unregistered nested key: %v", alpha)
	}
	count, ok := alpha["count"].(map[string]any)
	if !ok || count["count"].(float64) != 2 {
		t.Errorf("meta.count = %v, want the allowed nested count", alpha["count"])
	}
	if _, leaked := count["apiKey"]; leaked {
		t.Errorf("nested meta leaked apiKey: %v", count)
	}
	beta := items[1]["meta"].(map[string]any)
	if _, ok := beta["scopes"].([]any); !ok || beta["tokenId"] != "t1" {
		t.Errorf("meta scopes/tokenId = %v", beta)
	}

	// Non-admin cannot widen to the whole site.
	if res := env.do(t, http.MethodGet, "/api/audit?type="+prefix+"&all=1", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin all=1 status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/audit?type="+prefix+"&all=maybe", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("all=maybe status = %d, want 400", res.status)
	}
	if res := env.do(t, http.MethodGet, "/api/audit?type=UPPER", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid type status = %d, want 400", res.status)
	}
	if res := env.do(t, http.MethodGet, "/api/audit?pageSize=101", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("pageSize=101 status = %d, want 400", res.status)
	}
	if res := env.do(t, http.MethodGet, "/api/audit?since=not-a-date", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid since status = %d, want 400", res.status)
	}

	// Pagination: three own events, pages of two.
	paged := env.do(t, http.MethodGet, "/api/audit?type="+prefix+"&page=2&pageSize=2", "", nil)
	pagedBody := decode(t, paged.body)
	if pagedBody["total"].(float64) != 3 || len(findItems(t, paged.body, "items")) != 1 {
		t.Errorf("page 2 = %v, want total 3 and one item", pagedBody)
	}

	// Time range: inclusive bounds on (created_at).
	since := time.Now().Add(-150 * time.Second).UTC().Format(time.RFC3339Nano)
	sinceBody := decode(t, env.do(t, http.MethodGet,
		"/api/audit?type="+prefix+"&pageSize=100&since="+urlQuery(since), "", nil).body)
	if sinceBody["total"].(float64) != 2 {
		t.Errorf("since filter total = %v, want 2", sinceBody["total"])
	}
	until := time.Now().Add(-150 * time.Second).UTC().Format(time.RFC3339Nano)
	untilBody := decode(t, env.do(t, http.MethodGet,
		"/api/audit?type="+prefix+"&pageSize=100&until="+urlQuery(until), "", nil).body)
	if untilBody["total"].(float64) != 1 {
		t.Errorf("until filter total = %v, want 1", untilBody["total"])
	}
	if res := env.do(t, http.MethodGet, "/api/audit?since=2030-01-01T00:00:00Z&until=2020-01-01T00:00:00Z", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("since>until status = %d, want 400", res.status)
	}

	// Admin: own events without all, whole site with all=1.
	loginOK(t, env, adminName, password)
	adminOwn := decode(t, env.do(t, http.MethodGet, "/api/audit?type="+prefix, "", nil).body)
	if adminOwn["total"].(float64) != 2 {
		t.Errorf("admin own total = %v, want 2", adminOwn["total"])
	}
	adminAll := env.do(t, http.MethodGet, "/api/audit?type="+prefix+"&all=1&pageSize=100", "", nil)
	if adminAll.status != http.StatusOK {
		t.Fatalf("admin all status = %d, body %s", adminAll.status, adminAll.body)
	}
	adminAllBody := decode(t, adminAll.body)
	if adminAllBody["total"].(float64) != 5 {
		t.Errorf("admin all total = %v, want 5", adminAllBody["total"])
	}
	if len(findItems(t, adminAll.body, "items")) != 5 {
		t.Errorf("admin all items = %d, want 5", len(findItems(t, adminAll.body, "items")))
	}

	// Machine credentials need audit:read (scope gate).
	var adminTokenPlain, adminTokenHash string
	adminTokenPlain = "hive_" + suffix + "auditscope"
	adminTokenHash = sha256HexOf(adminTokenPlain)
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::text::uuid, 'audit-scope', $2, $3, '{tokens:read}')`,
		adminID, adminTokenPlain[:12], adminTokenHash); err != nil {
		t.Fatalf("insert audit-scope token: %v", err)
	}
	asToken := env.doAnon(t, http.MethodGet, "/api/audit?type="+prefix, "",
		map[string]string{"Authorization": "Bearer " + adminTokenPlain})
	if asToken.status != http.StatusForbidden {
		t.Errorf("audit with non-audit token status = %d, want 403 (body %s)", asToken.status, asToken.body)
	}
}

// urlQuery escapes a timestamp for use as a query value.
func urlQuery(value string) string {
	return strings.NewReplacer(":", "%3A", "+", "%2B").Replace(value)
}

// ---------------------------------------------------------------------------
// settings
// ---------------------------------------------------------------------------

func TestSecurityAuthSettings(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security settings password 123"
	adminName := "set" + suffix
	userName := "sur" + suffix
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote settings admin: %v", err)
	}

	// Restore the global settings even if the test fails midway.
	var originalMode string
	var originalTTL int
	if err := pool.QueryRow(context.Background(), `
		SELECT COALESCE((SELECT value #>> '{}' FROM settings WHERE key = 'auth.registration_mode'), 'open'),
		       COALESCE((SELECT (value #>> '{}')::int FROM settings WHERE key = 'auth.initial_password_ttl_hours'), 72)`,
	).Scan(&originalMode, &originalTTL); err != nil {
		t.Fatalf("read original settings: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		modeJSON, _ := json.Marshal(originalMode)
		ttlJSON, _ := json.Marshal(originalTTL)
		_, _ = pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('auth.registration_mode', $1::jsonb)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, string(modeJSON))
		_, _ = pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('auth.initial_password_ttl_hours', $1::jsonb)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, string(ttlJSON))
	})

	loginOK(t, env, userName, password)
	if res := env.do(t, http.MethodGet, "/api/admin/settings/auth", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin settings read status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPut, "/api/admin/settings/auth", `{"registrationMode":"closed"}`, nil); res.status != http.StatusForbidden {
		t.Errorf("non-admin settings write status = %d, want 403", res.status)
	}

	loginOK(t, env, adminName, password)
	read := env.do(t, http.MethodGet, "/api/admin/settings/auth", "", nil)
	if read.status != http.StatusOK {
		t.Fatalf("settings read status = %d, body %s", read.status, read.body)
	}
	readBody := decode(t, read.body)
	if readBody["registrationMode"] != originalMode || int(readBody["initialPasswordTtlHours"].(float64)) != originalTTL {
		t.Errorf("settings read = %v, want current %s/%d", readBody, originalMode, originalTTL)
	}

	for _, payload := range []string{
		`{}`,
		`{"registrationMode":"bogus"}`,
		`{"initialPasswordTtlHours":0}`,
		`{"initialPasswordTtlHours":721}`,
	} {
		res := env.do(t, http.MethodPut, "/api/admin/settings/auth", payload, nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("PUT %s status = %d, want 400 (body %s)", payload, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_VALIDATION" {
			t.Errorf("PUT %s code = %v, want E_VALIDATION", payload, code)
		}
	}

	updated := env.do(t, http.MethodPut, "/api/admin/settings/auth",
		`{"registrationMode":"invite","initialPasswordTtlHours":24}`, nil)
	if updated.status != http.StatusOK {
		t.Fatalf("settings update status = %d, body %s", updated.status, updated.body)
	}
	updatedBody := decode(t, updated.body)
	if updatedBody["registrationMode"] != "invite" || updatedBody["initialPasswordTtlHours"].(float64) != 24 {
		t.Errorf("settings update body = %v", updatedBody)
	}
	var storedMode string
	var storedTTL int
	if err := pool.QueryRow(context.Background(), `
		SELECT (SELECT value #>> '{}' FROM settings WHERE key = 'auth.registration_mode'),
		       (SELECT (value #>> '{}')::int FROM settings WHERE key = 'auth.initial_password_ttl_hours')`,
	).Scan(&storedMode, &storedTTL); err != nil {
		t.Fatalf("read stored settings: %v", err)
	}
	if storedMode != "invite" || storedTTL != 24 {
		t.Errorf("stored settings = %s/%d, want invite/24", storedMode, storedTTL)
	}

	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'settings.update'`, adminID,
	).Scan(&auditMeta); err != nil {
		t.Fatalf("load settings.update audit: %v", err)
	}
	if !strings.Contains(auditMeta, `"registrationMode": "invite"`) && !strings.Contains(auditMeta, `"registrationMode":"invite"`) {
		t.Errorf("settings.update meta = %s, want registrationMode invite", auditMeta)
	}
}

// ---------------------------------------------------------------------------
// CLI authorization
// ---------------------------------------------------------------------------

func TestSecurityCLIFlow(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security cli password 123"
	username := "cli" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})

	loginOK(t, env, username, password)

	verifier := randomVerifier(t)
	challenge := pkceChallenge(verifier)
	redirectURI := "http://127.0.0.1:53682/callback"
	state := "state-" + suffix

	issueBody := mustJSON(t, map[string]any{
		"state":         state,
		"codeChallenge": challenge,
		"method":        "S256",
		"redirectUri":   redirectURI,
		"deviceName":    "testhost",
		"decision":      "approve",
	})

	// Missing session -> 401.
	if res := env.doAnon(t, http.MethodPost, "/api/cli/token", issueBody, nil); res.status != http.StatusUnauthorized {
		t.Fatalf("issue without session status = %d, want 401 (body %s)", res.status, res.body)
	}
	// Foreign/non-loopback redirect -> 400.
	badRedirect := mustJSON(t, map[string]any{
		"state": state, "codeChallenge": challenge, "redirectUri": "https://evil.example/cb",
		"decision": "approve",
	})
	if res := env.do(t, http.MethodPost, "/api/cli/token", badRedirect, nil); res.status != http.StatusBadRequest {
		t.Fatalf("non-loopback redirect status = %d, want 400 (body %s)", res.status, res.body)
	}
	// Exchange fields with a session -> 400 (legs are mutually exclusive).
	exchangeWithSession := mustJSON(t, map[string]any{"code": strings.Repeat("a", 43), "codeVerifier": verifier})
	if res := env.do(t, http.MethodPost, "/api/cli/token", exchangeWithSession, nil); res.status != http.StatusBadRequest {
		t.Fatalf("exchange with session status = %d, want 400 (body %s)", res.status, res.body)
	}
	// Mixing both legs -> 400.
	mixed := mustJSON(t, map[string]any{
		"state": state, "codeChallenge": challenge, "redirectUri": redirectURI,
		"code": strings.Repeat("a", 43), "codeVerifier": verifier,
	})
	if res := env.do(t, http.MethodPost, "/api/cli/token", mixed, nil); res.status != http.StatusBadRequest {
		t.Errorf("mixed legs status = %d, want 400", res.status)
	}

	// Approve.
	approved := env.do(t, http.MethodPost, "/api/cli/token", issueBody, nil)
	if approved.status != http.StatusOK {
		t.Fatalf("approve status = %d, body %s", approved.status, approved.body)
	}
	if cc := approved.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("approve Cache-Control = %q, want no-store", cc)
	}
	approvedBody := decode(t, approved.body)
	if approvedBody["decision"] != "approve" || approvedBody["code"] == nil || approvedBody["error"] != nil {
		t.Fatalf("approve body = %s", approved.body)
	}
	code := approvedBody["code"].(string)
	if len(code) < 40 || len(code) > 64 {
		t.Errorf("authorization code length = %d, want a 32-byte base64url token", len(code))
	}
	if approvedBody["redirectUri"] != redirectURI || approvedBody["state"] != state {
		t.Errorf("approve echo = %v", approvedBody)
	}
	expiresAtText := approvedBody["expiresAt"].(string)
	codeExpiry, err := time.Parse(time.RFC3339Nano, expiresAtText)
	if err != nil {
		t.Fatalf("parse code expiresAt: %v", err)
	}
	if delta := time.Until(codeExpiry); delta < 8*time.Minute || delta > 11*time.Minute {
		t.Errorf("code TTL = %v, want ~10 minutes", delta)
	}

	var storedCodeHash string
	if err := pool.QueryRow(context.Background(),
		`SELECT code_hash FROM cli_auth_codes WHERE account_id = $1::text::uuid`, accountID,
	).Scan(&storedCodeHash); err != nil {
		t.Fatalf("load stored CLI code: %v", err)
	}
	if storedCodeHash != sha256HexOf(code) || storedCodeHash == code {
		t.Errorf("stored code_hash does not match sha256(code)")
	}

	// Wrong verifier: 401 and the code is not burned.
	wrong := env.doAnon(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{"code": code, "codeVerifier": randomVerifier(t)}), nil)
	if wrong.status != http.StatusUnauthorized {
		t.Fatalf("wrong verifier status = %d, want 401 (body %s)", wrong.status, wrong.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM cli_auth_codes WHERE code_hash = $1 AND consumed_at IS NULL`, storedCodeHash); n != 1 {
		t.Error("wrong verifier consumed the code")
	}

	// Redirect mismatch: 400 (PKCE passed, but the bound redirect differs).
	if res := env.doAnon(t, http.MethodPost, "/api/cli/token", mustJSON(t, map[string]any{
		"code": code, "codeVerifier": verifier, "redirectUri": "http://127.0.0.1:53683/callback",
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("redirect mismatch status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Successful exchange.
	exchanged := env.doAnon(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{"code": code, "codeVerifier": verifier, "redirectUri": redirectURI}), nil)
	if exchanged.status != http.StatusOK {
		t.Fatalf("exchange status = %d, body %s", exchanged.status, exchanged.body)
	}
	exchangedBody := decode(t, exchanged.body)
	token := exchangedBody["token"].(string)
	if !strings.HasPrefix(token, "hive_") || len(token) < 40 {
		t.Errorf("exchange token = %q", token)
	}
	if exchangedBody["name"] != "cli-testhost" {
		t.Errorf("exchange name = %v, want cli-testhost", exchangedBody["name"])
	}
	scopes := exchangedBody["scopes"].([]any)
	// The CLI exchange issues the whole v1 whitelist. The test package is
	// black-box, so pin the mail scopes by name rather than importing the
	// server-internal list.
	if len(scopes) != 28 {
		t.Errorf("exchange scopes = %v, want the full 28-scope whitelist", scopes)
	}
	for _, required := range []string{"dive:read", "dive:write", "models:read", "models:write", "tokenapi:read", "tokenapi:write", "tokenapi:reveal", "mail:read", "mail:write", "mail:send", "mail:admin", "sms:read", "sms:send", "sms:write", "domains:read", "domains:write", "pay:read", "pay:operate", "pay:secrets", "pay:reconcile", "pay:admin"} {
		found := false
		for _, got := range scopes {
			if got == required {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("exchange scopes missing %s: %v", required, scopes)
		}
	}
	if exchangedBody["tokenId"] == nil || exchangedBody["expiresAt"] == nil {
		t.Errorf("exchange response missing metadata: %s", exchanged.body)
	}
	if _, hasDecision := exchangedBody["decision"]; hasDecision {
		t.Errorf("exchange response must not carry issue-leg fields: %s", exchanged.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM cli_auth_codes WHERE code_hash = $1 AND consumed_at IS NOT NULL`, storedCodeHash); n != 1 {
		t.Error("authorization code was not consumed")
	}
	var cliTokenHash string
	var cliTokenScopes []string
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash, scopes FROM api_tokens WHERE id = $1::text::uuid`, exchangedBody["tokenId"],
	).Scan(&cliTokenHash, &cliTokenScopes); err != nil {
		t.Fatalf("load CLI token: %v", err)
	}
	if cliTokenHash != sha256HexOf(token) || len(cliTokenScopes) != 28 {
		t.Errorf("stored CLI token = hash ok:%v scopes:%d want:28", cliTokenHash == sha256HexOf(token), len(cliTokenScopes))
	}

	// Replay -> 401.
	if res := env.doAnon(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{"code": code, "codeVerifier": verifier}), nil); res.status != http.StatusUnauthorized {
		t.Errorf("replay status = %d, want 401 (body %s)", res.status, res.body)
	}

	// The issued token authenticates the personal surface.
	asToken := env.doAnon(t, http.MethodGet, "/api/tokens", "", map[string]string{"Authorization": "Bearer " + token})
	if asToken.status != http.StatusOK {
		t.Errorf("CLI token /api/tokens status = %d, body %s", asToken.status, asToken.body)
	}

	// Expired code -> 401.
	expiredIssue := env.do(t, http.MethodPost, "/api/cli/token", mustJSON(t, map[string]any{
		"state": "expired-" + suffix, "codeChallenge": challenge,
		"redirectUri": redirectURI, "decision": "approve",
	}), nil)
	if expiredIssue.status != http.StatusOK {
		t.Fatalf("expired-issue status = %d, body %s", expiredIssue.status, expiredIssue.body)
	}
	expiredCode := decode(t, expiredIssue.body)["code"].(string)
	if _, err := pool.Exec(context.Background(),
		`UPDATE cli_auth_codes SET expires_at = now() - interval '1 minute' WHERE code_hash = $1`, sha256HexOf(expiredCode)); err != nil {
		t.Fatalf("expire code: %v", err)
	}
	if res := env.doAnon(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{"code": expiredCode, "codeVerifier": verifier}), nil); res.status != http.StatusUnauthorized {
		t.Errorf("expired code status = %d, want 401", res.status)
	}

	// Deny leg.
	denied := env.do(t, http.MethodPost, "/api/cli/token", mustJSON(t, map[string]any{
		"state": "deny-" + suffix, "codeChallenge": challenge,
		"redirectUri": redirectURI, "decision": "deny",
	}), nil)
	if denied.status != http.StatusOK {
		t.Fatalf("deny status = %d, body %s", denied.status, denied.body)
	}
	deniedBody := decode(t, denied.body)
	if deniedBody["decision"] != "deny" || deniedBody["code"] != nil ||
		deniedBody["error"] != "access_denied" || deniedBody["expiresAt"] != nil {
		t.Errorf("deny body = %s", denied.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM cli_auth_codes WHERE account_id = $1::text::uuid`, accountID); n != 2 {
		t.Errorf("CLI code rows = %d, want 2 (approve + expired; deny stores none)", n)
	}

	// Audit facts carry metadata only.
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'cli.authorize' ORDER BY id LIMIT 1`, accountID,
	).Scan(&auditMeta); err != nil {
		t.Fatalf("load cli.authorize audit: %v", err)
	}
	if strings.Contains(auditMeta, code) && code != "" {
		t.Error("cli.authorize audit leaks the authorization code")
	}
	if strings.Contains(auditMeta, token) {
		t.Error("cli.authorize audit leaks the issued token")
	}
	var exchangeMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'cli.token.exchange'`, accountID,
	).Scan(&exchangeMeta); err != nil {
		t.Fatalf("load cli.token.exchange audit: %v", err)
	}
	if strings.Contains(exchangeMeta, token) {
		t.Error("cli.token.exchange audit leaks the token plaintext")
	}

	// Empty body without a session -> 401.
	if res := env.doAnon(t, http.MethodPost, "/api/cli/token", `{}`, nil); res.status != http.StatusUnauthorized {
		t.Errorf("empty body without session status = %d, want 401", res.status)
	}
}

// randomVerifier builds a PKCE verifier (43 chars, URL-safe base64, no padding).
func randomVerifier(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("read random verifier: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// pkceChallenge computes the S256 challenge (sha256 of the verifier, URL-safe base64, no padding).
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// issueCLIToken runs the full browser-approval + PKCE exchange for the given
// account and returns the plaintext CLI token plus its id.
func issueCLIToken(t *testing.T, env *testEnv, username, password, device string) (string, string) {
	t.Helper()
	loginOK(t, env, username, password)
	verifier := randomVerifier(t)
	issue := env.do(t, http.MethodPost, "/api/cli/token", mustJSON(t, map[string]any{
		"state":         "console-" + device,
		"codeChallenge": pkceChallenge(verifier),
		"method":        "S256",
		"redirectUri":   "http://127.0.0.1:53682/callback",
		"deviceName":    device,
		"decision":      "approve",
	}), nil)
	if issue.status != http.StatusOK {
		t.Fatalf("CLI issue (%s) status = %d, body %s", username, issue.status, issue.body)
	}
	code := decode(t, issue.body)["code"].(string)
	exchange := env.doAnon(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{"code": code, "codeVerifier": verifier}), nil)
	if exchange.status != http.StatusOK {
		t.Fatalf("CLI exchange (%s) status = %d, body %s", username, exchange.status, exchange.body)
	}
	body := decode(t, exchange.body)
	return body["token"].(string), body["tokenId"].(string)
}

// TestSecurityCLITokenAdminConsole proves the issued_via split: console-only
// operations accept an admin account's CLI token (browser-approved and audited)
// while self-service PATs and non-admin CLI tokens stay refused.
func TestSecurityCLITokenAdminConsole(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security cli console password 123"
	adminName := "cca" + suffix
	userName := "ccu" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote cli console admin: %v", err)
	}

	// Self-service PAT created through the personal token surface.
	loginOK(t, env, adminName, password)
	created := env.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "self-service-" + suffix}), nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create self-service token status = %d, body %s", created.status, created.body)
	}
	createdBody := decode(t, created.body)
	selfService := createdBody["token"].(string)
	selfServiceID := createdBody["apiKey"].(map[string]any)["id"].(string)

	// The issuance source is storage-only: the token list must never expose it.
	list := env.do(t, http.MethodGet, "/api/tokens", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("token list status = %d, body %s", list.status, list.body)
	}
	if strings.Contains(string(list.body), "issued_via") || strings.Contains(string(list.body), "issuedVia") {
		t.Errorf("token list leaks the issuance source: %s", list.body)
	}

	// Self-service PAT: admin role passes, the console gate still refuses.
	for _, path := range []string{"/api/admin/invite-registrations", "/api/admin/settings/auth"} {
		res := env.doAnon(t, http.MethodGet, path, "", map[string]string{"Authorization": "Bearer " + selfService})
		if res.status != http.StatusForbidden {
			t.Errorf("self-service PAT %s status = %d, want 403 (body %s)", path, res.status, res.body)
		} else if !strings.Contains(string(res.body), "管理员操作不支持 API 令牌") {
			t.Errorf("self-service PAT %s body = %s, want the console-only refusal", path, res.body)
		}
	}
	var issuedVia string
	if err := pool.QueryRow(context.Background(),
		`SELECT issued_via FROM api_tokens WHERE id = $1::text::uuid`, selfServiceID).Scan(&issuedVia); err != nil {
		t.Fatalf("load self-service issued_via: %v", err)
	}
	if issuedVia != "self_service" {
		t.Errorf("self-service issued_via = %q, want self_service", issuedVia)
	}

	// CLI token for the same admin account: full PKCE browser approval.
	adminCLIToken, adminCLITokenID := issueCLIToken(t, env, adminName, password, "admin-host-"+suffix)
	if n := countRows(t, pool,
		`SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND issued_via = 'cli'`, adminCLITokenID); n != 1 {
		t.Fatalf("CLI token issued_via rows = %d, want exactly one cli row", n)
	}
	invites := env.doAnon(t, http.MethodGet, "/api/admin/invite-registrations", "",
		map[string]string{"Authorization": "Bearer " + adminCLIToken})
	if invites.status != http.StatusOK {
		t.Fatalf("admin CLI token invite registrations status = %d, body %s", invites.status, invites.body)
	}
	settings := env.doAnon(t, http.MethodGet, "/api/admin/settings/auth", "",
		map[string]string{"Authorization": "Bearer " + adminCLIToken})
	if settings.status != http.StatusOK {
		t.Fatalf("admin CLI token settings status = %d, body %s", settings.status, settings.body)
	}

	// Non-admin CLI token: the role gate still wins.
	userCLIToken, _ := issueCLIToken(t, env, userName, password, "user-host-"+suffix)
	denied := env.doAnon(t, http.MethodGet, "/api/admin/invite-registrations", "",
		map[string]string{"Authorization": "Bearer " + userCLIToken})
	if denied.status != http.StatusForbidden {
		t.Fatalf("non-admin CLI token invite registrations status = %d, want 403 (body %s)", denied.status, denied.body)
	}
	if strings.Contains(string(denied.body), "管理员操作不支持 API 令牌") {
		t.Errorf("non-admin CLI token hit the machine-credential gate instead of the role gate: %s", denied.body)
	}
}

// TestAdminConsoleRejectsSelfServicePATOnAccounts: every /api/admin/* handler
// that touches accounts/capabilities/emails must refuse an admin self-service
// PAT (issued_via=self_service) with 403 while a CLI-issued admin token still
// passes. Regression for A-axis P1-1.
func TestAdminConsoleRejectsSelfServicePATOnAccounts(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "admin self pat console password 123"
	adminName := "apca" + suffix
	targetName := "apct" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	seedAccount(t, pool, accountSeed{Username: targetName, Password: "target account password 123", Realm: "external"})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	loginOK(t, env, adminName, password)
	created := env.do(t, http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "self-service-" + suffix}), nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create self-service token status = %d body %s", created.status, created.body)
	}
	selfToken := stringField(t, decode(t, created.body), "token")
	targetID := otherOrSelfID(t, pool, targetName)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/accounts?page=1&pageSize=1", ""},
		{http.MethodPost, "/api/admin/accounts/" + targetID + "/reset-initial-password", "{}"},
		{http.MethodGet, "/api/admin/accounts/" + targetID + "/capabilities", ""},
		{http.MethodPut, "/api/admin/accounts/" + targetID + "/capabilities", `{"grants":[]}`},
		{http.MethodGet, "/api/admin/accounts/" + targetID + "/emails", ""},
	} {
		res := env.doAnon(t, tc.method, tc.path, tc.body, map[string]string{"Authorization": "Bearer " + selfToken})
		if res.status != http.StatusForbidden {
			t.Errorf("self-service PAT %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
		if !strings.Contains(string(res.body), "管理员操作不支持 API 令牌") {
			t.Errorf("self-service PAT %s %s body = %s, want console refusal", tc.method, tc.path, res.body)
		}
	}
	// The middleware wrote an admin.access.denied failed audit with a readable
	// reason (A-axis P1-2).
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::text::uuid AND event_type = 'admin.access.denied' AND result = 'failed' AND meta->>'reason' = 'wrong_token_issuance'`, adminID); n == 0 {
		t.Error("self-service PAT admin denial wrote no admin.access.denied failed audit (wrong_token_issuance)")
	}

	// A CLI-issued admin token still executes the same console operations.
	cliToken, _ := issueCLIToken(t, env, adminName, password, "console-cli-"+suffix)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/accounts?page=1&pageSize=1", ""},
		{http.MethodGet, "/api/admin/accounts/" + targetID + "/capabilities", ""},
		{http.MethodGet, "/api/admin/accounts/" + targetID + "/emails", ""},
	} {
		res := env.doAnon(t, tc.method, tc.path, tc.body, map[string]string{"Authorization": "Bearer " + cliToken})
		if res.status != http.StatusOK {
			t.Errorf("CLI admin token %s %s status = %d, want 200 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}
	reset := env.doAnon(t, http.MethodPost, "/api/admin/accounts/"+targetID+"/reset-initial-password", "{}",
		map[string]string{"Authorization": "Bearer " + cliToken})
	if reset.status != http.StatusOK {
		t.Errorf("CLI admin token reset-initial-password status = %d, want 200 (body %s)", reset.status, reset.body)
	}
	caps := env.doAnon(t, http.MethodPut, "/api/admin/accounts/"+targetID+"/capabilities", `{"grants":[]}`,
		map[string]string{"Authorization": "Bearer " + cliToken})
	if caps.status != http.StatusOK {
		t.Errorf("CLI admin token capabilities put status = %d, want 200 (body %s)", caps.status, caps.body)
	}
}

// TestSecurityWriteAuditFailClosed proves the fail-closed contract for the
// slice's write endpoints: when the audit insert fails, the business row must
// roll back (no unaudited token, no unaudited invite).
func TestSecurityWriteAuditFailClosed(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "security fail-closed password 123"
	adminName := "fca" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote fail-closed admin: %v", err)
	}
	loginOK(t, env, adminName, password)

	fn := "test_security_fail_audit_" + suffix
	trigger := "test_security_fail_audit_" + suffix
	if _, err := pool.Exec(context.Background(), fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $fn$
		BEGIN
		  IF NEW.event_type IN ('token.create', 'invite.create') THEN
		    RAISE EXCEPTION 'injected audit failure';
		  END IF;
		  RETURN NEW;
		END $fn$;
		CREATE TRIGGER %s BEFORE INSERT ON audit_events
		FOR EACH ROW EXECUTE FUNCTION %s();`, fn, trigger, fn)); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, fmt.Sprintf(
			`DROP TRIGGER IF EXISTS %s ON audit_events; DROP FUNCTION IF EXISTS %s();`, trigger, fn))
	})

	tokenRes := env.do(t, http.MethodPost, "/api/tokens", `{"name":"must-roll-back"}`, nil)
	if tokenRes.status != http.StatusInternalServerError {
		t.Fatalf("token create with failing audit status = %d, want 500 (body %s)", tokenRes.status, tokenRes.body)
	}
	if code := decode(t, tokenRes.body)["code"]; code != "E_INTERNAL" {
		t.Errorf("token create fail-closed code = %v, want E_INTERNAL", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE account_id = $1::text::uuid`, adminID); n != 0 {
		t.Errorf("tokens after failing audit = %d, want 0 (rolled back)", n)
	}

	inviteRes := env.do(t, http.MethodPost, "/api/admin/invite-registrations", `{}`, nil)
	if inviteRes.status != http.StatusInternalServerError {
		t.Fatalf("invite create with failing audit status = %d, want 500 (body %s)", inviteRes.status, inviteRes.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM invite_registrations WHERE created_by = $1::text::uuid`, adminID); n != 0 {
		t.Errorf("invite registrations after failing audit = %d, want 0 (rolled back)", n)
	}

	// Login was audited before the trigger existed; no token/invite facts may
	// have slipped through the failing inserts.
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::text::uuid AND event_type IN ('token.create','invite.create')`,
		adminID); n != 0 {
		t.Errorf("failed audit inserts left rows: %d", n)
	}
}
