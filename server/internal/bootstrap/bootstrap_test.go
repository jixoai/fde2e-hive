package bootstrap_test

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/bootstrap"
	"github.com/jixoai/fde2e-hive/server/internal/db"
)

// defaultTestDatabaseURL is the isolated Go dev database (never the Node `hive`
// database). Override with TEST_DATABASE_URL; when that variable is set the
// test must connect, otherwise an unreachable database skips with a message.
const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if !explicit {
		url = defaultTestDatabaseURL
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL to run them", url, err)
	}
	t.Cleanup(pool.Close)

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func TestEnsureAdminCreateIdempotentAndVerifyPassword(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()

	username := "boot" + randomHex(t, 8)
	const password = "correct horse battery staple"
	const wrongPassword = "wrong-password-1234"

	var accountIDs []string
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range accountIDs {
			// Delete audit rows first (account_id is ON DELETE SET NULL, so they
			// would otherwise survive account deletion).
			_, _ = pool.Exec(cleanupCtx,
				`DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, id)
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::uuid`, id)
		}
	})

	// --- create ---
	first, err := bootstrap.EnsureAdmin(ctx, pool, bootstrap.AdminInput{
		Username:    "  " + strings.ToUpper(username) + " ",
		Password:    password,
		DisplayName: "Bootstrap Tester",
	})
	if err != nil {
		t.Fatalf("EnsureAdmin(create) error = %v", err)
	}
	accountIDs = append(accountIDs, first.AccountID)
	if !first.Created || first.Promoted {
		t.Errorf("first result = %+v, want Created=true Promoted=false", first)
	}
	if first.Username != username {
		t.Errorf("username = %q, want normalized %q", first.Username, username)
	}

	// Account flags match the Node bootstrap semantics.
	var (
		kind, actorKind, role, status, createdVia, displayName string
		mustChange                                             bool
		initialExpires                                         *time.Time
	)
	if err := pool.QueryRow(ctx, `
		SELECT realm, actor_kind, role, status, created_via, display_name,
		       must_change_password, initial_password_expires_at
		FROM accounts WHERE id = $1::uuid`, first.AccountID).
		Scan(&kind, &actorKind, &role, &status, &createdVia, &displayName, &mustChange, &initialExpires); err != nil {
		t.Fatalf("load account: %v", err)
	}
	if kind != "internal" || actorKind != "human" || role != "admin" || status != "active" || createdVia != "internal" {
		t.Errorf("account flags = realm=%s role=%s status=%s created_via=%s", kind, role, status, createdVia)
	}
	if mustChange {
		t.Error("must_change_password = true, want false")
	}
	if initialExpires != nil {
		t.Errorf("initial_password_expires_at = %v, want NULL", initialExpires)
	}
	if displayName != "Bootstrap Tester" {
		t.Errorf("display_name = %q", displayName)
	}

	// Password is an argon2id PHC hash and verifies.
	var storedHash string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		first.AccountID).Scan(&storedHash); err != nil {
		t.Fatalf("load credential: %v", err)
	}
	if !strings.HasPrefix(storedHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("password_hash = %q, want OWASP argon2id PHC", storedHash)
	}
	ok, err := auth.VerifyPassword(storedHash, password)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = auth.VerifyPassword(storedHash, wrongPassword)
	if err != nil || ok {
		t.Fatalf("VerifyPassword(wrong) = (%v, %v), want (false, nil)", ok, err)
	}

	// The audit fact is written in the same transaction and carries no secret.
	var meta string
	if err := pool.QueryRow(ctx,
		`SELECT meta::text FROM audit_events WHERE account_id = $1::uuid AND event_type = 'account.bootstrap_admin'`,
		first.AccountID).Scan(&meta); err != nil {
		t.Fatalf("load audit event: %v", err)
	}
	if strings.Contains(meta, password) {
		t.Error("audit meta contains the plaintext password")
	}

	// --- rerun is a no-op and does not rotate the password ---
	second, err := bootstrap.EnsureAdmin(ctx, pool, bootstrap.AdminInput{
		Username: username,
		Password: "rerun-password-1234",
	})
	if err != nil {
		t.Fatalf("EnsureAdmin(rerun) error = %v", err)
	}
	if second.Created || second.Promoted {
		t.Errorf("second result = %+v, want no-op", second)
	}
	if second.AccountID != first.AccountID {
		t.Errorf("second account id = %s, want %s", second.AccountID, first.AccountID)
	}
	var hashAfterRerun string
	if err := pool.QueryRow(ctx,
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		first.AccountID).Scan(&hashAfterRerun); err != nil {
		t.Fatalf("reload credential: %v", err)
	}
	if hashAfterRerun != storedHash {
		t.Error("rerun rotated the stored password hash")
	}
	ok, err = auth.VerifyPassword(hashAfterRerun, password)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(original) after rerun = (%v, %v), want (true, nil)", ok, err)
	}

	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE username = $1`, username).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("account count for %q = %d, want 1", username, count)
	}

	// --- existing non-admin account is promoted, not duplicated ---
	promoteUsername := "promo" + randomHex(t, 8)
	var promoteID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'open')
		RETURNING id::text`, promoteUsername).Scan(&promoteID); err != nil {
		t.Fatalf("insert pre-existing account: %v", err)
	}
	accountIDs = append(accountIDs, promoteID)

	promoted, err := bootstrap.EnsureAdmin(ctx, pool, bootstrap.AdminInput{
		Username: promoteUsername,
		Password: password,
	})
	if err != nil {
		t.Fatalf("EnsureAdmin(promote) error = %v", err)
	}
	if promoted.Created || !promoted.Promoted {
		t.Errorf("promote result = %+v, want Created=false Promoted=true", promoted)
	}
	if promoted.AccountID != promoteID {
		t.Errorf("promoted account id = %s, want %s", promoted.AccountID, promoteID)
	}
	var promoteRole string
	if err := pool.QueryRow(ctx, `SELECT role FROM accounts WHERE id = $1::uuid`, promoteID).Scan(&promoteRole); err != nil {
		t.Fatal(err)
	}
	if promoteRole != "admin" {
		t.Errorf("promoted role = %q, want admin", promoteRole)
	}
	var promoteAudit int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'account.bootstrap_promote'`,
		promoteID).Scan(&promoteAudit); err != nil {
		t.Fatal(err)
	}
	if promoteAudit != 1 {
		t.Errorf("promote audit events = %d, want 1", promoteAudit)
	}
}

func TestEnsureAdminValidation(t *testing.T) {
	// Validation happens before the pool is touched, so nil is safe here.
	tests := []struct {
		name  string
		input bootstrap.AdminInput
		want  string
	}{
		{
			name:  "invalid username",
			input: bootstrap.AdminInput{Username: "no", Password: "valid-password-1234"},
			want:  "username",
		},
		{
			name:  "reserved username",
			input: bootstrap.AdminInput{Username: "admin", Password: "valid-password-1234"},
			want:  "reserved",
		},
		{
			name:  "short password",
			input: bootstrap.AdminInput{Username: "validuser", Password: "short"},
			want:  "password",
		},
		{
			name:  "control chars in display name",
			input: bootstrap.AdminInput{Username: "validuser", Password: "valid-password-1234", DisplayName: "bad\u0000name"},
			want:  "display name",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bootstrap.EnsureAdmin(context.Background(), nil, tt.input)
			if err == nil {
				t.Fatal("EnsureAdmin() error = nil, want validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	const hexDigits = "0123456789abcdef"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("read randomness: %v", err)
	}
	for i := range b {
		b[i] = hexDigits[int(b[i])%len(hexDigits)]
	}
	return string(b)
}
