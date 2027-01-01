package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0062TokenInURLNoSession pins migration 0062: URL tokens stay in
// the page URL and never create sessions rows. Up deletes token-origin session
// rows (origin_token_id NOT NULL), drops sessions_origin_token_idx and the
// sessions.origin_token_id column while normal sessions survive; Down restores
// the column and index; re-applying Up is clean.
func TestMigration0062TokenInURLNoSession(t *testing.T) {
	dbURL := migrationTestDB(t, 61)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='sessions' AND column_name='origin_token_id'`); got != 1 {
		t.Fatalf("sessions.origin_token_id missing before 0062: count=%d", got)
	}

	// Seed an AI employee, a token, a token-origin session and a normal session.
	var agentID, tokenID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig062agent', 'mig062agent', 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'mig062 token', 'hive_mig62', repeat('a', 64), ARRAY['mail:read']::text[], 'self_service')
		RETURNING id::text`, agentID).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience, origin_token_id)
		VALUES (repeat('b', 64), $1::text::uuid, now() + interval '1 hour', 'hive', $2::text::uuid)`, agentID, tokenID)
	mustExec(t, pool, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience)
		VALUES (repeat('c', 64), $1::text::uuid, now() + interval '1 hour', 'accounts')`, agentID)

	applyMigrationsAfter(t, dbURL, 62)

	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='sessions' AND column_name='origin_token_id'`); got != 0 {
		t.Error("sessions.origin_token_id still exists after 0062 Up")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM pg_indexes WHERE tablename='sessions' AND indexname='sessions_origin_token_idx'`); got != 0 {
		t.Error("sessions_origin_token_idx still exists after 0062 Up")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = repeat('b', 64)`); got != 0 {
		t.Errorf("token-origin session rows after Up = %d, want 0 (deleted)", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = repeat('c', 64)`); got != 1 {
		t.Errorf("normal session rows after Up = %d, want 1 (preserved)", got)
	}

	// Down 0062 restores the column and its partial index.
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
	if _, err := provider.DownTo(ctx, 61); err != nil {
		t.Fatalf("down to 61: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='sessions' AND column_name='origin_token_id'`); got != 1 {
		t.Error("sessions.origin_token_id not restored after Down 0062")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM pg_indexes WHERE tablename='sessions' AND indexname='sessions_origin_token_idx'`); got != 1 {
		t.Error("sessions_origin_token_idx not restored after Down 0062")
	}
	// A token-origin row is accepted again after the rollback.
	mustExec(t, pool, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience, origin_token_id)
		VALUES (repeat('d', 64), $1::text::uuid, now() + interval '1 hour', 'hive', $2::text::uuid)`, agentID, tokenID)

	// Re-apply Up 62: column gone and the new token-origin row cleaned up.
	if _, err := provider.UpTo(ctx, 62); err != nil {
		t.Fatalf("re-apply 0062: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='sessions' AND column_name='origin_token_id'`); got != 0 {
		t.Error("sessions.origin_token_id still exists after re-applying 0062")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = repeat('d', 64)`); got != 0 {
		t.Errorf("token-origin rows after re-apply = %d, want 0", got)
	}
}
