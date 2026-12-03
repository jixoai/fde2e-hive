package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

func TestSignLogoutTokenClaims(t *testing.T) {
	keys, err := NewEphemeralKey()
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	provider := &Provider{issuer: "https://hive.example", keys: keys}
	const (
		clientID  = "echo-web"
		accountID = "11111111-1111-1111-1111-111111111111"
		sessionID = "22222222-2222-2222-2222-222222222222"
	)
	token, err := provider.SignLogoutToken(context.Background(), clientID, accountID, sessionID)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	parsed, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Signatures) != 1 {
		t.Fatalf("signatures = %d", len(parsed.Signatures))
	}
	header := parsed.Signatures[0].Header
	if header.KeyID == "" {
		t.Error("kid is empty")
	}
	if got := header.ExtraHeaders[jose.HeaderType]; got != "logout+jwt" {
		t.Errorf("typ = %v, want logout+jwt", got)
	}
	payload, err := parsed.Verify(publicOf(keys.active.key))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	var claims oidc.LogoutTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("claims: %v", err)
	}
	if claims.Issuer != provider.issuer || claims.Subject != accountID || claims.SessionID != sessionID {
		t.Errorf("claims = %+v", claims)
	}
	if len(claims.Audience) != 1 || claims.Audience[0] != clientID {
		t.Errorf("aud = %v", claims.Audience)
	}
	if claims.JWTID == "" {
		t.Error("jti is empty")
	}
	if claims.IssuedAt == 0 || time.Since(claims.IssuedAt.AsTime()) > 5*time.Minute {
		t.Errorf("iat not fresh: %v", claims.IssuedAt.AsTime())
	}
	if _, ok := claims.Events[LogoutTokenEvent]; !ok {
		t.Errorf("events = %v", claims.Events)
	}
	for key := range claims.Claims {
		if strings.EqualFold(key, "nonce") {
			t.Error("logout token must not carry nonce")
		}
	}
}

func TestBackchannelDeliveryRetriesServerErrors(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.FormValue("logout_token") == "" {
			t.Error("missing logout_token")
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("content-type = %q", ct)
		}
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	notifier := testNotifier(t)
	notifier.backoff = []time.Duration{time.Millisecond}
	notifier.deliver(context.Background(), "echo-web", server.URL, "account", "sid")

	if got := calls.Load(); got != 3 {
		t.Errorf("attempts = %d, want 3", got)
	}
}

func TestBackchannelDeliveryStopsOn4xx(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	notifier := testNotifier(t)
	notifier.backoff = []time.Duration{time.Millisecond}
	notifier.deliver(context.Background(), "echo-web", server.URL, "account", "")

	if got := calls.Load(); got != 1 {
		t.Errorf("attempts = %d, want 1 (4xx must not retry)", got)
	}
}

func TestBackchannelDeliveryExhaustsAttempts(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	notifier := testNotifier(t)
	notifier.backoff = []time.Duration{time.Millisecond}
	notifier.deliver(context.Background(), "echo-web", server.URL, "account", "")

	if got := calls.Load(); got != backchannelAttempts {
		t.Errorf("attempts = %d, want %d", got, backchannelAttempts)
	}
}

func testNotifier(t *testing.T) *backchannelNotifier {
	t.Helper()
	keys, err := NewEphemeralKey()
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	return newBackchannelNotifier(nil, "https://hive.example", keys, nil, nil, nopLogger{}, true, nil)
}

func TestValidateBackchannelLogoutURI(t *testing.T) {
	valid := []string{
		"",
		"https://echo.fde2e.com/v1/auth/oidc/hive/backchannel-logout",
		"https://example.com/cb?tenant=a",
	}
	for _, uri := range valid {
		if err := validateBackchannelLogoutURI(uri); err != nil {
			t.Errorf("valid URI rejected: %q: %v", uri, err)
		}
	}
	invalid := []string{
		"http://echo.fde2e.com/cb",
		"ftp://example.com/cb",
		"https://user:pass@example.com/cb",
		"https://example.com/cb#fragment",
		"https:///cb",
	}
	for _, uri := range invalid {
		if err := validateBackchannelLogoutURI(uri); err == nil {
			t.Errorf("invalid URI accepted: %q", uri)
		}
	}
}
