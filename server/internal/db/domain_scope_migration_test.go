package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestDomainScopeGrantsMigration049 pins migration 0049:
// two scope join tables keyed by grant row, CHECK constraint on domain_scope,
// domain-only capability trigger, ON DELETE CASCADE cleanup, unchanged
// UNIQUE(account_id, capability_slug) behavior and clean reversible Down.
func TestDomainScopeGrantsMigration049(t *testing.T) {
	dbURL := migrationTestDB(t, 48)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "capability_grant_domain_scopes") || tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Fatal("domain scope tables exist before 0049")
	}
	applyMigrationsAfter(t, dbURL, 49)
	if !tableExists(t, pool, "capability_grant_domain_scopes") || !tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Fatal("domain scope tables missing after 0049")
	}

	// Seed an internal human account + a domains:read direct grant.
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('scope049user', 'scope049user', 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	var grantID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:read', 'manual') RETURNING id::text`, accountID).Scan(&grantID); err != nil {
		t.Fatalf("insert grant: %v", err)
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

	// Org scope table: cascade + domain-only trigger.
	var ownerID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('scope049owner', 'scope049owner', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	var orgID string
	tx, txErr := pool.Begin(ctx)
	if txErr != nil {
		t.Fatalf("begin org tx: %v", txErr)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO orgs (name, owner_account_id) VALUES ('ScopeOrg049', $1::uuid) RETURNING id::text`, ownerID).Scan(&orgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, orgID, ownerID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert owner member: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	var orgGrantID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO org_capability_grants (org_id, capability_slug, source)
		VALUES ($1::uuid, 'domains:write', 'manual') RETURNING id::text`, orgID).Scan(&orgGrantID); err != nil {
		t.Fatalf("insert org grant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO org_capability_grant_domain_scopes (grant_id, domain_scope)
		VALUES ($1::uuid, 'bad_scope.com')`, orgGrantID); err == nil {
		t.Error("org scope accepted invalid domain_scope, want CHECK violation")
	}
	mustExec(t, pool, `INSERT INTO org_capability_grant_domain_scopes (grant_id, domain_scope) VALUES ($1::uuid, 'org.example.com')`, orgGrantID)
	if n := queryInt(t, pool, `SELECT count(*) FROM org_capability_grant_domain_scopes WHERE grant_id = $1::uuid`, orgGrantID); n != 1 {
		t.Fatalf("org scope rows = %d, want 1", n)
	}
	// Deleting the org grant cascades its scope rows.
	mustExec(t, pool, `DELETE FROM org_capability_grants WHERE id = $1::uuid`, orgGrantID)
	if n := queryInt(t, pool, `SELECT count(*) FROM org_capability_grant_domain_scopes WHERE grant_id = $1::uuid`, orgGrantID); n != 0 {
		t.Errorf("org scope rows after grant delete = %d, want 0", n)
	}

	// Deleting the direct grant cascades its scope rows.
	mustExec(t, pool, `DELETE FROM capability_grants WHERE id = $1::uuid`, grantID)
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grant_domain_scopes WHERE grant_id = $1::uuid`, grantID); n != 0 {
		t.Errorf("direct scope rows after grant delete = %d, want 0", n)
	}

	// Down 0049 (0048 remains applied) drops triggers/functions/tables cleanly.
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
	if tableExists(t, pool, "capability_grant_domain_scopes") || tableExists(t, pool, "org_capability_grant_domain_scopes") {
		t.Error("domain scope tables still exist after Down 0049")
	}
	for _, fn := range []string{"capability_grant_domain_scopes_validate", "org_capability_grant_domain_scopes_validate"} {
		if n := queryInt(t, pool, `SELECT count(*) FROM pg_proc WHERE proname = $1`, fn); n != 0 {
			t.Errorf("function %s still exists after Down 0049", fn)
		}
	}
	if _, err := provider.UpTo(ctx, 49); err != nil {
		t.Fatalf("re-apply 0049: %v", err)
	}
	if !tableExists(t, pool, "capability_grant_domain_scopes") {
		t.Error("domain scope tables missing after re-apply 0049")
	}
}
