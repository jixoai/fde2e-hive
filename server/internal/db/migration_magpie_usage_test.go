package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMagpieUsageSyncMigration050 pins migration 0050: the four cache columns
// on magpie_user_keys with their defaults/CHECKs, existing rows defaulting to
// quotas_enabled=false / used_cents=0 / remaining_cents NULL / usage_synced_at
// NULL, and a reversible Down.
func TestMagpieUsageSyncMigration050(t *testing.T) {
	dbURL := migrationTestDB(t, 46)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0050 the cache columns do not exist.
	for _, col := range []string{"quotas_enabled", "used_cents", "remaining_cents", "usage_synced_at"} {
		if columnExists(t, pool, "magpie_user_keys", col) {
			t.Fatalf("magpie_user_keys.%s exists before 0050", col)
		}
	}

	applyMigrationsAfter(t, dbURL, 50)
	for _, col := range []string{"quotas_enabled", "used_cents", "remaining_cents", "usage_synced_at"} {
		if !columnExists(t, pool, "magpie_user_keys", col) {
			t.Fatalf("magpie_user_keys.%s missing after 0050", col)
		}
	}

	// Seed a service and a binding using only pre-0050 columns; the new columns
	// must take their documented defaults.
	var accountID, serviceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig050user', 'mig050user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO magpie_services (slug, name, base_url, web_key_sealed)
		VALUES ('mig050', 'mig050', 'https://magpie.example.test', '\x01')
		RETURNING id::text`).Scan(&serviceID); err != nil {
		t.Fatalf("insert magpie service: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
		VALUES ($1::uuid, $2::uuid, 'mk-mig050', 'mk-mig050', 'sk-…050', '\x01', 'normal', 500)`, accountID, serviceID)

	var quotas bool
	var used int
	var remaining sql.NullInt64
	var synced sql.NullTime
	if err := pool.QueryRow(ctx, `
		SELECT quotas_enabled, used_cents, remaining_cents, usage_synced_at
		FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID,
	).Scan(&quotas, &used, &remaining, &synced); err != nil {
		t.Fatalf("read defaults: %v", err)
	}
	if quotas || used != 0 || remaining.Valid || synced.Valid {
		t.Errorf("defaults = quotas:%v used:%d remaining:%v synced:%v, want false/0/NULL/NULL", quotas, used, remaining, synced)
	}

	// Cache columns accept valid values; negative used/remaining are refused.
	mustExec(t, pool, `
		UPDATE magpie_user_keys SET quotas_enabled = true, used_cents = 123, remaining_cents = 377, usage_synced_at = now()
		WHERE account_id = $1::uuid`, accountID)
	if _, err := pool.Exec(ctx, `UPDATE magpie_user_keys SET used_cents = -1 WHERE account_id = $1::uuid`, accountID); err == nil {
		t.Error("negative used_cents accepted, want check violation")
	}
	if _, err := pool.Exec(ctx, `UPDATE magpie_user_keys SET remaining_cents = -1 WHERE account_id = $1::uuid`, accountID); err == nil {
		t.Error("negative remaining_cents accepted, want check violation")
	}

	// Down 0050 drops the columns; re-applying restores them.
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
	if _, err := provider.DownTo(ctx, 46); err != nil {
		t.Fatalf("down to 46: %v", err)
	}
	for _, col := range []string{"quotas_enabled", "used_cents", "remaining_cents", "usage_synced_at"} {
		if columnExists(t, pool, "magpie_user_keys", col) {
			t.Errorf("magpie_user_keys.%s still exists after Down 0050", col)
		}
	}
	if _, err := provider.UpTo(ctx, 50); err != nil {
		t.Fatalf("re-apply 0050: %v", err)
	}
	if !columnExists(t, pool, "magpie_user_keys", "quotas_enabled") {
		t.Error("magpie_user_keys.quotas_enabled missing after re-apply 0050")
	}
}
