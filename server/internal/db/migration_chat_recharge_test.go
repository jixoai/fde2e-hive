package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestChatRechargeMigration054 pins migration 0054: chat_recharge_orders table
// shape (unique pay order / merchant order, status CHECK, idempotency unique
// index) and the widened points_ledger reason CHECK ('recharge') plus its
// uniqueness backstop, with a reversible Down.
func TestChatRechargeMigration054(t *testing.T) {
	dbURL := migrationTestDB(t, 53)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if columnExists(t, pool, "chat_recharge_orders", "id") {
		t.Fatal("chat_recharge_orders exists before 0054")
	}
	// Before 0054 only transfer/payment are allowed ledger reasons.
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig054user', 'mig054user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 100, 100, 'recharge', 'pre-054')`, accountID); err == nil {
		t.Fatal("points_ledger accepted reason='recharge' before 0054")
	}

	applyMigrationsAfter(t, dbURL, 54)
	for _, col := range []string{"account_id", "pack_id", "pack_title", "credits_cents", "price_cents", "pay_order_id", "pay_app_id", "merchant_order_no", "status", "idempotency_key", "credited_at", "credited_balance_after_cents"} {
		if !columnExists(t, pool, "chat_recharge_orders", col) {
			t.Fatalf("chat_recharge_orders.%s missing after 0054", col)
		}
	}
	// reason='recharge' is accepted and uniquely keyed by ref_id.
	mustExec(t, pool, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 500, 500, 'recharge', 'ref-1')`, accountID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 500, 1000, 'recharge', 'ref-1')`, accountID); err == nil {
		t.Fatal("duplicate recharge ref_id accepted, want unique violation")
	}
	// Invalid reason still rejected.
	if _, err := pool.Exec(ctx, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 1, 1, 'bonus', 'ref-2')`, accountID); err == nil {
		t.Fatal("invalid ledger reason accepted")
	}

	// chat_recharge_orders status CHECK: only pending/credited.
	orderID := "11111111-1111-4111-8111-111111111111"
	payOrderID := "22222222-2222-4222-8222-222222222222"
	appID := "33333333-3333-4333-8333-333333333333"
	mustExec(t, pool, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no, status)
		VALUES ($1::uuid, $2::uuid, 'p100', '100 积分', 100, 1000, $3::uuid, $4::uuid, 'chr_abcdef0123456789abcdef01', 'pending')`,
		orderID, accountID, payOrderID, appID)
	if _, err := pool.Exec(ctx, `UPDATE chat_recharge_orders SET status = 'failed' WHERE id = $1::uuid`, orderID); err == nil {
		t.Fatal("invalid recharge status accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE chat_recharge_orders SET status = 'credited', credited_at = now(), credited_balance_after_cents = 100 WHERE id = $1::uuid`, orderID); err != nil {
		t.Fatalf("mark credited: %v", err)
	}
	// Duplicate pay_order_id rejected.
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no)
		VALUES ('44444444-4444-4444-8444-444444444444', $1::uuid, 'p100', '100 积分', 100, 1000, $2::uuid, $3::uuid, 'chr_abcdef0123456789abcdef02')`,
		accountID, payOrderID, appID); err == nil {
		t.Fatal("duplicate pay_order_id accepted")
	}

	// Down 0054 restores the pre-0054 reason set and drops the table.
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
	// The recharge ledger row blocks restoring the narrow CHECK; delete it first
	// (mirrors an operator rolling back a feature with no recharge history).
	mustExec(t, pool, `DELETE FROM points_ledger WHERE reason = 'recharge'`)
	if _, err := provider.DownTo(ctx, 53); err != nil {
		t.Fatalf("down to 53: %v", err)
	}
	if columnExists(t, pool, "chat_recharge_orders", "id") {
		t.Error("chat_recharge_orders still exists after Down 0054")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO points_ledger (account_id, delta_cents, balance_after_cents, reason, ref_id)
		VALUES ($1::uuid, 1, 1, 'recharge', 'ref-3')`, accountID); err == nil {
		t.Error("points_ledger accepted reason='recharge' after Down 0054")
	}
	if _, err := provider.UpTo(ctx, 54); err != nil {
		t.Fatalf("re-apply 0054: %v", err)
	}
	if !columnExists(t, pool, "chat_recharge_orders", "id") {
		t.Error("chat_recharge_orders missing after re-apply 0054")
	}
}
