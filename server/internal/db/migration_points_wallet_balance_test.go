package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestPointsWalletBalanceMigration061 pins migration 0061: balance_cents is
// redefined as the spendable wallet balance (COALESCE(old remaining_cents,
// max(old balance - used, 0))) and the remaining_cents column is dropped.
// Down restores remaining_cents (non-negative) and rewrites balance_cents as
// the limit approximation balance + used (capped at 100000000).
func TestPointsWalletBalanceMigration061(t *testing.T) {
	dbURL := migrationTestDB(t, 60)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0061 the remaining_cents column exists and balance_cents is the cap.
	if !columnExists(t, pool, "magpie_user_keys", "remaining_cents") {
		t.Fatal("magpie_user_keys.remaining_cents missing before 0061")
	}

	var accountID, serviceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig061user', 'mig061user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO magpie_services (slug, name, base_url, web_key_sealed)
		VALUES ('mig061', 'mig061', 'https://magpie.example.test', '\x01')
		RETURNING id::text`).Scan(&serviceID); err != nil {
		t.Fatalf("insert magpie service: %v", err)
	}

	// (a) cap 1000 / used 33 / remaining 967 -> balance 967.
	// (b) remaining NULL / balance 100 / used 30 -> balance 70 (fallback).
	// (c) balance 50 / used 80 / remaining NULL -> balance 0 (clamped).
	seed := func(suffix string, balance, used int, remaining any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
			VALUES ($1, $1, 'external', 'human', 'user', 'active', 'open')
			RETURNING id::text`, "mig061"+suffix).Scan(&id); err != nil {
			t.Fatalf("insert account %s: %v", suffix, err)
		}
		mustExec(t, pool, `
			INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents, used_cents, remaining_cents)
			VALUES ($1::uuid, $2::uuid, $3, $3, $3, '\x01', 'normal', $4, $5, $6)`,
			id, serviceID, "mk-mig061-"+suffix, balance, used, remaining)
		return id
	}
	idA := seed("a", 1000, 33, 967)
	idB := seed("b", 100, 30, nil)
	idC := seed("c", 50, 80, nil)

	applyMigrationsAfter(t, dbURL, 61)

	if columnExists(t, pool, "magpie_user_keys", "remaining_cents") {
		t.Fatal("magpie_user_keys.remaining_cents still exists after 0061")
	}
	wantA, wantB, wantC := 967, 70, 0
	for _, tc := range []struct {
		name string
		id   string
		want int
	}{
		{"a (remaining 967)", idA, wantA},
		{"b (fallback 100-30)", idB, wantB},
		{"c (clamped 50-80)", idC, wantC},
	} {
		if got := queryInt(t, pool, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, tc.id); got != tc.want {
			t.Errorf("%s balance_cents = %d, want %d", tc.name, got, tc.want)
		}
	}
	// used_cents is preserved as the usage cache.
	if got := queryInt(t, pool, `SELECT used_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, idA); got != 33 {
		t.Errorf("used_cents = %d, want 33", got)
	}
	// Updating the dropped column is now a schema error.
	if _, err := pool.Exec(ctx, `UPDATE magpie_user_keys SET remaining_cents = 1 WHERE account_id = $1::uuid`, idA); err == nil {
		t.Error("UPDATE remaining_cents succeeded; column should be dropped")
	}

	// Down restores remaining_cents with non-negative values and reverts
	// balance_cents to the limit approximation balance + used.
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
	if _, err := provider.DownTo(ctx, 60); err != nil {
		t.Fatalf("down to 60: %v", err)
	}
	if !columnExists(t, pool, "magpie_user_keys", "remaining_cents") {
		t.Fatal("magpie_user_keys.remaining_cents missing after Down 0061")
	}
	// Down: remaining = max(balance-used,0), balance = min(balance+used,1e8).
	if got := queryInt(t, pool, `SELECT remaining_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, idC); got != 0 {
		t.Errorf("down remaining_cents C = %d, want 0 (non-negative)", got)
	}
	if got := queryInt(t, pool, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, idA); got != 1000 {
		t.Errorf("down balance_cents A = %d, want 1000 (967+33)", got)
	}
	// Both columns are computed from the pre-Down row (balance 967, used 33):
	// remaining = max(967-33, 0) = 934.
	if got := queryInt(t, pool, `SELECT remaining_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, idA); got != 934 {
		t.Errorf("down remaining_cents A = %d, want 934 (max(967-33,0))", got)
	}
	// Re-applying 0061 is idempotent on the restored rows.
	if _, err := provider.UpTo(ctx, 61); err != nil {
		t.Fatalf("re-apply 0061: %v", err)
	}
	if got := queryInt(t, pool, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, idA); got != 934 {
		t.Errorf("re-applied balance_cents A = %d, want 934 (restored remaining)", got)
	}
}
