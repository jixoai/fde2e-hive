package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestDomainScopeGrantsMigration049 pins migration 0049:
//   - domains:* capability_definitions are backfilled realm_scope='internal'
//     (Down restores 'both');
//   - stale external domains:* capability_grants (and any org domain grants)
//     are cleaned;
//   - only the direct capability_grant_domain_scopes table exists (the org
//     scope table is intentionally absent because org grants reject
//     internal-only capabilities); CHECK constraint on domain_scope;
//   - domain-only capability trigger, ON DELETE CASCADE cleanup, unchanged
//     UNIQUE(account_id, capability_slug) behavior;
//   - the capability_slug-change defense trigger rejects moving a grant that
//     carries scope rows to a non-domains capability;
//   - clean reversible Down (recreates the original org scope table for
//     symmetry) and re-Up.
func TestDomainScopeGrantsMigration049(t *testing.T) {
	dbURL := migrationTestDB(t, 48)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0049: domains:* is 'both' (0040 seed), scope tables absent.
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'domains:read'`); got != "both" {
		t.Fatalf("pre-0049 domains:read realm_scope = %s, want both", got)
	}
	if tableExists(t, pool, "capability_grant_domain_scopes") || tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Fatal("domain scope tables exist before 0049")
	}

	// Seed an internal human account with a domains:read direct grant, an
	// external human account with a stale domains:read grant, and an external
	// org with a domains:write org grant (possible before 0049 because 0040
	// seeded them 'both').
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('scope049user', 'scope049user', 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	var externalID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('scope049ext', 'scope049ext', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&externalID); err != nil {
		t.Fatalf("insert external account: %v", err)
	}
	mustExec(t, pool, `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid, 'domains:read', 'manual')`, accountID)
	mustExec(t, pool, `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid, 'domains:read', 'manual')`, externalID)
	var orgID string
	tx, txErr := pool.Begin(ctx)
	if txErr != nil {
		t.Fatalf("begin org tx: %v", txErr)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO orgs (name, owner_account_id) VALUES ('ScopeOrg049', $1::uuid) RETURNING id::text`, externalID).Scan(&orgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, orgID, externalID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert owner member: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	mustExec(t, pool, `INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, 'domains:write', 'manual')`, orgID)

	applyMigrationsAfter(t, dbURL, 49)

	// domains:* realm_scope backfilled to internal; external and org stale grants
	// cleaned; internal direct grant preserved.
	for _, slug := range []string{"domains:read", "domains:write", "domains:release"} {
		if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = $1`, slug); got != "internal" {
			t.Errorf("after 0049 %s realm_scope = %s, want internal", slug, got)
		}
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug LIKE 'domains:%'`, externalID); n != 0 {
		t.Errorf("external stale domains grants after 0049 = %d, want 0", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM org_capability_grants WHERE capability_slug LIKE 'domains:%'`); n != 0 {
		t.Errorf("org domains grants after 0049 = %d, want 0", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'domains:read'`, accountID); n != 1 {
		t.Errorf("internal domains grant after 0049 = %d, want 1 preserved", n)
	}

	// Direct scope table exists; org scope table is permanently absent.
	if !tableExists(t, pool, "capability_grant_domain_scopes") {
		t.Fatal("capability_grant_domain_scopes missing after 0049")
	}
	if tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Fatal("org_capability_grant_domain_scopes must not exist after 0049")
	}

	var grantID string
	if err := pool.QueryRow(ctx, `
		SELECT id::text FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'domains:read'`, accountID).Scan(&grantID); err != nil {
		t.Fatalf("load grant: %v", err)
	}

	// CHECK negative cases: wildcard, uppercase, single label, empty label,
	// underscore, path, leading/trailing hyphen, empty string.
	for _, bad := range []string{
		"*.example.com", "**.example.com", "EXAMPLE.com", "singlelabel",
		"bad_label..com", "example.com/a", "-example.com", "example-.com", "",
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope)
			VALUES ($1::uuid, $2)`, grantID, bad); err == nil {
			t.Errorf("domain_scope %q accepted, want CHECK violation", bad)
		}
	}
	// Path format (leading dot / empty labels) also rejected.
	for _, bad := range []string{".example.com", "example..com", "example.com."} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope)
			VALUES ($1::uuid, $2)`, grantID, bad); err == nil {
			t.Errorf("domain_scope %q accepted, want CHECK violation", bad)
		}
	}
	// Valid scopes accepted.
	mustExec(t, pool, `INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'example.com'), ($1::uuid, 'qaq.example.com')`, grantID)
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grant_domain_scopes WHERE grant_id = $1::uuid`, grantID); n != 2 {
		t.Fatalf("scope rows = %d, want 2", n)
	}

	// Trigger: non-domains capability cannot carry scopes.
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'chat.basic', 'manual')`, accountID); err != nil {
		t.Fatalf("insert chat.basic grant: %v", err)
	}
	var chatGrantID string
	if err := pool.QueryRow(ctx, `
		SELECT id::text FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'chat.basic'`, accountID).Scan(&chatGrantID); err != nil {
		t.Fatalf("load chat grant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope)
		VALUES ($1::uuid, 'example.com')`, chatGrantID); err == nil {
		t.Error("non-domains capability accepted a domain scope row, want trigger violation")
	}

	// Defense trigger: a grant carrying scope rows cannot change capability_slug
	// to a non-domains capability.
	if _, err := pool.Exec(ctx, `
		UPDATE capability_grants SET capability_slug = 'tunnels:read' WHERE id = $1::uuid`, grantID); err == nil {
		t.Error("grant carrying domain scopes changed capability_slug to tunnels:read, want trigger violation")
	}
	if got := queryString(t, pool, `SELECT capability_slug FROM capability_grants WHERE id = $1::uuid`, grantID); got != "domains:read" {
		t.Errorf("capability_slug after rejected update = %s, want domains:read", got)
	}

	// Existing UNIQUE(account_id, capability_slug) semantics unchanged.
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual')`, accountID); !isUniqueViolation(err) {
		t.Errorf("duplicate (account_id, capability_slug) error = %v, want unique violation", err)
	}
	// ON CONFLICT upsert still works and keeps the grant row id (scope rows stay attached).
	mustExec(t, pool, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual')
		ON CONFLICT (account_id, capability_slug) DO UPDATE SET source = EXCLUDED.source`, accountID)
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grant_domain_scopes WHERE grant_id = $1::uuid`, grantID); n != 2 {
		t.Errorf("scope rows after upsert = %d, want 2", n)
	}

	// Deleting the direct grant cascades its scope rows.
	mustExec(t, pool, `DELETE FROM capability_grants WHERE id = $1::uuid`, grantID)
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grant_domain_scopes WHERE grant_id = $1::uuid`, grantID); n != 0 {
		t.Errorf("direct scope rows after grant delete = %d, want 0", n)
	}

	// Down 0049 (0048 remains applied) drops triggers/functions/tables cleanly,
	// restores domains:* realm_scope='both', and recreates the org scope table
	// for rollback symmetry.
	conn, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("open isolated db: %v", err)
	}
	defer conn.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS,
		goose.WithTableName("hive_schema_migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatalf("build goose provider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 48); err != nil {
		t.Fatalf("down to 48: %v", err)
	}
	if tableExists(t, pool, "capability_grant_domain_scopes") {
		t.Error("capability_grant_domain_scopes still exists after Down 0049")
	}
	if !tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Error("org_capability_grant_domain_scopes not recreated by Down 0049")
	}
	for _, fn := range []string{"capability_grant_domain_scopes_validate", "capability_grants_guard_domain_scopes"} {
		if n := queryInt(t, pool, `SELECT count(*) FROM pg_proc WHERE proname = $1`, fn); n != 0 {
			t.Errorf("function %s still exists after Down 0049", fn)
		}
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM pg_proc WHERE proname = 'org_capability_grant_domain_scopes_validate'`); n != 1 {
		t.Errorf("org_capability_grant_domain_scopes_validate after Down 0049 = %d, want 1 (recreated)", n)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'domains:read'`); got != "both" {
		t.Errorf("after Down 0049 domains:read realm_scope = %s, want both", got)
	}
	if _, err := provider.UpTo(ctx, 49); err != nil {
		t.Fatalf("re-apply 0049: %v", err)
	}
	if !tableExists(t, pool, "capability_grant_domain_scopes") {
		t.Error("capability_grant_domain_scopes missing after re-apply 0049")
	}
	if tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Error("org_capability_grant_domain_scopes still exists after re-apply 0049")
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'domains:read'`); got != "internal" {
		t.Errorf("after re-apply 0049 domains:read realm_scope = %s, want internal", got)
	}
}
