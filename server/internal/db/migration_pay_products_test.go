package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestPayProductsRechargeQueueMigration056 pins migration 0056: signed tail
// CHECKs on pay_orders/pay_payment_slots, the pay_products shelf, the rebuilt
// chat_recharge_orders state machine with one active order per account, the
// chat.recharge_config.packs -> pay_products conversion, and the reversible Down.
func TestPayProductsRechargeQueueMigration056(t *testing.T) {
	dbURL := migrationTestDB(t, 55)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if columnExists(t, pool, "pay_products", "id") {
		t.Fatal("pay_products exists before 0056")
	}
	// Seed the FK targets.
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig056user', 'mig056user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	var appID, channelID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_channels (owner_account_id, kind, label, sealed_config)
		VALUES ($1::uuid, 'static_qr_alipay', 'mig056ch', '\x01')
		RETURNING id::text`, accountID).Scan(&channelID); err != nil {
		t.Fatalf("insert pay channel: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_apps (appid, name, owner_account_id, sealed_api_secret, api_secret_fingerprint, api_secret_prefix, webhook_key_fingerprint)
		VALUES ('app_mig056AppId123456', 'mig056app', $1::uuid, '\x01', repeat('a', 64), 'pp_api_mig', repeat('b', 64))
		RETURNING id::text`, accountID).Scan(&appID); err != nil {
		t.Fatalf("insert pay app: %v", err)
	}
	// Before 0056: payable < requested is rejected by the old CHECK.
	if _, err := pool.Exec(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', 'mig056-neg', 1000, 999, now() + interval '15 minutes', repeat('1', 64), repeat('2', 64))`, appID, channelID); err == nil {
		t.Fatal("pay_orders accepted payable < requested before 0056")
	}
	// Seed the legacy chat recharge config with packs (production shape).
	if _, err := pool.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ('chat.recharge_config', $1::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		`{"enabled":true,"payAppId":"`+appID+`","packs":[`+
			`{"id":"p100","title":"100 积分","creditsCents":100,"priceCents":1000},`+
			`{"id":"p500","title":"500 积分","creditsCents":500,"priceCents":5000},`+
			`{"id":"p1000","title":"1000 积分","creditsCents":1000,"priceCents":10000}],`+
			`"updatedBy":"hiveowner"}`); err != nil {
		t.Fatalf("seed legacy recharge config: %v", err)
	}

	applyMigrationsAfter(t, dbURL, 56)

	// Signed tail CHECKs now accept payable < requested, and reject 0.
	var payOrderID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', 'mig056-neg2', 1000, 999, now() + interval '5 minutes', repeat('3', 64), repeat('4', 64))
		RETURNING id::text`, appID, channelID).Scan(&payOrderID); err != nil {
		t.Fatalf("pay_orders rejected payable 999 after 0056: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO pay_payment_slots (channel_id, payable_cents, order_id, generation) VALUES ($1::uuid, 999, $2::uuid, 1)`, channelID, payOrderID); err != nil {
		t.Fatalf("pay_payment_slots rejected payable 999 after 0056: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO pay_payment_slots (channel_id, payable_cents, order_id, generation) VALUES ($1::uuid, 0, $2::uuid, 1)`, channelID, payOrderID); err == nil {
		t.Fatal("pay_payment_slots accepted payable 0 after 0056")
	}

	// pay_products table shape + dynamic pool columns absent (no qr pool).
	for _, col := range []string{"app_id", "category", "name", "description", "thumbnail_url", "price_cents", "credits_cents", "status", "sort_order"} {
		if !columnExists(t, pool, "pay_products", col) {
			t.Errorf("pay_products.%s missing", col)
		}
	}
	if columnExists(t, pool, "pay_products", "qr_pool") || columnExists(t, pool, "pay_products", "amount_qr_codes") {
		t.Error("pay_products must not store a QR pool field")
	}
	// Legacy packs converted to chat-points products on the payAppId.
	var convCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pay_products WHERE app_id = $1::uuid AND category = 'chat-points' AND status = 'listed'`, appID).Scan(&convCount); err != nil {
		t.Fatalf("count converted products: %v", err)
	}
	if convCount != 3 {
		t.Fatalf("converted chat-points products = %d, want 3", convCount)
	}
	var p100Title string
	var p100Price int64
	var p100Credits int
	if err := pool.QueryRow(ctx, `SELECT name, price_cents, credits_cents FROM pay_products WHERE app_id = $1::uuid AND name = '100 积分'`, appID).Scan(&p100Title, &p100Price, &p100Credits); err != nil {
		t.Fatalf("load converted p100: %v", err)
	}
	if p100Price != 1000 || p100Credits != 100 {
		t.Errorf("converted p100 = price %d credits %d, want 1000/100", p100Price, p100Credits)
	}
	// Config JSON keeps enabled/payAppId and drops packs.
	var cfgHasPacks bool
	var cfgText string
	if err := pool.QueryRow(ctx, `SELECT value::text FROM settings WHERE key = 'chat.recharge_config'`).Scan(&cfgText); err != nil {
		t.Fatalf("load recharge config: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT value ? 'packs' FROM settings WHERE key = 'chat.recharge_config'`).Scan(&cfgHasPacks); err != nil {
		t.Fatal(err)
	}
	if cfgHasPacks || !containsAll(cfgText, `"enabled": true`, appID) {
		t.Errorf("recharge config after 0056 = %s (packs present=%v)", cfgText, cfgHasPacks)
	}
	// Product uniqueness (app, category, name).
	if _, err := pool.Exec(ctx, `
		INSERT INTO pay_products (app_id, category, name, price_cents) VALUES ($1::uuid, 'chat-points', '100 积分', 1000)`, appID); err == nil {
		t.Fatal("duplicate product name accepted")
	}
	// Rebuilt chat_recharge_orders state machine.
	for _, col := range []string{"product_id", "product_name", "product_category", "credits_cents", "price_cents", "requested_amount_cents", "payable_cents", "pay_order_id", "pay_app_id", "merchant_order_no", "status", "idempotency_key", "created_at", "activated_at", "expires_at", "cancelled_at", "closed_reason", "credited_at", "credited_balance_after_cents"} {
		if !columnExists(t, pool, "chat_recharge_orders", col) {
			t.Errorf("chat_recharge_orders.%s missing after 0056", col)
		}
	}
	var productID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM pay_products WHERE app_id = $1::uuid AND name = '100 积分'`, appID).Scan(&productID); err != nil {
		t.Fatalf("load product id: %v", err)
	}
	// A queued order needs no pay order; a pending order needs full fields.
	mustExec(t, pool, `
		INSERT INTO chat_recharge_orders (id, account_id, product_id, product_name, product_category, credits_cents, price_cents, pay_app_id, status)
		VALUES ('11111111-1111-4111-8111-111111111111', $1::uuid, $2::uuid, '100 积分', 'chat-points', 100, 1000, $3::uuid, 'queued')`,
		accountID, productID, appID)
	// Invalid status rejected.
	if _, err := pool.Exec(ctx, `UPDATE chat_recharge_orders SET status = 'failed' WHERE id = '11111111-1111-4111-8111-111111111111'`); err == nil {
		t.Fatal("invalid recharge status accepted")
	}
	// pending without pay order violates the pending_fields CHECK.
	if _, err := pool.Exec(ctx, `UPDATE chat_recharge_orders SET status = 'pending' WHERE id = '11111111-1111-4111-8111-111111111111'`); err == nil {
		t.Fatal("pending without pay order/activated/expires accepted")
	}
	// One active (queued/pending) order per account: a second queued order conflicts.
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, product_id, product_name, product_category, credits_cents, price_cents, pay_app_id, status)
		VALUES ('22222222-2222-4222-8222-222222222222', $1::uuid, $2::uuid, '100 积分', 'chat-points', 100, 1000, $3::uuid, 'queued')`,
		accountID, productID, appID); err == nil {
		t.Fatal("second active recharge order accepted for the same account")
	}
	// Cancelled order frees the active slot; a new pending order is allowed with
	// the full pending fields and a signed negative-tail payable.
	mustExec(t, pool, `UPDATE chat_recharge_orders SET status = 'cancelled', cancelled_at = now(), closed_reason = 'user_cancelled' WHERE id = '11111111-1111-4111-8111-111111111111'`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, product_id, product_name, product_category, credits_cents, price_cents, requested_amount_cents, payable_cents, pay_order_id, pay_app_id, merchant_order_no, status, activated_at, expires_at)
		VALUES ('33333333-3333-4333-8333-333333333333', $1::uuid, $2::uuid, '100 积分', 'chat-points', 100, 1000, 1000, 999, $3::uuid, $4::uuid, 'chr_pending0123456789abc', 'pending', now(), now() + interval '5 minutes')`,
		accountID, productID, payOrderID, appID); err != nil {
		t.Fatalf("insert pending recharge order with negative tail: %v", err)
	}
	// closed_reason CHECK rejects unknown values.
	if _, err := pool.Exec(ctx, `UPDATE chat_recharge_orders SET closed_reason = 'bogus' WHERE id = '33333333-3333-4333-8333-333333333333'`); err == nil {
		t.Fatal("invalid closed_reason accepted")
	}

	// Down 0056 restores the old shapes (data dropped is documented).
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
	if _, err := provider.DownTo(ctx, 55); err != nil {
		t.Fatalf("down to 55: %v", err)
	}
	if columnExists(t, pool, "pay_products", "id") {
		t.Error("pay_products still exists after Down 0056")
	}
	// Down keeps the widened signed-tail CHECK (expand-only, like 0054): existing
	// negative-tail orders must not block a rollback.
	if _, err := pool.Exec(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', 'mig056-down', 1000, 998, now() + interval '5 minutes', repeat('5', 64), repeat('6', 64))`, appID, channelID); err != nil {
		t.Fatalf("Down 0056 narrowed the signed-tail CHECK: %v", err)
	}
	if !columnExists(t, pool, "chat_recharge_orders", "pack_id") {
		t.Error("Down 0056 did not restore the legacy chat_recharge_orders shape")
	}
	if _, err := provider.UpTo(ctx, 56); err != nil {
		t.Fatalf("re-apply 0056: %v", err)
	}
	if !columnExists(t, pool, "pay_products", "id") {
		t.Error("pay_products missing after re-apply 0056")
	}
}

func containsAll(haystack string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for i := 0; i+len(n) <= len(haystack); i++ {
			if haystack[i:i+len(n)] == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
