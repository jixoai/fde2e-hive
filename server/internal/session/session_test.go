package session

import (
	"strings"
	"testing"
	"time"
)

func TestPrepareMintsHighEntropyTokenAndHash(t *testing.T) {
	m := NewManager(nil, Config{TTL: time.Hour})

	first, err := m.Prepare()
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	second, err := m.Prepare()
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if first.Token == second.Token {
		t.Fatal("two tokens are identical")
	}
	// 32 random bytes -> 43 chars of unpadded base64url.
	if len(first.Token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes base64url)", len(first.Token))
	}
	if strings.ContainsAny(first.Token, "+/=") {
		t.Errorf("token %q is not base64url", first.Token)
	}
	if first.Hash != HashToken(first.Token) {
		t.Errorf("hash = %s, want HashToken(token)", first.Hash)
	}
	if len(first.Hash) != 64 || strings.ToLower(first.Hash) != first.Hash {
		t.Errorf("hash = %q, want 64 lowercase hex chars", first.Hash)
	}
	if first.Hash == first.Token {
		t.Error("hash equals the plaintext token")
	}
	if got := first.ExpiresAt.Sub(time.Now()); got < 55*time.Minute || got > time.Hour {
		t.Errorf("expiry delta = %v, want ~1h", got)
	}
}

func TestHashTokenIsDeterministic(t *testing.T) {
	if HashToken("abc") != HashToken("abc") {
		t.Fatal("HashToken is not deterministic")
	}
	if HashToken("abc") == HashToken("abd") {
		t.Fatal("HashToken collides on different inputs")
	}
}

func TestCookieAttributes(t *testing.T) {
	secure := NewManager(nil, Config{TTL: time.Hour, Secure: true})
	insecure := NewManager(nil, Config{TTL: time.Hour, Secure: false})
	expires := time.Now().Add(time.Hour)

	for _, tc := range []struct {
		name string
		m    *Manager
		want []string
		deny []string
	}{
		{"secure", secure, []string{"hive_session=token", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"}, nil},
		{"insecure", insecure, []string{"hive_session=token", "HttpOnly", "SameSite=Lax"}, []string{"Secure"}},
	} {
		cookie := tc.m.Cookie("token", expires)
		for _, want := range tc.want {
			if !strings.Contains(cookie, want) {
				t.Errorf("%s cookie %q missing %q", tc.name, cookie, want)
			}
		}
		for _, deny := range tc.deny {
			if strings.Contains(cookie, deny) {
				t.Errorf("%s cookie %q unexpectedly contains %q", tc.name, cookie, deny)
			}
		}
	}

	clear := secure.ClearCookie()
	if !strings.Contains(clear, "Max-Age=0") {
		t.Errorf("clear cookie = %q, want Max-Age=0", clear)
	}
	if !strings.Contains(clear, "hive_session=;") {
		t.Errorf("clear cookie = %q, want an empty value", clear)
	}
}

func TestLookupRejectsMalformedTokensWithoutDatabase(t *testing.T) {
	m := NewManager(nil, Config{})
	if _, err := m.Lookup(t.Context(), "whatever"); err != ErrInvalidSession {
		t.Errorf("Lookup without a pool = %v, want ErrInvalidSession", err)
	}
	if _, err := m.Lookup(t.Context(), ""); err != ErrInvalidSession {
		t.Errorf("Lookup with an empty token = %v, want ErrInvalidSession", err)
	}
	if _, err := m.Lookup(t.Context(), strings.Repeat("x", 129)); err != ErrInvalidSession {
		t.Errorf("Lookup with an oversized token = %v, want ErrInvalidSession", err)
	}
	if _, err := m.LookupByHash(t.Context(), ""); err != ErrInvalidSession {
		t.Errorf("LookupByHash with an empty hash = %v, want ErrInvalidSession", err)
	}
	if _, err := m.LookupByHash(t.Context(), strings.Repeat("x", 63)); err != ErrInvalidSession {
		t.Errorf("LookupByHash with a short hash = %v, want ErrInvalidSession", err)
	}
}

func TestDefaultTTL(t *testing.T) {
	if got := NewManager(nil, Config{}).TTL(); got != 168*time.Hour {
		t.Errorf("default TTL = %v, want 168h", got)
	}
}

func TestTokenSessionScopeCap(t *testing.T) {
	// Ordinary browser session: not scoped, every scope passes.
	browser := Snapshot{AuthSource: AuthSourceSession}
	if browser.Scoped() || browser.TokenSession() || !browser.HasScope("mail:read") {
		t.Errorf("ordinary browser session should be unscoped: %+v", browser)
	}
	// Machine credential: scoped.
	machine := Snapshot{AuthSource: AuthSourceToken, TokenScopes: []string{"mail:read"}}
	if !machine.Scoped() || machine.TokenSession() || !machine.HasScope("mail:read") || machine.HasScope("mail:send") {
		t.Errorf("machine credential scope cap wrong: %+v", machine)
	}
	// URL-token identity: scoped (browser path but token-capped), never a
	// machine credential, never a DB session.
	urlToken := Snapshot{AuthSource: AuthSourceURLToken, OriginTokenID: "tok-1", TokenScopes: []string{"mail:read", "mail:write"}}
	if !urlToken.Scoped() || !urlToken.TokenSession() {
		t.Errorf("url token identity should be scoped/token session: %+v", urlToken)
	}
	if urlToken.Machine() {
		t.Errorf("url token identity must not report Machine()=true")
	}
	if !urlToken.HasScope("mail:read") || !urlToken.HasScope("mail:write") || urlToken.HasScope("mail:send") {
		t.Errorf("url token HasScope wrong: %+v", urlToken)
	}
}

// TestInsertParamsHasNoOriginToken pins that ordinary session insert params no
// longer carry an origin token column (migration 0062 removed it).
func TestInsertParamsHasNoOriginToken(t *testing.T) {
	prepared := PreparedSession{Hash: "h", ExpiresAt: time.Now().Add(time.Hour)}
	params := InsertParamsWithAudience(prepared, "acc", nil, nil, AudienceHive)
	if params.Audience != AudienceHive {
		t.Errorf("audience = %q, want hive", params.Audience)
	}
	if params.TokenHash != "h" || params.AccountID != "acc" {
		t.Errorf("insert params wrong: %+v", params)
	}
}
