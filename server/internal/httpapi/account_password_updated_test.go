package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestMePasswordUpdatedAt covers the password credential timestamp exposed by
// GET /api/auth/me: present for password accounts, advances after rotation,
// and null when the account has no password credential.
func TestMePasswordUpdatedAt(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "pwts" + suffix
	oldPassword := "initial password 123"
	newPassword := "rotated password 456"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: oldPassword, Realm: "external"})
	loginOK(t, env, username, oldPassword)

	parse := func(body []byte) time.Time {
		t.Helper()
		account, ok := decode(t, body)["account"].(map[string]any)
		if !ok {
			t.Fatalf("/me body has no account object: %s", body)
		}
		raw, ok := account["passwordUpdatedAt"]
		if !ok {
			t.Fatalf("passwordUpdatedAt key missing from /me account: %s", body)
		}
		if raw == nil {
			t.Fatalf("passwordUpdatedAt = null for password account: %s", body)
		}
		str, ok := raw.(string)
		if !ok {
			t.Fatalf("passwordUpdatedAt = %v (%T), want RFC3339 string", raw, raw)
		}
		parsed, err := time.Parse(time.RFC3339Nano, str)
		if err != nil {
			t.Fatalf("passwordUpdatedAt %q not RFC3339: %v", str, err)
		}
		return parsed
	}

	meBefore := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if meBefore.status != http.StatusOK {
		t.Fatalf("/me before status = %d, body %s", meBefore.status, meBefore.body)
	}
	before := parse(meBefore.body)

	// Backdate the credential so the rotation below lands on a strictly later
	// timestamp even on a clock with coarse resolution.
	if _, err := pool.Exec(context.Background(),
		`UPDATE credentials SET updated_at = $2 WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID, before.Add(-time.Hour)); err != nil {
		t.Fatalf("backdate password credential: %v", err)
	}
	backdated := parse(env.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	if !backdated.Before(before) {
		t.Fatalf("backdated passwordUpdatedAt = %v, want before %v", backdated, before)
	}

	res := env.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, oldPassword, newPassword), nil)
	if res.status != http.StatusOK {
		t.Fatalf("change password status = %d, body %s", res.status, res.body)
	}

	meAfter := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if meAfter.status != http.StatusOK {
		t.Fatalf("/me after status = %d, body %s", meAfter.status, meAfter.body)
	}
	after := parse(meAfter.body)
	if !after.After(backdated) {
		t.Errorf("passwordUpdatedAt after rotation = %v, want after %v", after, backdated)
	}

	// An account with no password credential (passkey-only) reports null.
	suffix2 := randomSuffix(t)
	passkeyUser := "pkon" + suffix2
	passkeyID := seedAccount(t, pool, accountSeed{Username: passkeyUser, Password: "temporary password 123", Realm: "external"})
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`, passkeyID); err != nil {
		t.Fatalf("remove password credential: %v", err)
	}
	// The session survives credential removal: seed a session directly for the
	// passkey-only account and attach its cookie.
	token := "pwts-passkey-" + suffix2
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO sessions (account_id, token_hash, expires_at)
		VALUES ($1::uuid, $2, now() + interval '1 hour')`,
		passkeyID, session.HashToken(token)); err != nil {
		t.Fatalf("seed passkey-only session: %v", err)
	}
	anon := newTestEnv(t, pool, nil)
	anon.client.Jar.SetCookies(serverURL(t, anon), []*http.Cookie{{
		Name: session.CookieName, Value: token, Path: "/",
	}})
	anonRes := anon.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if anonRes.status != http.StatusOK {
		t.Fatalf("/me passkey-only status = %d, body %s", anonRes.status, anonRes.body)
	}
	account, ok := decode(t, anonRes.body)["account"].(map[string]any)
	if !ok {
		t.Fatalf("/me passkey-only body has no account object: %s", anonRes.body)
	}
	if raw, present := account["passwordUpdatedAt"]; !present {
		t.Errorf("passwordUpdatedAt key missing for passkey-only account: %s", anonRes.body)
	} else if raw != nil {
		t.Errorf("passwordUpdatedAt for passkey-only account = %v, want null", raw)
	}
}
