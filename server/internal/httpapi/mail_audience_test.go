package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// TestMailMeDualAudience pins the feat-accounts-hive-app dual-audience contract
// for the mail self-service endpoints: the hive console's 工作邮箱 page reads
// GET /api/mail/me and resets its password under a hive-audience session, so
// /api/mail/me* must accept both host audiences. Realm and capability still
// decide (internal + mail.basic only; external refused even with a legacy
// mail.basic grant), the reset stays browser-only, and machine credentials keep
// their explicit mail:read scope rule.
func TestMailMeDualAudience(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newMailTestService(pool)
	suffix := randomSuffix(t)

	// internal user with an active mailbox (CreateMailbox grants mail.basic).
	userName := "maildual" + suffix
	userPass := "mail dual user password 123"
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: userPass})
	mailbox := seedActiveMailbox(t, pool, svc, userID, "acct-"+suffix)

	// Hive-audience session (accounts login -> sso consent/issue exchange).
	hiveEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	loginAccountsSession(t, hiveEnv, userName, userPass)
	exchangeHiveSession(t, hiveEnv, "/mail/settings")

	// GET /api/mail/me under the hive session passes the audience boundary and
	// returns the caller's own mailbox (previously 403 "该接口只接受 accounts 用户端会话").
	meBody := assertStatus(t, hiveEnv.do(t, http.MethodGet, "/api/mail/me", "", nil), http.StatusOK)
	if got := stringField(t, meBody, "address"); got != mailbox.Address {
		t.Errorf("hive session /api/mail/me address = %q, want %q", got, mailbox.Address)
	}

	// POST /api/mail/me/password under the hive session: browser-only proof of
	// the current Hive password.
	wrong := hiveEnv.do(t, http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": "wrong password 123"}), nil)
	assertStatus(t, wrong, http.StatusUnauthorized)
	resetPw := assertStatus(t, hiveEnv.do(t, http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": userPass, "mode": "random"}), nil), http.StatusOK)
	if pw, _ := resetPw["password"].(string); pw == "" {
		t.Errorf("hive session reset returned no one-time password: %v", resetPw)
	}

	// accounts-audience behavior is unchanged.
	acctEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	loginAccountsSession(t, acctEnv, userName, userPass)
	assertStatus(t, acctEnv.do(t, http.MethodGet, "/api/mail/me", "", nil), http.StatusOK)

	// internal without mail.basic: hive session is still refused by the capability gate.
	noCapName := "mailnocap" + suffix
	noCapPass := "mail dual nocap password 123"
	seedAccount(t, pool, accountSeed{Username: noCapName, Password: noCapPass})
	noCapEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	loginAccountsSession(t, noCapEnv, noCapName, noCapPass)
	exchangeHiveSession(t, noCapEnv, "/mail/settings")
	if got := noCapEnv.do(t, http.MethodGet, "/api/mail/me", "", nil); got.status != http.StatusForbidden {
		t.Errorf("hive session without mail.basic status = %d, want 403 (body %s)", got.status, got.body)
	}

	// external account with a legacy mail.basic grant: realm_external refusal.
	extName := "mailext" + suffix
	extPass := "mail dual ext password 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})
	grantCapability(t, pool, extID, "mail.basic", nil)
	extEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	loginAccountsSession(t, extEnv, extName, extPass)
	if got := extEnv.do(t, http.MethodGet, "/api/mail/me", "", nil); got.status != http.StatusForbidden {
		t.Errorf("external legacy mail.basic /api/mail/me status = %d, want 403 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events
WHERE account_id=$1::uuid AND event_type='capability.denied' AND result='failed'
  AND meta->>'reason'='realm_external' AND meta->>'capability'='mail.basic'`, extID); n == 0 {
		t.Error("external /api/mail/me denial wrote no capability.denied realm_external audit")
	}

	// Machine credentials keep the explicit mail:read rule and stay browser-only
	// for the password reset (no audience binding).
	readToken := "hive_pat_maildual_read_" + suffix
	noScopeToken := "hive_pat_maildual_noscope_" + suffix
	seedPAT(t, pool, userID, readToken, "{mail:read}")
	seedPAT(t, pool, userID, noScopeToken, "{account:read}")
	tokenEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	assertStatus(t, tokenEnv.doToken(t, http.MethodGet, "/api/mail/me", "", readToken), http.StatusOK)
	if got := tokenEnv.doToken(t, http.MethodGet, "/api/mail/me", "", noScopeToken); got.status != http.StatusForbidden {
		t.Errorf("machine token without mail:read /api/mail/me status = %d, want 403 (body %s)", got.status, got.body)
	}
	if got := tokenEnv.doToken(t, http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": userPass, "mode": "random"}), readToken); got.status != http.StatusForbidden {
		t.Errorf("machine token /api/mail/me/password status = %d, want 403 browser-only (body %s)", got.status, got.body)
	}
}

// Token quick-login session reading GET /api/mail/me: the hive-audience token
// session is accepted when the token carries mail:read and the AI employee
// holds mail.basic; without the scope it is refused (403); the reset endpoint
// stays browser-login only (403 for token sessions).
func TestMailMeTokenLoginSession(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newMailTestService(pool)
	suffix := randomSuffix(t)
	agentName := "mailtok" + suffix
	agentPass := "mail tok agent password 123"
	agentID := seedAccount(t, pool, accountSeed{Username: agentName, Password: agentPass, Realm: "internal", ActorKind: "agent"})
	seedActiveMailbox(t, pool, svc, agentID, "acct-tok-"+suffix)
	_ = seedAccount(t, pool, accountSeed{Username: "mailtokm" + suffix, Password: agentPass})

	loginEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	plain := issuePATForAgent(t, pool, agentID, "hive_pat_mailtok_"+suffix, "{mail:read}")
	res := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	assertStatus(t, res, http.StatusOK)
	useSessionToken(t, loginEnv, sessionTokenFromSetCookie(t, res))

	me := loginEnv.do(t, http.MethodGet, "/api/mail/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("token-login /api/mail/me with mail:read status = %d, want 200 (body %s)", me.status, me.body)
	}
	pw := loginEnv.do(t, http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": agentPass, "mode": "random"}), nil)
	if pw.status != http.StatusForbidden {
		t.Errorf("token-login mail password reset status = %d, want 403 (body %s)", pw.status, pw.body)
	}

	// Token without mail:read -> 403.
	narrow := issuePATForAgent(t, pool, agentID, "hive_pat_mailnarrow_"+suffix, "{account:read}")
	narrowEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	res2 := narrowEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": narrow}), nil)
	assertStatus(t, res2, http.StatusOK)
	useSessionToken(t, narrowEnv, sessionTokenFromSetCookie(t, res2))
	if got := narrowEnv.do(t, http.MethodGet, "/api/mail/me", "", nil); got.status != http.StatusForbidden {
		t.Errorf("token-login without mail:read status = %d, want 403 (body %s)", got.status, got.body)
	}
}

// issuePATForAgent seeds a self_service PAT for an agent account.
func issuePATForAgent(t *testing.T, pool *pgxpool.Pool, accountID, token, scopes string) string {
	t.Helper()
	seedPAT(t, pool, accountID, token, scopes)
	return token
}
