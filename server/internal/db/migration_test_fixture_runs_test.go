package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0063TestFixtureRuns pins migration 0063: it creates the
// test_fixture_runs ledger (state check, defaults, timestamps) and the
// test_fixture_accounts mapping (composite PK, cascade on account delete,
// cascade on run delete), plus the janitor/lookup indexes; its Down drops both
// tables in reverse order and re-applying Up is clean.
func TestMigration0063TestFixtureRuns(t *testing.T) {
	dbURL := migrationTestDB(t, 62)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "test_fixture_runs") || tableExists(t, pool, "test_fixture_accounts") {
		t.Fatal("test fixture tables exist before 0063")
	}

	applyMigrationsAfter(t, dbURL, 63)
	for _, table := range []string{"test_fixture_runs", "test_fixture_accounts"} {
		if !tableExists(t, pool, table) {
			t.Fatalf("%s missing after 0063 Up", table)
		}
	}

	// Defaults: state=active, auto_cleanup=true, name='', spec/meta='{}', error=''.
	if got := queryInt(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE state = 'active' AND auto_cleanup AND name = '' AND spec = '{}'::jsonb AND meta = '{}'::jsonb AND error = ''`); got != 0 {
		t.Fatalf("unexpected pre-existing runs = %d", got)
	}
	var runID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO test_fixture_runs DEFAULT VALUES
		RETURNING id::text`).Scan(&runID); err != nil {
		t.Fatalf("insert default run: %v", err)
	}
	if got := queryInt(t, pool, `
		SELECT count(*) FROM test_fixture_runs
		WHERE id = $1::text::uuid
		  AND state = 'active'
		  AND auto_cleanup = true
		  AND name = ''
		  AND spec = '{}'::jsonb
		  AND meta = '{}'::jsonb
		  AND error = ''
		  AND created_at IS NOT NULL
		  AND expires_at IS NULL
		  AND cleaned_at IS NULL
		  AND created_by IS NULL`, runID); got != 1 {
		t.Errorf("run defaults mismatch = %d, want 1", got)
	}

	// State CHECK: unknown state rejected (23514).
	if _, err := pool.Exec(ctx, `UPDATE test_fixture_runs SET state = 'unknown' WHERE id = $1::text::uuid`, runID); err == nil {
		t.Error("unknown run state accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("unknown run state error = %v, want check violation", err)
	}
	for _, state := range []string{"active", "cleaning", "cleaned", "failed"} {
		mustExec(t, pool, `UPDATE test_fixture_runs SET state = $2 WHERE id = $1::text::uuid`, runID, state)
	}

	// Account + mapping rows.
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('fx0063a', 'fx0063a', 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&accountID); err != nil {
		t.Fatalf("insert fixture account: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO test_fixture_accounts (run_id, account_key, account_id, username)
		VALUES ($1::text::uuid, 'agent', $2::text::uuid, 'fx0063a')`, runID, accountID)

	// Composite PK: same (run, key) rejected.
	if _, err := pool.Exec(ctx, `
		INSERT INTO test_fixture_accounts (run_id, account_key, account_id, username)
		VALUES ($1::text::uuid, 'agent', $2::text::uuid, 'fx0063a')`, runID, accountID); err == nil {
		t.Error("duplicate (run_id, account_key) accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("duplicate mapping error = %v, want unique/check violation", err)
	}
	// Same key allowed in a different run.
	var secondRunID string
	if err := pool.QueryRow(ctx, `INSERT INTO test_fixture_runs (name) VALUES ('second') RETURNING id::text`).Scan(&secondRunID); err != nil {
		t.Fatalf("insert second run: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO test_fixture_accounts (run_id, account_key, account_id, username)
		VALUES ($1::text::uuid, 'agent', $2::text::uuid, 'fx0063a')`, secondRunID, accountID)

	// FK cascade: deleting the account removes its mapping rows.
	mustExec(t, pool, `DELETE FROM accounts WHERE id = $1::text::uuid`, accountID)
	if got := queryInt(t, pool, `SELECT count(*) FROM test_fixture_accounts WHERE account_id = $1::text::uuid`, accountID); got != 0 {
		t.Errorf("mapping rows after account delete = %d, want 0 (cascade)", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM test_fixture_runs`); got != 2 {
		t.Errorf("runs after account delete = %d, want 2", got)
	}

	// FK cascade: deleting the run removes its mapping rows.
	var otherAccountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('fx0063b', 'fx0063b', 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&otherAccountID); err != nil {
		t.Fatalf("insert second fixture account: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO test_fixture_accounts (run_id, account_key, account_id, username)
		VALUES ($1::text::uuid, 'human', $2::text::uuid, 'fx0063b')`, runID, otherAccountID)
	mustExec(t, pool, `DELETE FROM test_fixture_runs WHERE id = $1::text::uuid`, runID)
	if got := queryInt(t, pool, `SELECT count(*) FROM test_fixture_accounts WHERE run_id = $1::text::uuid`, runID); got != 0 {
		t.Errorf("mapping rows after run delete = %d, want 0 (cascade)", got)
	}

	// Indexes exist (janitor partial index + account lookup index).
	for _, index := range []string{"test_fixture_runs_state_expiry_idx", "test_fixture_accounts_account_idx"} {
		if got := queryInt(t, pool, `SELECT count(*) FROM pg_indexes WHERE indexname = $1`, index); got != 1 {
			t.Errorf("index %s missing = %d, want 1", index, got)
		}
	}

	// Down 0063 (goose Down section) drops both tables; re-applying Up restores them.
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
	if _, err := provider.DownTo(ctx, 62); err != nil {
		t.Fatalf("down to 62: %v", err)
	}
	for _, table := range []string{"test_fixture_accounts", "test_fixture_runs"} {
		if tableExists(t, pool, table) {
			t.Errorf("%s still exists after Down 0063", table)
		}
	}
	if _, err := provider.UpTo(ctx, 63); err != nil {
		t.Fatalf("re-apply 0063: %v", err)
	}
	for _, table := range []string{"test_fixture_runs", "test_fixture_accounts"} {
		if !tableExists(t, pool, table) {
			t.Errorf("%s missing after re-applying 0063", table)
		}
	}
}
