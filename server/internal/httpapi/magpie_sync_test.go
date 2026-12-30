package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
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

// TestSyncMagpieUsageSingleKeyHealFailureIsolated proves a per-key quotas-key
// failure only warns for that key: its quotas_enabled stays false while its
// usage cache still refreshes, and other keys are healed and synced in the
// same round without aborting the loop.
func TestSyncMagpieUsageSingleKeyHealFailureIsolated(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "heal", "自愈实例", baseURL, fake.webKey)

	userFail := seedAccount(t, pool, accountSeed{Username: "healfail" + suffix, Password: "sync user password 123"})
	userOK := seedAccount(t, pool, accountSeed{Username: "healok" + suffix, Password: "sync user password 123"})
	seedSyncBinding(t, pool, userFail, serviceID, "mk-heal-fail", 0, nil)
	seedSyncBinding(t, pool, userOK, serviceID, "mk-heal-ok", 0, nil)

	fake.mu.Lock()
	fake.keys = append(fake.keys,
		fakeMagpieKey{ID: "mk-heal-fail", Name: "mk-heal-fail", Masked: "sk-…fail", Quotas: false,
			Limit: &fakeLimit{Period: "total", Cost: 5}, Used: &fakeMagpieUsed{Period: "total", Cost: 0.2, CostLimit: 5, CostLeft: 4.8}},
		fakeMagpieKey{ID: "mk-heal-ok", Name: "mk-heal-ok", Masked: "sk-…ok", Quotas: false,
			Limit: &fakeLimit{Period: "total", Cost: 5}, Used: &fakeMagpieUsed{Period: "total", Cost: 0.3, CostLimit: 5, CostLeft: 4.7}},
	)
	fake.failPost = "quotas-key"
	fake.failPostKey = "mk-heal-fail"
	fake.mu.Unlock()

	srv := syncTestServer(t, pool, httpapi.Config{AuthSecret: testAuthSecret})
	synced, healed := srv.SyncMagpieUsage(context.Background())
	if synced != 2 {
		t.Errorf("synced = %d, want 2 (both keys still refresh usage)", synced)
	}
	if healed != 1 {
		t.Errorf("healed = %d, want 1 (only mk-heal-ok)", healed)
	}

	// Failed heal: quotas stays false, usage still refreshed.
	used, remaining, quotas, syncedAt := readSyncCache(t, pool, userFail)
	if used != 20 || remaining == nil || *remaining != 480 || quotas || syncedAt == nil {
		t.Errorf("failed-heal cache = used:%d remaining:%v quotas:%v synced:%v, want 20/480/false/non-null", used, remaining, quotas, syncedAt)
	}
	// Healed key: quotas persisted true and usage refreshed.
	used, remaining, quotas, syncedAt = readSyncCache(t, pool, userOK)
	if used != 30 || remaining == nil || *remaining != 470 || !quotas || syncedAt == nil {
		t.Errorf("healed cache = used:%d remaining:%v quotas:%v synced:%v, want 30/470/true/non-null", used, remaining, quotas, syncedAt)
	}

	fake.mu.Lock()
	keys := append([]fakeMagpieKey(nil), fake.keys...)
	fake.mu.Unlock()
	for _, key := range keys {
		switch key.ID {
		case "mk-heal-fail":
			if key.Quotas {
				t.Error("mk-heal-fail quotas=true despite failing quotas-key")
			}
		case "mk-heal-ok":
			if !key.Quotas {
				t.Error("mk-heal-ok quotas=false after heal")
			}
		}
	}
}

// TestSyncMagpieUsageSkipsStaleSnapshotAtDBLevel proves the SQL time guard:
// a binding whose updated_at was bumped after the sync's snapshot (simulated
// by backdating the sync's effective snapshot through a future updated_at)
// is not overwritten and is not counted as synced.
func TestSyncMagpieUsageSkipsStaleSnapshotAtDBLevel(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "guard", "时间守卫实例", baseURL, fake.webKey)
	userID := seedAccount(t, pool, accountSeed{Username: "guarduser" + suffix, Password: "sync user password 123"})
	seedSyncBinding(t, pool, userID, serviceID, "mk-guard", 0, nil)

	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: "mk-guard", Name: "mk-guard", Masked: "sk-…guard", Quotas: true,
		Limit: &fakeLimit{Period: "total", Cost: 5},
		Used:  &fakeMagpieUsed{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77},
	})
	fake.mu.Unlock()

	// A write path stamped updated_at AFTER the sync snapshot: the cached
	// columns must stay untouched and the row must not count as synced.
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys SET updated_at = now() + interval '1 minute' WHERE account_id = $1::uuid`, userID); err != nil {
		t.Fatalf("bump updated_at: %v", err)
	}

	srv := syncTestServer(t, pool, httpapi.Config{AuthSecret: testAuthSecret})
	synced, healed := srv.SyncMagpieUsage(context.Background())
	if synced != 0 {
		t.Errorf("synced = %d, want 0 (guard skipped stale row)", synced)
	}
	if healed != 0 {
		t.Errorf("healed = %d, want 0", healed)
	}
	used, remaining, _, syncedAt := readSyncCache(t, pool, userID)
	if used != 0 || remaining != nil || syncedAt != nil {
		t.Errorf("guarded cache = used:%d remaining:%v synced:%v, want 0/nil/nil (untouched)", used, remaining, syncedAt)
	}
}

// TestSyncMagpieUsageDoesNotClobberConcurrentWriteRefresh is the P1-1
// integration regression: the background sync reads /api/caller-keys while a
// write path (admin grant) updates the binding and refreshes the cache after
// the snapshot. When the delayed list response arrives, the sync must not
// overwrite the fresher write-path cache with pre-write values nor fake a new
// usage_synced_at, and the stale row must not be counted as synced.
func TestSyncMagpieUsageDoesNotClobberConcurrentWriteRefresh(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "race", "并发实例", baseURL, fake.webKey)
	userID := seedAccount(t, pool, accountSeed{Username: "raceuser" + suffix, Password: "sync user password 123"})
	seedSyncBinding(t, pool, userID, serviceID, "mk-race", 0, nil)

	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: "mk-race", Name: "mk-race", Masked: "sk-…race", Quotas: true,
		Limit: &fakeLimit{Period: "total", Cost: 5},
		Used:  &fakeMagpieUsed{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77},
	})
	gate := make(chan struct{})
	opened := make(chan struct{})
	fake.callerKeysGate = gate
	fake.callerKeysOpen = opened
	fake.mu.Unlock()

	srv := syncTestServer(t, pool, httpapi.Config{AuthSecret: testAuthSecret})
	syncedCh := make(chan int, 1)
	go func() {
		synced, _ := srv.SyncMagpieUsage(context.Background())
		syncedCh <- synced
	}()

	// Wait until the sync's GET /api/caller-keys has copied the pre-write
	// snapshot (used 1.23, cap 5) and is blocked holding that stale response.
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("sync never issued CallerKeys")
	}

	// Concurrent write path: grant +$1 (cap 5.00 -> 6.00); the grant response
	// refreshes the cache (used 123, remaining 6.00-1.23=477) and stamps
	// updated_at with clock_timestamp after the sync's snapshot.
	grant := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 100, "mode": "add",
	}), nil)
	if grant.status != http.StatusOK {
		t.Fatalf("grant status = %d (body %s)", grant.status, grant.body)
	}
	var beforeUsed, beforeRemaining int
	var beforeSynced time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT used_cents, remaining_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&beforeUsed, &beforeRemaining, &beforeSynced); err != nil {
		t.Fatalf("read cache after grant: %v", err)
	}
	if beforeUsed != 123 || beforeRemaining != 477 {
		t.Fatalf("cache after grant = used:%d remaining:%d, want 123/477", beforeUsed, beforeRemaining)
	}

	// Release the stale response; the sync must skip the row (guard) and not
	// count it as synced.
	close(gate)
	select {
	case synced := <-syncedCh:
		if synced != 0 {
			t.Errorf("synced = %d, want 0 (stale sync must skip write-refreshed row)", synced)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("SyncMagpieUsage did not finish after gate release")
	}

	var afterUsed, afterRemaining int
	var afterSynced time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT used_cents, remaining_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&afterUsed, &afterRemaining, &afterSynced); err != nil {
		t.Fatalf("read cache after stale sync: %v", err)
	}
	if afterUsed != 123 || afterRemaining != 477 {
		t.Errorf("stale sync clobbered cache = used:%d remaining:%d, want 123/477", afterUsed, afterRemaining)
	}
	if !afterSynced.Equal(beforeSynced) {
		t.Errorf("stale sync changed usage_synced_at %v -> %v (must keep write-path timestamp)", beforeSynced, afterSynced)
	}
	_ = env
}
