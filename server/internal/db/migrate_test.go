package db_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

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

func TestServiceSigningMigrationsRecoverDuplicatesAndDowngradeCustody(t *testing.T) {
	adminURL, err := url.Parse(testDatabaseURL())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	adminPool, err := db.Open(ctx, db.Options{URL: adminURL.String(), MaxConns: 2, ApplicationName: "hive-migration-fixture"})
	if err != nil {
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("connect TEST_DATABASE_URL for migration fixture: %v", err)
		}
		t.Skipf("DB integration tests skipped: %v", err)
	}
	defer adminPool.Close()

	suffix := randomHex(t, 32)
	schema := "issue11_p2_" + suffix[:20]
	if _, err := adminPool.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx, `DROP SCHEMA `+schema+` CASCADE`)
	})

	isolatedURL := *adminURL
	query := isolatedURL.Query()
	query.Set("search_path", schema)
	isolatedURL.RawQuery = query.Encode()
	sqlDB, err := sql.Open("pgx", isolatedURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(0x68697665))
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS,
		goose.WithTableName(db.VersionTable),
		goose.WithSessionLocker(locker),
		goose.WithAllowOutofOrder(true),
		goose.WithVerbose(false),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 32); err != nil {
		t.Fatalf("apply migrations through 0032: %v", err)
	}

	var accountID, deviceID, firstKeyID, secondKeyID, serviceID, jobID string
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO accounts(username,display_name,created_via)
		VALUES ($1,'Migration Fixture','open') RETURNING id::text`, "mig"+suffix[:27]).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO service_devices(account_id,name,group_name,secret_hash)
		VALUES ($1,$2,'default',$3) RETURNING id::text`, accountID, "provider-"+suffix[:20], strings.Repeat("a", 64)).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"legacy-key-one-", "legacy-key-two-"} {
		var id string
		if err := sqlDB.QueryRowContext(ctx, `INSERT INTO service_signing_keys(account_id,group_name,provider_id,name,kind,fingerprint_algorithm,fingerprint,valid_until)
			VALUES ($1,'default',$2,$3,'android','sha256',$4,now()+interval '5 years') RETURNING id::text`,
			accountID, deviceID, name+suffix[:12], strings.Repeat("f", 64)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstKeyID = id
		} else {
			secondKeyID = id
		}
	}
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices,signing_key_id,android_package_id)
		VALUES ($1,'default',$2,$3,'android-sign',ARRAY[($2::uuid)::text],$4,'org.example.fixture') RETURNING id::text`,
		accountID, deviceID, "legacy-service-"+suffix[:12], firstKeyID).Scan(&serviceID); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO service_jobs(account_id,group_name,service_id,caller_id,input_bytes,input_hash,input_format)
		VALUES ($1,'default',$2,$3,0,$4,'apk') RETURNING id::text`,
		accountID, serviceID, deviceID, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855").Scan(&jobID); err != nil {
		t.Fatal(err)
	}

	if _, err := provider.UpByOne(ctx); err != nil {
		t.Fatalf("apply service-hardening migration 0033: %v", err)
	}
	var revokedKeys, removedService, failedJob int
	if err := sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM service_signing_keys WHERE id=ANY($1::uuid[]) AND revoked_at IS NOT NULL`, []string{firstKeyID, secondKeyID}).Scan(&revokedKeys); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM private_services WHERE id=$1 AND removed_at IS NOT NULL`, serviceID).Scan(&removedService); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM service_jobs WHERE id=$1 AND state='failed' AND failure='signing_failed'`, jobID).Scan(&failedJob); err != nil {
		t.Fatal(err)
	}
	if revokedKeys != 2 || removedService != 1 || failedJob != 1 {
		t.Fatalf("legacy duplicate migration result revoked_keys=%d removed_services=%d failed_jobs=%d", revokedKeys, removedService, failedJob)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("repeat migration run: %v", err)
	}
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO service_signing_keys(account_id,group_name,provider_id,name,kind,fingerprint_algorithm,fingerprint,valid_until)
		VALUES ($1,'default',$2,'active-unique-one','android','sha256',$3,now()+interval '5 years')`,
		accountID, deviceID, strings.Repeat("e", 64)); err != nil {
		t.Fatalf("insert first active fingerprint fixture: %v", err)
	}
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO service_signing_keys(account_id,group_name,provider_id,name,kind,fingerprint_algorithm,fingerprint,valid_until)
		VALUES ($1,'default',$2,'active-unique-two','android','sha256',$3,now()+interval '5 years')`,
		accountID, deviceID, strings.Repeat("e", 64)); err == nil {
		t.Fatal("migration did not enforce active provider fingerprint uniqueness")
	}

	var otherDeviceID, hostedKeyID, hostedServiceID string
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO service_devices(account_id,name,group_name,secret_hash)
		VALUES ($1,$2,'default',$3) RETURNING id::text`, accountID, "provider-copy-"+suffix[:12], strings.Repeat("b", 64)).Scan(&otherDeviceID); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO service_signing_keys(account_id,group_name,provider_id,name,kind,fingerprint_algorithm,fingerprint,valid_until)
		VALUES ($1,'default',$2,$3,'android','sha256',$4,now()+interval '5 years') RETURNING id::text`,
		accountID, deviceID, "custody-key-"+suffix[:12], strings.Repeat("c", 64)).Scan(&hostedKeyID); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices,signing_key_id,android_package_id)
		VALUES ($1,'default',$2,$3,'android-sign',ARRAY[($2::uuid)::text],$4,'org.example.custody')`,
		accountID, otherDeviceID, "local-only-cross-provider-"+suffix[:12], hostedKeyID); err == nil {
		t.Fatal("database accepted a cross-provider service using a local_only key")
	}
	if _, err := sqlDB.ExecContext(ctx, `UPDATE service_signing_keys SET custody_mode='hive_encrypted',custody_blob_enc=decode('beef','hex'),custody_sha256=$2 WHERE id=$1`, hostedKeyID, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices,signing_key_id,android_package_id)
		VALUES ($1,'default',$2,$3,'android-sign',ARRAY[($2::uuid)::text],$4,'org.example.custody') RETURNING id::text`,
		accountID, otherDeviceID, "cross-provider-"+suffix[:12], hostedKeyID).Scan(&hostedServiceID); err != nil {
		t.Fatalf("insert service using a pulled hosted key: %v", err)
	}
	var removedHostedServiceID string
	if err := sqlDB.QueryRowContext(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices,signing_key_id,android_package_id,removed_at)
		VALUES ($1,'default',$2,$3,'android-sign',ARRAY[($2::uuid)::text],$4,'org.example.removed',now()) RETURNING id::text`,
		accountID, otherDeviceID, "previously-removed-"+suffix[:12], hostedKeyID).Scan(&removedHostedServiceID); err != nil {
		t.Fatalf("insert previously removed service using a pulled hosted key: %v", err)
	}
	if _, err := provider.DownTo(ctx, 33); err != nil {
		t.Fatalf("roll back custody migration with cross-provider service: %v", err)
	}
	var removedAt *time.Time
	var signingKeyID *string
	var custodyColumnExists bool
	if err := sqlDB.QueryRowContext(ctx, `SELECT removed_at,signing_key_id::text FROM private_services WHERE id=$1`, hostedServiceID).Scan(&removedAt, &signingKeyID); err != nil {
		t.Fatal(err)
	}
	if removedAt == nil || signingKeyID != nil {
		t.Fatalf("downgrade did not safely retire cross-provider service: removed_at=%v signing_key_id=%v", removedAt, signingKeyID)
	}
	var removedAt2 *time.Time
	var signingKeyID2 *string
	if err := sqlDB.QueryRowContext(ctx, `SELECT removed_at,signing_key_id::text FROM private_services WHERE id=$1`, removedHostedServiceID).Scan(&removedAt2, &signingKeyID2); err != nil {
		t.Fatal(err)
	}
	if removedAt2 == nil || signingKeyID2 != nil {
		t.Fatalf("downgrade left a cross-provider reference on an already-removed service: removed_at=%v signing_key_id=%v", removedAt2, signingKeyID2)
	}
	if err := sqlDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='service_signing_keys' AND column_name='custody_mode')`, schema).Scan(&custodyColumnExists); err != nil {
		t.Fatal(err)
	}
	if custodyColumnExists {
		t.Fatal("downgrade left custody columns in place")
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
		"service_devices", "service_signing_keys", "private_services", "service_jobs", "service_transfers",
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
		"service_device_name", "service_signing_key_name", "service_signing_keys_provider", "private_service_name", "private_services_signing_key", "service_jobs_pending", "service_jobs_execution_lease",
		"service_transfers_job", "service_transfers_requester", "service_once",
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

func TestSigningKeyRegistrySchemaStoresPublicMetadataAndEncryptedCustody(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()
	columns, err := pool.Query(ctx, `SELECT column_name,is_nullable,data_type FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='service_signing_keys' ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	defer columns.Close()
	allowed := map[string]bool{
		"id": true, "account_id": true, "group_name": true, "provider_id": true, "name": true,
		"kind": true, "fingerprint_algorithm": true, "fingerprint": true, "valid_until": true,
		"notarization_configured": true, "created_at": true, "revoked_at": true,
		"custody_mode": true, "custody_blob_enc": true, "custody_meta_enc": true,
		"custody_sha256": true, "custody_updated_at": true,
	}
	seen := make(map[string]bool)
	for columns.Next() {
		var name, nullable, dataType string
		if err := columns.Scan(&name, &nullable, &dataType); err != nil {
			t.Fatal(err)
		}
		if !allowed[name] {
			t.Errorf("signing key registry contains non-public column %q", name)
		}
		seen[name] = true
		if name == "valid_until" && nullable != "NO" {
			t.Errorf("valid_until nullable = %q, want NO", nullable)
		}
		if (name == "custody_blob_enc" || name == "custody_meta_enc") && dataType != "bytea" {
			t.Errorf("%s type = %q, want bytea ciphertext", name, dataType)
		}
	}
	if err := columns.Err(); err != nil {
		t.Fatal(err)
	}
	for name := range allowed {
		if !seen[name] {
			t.Errorf("signing key registry is missing metadata column %q", name)
		}
	}
	var lineageColumnExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='private_services' AND column_name='lineage_root_id')
		AND EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='private_services' AND column_name='lineage_key_ids')`).Scan(&lineageColumnExists); err != nil {
		t.Fatal(err)
	}
	if !lineageColumnExists {
		t.Fatal("private_services lineage root or historical key ID column is missing")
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
