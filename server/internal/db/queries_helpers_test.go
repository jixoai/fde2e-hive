package db_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryTestSuffix returns a lowercase alphanumeric token that is safe inside
// usernames, fqdns, subdomains and capability slugs.
func queryTestSuffix(t *testing.T) string {
	t.Helper()
	var raw [5]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(raw[:])
}

func queryTestUsername(suffix, prefix string) string {
	// accounts_username_format: ^[a-z0-9]{3,30}$
	return prefix + suffix
}

func strPtr(value string) *string { return &value }

func sha256HexOf(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func pgTimestamptz(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value, Valid: true}
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return raw
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// seedQueryAccount inserts an internal human account row directly (no
// credential) and registers its cleanup.
func seedQueryAccount(t *testing.T, pool *pgxpool.Pool, username, role, status, kind string, parentID *string) string {
	t.Helper()
	return seedQueryAccountRealm(t, pool, username, role, status, "internal", "human")
}

// seedQueryAccountRealm inserts an account row with explicit realm/actor_kind.
func seedQueryAccountRealm(t *testing.T, pool *pgxpool.Pool, username, role, status, realm, actorKind string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(),
		`INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		 VALUES ($1, $2, $3, $4, $5, $6, 'internal')
		 RETURNING id::text`,
		username, "Test "+username, realm, actorKind, role, status,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed account %s: %v", username, err)
	}
	trackQueryAccount(t, pool, id)
	return id
}

func trackQueryAccount(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	t.Cleanup(func() {
		// Accounts cascade to credentials/sessions/tokens/domains/tunnels/
		// grants/redemptions; audit rows keep NULL account ids by design.
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1::text::uuid`, id)
	})
}

// seedQueryCapabilityDefinition inserts a catalog row and cleans grants before
// deleting the definition (grants reference definitions with RESTRICT).
func seedQueryCapabilityDefinition(t *testing.T, pool *pgxpool.Pool, slug, name, group string) {
	t.Helper()
	// Definitions reference capability_groups (0003); ad-hoc test groups are
	// upserted so the fixture stays self-contained.
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO capability_groups (key, name, sort_order) VALUES ($1, $1, 999)
		 ON CONFLICT (key) DO NOTHING`, group,
	); err != nil {
		t.Fatalf("seed capability group %s: %v", group, err)
	}
	_, err := pool.Exec(context.Background(),
		`INSERT INTO capability_definitions (slug, name, description, group_key, realm_scope)
		 VALUES ($1, $2, '测试能力', $3, 'both')`,
		slug, name, group,
	)
	if err != nil {
		t.Fatalf("seed capability %s: %v", slug, err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM capability_grants WHERE capability_slug = $1`, slug)
		_, _ = pool.Exec(ctx, `DELETE FROM capability_definitions WHERE slug = $1`, slug)
	})
}

func cleanupQueryAuditActors(t *testing.T, pool *pgxpool.Pool, actors ...string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			`DELETE FROM audit_events WHERE actor_name = ANY($1::text[])`, actors)
	})
}

func cleanupQueryInvite(t *testing.T, pool *pgxpool.Pool, inviteID string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM invite_registrations WHERE id = $1::text::uuid`, inviteID)
	})
}

// insertQueryAudit writes an audit fact with an explicit timestamp so range and
// cursor tests are deterministic. Returns the generated id.
func insertQueryAudit(t *testing.T, pool *pgxpool.Pool, accountID *string, actor, eventType, summary, severity, ip string, at time.Time) int64 {
	t.Helper()
	var ipArg *string
	if ip != "" {
		ipArg = &ip
	}
	var id int64
	err := pool.QueryRow(context.Background(),
		`INSERT INTO audit_events (account_id, actor_name, event_type, summary, severity, ip, meta, created_at)
		 VALUES ($1::text::uuid, $2, $3, $4, $5, $6::inet, '{}'::jsonb, $7)
		 RETURNING id`,
		accountID, actor, eventType, summary, severity, ipArg, at,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert audit %s: %v", eventType, err)
	}
	return id
}

// mustQNoRows converts "expected no row" checks into a test failure when a row
// is returned, and asserts errors.Is(err, pgx.ErrNoRows) otherwise.
func mustQNoRows(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected pgx.ErrNoRows, got a row", what)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("%s: expected pgx.ErrNoRows, got %v", what, err)
	}
}
