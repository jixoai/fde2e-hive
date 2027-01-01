package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// seedChatUsageBinding creates a chat-authorized account bound to the
// fixture's Magpie service with a properly sealed per-user gateway key and
// the given cached usage columns. It also registers the plaintext key with
// the fake Magpie gateway /v1/magpie/me handler.
func seedChatUsageBinding(t *testing.T, f *commFixture, username string, cap, used int, remaining *int, syncedAt *time.Time) (commUser, string) {
	t.Helper()
	id := seedExternalChatAccount(t, f.pool, accountSeed{Username: username, Password: "comm user password 123"})
	sealKey, err := endpointcrypto.DeriveKey(testAuthSecret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	secret := "sk-magpie-usage-" + username
	var serviceID string
	if err := f.pool.QueryRow(context.Background(), `SELECT id::text FROM magpie_services LIMIT 1`).Scan(&serviceID); err != nil {
		t.Fatalf("load service id: %v", err)
	}
	sealed, err := endpointcrypto.Encrypt(sealKey, []byte(secret), magpieUserKeyAADForTest(id, serviceID))
	if err != nil {
		t.Fatalf("seal user key: %v", err)
	}
	keyID := "mk-" + username
	var remainingArg any
	if remaining != nil {
		remainingArg = *remaining
	}
	var syncedArg any
	if syncedAt != nil {
		syncedArg = *syncedAt
	}
	if _, err := f.pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked,
  magpie_key_secret_sealed, group_key, balance_cents, quotas_enabled, used_cents, remaining_cents, usage_synced_at)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-magpie-key-…usage', $4, 'normal', $5, true, $6, $7, $8)`,
		id, serviceID, keyID, sealed, cap, used, remainingArg, syncedArg); err != nil {
		t.Fatalf("seed usage binding %s: %v", username, err)
	}
	f.fake.mu.Lock()
	f.fake.meSecrets[secret] = keyID
	f.fake.keys = append(f.fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…usage", Off: cap <= 0, Quotas: true,
		Limit: &fakeLimit{Period: "total", Cost: float64(cap) / 100},
	})
	f.fake.mu.Unlock()
	token := chatLoginForAccount(t, f.env, id)
	return commUser{id: id, token: token, username: username, fakeKeyID: keyID}, secret
}

// magpieUserKeyAADForTest mirrors httpapi.magpieUserKeyAAD (unexported).
func magpieUserKeyAADForTest(accountID, serviceID string) []byte {
	return []byte("magpie-user-key/" + accountID + "/" + serviceID)
}

func TestChatPointsMeAndConfigExposeUsage(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	rem := 967
	alice, _ := seedChatUsageBinding(t, f, "usagea"+suffix, 1000, 33, &rem, &syncedAt)

	// points/me exposes cap + used + remaining + syncedAt.
	res := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(alice.token))
	if res.status != http.StatusOK {
		t.Fatalf("points/me status = %d (body %s)", res.status, res.body)
	}
	points, _ := decode(t, res.body)["points"].(map[string]any)
	if points["balanceCents"] != float64(1000) || points["usedCents"] != float64(33) ||
		points["remainingCents"] != float64(967) || points["usageSyncedAt"] == nil {
		t.Errorf("points/me = %v, want balance 1000 used 33 remaining 967 syncedAt non-null", points)
	}

	// chat/config key exposes the same usage fields (without key plaintext).
	cfg := f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(alice.token))
	if cfg.status != http.StatusOK {
		t.Fatalf("chat/config status = %d (body %s)", cfg.status, cfg.body)
	}
	keyObj, _ := decode(t, cfg.body)["key"].(map[string]any)
	if keyObj["balanceCents"] != float64(1000) || keyObj["usedCents"] != float64(33) ||
		keyObj["remainingCents"] != float64(967) || keyObj["usageSyncedAt"] == nil {
		t.Errorf("chat/config key = %v, want usage fields", keyObj)
	}
	if _, has := keyObj["apiKey"]; has {
		t.Error("chat/config must not expose apiKey")
	}

	// key/ensure returns the same usage fields alongside the plaintext key.
	ensure := f.env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, tradeAuthHeaders(alice.token))
	if ensure.status != http.StatusOK {
		t.Fatalf("key/ensure status = %d (body %s)", ensure.status, ensure.body)
	}
	ensureBody := decode(t, ensure.body)
	if ensureBody["balanceCents"] != float64(1000) || ensureBody["usedCents"] != float64(33) ||
		ensureBody["remainingCents"] != float64(967) || ensureBody["usageSyncedAt"] == nil {
		t.Errorf("key/ensure = %v, want usage fields", ensureBody)
	}

	// Unbound user: balance 0, used 0, remaining 0 (not null) and null syncedAt.
	unboundID := seedExternalChatAccount(t, f.pool, accountSeed{Username: "usageub" + suffix, Password: "comm user password 123"})
	unboundToken := chatLoginForAccount(t, f.env, unboundID)
	meUnbound := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(unboundToken))
	if meUnbound.status != http.StatusOK {
		t.Fatalf("unbound points/me status = %d (body %s)", meUnbound.status, meUnbound.body)
	}
	ub, _ := decode(t, meUnbound.body)["points"].(map[string]any)
	if ub["balanceCents"] != float64(0) || ub["usedCents"] != float64(0) || ub["remainingCents"] != float64(0) {
		t.Errorf("unbound points/me = %v, want 0/0/0", ub)
	}
	if synced, has := ub["usageSyncedAt"]; !has || synced != nil {
		t.Errorf("unbound points/me usageSyncedAt = %v (present %v), want null", synced, has)
	}
	cfgUnbound := decode(t, f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(unboundToken)).body)
	unboundKey, _ := cfgUnbound["key"].(map[string]any)
	if unboundKey["balanceCents"] != float64(0) || unboundKey["usedCents"] != float64(0) || unboundKey["remainingCents"] != float64(0) {
		t.Errorf("unbound chat/config key = %v, want 0/0/0", unboundKey)
	}
}

func TestChatPointsRefresh(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	rem := 967
	alice, _ := seedChatUsageBinding(t, f, "refr"+suffix, 1000, 33, &rem, &syncedAt)

	// Anonymous refresh is rejected.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous refresh status = %d, want 401", res.status)
	}

	// Upstream failure first: 502 and cache untouched, no throttle consumed.
	f.fake.mu.Lock()
	f.fake.meStatus = http.StatusInternalServerError
	f.fake.mu.Unlock()
	failRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if failRes.status != http.StatusBadGateway {
		t.Fatalf("failed refresh status = %d, want 502 (body %s)", failRes.status, failRes.body)
	}
	readCache := func() (used int, remaining *int, synced *time.Time) {
		t.Helper()
		if err := f.pool.QueryRow(context.Background(),
			`SELECT used_cents, remaining_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`,
			alice.id).Scan(&used, &remaining, &synced); err != nil {
			t.Fatalf("read cache: %v", err)
		}
		return used, remaining, synced
	}
	used, gotRem, gotSynced := readCache()
	if used != 33 || gotRem == nil || *gotRem != 967 {
		t.Errorf("cache after failed refresh = used %d remaining %v, want 33/967", used, gotRem)
	}
	if gotSynced == nil || !gotSynced.Equal(syncedAt) {
		t.Errorf("usage_synced_at after failed refresh = %v, want unchanged %v", gotSynced, syncedAt)
	}

	// Successful refresh: Magpie reports cost 0.40 / costLeft 9.60 / costLimit 10.
	f.fake.mu.Lock()
	f.fake.meStatus = 0
	f.fake.meLimits = []map[string]any{
		{"period": "total", "cost": 0.40, "costLimit": 10.0, "costLeft": 9.60},
	}
	f.fake.meCalls = 0
	f.fake.mu.Unlock()
	okRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if okRes.status != http.StatusOK {
		t.Fatalf("refresh status = %d (body %s)", okRes.status, okRes.body)
	}
	body := decode(t, okRes.body)
	if _, has := body["account"]; !has {
		t.Errorf("refresh response missing account: %v", body)
	}
	points, _ := body["points"].(map[string]any)
	if points["balanceCents"] != float64(1000) || points["usedCents"] != float64(40) ||
		points["remainingCents"] != float64(960) || points["usageSyncedAt"] == nil {
		t.Errorf("refresh points = %v, want balance 1000 used 40 remaining 960 synced", points)
	}
	used, gotRem, gotSynced = readCache()
	if used != 40 || gotRem == nil || *gotRem != 960 || gotSynced == nil {
		t.Errorf("cache after refresh = used %d remaining %v synced %v, want 40/960/non-null", used, gotRem, gotSynced)
	}
	f.fake.mu.Lock()
	calls := f.fake.meCalls
	f.fake.mu.Unlock()
	if calls != 1 {
		t.Errorf("magpie /me calls after refresh = %d, want 1", calls)
	}

	// Throttle: a second call inside 2s returns the cache without calling
	// Magpie, even if the upstream payload would report different numbers.
	f.fake.mu.Lock()
	f.fake.meLimits = []map[string]any{
		{"period": "total", "cost": 0.90, "costLimit": 10.0, "costLeft": 9.10},
	}
	f.fake.mu.Unlock()
	againRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if againRes.status != http.StatusOK {
		t.Fatalf("throttled refresh status = %d (body %s)", againRes.status, againRes.body)
	}
	againPoints, _ := decode(t, againRes.body)["points"].(map[string]any)
	if againPoints["usedCents"] != float64(40) || againPoints["remainingCents"] != float64(960) {
		t.Errorf("throttled refresh points = %v, want cached 40/960", againPoints)
	}
	f.fake.mu.Lock()
	callsAfterThrottle := f.fake.meCalls
	f.fake.mu.Unlock()
	if callsAfterThrottle != 1 {
		t.Errorf("magpie /me calls after throttled refresh = %d, want 1", callsAfterThrottle)
	}

	// After the 2s window a new call hits Magpie again.
	time.Sleep(2100 * time.Millisecond)
	nextRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if nextRes.status != http.StatusOK {
		t.Fatalf("post-window refresh status = %d (body %s)", nextRes.status, nextRes.body)
	}
	nextPoints, _ := decode(t, nextRes.body)["points"].(map[string]any)
	if nextPoints["usedCents"] != float64(90) || nextPoints["remainingCents"] != float64(910) {
		t.Errorf("post-window refresh points = %v, want 90/910", nextPoints)
	}
	f.fake.mu.Lock()
	callsAfterWindow := f.fake.meCalls
	f.fake.mu.Unlock()
	if callsAfterWindow != 2 {
		t.Errorf("magpie /me calls after window = %d, want 2", callsAfterWindow)
	}

	// A limit without a cost cap (no total limit): cache is preserved
	// untouched (still 90/910 from the previous refresh).
	f.fake.mu.Lock()
	f.fake.meLimits = []map[string]any{{"period": "day", "cost": 0.25}}
	f.fake.mu.Unlock()
	time.Sleep(2100 * time.Millisecond)
	dayRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if dayRes.status != http.StatusOK {
		t.Fatalf("day-limit refresh status = %d (body %s)", dayRes.status, dayRes.body)
	}
	dayPoints, _ := decode(t, dayRes.body)["points"].(map[string]any)
	if dayPoints["usedCents"] != float64(90) || dayPoints["remainingCents"] != float64(910) {
		t.Errorf("day-limit refresh points = %v, want cache preserved 90/910", dayPoints)
	}
	used, gotRem, _ = readCache()
	if used != 90 || gotRem == nil || *gotRem != 910 {
		t.Errorf("cache after day-limit refresh = used %d remaining %v, want 90/910", used, gotRem)
	}

	// Unbound user: 503 (no binding to refresh).
	unboundID := seedExternalChatAccount(t, f.pool, accountSeed{Username: "refrub" + suffix, Password: "comm user password 123"})
	unboundToken := chatLoginForAccount(t, f.env, unboundID)
	unboundRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(unboundToken))
	if unboundRes.status != http.StatusServiceUnavailable {
		t.Errorf("unbound refresh status = %d, want 503 (body %s)", unboundRes.status, unboundRes.body)
	}
}

// TestPointsConfirmSettlesByRemaining proves settlement validates against the
// sender's remaining budget (cap − used), rejects transfers that would push
// the cap below used, and records the remaining amount in points_ledger for
// both sides.
func TestPointsConfirmSettlesByRemaining(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Truncate(time.Microsecond)
	aliceRem, bobRem := 967, 0
	alice, _ := seedChatUsageBinding(t, f, "sra"+suffix, 1000, 33, &aliceRem, &syncedAt)
	bob, _ := seedChatUsageBinding(t, f, "srb"+suffix, 0, 0, &bobRem, &syncedAt)
	// Give bob some usage too so the recipient's ledger remainder is distinct
	// from the new cap: cap 0 -> after +100 cap 100, used 10 -> ledger 90.
	if _, err := f.pool.Exec(context.Background(),
		`UPDATE magpie_user_keys SET used_cents = 10 WHERE account_id = $1::uuid`, bob.id); err != nil {
		t.Fatalf("set bob used: %v", err)
	}
	f.fake.mu.Lock()
	for i := range f.fake.keys {
		if f.fake.keys[i].ID == alice.fakeKeyID {
			f.fake.keys[i].Limit = &fakeLimit{Period: "total", Cost: 10}
			f.fake.keys[i].Used = &fakeMagpieUsed{Period: "total", Cost: 0.33, CostLimit: 10, CostLeft: 9.67}
		}
		if f.fake.keys[i].ID == bob.fakeKeyID {
			f.fake.keys[i].Off = true
			f.fake.keys[i].Used = &fakeMagpieUsed{Period: "total", Cost: 0.10, CostLimit: 0.0001, CostLeft: 0}
		}
	}
	f.fake.mu.Unlock()

	// Transfer 968 (> remaining 967) -> 400 E_INSUFFICIENT_POINTS; everything unchanged.
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 968, "idempotencyKey": "rem-over-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create 968 status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	rejected := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if rejected.status != http.StatusBadRequest || stringField(t, decode(t, rejected.body), "code") != "E_INSUFFICIENT_POINTS" {
		t.Fatalf("over-remaining confirm = %d (body %s), want 400 E_INSUFFICIENT_POINTS", rejected.status, rejected.body)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 1000 {
		t.Errorf("alice cap after rejected confirm = %d, want 1000", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 0 {
		t.Errorf("bob cap after rejected confirm = %d, want 0", bal)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger`); n != 0 {
		t.Errorf("ledger rows after rejected confirm = %d, want 0", n)
	}
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 10 {
		t.Errorf("alice gateway cap changed after rejected confirm: %+v", key)
	}

	// Cancel the rejected intent and issue a valid 100 transfer.
	cancel := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if cancel.status != http.StatusOK {
		t.Fatalf("cancel status = %d (body %s)", cancel.status, cancel.body)
	}
	create2 := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 100, "idempotencyKey": "rem-ok-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create2.status != http.StatusCreated {
		t.Fatalf("create 100 status = %d (body %s)", create2.status, create2.body)
	}
	intent2ID := stringField(t, objectField(t, decode(t, create2.body), "intent"), "id")
	confirm := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intent2ID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm 100 status = %d (body %s)", confirm.status, confirm.body)
	}
	confirmBody := decode(t, confirm.body)
	pointsObj, _ := confirmBody["points"].(map[string]any)
	if pointsObj["balanceCents"] != float64(900) || pointsObj["usedCents"] != float64(33) || pointsObj["remainingCents"] != float64(867) {
		t.Errorf("confirm points = %v, want balance 900 used 33 remaining 867", pointsObj)
	}
	confirmLedger, _ := confirmBody["ledger"].([]any)
	if len(confirmLedger) != 1 {
		t.Fatalf("confirm ledger = %v", confirmBody["ledger"])
	}
	if after := confirmLedger[0].(map[string]any)["balanceAfterCents"]; after != float64(867) {
		t.Errorf("confirm ledger balanceAfterCents = %v, want 867 (new cap 900 - used 33)", after)
	}

	// DB caps updated to the new caps (NOT remaining).
	if bal := tradeBalance(t, f.pool, alice.id); bal != 900 {
		t.Errorf("alice cap = %d, want 900", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 100 {
		t.Errorf("bob cap = %d, want 100", bal)
	}
	// Ledger rows: sender 900-33=867, recipient 100-10=90.
	senderAfter := readLedgerBalanceAfter(t, f, alice.id)
	recipientAfter := readLedgerBalanceAfter(t, f, bob.id)
	if senderAfter != 867 {
		t.Errorf("sender ledger balance_after_cents = %d, want 867", senderAfter)
	}
	if recipientAfter != 90 {
		t.Errorf("recipient ledger balance_after_cents = %d, want 90", recipientAfter)
	}
	// Gateway caps are still the new caps.
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 9.0 {
		t.Errorf("alice gateway cap after confirm = %+v, want 9.00", key)
	}
	if key, ok := tradeFakeKey(t, f.fake, bob.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 1.0 {
		t.Errorf("bob gateway cap after confirm = %+v, want 1.00", key)
	}
}

func readLedgerBalanceAfter(t *testing.T, f *commFixture, accountID string) int {
	t.Helper()
	var after int
	if err := f.pool.QueryRow(context.Background(),
		`SELECT balance_after_cents FROM points_ledger WHERE account_id = $1::uuid ORDER BY created_at DESC LIMIT 1`,
		accountID).Scan(&after); err != nil {
		t.Fatalf("read ledger balance_after for %s: %v", accountID, err)
	}
	return after
}
