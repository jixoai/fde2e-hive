package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// TestAdminMeReturnsFullCapabilityCatalog pins the admin bypass contract: the
// backend lets admins through every capability gate, so /me must publish the
// whole catalog with source=admin. Without this the console's CapabilityGate
// (and the sidebar) would hide modules the API actually allows.
func TestAdminMeReturnsFullCapabilityCatalog(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "ac" + suffix
	password := "admin catalog password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("promote seed account: %v", err)
	}

	loginOK(t, env, username, password)
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d, body %s", me.status, me.body)
	}
	caps := map[string]map[string]any{}
	for _, raw := range decode(t, me.body)["capabilities"].([]any) {
		entry := raw.(map[string]any)
		caps[entry["slug"].(string)] = entry
	}
	for _, slug := range []string{"contact:read", "contact:write", "contact:manage"} {
		entry, ok := caps[slug]
		if !ok {
			t.Fatalf("admin me is missing catalog capability %s: %s", slug, me.body)
		}
		if entry["source"] != "admin" {
			t.Errorf("%s source = %v, want admin", slug, entry["source"])
		}
		if entry["sourceLabel"] != "管理员直通" {
			t.Errorf("%s sourceLabel = %v, want 管理员直通", slug, entry["sourceLabel"])
		}
		if entry["inherited"] != false || entry["inheritedFromParent"] != false {
			t.Errorf("%s inheritance flags = %v/%v, want false", slug, entry["inherited"], entry["inheritedFromParent"])
		}
		if _, hasExpiry := entry["expiresAt"]; hasExpiry {
			t.Errorf("%s.expiresAt should be omitted for admin bypass", slug)
		}
		technical, _ := entry["technical"].(map[string]any)
		if technical["source"] != "admin" {
			t.Errorf("%s technical.source = %v, want admin", slug, technical["source"])
		}
	}
	// Admin capabilities are derived from role, never stored as grants.
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("admin capability_grants rows = %d, want 0 (bypass must stay synthetic)", n)
	}
}

// TestUserMeKeepsRealGrants proves the non-admin path is unchanged: only the
// stored effective grants are published, with their real source label.
func TestUserMeKeepsRealGrants(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "uc" + suffix
	password := "user catalog password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	grantCapability(t, pool, accountID, "contact:read", nil)

	loginOK(t, env, username, password)
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d, body %s", me.status, me.body)
	}
	caps := map[string]map[string]any{}
	for _, raw := range decode(t, me.body)["capabilities"].([]any) {
		entry := raw.(map[string]any)
		caps[entry["slug"].(string)] = entry
	}
	entry, ok := caps["contact:read"]
	if !ok {
		t.Fatalf("granted capability missing from me: %s", me.body)
	}
	if entry["source"] != "manual" || entry["sourceLabel"] != "手动授予" {
		t.Errorf("contact:read source = %v (%v), want manual/手动授予", entry["source"], entry["sourceLabel"])
	}
	for _, slug := range []string{"contact:write", "contact:manage", "domains:read"} {
		if _, ok := caps[slug]; ok {
			t.Errorf("ungranted capability %s leaked into me: %s", slug, me.body)
		}
	}
}
