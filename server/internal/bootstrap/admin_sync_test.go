package bootstrap_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/bootstrap"
)

func TestSyncAdminCreateIdempotentResetAndRevoke(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()

	username := "sync" + randomHex(t, 8)
	const (
		password    = "sync-admin-password-1"
		newPassword = "sync-admin-password-2"
	)

	var accountIDs []string
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range accountIDs {
			_, _ = pool.Exec(cleanupCtx,
				`DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, id)
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::uuid`, id)
		}
	})

	// --- create ---
	created, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
		Username:    strings.ToUpper(username),
		Password:    password,
		DisplayName: "Sync Admin",
	})
	if err != nil {
		t.Fatalf("SyncAdmin(create) error = %v", err)
	}
	accountIDs = append(accountIDs, created.AccountID)
	if !created.Created || created.Promoted || created.PasswordReset {
		t.Errorf("create result = %+v, want Created=true only", created)
	}
	if created.Username != username {
		t.Errorf("username = %q, want normalized %q", created.Username, username)
	}
	if created.Status != "active" {
		t.Errorf("status = %q, want active", created.Status)
	}

	var (
		role, status, createdVia, displayName string
	)
	if err := pool.QueryRow(ctx, `
		SELECT role, status, created_via, display_name
		FROM accounts WHERE id = $1::uuid`, created.AccountID).
		Scan(&role, &status, &createdVia, &displayName); err != nil {
		t.Fatalf("load created account: %v", err)
	}
	if role != "admin" || status != "active" || createdVia != "internal" {
		t.Errorf("account flags = role=%s status=%s created_via=%s", role, status, createdVia)
	}
	if displayName != "Sync Admin" {
		t.Errorf("display_name = %q", displayName)
	}

	var storedHash string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		created.AccountID).Scan(&storedHash); err != nil {
		t.Fatalf("load credential: %v", err)
	}
	if ok, err := auth.VerifyPassword(storedHash, password); err != nil || !ok {
		t.Fatalf("VerifyPassword(env password) = (%v, %v), want (true, nil)", ok, err)
	}

	// --- rerun with the same password: no hash churn, no revocation ---
	rerun, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
		Username:    username,
		Password:    password,
		DisplayName: "Sync Admin",
	})
	if err != nil {
		t.Fatalf("SyncAdmin(rerun) error = %v", err)
	}
	if rerun.Created || rerun.Promoted || rerun.PasswordReset {
		t.Errorf("rerun result = %+v, want no-op", rerun)
	}
	var hashAfterRerun string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		created.AccountID).Scan(&hashAfterRerun); err != nil {
		t.Fatalf("reload credential: %v", err)
	}
	if hashAfterRerun != storedHash {
		t.Error("rerun rotated the stored password hash")
	}

	// Seed one live session and one personal API token to prove rotation revokes them.
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`,
		randomHex(t, 64), created.AccountID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, 'sync-test', 'hvt_sync', $2, ARRAY['console'])`,
		created.AccountID, randomHex(t, 64)); err != nil {
		t.Fatalf("insert api token: %v", err)
	}

	// --- rotate to a new password + display name ---
	reset, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
		Username:    username,
		Password:    newPassword,
		DisplayName: "Sync Admin Renamed",
	})
	if err != nil {
		t.Fatalf("SyncAdmin(reset) error = %v", err)
	}
	if reset.Created || reset.Promoted || !reset.PasswordReset || !reset.DisplayNameUpdated {
		t.Errorf("reset result = %+v, want PasswordReset=true DisplayNameUpdated=true", reset)
	}
	if reset.SessionsRevoked != 1 || reset.APITokensRevoked != 1 {
		t.Errorf("revoked sessions/tokens = %d/%d, want 1/1", reset.SessionsRevoked, reset.APITokensRevoked)
	}

	var newHash string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		created.AccountID).Scan(&newHash); err != nil {
		t.Fatalf("load rotated credential: %v", err)
	}
	if ok, err := auth.VerifyPassword(newHash, newPassword); err != nil || !ok {
		t.Fatalf("VerifyPassword(new) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := auth.VerifyPassword(newHash, password); err != nil || ok {
		t.Fatalf("VerifyPassword(old after reset) = (%v, %v), want (false, nil)", ok, err)
	}
	if newHash == storedHash {
		t.Error("reset reused the previous credential hash")
	}

	var sessions, liveTokens int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, created.AccountID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Errorf("live sessions = %d, want 0", sessions)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM api_tokens
		WHERE account_id = $1::uuid AND revoked_at IS NULL`, created.AccountID).Scan(&liveTokens); err != nil {
		t.Fatal(err)
	}
	if liveTokens != 0 {
		t.Errorf("live API tokens = %d, want 0", liveTokens)
	}

	// The reset is audited without any plaintext secret.
	var meta string
	if err := pool.QueryRow(ctx, `
		SELECT meta::text FROM audit_events
		WHERE account_id = $1::uuid AND event_type = 'password.reset'
		ORDER BY id DESC LIMIT 1`, created.AccountID).Scan(&meta); err != nil {
		t.Fatalf("load password.reset audit: %v", err)
	}
	if strings.Contains(meta, newPassword) || strings.Contains(meta, password) || strings.Contains(meta, newHash) {
		t.Error("password.reset audit meta contains credential material")
	}

	// --- an existing non-admin account is promoted and given the env password ---
	promoteUsername := "syncpromo" + randomHex(t, 8)
	var promoteID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'open')
		RETURNING id::text`, promoteUsername).Scan(&promoteID); err != nil {
		t.Fatalf("insert pre-existing account: %v", err)
	}
	accountIDs = append(accountIDs, promoteID)

	promoted, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
		Username: promoteUsername,
		Password: password,
	})
	if err != nil {
		t.Fatalf("SyncAdmin(promote) error = %v", err)
	}
	if promoted.Created || !promoted.Promoted || !promoted.PasswordReset {
		t.Errorf("promote result = %+v, want Promoted=true PasswordReset=true", promoted)
	}
	var promoteRole, promoteStatus string
	if err := pool.QueryRow(ctx,
		`SELECT role, status FROM accounts WHERE id = $1::uuid`, promoteID).Scan(&promoteRole, &promoteStatus); err != nil {
		t.Fatal(err)
	}
	if promoteRole != "admin" || promoteStatus != "active" {
		t.Errorf("promoted account = role=%s status=%s, want admin/active", promoteRole, promoteStatus)
	}

	// --- a banned admin is not silently unbanned ---
	if _, err := pool.Exec(ctx,
		`UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, created.AccountID); err != nil {
		t.Fatal(err)
	}
	banned, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
		Username:    username,
		Password:    newPassword,
		DisplayName: "Sync Admin Renamed",
	})
	if err != nil {
		t.Fatalf("SyncAdmin(banned) error = %v", err)
	}
	if banned.Status != "banned" {
		t.Errorf("status = %q, want banned", banned.Status)
	}
	if err := pool.QueryRow(ctx,
		`SELECT status FROM accounts WHERE id = $1::uuid`, created.AccountID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "banned" {
		t.Errorf("banned account was unexpectedly changed to %q", status)
	}
}

func TestSyncAdminRejectsExternalPromotion(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()
	username := "syncext" + randomHex(t, 8)
	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'external', 'human', 'user', 'active', 'open')
		RETURNING id::text`, username).Scan(&accountID); err != nil {
		t.Fatalf("insert external account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, accountID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1::uuid`, accountID)
	})
	if _, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{Username: username, Password: "valid-password-1234"}); err == nil {
		t.Fatal("SyncAdmin promoted external account to admin, want rejection")
	}
	var role string
	if err := pool.QueryRow(ctx, `SELECT role FROM accounts WHERE id = $1::uuid`, accountID).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if role != "user" {
		t.Errorf("external account role = %q, want user (unchanged)", role)
	}
}

func TestSyncAdminValidation(t *testing.T) {
	tests := []struct {
		name  string
		input bootstrap.SyncAdminInput
		want  string
	}{
		{name: "short username", input: bootstrap.SyncAdminInput{Username: "no", Password: "valid-password-1234"}, want: "username"},
		{name: "reserved username", input: bootstrap.SyncAdminInput{Username: "admin", Password: "valid-password-1234"}, want: "reserved"},
		{name: "short password", input: bootstrap.SyncAdminInput{Username: "validuser", Password: "short"}, want: "password"},
		{name: "control chars in display name", input: bootstrap.SyncAdminInput{Username: "validuser", Password: "valid-password-1234", DisplayName: "bad\u0000name"}, want: "display name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bootstrap.SyncAdmin(context.Background(), nil, tt.input)
			if err == nil {
				t.Fatal("SyncAdmin() error = nil, want validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}
