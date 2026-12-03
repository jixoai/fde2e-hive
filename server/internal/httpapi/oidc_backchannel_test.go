package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	oidc "github.com/coreos/go-oidc/v3/oidc"
	zitadeloidc "github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	serveroidc "github.com/jixoai/fde2e-hive/server/internal/oidc"
)

// TestBackchannelLogoutOnAdminBan covers the full path: admin creates a client
// with a backchannel URI, the account grants consent, an admin ban revokes the
// account's OIDC tokens and the RP receives a signed logout_token with the
// account as `sub` (no sid: the ban ends every session).
func TestBackchannelLogoutOnAdminBan(t *testing.T) {
	pool := requireDatabase(t)
	received := make(chan string, 1)
	rp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse backchannel form: %v", err)
		}
		select {
		case received <- r.FormValue("logout_token"):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer rp.Close()

	env := newOIDCEnvWith(t, pool, func(cfg *serveroidc.Config) {
		// The mock RP uses httptest's self-signed certificate.
		cfg.BackchannelHTTPClient = rp.Client()
	})

	suffix := randomSuffix(t)
	adminName := "bcadmin" + suffix
	seedAdminAccount(t, pool, adminName, "backchannel admin password 123")
	loginOK(t, env.testEnv, adminName, "backchannel admin password 123")
	targetID := seedAccount(t, pool, accountSeed{Username: "bctarget" + suffix, Password: "backchannel target password 123"})

	clientID := "echo-web-" + suffix
	createBody := fmt.Sprintf(
		`{"clientId":%q,"name":"Echo","kind":"public","redirectUris":["https://echo.example/cb"],"backchannelLogoutUri":%q}`,
		clientID, rp.URL+"/v1/auth/oidc/hive/backchannel-logout",
	)
	res := env.do(t, http.MethodPost, "/api/admin/oauth/clients", createBody, nil)
	body := assertStatus(t, res, http.StatusOK)
	client, _ := body["client"].(map[string]any)
	if got, _ := client["backchannelLogoutUri"].(string); got != rp.URL+"/v1/auth/oidc/hive/backchannel-logout" {
		t.Fatalf("backchannelLogoutUri = %q", got)
	}

	// The target account has authorized this client.
	q := sqlcgen.New(pool)
	if err := q.UpsertOIDCConsent(context.Background(), sqlcgen.UpsertOIDCConsentParams{
		AccountID: targetID,
		ClientID:  clientID,
		Scopes:    []string{"openid", "profile", "email"},
	}); err != nil {
		t.Fatalf("seed consent: %v", err)
	}

	res = env.do(t, http.MethodPost, "/api/admin/accounts/"+targetID+"/ban", `{"reason":"backchannel test"}`, nil)
	assertStatus(t, res, http.StatusOK)

	var token string
	select {
	case token = <-received:
	case <-time.After(10 * time.Second):
		t.Fatal("RP did not receive a logout_token within 10s")
	}
	claims := decodeLogoutToken(t, token)
	if claims.Subject != targetID {
		t.Errorf("sub = %q, want %q", claims.Subject, targetID)
	}
	if len(claims.Audience) != 1 || claims.Audience[0] != clientID {
		t.Errorf("aud = %v, want [%s]", claims.Audience, clientID)
	}
	if claims.SessionID != "" {
		t.Errorf("sid = %q, want empty for an account-wide ban", claims.SessionID)
	}
	if _, ok := claims.Events[serveroidc.LogoutTokenEvent]; !ok {
		t.Errorf("events = %v", claims.Events)
	}
}

// TestOIDCDiscoveryAdvertisesBackchannel checks the discovery contract Echo
// codes against.
func TestOIDCDiscoveryAdvertisesBackchannel(t *testing.T) {
	pool := requireDatabase(t)
	env := newOIDCEnv(t, pool)
	res := env.do(t, http.MethodGet, "/.well-known/openid-configuration", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	for _, key := range []string{"backchannel_logout_supported", "backchannel_logout_session_supported"} {
		value, ok := body[key].(bool)
		if !ok || !value {
			t.Errorf("%s = %v, want true", key, body[key])
		}
	}
}

func decodeLogoutToken(t *testing.T, token string) zitadeloidc.LogoutTokenClaims {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("logout token is not a compact JWS: %q", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode logout token payload: %v", err)
	}
	var claims zitadeloidc.LogoutTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("parse logout token claims: %v", err)
	}
	if claims.JWTID == "" || claims.IssuedAt == 0 {
		t.Errorf("logout token missing jti/iat: %+v", claims)
	}
	return claims
}

// TestBackchannelLogoutCarriesSessionID covers the browser-logout path: the ID
// token and the logout token must carry the same `sid`, so an RP can terminate
// exactly the session that ended.
func TestBackchannelLogoutCarriesSessionID(t *testing.T) {
	pool := requireDatabase(t)
	received := make(chan string, 1)
	rp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse backchannel form: %v", err)
		}
		select {
		case received <- r.FormValue("logout_token"):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer rp.Close()

	env := newOIDCEnvWith(t, pool, func(cfg *serveroidc.Config) {
		cfg.BackchannelHTTPClient = rp.Client()
	})
	suffix := randomSuffix(t)
	username := "bcsession" + suffix
	password := "backchannel session password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	seedPrimaryEmail(t, pool, accountID, username+"@fde2e.com", true)

	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if _, err := pool.Exec(context.Background(),
		`UPDATE oidc_clients SET backchannel_logout_uri = $1 WHERE client_id = $2`,
		rp.URL+"/v1/auth/oidc/hive/backchannel-logout", client.ClientID); err != nil {
		t.Fatalf("set backchannel uri: %v", err)
	}

	// Authorize before login (request has no sid yet), then log in and approve;
	// the approval binds the live browser session to the request.
	unauth := env.doNoFollow(t, http.MethodGet, authorizeURL(t, env.issuer, client, "state-bc", "nonce-bc"), "")
	if unauth.status != http.StatusFound {
		t.Fatalf("unauth authorize status = %d, body %s", unauth.status, unauth.body)
	}
	requestID := parseRequestParam(t, unauth.header.Get("Location"))
	loginOK(t, env.testEnv, username, password)
	approve := env.do(t, http.MethodPost, "/api/oauth/consent/"+requestID, `{"decision":"approve"}`, nil)
	approveBody := assertStatus(t, approve, http.StatusOK)
	redirect, _ := approveBody["redirectUrl"].(string)
	parsedRedirect, err := url.Parse(redirect)
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	code := parsedRedirect.Query().Get("code")
	if code == "" {
		t.Fatalf("redirect has no code: %s", redirect)
	}

	tokenBody := exchangeCode(t, env.issuer, client, code, client.Verifier, true)
	idToken, _ := tokenBody["id_token"].(string)
	provider, err := oidc.NewProvider(context.Background(), env.issuer)
	if err != nil {
		t.Fatalf("discover provider: %v", err)
	}
	verified, err := provider.Verifier(&oidc.Config{ClientID: client.ClientID}).Verify(context.Background(), idToken)
	if err != nil {
		t.Fatalf("verify ID token: %v", err)
	}
	var idClaims struct {
		Sub string `json:"sub"`
		Sid string `json:"sid"`
	}
	if err := verified.Claims(&idClaims); err != nil {
		t.Fatalf("decode ID token claims: %v", err)
	}
	if idClaims.Sid == "" {
		t.Fatal("ID token has no sid")
	}
	if idClaims.Sub != accountID {
		t.Errorf("sub = %q, want %q", idClaims.Sub, accountID)
	}

	if res := env.do(t, http.MethodPost, "/api/auth/logout", "", nil); res.status != http.StatusOK {
		t.Fatalf("logout status = %d, body %s", res.status, res.body)
	}
	var token string
	select {
	case token = <-received:
	case <-time.After(10 * time.Second):
		t.Fatal("RP did not receive a logout_token within 10s")
	}
	claims := decodeLogoutToken(t, token)
	if claims.Subject != accountID {
		t.Errorf("logout sub = %q, want %q", claims.Subject, accountID)
	}
	if claims.SessionID != idClaims.Sid {
		t.Errorf("logout sid = %q, want ID token sid %q", claims.SessionID, idClaims.Sid)
	}
}

// TestBackchannelLogoutOnConsentRevoke covers the single-client path: the
// consent row is deleted before delivery, so the notifier must resolve the
// client directly and send a subject-wide logout.
func TestBackchannelLogoutOnConsentRevoke(t *testing.T) {
	pool := requireDatabase(t)
	received := make(chan string, 1)
	rp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse backchannel form: %v", err)
		}
		select {
		case received <- r.FormValue("logout_token"):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer rp.Close()

	env := newOIDCEnvWith(t, pool, func(cfg *serveroidc.Config) {
		cfg.BackchannelHTTPClient = rp.Client()
	})
	suffix := randomSuffix(t)
	username := "bcrevoke" + suffix
	password := "backchannel revoke password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	client := seedOIDCClient(t, pool, "public", "https://echo.example.com/callback")
	if _, err := pool.Exec(context.Background(),
		`UPDATE oidc_clients SET backchannel_logout_uri = $1 WHERE client_id = $2`,
		rp.URL+"/v1/auth/oidc/hive/backchannel-logout", client.ClientID); err != nil {
		t.Fatalf("set backchannel uri: %v", err)
	}
	q := sqlcgen.New(pool)
	if err := q.UpsertOIDCConsent(context.Background(), sqlcgen.UpsertOIDCConsentParams{
		AccountID: accountID,
		ClientID:  client.ClientID,
		Scopes:    []string{"openid", "profile"},
	}); err != nil {
		t.Fatalf("seed consent: %v", err)
	}
	loginOK(t, env.testEnv, username, password)

	res := env.do(t, http.MethodDelete, "/api/oauth/consents/"+client.ClientID, "", nil)
	assertStatus(t, res, http.StatusOK)

	var token string
	select {
	case token = <-received:
	case <-time.After(10 * time.Second):
		t.Fatal("RP did not receive a logout_token within 10s")
	}
	claims := decodeLogoutToken(t, token)
	if claims.Subject != accountID {
		t.Errorf("sub = %q, want %q", claims.Subject, accountID)
	}
	if len(claims.Audience) != 1 || claims.Audience[0] != client.ClientID {
		t.Errorf("aud = %v, want [%s]", claims.Audience, client.ClientID)
	}
	if claims.SessionID != "" {
		t.Errorf("sid = %q, want empty for a consent revocation", claims.SessionID)
	}
}
