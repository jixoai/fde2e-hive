package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestZeroStorageMigration055 pins migration 0055: it drops the old
// zero-storage tables (trade_orders/trade_products/trade_intents/
// trade_account_keys/message_keys/event_subscriptions/event_log), adds
// points_ledger.memo, deletes old audit facts, and its Down rebuilds empty
// tables and removes memo while keeping points_ledger.
func TestMigration0055ZeroStorageComm(t *testing.T) {
	dbURL := migrationTestDB(t, 54)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0055 all legacy tables exist and points_ledger has no memo column.
	for _, table := range []string{
		"trade_orders", "trade_products", "trade_intents", "trade_account_keys",
		"message_keys", "event_subscriptions", "event_log",
	} {
		if !tableExists(t, pool, table) {
			t.Fatalf("%s missing before 0055", table)
		}
	}
	if columnExists(t, pool, "points_ledger", "memo") {
		t.Fatal("points_ledger.memo exists before 0055")
	}

	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig055user', 'mig055user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	// Old audit facts written by the removed trade/message-key flows.
	// Note: migration 0046 adds audit_events.result; the baseline insert works.
	mustExec(t, pool, `INSERT INTO audit_events (actor_name, event_type) VALUES ('legacy', 'trade.transfer.create')`)
	mustExec(t, pool, `INSERT INTO audit_events (actor_name, event_type) VALUES ('legacy', 'message_key.register')`)
	mustExec(t, pool, `INSERT INTO audit_events (actor_name, event_type) VALUES ('legacy', 'chat.login.ok')`)
	// A ledger row survives the migration (memo defaults to '').
	mustExec(t, pool, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 100, 100, 'transfer', 'pre-055')`, accountID)

	applyMigrationsAfter(t, dbURL, 55)

	for _, table := range []string{
		"trade_orders", "trade_products", "trade_intents", "trade_account_keys",
		"message_keys", "event_subscriptions", "event_log",
	} {
		if tableExists(t, pool, table) {
			t.Errorf("%s still exists after 0055 Up", table)
		}
	}
	if !columnExists(t, pool, "points_ledger", "memo") {
		t.Fatal("points_ledger.memo missing after 0055 Up")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM points_ledger WHERE ref_id = 'pre-055' AND memo = ''`); got != 1 {
		t.Errorf("pre-055 ledger row with default memo = %d, want 1", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type LIKE 'trade.%' OR event_type LIKE 'message_key.%'`); got != 0 {
		t.Errorf("legacy audit rows after 0055 = %d, want 0", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'chat.login.ok'`); got != 1 {
		t.Errorf("unrelated audit rows after 0055 = %d, want 1", got)
	}
	// memo is capped at 200 chars.
	if _, err := pool.Exec(ctx, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id, memo)
		VALUES ($1::uuid, 1, 1, 'transfer', 'long-memo', repeat('a', 201))`, accountID); err == nil {
		t.Error("points_ledger accepted a 201-char memo")
	}

	// Down 0055: drops memo, recreates empty legacy tables; points_ledger and
	// its rows survive.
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
	if _, err := provider.DownTo(ctx, 54); err != nil {
		t.Fatalf("down to 54: %v", err)
	}
	if columnExists(t, pool, "points_ledger", "memo") {
		t.Error("points_ledger.memo still exists after Down 0055")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM points_ledger WHERE ref_id = 'pre-055'`); got != 1 {
		t.Error("Down 0055 deleted points_ledger rows")
	}
	for _, table := range []string{
		"trade_orders", "trade_products", "trade_intents", "trade_account_keys",
		"message_keys", "event_subscriptions", "event_log",
	} {
		if !tableExists(t, pool, table) {
			t.Errorf("%s missing after Down 0055", table)
		}
		if got := queryInt(t, pool, `SELECT count(*) FROM `+table); got != 0 {
			t.Errorf("%s rows after Down 0055 = %d, want 0", table, got)
		}
	}
	// Re-apply 0055 is clean.
	if _, err := provider.UpTo(ctx, 55); err != nil {
		t.Fatalf("re-apply 0055: %v", err)
	}
	if tableExists(t, pool, "event_log") {
		t.Error("event_log still exists after re-applying 0055")
	}
	if !columnExists(t, pool, "points_ledger", "memo") {
		t.Error("points_ledger.memo missing after re-applying 0055")
	}
}
