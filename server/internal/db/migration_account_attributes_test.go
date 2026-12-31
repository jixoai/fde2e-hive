package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0058AccountAttributes pins migration 0058: it creates the
// generic account_attributes table with key-format and value-size CHECK
// constraints, its Down drops the table, and re-applying Up is clean.
func TestMigration0058AccountAttributes(t *testing.T) {
	dbURL := migrationTestDB(t, 55)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "account_attributes") {
		t.Fatal("account_attributes exists before 0058")
	}
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig058user', 'mig058user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	applyMigrationsAfter(t, dbURL, 58)
	if !tableExists(t, pool, "account_attributes") {
		t.Fatal("account_attributes missing after 0058 Up")
	}
	// Valid row inserts.
	mustExec(t, pool, `
		INSERT INTO account_attributes (account_id, key, value)
		VALUES ($1::text::uuid, 'trade_password', '{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"fde2e-trade-verifier-v1:x","hash":"abc"}'::jsonb)`, accountID)
	if got := queryInt(t, pool, `SELECT count(*) FROM account_attributes WHERE account_id = $1::text::uuid AND key = 'trade_password'`, accountID); got != 1 {
		t.Errorf("account_attributes rows = %d, want 1", got)
	}
	// PK is (account_id, key): duplicate rejected.
	if _, err := pool.Exec(ctx, `
		INSERT INTO account_attributes (account_id, key, value)
		VALUES ($1::text::uuid, 'trade_password', '{}'::jsonb)`, accountID); err == nil {
		t.Error("duplicate (account_id, key) accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("duplicate insert error = %v, want unique violation", err)
	}

	// Invalid key formats rejected by CHECK.
	for _, key := range []string{"Trade_Password", "1abc", "a b", "-x", "a/b", "x:y"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO account_attributes (account_id, key, value)
			VALUES ($1::text::uuid, $2, '{}'::jsonb)`, accountID, key); err == nil {
			t.Errorf("invalid key %q accepted", key)
		} else if !isVersionViolation(err) {
			t.Errorf("invalid key %q error = %v, want check violation", key, err)
		}
	}
	// Key length cap 64 (65-char key with valid shape rejected).
	longKey := "a"
	for len(longKey) < 65 {
		longKey += "b"
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO account_attributes (account_id, key, value)
		VALUES ($1::text::uuid, $2, '{}'::jsonb)`, accountID, longKey); err == nil {
		t.Error("65-char key accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("65-char key error = %v, want check violation", err)
	}

	// Value serialized size cap: jsonb text has canonical formatting ({"k": "..."})
	// with a space after the colon; build values around the 4096-byte boundary.
	pad := func(n int) string {
		prefix := `{"k": "`
		tail := `"}`
		return prefix + repeatChar(n-len(prefix)-len(tail), 'a') + tail
	}
	mustExec(t, pool, `
		INSERT INTO account_attributes (account_id, key, value)
		VALUES ($1::text::uuid, 'size_ok', $2::jsonb)`, accountID, pad(4096))
	if _, err := pool.Exec(ctx, `
		INSERT INTO account_attributes (account_id, key, value)
		VALUES ($1::text::uuid, 'size_big', $2::jsonb)`, accountID, pad(4097)); err == nil {
		t.Error("4097-byte value accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("4097-byte value error = %v, want check violation", err)
	}

	// ON DELETE CASCADE: deleting the account removes its attributes.
	mustExec(t, pool, `DELETE FROM accounts WHERE id = $1::text::uuid`, accountID)
	if got := queryInt(t, pool, `SELECT count(*) FROM account_attributes WHERE account_id = $1::text::uuid`, accountID); got != 0 {
		t.Errorf("attributes after account delete = %d, want 0 (cascade)", got)
	}

	// Down 0058 drops the table; re-applying restores it.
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
	if _, err := provider.DownTo(ctx, 57); err != nil {
		t.Fatalf("down to 57: %v", err)
	}
	if tableExists(t, pool, "account_attributes") {
		t.Error("account_attributes still exists after Down 0058")
	}
	if _, err := provider.UpTo(ctx, 58); err != nil {
		t.Fatalf("re-apply 0058: %v", err)
	}
	if !tableExists(t, pool, "account_attributes") {
		t.Error("account_attributes missing after re-applying 0058")
	}
}

func repeatChar(n int, c byte) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return string(b)
}
