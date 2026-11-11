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
		"invites", "invite_redemptions",
		"capability_definitions", "capability_grants",
		"domains", "tunnels", "turn_leases", "audit_events", "settings",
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

	// Query-shaped indexes that the D2 list/audit/pagination code relies on.
	wantIndexes := []string{
		"accounts_username_uq",
		"accounts_created_idx",
		"sessions_account_expiry_idx",
		"api_tokens_account_created_idx",
		"capability_grants_slug_idx",
		"domains_active_fqdn_uq",
		"domains_active_service_uq",
		"domains_fqdn_cooldown_idx",
		"tunnels_active_subdomain_uq",
		"tunnels_account_status_idx",
		"tunnels_token_hash_uq",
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
		INSERT INTO accounts (username, display_name, kind, role, status, created_via)
		VALUES ($1, $1, 'personal', 'user', 'active', 'open')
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
			sql:     `INSERT INTO accounts (username, display_name, created_via) VALUES ('GuardCase', 'x', 'open')`,
			wantSQL: "23514",
		},
		{
			name:    "sub account needs parent",
			sql:     `INSERT INTO accounts (username, display_name, kind, created_via) VALUES ('subguard1', 'x', 'sub', 'internal')`,
			wantSQL: "23514",
		},
		{
			name:    "username uniqueness",
			sql:     `INSERT INTO accounts (username, display_name, created_via) VALUES ($1, 'x', 'open')`,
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
			name:    "released domain needs released_at",
			sql:     `INSERT INTO domains (account_id, kind, service_slug, fqdn, status) VALUES ($1::uuid, 'upstream', 'chat', 'chat-x.site.fde2e.com', 'released')`,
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
