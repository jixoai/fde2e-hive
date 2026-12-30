package db_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// TestEffectiveDomainScopeRowsQuery pins the DB-side resolution behind domain
// scope enforcement and /me domainScopes: own + org inherited domains:* grants
// with their scope rows, scope-less grants yielding a NULL scope marker
// (unrestricted), expired/own shadowing rules, and direct scope rows for the
// admin capability payload. HTTP enforcement for org inheritance is exercised
// at this query level because org memberships only accept external human
// accounts (0041 trigger), and domain APIs are internal-only.
func TestEffectiveDomainScopeRowsQuery(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "do"), "user", "active", "external", "human")
	memberID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "dm"), "user", "active", "external", "human")
	var orgID string
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO orgs (name, owner_account_id) VALUES ($1, $2::uuid) RETURNING id::text`,
		"Scope Org "+suffix, ownerID).Scan(&orgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org: %v", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'member')`,
		orgID, ownerID, memberID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org members: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID)
	})

	// Org grants: domains:read with two scopes; domains:write with no scope row
	// (legacy unrestricted).
	var orgReadGrant, orgWriteGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO org_capability_grants (org_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual') RETURNING id::text`, orgID).Scan(&orgReadGrant); err != nil {
		t.Fatalf("insert org read grant: %v", err)
	}
	for _, scope := range []string{"example.com", "qaq.example.com"} {
		mustExec(t, pool, `INSERT INTO org_capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, $2)`, orgReadGrant, scope)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO org_capability_grants (org_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:write', 'manual') RETURNING id::text`, orgID).Scan(&orgWriteGrant); err != nil {
		t.Fatalf("insert org write grant: %v", err)
	}
	_ = orgWriteGrant

	// Direct (member) grant for domains:read with its own scope row: shadows the
	// org read grant for the same slug, so only org.example.org shows up.
	var ownReadGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual') RETURNING id::text`, memberID).Scan(&ownReadGrant); err != nil {
		t.Fatalf("insert member read grant: %v", err)
	}
	mustExec(t, pool, `INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'own.example.org')`, ownReadGrant)

	// Direct write grant with a scope: both own write (covered) and org write
	// (unrestricted) are effective for domains:write (org only shadowed per slug).
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:write', 'manual')`, memberID); err != nil {
		t.Fatalf("insert member write grant: %v", err)
	}
	var ownWriteGrant string
	if err := pool.QueryRow(ctx, `
		SELECT id::text FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'domains:write'`, memberID).Scan(&ownWriteGrant); err != nil {
		t.Fatalf("load member write grant: %v", err)
	}
	mustExec(t, pool, `INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'write.example.org')`, ownWriteGrant)

	// Expired own grant must not shadow org grant for another slug: add
	// domains:release org grant + expired own release row.
	var orgReleaseGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO org_capability_grants (org_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:release', 'manual') RETURNING id::text`, orgID).Scan(&orgReleaseGrant); err != nil {
		t.Fatalf("insert org release grant: %v", err)
	}
	mustExec(t, pool, `INSERT INTO org_capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'release.example.org')`, orgReleaseGrant)
	past := time.Now().Add(-time.Hour).UTC()
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source, expires_at)
		VALUES ($1::uuid, 'domains:release', 'manual', $2)`, memberID, past); err != nil {
		t.Fatalf("insert expired own release: %v", err)
	}

	rows, err := q.ListEffectiveDomainScopeRows(ctx, memberID)
	if err != nil {
		t.Fatalf("ListEffectiveDomainScopeRows: %v", err)
	}
	type key struct {
		slug    string
		scope   string
		inherit bool
	}
	got := make([]key, 0, len(rows))
	for _, row := range rows {
		scope := "<null>"
		if row.DomainScope != nil {
			scope = *row.DomainScope
		}
		got = append(got, key{slug: row.Slug, scope: scope, inherit: row.Inherited})
	}
	sort.Slice(got, func(i, j int) bool {
		if got[i].slug != got[j].slug {
			return got[i].slug < got[j].slug
		}
		if got[i].inherit != got[j].inherit {
			return !got[i].inherit
		}
		return got[i].scope < got[j].scope
	})
	// Own unexpired grants shadow the org grant per slug: own read and own
	// write replace the org rows (the org write grant is unrestricted, but it is
	// shadowed here so it does not appear). Expired own release doesn't shadow,
	// so the org release scope shows up.
	want := []key{
		{"domains:read", "own.example.org", false},
		{"domains:release", "release.example.org", true},
		{"domains:write", "write.example.org", false},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}

	// A member with no own grants inherits the org rows directly: the org write
	// grant has no scope rows and yields a NULL marker (unrestricted).
	pureID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "dp"), "user", "active", "external", "human")
	tx2, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Exec(ctx,
		`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, orgID, pureID); err != nil {
		_ = tx2.Rollback(ctx)
		t.Fatalf("insert pure member: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatalf("commit pure member: %v", err)
	}
	pureRows, err := q.ListEffectiveDomainScopeRows(ctx, pureID)
	if err != nil {
		t.Fatalf("ListEffectiveDomainScopeRows(pure): %v", err)
	}
	pureGot := make([]key, 0, len(pureRows))
	for _, row := range pureRows {
		scope := "<null>"
		if row.DomainScope != nil {
			scope = *row.DomainScope
		}
		pureGot = append(pureGot, key{slug: row.Slug, scope: scope, inherit: true})
	}
	pureWant := []key{
		{"domains:read", "example.com", true},
		{"domains:read", "qaq.example.com", true},
		{"domains:release", "release.example.org", true},
		{"domains:write", "<null>", true},
	}
	if len(pureGot) != len(pureWant) {
		t.Fatalf("pure rows = %#v, want %#v", pureGot, pureWant)
	}
	pureGotSorted := append([]key(nil), pureGot...)
	sort.Slice(pureGotSorted, func(i, j int) bool {
		if pureGotSorted[i].slug != pureGotSorted[j].slug {
			return pureGotSorted[i].slug < pureGotSorted[j].slug
		}
		return pureGotSorted[i].scope < pureGotSorted[j].scope
	})
	if pureGotSorted[0].scope != "example.com" || pureGotSorted[1].scope != "qaq.example.com" ||
		pureGotSorted[2].scope != "release.example.org" || pureGotSorted[3].scope != "<null>" {
		t.Errorf("pure sorted = %#v", pureGotSorted)
	}

	// Direct scope rows: only grants carrying scope rows appear (read + write),
	// never the expired un-scoped release grant or the org rows.
	direct, err := q.ListDirectDomainScopeRows(ctx, memberID)
	if err != nil {
		t.Fatalf("ListDirectDomainScopeRows: %v", err)
	}
	directBySlug := map[string][]string{}
	for _, row := range direct {
		directBySlug[row.Slug] = append(directBySlug[row.Slug], row.DomainScope)
	}
	if len(directBySlug) != 2 || len(directBySlug["domains:read"]) != 1 || directBySlug["domains:read"][0] != "own.example.org" ||
		len(directBySlug["domains:write"]) != 1 || directBySlug["domains:write"][0] != "write.example.org" {
		t.Errorf("direct scopes = %v", directBySlug)
	}
}
