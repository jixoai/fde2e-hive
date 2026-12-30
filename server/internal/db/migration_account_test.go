package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// migrationTestDB creates an isolated temporary database, applies migrations
// only up to legacyVersion, and returns a cleanup-registered connection URL.
func migrationTestDB(t *testing.T, upTo int64) string {
	t.Helper()
	base, err := url.Parse(testDatabaseURL())
	if err != nil {
		t.Fatalf("parse test database url: %v", err)
	}
	admin := *base
	admin.Path = "/postgres"
	adminDB, err := sql.Open("pgx", admin.String())
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	if err := adminDB.Ping(); err != nil {
		_ = adminDB.Close()
		t.Skipf("PostgreSQL unavailable for isolated migration test: %v", err)
	}
	name := "hive_acct_mig_" + strings.ToLower(randomHex(t, 8))
	if _, err := adminDB.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Skipf("cannot create isolated test database (skip): %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = adminDB.ExecContext(ctx,
			`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, name)
		_, _ = adminDB.ExecContext(ctx, `DROP DATABASE IF EXISTS `+name)
		_ = adminDB.Close()
	})
	target := *base
	target.Path = "/" + name
	dbURL := target.String()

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
	if _, err := provider.UpTo(context.Background(), upTo); err != nil {
		t.Fatalf("apply migrations up to %d: %v", upTo, err)
	}
	return dbURL
}

func applyMigrationsAfter(t *testing.T, dbURL string, version int64) {
	t.Helper()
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
	if _, err := provider.UpTo(context.Background(), version); err != nil {
		t.Fatalf("apply migrations to %d: %v", version, err)
	}
}

func mustExec(t *testing.T, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func isVersionViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23514" || pgErr.Code == "23505" || pgErr.Code == "23502")
}

func TestAccountDomainsMigrationBackfillAndConstraints(t *testing.T) {
	// Stop at the last pre-hive-account-domains migration, seed legacy fixtures,
	// then run 0040..0044.
	dbURL := migrationTestDB(t, 39)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Legacy accounts covering every design §2 backfill branch.
	var adminID, userID, staffID, personalOwnerID, personalOpenID, subID, agentOwnerID, orphanPersonalID string
	insert := func(username, kind, role, createdVia string, parent any) string {
		var id string
		query := `INSERT INTO accounts (username, display_name, kind, parent_id, role, status, created_via)
		          VALUES ($1, $1, $2, $3::uuid, $4, 'active', $5) RETURNING id::text`
		if err := pool.QueryRow(ctx, query, username, kind, parent, role, createdVia).Scan(&id); err != nil {
			t.Fatalf("insert legacy account %s: %v", username, err)
		}
		return id
	}
	adminID = insert("legacyadmin", "personal", "admin", "internal", nil)
	userID = insert("legacyuser1", "user", "user", "open", nil)
	staffID = insert("legacystaff1", "personal", "user", "internal", nil)
	personalOpenID = insert("legacyperson1", "personal", "user", "open", nil)
	personalOwnerID = insert("legacyparent1", "personal", "user", "internal", nil)
	subID = insert("legacysub0001", "sub", "user", "internal", personalOwnerID)
	orphanPersonalID = insert("legacypersonal2", "personal", "user", "invite", nil)
	_ = orphanPersonalID
	agentOwnerID = insert("legacyagent01", "personal", "user", "internal", nil)
	sub2ID := insert("legacysub0002", "sub", "user", "internal", agentOwnerID)

	// Legacy capability catalog rows (chat.basic absent, dive/tokenapi present as of 0035).
	mustExec(t, pool, `INSERT INTO capability_definitions (slug, name, description, group_key) VALUES
		('tunnels:read', 'tunnels', '', 'tunnels'),
		('tokenapi:read', 'tokenapi', '', 'tokenapi'),
		('accounts:write', 'accounts', '', 'accounts'),
		('mail.basic', 'mail', '', 'mail')
		ON CONFLICT (slug) DO NOTHING`)

	// Parent grants: one external-grantable (tokenapi:read) and one internal-only
	// (accounts:write); sub has its own expired domain grant to check equivalence.
	mustExec(t, pool, `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES
		($1::uuid, 'tokenapi:read', 'manual'),
		($1::uuid, 'accounts:write', 'manual'),
		($2::uuid, 'mail.basic', 'manual'),
		($3::uuid, 'tunnels:read', 'manual')`, personalOwnerID, staffID, subID)
	mustExec(t, pool, `UPDATE capability_grants SET expires_at = now() - interval '1 hour'
		WHERE account_id = $1::uuid AND capability_slug = 'tunnels:read'`, subID)

	// External account holding a mailbox + active account_emails (must be cleaned).
	var extMailboxID, extOtherMailboxID string
	var extEmailID, internalEmailID string
	mustExec(t, pool, `INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, display_name, status)
		VALUES ('legacyperson1@fde2e.com', 'legacyperson1', 'fde2e.com', 'account', $1::uuid, 'Legacy', 'active')
		RETURNING id::text`, personalOpenID)
	if err := pool.QueryRow(ctx, `SELECT id::text FROM mailboxes WHERE address = 'legacyperson1@fde2e.com'`).Scan(&extMailboxID); err != nil {
		t.Fatalf("load ext mailbox: %v", err)
	}
	mustExec(t, pool, `INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, display_name, status)
		VALUES ('legacystaff1@fde2e.com', 'legacystaff1', 'fde2e.com', 'account', $1::uuid, 'Staff', 'active')`, staffID)
	if err := pool.QueryRow(ctx, `SELECT id::text FROM mailboxes WHERE address = 'legacystaff1@fde2e.com'`).Scan(&extOtherMailboxID); err != nil {
		t.Fatalf("load staff mailbox: %v", err)
	}
	mustExec(t, pool, `INSERT INTO account_emails (account_id, address, source, is_primary, status) VALUES
		($1::uuid, 'legacyperson1@fde2e.com', 'mailbox', true, 'active'),
		($2::uuid, 'legacystaff1@fde2e.com', 'mailbox', true, 'active')
		RETURNING id::text`, personalOpenID, staffID)
	if err := pool.QueryRow(ctx, `SELECT id::text FROM account_emails WHERE account_id = $1::uuid AND address = 'legacyperson1@fde2e.com'`, personalOpenID).Scan(&extEmailID); err != nil {
		t.Fatalf("load ext email: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM account_emails WHERE account_id = $1::uuid AND address = 'legacystaff1@fde2e.com'`, staffID).Scan(&internalEmailID); err != nil {
		t.Fatalf("load staff email: %v", err)
	}

	// Legacy OIDC client + tokens + codes (old issuer == NULL).
	mustExec(t, pool, `INSERT INTO oidc_clients (client_id, name, kind, redirect_uris, scopes)
		VALUES ('echo-legacy', 'Echo', 'public', ARRAY['https://echo.example/cb'], ARRAY['openid','profile']),
		       ('chat-web', 'Chat', 'public', ARRAY['https://chat.fde2e.com/'], ARRAY['openid','profile'])
		ON CONFLICT (client_id) DO NOTHING`)
	var accessID, refreshID, codeID string
	if err := pool.QueryRow(ctx, `INSERT INTO oidc_access_tokens (client_id, account_id, scopes, expires_at)
		VALUES ('echo-legacy', $1::uuid, ARRAY['openid'], now() + interval '1 day') RETURNING id::text`, userID).Scan(&accessID); err != nil {
		t.Fatalf("insert access token: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO oidc_refresh_tokens (client_id, account_id, token_hash, scopes, auth_time, expires_at)
		VALUES ('echo-legacy', $1::uuid, repeat('a', 64), ARRAY['openid'], now(), now() + interval '30 days') RETURNING id::text`, userID).Scan(&refreshID); err != nil {
		t.Fatalf("insert refresh token: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO oidc_authorization_codes (client_id, redirect_uri, scopes, expires_at, code_hash, code_expires_at)
		VALUES ('echo-legacy', 'https://echo.example/cb', ARRAY['openid'], now() + interval '15 minutes', repeat('b', 64), now() + interval '5 minutes') RETURNING id::text`).Scan(&codeID); err != nil {
		t.Fatalf("insert authorization code: %v", err)
	}

	// Legacy session, passkey under hive RP, unused invite.
	mustExec(t, pool, `INSERT INTO sessions (token_hash, account_id, expires_at)
		VALUES (repeat('c', 64), $1::uuid, now() + interval '1 hour')`, adminID)
	var credID string
	if err := pool.QueryRow(ctx, `INSERT INTO webauthn_credentials (account_id, credential_id, public_key, rp_id, name)
		VALUES ($1::uuid, '\x0102'::bytea, '\x0304'::bytea, 'hive.fde2e.com', 'Old') RETURNING id::text`, adminID).Scan(&credID); err != nil {
		t.Fatalf("insert passkey: %v", err)
	}
	var unusedInviteID string
	if err := pool.QueryRow(ctx, `INSERT INTO invite_registrations (code_hash, code_hint, max_uses, status)
		VALUES (repeat('d', 64), '****unused', 1, 'active') RETURNING id::text`).Scan(&unusedInviteID); err != nil {
		t.Fatalf("insert unused invite: %v", err)
	}

	// Legacy agent mailbox (no account).
	var agentMailboxID string
	if err := pool.QueryRow(ctx, `INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_ref, display_name, status)
		VALUES ('echo-legacy@fde2e.com', 'echo-legacy', 'fde2e.com', 'agent', 'echo-legacy', 'Echo', 'active') RETURNING id::text`).Scan(&agentMailboxID); err != nil {
		t.Fatalf("insert agent mailbox: %v", err)
	}

	// --- Apply the hive-account-domains migration chain (0040..0044). ---
	applyMigrationsAfter(t, dbURL, 44)

	// 1) Backfill matrix.
	realmActor := func(id string) (string, string, string, string) {
		var realm, actorKind, role, backupKind string
		if err := pool.QueryRow(ctx, `SELECT realm, actor_kind, role,
			(SELECT kind FROM accounts_kind_backup b WHERE b.id = accounts.id)
			FROM accounts WHERE id = $1::uuid`, id).Scan(&realm, &actorKind, &role, &backupKind); err != nil {
			t.Fatalf("load account %s: %v", id, err)
		}
		return realm, actorKind, role, backupKind
	}
	cases := []struct {
		name, id, realm, actorKind, role, backupKind string
	}{
		{"admin→internal human admin", adminID, "internal", "human", "admin", "personal"},
		{"kind=user→external", userID, "external", "human", "user", "user"},
		{"personal+internal non-admin→internal", staffID, "internal", "human", "user", "personal"},
		{"personal+open→external", personalOpenID, "external", "human", "user", "personal"},
		{"parent of sub→external owner", personalOwnerID, "external", "human", "user", "personal"},
		{"kind=sub→external member", subID, "external", "human", "user", "sub"},
		{"personal+invite→external", orphanPersonalID, "external", "human", "user", "personal"},
		{"second parent→external", agentOwnerID, "external", "human", "user", "personal"},
		{"second sub→external member", sub2ID, "external", "human", "user", "sub"},
	}
	for _, tc := range cases {
		realm, actorKind, role, backupKind := realmActor(tc.id)
		if realm != tc.realm || actorKind != tc.actorKind || role != tc.role || backupKind != tc.backupKind {
			t.Errorf("%s = realm=%s actor=%s role=%s backupKind=%s, want %s/%s/%s/%s",
				tc.name, realm, actorKind, role, backupKind, tc.realm, tc.actorKind, tc.role, tc.backupKind)
		}
	}
	// Old kind/parent columns are gone.
	if exists := columnExists(t, pool, "accounts", "kind"); exists {
		t.Error("accounts.kind still exists after migration")
	}
	if exists := columnExists(t, pool, "accounts", "parent_id"); exists {
		t.Error("accounts.parent_id still exists after migration")
	}

	// 2) sub → org migration with external-grant subset equivalence and internal-only diff audit.
	var orgID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM orgs WHERE owner_account_id = $1::uuid`, personalOwnerID).Scan(&orgID); err != nil {
		t.Fatalf("load migrated org: %v", err)
	}
	var ownerRole, ownerStatus string
	if err := pool.QueryRow(ctx, `SELECT role, status FROM org_members WHERE org_id = $1::uuid AND account_id = $2::uuid`, orgID, personalOwnerID).Scan(&ownerRole, &ownerStatus); err != nil {
		t.Fatalf("load org owner member: %v", err)
	}
	if ownerRole != "owner" || ownerStatus != "active" {
		t.Errorf("org owner row = %s/%s, want owner/active", ownerRole, ownerStatus)
	}
	var subRole, subStatus string
	if err := pool.QueryRow(ctx, `SELECT role, status FROM org_members WHERE org_id = $1::uuid AND account_id = $2::uuid`, orgID, subID).Scan(&subRole, &subStatus); err != nil {
		t.Fatalf("load org member row: %v", err)
	}
	if subRole != "member" || subStatus != "active" {
		t.Errorf("sub org_members row = %s/%s, want member/active", subRole, subStatus)
	}
	// External-subset org grants: tokenapi:read copied; accounts:write (internal-only) not copied.
	var orgGrantCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM org_capability_grants WHERE org_id = $1::uuid`, orgID).Scan(&orgGrantCount); err != nil {
		t.Fatal(err)
	}
	if orgGrantCount != 1 {
		t.Errorf("org grant count = %d, want 1 (external-grantable subset only)", orgGrantCount)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM org_capability_grants WHERE org_id = $1::uuid AND capability_slug = 'accounts:write'`, orgID).Scan(&orgGrantCount); err != nil {
		t.Fatal(err)
	}
	if orgGrantCount != 0 {
		t.Error("internal-only accounts:write leaked into org_capability_grants")
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'org.migrate.grant_difference' AND meta->>'capability' = 'accounts:write'`); n != 1 {
		t.Errorf("internal-only grant difference audit rows = %d, want 1", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'account.sub.create' AND account_id = $1::uuid AND meta->>'orgId' = $2`, subID, orgID); n != 1 {
		t.Errorf("account.sub.create migration audit rows = %d, want 1", n)
	}
	// Effective capabilities of sub: own expired tunnels:read (migrated from sub's own
	// expired? we inserted without expiry so active) plus org tokenapi:read; never accounts:write.
	subOwnerRows := queryInt(t, pool, `SELECT count(*) FROM capability_grants g
		JOIN capability_definitions d ON d.slug = g.capability_slug
		WHERE g.account_id = $1::uuid AND d.realm_scope IN ('external','both')
		  AND (g.expires_at IS NULL OR g.expires_at > now())`, subID)
	if subOwnerRows != 0 {
		t.Errorf("sub active own external grant rows = %d, want 0 (expired tunnels:read must not shadow org)", subOwnerRows)
	}

	// 3) External account mailbox/email cleanup + constraints.
	if got := queryString(t, pool, `SELECT status FROM mailboxes WHERE id = $1::uuid`, extMailboxID); got != "deleted" {
		t.Errorf("external mailbox status = %s, want deleted", got)
	}
	if got := queryString(t, pool, `SELECT status FROM account_emails WHERE id = $1::uuid`, extEmailID); got != "disabled" {
		t.Errorf("external account_emails status = %s, want disabled", got)
	}
	if got := queryString(t, pool, `SELECT status FROM mailboxes WHERE id = $1::uuid`, extOtherMailboxID); got != "active" {
		t.Errorf("internal staff mailbox status = %s, want untouched active", got)
	}
	if got := queryString(t, pool, `SELECT status FROM account_emails WHERE id = $1::uuid`, internalEmailID); got != "active" {
		t.Errorf("internal staff account_emails status = %s, want untouched active", got)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM accounts a WHERE a.realm = 'external' AND (
		EXISTS (SELECT 1 FROM mailboxes m WHERE m.owner_account_id = a.id AND m.status <> 'deleted')
		OR EXISTS (SELECT 1 FROM account_emails e WHERE e.account_id = a.id AND e.status = 'active'))`); n != 0 {
		t.Errorf("external accounts holding active mailbox/account_emails = %d, want 0", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'mail.migrate.external_cleanup'`); n != 1 {
		t.Errorf("mail cleanup audit rows = %d, want 1", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'account.migrate.email_cleanup'`); n != 1 {
		t.Errorf("account email cleanup audit rows = %d, want 1", n)
	}
	// Constraint: external cannot be granted an active mailbox/account_emails again.
	if _, err := pool.Exec(ctx, `INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, status)
		VALUES ('legacyuser1@fde2e.com', 'legacyuser1', 'fde2e.com', 'account', $1::uuid, 'active')`, userID); !isVersionViolation(err) {
		t.Errorf("external mailbox insert error = %v, want check violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO account_emails (account_id, address, source, is_primary) VALUES ($1::uuid, 'legacyuser1@fde2e.com', 'manual', true)`, userID); !isVersionViolation(err) {
		t.Errorf("external account_emails insert error = %v, want check violation", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET realm = 'external' WHERE id = $1::uuid`, staffID); err == nil {
		t.Error("moving internal account with active mailbox to external succeeded, want rejection")
	}

	// 4) Constraints: admin only internal human; owner truth source; org grant unique; internal-only org grant rejected.
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (username, display_name, realm, actor_kind, role, created_via)
		VALUES ('extadmin01', 'x', 'external', 'human', 'admin', 'internal')`); !isVersionViolation(err) {
		t.Errorf("external admin insert error = %v, want 23514", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, userID); !isVersionViolation(err) {
		t.Errorf("external→admin update error = %v, want 23514", err)
	}
	// Owner truth source: owner row must match orgs.owner_account_id (deferred).
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var badOrgID string
	if err := tx.QueryRow(ctx, `INSERT INTO orgs (name, owner_account_id) VALUES ('Bad Org', $1::uuid) RETURNING id::text`, userID).Scan(&badOrgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert bad org: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, badOrgID, userID); err == nil {
		// deferred trigger fires at commit; force commit to observe the rejection.
		if commitErr := tx.Commit(ctx); commitErr == nil {
			t.Errorf("org with no owner row committed successfully, want owner consistency rejection")
		} else if !isVersionViolation(commitErr) {
			t.Errorf("org owner consistency commit error = %v, want 23514", commitErr)
		}
	} else {
		_ = tx.Rollback(ctx)
		if !isVersionViolation(err) {
			t.Errorf("org member insert error = %v, want 23514", err)
		}
	}
	// Unique (org_id, slug).
	mustExec(t, pool, `INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, 'tunnels:write', 'manual')
		ON CONFLICT DO NOTHING`, orgID)
	if _, err := pool.Exec(ctx, `INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, 'tunnels:write', 'manual')`, orgID); !isVersionViolation(err) {
		t.Errorf("duplicate org grant error = %v, want unique violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, 'accounts:write', 'manual')`, orgID); !isVersionViolation(err) {
		t.Errorf("internal-only org grant error = %v, want check rejection", err)
	}
	// Dissolved lifecycle fields + slug reuse after dissolve.
	var dissolvedID string
	tx2, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx2.QueryRow(ctx, `INSERT INTO orgs (name, slug, owner_account_id) VALUES ('Temp Org', 'temp-slug', $1::uuid) RETURNING id::text`, userID).Scan(&dissolvedID); err != nil {
		_ = tx2.Rollback(ctx)
		t.Fatalf("insert temp org: %v", err)
	}
	if _, err := tx2.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, dissolvedID, userID); err != nil {
		_ = tx2.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO orgs (name, slug, owner_account_id) VALUES ('Dup', 'temp-slug', $1::uuid)`, userID); !isVersionViolation(err) {
		t.Errorf("duplicate live slug error = %v, want unique violation", err)
	}
	// Dissolve: clear members, mark dissolved, then slug can be reused.
	tx3, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx3.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1::uuid`, dissolvedID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx3.Exec(ctx, `UPDATE orgs SET status='dissolved', dissolved_at=now(), dissolved_by=$2::uuid WHERE id=$1::uuid`, dissolvedID, userID); err != nil {
		t.Fatal(err)
	}
	if err := tx3.Commit(ctx); err != nil {
		t.Fatalf("commit dissolve: %v", err)
	}
	var reusedID string
	tx4, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx4.QueryRow(ctx, `INSERT INTO orgs (name, slug, owner_account_id) VALUES ('Reused', 'temp-slug', $1::uuid) RETURNING id::text`, userID).Scan(&reusedID); err != nil {
		_ = tx4.Rollback(ctx)
		t.Errorf("slug reuse after dissolve: %v", err)
	} else if _, err := tx4.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, reusedID, userID); err != nil {
		_ = tx4.Rollback(ctx)
		t.Errorf("failed to create reused org members: %v", err)
	} else if err := tx4.Commit(ctx); err != nil {
		t.Errorf("commit reused org: %v", err)
	}
	// Member row rejected on dissolved org.
	if _, err := pool.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, dissolvedID, personalOpenID); !isVersionViolation(err) {
		t.Errorf("member insert on dissolved org error = %v, want rejection", err)
	}

	// 5) capability_definitions realm_scope + chat.basic + templates + internal default backfill.
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'tunnels:read'`); got != "both" {
		t.Errorf("tunnels:read realm_scope = %s, want both", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'tokenapi:read'`); got != "both" {
		t.Errorf("tokenapi:read realm_scope = %s, want both", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'accounts:write'`); got != "internal" {
		t.Errorf("accounts:write realm_scope = %s, want internal", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'mail.basic'`); got != "internal" {
		t.Errorf("mail.basic realm_scope = %s, want internal", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM capability_definitions WHERE slug = 'chat.basic'`); got != "both" {
		t.Errorf("chat.basic realm_scope = %s, want both", got)
	}
	for _, name := range []string{"客户默认", "企业席位", "内部员工默认", "管理员"} {
		if n := queryInt(t, pool, `SELECT count(*) FROM permission_templates WHERE name = $1 AND builtin = true`, name); n != 1 {
			t.Errorf("seed template %q count = %d, want 1 builtin", name, n)
		}
	}
	// Slug validation: external template cannot include internal-only slug.
	if _, err := pool.Exec(ctx, `INSERT INTO permission_templates (name, scope, slugs) VALUES ('Bad External', 'external', ARRAY['accounts:write'])`); !isVersionViolation(err) {
		t.Errorf("external template with internal-only slug error = %v, want rejection", err)
	}
	// Internal human backfill of 内部员工默认 (source=template) and plan grants normalized.
	var staffTemplateGrants int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM capability_grants g
		JOIN permission_templates t ON t.name = '内部员工默认' AND g.capability_slug = ANY(t.slugs)
		WHERE g.account_id = $1::uuid AND g.source = 'template' AND g.template_id = t.id`, staffID).Scan(&staffTemplateGrants); err != nil {
		t.Fatal(err)
	}
	if staffTemplateGrants != 5 {
		t.Errorf("internal staff template grants = %d, want 5 (tunnels:read kept as manual)", staffTemplateGrants)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'permission-template.apply' AND account_id = $1::uuid`, staffID); n != 1 {
		t.Errorf("staff template backfill audit rows = %d, want 1", n)
	}
	// Existing manual internal grant preserved.
	if got := queryString(t, pool, `SELECT source FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'mail.basic'`, staffID); got != "manual" {
		t.Errorf("staff manual mail.basic source = %s, want manual preserved", got)
	}
	// External accounts do not get internal template backfill.
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grants g JOIN permission_templates t ON t.id = g.template_id AND t.name = '内部员工默认' WHERE g.account_id = $1::uuid`, userID); n != 0 {
		t.Errorf("external user got internal default template grants = %d, want 0", n)
	}

	// 6) App catalog initial states + legacy external Chat user authorization.
	wantAppState := map[string]string{
		"chat": "public_on", "tokenapi": "public_on", "dive": "internal_only",
		"bugsink": "internal_only", "skills": "internal_only", "magpie": "internal_only",
		"models": "internal_only", "contact": "internal_only", "tunnels": "internal_only",
		"domains": "internal_only", "webrtc": "internal_only",
	}
	for key, want := range wantAppState {
		if got := queryString(t, pool, `SELECT status FROM applications WHERE key = $1`, key); got != want {
			t.Errorf("application %s status = %s, want %s", key, got, want)
		}
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM app_authorizations a JOIN applications app ON app.id = a.app_id
		WHERE app.key = 'chat' AND a.account_id = $1::uuid AND a.status = 'active'`, userID); n != 1 {
		t.Errorf("legacy external user chat app_authorizations = %d, want 1", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'chat.basic' AND source = 'app' AND app_key = 'chat'`, userID); n != 1 {
		t.Errorf("legacy external user chat.basic app grant = %d, want 1", n)
	}

	// 7) OIDC realm_scope, issuer columns, old tokens revoked.
	if got := queryString(t, pool, `SELECT realm_scope FROM oidc_clients WHERE client_id = 'chat-web'`); got != "both" {
		t.Errorf("chat-web realm_scope = %s, want both", got)
	}
	if got := queryString(t, pool, `SELECT realm_scope FROM oidc_clients WHERE client_id = 'echo-legacy'`); got != "internal" {
		t.Errorf("echo-legacy realm_scope = %s, want internal", got)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM oidc_access_tokens WHERE id = $1::uuid AND revoked_at IS NOT NULL`, accessID); n != 1 {
		t.Error("legacy access token was not revoked")
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM oidc_refresh_tokens WHERE id = $1::uuid AND revoked_at IS NOT NULL`, refreshID); n != 1 {
		t.Error("legacy refresh token was not revoked")
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM oidc_authorization_codes WHERE id = $1::uuid AND consumed_at IS NOT NULL`, codeID); n != 1 {
		t.Error("legacy authorization code was not consumed")
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'oidc.issuer.migrate'`); n != 1 {
		t.Errorf("oidc issuer migration audit rows = %d, want 1", n)
	}
	if got := queryString(t, pool, `SELECT meta->>'newIssuer' FROM audit_events WHERE event_type = 'oidc.issuer.migrate'`); got != "https://account.fde2e.com" {
		t.Errorf("oidc issuer migration meta.newIssuer = %q, want https://account.fde2e.com", got)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'oidc.client.realm_scope'`); n != 2 {
		t.Errorf("oidc client realm_scope audit rows = %d, want 2", n)
	}

	// 8) sessions.audience, webauthn unusable, invites realm/revoked.
	if got := queryString(t, pool, `SELECT audience FROM sessions WHERE token_hash = repeat('c', 64)`); got != "accounts" {
		t.Errorf("legacy session audience = %s, want accounts", got)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM webauthn_credentials WHERE id = $1::uuid AND unusable_at IS NOT NULL AND unusable_reason = 'rp_migrated_to_accounts'`, credID); n != 1 {
		t.Errorf("legacy hive RP credential unusable rows = %d, want 1", n)
	}
	if got, realm := queryString(t, pool, `SELECT status FROM invite_registrations WHERE id = $1::uuid`, unusedInviteID),
		queryString(t, pool, `SELECT realm FROM invite_registrations WHERE id = $1::uuid`, unusedInviteID); got != "revoked" || realm != "external" {
		t.Errorf("legacy unused invite = status=%s realm=%s, want revoked/external", got, realm)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'invite.revoke' AND target_id = $1`, unusedInviteID); n != 1 {
		t.Errorf("legacy invite revoke audit rows = %d, want 1", n)
	}

	// 9) Legacy agent mailbox upgraded to account-type AI employee account.
	var migratedAccountID, migratedUsername string
	if err := pool.QueryRow(ctx, `SELECT m.owner_account_id::text, a.username
		FROM mailboxes m JOIN accounts a ON a.id = m.owner_account_id
		WHERE m.id = $1::uuid AND m.owner_type = 'account'`, agentMailboxID).Scan(&migratedAccountID, &migratedUsername); err != nil {
		t.Fatalf("legacy agent mailbox was not converted to account type: %v", err)
	}
	if migratedUsername != "echolegacy" {
		t.Errorf("migrated username = %q, want echolegacy (normalized from echo-legacy)", migratedUsername)
	}
	var realm, actorKind string
	var mustChange bool
	if err := pool.QueryRow(ctx, `SELECT realm, actor_kind, must_change_password FROM accounts WHERE id = $1::uuid`, migratedAccountID).Scan(&realm, &actorKind, &mustChange); err != nil {
		t.Fatal(err)
	}
	if realm != "internal" || actorKind != "agent" || !mustChange {
		t.Errorf("migrated AI account = realm=%s actor=%s mustChange=%v, want internal/agent/true", realm, actorKind, mustChange)
	}
	if exists := columnExists(t, pool, "mailboxes", "owner_ref"); exists {
		t.Error("mailboxes.owner_ref still exists after migration")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, status)
		VALUES ('echo2-legacy@fde2e.com', 'echo2-legacy', 'fde2e.com', 'agent', NULL, 'pending')`); !isVersionViolation(err) {
		t.Errorf("owner_type=agent mailbox insert error = %v, want rejection", err)
	}

	// 10) Down/Up rollback sanity for the whole chain.
	conn, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS,
		goose.WithTableName("hive_schema_migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(context.Background(), 39); err != nil {
		t.Fatalf("rollback to 39: %v", err)
	}
	// Legacy columns restored and data backfilled from accounts_kind_backup.
	if !columnExists(t, pool, "accounts", "kind") || !columnExists(t, pool, "accounts", "parent_id") {
		t.Error("legacy accounts columns not restored after Down")
	}
	if got := queryString(t, pool, `SELECT kind FROM accounts WHERE id = $1::uuid`, subID); got != "sub" {
		t.Errorf("rolled-back sub kind = %s, want sub", got)
	}
	if got := queryString(t, pool, `SELECT kind FROM accounts WHERE id = $1::uuid`, userID); got != "user" {
		t.Errorf("rolled-back user kind = %s, want user", got)
	}
	if exists := columnExists(t, pool, "accounts", "realm"); exists {
		t.Error("accounts.realm still exists after Down")
	}
	if _, err := provider.UpTo(context.Background(), 44); err != nil {
		t.Fatalf("re-apply to 44 after rollback: %v", err)
	}
	if got := queryString(t, pool, `SELECT realm FROM accounts WHERE id = $1::uuid`, subID); got != "external" {
		t.Errorf("re-applied sub realm = %s, want external", got)
	}
	_ = time.Now
}

func openPool(dbURL string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return pgxpool.New(ctx, dbURL)
}

// queryInt is a small scalar helper for assertions.
func queryInt(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func queryString(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, query string, args ...any) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&s); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return s
}

func columnExists(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table, column string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(), `
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`,
		table, column).Scan(&exists); err != nil {
		t.Fatalf("column exists check: %v", err)
	}
	return exists
}

var _ = fmt.Sprintf

// TestOrgCreationRequestMigration046 pins migration 0046: orgs.seat_limit
// default 5, org_creation_requests schema + partial pending unique index,
// audit_events.result, plus reversible Down.
func TestOrgCreationRequestMigration046(t *testing.T) {
	dbURL := migrationTestDB(t, 45)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	// Before 0046: no org_creation_requests, no audit result, no seat_limit default.
	if tableExists(t, pool, "org_creation_requests") {
		t.Fatal("org_creation_requests exists before 0046")
	}
	if columnExists(t, pool, "audit_events", "result") {
		t.Fatal("audit_events.result exists before 0046")
	}

	applyMigrationsAfter(t, dbURL, 46)

	// orgs.seat_limit default 5 (range check stays 1-100).
	var ownerID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ('org046owner', 'org046owner', 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	var orgID string
	var seatLimit int
	if err := pool.QueryRow(ctx, `INSERT INTO orgs (name, owner_account_id) VALUES ('默认席位组织', $1::uuid)
		RETURNING id::text, seat_limit`, ownerID).Scan(&orgID, &seatLimit); err != nil {
		// The owner consistency trigger requires an owner member row in the
		// same transaction; use one transaction so the deferred check passes.
		tx, txErr := pool.Begin(ctx)
		if txErr != nil {
			t.Fatalf("begin org tx: %v", txErr)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO orgs (name, owner_account_id) VALUES ('默认席位组织', $1::uuid) RETURNING id::text, seat_limit`, ownerID).Scan(&orgID, &seatLimit); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("insert org with default seat_limit: %v", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role) VALUES ($1::text::uuid, $2::uuid, 'owner')`, orgID, ownerID); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("insert owner member: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit org: %v", err)
		}
	}
	if seatLimit != 5 {
		t.Errorf("orgs.seat_limit default = %d, want 5", seatLimit)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO orgs (name, owner_account_id, seat_limit) VALUES ('越界席位', $1::uuid, 101)`, ownerID); err == nil {
		t.Error("seat_limit=101 accepted, want check violation")
	}
	// audit_events.result defaults ok and rejects unknown values.
	mustExec(t, pool, `INSERT INTO audit_events (actor_name, event_type) VALUES ('migration', 'test.046')`)
	if got := queryString(t, pool, `SELECT result FROM audit_events WHERE event_type='test.046'`); got != "ok" {
		t.Errorf("audit_events.result default = %q, want ok", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO audit_events (actor_name, event_type, result) VALUES ('migration', 'test.046.bad', 'weird')`); err == nil {
		t.Error("audit_events.result accepted unknown value")
	}

	// org_creation_requests constraints + partial pending unique index.
	var reqID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO org_creation_requests (requester_account_id, name, note)
		VALUES ($1::uuid, '申请组织', '备注') RETURNING id::text`, ownerID).Scan(&reqID); err != nil {
		t.Fatalf("insert org creation request: %v", err)
	}
	if got := queryString(t, pool, `SELECT status FROM org_creation_requests WHERE id=$1::text::uuid`, reqID); got != "pending" {
		t.Errorf("request default status = %q, want pending", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO org_creation_requests (requester_account_id, name) VALUES ($1::uuid, '第二条待审核')`, ownerID); err == nil {
		t.Error("second pending request for same requester accepted, want unique violation")
	}
	if _, err := pool.Exec(ctx, `UPDATE org_creation_requests SET status='approved', org_id=$2::text::uuid WHERE id=$1::text::uuid`, reqID, orgID); err != nil {
		t.Fatalf("approve request row: %v", err)
	}
	// After approval, another pending request is allowed.
	if _, err := pool.Exec(ctx, `INSERT INTO org_creation_requests (requester_account_id, name) VALUES ($1::uuid, '再次申请')`, ownerID); err != nil {
		t.Fatalf("new pending after approval: %v", err)
	}
	// Name/note/status/reject_reason constraints.
	for _, bad := range []string{
		`INSERT INTO org_creation_requests (requester_account_id, name) VALUES ($1::uuid, '')`,
		`INSERT INTO org_creation_requests (requester_account_id, name, status) VALUES ($1::uuid, 'x', 'bogus')`,
		`INSERT INTO org_creation_requests (requester_account_id, name, note) VALUES ($1::uuid, 'x', repeat('n', 501))`,
	} {
		if _, err := pool.Exec(ctx, bad, ownerID); err == nil {
			t.Errorf("invalid org_creation_requests row accepted: %s", bad)
		}
	}

	// Down 0046 (0045 remains applied): reverts 0046 objects cleanly.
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
	if _, err := provider.DownTo(ctx, 45); err != nil {
		t.Fatalf("down to 45: %v", err)
	}
	if tableExists(t, pool, "org_creation_requests") {
		t.Error("org_creation_requests still exists after Down 0046")
	}
	if columnExists(t, pool, "audit_events", "result") {
		t.Error("audit_events.result still exists after Down 0046")
	}
	if _, err := provider.UpTo(ctx, 46); err != nil {
		t.Fatalf("re-apply 0046: %v", err)
	}
	if !tableExists(t, pool, "org_creation_requests") {
		t.Error("org_creation_requests missing after re-apply 0046")
	}
}

func tableExists(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(), `
		SELECT EXISTS (SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = $1)`, table).Scan(&exists); err != nil {
		t.Fatalf("table exists check: %v", err)
	}
	return exists
}
