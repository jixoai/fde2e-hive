package db_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// TestEffectiveDomainScopeRowsQuery pins the DB-side resolution behind domain
// scope enforcement and /me domainScopes: direct unexpired domains:* grants
// with their scope rows, scope-less grants yielding a NULL scope marker
// (unrestricted), expired grants excluded, and direct scope rows for the admin
// capability payload. Domain management is internal-only and org grants reject
// internal-only capabilities (0041 trigger), so there is no org inheritance in
// this query.
func TestEffectiveDomainScopeRowsQuery(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	memberID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "dm"), "user", "active", "internal", "human")

	// Direct domains:read grant with two scopes.
	var ownReadGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual') RETURNING id::text`, memberID).Scan(&ownReadGrant); err != nil {
		t.Fatalf("insert member read grant: %v", err)
	}
	for _, scope := range []string{"example.com", "qaq.example.com"} {
		mustExec(t, pool, `INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, $2)`, ownReadGrant, scope)
	}

	// Direct domains:write grant with a scope.
	var ownWriteGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:write', 'manual') RETURNING id::text`, memberID).Scan(&ownWriteGrant); err != nil {
		t.Fatalf("insert member write grant: %v", err)
	}
	mustExec(t, pool, `INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'write.example.org')`, ownWriteGrant)

	// Direct domains:release grant with no scope rows (legacy unrestricted) ->
	// one NULL scope marker row.
	var ownReleaseGrant string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:release', 'manual') RETURNING id::text`, memberID).Scan(&ownReleaseGrant); err != nil {
		t.Fatalf("insert member release grant: %v", err)
	}
	_ = ownReleaseGrant

	// Expired direct domains:write grant must be excluded (UNIQUE(account_id,
	// capability_slug) means we add it on a second account instead of updating).
	expiredID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "dx"), "user", "active", "internal", "human")
	past := time.Now().Add(-time.Hour).UTC()
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source, expires_at)
		VALUES ($1::uuid, 'domains:write', 'manual', $2)`, expiredID, past); err != nil {
		t.Fatalf("insert expired write: %v", err)
	}
	if expiredRows, expErr := q.ListEffectiveDomainScopeRows(ctx, expiredID); expErr != nil {
		t.Fatalf("ListEffectiveDomainScopeRows(expired): %v", expErr)
	} else if len(expiredRows) != 0 {
		t.Errorf("expired grant rows = %#v, want none", expiredRows)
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
		if row.Inherited {
			t.Errorf("row %s scope=%v inherited = true, want false (direct-only query)", row.Slug, row.DomainScope)
		}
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
		return got[i].scope < got[j].scope
	})
	want := []key{
		{"domains:read", "example.com", false},
		{"domains:read", "qaq.example.com", false},
		{"domains:release", "<null>", false},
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

	// Direct scope rows for the admin capability payload: only grants carrying
	// scope rows appear (read + write), never the scope-less release grant.
	direct, err := q.ListDirectDomainScopeRows(ctx, memberID)
	if err != nil {
		t.Fatalf("ListDirectDomainScopeRows: %v", err)
	}
	directBySlug := map[string][]string{}
	for _, row := range direct {
		directBySlug[row.Slug] = append(directBySlug[row.Slug], row.DomainScope)
	}
	if len(directBySlug) != 2 ||
		len(directBySlug["domains:read"]) != 2 || directBySlug["domains:read"][0] != "example.com" || directBySlug["domains:read"][1] != "qaq.example.com" ||
		len(directBySlug["domains:write"]) != 1 || directBySlug["domains:write"][0] != "write.example.org" {
		t.Errorf("direct scopes = %v", directBySlug)
	}
}
