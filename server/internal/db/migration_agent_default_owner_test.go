package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0061AgentDefaultOwner pins migration 0061: every internal
// actor_kind=agent account without an active attachment to the default
// HiveOwner (earliest active internal human admin) is backfilled idempotently:
// existing active pairs are not duplicated, other mentors' attachments are
// preserved, humans/external accounts are untouched, migration rows carry
// created_by IS NULL plus one audit row each, and Down restores the original set.
func TestMigration0061AgentDefaultOwner(t *testing.T) {
	dbURL := migrationTestDB(t, 60)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	insertAccount := func(username, realm, actorKind, role, status string, createdAgo string) string {
		t.Helper()
		var id string
		query := `INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via, created_at)
		          VALUES ($1, $1, $2, $3, $4, $5, 'internal', now() - $6::interval)
		          RETURNING id::text`
		if err := pool.QueryRow(ctx, query, username, realm, actorKind, role, status, createdAgo).Scan(&id); err != nil {
			t.Fatalf("insert account %s: %v", username, err)
		}
		return id
	}

	// Earliest active internal human admin (the production hiveowner).
	ownerID := insertAccount("mig061owner", "internal", "human", "admin", "active", "400 days")
	// A later active admin: the earliest one must still win.
	laterAdminID := insertAccount("mig061admin2", "internal", "human", "admin", "active", "10 days")
	// A banned admin created even earlier must not be picked.
	_ = insertAccount("mig061banned", "internal", "human", "admin", "banned", "500 days")
	// Mentors / humans that need no backfill.
	otherMentorID := insertAccount("mig061mentor", "internal", "human", "user", "active", "200 days")
	humanID := insertAccount("mig061human", "internal", "human", "user", "active", "100 days")
	extHumanID := insertAccount("mig061ext", "external", "human", "user", "active", "100 days")

	agent1 := insertAccount("mig061agent1", "internal", "agent", "user", "active", "50 days")
	agent2 := insertAccount("mig061agent2", "internal", "agent", "user", "active", "40 days")
	agent3 := insertAccount("mig061agent3", "internal", "agent", "user", "active", "30 days")
	agent4 := insertAccount("mig061agent4", "internal", "agent", "user", "active", "20 days")
	agent5 := insertAccount("mig061agent5", "internal", "agent", "user", "active", "15 days")

	// Pre-existing manual rows: agent2 already attached to owner (must not be
	// duplicated), agent3 attached to another mentor (kept + backfilled),
	// agent4 has a revoked owner attachment (a new active one is backfilled),
	// agent5 has a legitimate manual row whose creator account was deleted
	// (created_by IS NULL via ON DELETE SET NULL) — must NOT be deleted by Down
	// and must NOT get a migration audit row.
	var manualOwnerPair, manualOtherPair, revokedPair, manualNullPair string
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id, created_by)
		VALUES ($1::text::uuid, $2::text::uuid, $2::text::uuid)
		RETURNING id::text`, agent2, ownerID).Scan(&manualOwnerPair); err != nil {
		t.Fatalf("insert pre-existing owner pair: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id, created_by)
		VALUES ($1::text::uuid, $2::text::uuid, $3::text::uuid)
		RETURNING id::text`, agent3, otherMentorID, ownerID).Scan(&manualOtherPair); err != nil {
		t.Fatalf("insert pre-existing other mentor pair: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id, created_by, revoked_at)
		VALUES ($1::text::uuid, $2::text::uuid, $3::text::uuid, now() - interval '1 day')
		RETURNING id::text`, agent4, ownerID, ownerID).Scan(&revokedPair); err != nil {
		t.Fatalf("insert revoked owner pair: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id, created_by)
		VALUES ($1::text::uuid, $2::text::uuid, NULL)
		RETURNING id::text`, agent5, otherMentorID).Scan(&manualNullPair); err != nil {
		t.Fatalf("insert pre-existing NULL-creator manual pair: %v", err)
	}

	manualBefore := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE created_by IS NOT NULL`)
	if manualBefore != 3 {
		t.Fatalf("precondition manual rows = %d, want 3", manualBefore)
	}
	allBefore := queryInt(t, pool, `SELECT count(*) FROM agent_attachments`)
	if allBefore != 4 {
		t.Fatalf("precondition all rows = %d, want 4", allBefore)
	}

	applyMigrationsAfter(t, dbURL, 61)
	// The pre-existing NULL-creator manual row must not be attributed to the
	// migration (no migration audit for it) and must not be duplicated.
	if got := queryInt(t, pool,
		`SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061' AND meta->>'attachmentId' = $1::text`, manualNullPair); got != 0 {
		t.Errorf("pre-existing NULL-creator row got %d migration audit rows, want 0", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid`, manualNullPair); got != 1 {
		t.Errorf("pre-existing NULL-creator row after Up = %d, want 1", got)
	}

	// Every internal agent (agent1..agent5) now has an active attachment to the
	// earliest admin; agent2 is not duplicated (1 row total for that pair).
	for name, agentID := range map[string]string{
		"agent1": agent1, "agent2": agent2, "agent3": agent3, "agent4": agent4, "agent5": agent5,
	} {
		activeToOwner := queryInt(t, pool,
			`SELECT count(*) FROM agent_attachments WHERE agent_account_id = $1::text::uuid AND mentor_account_id = $2::text::uuid AND revoked_at IS NULL`,
			agentID, ownerID)
		if activeToOwner != 1 {
			t.Errorf("%s active attachments to earliest admin = %d, want 1", name, activeToOwner)
		}
	}
	// agent2's manual row is untouched (same id, created_by set).
	if got := queryInt(t, pool,
		`SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid AND created_by IS NOT NULL AND revoked_at IS NULL`,
		manualOwnerPair); got != 1 {
		t.Errorf("pre-existing owner pair modified by migration (rows = %d, want 1)", got)
	}
	// agent3: other-mentor attachment preserved + new owner attachment.
	if got := queryInt(t, pool,
		`SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid AND revoked_at IS NULL AND mentor_account_id = $2::text::uuid`,
		manualOtherPair, otherMentorID); got != 1 {
		t.Errorf("other-mentor attachment not preserved (rows = %d, want 1)", got)
	}
	// agent4: the revoked owner row stays revoked; the backfill is a new row.
	if got := queryInt(t, pool,
		`SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid AND revoked_at IS NOT NULL`,
		revokedPair); got != 1 {
		t.Errorf("revoked pair resurrected by migration")
	}
	// Humans / external accounts never get an attachment.
	for name, id := range map[string]string{"human": humanID, "external": extHumanID, "laterAdmin": laterAdminID} {
		if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE agent_account_id = $1::text::uuid`, id); got != 0 {
			t.Errorf("%s has %d attachment rows, want 0", name, got)
		}
	}
	// Backfilled rows target the earliest active admin (never the later/banned one),
	// carry expires_at NULL and created_by NULL (migration marker).
	if got := queryInt(t, pool,
		`SELECT count(*) FROM agent_attachments WHERE created_by IS NULL AND revoked_at IS NULL AND expires_at IS NOT NULL`); got != 0 {
		t.Errorf("migration rows with non-null expires_at = %d, want 0", got)
	}
	if got := queryInt(t, pool,
		`SELECT count(*) FROM agent_attachments WHERE created_by IS NULL AND mentor_account_id = $1::text::uuid`, laterAdminID); got != 0 {
		t.Errorf("migration attached agents to a non-earliest admin: %d rows", got)
	}
	migrationInserted := queryInt(t, pool,
		`SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061' AND event_type = 'agent.attachment.create' AND meta->>'source' = 'migration:0061' AND meta->>'reason' = 'default_owner_backfill'`)
	// agent1, agent3, agent4, agent5 get new rows (agent2 already had the owner pair).
	if migrationInserted != 4 {
		t.Errorf("migration-inserted rows = %d, want 4 (agent1, agent3, agent4, agent5)", migrationInserted)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE created_by IS NULL`); got != migrationInserted+1 {
		t.Errorf("NULL-creator rows after Up = %d, want %d (migration rows + 1 manual)", got, migrationInserted+1)
	}
	if got := queryInt(t, pool,
		`SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061' AND meta->>'agentAccountId' = $1::text`, agent1); got != 1 {
		t.Errorf("agent1 audit rows = %d, want 1", got)
	}
	// Seed an attachment token on a migration-created row so Down's revocation
	// is exercised.
	migrationAttID := queryString(t, pool,
		`SELECT e.meta->>'attachmentId' FROM audit_events e WHERE e.actor_name='migration:0061' AND e.meta->>'agentAccountId' = $1::text LIMIT 1`, agent1)
	var migrationTokenID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via, attachment_id)
		VALUES ($1::text::uuid, '挂靠令牌 · mig061', 'hive_mig061', repeat('a', 64), ARRAY['account:read']::text[], 'attachment', $2::text::uuid)
		RETURNING id::text`, agent1, migrationAttID).Scan(&migrationTokenID); err != nil {
		t.Fatalf("seed migration attachment token: %v", err)
	}

	// Down 0061 -> 60: only manual rows remain (including the manual NULL-creator
	// row); migration tokens revoked; migration rows removed; audit rows cleaned.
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
	if _, err := provider.DownTo(ctx, 60); err != nil {
		t.Fatalf("down to 60: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments`); got != allBefore {
		t.Errorf("rows after Down = %d, want %d (manual rows only)", got, allBefore)
	}
	for id, want := range map[string]int{
		manualOwnerPair: 1, manualOtherPair: 1, revokedPair: 1, manualNullPair: 1,
	} {
		if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid`, id); got != want {
			t.Errorf("manual row %s after Down = %d, want %d", id, got, want)
		}
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid`, migrationAttID); got != 0 {
		t.Errorf("migration-created row survived Down (rows = %d, want 0)", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NOT NULL`, migrationTokenID); got != 1 {
		t.Errorf("migration attachment token after Down revoked = %d, want 1", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061'`); got != 0 {
		t.Errorf("migration audit rows after Down = %d, want 0", got)
	}

	// Re-apply Up: the same backfill set is restored.
	if _, err := provider.UpTo(ctx, 61); err != nil {
		t.Fatalf("re-apply 0061: %v", err)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061'`); got != migrationInserted {
		t.Errorf("migration audit rows after re-Up = %d, want %d", got, migrationInserted)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE created_by IS NULL`); got != migrationInserted+1 {
		t.Errorf("NULL-creator rows after re-Up = %d, want %d (migration rows + 1 manual)", got, migrationInserted+1)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::text::uuid`, manualNullPair); got != 1 {
		t.Errorf("manual NULL-creator row after re-Up = %d, want 1", got)
	}
}

// TestMigration0061SkipsWithoutAdmin pins the no-admin guard: without any
// active internal human admin the migration inserts nothing and writes no audit.
func TestMigration0061SkipsWithoutAdmin(t *testing.T) {
	dbURL := migrationTestDB(t, 60)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if _, err := pool.Exec(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('mig061noagent', 'mig061noagent', 'internal', 'agent', 'user', 'active', 'internal')`); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	applyMigrationsAfter(t, dbURL, 61)
	if got := queryInt(t, pool, `SELECT count(*) FROM agent_attachments`); got != 0 {
		t.Errorf("attachments without admin = %d, want 0", got)
	}
	if got := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE actor_name = 'migration:0061'`); got != 0 {
		t.Errorf("audit rows without admin = %d, want 0", got)
	}
}
