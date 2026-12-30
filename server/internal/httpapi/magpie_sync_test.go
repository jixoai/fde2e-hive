package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// syncTestServer builds a Server (not started) sharing the same pool/config as
// the admin env, so the test can call the exported SyncMagpieUsage directly.
func syncTestServer(t *testing.T, pool *pgxpool.Pool, cfg httpapi.Config) *httpapi.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return httpapi.New(cfg, pool, logger)
}

// seedSyncBinding inserts one binding row for accountID on serviceID.
func seedSyncBinding(t *testing.T, pool *pgxpool.Pool, accountID, serviceID, keyID string, used int, remaining *int) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents, used_cents, remaining_cents)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-magpie-key-…' || right($3, 4), '\x01', 'normal', 500, $4, $5)`,
		accountID, serviceID, keyID, used, remaining); err != nil {
		t.Fatalf("seed sync binding %s: %v", keyID, err)
	}
}

func readSyncCache(t *testing.T, pool *pgxpool.Pool, accountID string) (used int, remaining *int, quotas bool, syncedAt *time.Time) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `
SELECT used_cents, remaining_cents, quotas_enabled, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`,
		accountID).Scan(&used, &remaining, &quotas, &syncedAt); err != nil {
		t.Fatalf("read sync cache %s: %v", accountID, err)
	}
	return used, remaining, quotas, syncedAt
}

// TestSyncMagpieUsage refreshes cached usage from Magpie, heals quotas=false
// keys via quotas-key, skips missing remote keys without clobbering, and keeps
// going when one service is unreachable.
func TestSyncMagpieUsage(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	// Broken service first (alphabetically/default first) so sync must not stop
	// at the unreachable one.
	brokenBase := "http://127.0.0.1:1"
	brokenServiceID := magpieSeedService(t, adminEnv, adminEnv, "aa-broken", "不可达实例", brokenBase, "broken-web-key")
	fake := newFakeMagpieAdmin(t)
	okBase := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	okServiceID := magpieSeedService(t, adminEnv, adminEnv, "b-ok", "可用实例", okBase, fake.webKey)

	fake.mu.Lock()
	fake.keys = append(fake.keys,
		fakeMagpieKey{
			ID: "mk-sync-used", Name: "mk-sync-used", Masked: "sk-magpie-key-…used", Quotas: false,
			Used: &fakeMagpieUsed{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77},
		},
		fakeMagpieKey{
			ID: "mk-sync-spend", Name: "mk-sync-spend", Masked: "sk-magpie-key-…spnd", Quotas: false,
			Spend: &fakeMagpieSpend{Total: fakeMagpieSpendWindow{Calls: 2, Tokens: 100, Cost: 0.5}},
		},
	)
	fake.mu.Unlock()

	userUsed := seedAccount(t, pool, accountSeed{Username: "syncused" + suffix, Password: "sync user password 123"})
	userSpend := seedAccount(t, pool, accountSeed{Username: "syncspnd" + suffix, Password: "sync user password 123"})
	userMissing := seedAccount(t, pool, accountSeed{Username: "syncmiss" + suffix, Password: "sync user password 123"})
	userBroken := seedAccount(t, pool, accountSeed{Username: "syncbrok" + suffix, Password: "sync user password 123"})

	rem888, rem111 := 888, 111
	seedSyncBinding(t, pool, userUsed, okServiceID, "mk-sync-used", 0, nil)
	seedSyncBinding(t, pool, userSpend, okServiceID, "mk-sync-spend", 0, nil)
	seedSyncBinding(t, pool, userMissing, okServiceID, "mk-sync-missing", 999, &rem888)
	seedSyncBinding(t, pool, userBroken, brokenServiceID, "mk-sync-broken", 777, &rem111)

	srv := syncTestServer(t, pool, httpapi.Config{AuthSecret: testAuthSecret})
	synced, healed := srv.SyncMagpieUsage(context.Background())
	if synced != 2 {
		t.Errorf("synced = %d, want 2 (used + spend keys)", synced)
	}
	if healed != 2 {
		t.Errorf("healed = %d, want 2 (both quotas=false keys)", healed)
	}

	// used.cost/costLeft path.
	used, remaining, quotas, syncedAt := readSyncCache(t, pool, userUsed)
	if used != 123 || remaining == nil || *remaining != 377 || !quotas || syncedAt == nil {
		t.Errorf("used cache = used:%d remaining:%v quotas:%v synced:%v, want 123/377/true/non-null", used, remaining, quotas, syncedAt)
	}
	// spend fallback path.
	used, remaining, quotas, syncedAt = readSyncCache(t, pool, userSpend)
	if used != 50 || remaining != nil || !quotas || syncedAt == nil {
		t.Errorf("spend cache = used:%d remaining:%v quotas:%v synced:%v, want 50/nil/true/non-null", used, remaining, quotas, syncedAt)
	}
	// Missing remote key: cached values untouched.
	used, remaining, quotas, syncedAt = readSyncCache(t, pool, userMissing)
	if used != 999 || remaining == nil || *remaining != 888 || quotas || syncedAt != nil {
		t.Errorf("missing key cache = used:%d remaining:%v quotas:%v synced:%v, want 999/888/false/nil", used, remaining, quotas, syncedAt)
	}
	// Unreachable service: cached values untouched.
	used, remaining, quotas, syncedAt = readSyncCache(t, pool, userBroken)
	if used != 777 || remaining == nil || *remaining != 111 || quotas || syncedAt != nil {
		t.Errorf("broken service cache = used:%d remaining:%v quotas:%v synced:%v, want 777/111/false/nil", used, remaining, quotas, syncedAt)
	}

	// Fake Magpie recorded quotas-key=true for both healed keys and their
	// remote records now carry quotas=true.
	fake.mu.Lock()
	quotaCallsAt := map[string]bool{}
	for k, v := range fake.quotasCallsAt {
		quotaCallsAt[k] = v
	}
	keys := append([]fakeMagpieKey(nil), fake.keys...)
	fake.mu.Unlock()
	for _, keyID := range []string{"mk-sync-used", "mk-sync-spend"} {
		enabled, called := quotaCallsAt[keyID]
		if !called || !enabled {
			t.Errorf("quotas-key call for %s = called:%v enabled:%v, want true/true", keyID, called, enabled)
		}
	}
	for _, key := range keys {
		if key.ID == "mk-sync-used" && !key.Quotas {
			t.Errorf("remote key %s quotas=false after heal", key.ID)
		}
	}
}
