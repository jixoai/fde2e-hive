package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/pay-kit/webhook"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// TestChatPointsWalletDTOsAndTransfer pins the public DTO contract of the
// wallet-balance model: /api/chat/points/me, /api/chat/config (key),
// /api/chat/key/ensure and transfer confirm return balanceCents equal to the
// DB balance plus usedCents, never remainingCents, and a transfer moves the
// sender/recipient balances directly with derived Magpie limits
// (balance + used).
func TestChatPointsWalletDTOsAndTransfer(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Truncate(time.Microsecond)
	alice, _ := seedChatUsageBinding(t, f, "wala"+suffix, 967, 33, &syncedAt)
	bob, _ := seedChatUsageBinding(t, f, "walb"+suffix, 0, 10, &syncedAt)

	assertWalletDTO := func(t *testing.T, label string, obj map[string]any, wantBalance, wantUsed int) {
		t.Helper()
		if obj["balanceCents"] != float64(wantBalance) {
			t.Errorf("%s balanceCents = %v, want %d", label, obj["balanceCents"], wantBalance)
		}
		if obj["usedCents"] != float64(wantUsed) {
			t.Errorf("%s usedCents = %v, want %d", label, obj["usedCents"], wantUsed)
		}
		if _, has := obj["remainingCents"]; has {
			t.Errorf("%s must not contain remainingCents: %v", label, obj)
		}
	}

	// /api/chat/points/me
	me := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(alice.token))
	if me.status != http.StatusOK {
		t.Fatalf("points/me status = %d (body %s)", me.status, me.body)
	}
	mePoints, _ := decode(t, me.body)["points"].(map[string]any)
	assertWalletDTO(t, "points/me", mePoints, 967, 33)
	if mePoints["usageSyncedAt"] == nil {
		t.Error("points/me usageSyncedAt is null")
	}

	// /api/chat/config key
	cfg := f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(alice.token))
	if cfg.status != http.StatusOK {
		t.Fatalf("chat/config status = %d (body %s)", cfg.status, cfg.body)
	}
	keyObj, _ := decode(t, cfg.body)["key"].(map[string]any)
	assertWalletDTO(t, "chat/config key", keyObj, 967, 33)

	// /api/chat/key/ensure
	ensure := f.env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, tradeAuthHeaders(alice.token))
	if ensure.status != http.StatusOK {
		t.Fatalf("key/ensure status = %d (body %s)", ensure.status, ensure.body)
	}
	assertWalletDTO(t, "key/ensure", decode(t, ensure.body), 967, 33)

	// Over-balance transfer 968 -> 400 E_INSUFFICIENT_POINTS, state unchanged.
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 968, "idempotencyKey": "wallet-over-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create 968 status = %d (body %s)", create.status, create.body)
	}
	overID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	over := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+overID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if over.status != http.StatusBadRequest || stringField(t, decode(t, over.body), "code") != "E_INSUFFICIENT_POINTS" {
		t.Fatalf("over-balance confirm = %d (body %s), want 400 E_INSUFFICIENT_POINTS", over.status, over.body)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 967 {
		t.Errorf("alice balance after rejected confirm = %d, want 967", bal)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger`); n != 0 {
		t.Errorf("ledger rows after rejected confirm = %d, want 0", n)
	}
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+overID+"/cancel", "{}", tradeAuthHeaders(alice.token)); res.status != http.StatusOK {
		t.Fatalf("cancel rejected intent status = %d (body %s)", res.status, res.body)
	}

	// Valid transfer 100: sender 967 -> 867, recipient 0 -> 100.
	create2 := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 100, "idempotencyKey": "wallet-ok-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create2.status != http.StatusCreated {
		t.Fatalf("create 100 status = %d (body %s)", create2.status, create2.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create2.body), "intent"), "id")
	confirm := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm 100 status = %d (body %s)", confirm.status, confirm.body)
	}
	confirmBody := decode(t, confirm.body)
	confirmPoints, _ := confirmBody["points"].(map[string]any)
	assertWalletDTO(t, "confirm points", confirmPoints, 867, 33)

	if bal := tradeBalance(t, f.pool, alice.id); bal != 867 {
		t.Errorf("alice DB balance = %d, want 867", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 100 {
		t.Errorf("bob DB balance = %d, want 100", bal)
	}
	if after := readLedgerBalanceAfter(t, f, alice.id); after != 867 {
		t.Errorf("sender ledger balance_after_cents = %d, want 867", after)
	}
	if after := readLedgerBalanceAfter(t, f, bob.id); after != 100 {
		t.Errorf("recipient ledger balance_after_cents = %d, want 100", after)
	}
	// Derived limits: sender (867+33)/100 = 9.00; recipient (100+10)/100 = 1.10.
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 9.0 || key.Off {
		t.Errorf("alice gateway limit = %+v, want 9.00 on", key)
	}
	if key, ok := tradeFakeKey(t, f.fake, bob.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 1.10 || key.Off {
		t.Errorf("bob gateway limit = %+v, want 1.10 on", key)
	}

	// After the transfer, /api/chat/points/me reflects the reduced balance.
	me2 := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(alice.token))
	if me2.status != http.StatusOK {
		t.Fatalf("points/me after transfer status = %d (body %s)", me2.status, me2.body)
	}
	me2Points, _ := decode(t, me2.body)["points"].(map[string]any)
	assertWalletDTO(t, "points/me after transfer", me2Points, 867, 33)
}

// TestChatPointsRefreshUpdatesBalanceFromCostLeft proves POST
// /api/chat/points/refresh persists both used (cost) and balance (costLeft)
// from Magpie: cached balance 967/used 33 refreshed with cost 0.40 and
// costLeft 9.60 becomes balance 960 / used 40, so chat spend visibly reduces
// the wallet balance.
func TestChatPointsRefreshUpdatesBalanceFromCostLeft(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	syncedAt := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	alice, _ := seedChatUsageBinding(t, f, "walr"+suffix, 967, 33, &syncedAt)

	f.fake.mu.Lock()
	f.fake.meLimits = []map[string]any{
		{"period": "total", "cost": 0.40, "costLimit": 10.0, "costLeft": 9.60},
	}
	f.fake.mu.Unlock()

	res := f.env.doAnon(t, http.MethodPost, "/api/chat/points/refresh", `{}`, tradeAuthHeaders(alice.token))
	if res.status != http.StatusOK {
		t.Fatalf("refresh status = %d (body %s)", res.status, res.body)
	}
	points, _ := decode(t, res.body)["points"].(map[string]any)
	if points["balanceCents"] != float64(960) || points["usedCents"] != float64(40) {
		t.Errorf("refresh points = %v, want balance 960 used 40", points)
	}
	if _, has := points["remainingCents"]; has {
		t.Errorf("refresh points must not contain remainingCents: %v", points)
	}
	var balance, used int
	if err := f.pool.QueryRow(context.Background(),
		`SELECT balance_cents, used_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, alice.id,
	).Scan(&balance, &used); err != nil {
		t.Fatalf("read wallet row: %v", err)
	}
	if balance != 960 || used != 40 {
		t.Errorf("DB wallet after refresh = balance:%d used:%d, want 960/40", balance, used)
	}
}

// TestChatRechargeWalletCreditViaWebhook proves a PAY confirmation credits the
// wallet balance (balance += credits) rather than a cap: starting from balance
// 0 / used 33 with 100 credits the balance becomes 100, the ledger, order and
// audit all record 100, and the derived Magpie limit is (100+33)/100 = 1.33.
func TestChatRechargeWalletCreditViaWebhook(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000092"})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	userName := "wrc" + suffix
	accountID, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	// Wallet: balance 0, used 33. Mirror that on the fake gateway record so the
	// fresh probe reads costLeft 0 and used 0.33.
	if _, err := f.pool.Exec(ctx,
		`UPDATE magpie_user_keys SET used_cents = 33 WHERE account_id = $1::uuid`, accountID); err != nil {
		t.Fatalf("seed used cents: %v", err)
	}
	f.fake.mu.Lock()
	for i := range f.fake.keys {
		if f.fake.keys[i].ID == "mk-"+userName {
			f.fake.keys[i].Used = &fakeMagpieUsed{Period: "total", Cost: 0.33, CostLimit: 0.0001, CostLeft: 0}
		}
	}
	f.fake.mu.Unlock()

	createRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": "wal-" + suffix}), tradeAuthHeaders(token))
	if createRes.status != http.StatusCreated {
		t.Fatalf("create recharge order status = %d (body %s)", createRes.status, createRes.body)
	}
	order := objectField(t, decode(t, createRes.body), "order")
	orderID := stringField(t, order, "id")
	payOrderID := stringField(t, order, "payOrderId")

	store, err := pay.NewStore(f.pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	var payable int64
	if err := f.pool.QueryRow(ctx, `SELECT payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&payable); err != nil {
		t.Fatalf("load pay order payable: %v", err)
	}
	entries, entryErr := store.UpsertChannelEntries(ctx, f.channelID, []pay.EntryInput{{
		ExternalTxnID: "txn-wal-" + suffix, AmountCents: payable,
		OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if entryErr != nil || len(entries) != 1 {
		t.Fatalf("UpsertChannelEntries: %v / %d", entryErr, len(entries))
	}
	if _, err := store.ReconcileOrder(ctx, pay.ReconcileInput{
		OrderID: payOrderID, EntryID: entries[0].ID, OperationID: "op-wal-" + suffix,
		Actor: pay.Actor{Name: "recharge-test"},
	}); err != nil {
		t.Fatalf("ReconcileOrder: %v", err)
	}

	var eventID, deliveryID, payload string
	if err := f.pool.QueryRow(ctx, `
		SELECT e.id::text, d.id::text, e.payload::text
		  FROM pay_events e JOIN pay_webhook_deliveries d ON d.event_id = e.id
		 WHERE e.order_id = $1::uuid AND e.event_type = 'PAYMENT_CONFIRMED'
		 ORDER BY e.occurred_at DESC, d.created_at DESC LIMIT 1`, payOrderID).Scan(&eventID, &deliveryID, &payload); err != nil {
		t.Fatalf("load confirmed event: %v", err)
	}
	secret, keyAppID, err := store.WebhookSigningSecret(ctx, f.appKeyID)
	if err != nil {
		t.Fatalf("WebhookSigningSecret: %v", err)
	}
	if keyAppID != f.appID {
		t.Fatalf("signing key app = %q, want %q", keyAppID, f.appID)
	}
	now := time.Now()
	sig, sigErr := webhook.Sign(secret, f.appKeyID, now.UnixMilli(), deliveryID, eventID, 1, []byte(payload))
	if sigErr != nil {
		t.Fatalf("sign webhook: %v", sigErr)
	}
	res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/pay-webhook", payload, map[string]string{
		webhook.HeaderVersion:    webhook.ProtocolVersion,
		webhook.HeaderKeyID:      f.appKeyID,
		webhook.HeaderTimestamp:  itoa64(now.UnixMilli()),
		webhook.HeaderDeliveryID: deliveryID,
		webhook.HeaderEventID:    eventID,
		webhook.HeaderAttempt:    "1",
		webhook.HeaderSignature:  sig,
		"Content-Type":           "application/json",
	})
	if res.status != http.StatusOK {
		t.Fatalf("webhook status = %d, want 200 (body %s)", res.status, res.body)
	}

	// Balance becomes 100 (0 + 100 credit), not 67 (cap 100 - used 33).
	if bal := tradeBalance(t, f.pool, accountID); bal != 100 {
		t.Errorf("wallet balance after credit = %d, want 100", bal)
	}
	if n := countRows(t, f.pool,
		`SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge' AND ref_id = $2 AND delta_cents = 100 AND balance_after_cents = 100`,
		accountID, orderID); n != 1 {
		var gotAfter int
		_ = f.pool.QueryRow(ctx, `SELECT balance_after_cents FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge'`, accountID).Scan(&gotAfter)
		t.Errorf("ledger balance_after_cents = %d, want 100", gotAfter)
	}
	if n := countRows(t, f.pool,
		`SELECT count(*) FROM chat_recharge_orders WHERE id = $1::uuid AND status = 'credited' AND credited_balance_after_cents = 100`,
		orderID); n != 1 {
		t.Errorf("order credited_balance_after_cents = 100 row count = %d, want 1", n)
	}
	if n := countRows(t, f.pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'chat.recharge.credited' AND account_id = $1::uuid AND (meta->>'balanceAfterCents')::int = 100`,
		accountID); n != 1 {
		var meta string
		_ = f.pool.QueryRow(ctx, `SELECT meta::text FROM audit_events WHERE event_type = 'chat.recharge.credited' AND account_id = $1::uuid ORDER BY id DESC LIMIT 1`, accountID).Scan(&meta)
		t.Errorf("audit balanceAfterCents = 100 count = %d, want 1 (meta %s)", n, meta)
	}
	// Derived Magpie limit = (100 + 33) / 100 = 1.33, key on.
	if key, ok := tradeFakeKey(t, f.fake, "mk-"+userName); !ok || key.Limit == nil || key.Limit.Cost != 1.33 || key.Off {
		t.Errorf("gateway key after credit = %+v, want total 1.33 on", key)
	}
}

// TestMagpieAdminGrantAndBindingWalletBalance proves the admin surface operates
// on wallet balance: grant add/set changes balance_cents, derived Magpie limit
// is balance + used, a zero balance turns off-key, and the bindings list
// returns balanceCents = DB balance with no remainingCents.
func TestMagpieAdminGrantAndBindingWalletBalance(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	magpieSeedService(t, adminEnv, adminEnv, "walletadm", "钱包实例", baseURL, fake.webKey)
	ctx := context.Background()

	userID := seedAccount(t, pool, accountSeed{Username: "waladm" + suffix, Password: "wallet admin user 123"})
	keyID := "mk-wal-" + suffix
	// DB: wallet balance 967, used 33. Gateway mirrors the derived limit 10.00
	// (balance 9.67 + used 0.33) with costLeft 9.67.
	if _, err := pool.Exec(ctx, `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents, used_cents)
SELECT $1::uuid, s.id, $2, $2, 'sk-magpie-key-…wal', '\x01', 'normal', 967, 33 FROM magpie_services s LIMIT 1`,
		userID, keyID); err != nil {
		t.Fatalf("seed wallet binding: %v", err)
	}
	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…wal", Off: false,
		Limit: &fakeLimit{Period: "total", Cost: 10},
		Used:  &fakeMagpieUsed{Period: "total", Cost: 0.33, CostLimit: 10, CostLeft: 9.67},
	})
	fake.mu.Unlock()

	// Grant add 100: balance 967 -> 1067, derived limit (1067+33)/100 = 11.00 on.
	grant := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 100, "mode": "add",
	}), nil)
	if grant.status != http.StatusOK {
		t.Fatalf("grant add status = %d (body %s)", grant.status, grant.body)
	}
	var balance, used int
	if err := pool.QueryRow(ctx, `SELECT balance_cents, used_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, userID).Scan(&balance, &used); err != nil {
		t.Fatalf("read wallet after add: %v", err)
	}
	if balance != 1067 || used != 33 {
		t.Errorf("wallet after add = balance:%d used:%d, want 1067/33", balance, used)
	}
	if key, ok := tradeFakeKey(t, fake, keyID); !ok || key.Limit == nil || key.Limit.Cost != 11.0 || key.Off {
		t.Errorf("gateway key after add = %+v, want total 11.00 on", key)
	}

	// Grant set 500: balance becomes 500, derived limit (500+33)/100 = 5.33 on.
	grantSet := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 500, "mode": "set",
	}), nil)
	if grantSet.status != http.StatusOK {
		t.Fatalf("grant set status = %d (body %s)", grantSet.status, grantSet.body)
	}
	if err := pool.QueryRow(ctx, `SELECT balance_cents, used_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, userID).Scan(&balance, &used); err != nil {
		t.Fatalf("read wallet after set: %v", err)
	}
	if balance != 500 || used != 33 {
		t.Errorf("wallet after set = balance:%d used:%d, want 500/33", balance, used)
	}
	if key, ok := tradeFakeKey(t, fake, keyID); !ok || key.Limit == nil || key.Limit.Cost != 5.33 || key.Off {
		t.Errorf("gateway key after set = %+v, want total 5.33 on", key)
	}
	// Bindings list: balanceCents = DB balance, usedCents present, no remainingCents.
	list := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/bindings", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("bindings status = %d (body %s)", list.status, list.body)
	}
	found := false
	for _, raw := range decode(t, list.body)["items"].([]any) {
		item := raw.(map[string]any)
		if item["accountId"] != userID {
			continue
		}
		found = true
		if item["balanceCents"] != float64(500) || item["usedCents"] != float64(33) {
			t.Errorf("binding list item = %v, want balance 500 used 33", item)
		}
		if _, has := item["remainingCents"]; has {
			t.Errorf("binding list item must not contain remainingCents: %v", item)
		}
	}
	if !found {
		t.Fatal("binding list missing test account")
	}

	// Grant set 0: balance 0, derived limit 33c = 0.33 and off-key (zero-balance gate).
	zero := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 0, "mode": "set",
	}), nil)
	if zero.status != http.StatusOK {
		t.Fatalf("grant zero status = %d (body %s)", zero.status, zero.body)
	}
	if err := pool.QueryRow(ctx, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, userID).Scan(&balance); err != nil {
		t.Fatalf("read wallet after zero: %v", err)
	}
	if balance != 0 {
		t.Errorf("wallet after zero set = %d, want 0", balance)
	}
	if key, ok := tradeFakeKey(t, fake, keyID); !ok || key.Limit == nil || key.Limit.Cost != 0.33 || !key.Off {
		t.Errorf("gateway key after zero set = %+v, want total 0.33 off", key)
	}
}
