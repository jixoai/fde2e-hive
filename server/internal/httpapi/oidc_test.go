package httpapi_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	serveroidc "github.com/jixoai/fde2e-hive/server/internal/oidc"
)

// oidcTestIssuer is the issuer the test provider publishes. It must equal the
// base URL go-oidc discovers from, so the harness rewrites the configured
// issuer after the listener is known.
type oidcEnv struct {
	*testEnv
	provider *serveroidc.Provider
	issuer   string
	keys     *serveroidc.KeySet
}

// newOIDCEnv starts a test server with the OIDC provider enabled. The issuer
// must equal the listener base URL, so the unstarted server's address is
// reserved first, the provider is built with that issuer, and only then does
// the server start serving the handler.
func newOIDCEnv(t *testing.T, pool *pgxpool.Pool) *oidcEnv {
	t.Helper()
	return newOIDCEnvWith(t, pool, nil)
}

func newOIDCEnvWith(t *testing.T, pool *pgxpool.Pool, mutate func(*serveroidc.Config)) *oidcEnv {
	t.Helper()
	return newOIDCEnvWithHTTP(t, pool, mutate, nil)
}

// newOIDCEnvWithHTTP additionally lets a test adjust the HTTP config (chat
// origins, auth secret, ...) before the handler is built.
func newOIDCEnvWithHTTP(t *testing.T, pool *pgxpool.Pool, mutate func(*serveroidc.Config), mutateHTTP func(*httpapi.Config)) *oidcEnv {
	t.Helper()
	keys, err := serveroidc.NewEphemeralKey()
	if err != nil {
		t.Fatalf("ephemeral key: %v", err)
	}
	cryptoKey, _, err := serveroidc.TokenCipherKey("", "test-auth-secret-material")
	if err != nil {
		t.Fatalf("token cipher key: %v", err)
	}

	unstarted := httptest.NewUnstartedServer(nil)
	issuer := "http://" + unstarted.Listener.Addr().String()

	store := serveroidc.NewStore(pool, keys, oidcTestLogger{})
	providerConfig := serveroidc.Config{
		Issuer:      issuer,
		Insecure:    true,
		Keys:        keys,
		CryptoKey:   cryptoKey,
		CryptoKeyID: "test",
		Storage:     store,
		Runner:      oidcTxRunner{pool: pool},
		Logger:      oidcTestLogger{},
	}
	if mutate != nil {
		mutate(&providerConfig)
	}
	provider, buildErr := serveroidc.NewProvider(providerConfig)
	if buildErr != nil {
		unstarted.Close()
		t.Fatalf("build provider: %v", buildErr)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := httpapi.Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		SessionTTL:        time.Hour,
		CookieSecure:      false,
		OIDC:              provider,
		ChatClientOrigins: []string{"https://chat.fde2e.com", "http://localhost:8090"},
	}
	if mutateHTTP != nil {
		mutateHTTP(&cfg)
	}
	unstarted.Config.Handler = httpapi.NewHandler(cfg, pool, logger)
	unstarted.Start()
	t.Cleanup(unstarted.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &oidcEnv{
		testEnv:  &testEnv{server: unstarted, client: &http.Client{Jar: jar, Timeout: 15 * time.Second}, pool: pool, oidc: provider},
		provider: provider,
		issuer:   issuer,
		keys:     keys,
	}
}

type oidcTestLogger struct{}

func (oidcTestLogger) Info(string, ...any)  {}
func (oidcTestLogger) Warn(string, ...any)  {}
func (oidcTestLogger) Error(string, ...any) {}
func (oidcTestLogger) Debug(string, ...any) {}

// oidcTxRunner mirrors db.WithTx for the test harness.
type oidcTxRunner struct{ pool *pgxpool.Pool }

func (r oidcTxRunner) WithTx(ctx context.Context, fn func(context.Context, *sqlcgen.Queries) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)
	if err := fn(ctx, q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ---------------------------------------------------------------------------
// client + PKCE helpers
// ---------------------------------------------------------------------------

type oidcTestClient struct {
	ClientID      string
	Secret        string
	RedirectURI   string
	Scopes        []string
	Kind          string
	PostLogoutURI string
	Verifier      string
	Challenge     string
}

func seedOIDCClient(t *testing.T, pool *pgxpool.Pool, kind, redirectURI string) oidcTestClient {
	t.Helper()
	suffix := randomSuffix(t)
	client := oidcTestClient{
		ClientID:    "test-" + suffix,
		RedirectURI: redirectURI,
		Scopes:      []string{"openid", "profile", "email", "offline_access"},
		Kind:        kind,
		Verifier:    newTestVerifier(t),
	}
	client.Challenge = testS256(client.Verifier)

	var secretHash *string
	if kind == "confidential" {
		secret := "secret-" + suffix
		h := testHash(secret)
		client.Secret = secret
		secretHash = &h
	}

	_, err := pool.Exec(context.Background(), `
		INSERT INTO oidc_clients (client_id, name, kind, redirect_uris, post_logout_redirect_uris,
		                          scopes, require_pkce, secret_hash)
		VALUES ($1, $1, $2, $3::text[], $4::text[], $5::text[], $6, $7)`,
		client.ClientID, kind,
		[]string{redirectURI},
		[]string{redirectURI + "/logged-out"},
		client.Scopes,
		true,
		secretHash,
	)
	if err != nil {
		t.Fatalf("seed oidc client: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM oidc_clients WHERE client_id = $1`, client.ClientID)
	})
	return client
}

func newTestVerifier(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("verifier random: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func testS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func testHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return fmt.Sprintf("%x", sum)
}

func authorizeURL(t *testing.T, issuer string, c oidcTestClient, state, nonce string) string {
	t.Helper()
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", c.ClientID)
	q.Set("redirect_uri", c.RedirectURI)
	q.Set("scope", strings.Join(c.Scopes, " "))
	q.Set("state", state)
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	q.Set("code_challenge", c.Challenge)
	q.Set("code_challenge_method", "S256")
	return issuer + "/oauth/authorize?" + q.Encode()
}

// ---------------------------------------------------------------------------
// Happy path (login → authorize → consent → code → token → userinfo →
// introspect → refresh → revoke → logout)
// ---------------------------------------------------------------------------

func TestOIDCPKCEFullFlow(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc flow password 123"
	username := "oidc" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)

	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")

	provider, err := oidc.NewProvider(context.Background(), env.issuer)
	if err != nil {
		t.Fatalf("discover provider: %v", err)
	}
	if provider.Endpoint().AuthURL != env.issuer+"/oauth/authorize" {
		t.Fatalf("auth endpoint = %q", provider.Endpoint().AuthURL)
	}

	// 1. Unauthenticated authorize redirects to the consent page, not an error.
	unauth := env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "state-1", "nonce-1"), "")
	if unauth.status != http.StatusFound {
		t.Fatalf("unauth authorize status = %d, body %s", unauth.status, unauth.body)
	}
	location := unauth.header.Get("Location")
	if !strings.Contains(location, "/oauth/authorize/consent?request=") {
		t.Fatalf("unauth authorize Location = %q, want the consent route", location)
	}
	requestID := parseRequestParam(t, location)

	// 2. Login binds the browser session.
	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login status = %d, body %s", res.status, res.body)
	}

	// 3. Consent API: view then approve.
	view := env.do(t, http.MethodGet, "/api/oauth/consent/"+requestID, "", nil)
	if view.status != http.StatusOK {
		t.Fatalf("consent view status = %d, body %s", view.status, view.body)
	}
	consent := decode(t, view.body)
	if consent["clientId"] != client.ClientID {
		t.Errorf("consent clientId = %v, want %s", consent["clientId"], client.ClientID)
	}
	scopes, _ := consent["scopes"].([]any)
	if len(scopes) != len(client.Scopes) {
		t.Errorf("consent scopes = %v, want %d entries", consent["scopes"], len(client.Scopes))
	}

	approve := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	if approve.status != http.StatusOK {
		t.Fatalf("consent approve status = %d, body %s", approve.status, approve.body)
	}
	redirectURL := decode(t, approve.body)["redirectUrl"].(string)
	parsedRedirect, err := url.Parse(redirectURL)
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if parsedRedirect.Scheme+"://"+parsedRedirect.Host+parsedRedirect.Path != client.RedirectURI {
		t.Fatalf("redirect target = %q, want %q", redirectURL, client.RedirectURI)
	}
	code := parsedRedirect.Query().Get("code")
	if code == "" {
		t.Fatalf("redirect has no code: %s", redirectURL)
	}
	if parsedRedirect.Query().Get("state") != "state-1" {
		t.Errorf("redirect state = %q, want state-1", parsedRedirect.Query().Get("state"))
	}

	// 4. Exchange the code (public client, PKCE only).
	tokenBody := exchangeCode(t, env.issuer, client, code, client.Verifier, true)
	accessToken := tokenBody["access_token"].(string)
	refreshToken := tokenBody["refresh_token"].(string)
	idToken := tokenBody["id_token"].(string)
	if tokenBody["token_type"] != "Bearer" {
		t.Errorf("token_type = %v, want Bearer", tokenBody["token_type"])
	}

	// 5. Verify the ID token signature, issuer, audience and claims.
	verifier := provider.Verifier(&oidc.Config{ClientID: client.ClientID})
	verified, err := verifier.Verify(context.Background(), idToken)
	if err != nil {
		t.Fatalf("verify ID token: %v", err)
	}
	var claims struct {
		Sub               string `json:"sub"`
		Email             string `json:"email"`
		EmailVerified     bool   `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		Nonce             string `json:"nonce"`
		AuthTime          int64  `json:"auth_time"`
	}
	if err := verified.Claims(&claims); err != nil {
		t.Fatalf("decode ID token claims: %v", err)
	}
	if claims.Sub != accountID {
		t.Errorf("sub = %q, want account id %q (never an email)", claims.Sub, accountID)
	}
	if claims.Nonce != "nonce-1" {
		t.Errorf("nonce = %q, want nonce-1", claims.Nonce)
	}
	if claims.AuthTime == 0 || time.Since(time.Unix(claims.AuthTime, 0)) > 5*time.Minute {
		t.Errorf("auth_time = %d, want the recent session login time", claims.AuthTime)
	}
	if claims.Email != username+"@fde2e.com" {
		t.Errorf("email = %q", claims.Email)
	}
	if !claims.EmailVerified {
		t.Error("email_verified = false for a verified primary email")
	}
	if claims.Name == "" || claims.PreferredUsername != username {
		t.Errorf("name/preferred_username = %q/%q", claims.Name, claims.PreferredUsername)
	}
	if verified.Subject != accountID {
		t.Errorf("verified subject = %q", verified.Subject)
	}

	// 6. Userinfo.
	userinfo := fetchUserinfo(t, env.issuer, accessToken)
	if userinfo["sub"] != accountID {
		t.Errorf("userinfo sub = %v", userinfo["sub"])
	}
	if userinfo["email"] != username+"@fde2e.com" {
		t.Errorf("userinfo email = %v", userinfo["email"])
	}

	// 7. Introspection (confidential-only endpoint): a public client cannot
	// introspect, so use a confidential client sharing the same account token?
	// No — tokens are bound to the issuing client. Assert the public client is
	// refused instead, then verify the access token row is active.
	introspect := postForm(t, env.issuer+"/oauth/introspect", url.Values{
		"token":      {accessToken},
		"client_id":  {client.ClientID},
		"token_type": {"access_token"},
	}, "", "")
	if introspect.status != http.StatusUnauthorized {
		t.Errorf("public client introspection status = %d, want 401", introspect.status)
	}
	var active bool
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) > 0 FROM oidc_access_tokens
		WHERE account_id = $1::uuid AND revoked_at IS NULL`, accountID).Scan(&active); err != nil {
		t.Fatalf("count access tokens: %v", err)
	}
	if !active {
		t.Fatal("no live access token row after exchange")
	}

	// 8. Refresh rotation.
	refresh := exchangeRefresh(t, env.issuer, client, refreshToken)
	newAccess := refresh["access_token"].(string)
	newRefresh := refresh["refresh_token"].(string)
	if newRefresh == refreshToken || newRefresh == "" {
		t.Fatalf("refresh token was not rotated (old=%q new=%q)", refreshToken, newRefresh)
	}

	// Old refresh token must now fail.
	replay := exchangeRefreshRaw(t, env.issuer, client, refreshToken, "")
	if replay.status != http.StatusBadRequest {
		t.Fatalf("replayed refresh status = %d, want 400 invalid_grant", replay.status)
	}
	if body := decode(t, replay.body); body["error"] != "invalid_grant" {
		t.Errorf("replayed refresh error = %v, want invalid_grant", body["error"])
	}

	// 9. Revoke the new access token, then userinfo must fail.
	revoke := postForm(t, env.issuer+"/oauth/revoke", url.Values{
		"token":           {newAccess},
		"token_type_hint": {"access_token"},
		"client_id":       {client.ClientID},
	}, "", "")
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoke.status, revoke.body)
	}
	afterRevoke := fetchUserinfoRaw(t, env.issuer, newAccess)
	if afterRevoke.status != http.StatusUnauthorized {
		t.Errorf("userinfo after revoke status = %d, want 401", afterRevoke.status)
	}

	// 10. Logout clears the session and redirects to the registered URI.
	logoutRes := env.doNoFollow(t, http.MethodGet,
		env.issuer+"/oauth/logout?client_id="+url.QueryEscape(client.ClientID)+"&post_logout_redirect_uri="+url.QueryEscape(client.RedirectURI+"/logged-out")+"&state=s", "")
	if logoutRes.status != http.StatusFound {
		t.Fatalf("logout status = %d, body %s", logoutRes.status, logoutRes.body)
	}
	if got := logoutRes.header.Get("Location"); !strings.HasPrefix(got, client.RedirectURI+"/logged-out") {
		t.Errorf("logout Location = %q", got)
	}
	if cookies := logoutRes.header.Values("Set-Cookie"); len(cookies) == 0 {
		t.Error("logout did not clear the session cookie")
	}
}

// ---------------------------------------------------------------------------
// Negative cases
// ---------------------------------------------------------------------------

func TestOIDCNegativeCases(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc negative password 123"
	username := "oidcn" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	confidential := seedOIDCClient(t, pool, "confidential", "https://echo.example.com/confidential")

	loginOK := func() {
		if res := env.login(t, username, password); res.status != http.StatusOK {
			t.Fatalf("login status = %d, body %s", res.status, res.body)
		}
	}
	loginOK()

	approve := func(requestID string) (string, url.Values) {
		res := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("approve status = %d, body %s", res.status, res.body)
		}
		raw := decode(t, res.body)["redirectUrl"].(string)
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse redirect: %v", err)
		}
		return parsed.Query().Get("code"), parsed.Query()
	}
	startAuthorize := func(c oidcTestClient, state string) string {
		// prompt=consent forces a consent ticket even when the account already
		// remembered the client (tests reuse clients across subtests).
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", c.ClientID)
		q.Set("redirect_uri", c.RedirectURI)
		q.Set("scope", strings.Join(c.Scopes, " "))
		q.Set("state", state)
		q.Set("prompt", "consent")
		q.Set("code_challenge", c.Challenge)
		q.Set("code_challenge_method", "S256")
		res := env.doNoFollow(t, http.MethodGet, env.issuer+"/oauth/authorize?"+q.Encode(), "")
		if res.status != http.StatusFound {
			t.Fatalf("authorize status = %d, body %s", res.status, res.body)
		}
		location := res.header.Get("Location")
		if !strings.Contains(location, "/oauth/authorize/consent") {
			t.Fatalf("authorize did not reach consent: %q", location)
		}
		return parseRequestParam(t, location)
	}

	t.Run("redirect uri mismatch", func(t *testing.T) {
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", client.ClientID)
		q.Set("redirect_uri", "https://evil.example.com/callback")
		q.Set("scope", "openid")
		q.Set("state", "s")
		q.Set("code_challenge", client.Challenge)
		q.Set("code_challenge_method", "S256")
		res := env.doNoFollow(t, http.MethodGet, env.issuer+"/oauth/authorize?"+q.Encode(), "")
		if res.status != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 (no redirect to an unregistered URI)", res.status)
		}
		if strings.Contains(res.header.Get("Location"), "evil.example.com") {
			t.Error("redirected to an unregistered URI")
		}
	})

	t.Run("code replay", func(t *testing.T) {
		requestID := startAuthorize(client, "replay-state")
		code, _ := approve(requestID)
		first := exchangeCode(t, env.issuer, client, code, client.Verifier, true)
		if first["access_token"] == nil {
			t.Fatal("first exchange returned no access token")
		}
		after := exchangeCodeRaw(t, env.issuer, client, code, client.Verifier)
		if after.status != http.StatusBadRequest {
			t.Errorf("replay status = %d, want 400", after.status)
		}
		if body := decode(t, after.body); body["error"] != "invalid_grant" {
			t.Errorf("replay error = %v, want invalid_grant", body["error"])
		}
	})

	t.Run("wrong verifier", func(t *testing.T) {
		requestID := startAuthorize(client, "verifier-state")
		code, _ := approve(requestID)
		res := exchangeCodeRaw(t, env.issuer, client, code, client.Verifier+"x")
		if res.status != http.StatusBadRequest {
			t.Errorf("wrong verifier status = %d, want 400", res.status)
		}
		// The library reports a failed PKCE check as invalid_grant; either that
		// or invalid_request is an acceptable client error, but never a 5xx.
		if body := decode(t, res.body); body["error"] != "invalid_grant" && body["error"] != "invalid_request" {
			t.Errorf("wrong verifier error = %v, want invalid_grant/invalid_request", body["error"])
		}
	})

	t.Run("missing pkce for public client", func(t *testing.T) {
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", client.ClientID)
		q.Set("redirect_uri", client.RedirectURI)
		q.Set("scope", "openid")
		q.Set("state", "s")
		res := env.doNoFollow(t, http.MethodGet, env.issuer+"/oauth/authorize?"+q.Encode(), "")
		if res.status != http.StatusFound {
			t.Fatalf("status = %d, want 302 error redirect", res.status)
		}
		loc, _ := url.Parse(res.header.Get("Location"))
		if loc.Query().Get("error") == "" {
			t.Errorf("authorize error redirect missing error: %s", res.header.Get("Location"))
		}
	})

	t.Run("unknown client", func(t *testing.T) {
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", "does-not-exist")
		q.Set("redirect_uri", client.RedirectURI)
		q.Set("scope", "openid")
		res := env.doNoFollow(t, http.MethodGet, env.issuer+"/oauth/authorize?"+q.Encode(), "")
		if res.status != http.StatusBadRequest {
			t.Errorf("unknown client status = %d, want 400", res.status)
		}
	})

	t.Run("client secret wrong", func(t *testing.T) {
		requestID := startAuthorize(confidential, "conf-state")
		code, _ := approve(requestID)
		res := exchangeCodeRawWithAuth(t, env.issuer, confidential, code, confidential.Verifier, "wrong-secret")
		if res.status != http.StatusUnauthorized {
			t.Errorf("wrong secret status = %d, want 401", res.status)
		}
		if body := decode(t, res.body); body["error"] != "invalid_client" {
			t.Errorf("wrong secret error = %v, want invalid_client", body["error"])
		}
	})

	t.Run("confidential client happy path uses basic auth", func(t *testing.T) {
		requestID := startAuthorize(confidential, "conf-ok")
		code, _ := approve(requestID)
		tokens := exchangeCode(t, env.issuer, confidential, code, confidential.Verifier, false)
		if tokens["access_token"] == nil {
			t.Fatal("confidential exchange returned no access token")
		}
		// Introspection requires an authenticated client; now it works.
		introspect := postForm(t, env.issuer+"/oauth/introspect", url.Values{
			"token":           {tokens["access_token"].(string)},
			"token_type_hint": {"access_token"},
		}, confidential.ClientID, confidential.Secret)
		if introspect.status != http.StatusOK {
			t.Fatalf("introspect status = %d, body %s", introspect.status, introspect.body)
		}
		body := decode(t, introspect.body)
		if body["active"] != true {
			t.Errorf("introspect active = %v, want true", body["active"])
		}
		if body["client_id"] != confidential.ClientID {
			t.Errorf("introspect client_id = %v", body["client_id"])
		}
		if body["sub"] != accountID {
			t.Errorf("introspect sub = %v, want %s", body["sub"], accountID)
		}
	})

	t.Run("deny consent", func(t *testing.T) {
		requestID := startAuthorize(client, "deny-state")
		res := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"deny"}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("deny status = %d, body %s", res.status, res.body)
		}
		redirect, err := url.Parse(decode(t, res.body)["redirectUrl"].(string))
		if err != nil {
			t.Fatalf("parse deny redirect: %v", err)
		}
		if redirect.Query().Get("error") != "access_denied" {
			t.Errorf("deny error = %q, want access_denied", redirect.Query().Get("error"))
		}
		if redirect.Query().Get("code") != "" {
			t.Error("deny response carried a code")
		}
		if redirect.Query().Get("state") != "deny-state" {
			t.Errorf("deny state = %q", redirect.Query().Get("state"))
		}
		// The ticket was not consumed: approving it later still works.
		code, _ := approve(requestID)
		if code == "" {
			t.Fatal("approve after deny returned no code")
		}
	})

	t.Run("prompt none without session", func(t *testing.T) {
		freshJar, _ := cookiejar.New(nil)
		fresh := &http.Client{Jar: freshJar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", client.ClientID)
		q.Set("redirect_uri", client.RedirectURI)
		q.Set("scope", "openid")
		q.Set("state", "none-state")
		q.Set("prompt", "none")
		q.Set("code_challenge", client.Challenge)
		q.Set("code_challenge_method", "S256")
		resp, err := fresh.Get(env.issuer + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatalf("prompt=none request: %v", err)
		}
		defer resp.Body.Close()
		location, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != http.StatusFound || location.Query().Get("error") != "login_required" {
			t.Errorf("prompt=none without session = %d %q, want login_required", resp.StatusCode, resp.Header.Get("Location"))
		}
	})
}

// TestOIDCBanRevokesTokens pins the revocation propagation requirement.
func TestOIDCBanRevokesTokens(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc ban password 123"
	username := "oidcb" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	admin := seedAccount(t, pool, accountSeed{Username: "admin" + randomSuffix(t), Password: "admin password 123", Status: "active"})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, admin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")

	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login: %d %s", res.status, res.body)
	}
	requestID := parseRequestParam(t, env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "ban-state", ""), "").header.Get("Location"))
	approveRes := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	redirectURL := decode(t, approveRes.body)["redirectUrl"].(string)
	parsed, _ := url.Parse(redirectURL)
	tokens := exchangeCode(t, env.issuer, client, parsed.Query().Get("code"), client.Verifier, true)
	access := tokens["access_token"].(string)
	refresh := tokens["refresh_token"].(string)

	// An admin session bans the account.
	env.client = &http.Client{Jar: mustJar(t), Timeout: 15 * time.Second}
	if res := env.login(t, usernameOf(t, pool, admin), "admin password 123"); res.status != http.StatusOK {
		t.Fatalf("admin login: %d %s", res.status, res.body)
	}
	promoteAdminSessionAudience(t, pool, usernameOf(t, pool, admin))
	ban := env.do(t, http.MethodPost, "/api/admin/accounts/"+accountID+"/ban", `{"reason":"oidc test"}`, nil)
	if ban.status != http.StatusOK {
		t.Fatalf("ban status = %d, body %s", ban.status, ban.body)
	}

	// Userinfo now fails and refresh is invalid_grant.
	if u := fetchUserinfoRaw(t, env.issuer, access); u.status != http.StatusUnauthorized {
		t.Errorf("userinfo after ban = %d, want 401", u.status)
	}
	if r := exchangeRefreshRaw(t, env.issuer, client, refresh, ""); r.status != http.StatusBadRequest {
		t.Errorf("refresh after ban = %d, want 400", r.status)
	}
	var revoked int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*)::int FROM oidc_refresh_tokens WHERE account_id=$1::uuid AND revoked_reason='account_banned'`,
		accountID).Scan(&revoked); err != nil {
		t.Fatalf("count revoked tokens: %v", err)
	}
	if revoked == 0 {
		t.Error("ban did not revoke the refresh token row")
	}
}

// TestOIDCConcurrentCodeExchangeSingleWinner pins single-use under concurrency.
func TestOIDCConcurrentCodeExchangeSingleWinner(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc race password 123"
	username := "oidcr" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login: %d %s", res.status, res.body)
	}
	requestID := parseRequestParam(t, env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "race-state", ""), "").header.Get("Location"))
	approveRes := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	parsed, _ := url.Parse(decode(t, approveRes.body)["redirectUrl"].(string))
	code := parsed.Query().Get("code")

	const workers = 8
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		success  int
		failures int
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := exchangeCodeRaw(t, env.issuer, client, code, client.Verifier)
			mu.Lock()
			defer mu.Unlock()
			if res.status == http.StatusOK {
				success++
			} else {
				failures++
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Errorf("concurrent code exchanges: %d succeeded, want exactly 1 (failures=%d)", success, failures)
	}
}

// TestOIDCConcurrentRefreshSingleWinner pins rotation single-winner semantics.
func TestOIDCConcurrentRefreshSingleWinner(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc refresh race 123"
	username := "oidcx" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login: %d %s", res.status, res.body)
	}
	requestID := parseRequestParam(t, env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "refresh-race", ""), "").header.Get("Location"))
	approveRes := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	parsed, _ := url.Parse(decode(t, approveRes.body)["redirectUrl"].(string))
	tokens := exchangeCode(t, env.issuer, client, parsed.Query().Get("code"), client.Verifier, true)
	refresh := tokens["refresh_token"].(string)

	const workers = 8
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := exchangeRefreshRaw(t, env.issuer, client, refresh, "")
			mu.Lock()
			defer mu.Unlock()
			if res.status == http.StatusOK {
				success++
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Errorf("concurrent refresh: %d succeeded, want exactly 1", success)
	}
}

// TestOIDCEmailRevocationPropagation pins that a disabled primary email stops
// new email claims and revokes refresh tokens.
func TestOIDCEmailRevocationPropagation(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc email password 123"
	username := "oidce" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	primary := seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")

	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login: %d %s", res.status, res.body)
	}
	requestID := parseRequestParam(t, env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "email-state", ""), "").header.Get("Location"))
	approveRes := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	parsed, _ := url.Parse(decode(t, approveRes.body)["redirectUrl"].(string))
	tokens := exchangeCode(t, env.issuer, client, parsed.Query().Get("code"), client.Verifier, true)

	// Disable the email identity.
	if _, err := pool.Exec(context.Background(),
		`UPDATE account_emails SET status='disabled', is_primary=false WHERE id=$1::uuid`, primary); err != nil {
		t.Fatalf("disable email: %v", err)
	}
	// A fresh authorization must not assert email claims. prompt=consent keeps
	// the browser leg identical even though consent was already remembered.
	consentURL := authorizeURL(t, env.issuer, client, "email-2", "") + "&prompt=consent"
	requestID = parseRequestParam(t, env.doNoFollow(t, http.MethodGet, consentURL, "").header.Get("Location"))
	approve2 := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	parsed2, _ := url.Parse(decode(t, approve2.body)["redirectUrl"].(string))
	tokens2 := exchangeCode(t, env.issuer, client, parsed2.Query().Get("code"), client.Verifier, true)
	idToken := tokens2["id_token"].(string)
	assertNoEmailClaim(t, env.issuer, client.ClientID, idToken)

	// The refresh token whose email identity changed is revoked on use.
	if r := exchangeRefreshRaw(t, env.issuer, client, tokens["refresh_token"].(string), ""); r.status != http.StatusBadRequest {
		t.Errorf("refresh after email change = %d, want 400 invalid_grant", r.status)
	}
}

// ---------------------------------------------------------------------------
// HTTP helpers
// ---------------------------------------------------------------------------

type rawResult struct {
	status int
	header http.Header
	body   []byte
}

func (e *testEnv) doNoFollow(t *testing.T, method, rawURL, body string) rawResult {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *e.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return rawResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func exchangeCode(t *testing.T, issuer string, c oidcTestClient, code, verifier string, public bool) map[string]any {
	t.Helper()
	res := exchangeCodeRawWithAuth(t, issuer, c, code, verifier, "")
	if res.status != http.StatusOK {
		t.Fatalf("token exchange status = %d, body %s", res.status, res.body)
	}
	return decode(t, res.body)
}

func exchangeCodeRaw(t *testing.T, issuer string, c oidcTestClient, code, verifier string) rawResult {
	t.Helper()
	return exchangeCodeRawWithAuth(t, issuer, c, code, verifier, "")
}

func exchangeCodeRawWithAuth(t *testing.T, issuer string, c oidcTestClient, code, verifier, overrideSecret string) rawResult {
	t.Helper()
	values := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.RedirectURI},
		"code_verifier": {verifier},
	}
	secret := c.Secret
	if overrideSecret != "" {
		secret = overrideSecret
	}
	if secret == "" {
		values.Set("client_id", c.ClientID)
	}
	return postForm(t, issuer+"/oauth/token", values, c.ClientID, secret)
}

func exchangeRefresh(t *testing.T, issuer string, c oidcTestClient, refresh string) map[string]any {
	t.Helper()
	res := exchangeRefreshRaw(t, issuer, c, refresh, "")
	if res.status != http.StatusOK {
		t.Fatalf("refresh status = %d, body %s", res.status, res.body)
	}
	return decode(t, res.body)
}

func exchangeRefreshRaw(t *testing.T, issuer string, c oidcTestClient, refresh, overrideSecret string) rawResult {
	t.Helper()
	values := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
	}
	secret := c.Secret
	if overrideSecret != "" {
		secret = overrideSecret
	}
	if secret == "" {
		values.Set("client_id", c.ClientID)
	}
	return postForm(t, issuer+"/oauth/token", values, c.ClientID, secret)
}

func postForm(t *testing.T, target string, values url.Values, clientID, clientSecret string) rawResult {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatalf("build form request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if clientID != "" && clientSecret != "" {
		req.SetBasicAuth(clientID, clientSecret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return rawResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func fetchUserinfo(t *testing.T, issuer, accessToken string) map[string]any {
	t.Helper()
	res := fetchUserinfoRaw(t, issuer, accessToken)
	if res.status != http.StatusOK {
		t.Fatalf("userinfo status = %d, body %s", res.status, res.body)
	}
	return decode(t, res.body)
}

func fetchUserinfoRaw(t *testing.T, issuer, accessToken string) rawResult {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, issuer+"/oauth/userinfo", nil)
	if err != nil {
		t.Fatalf("build userinfo request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET userinfo: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return rawResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func parseRequestParam(t *testing.T, location string) string {
	t.Helper()
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse location %q: %v", location, err)
	}
	requestID := parsed.Query().Get("request")
	if requestID == "" {
		t.Fatalf("location %q has no request parameter", location)
	}
	return requestID
}

// seedPrimaryEmail inserts an account email identity and returns its row id.
func seedPrimaryEmail(t *testing.T, pool *pgxpool.Pool, accountID, address string, verified bool) string {
	t.Helper()
	var id string
	var verifiedAt any
	if verified {
		verifiedAt = time.Now()
	}
	err := pool.QueryRow(context.Background(), `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, 'manual', true, $3)
		RETURNING id::text`, accountID, address, verifiedAt).Scan(&id)
	if err != nil {
		t.Fatalf("seed account email: %v", err)
	}
	return id
}

func assertNoEmailClaim(t *testing.T, issuer, clientID, rawIDToken string) {
	t.Helper()
	provider, err := oidc.NewProvider(context.Background(), issuer)
	if err != nil {
		t.Fatalf("discover provider: %v", err)
	}
	if _, err := provider.Verifier(&oidc.Config{ClientID: clientID}).Verify(context.Background(), rawIDToken); err != nil {
		t.Fatalf("verify ID token: %v", err)
	}
	// The token is valid but must not carry a stale email identity.
	parts := strings.Split(rawIDToken, ".")
	if len(parts) != 3 {
		t.Fatalf("id token is not a JWS compact string")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode id token payload: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("unmarshal id token claims: %v", err)
	}
	if _, ok := claims["email"]; ok {
		t.Errorf("id token still asserts email after the identity was disabled: %v", claims["email"])
	}
	if v, ok := claims["email_verified"]; ok && v == true {
		t.Error("id token asserts email_verified=true without an active email")
	}
}

func mustJar(t *testing.T) http.CookieJar {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return jar
}

func usernameOf(t *testing.T, pool *pgxpool.Pool, accountID string) string {
	t.Helper()
	var username string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id=$1::uuid`, accountID).Scan(&username); err != nil {
		t.Fatalf("load username: %v", err)
	}
	return username
}

// TestOIDCRejectsPKCEPlain pins that the OP only accepts S256 (discovery says
// so; plain would silently downgrade PKCE).
func TestOIDCRejectsPKCEPlain(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc plain password 123"
	username := "oidcp" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login: %d %s", res.status, res.body)
	}

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", client.ClientID)
	q.Set("redirect_uri", client.RedirectURI)
	q.Set("scope", "openid profile email")
	q.Set("state", "plain-state")
	q.Set("code_challenge", client.Verifier) // plain: challenge == verifier
	q.Set("code_challenge_method", "plain")
	res := env.doNoFollow(t, http.MethodGet, env.issuer+"/oauth/authorize?"+q.Encode(), "")
	if res.status != http.StatusFound {
		t.Fatalf("plain PKCE status = %d, body %s", res.status, res.body)
	}
	parsed, _ := url.Parse(res.header.Get("Location"))
	if parsed.Query().Get("error") != "invalid_request" {
		t.Errorf("plain PKCE error = %q, want invalid_request", parsed.Query().Get("error"))
	}
	if parsed.Query().Get("code") != "" {
		t.Error("plain PKCE minted a code")
	}
}

// TestOIDCRateLimitedEndpoints pins the task 3.6 budget: a token endpoint
// flood from one client+IP gets a 429 with Retry-After.
func TestOIDCRateLimitedEndpoints(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")

	// The default token budget is 120/min with burst 10; issue 20 bogus
	// exchanges and require at least one 429.
	sawLimited := false
	for i := 0; i < 40; i++ {
		res := exchangeCodeRaw(t, env.issuer, client, "bogus-code", client.Verifier)
		if res.status == http.StatusTooManyRequests {
			sawLimited = true
			if res.header.Get("Retry-After") == "" {
				t.Error("429 without Retry-After")
			}
			break
		}
	}
	if !sawLimited {
		t.Error("token endpoint never rate-limited a 40-request burst")
	}
}

func seedPAT(t *testing.T, pool *pgxpool.Pool, accountID, token string, scopes string) {
	t.Helper()
	seedPATWithIssuedVia(t, pool, accountID, token, scopes, "self_service")
}

// seedCLIPAT seeds a machine token with issued_via=cli, the issuance source
// admin console operations accept (mirrors a browser-approved CLI token).
func seedCLIPAT(t *testing.T, pool *pgxpool.Pool, accountID, token string, scopes string) {
	t.Helper()
	seedPATWithIssuedVia(t, pool, accountID, token, scopes, "cli")
}

func seedPATWithIssuedVia(t *testing.T, pool *pgxpool.Pool, accountID, token, scopes, issuedVia string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'oidc-test', 'hive_test', $2, $3::text[], $4::text)`,
		accountID, sha256HexOf(token), scopes, issuedVia); err != nil {
		t.Fatalf("seed PAT: %v", err)
	}
}

func TestOIDCConsentRejectsMachineCredentials(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	suffix := randomSuffix(t)
	username := "oidcpat" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "oidc pat password 123"})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")

	if res := env.login(t, username, "oidc pat password 123"); res.status != http.StatusOK {
		t.Fatalf("login status = %d", res.status)
	}
	auth := env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "state-pat", "nonce-pat"), "")
	if auth.status != http.StatusFound {
		t.Fatalf("authorize status = %d", auth.status)
	}
	requestID := parseRequestParam(t, auth.header.Get("Location"))

	token := "hive_pat_" + suffix
	seedPAT(t, pool, accountID, token, "{account:read}")

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		body := ""
		if method == http.MethodPost {
			body = `{"decision":"approve"}`
		}
		res := env.doAnon(t, method, "/api/oauth/consent/"+requestID, body,
			map[string]string{"Authorization": "Bearer " + token})
		if res.status != http.StatusForbidden {
			t.Fatalf("%s consent with PAT = %d, want 403 (body %s)", method, res.status, res.body)
		}
	}

	// The browser session can still approve.
	approve := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	if approve.status != http.StatusOK {
		t.Fatalf("browser approve status = %d, body %s", approve.status, approve.body)
	}
}

func TestOIDCClientScopeAllowlistEnforced(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	suffix := randomSuffix(t)
	username := "oidcscope" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "oidc scope password 123"})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if _, err := pool.Exec(context.Background(), `
		UPDATE oidc_clients SET scopes = '{openid}' WHERE client_id = $1`, client.ClientID); err != nil {
		t.Fatalf("narrow client scopes: %v", err)
	}
	if res := env.login(t, username, "oidc scope password 123"); res.status != http.StatusOK {
		t.Fatalf("login status = %d", res.status)
	}
	client.Scopes = []string{"openid", "email", "offline_access"}
	res := env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "state-scope", "nonce-scope"), "")
	if res.status != http.StatusFound {
		t.Fatalf("authorize status = %d, body %s", res.status, res.body)
	}
	if !strings.Contains(res.header.Get("Location"), "error=invalid_scope") {
		t.Fatalf("scope escalation was not rejected: %s", res.header.Get("Location"))
	}
}

func TestOIDCAdminClientManagementRejectsSelfServicePAT(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	suffix := randomSuffix(t)
	adminName := "oidcadminpat" + suffix
	adminID := seedAdminAccount(t, pool, adminName, "oidc admin password 123")
	token := "hive_admin_pat_" + suffix
	seedPAT(t, pool, adminID, token, "{admin:read}")
	res := env.doAnon(t, http.MethodPost, "/api/admin/oauth/clients",
		`{"clientId":"pat-client-`+suffix+`","name":"pat","kind":"public","redirectUris":["https://evil.example.com/cb"]}`,
		map[string]string{"Authorization": "Bearer " + token})
	if res.status != http.StatusForbidden {
		t.Fatalf("self-service PAT client create = %d, want 403 (body %s)", res.status, res.body)
	}
}

func TestOIDCNativeLoopbackDynamicPort(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	suffix := randomSuffix(t)
	username := "oidcloop" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "oidc loop password 123"})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "http://127.0.0.1:8787/cb")
	if res := env.login(t, username, "oidc loop password 123"); res.status != http.StatusOK {
		t.Fatalf("login status = %d", res.status)
	}
	authURL := authorizeURL(t, env.issuer, client, "state-loop", "nonce-loop")
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	q := parsed.Query()
	q.Set("redirect_uri", "http://127.0.0.1:9999/cb")
	parsed.RawQuery = q.Encode()
	auth := env.doNoFollow(t, http.MethodGet, parsed.String(), "")
	if auth.status != http.StatusFound {
		t.Fatalf("authorize status = %d, body %s", auth.status, auth.body)
	}
	requestID := parseRequestParam(t, auth.header.Get("Location"))
	approve := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	if approve.status != http.StatusOK {
		t.Fatalf("loopback approve status = %d, body %s", approve.status, approve.body)
	}
	redirectURL := decode(t, approve.body)["redirectUrl"].(string)
	if !strings.HasPrefix(redirectURL, "http://127.0.0.1:9999/cb?") {
		t.Fatalf("loopback redirect = %q", redirectURL)
	}
}

// TestOIDCPromptLoginAndMaxAge pins interaction requirements on an existing
// session: prompt=login and an expired max_age must send the user through the
// login page, while a fresh session within max_age must proceed silently.
func TestOIDCPromptLoginAndMaxAge(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	password := "oidc reauth password 123"
	username := "oidcreauth" + randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/reauth-callback")
	if res := env.login(t, username, password); res.status != http.StatusOK {
		t.Fatalf("login status = %d, body %s", res.status, res.body)
	}

	authorizeWith := func(t *testing.T, extra map[string]string) string {
		t.Helper()
		parsed, err := url.Parse(authorizeURL(t, env.issuer, client, "reauth-state", "reauth-nonce"))
		if err != nil {
			t.Fatalf("parse authorize URL: %v", err)
		}
		q := parsed.Query()
		for k, v := range extra {
			q.Set(k, v)
		}
		parsed.RawQuery = q.Encode()
		return parsed.String()
	}

	t.Run("prompt=login redirects to the login page and resumes", func(t *testing.T) {
		res := env.doNoFollow(t, http.MethodGet, authorizeWith(t, map[string]string{"prompt": "login"}), "")
		if res.status != http.StatusFound {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		location, err := url.Parse(res.header.Get("Location"))
		if err != nil {
			t.Fatalf("parse location: %v", err)
		}
		if location.Path != "/login" {
			t.Fatalf("location = %q, want /login", res.header.Get("Location"))
		}
		next := location.Query().Get("next")
		if next == "" {
			t.Fatal("login redirect has no next parameter")
		}
		nextURL, err := url.Parse(next)
		if err != nil {
			t.Fatalf("parse next: %v", err)
		}
		if nextURL.Path != "/oauth/authorize" {
			t.Fatalf("next path = %q", nextURL.Path)
		}
		nextQuery := nextURL.Query()
		if nextQuery.Get("prompt") != "" || nextQuery.Get("max_age") != "" {
			t.Errorf("next kept interaction parameters: %s", next)
		}
		if nextQuery.Get("client_id") != client.ClientID || nextQuery.Get("state") != "reauth-state" {
			t.Errorf("next lost request parameters: %s", next)
		}
		// The user is still logged in: the stripped request must not bounce
		// back to /login, it goes to consent instead.
		resume := env.doNoFollow(t, http.MethodGet, env.server.URL+next, "")
		if resume.status != http.StatusFound {
			t.Fatalf("resume status = %d, body %s", resume.status, resume.body)
		}
		if got := resume.header.Get("Location"); !strings.Contains(got, "/oauth/authorize/consent?request=") {
			t.Errorf("resume location = %q, want consent", got)
		}
	})

	t.Run("max_age=0 forces reauthentication", func(t *testing.T) {
		res := env.doNoFollow(t, http.MethodGet, authorizeWith(t, map[string]string{"max_age": "0"}), "")
		if res.status != http.StatusFound {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		if location := res.header.Get("Location"); !strings.HasPrefix(location, "/login?next=") {
			t.Errorf("location = %q, want /login", location)
		}
	})

	t.Run("fresh session within max_age proceeds", func(t *testing.T) {
		res := env.doNoFollow(t, http.MethodGet, authorizeWith(t, map[string]string{"max_age": "3600"}), "")
		if res.status != http.StatusFound {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		if location := res.header.Get("Location"); !strings.Contains(location, "/oauth/authorize/consent?request=") {
			t.Errorf("location = %q, want consent", location)
		}
	})
}

func TestOIDCConsentsListOwnOnly(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	suffix := randomSuffix(t)
	username := "oidcconsent" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "oidc consent password 123"})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/consent-list")
	otherUsername := "oidcother" + suffix
	otherID := seedAccount(t, pool, accountSeed{Username: otherUsername, Password: "oidc other password 123"})

	for _, row := range []struct{ account, scopes string }{
		{accountID, "{openid,profile,email}"},
		{otherID, "{openid}"},
	} {
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO oidc_consents (account_id, client_id, scopes)
			VALUES ($1::text::uuid, $2, $3::text[])`, row.account, client.ClientID, row.scopes); err != nil {
			t.Fatalf("seed consent: %v", err)
		}
	}
	if res := env.login(t, username, "oidc consent password 123"); res.status != http.StatusOK {
		t.Fatalf("login status = %d", res.status)
	}
	res := env.do(t, http.MethodGet, "/api/oauth/consents", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("consents list status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	items := arrayField(t, body, "items")
	if len(items) != 1 {
		t.Fatalf("items = %d, want only the caller's consent", len(items))
	}
	item := items[0].(map[string]any)
	if item["clientId"] != client.ClientID {
		t.Errorf("clientId = %v, want %s", item["clientId"], client.ClientID)
	}
	if strings.Contains(strings.ToLower(string(res.body)), "secret") {
		t.Errorf("consent list leaked a secret field: %s", res.body)
	}

	// Revoking consent must remove it from the list and revoke outstanding tokens
	// issued to that account/client pair.
	var accessID, refreshID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO oidc_access_tokens (client_id, account_id, scopes, expires_at)
		VALUES ($1, $2::text::uuid, '{openid}', now() + interval '1 hour')
		RETURNING id`, client.ClientID, accountID).Scan(&accessID); err != nil {
		t.Fatalf("seed access token: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO oidc_refresh_tokens (client_id, account_id, token_hash, scopes, auth_time, expires_at)
		VALUES ($1, $2::text::uuid, $3, '{openid}', now(), now() + interval '24 hours')
		RETURNING id`, client.ClientID, accountID, strings.Repeat("a", 64)).Scan(&refreshID); err != nil {
		t.Fatalf("seed refresh token: %v", err)
	}
	res = env.do(t, http.MethodDelete, "/api/oauth/consents/"+client.ClientID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("consent revoke status = %d, body %s", res.status, res.body)
	}
	res = env.do(t, http.MethodGet, "/api/oauth/consents", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("consents list after revoke status = %d, body %s", res.status, res.body)
	}
	if items := arrayField(t, decode(t, res.body), "items"); len(items) != 0 {
		t.Errorf("items after revoke = %d, want 0", len(items))
	}
	for _, row := range []struct{ table, id string }{
		{"oidc_access_tokens", accessID},
		{"oidc_refresh_tokens", refreshID},
	} {
		var revokedAt *time.Time
		if err := pool.QueryRow(context.Background(),
			`SELECT revoked_at FROM `+row.table+` WHERE id = $1::text::uuid`, row.id).Scan(&revokedAt); err != nil {
			t.Fatalf("load %s: %v", row.table, err)
		}
		if revokedAt == nil {
			t.Errorf("%s %s was not revoked", row.table, row.id)
		}
	}

	token := "hive_pat_consents_" + suffix
	seedPAT(t, pool, accountID, token, "{account:read}")
	res = env.doToken(t, http.MethodGet, "/api/oauth/consents", "", token)
	if res.status != http.StatusOK {
		t.Fatalf("PAT consents list status = %d, body %s", res.status, res.body)
	}
}
