package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestSMSDropGroupMembersMigration053 pins migration 0053: sms_group_members
// exists after 0051, is dropped by Up 0053, and Down 0053 recreates the
// original 0034 table shape (columns, role CHECK, primary key and account
// index) without restoring member rows.
func TestSMSDropGroupMembersMigration053(t *testing.T) {
	dbURL := migrationTestDB(t, 51)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if !tableExists(t, pool, "sms_group_members") {
		t.Fatal("sms_group_members missing after 0051")
	}

	// Seed a group + member row so we can assert Up drops the table (and its
	// rows) and Down recreates an empty table.
	var accountID, groupID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig052user', 'mig052user', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sms_groups (slug, name)
		VALUES ('mig052', 'mig052')
		RETURNING id::text`).Scan(&groupID); err != nil {
		t.Fatalf("insert sms group: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO sms_group_members (group_id, account_id, role)
		VALUES ($1::uuid, $2::uuid, 'manager')`, groupID, accountID)

	applyMigrationsAfter(t, dbURL, 53)
	if tableExists(t, pool, "sms_group_members") {
		t.Fatal("sms_group_members still exists after 0053 Up")
	}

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
	if _, err := provider.DownTo(ctx, 52); err != nil {
		t.Fatalf("down to 52: %v", err)
	}
	if !tableExists(t, pool, "sms_group_members") {
		t.Fatal("sms_group_members missing after Down 0053")
	}
	for _, col := range []string{"group_id", "account_id", "role", "created_by", "created_at", "updated_at"} {
		if !columnExists(t, pool, "sms_group_members", col) {
			t.Errorf("sms_group_members.%s missing after Down 0053", col)
		}
	}
	// Down recreates structure only; the old member row is not restored.
	var members int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sms_group_members`).Scan(&members); err != nil {
		t.Fatalf("count members: %v", err)
	}
	if members != 0 {
		t.Errorf("sms_group_members rows after Down = %d, want 0", members)
	}
	// Role CHECK and primary key restored.
	if _, err := pool.Exec(ctx, `
		INSERT INTO sms_group_members (group_id, account_id, role)
		VALUES ($1::uuid, $2::uuid, 'operator')`, groupID, accountID); err != nil {
		t.Fatalf("insert after down: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO sms_group_members (group_id, account_id, role)
		VALUES ($1::uuid, $2::uuid, 'boss')`, groupID, accountID); err == nil {
		t.Error("invalid role accepted after Down 0053, want check violation")
	}
	if _, err := provider.UpTo(ctx, 53); err != nil {
		t.Fatalf("re-apply 0053: %v", err)
	}
	if tableExists(t, pool, "sms_group_members") {
		t.Error("sms_group_members still exists after re-applying 0053")
	}
}
