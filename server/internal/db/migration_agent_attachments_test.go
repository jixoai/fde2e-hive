package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0059AgentAttachments pins migration 0059: agent_attachments
// table + api_tokens.attachment_id/issued_via='attachment' + sessions.origin_token_id,
// and its reversible Down (token-login sessions deleted, attachment tokens
// revoked before the columns/constraints are dropped; re-applying Up is clean).
func TestMigration0059AgentAttachments(t *testing.T) {
	dbURL := migrationTestDB(t, 58)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "agent_attachments") {
		t.Fatal("agent_attachments exists before 0059")
	}
	var agentID, mentorID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig059agent', 'mig059agent', 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig059mentor', 'mig059mentor', 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`).Scan(&mentorID); err != nil {
		t.Fatalf("insert mentor: %v", err)
	}

	applyMigrationsAfter(t, dbURL, 59)
	if !tableExists(t, pool, "agent_attachments") {
		t.Fatal("agent_attachments missing after 0059 Up")
	}
	// Self-attachment rejected by CHECK.
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id)
		VALUES ($1::text::uuid, $1::text::uuid)`, agentID); err == nil {
		t.Error("self attachment accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("self attachment error = %v, want check violation", err)
	}
	// One active pair only (partial unique index); after revoke a new row is allowed.
	var attID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id)
		VALUES ($1::text::uuid, $2::text::uuid)
		RETURNING id::text`, agentID, mentorID).Scan(&attID); err != nil {
		t.Fatalf("insert attachment: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id)
		VALUES ($1::text::uuid, $2::text::uuid)`, agentID, mentorID); err == nil {
		t.Error("duplicate active pair accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("duplicate pair error = %v, want unique violation", err)
	}
	mustExec(t, pool, `UPDATE agent_attachments SET revoked_at = now() WHERE id = $1::text::uuid`, attID)
	mustExec(t, pool, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id)
		VALUES ($1::text::uuid, $2::text::uuid)`, agentID, mentorID)

	// api_tokens: attachment_id + issued_via='attachment' accepted, unknown value rejected.
	var tokenID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via, attachment_id)
		VALUES ($1::text::uuid, 'attach token', 'hive_mig59', repeat('a', 64), ARRAY['mail:read']::text[], 'attachment', $2::text::uuid)
		RETURNING id::text`, agentID, attID).Scan(&tokenID); err != nil {
		t.Fatalf("insert attachment token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'bad', 'hive_bad', repeat('b', 64), ARRAY['mail:read']::text[], 'unknown_source')`, agentID); err == nil {
		t.Error("unknown issued_via accepted")
	} else if !isVersionViolation(err) {
		t.Errorf("unknown issued_via error = %v, want check violation", err)
	}

	// sessions.origin_token_id accepted; a token-login session row.
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience, origin_token_id)
		VALUES (repeat('c', 64), $1::text::uuid, now() + interval '1 hour', 'hive', $2::text::uuid)`, agentID, tokenID); err != nil {
		t.Fatalf("insert token-login session: %v", err)
	}

	// Down 0059 -> 58: token-login sessions deleted, attachment tokens revoked
	// (issued_via rewritten), columns dropped, table gone.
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
	if _, err := provider.DownTo(ctx, 58); err != nil {
		t.Fatalf("down to 58: %v", err)
	}
	if tableExists(t, pool, "agent_attachments") {
		t.Error("agent_attachments still exists after Down 0059")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = repeat('c', 64)`); got != 0 {
		t.Errorf("token-login session rows after Down = %d, want 0 (deleted)", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NOT NULL`, tokenID); got != 1 {
		t.Errorf("attachment token revoked after Down = %d, want 1", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='sessions' AND column_name='origin_token_id'`); got != 0 {
		t.Error("sessions.origin_token_id still exists after Down")
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='api_tokens' AND column_name='attachment_id'`); got != 0 {
		t.Error("api_tokens.attachment_id still exists after Down")
	}
	// Re-apply Up 59: structure restored cleanly.
	if _, err := provider.UpTo(ctx, 59); err != nil {
		t.Fatalf("re-apply 0059: %v", err)
	}
	if !tableExists(t, pool, "agent_attachments") {
		t.Error("agent_attachments missing after re-applying 0059")
	}
}
