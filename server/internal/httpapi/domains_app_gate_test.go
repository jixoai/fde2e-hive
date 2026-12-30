package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// TestDomainsAPIAppStateGate covers the domains API entry gate: domain
// management is internal-only (Owner decision 2026-12-30). External accounts
// are denied with 403 + failed capability.denied audit reason=realm_external
// regardless of the domains application state (internal_only, public_off,
// public_on, beta), even when holding domains:read. Internal accounts keep
// access in every app state. The realm check runs before the capability check,
// so external accounts are refused regardless of grants.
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
	realmExternalAudit := func(accountID string) int {
		return countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.denied' AND result = 'failed'
  AND meta->>'reason' = 'realm_external' AND meta->>'capability' = 'domains:read'`, accountID)
	}

	// Internal account with domains:read (no admin): works in every app state.
	intName := "dmint" + suffix
	intPass := "domain internal password 123"
	intID := seedAccount(t, pool, accountSeed{Username: intName, Password: intPass, Realm: "internal"})
	grantCapability(t, pool, intID, "domains:read", nil)
	intEnv := newTestEnv(t, pool, nil)
	loginOK(t, intEnv, intName, intPass)
	if res := intEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("internal domains:read under internal_only status = %d, want 200 (body %s)", res.status, res.body)
	}

	// External account with domains:read. The grant is inserted via SQL
	// (grantCapability bypasses the admin API) to simulate a legacy row written
	// before 0049 backfilled domains:* to realm_scope='internal'; the API itself
	// now rejects granting domains:* to external accounts (see
	// TestAdminGrantDomainCapabilityToExternalRejected).
	extName := "dmext" + suffix
	extPass := "domain external password 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})
	grantCapability(t, pool, extID, "domains:read", nil)
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)

	// External account without any capability.
	noCapName := "dmnocap" + suffix
	noCapPass := "domain nocap password 123"
	noCapID := seedAccount(t, pool, accountSeed{Username: noCapName, Password: noCapPass, Realm: "external"})
	noCapEnv := newTestEnv(t, pool, nil)
	loginOK(t, noCapEnv, noCapName, noCapPass)

	for _, state := range []string{"internal_only", "public_off", "public_on", "beta"} {
		assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/"+domainsAppKey,
			mustJSON(t, map[string]any{"state": state}), nil), http.StatusOK)

		before := realmExternalAudit(extID)
		res := extEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil)
		if res.status != http.StatusForbidden {
			t.Errorf("external domains:read under %s status = %d, want 403 (body %s)", state, res.status, res.body)
		}
		if got := realmExternalAudit(extID); got != before+1 {
			t.Errorf("external domains:read under %s realm_external audit = %d, want %d", state, got, before+1)
		}
		if res := extEnv.do(t, http.MethodGet, "/api/domains", "", nil); res.status != http.StatusForbidden {
			t.Errorf("external domains list under %s status = %d, want 403 (body %s)", state, res.status, res.body)
		}
		// Realm is checked before capability, so even an external account with
		// no domains grant is denied with reason=realm_external (not
		// missing_capability) on every state.
		noCapBefore := realmExternalAudit(noCapID)
		if res := noCapEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
			t.Errorf("external without capability under %s status = %d, want 403 (body %s)", state, res.status, res.body)
		}
		if got := realmExternalAudit(noCapID); got != noCapBefore+1 {
			t.Errorf("external without capability under %s realm_external audit = %d, want %d", state, got, noCapBefore+1)
		}
		// Internal account keeps access in every state.
		if res := intEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
			t.Errorf("internal domains:read under %s status = %d, want 200 (body %s)", state, res.status, res.body)
		}
	}
}

// TestAdminGrantDomainCapabilityToExternalRejected pins that domains:* is
// internal-only (realm_scope backfilled by 0049): granting it to an external
// account via the admin capability API returns 400 E_VALIDATION (both single
// grant and whole-set replace), and an external account with a stale
// SQL-inserted grant still gets 403 realm_external from the domain API.
func TestAdminGrantDomainCapabilityToExternalRejected(t *testing.T) {
	pool := requireDatabase(t)
	domainsEnv(t, pool)
	suffix := randomSuffix(t)

	adminEnv, adminID := adminLoginEnv(t, pool, suffix)

	extName := "dmgrant" + suffix
	extPass := "domain grant external pass 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})
	base := "/api/admin/accounts/" + extID + "/capabilities"

	// Single grant rejected with failed audit.
	postRes := adminEnv.do(t, http.MethodPost, base, mustJSON(t, map[string]any{"capability": "domains:read"}), nil)
	assertErrorCode(t, assertStatus(t, postRes, http.StatusBadRequest), "E_VALIDATION")
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug LIKE 'domains:%'`, extID); n != 0 {
		t.Errorf("rejected grant wrote %d domains grant rows", n)
	}
	if n := countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.grant.failed' AND result = 'failed'
  AND meta->>'reason' = 'internal_only_capability' AND meta->>'capability' = 'domains:read'`, adminID); n == 0 {
		t.Errorf("rejected grant did not write internal_only_capability failed audit")
	}

	// Whole-set replace rejected too.
	putRes := adminEnv.do(t, http.MethodPut, base, mustJSON(t, map[string]any{
		"grants": []map[string]any{{"capability": "domains:write"}},
	}), nil)
	assertErrorCode(t, assertStatus(t, putRes, http.StatusBadRequest), "E_VALIDATION")
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, extID); n != 0 {
		t.Errorf("rejected PUT wrote %d grant rows", n)
	}

	// Legacy stale row simulated via SQL: domain API still refuses with
	// realm_external (checked before capability).
	grantCapability(t, pool, extID, "domains:read", nil)
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)
	res := extEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	assertErrorCode(t, assertStatus(t, res, http.StatusForbidden), "E_FORBIDDEN")
	if n := countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.denied' AND result = 'failed'
  AND meta->>'reason' = 'realm_external' AND meta->>'capability' = 'domains:read'`, extID); n != 1 {
		t.Errorf("stale external grant realm_external audit = %d, want 1", n)
	}
}
