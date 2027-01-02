package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestCloudResourceUCloudMigration065 pins migration 0065: the cloud capability
// group ('云资源', sort 18) and the two definitions cloud:read (read/internal)
// and cloud:operate (write/internal) are seeded, with no default grants, and
// Down removes them cleanly.
func TestCloudResourceUCloudMigration065(t *testing.T) {
	dbURL := migrationTestDB(t, 64)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0065 the cloud group/definitions do not exist.
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_groups WHERE key = 'cloud'`); got != 0 {
		t.Fatalf("cloud group exists before 0065: %d", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_definitions WHERE group_key = 'cloud'`); got != 0 {
		t.Fatalf("cloud definitions exist before 0065: %d", got)
	}

	applyMigrationsAfter(t, dbURL, 65)

	if got := queryString(t, pool, `SELECT name FROM capability_groups WHERE key = 'cloud'`); got != "云资源" {
		t.Errorf("cloud group name = %q, want 云资源", got)
	}
	if got := queryInt(t, pool, `SELECT sort_order FROM capability_groups WHERE key = 'cloud'`); got != 18 {
		t.Errorf("cloud group sort_order = %d, want 18", got)
	}
	if got := queryString(t, pool, `SELECT risk FROM capability_definitions WHERE slug = 'cloud:read'`); got != "read" {
		t.Errorf("cloud:read risk = %q, want read", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'cloud:read'`); got != "internal" {
		t.Errorf("cloud:read realm_scope = %q, want internal", got)
	}
	if got := queryString(t, pool, `SELECT risk FROM capability_definitions WHERE slug = 'cloud:operate'`); got != "write" {
		t.Errorf("cloud:operate risk = %q, want write", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'cloud:operate'`); got != "internal" {
		t.Errorf("cloud:operate realm_scope = %q, want internal", got)
	}
	// No default grant backfill: cloud:* is explicit-grant-only (admin bypass).
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_grants WHERE capability_slug IN ('cloud:read', 'cloud:operate')`); got != 0 {
		t.Errorf("cloud grants backfilled = %d, want 0", got)
	}

	// Down removes definitions and group, after clearing any grant rows.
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
	if _, err := provider.DownTo(ctx, 64); err != nil {
		t.Fatalf("down to 64: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_groups WHERE key = 'cloud'`); got != 0 {
		t.Errorf("cloud group remains after down: %d", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_definitions WHERE slug IN ('cloud:read', 'cloud:operate')`); got != 0 {
		t.Errorf("cloud definitions remain after down: %d", got)
	}
	// Re-applying 0065 is idempotent.
	if _, err := provider.UpTo(ctx, 65); err != nil {
		t.Fatalf("re-apply 0065: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM capability_definitions WHERE group_key = 'cloud'`); got != 2 {
		t.Errorf("re-applied cloud definitions = %d, want 2", got)
	}
}
