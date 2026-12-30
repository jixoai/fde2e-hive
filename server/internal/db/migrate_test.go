package db_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	migrations "github.com/jixoai/fde2e-hive/server/db/migrations"
	"github.com/jixoai/fde2e-hive/server/internal/db"
)

// defaultTestDatabaseURL is the isolated Go dev database (never the Node `hive`
// database). Override with TEST_DATABASE_URL; when that variable is set the
// test must connect, otherwise an unreachable database skips with a message.
const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func testDatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); v != "" {
		return v
	}
	return defaultTestDatabaseURL
}

// requireDatabase returns a pool against the test database, migrating first.
func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := testDatabaseURL()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-test"})
	if err != nil {
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL to run them", url, err)
	}
	t.Cleanup(pool.Close)

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func TestMigrateIdempotent(t *testing.T) {
	pool := requireDatabase(t)
	_ = pool

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	first, err := db.Migrate(ctx, testDatabaseURL())
	if err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	second, err := db.Migrate(ctx, testDatabaseURL())
	if err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}

	if !second.AlreadyCurrent() {
		t.Errorf("second Migrate() applied %d migrations, want 0 (idempotent)", len(second.Applied))
	}
	if second.Version < 1 {
		t.Errorf("schema version = %d, want >= 1", second.Version)
	}
	if first.Version != second.Version {
		t.Errorf("version changed between runs: %d -> %d", first.Version, second.Version)
	}
}

func TestBaselineTablesAndIndexes(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()

	wantTables := []string{
		"accounts", "credentials", "sessions", "api_tokens",
		"invite_registrations", "invite_registration_redemptions",
		"capability_definitions", "capability_grants",
		"tunnel_endpoints", "tunnel_endpoint_headers", "turn_credentials", "turn_leases",
		"audit_events", "settings",
	}
	for _, table := range wantTables {
		var regclass *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&regclass); err != nil {
			t.Fatalf("to_regclass(%q): %v", table, err)
		}
		if regclass == nil {
			t.Errorf("table %q is missing", table)
		}
	}
	var versionTable *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, db.VersionTable).Scan(&versionTable); err != nil {
		t.Fatal(err)
	}
	if versionTable == nil {
		t.Errorf("migration version table %q is missing", db.VersionTable)
	}

	// 0004 dropped the legacy resource model and 0020 renamed the surviving table
	// to `tunnel_endpoints`; the legacy names must never reappear.
	for _, legacy := range []string{"domains", "tunnels", "endpoints", "endpoint_headers"} {
		var regclass *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, legacy).Scan(&regclass); err != nil {
			t.Fatalf("to_regclass(%q): %v", legacy, err)
		}
		if regclass != nil {
			t.Errorf("legacy table %q still exists after 0020_tunnels", legacy)
		}
	}

	// Account bandwidth pool defaults (20 Mbps / 2 Mbps TURN reservation).
	for column, wantDefault := range map[string]string{
		"bandwidth_kbps":      "20000",
		"turn_bandwidth_kbps": "2000",
	} {
		var columnDefault string
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(column_default, '')
			  FROM information_schema.columns
			 WHERE table_schema = current_schema() AND table_name = 'accounts' AND column_name = $1`,
			column,
		).Scan(&columnDefault); err != nil {
			t.Fatalf("read accounts.%s default: %v", column, err)
		}
		if columnDefault != wantDefault {
			t.Errorf("accounts.%s default = %q, want %q", column, columnDefault, wantDefault)
		}
	}

	// Query-shaped indexes that the D2 list/audit/pagination code relies on.
	wantIndexes := []string{
		"accounts_username_uq",
		"accounts_created_idx",
		"sessions_account_expiry_idx",
		"api_tokens_account_created_idx",
		"capability_grants_slug_idx",
		"tunnel_endpoints_active_fqdn_uq",
		"tunnel_endpoints_active_account_label_uq",
		"tunnel_endpoints_token_hash_uq",
		"tunnel_endpoints_account_status_idx",
		"tunnel_endpoints_account_mode_idx",
		"tunnel_endpoints_expiry_idx",
		"turn_credentials_username_uq",
		"audit_events_account_time_idx",
		"audit_events_type_time_idx",
		"audit_events_time_idx",
	}
	for _, index := range wantIndexes {
		var regclass *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, index).Scan(&regclass); err != nil {
			t.Fatalf("to_regclass(%q): %v", index, err)
		}
		if regclass == nil {
			t.Errorf("index %q is missing", index)
		}
	}

	// Seeded registration settings (accounts spec: policy is runtime-configurable).
	rows, err := pool.Query(ctx, `SELECT key, value::text FROM settings ORDER BY key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		got[key] = value
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// The mode is mutable at runtime (and the shared dev DB is also used by
	// browser E2E runs); the baseline only guarantees the seeded keys exist with
	// a valid mode and the default TTL.
	mode := got["auth.registration_mode"]
	validMode := mode == `"open"` || mode == `"invite"` || mode == `"closed"`
	if !validMode || got["auth.initial_password_ttl_hours"] != "72" {
		t.Errorf("settings seed = %v", got)
	}
}

func TestSchemaGuards(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()

	username := fmt.Sprintf("guard%s", randomHex(t, 8))
	var accountID string
	err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`, username).Scan(&accountID)
	if err != nil {
		t.Fatalf("insert fixture account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	tests := []struct {
		name    string
		sql     string
		args    []any
		wantSQL string // SQLSTATE
	}{
		{
			name:    "username must be lowercase",
			sql:     `INSERT INTO accounts (username, display_name, realm, actor_kind, created_via) VALUES ('GuardCase', 'x', 'external', 'human', 'open')`,
			wantSQL: "23514",
		},
		{
			name:    "external account cannot be admin",
			sql:     `INSERT INTO accounts (username, display_name, realm, actor_kind, role, created_via) VALUES ('guardext1', 'x', 'external', 'human', 'admin', 'internal')`,
			wantSQL: "23514",
		},
		{
			name:    "agent account cannot be admin",
			sql:     `INSERT INTO accounts (username, display_name, realm, actor_kind, role, created_via) VALUES ('guardagt1', 'x', 'internal', 'agent', 'admin', 'internal')`,
			wantSQL: "23514",
		},
		{
			name:    "realm and actor_kind have no default",
			sql:     `INSERT INTO accounts (username, display_name, created_via) VALUES ('guardnod1', 'x', 'open')`,
			wantSQL: "23502",
		},
		{
			name:    "username uniqueness",
			sql:     `INSERT INTO accounts (username, display_name, realm, actor_kind, created_via) VALUES ($1, 'x', 'external', 'human', 'open')`,
			args:    []any{username},
			wantSQL: "23505",
		},
		{
			name:    "session token must be a sha256 hex hash",
			sql:     `INSERT INTO sessions (token_hash, account_id, expires_at) VALUES ('plaintext-token', $1::uuid, now() + interval '1 hour')`,
			args:    []any{accountID},
			wantSQL: "23514",
		},
		{
			name:    "api token needs at least one scope",
			sql:     `INSERT INTO api_tokens (account_id, name, prefix, token_hash) VALUES ($1::uuid, 'ci', 'hvt_abcd', repeat('a', 64))`,
			args:    []any{accountID},
			wantSQL: "23514",
		},
		{
			name: "revoked endpoint needs revoked_at",
			sql: `INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_url, status)
			      VALUES ($1::uuid, 'bad-revoked', 'bad-revoked.site.fde2e.com', 'proxy', 'https', 'https://example.com', 'revoked')`,
			args:    []any{accountID},
			wantSQL: "23514",
		},
		{
			name: "proxy endpoint must not carry tunnel fields",
			sql: `INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_url, target_host, target_port, token_hash)
			      VALUES ($1::uuid, 'bad-proxy', 'bad-proxy.site.fde2e.com', 'proxy', 'https', 'https://example.com',
			              '127.0.0.1', 8080, repeat('a', 64))`,
			args:    []any{accountID},
			wantSQL: "23514",
		},
		{
			name:    "grant requires a capability definition",
			sql:     `INSERT INTO capability_grants (account_id, capability_slug) VALUES ($1::uuid, 'missing.capability')`,
			args:    []any{accountID},
			wantSQL: "23503",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tt.sql, tt.args...)
			if err == nil {
				t.Fatal("statement succeeded, want constraint violation")
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("error %v is not a PgError", err)
			}
			if pgErr.Code != tt.wantSQL {
				t.Errorf("SQLSTATE = %s (%s), want %s", pgErr.Code, pgErr.Message, tt.wantSQL)
			}
		})
	}
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	const hexDigits = "0123456789abcdef"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("read randomness: %v", err)
	}
	for i := range b {
		b[i] = hexDigits[int(b[i])%len(hexDigits)]
	}
	return string(b)
}

// TestContactsE2EE0051DownExecutable proves migration 0051's Down section is
// executable even after v2 (post-quantum, ~1579-char) trade products exist:
// it first deletes trade_orders/trade_products, then restores the old 80..120
// CHECK. Everything runs in a rolled-back transaction so the schema is intact.
func TestContactsE2EE0051DownExecutable(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()

	username := fmt.Sprintf("dnown%s", randomHex(t, 6))
	var accountID string
	// Accounts after migration 0040-0046 use realm/actor_kind instead of kind.
	if err := pool.QueryRow(ctx, `
INSERT INTO accounts (username, display_name, role, status, created_via, realm, actor_kind)
VALUES ($1, $1, 'user', 'active', 'open', 'external', 'human')
RETURNING id::text`, username).Scan(&accountID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() {
		// trade_orders.product_id is ON DELETE RESTRICT: delete the seeded order
		// before its product, then the product and account.
		if _, err := pool.Exec(ctx, `DELETE FROM trade_orders WHERE seller_account_id = $1::uuid OR buyer_account_id = $1::uuid`, accountID); err != nil {
			t.Errorf("cleanup trade_orders for %s: %v", accountID, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM trade_products WHERE seller_account_id = $1::uuid`, accountID); err != nil {
			t.Errorf("cleanup trade_products for %s: %v", accountID, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1::uuid`, accountID); err != nil {
			t.Errorf("cleanup account %s: %v", accountID, err)
		}
	})
	// Run the Down inside a transaction and roll it back; because trade_orders
	// has no product FK cascade, the Down deletes ANY pre-existing test orders
	// (the test DB is reset by trade tests). Snapshot/restore those rows so the
	// rollback test never disturbs other tests' committed fixtures.
	origOrders, err := pool.Query(ctx, `
SELECT id, product_id, seller_account_id, buyer_account_id, price_cents, status,
       ref_intent_id, buyer_input_cipher, delivery_cipher, idempotency_key,
       created_at, paid_at, delivered_at
FROM trade_orders`)
	if err != nil {
		t.Fatalf("snapshot trade_orders: %v", err)
	}
	type orderRow struct {
		id, productID, sellerID, buyerID string
		priceCents                       int32
		status                           string
		refIntentID                      *string
		buyerInput, delivery             []byte
		idemKey                          *string
		createdAt                        time.Time
		paidAt, deliveredAt              *time.Time
	}
	var savedOrders []orderRow
	for origOrders.Next() {
		var r orderRow
		if err := origOrders.Scan(&r.id, &r.productID, &r.sellerID, &r.buyerID, &r.priceCents, &r.status,
			&r.refIntentID, &r.buyerInput, &r.delivery, &r.idemKey, &r.createdAt, &r.paidAt, &r.deliveredAt); err != nil {
			origOrders.Close()
			t.Fatalf("scan trade_orders snapshot: %v", err)
		}
		savedOrders = append(savedOrders, r)
	}
	origOrders.Close()

	// A v2 product: public_key_enc is a ~1579-char ML-KEM-768 key (valid under
	// the current 1000..4000 CHECK, invalid under the old 80..120 CHECK).
	var productID string
	if err := pool.QueryRow(ctx, `
INSERT INTO trade_products (seller_account_id, name, price_cents, public_key_enc, status)
VALUES ($1::uuid, 'down-test', 100, repeat('a', 1579), 'active')
RETURNING id::text`, accountID).Scan(&productID); err != nil {
		t.Fatalf("seed v2 product: %v", err)
	}
	// Its order (product FK is ON DELETE RESTRICT) must be deleted by Down first.
	if _, err := pool.Exec(ctx, `
INSERT INTO trade_orders (product_id, seller_account_id, buyer_account_id, price_cents, buyer_input_cipher)
VALUES ($1::uuid, $2::uuid, $2::uuid, 100, '{}'::jsonb)`, productID, accountID); err != nil {
		t.Fatalf("seed order: %v", err)
	}

	// Execute the actual `-- +goose Down` section from the embedded migration
	// file (not a hand-copied SQL string) so the test cannot drift from 0051.
	payload, err := migrations.FS.ReadFile("0051_contacts_e2ee_messaging.sql")
	if err != nil {
		t.Fatalf("read embedded 0051 migration: %v", err)
	}
	_, downSQL, found := strings.Cut(string(payload), "-- +goose Down")
	if !found {
		t.Fatal("0051 migration has no -- +goose Down section")
	}
	if !strings.Contains(downSQL, "DELETE FROM trade_products") {
		t.Fatal("0051 Down must clear trade_products before restoring the 80..120 CHECK")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, downSQL); err != nil {
		t.Fatalf("0051 Down SQL failed with v2 products present: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	for _, r := range savedOrders {
		if _, err := pool.Exec(ctx, `
INSERT INTO trade_orders (id, product_id, seller_account_id, buyer_account_id, price_cents, status,
  ref_intent_id, buyer_input_cipher, delivery_cipher, idempotency_key, created_at, paid_at, delivered_at)
VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7::uuid,$8::jsonb,$9::jsonb,$10,$11,$12,$13)
ON CONFLICT (id) DO NOTHING`,
			r.id, r.productID, r.sellerID, r.buyerID, r.priceCents, r.status,
			r.refIntentID, r.buyerInput, r.delivery, r.idemKey, r.createdAt, r.paidAt, r.deliveredAt); err != nil {
			t.Errorf("restore trade_order %s: %v", r.id, err)
		}
	}
	// Schema after rollback: message_keys exists and v2 constraint still in place.
	var regclass *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('message_keys')::text`).Scan(&regclass); err != nil || regclass == nil {
		t.Fatalf("message_keys missing after rollback: %v", err)
	}
	var def string
	if err := pool.QueryRow(ctx, `
SELECT pg_get_constraintdef(oid) FROM pg_constraint
WHERE conrelid = 'trade_products'::regclass AND conname = 'trade_products_public_key_enc_check'`).Scan(&def); err != nil {
		t.Fatalf("read trade_products constraint: %v", err)
	}
	if !strings.Contains(def, "1000") || !strings.Contains(def, "4000") {
		t.Errorf("trade_products CHECK after rollback = %q, want v2 1000..4000", def)
	}
}
