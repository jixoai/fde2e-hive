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
// the given wallet balance/used cache. It also registers the plaintext key
// with the fake Magpie gateway /v1/magpie/me handler. The fake gateway key
// mirrors the internal derived limit = balance + used (costLimit) with
// costLeft = balance (fractional USD rounded to cents).
func seedChatUsageBinding(t *testing.T, f *commFixture, username string, balance, used int, syncedAt *time.Time) (commUser, string) {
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
	var syncedArg any
	if syncedAt != nil {
		syncedArg = *syncedAt
	}
	if _, err := f.pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked,
  magpie_key_secret_sealed, group_key, balance_cents, quotas_enabled, used_cents, usage_synced_at)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-magpie-key-…usage', $4, 'normal', $5, true, $6, $7)`,
		id, serviceID, keyID, sealed, balance, used, syncedArg); err != nil {
		t.Fatalf("seed usage binding %s: %v", username, err)
	}
	limitCents := balance + used
	if limitCents <= 0 {
		limitCents = 1
	}
	f.fake.mu.Lock()
	f.fake.meSecrets[secret] = keyID
	f.fake.keys = append(f.fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…usage", Off: balance <= 0, Quotas: true,
		Limit: &fakeLimit{Period: "total", Cost: float64(limitCents) / 100},
		Used: &fakeMagpieUsed{
			Period: "total", Cost: float64(used) / 100,
			CostLimit: float64(limitCents) / 100, CostLeft: float64(balance) / 100,
		},
	})
	f.fake.mu.Unlock()
	token := chatLoginForAccount(t, f.env, id)
	return commUser{id: id, token: token, username: username, fakeKeyID: keyID}, secret
}

// magpieUserKeyAADForTest mirrors httpapi.magpieUserKeyAAD (unexported).
func magpieUserKeyAADForTest(accountID, serviceID string) []byte {
	return []byte("magpie-user-key/" + accountID + "/" + serviceID)
}

// assertNoRemainingCents fails when a points/key DTO still carries the
// dropped remainingCents field (or any cap wording).
func assertNoRemainingCents(t *testing.T, label string, obj map[string]any) {
	t.Helper()
	if _, has := obj["remainingCents"]; has {
		t.Errorf("%s must not contain remainingCents: %v", label, obj)
	}
}

func TestChatPointsMeAndConfigExposeBalance(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	alice, _ := seedChatUsageBinding(t, f, "usagea"+suffix, 967, 33, &syncedAt)

	// points/me exposes spendable balance + used + syncedAt, never remainingCents.
	res := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(alice.token))
	if res.status != http.StatusOK {
		t.Fatalf("points/me status = %d (body %s)", res.status, res.body)
	}
	points, _ := decode(t, res.body)["points"].(map[string]any)
	if points["balanceCents"] != float64(967) || points["usedCents"] != float64(33) ||
		points["usageSyncedAt"] == nil {
		t.Errorf("points/me = %v, want balance 967 used 33 syncedAt non-null", points)
	}
	assertNoRemainingCents(t, "points/me", points)

	// chat/config key exposes the same wallet fields (without key plaintext).
	cfg := f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(alice.token))
	if cfg.status != http.StatusOK {
		t.Fatalf("chat/config status = %d (body %s)", cfg.status, cfg.body)
	}
	keyObj, _ := decode(t, cfg.body)["key"].(map[string]any)
	if keyObj["balanceCents"] != float64(967) || keyObj["usedCents"] != float64(33) ||
		keyObj["usageSyncedAt"] == nil {
		t.Errorf("chat/config key = %v, want balance 967 used 33", keyObj)
	}
	assertNoRemainingCents(t, "chat/config key", keyObj)
	if _, has := keyObj["apiKey"]; has {
		t.Error("chat/config must not expose apiKey")
	}

	// key/ensure returns the same wallet fields alongside the plaintext key.
	ensure := f.env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, tradeAuthHeaders(alice.token))
	if ensure.status != http.StatusOK {
		t.Fatalf("key/ensure status = %d (body %s)", ensure.status, ensure.body)
	}
	ensureBody := decode(t, ensure.body)
	if ensureBody["balanceCents"] != float64(967) || ensureBody["usedCents"] != float64(33) ||
		ensureBody["usageSyncedAt"] == nil {
		t.Errorf("key/ensure = %v, want balance 967 used 33", ensureBody)
	}
	assertNoRemainingCents(t, "key/ensure", ensureBody)

	// Unbound user: balance 0, used 0 and null syncedAt.
	unboundID := seedExternalChatAccount(t, f.pool, accountSeed{Username: "usageub" + suffix, Password: "comm user password 123"})
	unboundToken := chatLoginForAccount(t, f.env, unboundID)
	meUnbound := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(unboundToken))
	if meUnbound.status != http.StatusOK {
		t.Fatalf("unbound points/me status = %d (body %s)", meUnbound.status, meUnbound.body)
	}
	ub, _ := decode(t, meUnbound.body)["points"].(map[string]any)
	if ub["balanceCents"] != float64(0) || ub["usedCents"] != float64(0) {
		t.Errorf("unbound points/me = %v, want 0/0", ub)
	}
	assertNoRemainingCents(t, "unbound points/me", ub)
	if synced, has := ub["usageSyncedAt"]; !has || synced != nil {
		t.Errorf("unbound points/me usageSyncedAt = %v (present %v), want null", synced, has)
	}
	cfgUnbound := decode(t, f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(unboundToken)).body)
	unboundKey, _ := cfgUnbound["key"].(map[string]any)
	if unboundKey["balanceCents"] != float64(0) || unboundKey["usedCents"] != float64(0) {
		t.Errorf("unbound chat/config key = %v, want 0/0", unboundKey)
	}
	assertNoRemainingCents(t, "unbound chat/config key", unboundKey)
}

func TestChatPointsRefresh(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	alice, _ := seedChatUsageBinding(t, f, "refr"+suffix, 967, 33, &syncedAt)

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
	readCache := func() (balance, used int, synced *time.Time) {
		t.Helper()
		if err := f.pool.QueryRow(context.Background(),
			`SELECT balance_cents, used_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`,
			alice.id).Scan(&balance, &used, &synced); err != nil {
			t.Fatalf("read cache: %v", err)
		}
		return balance, used, synced
	}
	gotBal, used, gotSynced := readCache()
	if used != 33 || gotBal != 967 {
		t.Errorf("cache after failed refresh = balance %d used %d, want 967/33", gotBal, used)
	}
	if gotSynced == nil || !gotSynced.Equal(syncedAt) {
		t.Errorf("usage_synced_at after failed refresh = %v, want unchanged %v", gotSynced, syncedAt)
	}

	// Successful refresh: Magpie reports cost 0.40 / costLeft 9.60 / costLimit 10.
	// used becomes 40 and balance becomes costLeft = 960 (chat spend reduces
	// both), with the dto carrying no remainingCents.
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
	if points["balanceCents"] != float64(960) || points["usedCents"] != float64(40) ||
		points["usageSyncedAt"] == nil {
		t.Errorf("refresh points = %v, want balance 960 used 40 synced", points)
	}
	assertNoRemainingCents(t, "refresh points", points)
	gotBal, used, gotSynced = readCache()
	if used != 40 || gotBal != 960 || gotSynced == nil {
		t.Errorf("cache after refresh = balance %d used %d synced %v, want 960/40/non-null", gotBal, used, gotSynced)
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
	if againPoints["usedCents"] != float64(40) || againPoints["balanceCents"] != float64(960) {
		t.Errorf("throttled refresh points = %v, want cached 960/40", againPoints)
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
	if nextPoints["usedCents"] != float64(90) || nextPoints["balanceCents"] != float64(910) {
		t.Errorf("post-window refresh points = %v, want 910/90", nextPoints)
	}
	f.fake.mu.Lock()
	callsAfterWindow := f.fake.meCalls
	f.fake.mu.Unlock()
	if callsAfterWindow != 2 {
		t.Errorf("magpie /me calls after window = %d, want 2", callsAfterWindow)
	}

	// A limit without a costLimit (no total limit): cache is preserved
	// untouched (still 910/90 from the previous refresh).
	f.fake.mu.Lock()
	f.fake.meLimits = []map[string]any{{"period": "day", "cost": 0.25}}
	f.fake.mu.Unlock()
	time.Sleep(2100 * time.Millisecond)
	dayRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if dayRes.status != http.StatusOK {
		t.Fatalf("day-limit refresh status = %d (body %s)", dayRes.status, dayRes.body)
	}
	dayPoints, _ := decode(t, dayRes.body)["points"].(map[string]any)
	if dayPoints["usedCents"] != float64(90) || dayPoints["balanceCents"] != float64(910) {
		t.Errorf("day-limit refresh points = %v, want cache preserved 910/90", dayPoints)
	}
	gotBal, used, _ = readCache()
	if used != 90 || gotBal != 910 {
		t.Errorf("cache after day-limit refresh = balance %d used %d, want 910/90", gotBal, used)
	}

	// Unbound user: 503 (no binding to refresh).
	unboundID := seedExternalChatAccount(t, f.pool, accountSeed{Username: "refrub" + suffix, Password: "comm user password 123"})
	unboundToken := chatLoginForAccount(t, f.env, unboundID)
	unboundRes := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(unboundToken))
	if unboundRes.status != http.StatusServiceUnavailable {
		t.Errorf("unbound refresh status = %d, want 503 (body %s)", unboundRes.status, unboundRes.body)
	}
}

// TestPointsConfirmSettlesByWalletBalance proves settlement validates against
// the sender's spendable wallet balance, deducts the sender and credits the
// recipient directly, records post-transfer balances in points_ledger for both
// sides, and derives the internal Magpie limit as balance + used.
func TestPointsConfirmSettlesByWalletBalance(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Truncate(time.Microsecond)
	alice, _ := seedChatUsageBinding(t, f, "sra"+suffix, 967, 33, &syncedAt)
	bob, _ := seedChatUsageBinding(t, f, "srb"+suffix, 0, 10, &syncedAt)

	// Transfer 968 (> balance 967) -> 400 E_INSUFFICIENT_POINTS; everything unchanged.
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 968, "idempotencyKey": "wal-over-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create 968 status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	rejected := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if rejected.status != http.StatusBadRequest || stringField(t, decode(t, rejected.body), "code") != "E_INSUFFICIENT_POINTS" {
		t.Fatalf("over-balance confirm = %d (body %s), want 400 E_INSUFFICIENT_POINTS", rejected.status, rejected.body)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 967 {
		t.Errorf("alice balance after rejected confirm = %d, want 967", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 0 {
		t.Errorf("bob balance after rejected confirm = %d, want 0", bal)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger`); n != 0 {
		t.Errorf("ledger rows after rejected confirm = %d, want 0", n)
	}
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 10 {
		t.Errorf("alice gateway limit changed after rejected confirm: %+v", key)
	}

	// Cancel the rejected intent and issue a valid 100 transfer.
	cancel := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if cancel.status != http.StatusOK {
		t.Fatalf("cancel status = %d (body %s)", cancel.status, cancel.body)
	}
	create2 := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 100, "idempotencyKey": "wal-ok-" + suffix,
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
	if pointsObj["balanceCents"] != float64(867) || pointsObj["usedCents"] != float64(33) {
		t.Errorf("confirm points = %v, want balance 867 used 33", pointsObj)
	}
	assertNoRemainingCents(t, "confirm points", pointsObj)
	confirmLedger, _ := confirmBody["ledger"].([]any)
	if len(confirmLedger) != 1 {
		t.Fatalf("confirm ledger = %v", confirmBody["ledger"])
	}
	if after := confirmLedger[0].(map[string]any)["balanceAfterCents"]; after != float64(867) {
		t.Errorf("confirm ledger balanceAfterCents = %v, want 867", after)
	}

	// DB balances are updated directly (wallet balance).
	if bal := tradeBalance(t, f.pool, alice.id); bal != 867 {
		t.Errorf("alice balance = %d, want 867", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 100 {
		t.Errorf("bob balance = %d, want 100", bal)
	}
	// Ledger rows record the post-transfer balance for both sides.
	senderAfter := readLedgerBalanceAfter(t, f, alice.id)
	recipientAfter := readLedgerBalanceAfter(t, f, bob.id)
	if senderAfter != 867 {
		t.Errorf("sender ledger balance_after_cents = %d, want 867", senderAfter)
	}
	if recipientAfter != 100 {
		t.Errorf("recipient ledger balance_after_cents = %d, want 100", recipientAfter)
	}
	// Internal derived Magpie limits: sender (867+33)/100 = 9.00, recipient (100+10)/100 = 1.10.
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 9.0 || key.Off {
		t.Errorf("alice gateway limit after confirm = %+v, want 9.00 on", key)
	}
	if key, ok := tradeFakeKey(t, f.fake, bob.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 1.10 || key.Off {
		t.Errorf("bob gateway limit after confirm = %+v, want 1.10 on", key)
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
