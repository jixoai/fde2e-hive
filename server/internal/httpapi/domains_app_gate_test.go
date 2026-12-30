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
// access in every app state.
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

	// External account with domains:read.
	extName := "dmext" + suffix
	extPass := "domain external password 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})
	grantCapability(t, pool, extID, "domains:read", nil)
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)

	// External account without any capability.
	noCapName := "dmnocap" + suffix
	noCapPass := "domain nocap password 123"
	seedAccount(t, pool, accountSeed{Username: noCapName, Password: noCapPass, Realm: "external"})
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
		if res := noCapEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusForbidden {
			t.Errorf("external without capability under %s status = %d, want 403 (body %s)", state, res.status, res.body)
		}
		// Internal account keeps access in every state.
		if res := intEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
			t.Errorf("internal domains:read under %s status = %d, want 200 (body %s)", state, res.status, res.body)
		}
	}
}
