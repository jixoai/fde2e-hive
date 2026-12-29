package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// TestDomainsAPIAppStateGate covers the domains app catalog status gate on
// /api/domains*: external accounts are denied with 403 while the seeded
// domains app is internal_only or public_off (failed app.access.denied audit),
// allowed when public_on with capability, and gated by the beta list in beta.
// Internal accounts keep access regardless of app state.
func TestDomainsAPIAppStateGate(t *testing.T) {
	pool := requireDatabase(t)
	domainsEnv(t, pool)
	suffix := randomSuffix(t)

	adminEnv, _ := adminLoginEnv(t, pool, suffix)

	// Seed states may be dirty from an earlier failed run; restore at cleanup.
	resetDomainsAppState := func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status = 'internal_only' WHERE key = 'domains'`)
	}
	resetDomainsAppState()
	t.Cleanup(resetDomainsAppState)

	const domainsAppKey = "domains"
	deniedAudit := func(accountID, reason string) int {
		return countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'app.access.denied' AND result = 'failed'
  AND meta->>'appKey' = 'domains' AND meta->>'reason' = $2`, accountID, reason)
	}

	// Internal account with domains:read (no admin): internal_only still works.
	intName := "dmint" + suffix
	intPass := "domain internal password 123"
	intID := seedAccount(t, pool, accountSeed{Username: intName, Password: intPass, Realm: "internal"})
	grantCapability(t, pool, intID, "domains:read", nil)
	intEnv := newTestEnv(t, pool, nil)
	loginOK(t, intEnv, intName, intPass)
	if res := intEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("internal domains:read under internal_only status = %d, want 200 (body %s)", res.status, res.body)
	}

	// External accounts: one with domains:read, one without any capability.
	extName := "dmext" + suffix
	extPass := "domain external password 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})
	grantCapability(t, pool, extID, "domains:read", nil)
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)

	noCapName := "dmnocap" + suffix
	noCapPass := "domain nocap password 123"
	noCapID := seedAccount(t, pool, accountSeed{Username: noCapName, Password: noCapPass, Realm: "external"})
	noCapEnv := newTestEnv(t, pool, nil)
	loginOK(t, noCapEnv, noCapName, noCapPass)

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `
DELETE FROM app_state_subjects
WHERE subject_type = 'account'
  AND app_id = (SELECT id FROM applications WHERE key = 'domains')
  AND subject_id = ANY($1::uuid[])`, []string{extID, noCapID})
	})

	// a. internal_only: external with domains:read is denied 403 and audited.
	if res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
		t.Errorf("external internal_only status = %d, want 403 (body %s)", res.status, res.body)
	}
	if n := deniedAudit(extID, "app_status_internal_only"); n != 1 {
		t.Errorf("internal_only app.access.denied audit = %d, want 1", n)
	}

	// b. public_off: same 403 with reason app_status_public_off.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/"+domainsAppKey,
		mustJSON(t, map[string]any{"state": "public_off"}), nil), http.StatusOK)
	if res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
		t.Errorf("external public_off status = %d, want 403 (body %s)", res.status, res.body)
	}
	if n := deniedAudit(extID, "app_status_public_off"); n != 1 {
		t.Errorf("public_off app.access.denied audit = %d, want 1", n)
	}

	// c. public_on: external with capability 200; external without capability 403.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/"+domainsAppKey,
		mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)
	if res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("external domains:read under public_on status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := noCapEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
		t.Errorf("external without capability under public_on status = %d, want 403 (body %s)", res.status, res.body)
	}

	// d. beta: outside the list 403, added to the list 200.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/"+domainsAppKey,
		mustJSON(t, map[string]any{"state": "beta"}), nil), http.StatusOK)
	if res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
		t.Errorf("beta-not-listed external status = %d, want 403 (body %s)", res.status, res.body)
	}
	if n := deniedAudit(extID, "not_in_beta_list"); n != 1 {
		t.Errorf("beta not-listed app.access.denied audit = %d, want 1", n)
	}
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/apps/"+domainsAppKey+"/beta-subjects",
		mustJSON(t, map[string]any{"subjectType": "account", "subjectId": extID}), nil), http.StatusOK)
	if res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("beta-listed external status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := noCapEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
		t.Errorf("beta-listed external without capability status = %d, want 403 (body %s)", res.status, res.body)
	}
}
