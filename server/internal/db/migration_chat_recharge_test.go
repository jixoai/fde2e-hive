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

	// Seed the pay_orders + pay_apps + pay_channels rows the new FKs reference.
	var channelID, appID, payOrderID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_channels (owner_account_id, kind, label, sealed_config)
		VALUES ($1::uuid, 'static_qr_alipay', 'mig054ch', '\x01')
		RETURNING id::text`, accountID).Scan(&channelID); err != nil {
		t.Fatalf("insert pay channel: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_apps (appid, name, owner_account_id, sealed_api_secret, api_secret_fingerprint, api_secret_prefix, webhook_key_fingerprint)
		VALUES ('app_mig054AppId123456', 'mig054app', $1::uuid, '\x01', repeat('a', 64), 'pp_api_mig', repeat('b', 64))
		RETURNING id::text`, accountID).Scan(&appID); err != nil {
		t.Fatalf("insert pay app: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', 'mig054-order', 1000, 1001, now() + interval '15 minutes', repeat('c', 64), repeat('d', 64))
		RETURNING id::text`, appID, channelID).Scan(&payOrderID); err != nil {
		t.Fatalf("insert pay order: %v", err)
	}

	applyMigrationsAfter(t, dbURL, 54)
	for _, col := range []string{"account_id", "pack_id", "pack_title", "credits_cents", "price_cents", "pay_order_id", "pay_app_id", "merchant_order_no", "status", "idempotency_key", "credited_at", "credited_balance_after_cents"} {
		if !columnExists(t, pool, "chat_recharge_orders", col) {
			t.Fatalf("chat_recharge_orders.%s missing after 0054", col)
		}
	}
	// price_cents is bigint and accepts the documented API maximum; credits is integer.
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no)
		VALUES ('55555555-5555-4555-8555-555555555555', $1::uuid, 'pbig', '大额', 1, 9999999998, $2::uuid, $3::uuid, 'chr_bigprice0123456789abcd')`,
		accountID, payOrderID, appID); err != nil {
		t.Fatalf("price_cents bigint max rejected: %v", err)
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
	var payOrderID2 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', 'mig054-order-2', 1000, 1001, now() + interval '15 minutes', repeat('e', 64), repeat('f', 64))
		RETURNING id::text`, appID, channelID).Scan(&payOrderID2); err != nil {
		t.Fatalf("insert second pay order: %v", err)
	}
	orderID := "11111111-1111-4111-8111-111111111111"
	mustExec(t, pool, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no, status)
		VALUES ($1::uuid, $2::uuid, 'p100', '100 积分', 100, 1000, $3::uuid, $4::uuid, 'chr_abcdef0123456789abcdef01', 'pending')`,
		orderID, accountID, payOrderID2, appID)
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
		accountID, payOrderID2, appID); err == nil {
		t.Fatal("duplicate pay_order_id accepted")
	}
	// FKs reject orphan pay_order_id / pay_app_id.
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no)
		VALUES ('66666666-6666-4666-8666-666666666666', $1::uuid, 'p100', '100 积分', 100, 1000, '77777777-7777-4777-8777-777777777777', $2::uuid, 'chr_orphan0123456789abcdef')`,
		accountID, appID); err == nil {
		t.Fatal("orphan pay_order_id accepted, want FK violation")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no)
		VALUES ('88888888-8888-4888-8888-888888888888', $1::uuid, 'p100', '100 积分', 100, 1000, $2::uuid, '99999999-9999-4999-8999-999999999999', 'chr_orphanapp0123456789ab')`,
		accountID, payOrderID2); err == nil {
		t.Fatal("orphan pay_app_id accepted, want FK violation")
	}

	// Down 0054 drops the table/index and is data-preserving: the widened
	// points_ledger reason CHECK stays so existing recharge ledger rows do not
	// block a rollback.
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
	if _, err := provider.DownTo(ctx, 53); err != nil {
		t.Fatalf("down to 53: %v", err)
	}
	if columnExists(t, pool, "chat_recharge_orders", "id") {
		t.Error("chat_recharge_orders still exists after Down 0054")
	}
	// Recharge ledger rows survive Down; the widened CHECK no longer blocks them.
	var rechargeRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM points_ledger WHERE reason = 'recharge'`).Scan(&rechargeRows); err != nil {
		t.Fatalf("count recharge ledger rows: %v", err)
	}
	if rechargeRows == 0 {
		t.Error("Down 0054 deleted recharge ledger rows")
	}
	if _, err := provider.UpTo(ctx, 54); err != nil {
		t.Fatalf("re-apply 0054: %v", err)
	}
	if !columnExists(t, pool, "chat_recharge_orders", "id") {
		t.Error("chat_recharge_orders missing after re-apply 0054")
	}
}
