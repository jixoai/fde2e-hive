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
