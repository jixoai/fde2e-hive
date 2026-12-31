package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func attrsEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	provider := testChatOIDCProvider(t, pool)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = provider
	})
}

func attrCleanup(t *testing.T, pool *pgxpool.Pool, accountIDs ...string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range accountIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM account_attributes WHERE account_id = $1::text::uuid`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE account_id = $1::text::uuid AND event_type LIKE 'account_attribute.%'`, id)
		}
	})
}

// validTradeVerifier builds a structurally valid PBKDF2 verifier for accountID.
func validTradeVerifier(accountID string, iterations int) string {
	hash := sha256.Sum256([]byte("verifier:" + accountID))
	return `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":` + strconvItoa(iterations) +
		`,"salt":"fde2e-trade-verifier-v1:` + accountID + `","hash":"` +
		base64.RawURLEncoding.EncodeToString(hash[:]) + `"}`
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// chatBearerFor creates a chat_sessions row directly and returns its raw token.
func chatBearerFor(t *testing.T, pool *pgxpool.Pool, accountID string) string {
	t.Helper()
	token := "chattoken-" + randomSuffix(t) + randomSuffix(t)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::text::uuid, now() + interval '1 hour')`,
		chatTokenHash(token), accountID); err != nil {
		t.Fatalf("insert chat session: %v", err)
	}
	return token
}

func chatTokenHash(token string) string {
	return session.HashToken(token)
}

// ---------------------------------------------------------------------------
// cookie session (accounts audience) CRUD + isolation + idempotent delete
// ---------------------------------------------------------------------------

func TestAccountAttributesCookieSessionCRUD(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	pass := "attr user pass 123"
	userA := seedAccount(t, pool, accountSeed{Username: "atta" + suffix, Password: pass, Realm: "external"})
	userB := seedAccount(t, pool, accountSeed{Username: "attb" + suffix, Password: pass, Realm: "external"})
	attrCleanup(t, pool, userA, userB)

	envA := attrsEnv(t, pool)
	loginOK(t, envA, "atta"+suffix, pass)

	// GET list is empty initially.
	list := envA.do(t, http.MethodGet, "/api/me/attributes", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list status = %d (body %s)", list.status, list.body)
	}
	if got := list.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("list Cache-Control = %q, want no-store", got)
	}
	if items := arrayField(t, decode(t, list.body), "items"); len(items) != 0 {
		t.Errorf("initial attributes = %v, want []", items)
	}
	// GET missing -> 404 E_NOT_FOUND.
	miss := envA.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil)
	if miss.status != http.StatusNotFound || stringField(t, decode(t, miss.body), "code") != "E_NOT_FOUND" {
		t.Errorf("GET missing attr = %d (body %s), want 404 E_NOT_FOUND", miss.status, miss.body)
	}

	// PUT valid verifier -> 200 and value round-trips canonically.
	verifier := validTradeVerifier(userA, 600000)
	put := envA.do(t, http.MethodPut, "/api/me/attributes/trade_password",
		mustJSON(t, map[string]any{"value": json.RawMessage(verifier)}), nil)
	if put.status != http.StatusOK {
		t.Fatalf("PUT status = %d (body %s)", put.status, put.body)
	}
	putBody := decode(t, put.body)
	if putBody["key"] != "trade_password" || putBody["updatedAt"] == "" || putBody["updatedAt"] == nil {
		t.Errorf("PUT body = %v", putBody)
	}
	putVal, _ := putBody["value"].(map[string]any)
	if putVal["v"] != float64(1) || putVal["alg"] != "PBKDF2-HMAC-SHA256" || putVal["iterations"] != float64(600000) ||
		putVal["salt"] != "fde2e-trade-verifier-v1:"+userA {
		t.Errorf("PUT value = %v", putVal)
	}
	// GET returns the same value.
	get := envA.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil)
	if get.status != http.StatusOK {
		t.Fatalf("GET status = %d (body %s)", get.status, get.body)
	}
	getVal, _ := decode(t, get.body)["value"].(map[string]any)
	if getVal["hash"] != putVal["hash"] {
		t.Errorf("GET hash = %v, want %v", getVal["hash"], putVal["hash"])
	}
	// list contains exactly one item.
	list2 := envA.do(t, http.MethodGet, "/api/me/attributes", "", nil)
	if items := arrayField(t, decode(t, list2.body), "items"); len(items) != 1 || items[0].(map[string]any)["key"] != "trade_password" {
		t.Errorf("list after PUT = %v", items)
	}

	// B (another account) sees nothing: cross-account isolation.
	envB := attrsEnv(t, pool)
	loginOK(t, envB, "attb"+suffix, pass)
	if res := envB.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil); res.status != http.StatusNotFound {
		t.Errorf("B GET A's attr status = %d, want 404", res.status)
	}
	if res := envB.do(t, http.MethodGet, "/api/me/attributes", "", nil); len(arrayField(t, decode(t, res.body), "items")) != 0 {
		t.Errorf("B list sees A's attribute: %s", res.body)
	}
	// B cannot store a verifier whose salt is bound to A (salt MUST equal the
	// caller's own accountId, so cross-account copying of verifier material is
	// rejected 400).
	if res := envB.do(t, http.MethodPut, "/api/me/attributes/trade_password",
		mustJSON(t, map[string]any{"value": json.RawMessage(validTradeVerifier(userA, 600000))}), nil); res.status != http.StatusBadRequest {
		t.Errorf("B PUT with A-bound salt status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Audit rows: set recorded, meta has key/size only (never value/hash).
	auditMeta := readAttributeAuditMeta(t, pool, userA, "account_attribute.set")
	if auditMeta == nil {
		t.Fatal("account_attribute.set audit row missing")
	}
	if auditMeta["attributeKey"] != "trade_password" || auditMeta["valueBytes"] == nil {
		t.Errorf("set audit meta = %v, want attributeKey/valueBytes", auditMeta)
	}
	for _, forbidden := range []string{"value", "hash", "v", "alg", "iterations", "salt"} {
		if _, leaked := auditMeta[forbidden]; leaked {
			t.Errorf("set audit meta leaked %q: %v", forbidden, auditMeta)
		}
	}

	// DELETE -> 200 {ok:true,deleted:true}; second DELETE idempotent deleted:false.
	del := envA.do(t, http.MethodDelete, "/api/me/attributes/trade_password", "", nil)
	if del.status != http.StatusOK {
		t.Fatalf("DELETE status = %d (body %s)", del.status, del.body)
	}
	delBody := decode(t, del.body)
	if delBody["ok"] != true || delBody["deleted"] != true {
		t.Errorf("DELETE body = %v, want ok=true deleted=true", delBody)
	}
	del2 := envA.do(t, http.MethodDelete, "/api/me/attributes/trade_password", "", nil)
	if del2.status != http.StatusOK {
		t.Fatalf("second DELETE status = %d (body %s)", del2.status, del2.body)
	}
	if del2Body := decode(t, del2.body); del2Body["ok"] != true || del2Body["deleted"] != false {
		t.Errorf("second DELETE body = %v, want ok=true deleted=false", del2Body)
	}
	if res := envA.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil); res.status != http.StatusNotFound {
		t.Errorf("GET after DELETE status = %d, want 404", res.status)
	}
	if meta := readAttributeAuditMeta(t, pool, userA, "account_attribute.delete"); meta == nil || meta["attributeKey"] != "trade_password" {
		t.Errorf("delete audit meta = %v", meta)
	}
}

// readAttributeAuditMeta reads the latest account_attribute.* audit row meta for
// accountID (raw jsonb, so the assertion also proves what was WRITTEN, not just
// what the read allowlist returns).
func readAttributeAuditMeta(t *testing.T, pool *pgxpool.Pool, accountID, eventType string) map[string]any {
	t.Helper()
	var raw []byte
	err := pool.QueryRow(context.Background(), `
		SELECT meta FROM audit_events
		WHERE account_id = $1::text::uuid AND event_type = $2
		ORDER BY created_at DESC, id DESC LIMIT 1`, accountID, eventType).Scan(&raw)
	if err != nil {
		return nil
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	return meta
}

// ---------------------------------------------------------------------------
// chat Bearer auth
// ---------------------------------------------------------------------------

func TestAccountAttributesChatBearerAccess(t *testing.T) {
	pool := requireDatabase(t)
	env := attrsEnv(t, pool)
	suffix := randomSuffix(t)
	user := seedAccount(t, pool, accountSeed{Username: "chata" + suffix, Password: "attr chat pass 123", Realm: "external"})
	attrCleanup(t, pool, user)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM chat_sessions WHERE account_id = $1::text::uuid`, user)
	})
	// Chat.external app gate: public_on needs an active authorization OR a
	// granted chat capability. Grant chat.basic so chatRequireSession passes.
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::text::uuid, 'chat.basic', 'template') ON CONFLICT DO NOTHING`, user); err != nil {
		t.Fatalf("grant chat.basic: %v", err)
	}
	token := chatBearerFor(t, pool, user)
	bearer := map[string]string{"Authorization": "Bearer " + token, "Origin": "https://chat.fde2e.com"}

	// chat Bearer (no cookie) can PUT, GET, list and DELETE its attributes.
	verifier := validTradeVerifier(user, 600000)
	put := env.doAnon(t, http.MethodPut, "/api/me/attributes/trade_password",
		mustJSON(t, map[string]any{"value": json.RawMessage(verifier)}), bearer)
	if put.status != http.StatusOK {
		t.Fatalf("chat Bearer PUT status = %d (body %s)", put.status, put.body)
	}
	if got := put.header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
		t.Errorf("chat Bearer PUT ACAO = %q, want https://chat.fde2e.com", got)
	}
	get := env.doAnon(t, http.MethodGet, "/api/me/attributes/trade_password", "", bearer)
	if get.status != http.StatusOK {
		t.Fatalf("chat Bearer GET status = %d (body %s)", get.status, get.body)
	}
	list := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", bearer)
	if list.status != http.StatusOK || len(arrayField(t, decode(t, list.body), "items")) != 1 {
		t.Errorf("chat Bearer list = %d (body %s)", list.status, list.body)
	}
	del := env.doAnon(t, http.MethodDelete, "/api/me/attributes/trade_password", "", bearer)
	if del.status != http.StatusOK || decode(t, del.body)["deleted"] != true {
		t.Errorf("chat Bearer DELETE = %d (body %s)", del.status, del.body)
	}

	// Unknown chat token -> 401.
	if res := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", map[string]string{"Authorization": "Bearer nope-nope-nope"}); res.status != http.StatusUnauthorized {
		t.Errorf("unknown chat token status = %d, want 401", res.status)
	}
	// No credentials -> 401.
	if res := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous attributes status = %d, want 401", res.status)
	}
	// Expired chat session -> 401.
	var expiredToken string
	expiredToken = "expired-" + randomSuffix(t)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::text::uuid, now() - interval '1 hour')`, chatTokenHash(expiredToken), user); err != nil {
		t.Fatalf("insert expired chat session: %v", err)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", map[string]string{"Authorization": "Bearer " + expiredToken}); res.status != http.StatusUnauthorized {
		t.Errorf("expired chat token status = %d, want 401", res.status)
	}

	// MUST NOT broaden other /api/me/* paths: chat Bearer on /api/me/orgs or
	// /api/me/apps is 401/403.
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::text::uuid, 'chat.basic', 'template') ON CONFLICT DO NOTHING`, user); err == nil {
	}
	for _, path := range []string{"/api/me/orgs", "/api/me/apps", "/api/me/org-creation-requests"} {
		res := env.doAnon(t, http.MethodGet, path, "", bearer)
		if res.status != http.StatusUnauthorized && res.status != http.StatusForbidden {
			t.Errorf("chat Bearer on %s status = %d, want 401/403 (must not be relaxed)", path, res.status)
		}
	}
}

// ---------------------------------------------------------------------------
// chat Bearer gated by banned / mustChangePassword
// ---------------------------------------------------------------------------

func TestAccountAttributesChatBearerBannedAndMustChange(t *testing.T) {
	pool := requireDatabase(t)
	env := attrsEnv(t, pool)
	suffix := randomSuffix(t)

	// Banned account: chat login is refused at exchange, but a pre-existing
	// chat session row for a now-banned account must be rejected too (banned
	// gate in sessionMiddleware + chatRequireSession).
	banned := seedAccount(t, pool, accountSeed{Username: "atbn" + suffix, Password: "attr banned pass 123", Realm: "external"})
	attrCleanup(t, pool, banned)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET status='banned' WHERE id=$1::text::uuid`, banned); err != nil {
		t.Fatalf("ban account: %v", err)
	}
	bannedToken := chatBearerFor(t, pool, banned)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_sessions WHERE account_id = $1::text::uuid`, banned)
	})
	// Also try a cookie session row? banned accounts cannot log in; simulate
	// with the chat Bearer only.
	res := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", map[string]string{"Authorization": "Bearer " + bannedToken})
	if res.status != http.StatusUnauthorized && res.status != http.StatusForbidden {
		t.Errorf("banned chat Bearer status = %d, want 401/403 (body %s)", res.status, res.body)
	}

	// mustChangePassword account: chat Bearer -> 403 E_PASSWORD_CHANGE_REQUIRED.
	must := seedAccount(t, pool, accountSeed{Username: "atm" + suffix, Password: "attr must pass 123", Realm: "external", MustChangePassword: true})
	attrCleanup(t, pool, must)
	mustToken := chatBearerFor(t, pool, must)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_sessions WHERE account_id = $1::text::uuid`, must)
	})
	res2 := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", map[string]string{"Authorization": "Bearer " + mustToken})
	if res2.status != http.StatusForbidden || stringField(t, decode(t, res2.body), "code") != "E_PASSWORD_CHANGE_REQUIRED" {
		t.Errorf("mustChange chat Bearer status = %d (body %s), want 403 E_PASSWORD_CHANGE_REQUIRED", res2.status, res2.body)
	}
}

// ---------------------------------------------------------------------------
// hive-audience cookie rejected on /api/me/attributes (accounts-only surface)
// ---------------------------------------------------------------------------

func TestAccountAttributesHiveAudienceCookieRejected(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	pass := "attr admin pass 123"
	adminName := "atad" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: pass, Realm: "internal"})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role='admin' WHERE id=$1::text::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	attrCleanup(t, pool, adminID)
	// loginOK promotes an internal admin session to audience=hive (mirrors SSO).
	adminEnv := attrsEnv(t, pool)
	loginOK(t, adminEnv, adminName, pass)

	res := adminEnv.do(t, http.MethodGet, "/api/me/attributes", "", nil)
	if res.status != http.StatusForbidden || stringField(t, decode(t, res.body), "code") != "E_FORBIDDEN" {
		t.Errorf("hive-audience cookie on /api/me/attributes = %d (body %s), want 403 E_FORBIDDEN", res.status, res.body)
	}
}

// ---------------------------------------------------------------------------
// key allowlist + trade_password shape validation
// ---------------------------------------------------------------------------

func TestAccountAttributesValidationRejectsInvalidShape(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	pass := "attr val pass 123"
	user := seedAccount(t, pool, accountSeed{Username: "atv" + suffix, Password: pass, Realm: "external"})
	other := seedAccount(t, pool, accountSeed{Username: "atw" + suffix, Password: pass, Realm: "external"})
	attrCleanup(t, pool, user, other)
	otherEnv := attrsEnv(t, pool)
	loginOK(t, otherEnv, "atw"+suffix, pass)

	envA := attrsEnv(t, pool)
	loginOK(t, envA, "atv"+suffix, pass)

	// Unallowlisted key -> 400 E_VALIDATION, nothing stored.
	for _, key := range []string{"avatar", "nickname", "TRADE_PASSWORD", "trade-password", "foo"} {
		res := envA.do(t, http.MethodPut, "/api/me/attributes/"+key,
			mustJSON(t, map[string]any{"value": `{"a":1}`}), nil)
		if res.status != http.StatusBadRequest || stringField(t, decode(t, res.body), "code") != "E_VALIDATION" {
			t.Errorf("PUT key %q = %d (body %s), want 400 E_VALIDATION", key, res.status, res.body)
		}
	}
	validHash := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	validSalt := "fde2e-trade-verifier-v1:" + user
	// Shape failures; none may be stored.
	cases := []struct {
		name  string
		value string
	}{
		{"not object", `"just a string"`},
		{"null", `null`},
		{"missing v", `{"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"wrong v", `{"v":2,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"wrong alg", `{"v":1,"alg":"PBKDF2-HMAC-SHA1","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"iterations too low", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":99999,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"iterations too high", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":2000001,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"iterations float", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000.5,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"iterations string", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":"600000","salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"iterations exponent", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":6e5,"salt":"` + validSalt + `","hash":"` + validHash + `"}`},
		{"salt other account", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"fde2e-trade-verifier-v1:` + other + `","hash":"` + validHash + `"}`},
		{"salt prefix only", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"fde2e-trade-verifier-v1:","hash":"` + validHash + `"}`},
		{"hash too short", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash[:42] + `"}`},
		{"hash padded", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `="}`},
		{"hash non-url", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + strings.Repeat("+", 43) + `"}`},
		{"hash decodes != 32", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + base64.RawURLEncoding.EncodeToString(make([]byte, 31)) + `"}`},
		{"unknown member", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `","extra":1}`},
		{"oversized", `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"` + validSalt + `","hash":"` + validHash + `","pad":"` + strings.Repeat("a", 5000) + `"}`},
	}
	for _, tc := range cases {
		res := envA.do(t, http.MethodPut, "/api/me/attributes/trade_password",
			`{"value":`+tc.value+`}`, nil)
		if res.status != http.StatusBadRequest || stringField(t, decode(t, res.body), "code") != "E_VALIDATION" {
			t.Errorf("%s: status = %d (body %s), want 400 E_VALIDATION", tc.name, res.status, res.body)
		}
		body := decode(t, res.body)
		if tech, _ := body["technical"].(map[string]any); tech != nil {
			details, _ := tech["details"].([]any)
			if len(details) == 0 {
				t.Errorf("%s: 400 body missing technical.details location: %s", tc.name, res.body)
			}
		} else {
			t.Errorf("%s: 400 body missing technical.details: %s", tc.name, res.body)
		}
		// Nothing stored after any rejected PUT.
		if res := envA.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil); res.status != http.StatusNotFound {
			t.Errorf("%s: rejected PUT stored a value (GET = %d %s)", tc.name, res.status, res.body)
		}
	}

	// Missing value field -> 400.
	if res := envA.do(t, http.MethodPut, "/api/me/attributes/trade_password", `{}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("missing value status = %d, want 400", res.status)
	}
	// DELETE unallowlisted key -> 400.
	if res := envA.do(t, http.MethodDelete, "/api/me/attributes/avatar", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("DELETE unallowlisted key status = %d, want 400", res.status)
	}
	// Invalid iteration bounds accepted at edges (100000 / 2000000) for the
	// caller's own salt: proves the range is inclusive.
	for _, iters := range []int{100000, 2000000} {
		v := validTradeVerifier(user, iters)
		res := envA.do(t, http.MethodPut, "/api/me/attributes/trade_password",
			mustJSON(t, map[string]any{"value": json.RawMessage(v)}), nil)
		if res.status != http.StatusOK {
			t.Errorf("boundary iterations %d status = %d (body %s), want 200", iters, res.status, res.body)
		}
	}
}

// ---------------------------------------------------------------------------
// CORS / origin guard for chat.fde2e.com on /api/me/attributes
// ---------------------------------------------------------------------------

func TestAccountAttributesCORSAndOriginGuard(t *testing.T) {
	pool := requireDatabase(t)
	env := attrsEnv(t, pool)

	// Preflight OPTIONS from chat origin -> 204 with CORS headers.
	for _, path := range []string{"/api/me/attributes", "/api/me/attributes/trade_password"} {
		pre := env.doAnon(t, http.MethodOptions, path, "", map[string]string{
			"Origin":                         "https://chat.fde2e.com",
			"Access-Control-Request-Method":  "PUT",
			"Access-Control-Request-Headers": "authorization, content-type",
		})
		if pre.status != http.StatusNoContent {
			t.Fatalf("%s preflight status = %d, want 204", path, pre.status)
		}
		if got := pre.header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
			t.Errorf("%s preflight ACAO = %q", path, got)
		}
		if got := pre.header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "PUT") || !strings.Contains(got, "DELETE") || !strings.Contains(got, "GET") {
			t.Errorf("%s preflight methods = %q", path, got)
		}
		if got := pre.header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") || !strings.Contains(got, "Content-Type") {
			t.Errorf("%s preflight allow headers = %q", path, got)
		}
		if !strings.Contains(strings.Join(pre.header.Values("Vary"), ","), "Origin") {
			t.Errorf("%s Vary = %v, want Origin", path, pre.header.Values("Vary"))
		}
	}
	// Foreign origin preflight: no ACAO.
	foreign := env.doAnon(t, http.MethodOptions, "/api/me/attributes", "", map[string]string{
		"Origin":                        "https://evil.example",
		"Access-Control-Request-Method": "PUT",
	})
	if foreign.status != http.StatusNoContent || foreign.header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("foreign preflight = %d ACAO=%q", foreign.status, foreign.header.Get("Access-Control-Allow-Origin"))
	}
	// State-changing PUT with a foreign Origin is rejected by originGuard 403
	// E_ORIGIN_FORBIDDEN (before auth), while chat origin reaches auth (401
	// session, not 403 origin).
	evilPut := env.doAnon(t, http.MethodPut, "/api/me/attributes/trade_password", `{"value":{}}`,
		map[string]string{"Origin": "https://evil.example"})
	if evilPut.status != http.StatusForbidden || stringField(t, decode(t, evilPut.body), "code") != "E_ORIGIN_FORBIDDEN" {
		t.Errorf("evil-origin PUT = %d (body %s), want 403 E_ORIGIN_FORBIDDEN", evilPut.status, evilPut.body)
	}
	chatPut := env.doAnon(t, http.MethodPut, "/api/me/attributes/trade_password", `{"value":{}}`,
		map[string]string{"Origin": "https://chat.fde2e.com"})
	if chatPut.status != http.StatusUnauthorized {
		t.Errorf("chat-origin anonymous PUT = %d (body %s), want 401 (origin allowed, auth required)", chatPut.status, chatPut.body)
	}
}

// TestAccountAttributesRejectsMachineCredentials proves PAT/CLI machine
// credentials cannot read or write account attributes: account attributes are a
// browser-only surface (trade_password verifier). All four ops answer 403
// E_FORBIDDEN, even with a token carrying the full scope whitelist and even
// with issued_via=cli.
func TestAccountAttributesRejectsMachineCredentials(t *testing.T) {
	pool := requireDatabase(t)
	env := attrsEnv(t, pool)
	suffix := randomSuffix(t)
	pass := "attr pat pass 123"
	user := seedAccount(t, pool, accountSeed{Username: "atpat" + suffix, Password: pass, Realm: "external"})
	attrCleanup(t, pool, user)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE account_id = $1::text::uuid`, user)
	})
	// Seed a PAT with the widest scope list (every known scope) and cli issuance.
	patToken := "hvt_pat_" + suffix
	scopes := "{tokens:read,tokens:write,mail:read,mail:write,mail:send,models:read,models:write,dive:read,dive:write,tunnels:read,tunnels:write,tunnels:release,webrtc:read,webrtc:issue,tokenapi:read,tokenapi:write,tokenapi:reveal,audit:read,chat.basic}"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'attr pat', $2, $3, $4::text[], 'cli')`,
		user, "hvt_pat_"+suffix[:4], session.HashToken(patToken), scopes); err != nil {
		t.Fatalf("insert api token: %v", err)
	}
	patHeaders := map[string]string{"Authorization": "Bearer " + patToken}
	validVerifier := validTradeVerifier(user, 600000)

	// Seed a value via cookie first so GET would otherwise return 200, proving
	// the PAT rejection is the auth gate, not a missing row.
	// External account gate for chat Bearer: grant chat.basic so the chat
	// session passes chatRequireSession when we check the chat-Bearer path last.
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::text::uuid, 'chat.basic', 'template') ON CONFLICT DO NOTHING`, user); err != nil {
		t.Fatalf("grant chat.basic: %v", err)
	}
	envA := attrsEnv(t, pool)
	loginOK(t, envA, "atpat"+suffix, pass)
	if res := envA.do(t, http.MethodPut, "/api/me/attributes/trade_password",
		mustJSON(t, map[string]any{"value": json.RawMessage(validVerifier)}), nil); res.status != http.StatusOK {
		t.Fatalf("seed PUT status = %d (body %s)", res.status, res.body)
	}

	// All four operations with a PAT -> 403 E_FORBIDDEN.
	ops := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"list", http.MethodGet, "/api/me/attributes", ""},
		{"get", http.MethodGet, "/api/me/attributes/trade_password", ""},
		{"put", http.MethodPut, "/api/me/attributes/trade_password", mustJSON(t, map[string]any{"value": json.RawMessage(validVerifier)})},
		{"delete", http.MethodDelete, "/api/me/attributes/trade_password", ""},
	}
	for _, op := range ops {
		res := env.doAnon(t, op.method, op.path, op.body, patHeaders)
		if res.status != http.StatusForbidden || stringField(t, decode(t, res.body), "code") != "E_FORBIDDEN" {
			t.Errorf("PAT %s = %d (body %s), want 403 E_FORBIDDEN", op.name, res.status, res.body)
		}
	}
	// The seeded value is still intact after the PAT attempts (no delete/PUT).
	get := envA.do(t, http.MethodGet, "/api/me/attributes/trade_password", "", nil)
	if get.status != http.StatusOK {
		t.Errorf("cookie GET after PAT attempts = %d (body %s), want 200", get.status, get.body)
	}
	// Account-scoped PAT via x-api-key is also refused.
	apiKeyRes := env.doAnon(t, http.MethodGet, "/api/me/attributes", "", map[string]string{"x-api-key": patToken})
	if apiKeyRes.status != http.StatusForbidden {
		t.Errorf("x-api-key PAT GET = %d (body %s), want 403", apiKeyRes.status, apiKeyRes.body)
	}

	// A chat Bearer for the SAME account still works (browser chat session is
	// allowed; only machine credentials are refused).
	chatToken := chatBearerFor(t, pool, user)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_sessions WHERE account_id = $1::text::uuid`, user)
	})
	if res := env.doAnon(t, http.MethodGet, "/api/me/attributes/trade_password", "",
		map[string]string{"Authorization": "Bearer " + chatToken}); res.status != http.StatusOK {
		t.Errorf("chat Bearer GET with PAT present = %d (body %s), want 200", res.status, res.body)
	}
}
