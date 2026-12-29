package webrtc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func requireTurnDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = defaultTestDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-turn-auth-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("turn auth DB integration tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func randomHexString(t *testing.T, bytesLen int) string {
	t.Helper()
	raw := make([]byte, bytesLen)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("random: %v", err)
	}
	return hex.EncodeToString(raw)
}

type turnCredentialFixture struct {
	AccountID string
	Username  string
	Label     string
}

func seedTurnCredential(t *testing.T, pool *pgxpool.Pool) turnCredentialFixture {
	t.Helper()
	suffix := randomHexString(t, 5)
	fixture := turnCredentialFixture{
		Username: "4102444800:00000000-0000-4000-8000-000000000000:" + suffix,
		Label:    "ta-" + suffix,
	}
	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via, bandwidth_kbps, turn_bandwidth_kbps)
		 VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal', 20000, 2000)
		 RETURNING id::text`,
		"ta"+suffix,
	).Scan(&fixture.AccountID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	fixture.Username = LongUsernameForTest(fixture.AccountID, suffix)
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = pool.Exec(cleanup, `DELETE FROM accounts WHERE id = $1::uuid`, fixture.AccountID)
	})
	if _, err := pool.Exec(ctx,
		`INSERT INTO turn_credentials (account_id, username, password_hash, expires_at)
		 VALUES ($1::uuid, $2, $3, $4)`,
		fixture.AccountID, fixture.Username, strings.Repeat("a", 64), time.Unix(LongCredentialExpiryUnix, 0),
	); err != nil {
		t.Fatalf("seed turn credential: %v", err)
	}
	return fixture
}

// LongUsernameForTest builds the documented long-lived username shape.
func LongUsernameForTest(accountID, nonce string) string {
	return "4102444800:" + accountID + ":" + nonce
}

func TestPgTurnAuthStoreResolveTurnAuth(t *testing.T) {
	pool := requireTurnDatabase(t)
	fixture := seedTurnCredential(t, pool)
	store := NewPgTurnAuthStore(pool)

	decision, err := store.ResolveTurnAuth(context.Background(), fixture.Username)
	if err != nil {
		t.Fatalf("ResolveTurnAuth: %v", err)
	}
	if !decision.Allowed || decision.AccountID != fixture.AccountID || decision.BandwidthKbps != 2000 {
		t.Fatalf("decision = %+v", decision)
	}

	// Revoked credential.
	if _, err := pool.Exec(context.Background(),
		`UPDATE turn_credentials SET revoked_at = now() WHERE username = $1`, fixture.Username); err != nil {
		t.Fatalf("revoke credential: %v", err)
	}
	decision, err = store.ResolveTurnAuth(context.Background(), fixture.Username)
	if err != nil || decision.Allowed || decision.Reason != DenyRevoked {
		t.Fatalf("revoked decision = %+v, err = %v", decision, err)
	}

	// Wrong credential row entirely.
	if decision, err = store.ResolveTurnAuth(context.Background(), "4102444800:"+fixture.AccountID+":missing"); err != nil ||
		decision.Allowed || decision.Reason != DenyMissingCredential {
		t.Fatalf("missing decision = %+v, err = %v", decision, err)
	}

	// Banned account.
	if _, err := pool.Exec(context.Background(),
		`UPDATE turn_credentials SET revoked_at = NULL WHERE username = $1`, fixture.Username); err != nil {
		t.Fatalf("unrevoke credential: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, fixture.AccountID); err != nil {
		t.Fatalf("ban account: %v", err)
	}
	decision, err = store.ResolveTurnAuth(context.Background(), fixture.Username)
	if err != nil || decision.Allowed || decision.Reason != DenyAccountBanned {
		t.Fatalf("banned decision = %+v, err = %v", decision, err)
	}

	// Zero TURN reservation.
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET status = 'active', turn_bandwidth_kbps = 0 WHERE id = $1::uuid`, fixture.AccountID); err != nil {
		t.Fatalf("zero turn bandwidth: %v", err)
	}
	decision, err = store.ResolveTurnAuth(context.Background(), fixture.Username)
	if err != nil || decision.Allowed || decision.Reason != DenyBandwidthZero {
		t.Fatalf("zero bandwidth decision = %+v, err = %v", decision, err)
	}

	// Bandwidth over-allocation: 19000 endpoint + 2000 TURN > 20000.
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET turn_bandwidth_kbps = 2000 WHERE id = $1::uuid`, fixture.AccountID); err != nil {
		t.Fatalf("restore turn bandwidth: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_url, upstream_path_mode, bandwidth_kbps, status)
		 VALUES ($1::uuid, $2, $2 || '.site.fde2e.com', 'proxy', 'http', 'https://example.com', 'prefix', 19000, 'active')`,
		fixture.AccountID, fixture.Label); err != nil {
		t.Fatalf("seed endpoint: %v", err)
	}
	decision, err = store.ResolveTurnAuth(context.Background(), fixture.Username)
	if err != nil || decision.Allowed || decision.Reason != DenyBandwidthExceeded {
		t.Fatalf("over-allocation decision = %+v, err = %v", decision, err)
	}
}

func TestPgTurnAuthStoreResolveAccountStates(t *testing.T) {
	pool := requireTurnDatabase(t)
	fixture := seedTurnCredential(t, pool)
	store := NewPgTurnAuthStore(pool)

	states, err := store.ResolveTurnAccountStates(context.Background(), []string{fixture.Username, "missing-user"})
	if err != nil {
		t.Fatalf("ResolveTurnAccountStates: %v", err)
	}
	state, ok := states[fixture.Username]
	if !ok || !state.Found || state.Revoked || state.Expired ||
		state.AccountID != fixture.AccountID || state.AccountStatus != "active" || state.BandwidthKbps != 2000 {
		t.Fatalf("state = %+v", state)
	}
	if _, ok := states["missing-user"]; ok {
		t.Fatal("missing username resolved to a state")
	}

	if _, err := pool.Exec(context.Background(),
		`UPDATE turn_credentials SET revoked_at = now() WHERE username = $1`, fixture.Username); err != nil {
		t.Fatalf("revoke credential: %v", err)
	}
	states, err = store.ResolveTurnAccountStates(context.Background(), []string{fixture.Username})
	if err != nil {
		t.Fatalf("ResolveTurnAccountStates after revoke: %v", err)
	}
	if !states[fixture.Username].Revoked {
		t.Fatalf("revoked state = %+v", states[fixture.Username])
	}
}
