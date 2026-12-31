package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestMeSessionAudience pins the /api/auth/me sessionAudience field that the
// SPA guards use to detect a stale host-mismatched cookie (production bug:
// a hive.fde2e.com cookie carrying an accounts-audience session rendered the
// console while every /api/admin/* call returned 403).
func TestMeSessionAudience(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	adminName := "aud" + suffix
	password := "session audience 123"
	adminID := seedAdminAccount(t, pool, adminName, password)

	t.Run("accounts-audience browser session reports accounts", func(t *testing.T) {
		// env.login stores an accounts-audience session directly (no admin
		// promotion, unlike loginOK), mirroring the old pre-split hive login.
		loginAccountsSession(t, env, adminName, password)
		me := assertStatus(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
		if got := me["sessionAudience"]; got != session.AudienceAccounts {
			t.Errorf("sessionAudience = %v, want %q", got, session.AudienceAccounts)
		}
	})

	t.Run("hive-audience session reports hive", func(t *testing.T) {
		loginAccountsSession(t, env, adminName, password)
		exchangeHiveSession(t, env, "/users")
		me := assertStatus(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
		if got := me["sessionAudience"]; got != session.AudienceHive {
			t.Errorf("sessionAudience = %v, want %q", got, session.AudienceHive)
		}
	})

	t.Run("machine credential reports null", func(t *testing.T) {
		machineToken := "hive_pat_audme_" + suffix
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
			VALUES ($1::uuid, 'audience-me-machine', $2, $3, '{auth:read}')`,
			adminID, "hive_pat_"+suffix[:8], session.HashToken(machineToken)); err != nil {
			t.Fatalf("seed machine token: %v", err)
		}
		res := env.doToken(t, http.MethodGet, "/api/auth/me", "", machineToken)
		me := assertStatus(t, res, http.StatusOK)
		got, present := me["sessionAudience"]
		if !present {
			t.Fatalf("sessionAudience key missing from machine-credential /me: %s", res.body)
		}
		if got != nil {
			t.Errorf("machine-credential sessionAudience = %v, want null", got)
		}
	})

	t.Run("stale accounts-audience admin session: me 200 but admin API 403", func(t *testing.T) {
		// Production reproduction: the SPA sees a "logged in" /me while every
		// /api/admin/* call fails. The guard fix keys off sessionAudience.
		loginAccountsSession(t, env, adminName, password)
		meRes := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
		mustMe := assertStatus(t, meRes, http.StatusOK)
		if got := mustMe["sessionAudience"]; got != session.AudienceAccounts {
			t.Errorf("sessionAudience = %v, want %q", got, session.AudienceAccounts)
		}
		adminRes := env.do(t, http.MethodGet, "/api/admin/accounts?page=1&pageSize=1", "", nil)
		assertStatus(t, adminRes, http.StatusForbidden)
	})
}
