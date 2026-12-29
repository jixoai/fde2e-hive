package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	serveroidc "github.com/jixoai/fde2e-hive/server/internal/oidc"
)

var (
	chatOIDCKeysOnce sync.Once
	chatOIDCKeys     *serveroidc.KeySet
)

// testChatOIDCProvider builds a provider against the pool without serving
// HTTP. Test envs that only need provider.Crypto / token validation use it so
// the chat exchange endpoint has a real OIDC provider enabled.
func testChatOIDCProvider(t *testing.T, pool *pgxpool.Pool) *serveroidc.Provider {
	t.Helper()
	var keysErr error
	chatOIDCKeysOnce.Do(func() {
		chatOIDCKeys, keysErr = serveroidc.NewEphemeralKey()
	})
	if keysErr != nil {
		t.Fatalf("ephemeral oidc key: %v", keysErr)
	}
	cryptoKey, _, err := serveroidc.TokenCipherKey("", "test-auth-secret-material")
	if err != nil {
		t.Fatalf("token cipher key: %v", err)
	}
	store := serveroidc.NewStore(pool, chatOIDCKeys, oidcTestLogger{})
	provider, err := serveroidc.NewProvider(serveroidc.Config{
		Issuer:      "http://oidc.test.invalid",
		Insecure:    true,
		Keys:        chatOIDCKeys,
		CryptoKey:   cryptoKey,
		CryptoKeyID: "test",
		Storage:     store,
		Runner:      oidcTxRunner{pool: pool},
		Logger:      oidcTestLogger{},
	})
	if err != nil {
		t.Fatalf("build oidc provider: %v", err)
	}
	return provider
}

type chatOIDCTokenOptions struct {
	ClientID  string
	Scopes    []string
	ExpiresAt time.Time
	Revoked   bool
}

// mintChatOIDCAccessToken inserts a real oidc_access_tokens row (default
// client chat-web, scopes openid+profile, 10 minutes ahead) and returns the
// opaque access token string encrypted by the provider crypto.
func mintChatOIDCAccessToken(t *testing.T, pool *pgxpool.Pool, provider *serveroidc.Provider, accountID string, opts *chatOIDCTokenOptions) string {
	t.Helper()
	params := sqlcgen.InsertOIDCAccessTokenParams{
		ClientID:  "chat-web",
		AccountID: accountID,
		Scopes:    []string{"openid", "profile"},
		Issuer:    provider.Issuer(),
	}
	if opts != nil {
		if opts.ClientID != "" {
			params.ClientID = opts.ClientID
		}
		if len(opts.Scopes) > 0 {
			params.Scopes = opts.Scopes
		}
	}
	expires := time.Now().Add(10 * time.Minute)
	if opts != nil && !opts.ExpiresAt.IsZero() {
		expires = opts.ExpiresAt
	}
	// expires_at is a timestamptz; the generated param is pgtype.Timestamptz.
	params.ExpiresAt.Valid = true
	params.ExpiresAt.Time = expires
	q := sqlcgen.New(pool)
	row, err := q.InsertOIDCAccessToken(context.Background(), params)
	if err != nil {
		t.Fatalf("insert oidc access token: %v", err)
	}
	if opts != nil && opts.Revoked {
		if _, err := q.RevokeOIDCAccessToken(context.Background(), sqlcgen.RevokeOIDCAccessTokenParams{
			ID: row.ID, Reason: "test",
		}); err != nil {
			t.Fatalf("revoke oidc access token: %v", err)
		}
	}
	sealed, err := provider.Crypto().Encrypt(row.ID + ":" + accountID)
	if err != nil {
		t.Fatalf("encrypt oidc access token: %v", err)
	}
	return sealed
}

func chatExchangeRequest(t *testing.T, env *testEnv, accessToken string, headers map[string]string) httpResult {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + accessToken}
	for k, v := range headers {
		h[k] = v
	}
	return env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, h)
}

// chatLoginForAccount mints a chat-web OIDC access token for the account and
// exchanges it for a chat Bearer session (the real chat-web flow, minus the
// browser form posts).
func chatLoginForAccount(t *testing.T, env *testEnv, accountID string) string {
	t.Helper()
	if env.oidc == nil {
		t.Fatalf("env has no OIDC provider; use magpieEnv/searchEnv/chatenv with OIDC")
	}
	access := mintChatOIDCAccessToken(t, env.pool, env.oidc, accountID, nil)
	res := chatExchangeRequest(t, env, access, nil)
	if res.status != http.StatusOK {
		t.Fatalf("chat oidc exchange status = %d (body %s)", res.status, res.body)
	}
	token, _ := decode(t, res.body)["token"].(string)
	if token == "" {
		t.Fatal("chat oidc exchange returned empty token")
	}
	return token
}

func TestChatOIDCExchangeContract(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	userName := "exch" + suffix
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: "exchange password 123"})

	access := mintChatOIDCAccessToken(t, pool, env.oidc, userID, nil)
	res := chatExchangeRequest(t, env, access, map[string]string{"Origin": "https://chat.fde2e.com"})
	if res.status != http.StatusOK {
		t.Fatalf("exchange status = %d (body %s)", res.status, res.body)
	}
	if got := res.header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
		t.Errorf("exchange ACAO = %q", got)
	}
	if strings.Contains(res.header.Get("Set-Cookie"), "hive_session") {
		t.Error("exchange must not issue a Hive session cookie")
	}
	body := decode(t, res.body)
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatal("exchange returned empty token")
	}
	if body["expiresAt"] == "" || body["expiresAt"] == nil {
		t.Errorf("exchange expiresAt missing: %v", body)
	}
	acc, _ := body["account"].(map[string]any)
	if acc["id"] != userID || acc["username"] != userName || acc["displayName"] != userName {
		t.Errorf("exchange account = %v", acc)
	}
	// The chat Bearer works on /api/chat/auth/me and not on /api/auth/me.
	me := env.doAnon(t, http.MethodGet, "/api/chat/auth/me", "", map[string]string{"Authorization": "Bearer " + token})
	if me.status != http.StatusOK || decode(t, me.body)["account"].(map[string]any)["id"] != userID {
		t.Fatalf("chat me status = %d body = %s", me.status, me.body)
	}
	if console := env.doAnon(t, http.MethodGet, "/api/auth/me", "", map[string]string{"Authorization": "Bearer " + token}); console.status != http.StatusUnauthorized {
		t.Errorf("chat token reached /api/auth/me: %d", console.status)
	}
	// The chat session row is persisted with 30d TTL.
	var ttlHours float64
	if err := pool.QueryRow(context.Background(), `
		SELECT EXTRACT(EPOCH FROM (expires_at - now())) / 3600
		FROM chat_sessions WHERE account_id = $1::uuid ORDER BY created_at DESC LIMIT 1`, userID).Scan(&ttlHours); err != nil {
		t.Fatalf("load chat session: %v", err)
	}
	if ttlHours < 29*24 || ttlHours > 31*24 {
		t.Errorf("chat session ttl = %.1f hours, want ~30 days", ttlHours)
	}
	// Audit: chat.login.ok with via=oidc + clientId=chat-web.
	var meta string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		WHERE event_type = 'chat.login.ok' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, userID).Scan(&meta); err != nil {
		t.Fatalf("load chat.login.ok audit: %v", err)
	}
	if !strings.Contains(meta, `"via": "oidc"`) && !strings.Contains(meta, `"via":"oidc"`) {
		t.Errorf("chat.login.ok meta = %s, want via=oidc", meta)
	}
	if !strings.Contains(meta, "chat-web") {
		t.Errorf("chat.login.ok meta = %s, want clientId chat-web", meta)
	}
	// The exchange is replayable for the same live OIDC token (the chat client
	// may restore its session), and never leaks the OIDC token into the body.
	again := chatExchangeRequest(t, env, access, nil)
	if again.status != http.StatusOK {
		t.Errorf("repeat exchange status = %d (body %s)", again.status, again.body)
	}
	if strings.Contains(string(again.body), access) {
		t.Error("exchange response echoed the OIDC access token")
	}
}

func TestChatOIDCExchangeRejections(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	userID := seedAccount(t, pool, accountSeed{Username: "rej" + suffix, Password: "reject password 123"})
	otherClient := seedOIDCClient(t, pool, "public", "https://other.example/cb")

	// Unknown / malformed tokens.
	for name, bearer := range map[string]string{
		"garbage":   "not-a-real-token",
		"empty-ish": "x",
	} {
		res := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{"Authorization": "Bearer " + bearer})
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401 (body %s)", name, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_INVALID_CREDENTIALS" {
			t.Errorf("%s code = %v, want E_INVALID_CREDENTIALS", name, code)
		}
	}
	// Missing Authorization header.
	res := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Errorf("missing bearer status = %d, want 401", res.status)
	}
	// The per-IP exchange budget is shared by all requests in this env, so the
	// remaining assertions each use a fresh handler (own limiter, same DB).
	// A token that decrypts but carries a non-UUID token id must be a uniform
	// 401 (not a 5xx from the ::uuid cast) and write chat.login.fail.
	malformedEnv := magpieEnv(t, pool)
	badPayload, encErr := malformedEnv.oidc.Crypto().Encrypt("not-a-uuid:not-a-uuid")
	if encErr != nil {
		t.Fatalf("encrypt malformed payload: %v", encErr)
	}
	malformed := chatExchangeRequest(t, malformedEnv, badPayload, nil)
	if malformed.status != http.StatusUnauthorized || decode(t, malformed.body)["code"] != "E_INVALID_CREDENTIALS" {
		t.Errorf("malformed decrypted payload status = %d body = %s, want uniform 401", malformed.status, malformed.body)
	}
	var malformedReason string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta->>'reason' FROM audit_events
		WHERE event_type = 'chat.login.fail' AND account_id IS NULL
		ORDER BY created_at DESC LIMIT 1`).Scan(&malformedReason); err != nil {
		t.Fatalf("load malformed token failure audit: %v", err)
	}
	if malformedReason != "invalid_token" {
		t.Errorf("malformed token failure reason = %q, want invalid_token", malformedReason)
	}

	// Wrong client, revoked, expired, missing openid scope.
	cases := []struct {
		name string
		opts *chatOIDCTokenOptions
		want string
	}{
		{"client_mismatch", &chatOIDCTokenOptions{ClientID: otherClient.ClientID}, "client_mismatch"},
		{"revoked", &chatOIDCTokenOptions{Revoked: true}, "revoked"},
		{"expired", &chatOIDCTokenOptions{ExpiresAt: time.Now().Add(-time.Minute)}, "expired"},
		{"invalid_scope", &chatOIDCTokenOptions{Scopes: []string{"profile"}}, "invalid_scope"},
	}
	for _, tc := range cases {
		access := mintChatOIDCAccessToken(t, pool, env.oidc, userID, tc.opts)
		res := chatExchangeRequest(t, env, access, nil)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401 (body %s)", tc.name, res.status, res.body)
		}
		var reason string
		if err := pool.QueryRow(context.Background(), `
			SELECT meta->>'reason' FROM audit_events
			WHERE event_type = 'chat.login.fail' AND account_id = $1::uuid
			ORDER BY created_at DESC LIMIT 1`, userID).Scan(&reason); err != nil {
			t.Fatalf("%s load failure audit: %v", tc.name, err)
		}
		if reason != tc.want {
			t.Errorf("%s failure reason = %q, want %q", tc.name, reason, tc.want)
		}
		if strings.Contains(string(res.body), tc.want) {
			t.Errorf("%s response leaked the failure reason: %s", tc.name, res.body)
		}
		// A rejected token never creates a chat session.
		if n := countRows(t, pool, `
			SELECT count(*) FROM chat_sessions
			WHERE account_id = $1::uuid AND revoked_at IS NULL`, userID); n != 0 {
			t.Errorf("%s created %d chat sessions, want 0", tc.name, n)
		}
	}

	// Banned account and mustChangePassword account are rejected uniformly.
	bannedID := seedAccount(t, pool, accountSeed{Username: "ban" + suffix, Password: "banned password 123", Status: "banned"})
	bannedAccess := mintChatOIDCAccessToken(t, pool, env.oidc, bannedID, nil)
	if res := chatExchangeRequest(t, env, bannedAccess, nil); res.status != http.StatusUnauthorized {
		t.Errorf("banned exchange status = %d, want 401 (body %s)", res.status, res.body)
	}
	mcpID := seedAccount(t, pool, accountSeed{Username: "mcp" + suffix, Password: "must change password 123", MustChangePassword: true})
	mcpAccess := mintChatOIDCAccessToken(t, pool, env.oidc, mcpID, nil)
	if res := chatExchangeRequest(t, env, mcpAccess, nil); res.status != http.StatusUnauthorized {
		t.Errorf("must-change exchange status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Disabled chat-web client stops exchanging live tokens: disable, assert
	// 401 + client_disabled audit, then restore so later cases see an enabled
	// client. A fresh env keeps this outside the rejection cases' rate budget.
	disabledEnv := magpieEnv(t, pool)
	disabledAccess := mintChatOIDCAccessToken(t, pool, disabledEnv.oidc, userID, nil)
	if _, err := pool.Exec(context.Background(), `UPDATE oidc_clients SET disabled = true WHERE client_id = 'chat-web'`); err != nil {
		t.Fatalf("disable chat-web client: %v", err)
	}
	disabledClient := chatExchangeRequest(t, disabledEnv, disabledAccess, nil)
	if disabledClient.status != http.StatusUnauthorized {
		t.Errorf("disabled client exchange status = %d, want 401 (body %s)", disabledClient.status, disabledClient.body)
	}
	var disabledReason string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta->>'reason' FROM audit_events
		WHERE event_type = 'chat.login.fail' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, userID).Scan(&disabledReason); err != nil {
		t.Fatalf("load disabled client audit: %v", err)
	}
	if disabledReason != "client_disabled" {
		t.Errorf("disabled client failure reason = %q, want client_disabled", disabledReason)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE oidc_clients SET disabled = false WHERE client_id = 'chat-web'`); err != nil {
		t.Fatalf("restore chat-web client: %v", err)
	}

	// OIDC provider disabled -> readable 503.
	plainEnv := newTestEnv(t, pool, nil)
	plainAccess := mintChatOIDCAccessToken(t, pool, env.oidc, userID, nil)
	disabled := plainEnv.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{"Authorization": "Bearer " + plainAccess})
	if disabled.status != http.StatusServiceUnavailable {
		t.Errorf("disabled OIDC status = %d, want 503 (body %s)", disabled.status, disabled.body)
	}
	if code := decode(t, disabled.body)["code"]; code != "E_UNAVAILABLE" {
		t.Errorf("disabled OIDC code = %v, want E_UNAVAILABLE", code)
	}
}

// TestChatOIDCCORSAndOriginGuard covers the cross-origin surface chat-web
// needs: /oauth/token, /oauth/userinfo, /oauth/revoke and the exchange path.
func TestChatOIDCCORSAndOriginGuard(t *testing.T) {
	pool := requireDatabase(t)
	env := magpieEnv(t, pool)
	userID := seedAccount(t, pool, accountSeed{Username: "cors" + randomSuffix(t), Password: "cors password 123"})
	_ = userID

	for _, path := range []string{"/oauth/token", "/oauth/userinfo", "/oauth/revoke", "/.well-known/openid-configuration"} {
		preflight := env.doAnon(t, http.MethodOptions, path, "", map[string]string{
			"Origin":                         "https://chat.fde2e.com",
			"Access-Control-Request-Method":  "POST",
			"Access-Control-Request-Headers": "content-type, authorization",
		})
		if preflight.status != http.StatusNoContent {
			t.Fatalf("%s preflight status = %d, want 204", path, preflight.status)
		}
		if got := preflight.header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
			t.Errorf("%s preflight ACAO = %q", path, got)
		}
		if got := preflight.header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") || !strings.Contains(got, "GET") {
			t.Errorf("%s preflight methods = %q", path, got)
		}
		if got := preflight.header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") {
			t.Errorf("%s preflight allow headers = %q", path, got)
		}
		if !strings.Contains(strings.Join(preflight.header.Values("Vary"), ","), "Origin") {
			t.Errorf("%s Vary = %v, want Origin", path, preflight.header.Values("Vary"))
		}
		// Foreign origin gets no ACAO.
		foreign := env.doAnon(t, http.MethodOptions, path, "", map[string]string{
			"Origin":                        "https://evil.example",
			"Access-Control-Request-Method": "POST",
		})
		if foreign.status != http.StatusNoContent {
			t.Errorf("%s foreign preflight status = %d, want 204", path, foreign.status)
		}
		if foreign.header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s foreign preflight ACAO = %q", path, foreign.header.Get("Access-Control-Allow-Origin"))
		}
	}
	// Even without an OIDC provider, preflight answers 204.
	plainEnv := newTestEnv(t, pool, nil)
	plainPreflight := plainEnv.doAnon(t, http.MethodOptions, "/oauth/token", "", map[string]string{
		"Origin":                        "https://chat.fde2e.com",
		"Access-Control-Request-Method": "POST",
	})
	if plainPreflight.status != http.StatusNoContent || plainPreflight.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("no-provider preflight = %d ACAO=%q", plainPreflight.status, plainPreflight.header.Get("Access-Control-Allow-Origin"))
	}

	// The origin guard lets chat origins POST to /oauth/token and rejects others.
	form := url.Values{
		"grant_type": {"authorization_code"},
		"code":       {"bogus"},
		"client_id":  {"chat-web"},
	}.Encode()
	reqWithOrigin := func(origin string) int {
		req, err := http.NewRequest(http.MethodPost, env.server.URL+"/oauth/token", strings.NewReader(form))
		if err != nil {
			t.Fatalf("build token request: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post token: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if status := reqWithOrigin("https://chat.fde2e.com"); status == http.StatusForbidden {
		t.Errorf("chat-origin POST /oauth/token was rejected by origin guard (%d)", status)
	}
	if status := reqWithOrigin("https://chat.fde2e.com"); status != http.StatusBadRequest && status != http.StatusUnauthorized {
		t.Errorf("chat-origin POST /oauth/token status = %d, want OAuth 400/401 (not 403)", status)
	}
	if status := reqWithOrigin("https://evil.example"); status != http.StatusForbidden {
		t.Errorf("evil-origin POST /oauth/token status = %d, want 403", status)
	}

	// Response CORS headers on /oauth/token from an allowlisted origin.
	req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/oauth/token", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://chat.fde2e.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post token: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
		t.Errorf("/oauth/token response ACAO = %q", got)
	}
	if !strings.Contains(fmt.Sprint(resp.Header.Values("Vary")), "Origin") {
		t.Errorf("/oauth/token Vary = %v", resp.Header.Values("Vary"))
	}
}

// TestChatWebOIDCFullFlow drives the exact contract chat.fde2e.com uses against
// the real seeded public client chat-web: PKCE authorize -> Hive login ->
// consent -> cross-origin token exchange -> chat Bearer exchange.
func TestChatWebOIDCFullFlow(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnvWithHTTP(t, pool, nil, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
	})
	suffix := randomSuffix(t)
	password := "chat web full flow 123"
	username := "chatweb" + suffix
	accountID := seedExternalChatAccount(t, pool, accountSeed{Username: username, Password: password})

	// The seeded public client exists with the exact chat redirect URIs.
	var kind string
	var redirects []string
	if err := pool.QueryRow(context.Background(), `
		SELECT kind, redirect_uris FROM oidc_clients WHERE client_id = 'chat-web'`).Scan(&kind, &redirects); err != nil {
		t.Fatalf("load seeded chat-web client: %v", err)
	}
	if kind != "public" {
		t.Fatalf("chat-web kind = %q, want public", kind)
	}
	foundRedirect := false
	for _, uri := range redirects {
		if uri == "https://chat.fde2e.com/" {
			foundRedirect = true
		}
	}
	if !foundRedirect {
		t.Fatalf("chat-web redirect_uris = %v, missing https://chat.fde2e.com/", redirects)
	}

	verifier := newTestVerifier(t)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", "chat-web")
	q.Set("redirect_uri", "https://chat.fde2e.com/")
	q.Set("scope", "openid profile")
	q.Set("state", "chat-state-"+suffix)
	q.Set("code_challenge", testS256(verifier))
	q.Set("code_challenge_method", "S256")
	authURL := env.issuer + "/oauth/authorize?" + q.Encode()

	// 1. Unauthenticated authorize redirects to the consent route (which the
	// SPA bounces through /login?next=...).
	unauth := env.doNoFollow(t, http.MethodGet, authURL, "")
	if unauth.status != http.StatusFound {
		t.Fatalf("unauth authorize status = %d, body %s", unauth.status, unauth.body)
	}
	requestID := parseRequestParam(t, unauth.header.Get("Location"))

	// 2. Login in user mode (default login mode for kind=user).
	if res := env.loginAs(t, username, password, "user"); res.status != http.StatusOK {
		t.Fatalf("user login status = %d body %s", res.status, res.body)
	}
	// 3. Consent approve.
	approve := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	if approve.status != http.StatusOK {
		t.Fatalf("consent status = %d body %s", approve.status, approve.body)
	}
	redirectURL := decode(t, approve.body)["redirectUrl"].(string)
	parsed, err := url.Parse(redirectURL)
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if parsed.Scheme+"://"+parsed.Host+parsed.Path != "https://chat.fde2e.com/" {
		t.Fatalf("redirect = %q, want https://chat.fde2e.com/", redirectURL)
	}
	code := parsed.Query().Get("code")
	if code == "" || parsed.Query().Get("state") != "chat-state-"+suffix {
		t.Fatalf("redirect query = %v", parsed.Query())
	}

	// 4. Cross-origin token exchange from the chat origin (no client secret).
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"https://chat.fde2e.com/"},
		"client_id":     {"chat-web"},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequest(http.MethodPost, env.server.URL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("build token request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://chat.fde2e.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("token request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://chat.fde2e.com" {
		t.Errorf("token ACAO = %q", got)
	}
	var tokenBody map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&tokenBody); err != nil {
		t.Fatalf("decode token body: %v", err)
	}
	accessToken, _ := tokenBody["access_token"].(string)
	if accessToken == "" {
		t.Fatalf("token body has no access_token: %v", tokenBody)
	}

	// 5. Exchange the OIDC access token for a chat Bearer session.
	exRes := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{
		"Authorization": "Bearer " + accessToken,
		"Origin":        "https://chat.fde2e.com",
	})
	if exRes.status != http.StatusOK {
		t.Fatalf("exchange status = %d body %s", exRes.status, exRes.body)
	}
	exBody := decode(t, exRes.body)
	chatToken, _ := exBody["token"].(string)
	if chatToken == "" {
		t.Fatal("exchange returned no chat token")
	}
	acc, _ := exBody["account"].(map[string]any)
	if acc["id"] != accountID || acc["username"] != username {
		t.Errorf("exchange account = %v", acc)
	}
	me := env.doAnon(t, http.MethodGet, "/api/chat/auth/me", "", map[string]string{"Authorization": "Bearer " + chatToken})
	if me.status != http.StatusOK {
		t.Errorf("chat me status = %d body %s", me.status, me.body)
	}
}

// TestChatOIDCExchangeRateLimited proves the anonymous exchange returns 429
// with Retry-After once the per-IP budget is exhausted instead of writing an
// unbounded stream of chat.login.fail audit rows.
func TestChatOIDCExchangeRateLimited(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	env := magpieEnv(t, pool)
	var limited *httpResult
	for i := 0; i < 40; i++ {
		res := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{"Authorization": "Bearer garbage"})
		if res.status == http.StatusTooManyRequests {
			rr := res
			limited = &rr
			break
		}
		if res.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401 until limited (body %s)", i, res.status, res.body)
		}
	}
	if limited == nil {
		t.Fatal("exchange never returned 429 after 40 anonymous attempts")
	}
	if code := decode(t, limited.body)["code"]; code != "E_RATE_LIMITED" {
		t.Errorf("rate-limited code = %v, want E_RATE_LIMITED", code)
	}
	if limited.header.Get("Retry-After") == "" {
		t.Error("rate-limited response missing Retry-After header")
	}
	if strings.Contains(string(limited.body), "E_INVALID_CREDENTIALS") {
		t.Errorf("rate-limited body = %s", limited.body)
	}
}
