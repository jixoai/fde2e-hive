package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestAvatarMigration057 pins migration 0057: account_avatars shape (PK/FK
// cascade, three bytea variants, 1..256 dims, source_format CHECK, bytes
// 1..51200, updated_at default), and its reversible Down.
func TestAvatarMigration057(t *testing.T) {
	dbURL := migrationTestDB(t, 56)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "account_avatars") {
		t.Fatal("account_avatars exists before 0057")
	}
	var accountID, otherID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig057user', 'mig057user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig057other', 'mig057other', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&otherID); err != nil {
		t.Fatalf("insert second account: %v", err)
	}

	applyMigrationsAfter(t, dbURL, 57)
	for _, col := range []string{
		"account_id", "image_64", "image_128", "image_256",
		"width", "height", "source_format", "bytes", "updated_at",
	} {
		if !columnExists(t, pool, "account_avatars", col) {
			t.Fatalf("account_avatars.%s missing after 0057", col)
		}
	}

	// Valid row inserts; updated_at defaults to now().
	mustExec(t, pool, `
		INSERT INTO account_avatars (account_id, image_64, image_128, image_256, width, height, source_format, bytes)
		VALUES ($1::uuid, '\x01', '\x02', '\x03', 200, 150, 'png', 51200)`, accountID)
	var updatedAt *string
	if err := pool.QueryRow(ctx, `SELECT updated_at::text FROM account_avatars WHERE account_id = $1::uuid`, accountID).Scan(&updatedAt); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	if updatedAt == nil || *updatedAt == "" {
		t.Error("updated_at default was not populated")
	}

	// PK enforces one avatar per account.
	if _, err := pool.Exec(ctx, `
		INSERT INTO account_avatars (account_id, image_64, image_128, image_256, width, height, source_format, bytes)
		VALUES ($1::uuid, '\x01', '\x02', '\x03', 200, 150, 'png', 100)`, accountID); err == nil {
		t.Error("duplicate account_id accepted, want primary key violation")
	}

	// CHECK constraints: dims 1..256, source_format whitelist, bytes 1..51200.
	insertWith := func(width, height int, format string, size int) error {
		_, err := pool.Exec(ctx, `
			INSERT INTO account_avatars (account_id, image_64, image_128, image_256, width, height, source_format, bytes)
			VALUES ($1::uuid, '\x01', '\x02', '\x03', $2, $3, $4, $5)`, otherID, width, height, format, size)
		return err
	}
	for _, tc := range []struct {
		name   string
		width  int
		height int
		format string
		size   int
	}{
		{"width 0", 0, 10, "png", 10},
		{"width 257", 257, 10, "png", 10},
		{"height 0", 10, 0, "png", 10},
		{"height 257", 10, 257, "png", 10},
		{"bad format", 10, 10, "bmp", 10},
		{"bytes 0", 10, 10, "png", 0},
		{"bytes too large", 10, 10, "png", 51201},
	} {
		if err := insertWith(tc.width, tc.height, tc.format, tc.size); err == nil {
			t.Errorf("%s: row accepted, want check violation", tc.name)
		}
	}
	// Boundary values are accepted; then the FK cascade removes the row.
	if err := insertWith(1, 256, "gif", 1); err != nil {
		t.Fatalf("boundary row rejected: %v", err)
	}
	mustExec(t, pool, `DELETE FROM accounts WHERE id = $1::uuid`, otherID)
	if n := queryInt(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, otherID); n != 0 {
		t.Errorf("account_avatars rows after account delete = %d, want 0 (ON DELETE CASCADE)", n)
	}

	// Down 0057 drops the table; re-applying restores it.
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
	if _, err := provider.DownTo(ctx, 56); err != nil {
		t.Fatalf("down to 56: %v", err)
	}
	if tableExists(t, pool, "account_avatars") {
		t.Error("account_avatars still exists after Down 0057")
	}
	if _, err := provider.UpTo(ctx, 57); err != nil {
		t.Fatalf("re-apply 0057: %v", err)
	}
	if !tableExists(t, pool, "account_avatars") {
		t.Error("account_avatars missing after re-apply 0057")
	}
}
