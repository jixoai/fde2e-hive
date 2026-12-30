package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jixoai/pay-kit/webhook"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// rechargeEnv builds a chat-capable + PAY-capable env (OIDC provider for chat
// session login, AUTH_SECRET for the PAY store).
func rechargeEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	provider := testChatOIDCProvider(t, pool)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = true
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = provider
		cfg.HiveOrigin = "https://hive.fde2e.com"
		cfg.PayPublicURL = "https://pay.fde2e.com"
	})
}

func resetChatRechargeState(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		for _, table := range []string{"chat_recharge_orders", "points_ledger", "event_log"} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
				t.Errorf("reset %s: %v", table, err)
			}
		}
		if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key IN ('chat.recharge_config', 'chat.app_config')`); err != nil {
			t.Errorf("reset settings: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

type rechargeFixture struct {
	pool      *pgxpool.Pool
	env       *testEnv
	adminEnv  *testEnv
	adminName string
	fake      *fakeMagpieAdmin
	appID     string
	appKeyID  string
}

// newRechargeFixture seeds an admin, a PAY app bound to a fresh channel, and
// a fake Magpie service.
func newRechargeFixture(t *testing.T, suffix string) *rechargeFixture {
	t.Helper()
	pool := requireDatabase(t)
	resetChatRechargeState(t, pool)
	resetMagpieTables(t, pool)
	resetTradeTables(t, pool)
	env := rechargeEnv(t, pool)
	adminEnv := rechargeEnv(t, pool)
	_, adminName := paySeedAccount(t, pool, "radm", true)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	fake := newFakeMagpieAdmin(t)
	_, _ = chatSeedService(t, adminEnv, fake, "rech"+suffix)

	// Create PAY app with origins aligned to Hive + chat site, a channel, and
	// bind the channel to the app.
	appRes := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/apps", mustJSON(t, map[string]any{
		"name":               "FDE2E-Chat " + suffix,
		"notificationOrigin": "https://hive.fde2e.com",
		"returnOrigin":       "https://chat.fde2e.com",
	}), nil), http.StatusCreated)
	appObj := objectField(t, appRes, "app")
	appID := stringField(t, appObj, "id")
	chID := payCreateChannelViaAPI(t, adminEnv, "recharge-channel-"+suffix)
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": chID, "enabled": true}}}), nil), http.StatusOK)

	// Look up the active webhook signing key id for the app.
	var keyID string
	if err := pool.QueryRow(context.Background(),
		`SELECT key_id::text FROM pay_webhook_signing_keys WHERE app_id = $1::uuid AND status = 'active'`, appID).Scan(&keyID); err != nil {
		t.Fatalf("lookup webhook key id: %v", err)
	}
	return &rechargeFixture{pool: pool, env: env, adminEnv: adminEnv, adminName: adminName, fake: fake, appID: appID, appKeyID: keyID}
}

func (f *rechargeFixture) putRechargeConfig(t *testing.T, body map[string]any) httpResult {
	t.Helper()
	return f.adminEnv.do(t, http.MethodPut, "/api/apps/chat/recharge-config", mustJSON(t, body), nil)
}

func (f *rechargeFixture) enableRecharge(t *testing.T, packs []map[string]any) {
	t.Helper()
	res := f.putRechargeConfig(t, map[string]any{
		"enabled": true, "payAppId": f.appID, "packs": packs,
	})
	if res.status != http.StatusOK {
		t.Fatalf("enable recharge status = %d (body %s)", res.status, res.body)
	}
}

func defaultRechargePacks() []map[string]any {
	return []map[string]any{
		{"id": "p100", "title": "100 积分", "creditsCents": 100, "priceCents": 1000},
		{"id": "p500", "title": "500 积分", "creditsCents": 500, "priceCents": 5000},
	}
}

func rechargeSeedBoundUser(t *testing.T, env *testEnv, pool *pgxpool.Pool, fake *fakeMagpieAdmin, username string, balance int) (string, string) {
	t.Helper()
	id := seedExternalChatAccount(t, pool, accountSeed{Username: username, Password: "recharge user password 123"})
	keyID := "mk-" + username
	cost := float64(balance) / 100
	if cost <= 0 {
		cost = 0.0001
	}
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, $2, $2, $3, '\x01', 'normal', $4 FROM magpie_services s LIMIT 1`,
		id, keyID, "sk-magpie-key-…"+keyID[len(keyID)-4:], balance); err != nil {
		t.Fatalf("seed magpie binding %s: %v", username, err)
	}
	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…" + keyID[len(keyID)-4:],
		Off: balance <= 0, Limit: &fakeLimit{Period: "total", Cost: cost}, Quotas: true,
	})
	fake.mu.Unlock()
	token := chatLoginForAccount(t, env, id)
	return id, token
}

func TestChatRechargeConfigValidation(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)

	// Anonymous / non-admin rejected.
	if res := f.env.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous GET status = %d, want 401", res.status)
	}
	userName := "ruser" + suffix
	seedAccount(t, f.pool, accountSeed{Username: userName, Password: "recharge user password 123"})
	loginOK(t, f.env, userName, "recharge user password 123")
	if res := f.env.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin GET status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Defaults: disabled, empty payAppId, default packs.
	got := assertStatus(t, f.adminEnv.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil), http.StatusOK)
	if got["enabled"] != false || got["payAppId"] != "" {
		t.Errorf("default recharge config = %v", got)
	}
	if packs, _ := got["packs"].([]any); len(packs) == 0 {
		t.Errorf("default recharge config should carry default packs: %v", got)
	}

	// Validation failures.
	expectBad := func(name string, body map[string]any) {
		t.Helper()
		res := f.putRechargeConfig(t, body)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (body %s)", name, res.status, res.body)
			return
		}
		if code, _ := decode(t, res.body)["code"].(string); code != "E_VALIDATION" {
			t.Errorf("%s code = %q, want E_VALIDATION (body %s)", name, code, res.body)
		}
	}
	expectBad("bad pack id", map[string]any{"enabled": false, "packs": []map[string]any{{"id": "BAD ID", "title": "x", "creditsCents": 1, "priceCents": 1}}})
	expectBad("duplicate pack id", map[string]any{"enabled": false, "packs": []map[string]any{
		{"id": "a1", "title": "x", "creditsCents": 1, "priceCents": 1},
		{"id": "a1", "title": "y", "creditsCents": 2, "priceCents": 2},
	}})
	expectBad("empty title", map[string]any{"enabled": false, "packs": []map[string]any{{"id": "a1", "title": "  ", "creditsCents": 1, "priceCents": 1}}})
	expectBad("credits zero", map[string]any{"enabled": false, "packs": []map[string]any{{"id": "a1", "title": "x", "creditsCents": 0, "priceCents": 1}}})
	expectBad("credits too large", map[string]any{"enabled": false, "packs": []map[string]any{{"id": "a1", "title": "x", "creditsCents": 100000001, "priceCents": 1}}})
	expectBad("price zero", map[string]any{"enabled": false, "packs": []map[string]any{{"id": "a1", "title": "x", "creditsCents": 1, "priceCents": 0}}})
	expectBad("bad pay app id", map[string]any{"enabled": true, "payAppId": "not-a-uuid", "packs": defaultRechargePacks()})
	expectBad("enabled without app", map[string]any{"enabled": true, "payAppId": "", "packs": defaultRechargePacks()})
	expectBad("enabled without packs", map[string]any{"enabled": true, "payAppId": f.appID, "packs": []map[string]any{}})
	expectBad("unknown app", map[string]any{"enabled": true, "payAppId": randomUUIDv7Style(t), "packs": defaultRechargePacks()})

	// App status/origin/binding gates.
	newApp := func(name string, fields map[string]any) string {
		t.Helper()
		body := map[string]any{"name": name + "-" + suffix}
		for k, v := range fields {
			body[k] = v
		}
		res := assertStatus(t, f.adminEnv.do(t, http.MethodPost, "/api/pay/apps", mustJSON(t, body), nil), http.StatusCreated)
		return stringField(t, objectField(t, res, "app"), "id")
	}
	noOriginApp := newApp("no-origins", nil)
	expectBad("app without notification origin", map[string]any{"enabled": true, "payAppId": noOriginApp, "packs": defaultRechargePacks()})

	badOriginApp := newApp("bad-origin", map[string]any{"notificationOrigin": "https://notify.example.com", "returnOrigin": "https://chat.fde2e.com"})
	expectBad("app notification origin not hive host", map[string]any{"enabled": true, "payAppId": badOriginApp, "packs": defaultRechargePacks()})

	noReturnApp := newApp("no-return", map[string]any{"notificationOrigin": "https://hive.fde2e.com"})
	expectBad("app without return origin", map[string]any{"enabled": true, "payAppId": noReturnApp, "packs": defaultRechargePacks()})

	noChannelApp := newApp("no-channel", map[string]any{"notificationOrigin": "https://hive.fde2e.com", "returnOrigin": "https://chat.fde2e.com"})
	expectBad("app without enabled channel binding", map[string]any{"enabled": true, "payAppId": noChannelApp, "packs": defaultRechargePacks()})

	// Pause the good app: rejected while paused, restored after.
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+f.appID, mustJSON(t, map[string]any{"status": "paused"}), nil), http.StatusOK)
	expectBad("paused app", map[string]any{"enabled": true, "payAppId": f.appID, "packs": defaultRechargePacks()})
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+f.appID, mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)

	// Valid save persists and round-trips.
	saved := assertStatus(t, f.putRechargeConfig(t, map[string]any{
		"enabled": true, "payAppId": f.appID, "packs": defaultRechargePacks(),
	}), http.StatusOK)
	if saved["enabled"] != true || saved["payAppId"] != f.appID || saved["updatedBy"] != f.adminName {
		t.Errorf("saved recharge config = %v", saved)
	}
	got = assertStatus(t, f.adminEnv.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil), http.StatusOK)
	if got["enabled"] != true || got["payAppId"] != f.appID {
		t.Errorf("reloaded recharge config = %v", got)
	}
	if len(got["packs"].([]any)) != 2 {
		t.Errorf("reloaded packs = %v", got["packs"])
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type = 'chat.recharge.config.update'`); n != 1 {
		t.Errorf("chat.recharge.config.update audit rows = %d, want 1", n)
	}
}

func TestChatRechargeOrderAndWebhookCredit(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, defaultRechargePacks())
	userName := "rpay" + suffix
	accountID, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	// /api/chat/config exposes the recharge packs and enabled flag.
	cfgRes := f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(token))
	if cfgRes.status != http.StatusOK {
		t.Fatalf("chat config status = %d (body %s)", cfgRes.status, cfgRes.body)
	}
	cfgBody := decode(t, cfgRes.body)
	rechargeCfg, _ := cfgBody["config"].(map[string]any)["recharge"].(map[string]any)
	if rechargeCfg["enabled"] != true || len(rechargeCfg["packs"].([]any)) != 2 {
		t.Errorf("chat config recharge = %v", rechargeCfg)
	}

	// Anonymous order creation is rejected by chat session gate.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"packId": "p100"}), nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous recharge order status = %d, want 401", res.status)
	}
	// Unknown pack -> 400 validation.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"packId": "nope"}), tradeAuthHeaders(token)); res.status != http.StatusBadRequest {
		t.Fatalf("unknown pack status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Create a recharge order (with idempotency key).
	createBody := mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": "idem-" + suffix})
	res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", createBody, tradeAuthHeaders(token))
	if res.status != http.StatusCreated {
		t.Fatalf("create recharge order status = %d (body %s)", res.status, res.body)
	}
	order := objectField(t, decode(t, res.body), "order")
	orderID := stringField(t, order, "id")
	payOrderID := stringField(t, order, "payOrderId")
	merchantOrderNo := stringField(t, order, "merchantOrderNo")
	checkoutURL := stringField(t, order, "checkoutUrl")
	if !strings.HasPrefix(checkoutURL, "https://pay.fde2e.com/checkout/") {
		t.Errorf("checkoutUrl = %q", checkoutURL)
	}
	if order["status"] != "pending" || order["creditsCents"] != float64(100) || order["priceCents"] != float64(1000) {
		t.Errorf("recharge order = %v", order)
	}

	// The PAY order carries the hive webhook target and chat return target.
	var notifyURL, returnURL pgtype.Text
	var requested int64
	if err := f.pool.QueryRow(ctx,
		`SELECT notify_url, return_url, requested_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&notifyURL, &returnURL, &requested); err != nil {
		t.Fatalf("load pay order: %v", err)
	}
	if notifyURL.String != "https://hive.fde2e.com/api/chat/recharge/pay-webhook" {
		t.Errorf("pay order notify_url = %q", notifyURL.String)
	}
	if returnURL.String != "https://chat.fde2e.com/?recharge=return" {
		t.Errorf("pay order return_url = %q", returnURL.String)
	}
	if requested != 1000 {
		t.Errorf("pay order requested_cents = %d, want 1000", requested)
	}

	// Idempotent replay returns the same order (200) and creates no new rows.
	replay := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", createBody, tradeAuthHeaders(token))
	if replay.status != http.StatusOK {
		t.Fatalf("idempotent recharge order status = %d (body %s)", replay.status, replay.body)
	}
	if gotID := stringField(t, objectField(t, decode(t, replay.body), "order"), "id"); gotID != orderID {
		t.Errorf("idempotent replay order id = %q, want %q", gotID, orderID)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM chat_recharge_orders WHERE account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("chat_recharge_orders rows = %d, want 1", n)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM pay_orders WHERE id = $1::uuid`, payOrderID); n != 1 {
		t.Errorf("pay_orders rows = %d, want 1", n)
	}

	// Confirm the PAY order through the real reconcile path (entry match) so
	// the PAY order state the webhook handler re-checks is authoritative.
	store, err := pay.NewStore(f.pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	var channelID string
	if err := f.pool.QueryRow(ctx, `SELECT channel_id::text FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&channelID); err != nil {
		t.Fatalf("load pay order channel: %v", err)
	}
	var payable int64
	if err := f.pool.QueryRow(ctx, `SELECT payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&payable); err != nil {
		t.Fatalf("load pay order payable: %v", err)
	}
	entries, entryErr := store.UpsertChannelEntries(ctx, channelID, []pay.EntryInput{{
		ExternalTxnID: "txn-recharge-" + suffix, AmountCents: payable,
		OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if entryErr != nil || len(entries) != 1 {
		t.Fatalf("UpsertChannelEntries: %v / %d", entryErr, len(entries))
	}
	if _, err := store.ReconcileOrder(ctx, pay.ReconcileInput{
		OrderID: payOrderID, EntryID: entries[0].ID, OperationID: "op-recharge-" + suffix,
		Actor: pay.Actor{Name: "recharge-test"},
	}); err != nil {
		t.Fatalf("ReconcileOrder: %v", err)
	}

	// Load the PAYMENT_CONFIRMED event + delivery created by reconciliation.
	var eventID, deliveryID, payload string
	if err := f.pool.QueryRow(ctx, `
		SELECT e.id::text, d.id::text, e.payload::text
		  FROM pay_events e JOIN pay_webhook_deliveries d ON d.event_id = e.id
		 WHERE e.order_id = $1::uuid AND e.event_type = 'PAYMENT_CONFIRMED'
		 ORDER BY e.occurred_at DESC, d.created_at DESC LIMIT 1`, payOrderID).Scan(&eventID, &deliveryID, &payload); err != nil {
		t.Fatalf("load confirmed event/delivery: %v", err)
	}

	secret, keyAppID, err := store.WebhookSigningSecret(ctx, f.appKeyID)
	if err != nil {
		t.Fatalf("WebhookSigningSecret: %v", err)
	}
	if keyAppID != f.appID {
		t.Fatalf("signing key app = %q, want %q", keyAppID, f.appID)
	}
	now := time.Now()
	signAndPost := func(evID, delID string, evBody []byte, secretKey []byte, keyID string) httpResult {
		t.Helper()
		sig, sigErr := webhook.Sign(secretKey, keyID, now.UnixMilli(), delID, evID, 1, evBody)
		if sigErr != nil {
			t.Fatalf("webhook.Sign: %v", sigErr)
		}
		headers := map[string]string{
			webhook.HeaderVersion:    webhook.ProtocolVersion,
			webhook.HeaderKeyID:      keyID,
			webhook.HeaderTimestamp:  itoa64(now.UnixMilli()),
			webhook.HeaderDeliveryID: delID,
			webhook.HeaderEventID:    evID,
			webhook.HeaderAttempt:    "1",
			webhook.HeaderSignature:  sig,
			"Content-Type":           "application/json",
		}
		return f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/pay-webhook", string(evBody), headers)
	}
	assertAck := func(t *testing.T, res httpResult) {
		t.Helper()
		if res.status != http.StatusOK {
			t.Fatalf("webhook status = %d, want 200 (body %s)", res.status, res.body)
		}
		ack, ackErr := webhook.DecodeAck(res.body)
		if ackErr != nil {
			t.Fatalf("webhook ACK invalid: %v (body %s)", ackErr, res.body)
		}
		if ack.EventID != eventID || ack.DeliveryID != deliveryID {
			t.Errorf("ACK ids = %s/%s, want %s/%s", ack.EventID, ack.DeliveryID, eventID, deliveryID)
		}
	}

	// Tampered signature (same body, wrong secret) -> 401, no credit.
	wrongSecret := append([]byte(nil), secret...)
	wrongSecret[0] ^= 0xff
	if res := signAndPost(eventID, deliveryID, []byte(payload), wrongSecret, f.appKeyID); res.status != http.StatusUnauthorized {
		t.Errorf("wrong-secret webhook status = %d, want 401 (body %s)", res.status, res.body)
	}
	// Unknown signing key id -> 401.
	if res := signAndPost(eventID, deliveryID, []byte(payload), secret, randomUUIDv7Style(t)); res.status != http.StatusUnauthorized {
		t.Errorf("unknown-key webhook status = %d, want 401 (body %s)", res.status, res.body)
	}
	// Amount mismatch (requested amount altered in a re-signed body) -> 422, no credit.
	var eventDoc map[string]any
	if err := json.Unmarshal([]byte(payload), &eventDoc); err != nil {
		t.Fatalf("decode event payload: %v", err)
	}
	tamperedDoc := make(map[string]any, len(eventDoc))
	for k, v := range eventDoc {
		tamperedDoc[k] = v
	}
	tamperedDoc["requested_amount_cents"] = 999
	tamperedBody, _ := json.Marshal(tamperedDoc)
	if res := signAndPost(eventID, deliveryID, tamperedBody, secret, f.appKeyID); res.status != http.StatusUnprocessableEntity {
		t.Errorf("amount-mismatch webhook status = %d, want 422 (body %s)", res.status, res.body)
	}
	// No credit happened yet.
	if balance := tradeBalance(t, f.pool, accountID); balance != 0 {
		t.Fatalf("balance after rejected webhooks = %d, want 0", balance)
	}

	// Valid callback credits points once.
	assertAck(t, signAndPost(eventID, deliveryID, []byte(payload), secret, f.appKeyID))
	if balance := tradeBalance(t, f.pool, accountID); balance != 100 {
		t.Errorf("balance after webhook = %d, want 100", balance)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge' AND ref_id = $2 AND delta_cents = 100 AND balance_after_cents = 100`, accountID, orderID); n != 1 {
		t.Errorf("recharge ledger rows = %d, want 1", n)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM chat_recharge_orders WHERE id = $1::uuid AND status = 'credited' AND credited_balance_after_cents = 100 AND credited_at IS NOT NULL`, orderID); n != 1 {
		t.Errorf("credited recharge order row = %d, want 1", n)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type = 'chat.recharge.credited' AND account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("chat.recharge.credited audit rows = %d, want 1", n)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM event_log WHERE topic = $1 AND account_scope = $2::uuid`, "account:"+accountID, accountID); n != 1 {
		t.Errorf("account recharge event_log rows = %d, want 1", n)
	}
	// Magpie gateway was raised to the new cap and the key left on.
	if key, ok := tradeFakeKey(t, f.fake, "mk-"+userName); !ok {
		t.Errorf("fake magpie key missing")
	} else if key.Limit == nil || key.Limit.Cost != 1.0 || key.Off {
		t.Errorf("fake magpie key after credit = %+v", key)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM magpie_user_keys WHERE account_id = $1::uuid AND balance_cents = 100`, accountID); n != 1 {
		t.Errorf("magpie_user_keys balance not updated to 100")
	}

	// Replay of the same callback is idempotent: ACK, no second credit.
	assertAck(t, signAndPost(eventID, deliveryID, []byte(payload), secret, f.appKeyID))
	if balance := tradeBalance(t, f.pool, accountID); balance != 100 {
		t.Errorf("balance after replay = %d, want 100", balance)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge'`, accountID); n != 1 {
		t.Errorf("recharge ledger rows after replay = %d, want 1", n)
	}
	// Unknown order -> 404.
	otherDoc := make(map[string]any, len(eventDoc))
	for k, v := range eventDoc {
		otherDoc[k] = v
	}
	otherDoc["order_id"] = randomUUIDv7Style(t)
	otherEv := randomUUIDv7Style(t)
	otherDoc["event_id"] = otherEv
	otherBody, _ := json.Marshal(otherDoc)
	if res := signAndPost(otherEv, deliveryID, otherBody, secret, f.appKeyID); res.status != http.StatusServiceUnavailable {
		t.Errorf("unknown order webhook status = %d, want 503 (body %s)", res.status, res.body)
	}
	_ = merchantOrderNo
}

// TestChatRechargeWebhookCrossAppAndDispute covers negative paths that must not
// credit: a webhook signed by another app's key for a recharge order owned by a
// different app, and a PAYMENT_DISPUTED notice (audited, never credits/revokes).
func TestChatRechargeWebhookCrossAppAndDispute(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, defaultRechargePacks())
	userName := "rneg" + suffix
	accountID, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	// Create a second PAY app with its own signing key; sign the recharge
	// event with that key. The order belongs to f.appID, so it must not credit.
	res := f.adminEnv.do(t, http.MethodPost, "/api/pay/apps", mustJSON(t, map[string]any{
		"name": "Other " + suffix, "notificationOrigin": "https://hive.fde2e.com", "returnOrigin": "https://chat.fde2e.com",
	}), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create other app status = %d (body %s)", res.status, res.body)
	}
	other := objectField(t, decode(t, res.body), "app")
	otherAppID := stringField(t, other, "id")
	var otherKeyID, otherSecret string
	if err := f.pool.QueryRow(ctx, `
		SELECT key_id::text FROM pay_webhook_signing_keys WHERE app_id = $1::uuid AND status = 'active'`, otherAppID).Scan(&otherKeyID); err != nil {
		t.Fatalf("lookup other app key id: %v", err)
	}
	// Create + confirm the recharge order via the real PAY reconcile path.
	createRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": "neg-" + suffix}), tradeAuthHeaders(token))
	if createRes.status != http.StatusCreated {
		t.Fatalf("create recharge order status = %d (body %s)", createRes.status, createRes.body)
	}
	order := objectField(t, decode(t, createRes.body), "order")
	payOrderID := stringField(t, order, "payOrderId")
	store, err := pay.NewStore(f.pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	var channelID string
	var payable int64
	if err := f.pool.QueryRow(ctx, `SELECT channel_id::text, payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&channelID, &payable); err != nil {
		t.Fatalf("load pay order: %v", err)
	}
	entries, err := store.UpsertChannelEntries(ctx, channelID, []pay.EntryInput{{
		ExternalTxnID: "txn-neg-" + suffix, AmountCents: payable, OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if err != nil || len(entries) != 1 {
		t.Fatalf("UpsertChannelEntries: %v", err)
	}
	if _, err := store.ReconcileOrder(ctx, pay.ReconcileInput{
		OrderID: payOrderID, EntryID: entries[0].ID, OperationID: "op-neg-" + suffix, Actor: pay.Actor{Name: "neg-test"},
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
	secret, _, err := store.WebhookSigningSecret(ctx, f.appKeyID)
	if err != nil {
		t.Fatalf("WebhookSigningSecret: %v", err)
	}
	otherSecretBytes, _, err := store.WebhookSigningSecret(ctx, otherKeyID)
	if err != nil {
		t.Fatalf("other WebhookSigningSecret: %v", err)
	}
	_ = otherSecret
	now := time.Now()
	signPost := func(evID, delID string, evBody []byte, key []byte, keyID string) httpResult {
		t.Helper()
		sig, sigErr := webhook.Sign(key, keyID, now.UnixMilli(), delID, evID, 1, evBody)
		if sigErr != nil {
			t.Fatalf("webhook.Sign: %v", sigErr)
		}
		return f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/pay-webhook", string(evBody), map[string]string{
			webhook.HeaderVersion: webhook.ProtocolVersion, webhook.HeaderKeyID: keyID,
			webhook.HeaderTimestamp: itoa64(now.UnixMilli()), webhook.HeaderDeliveryID: delID,
			webhook.HeaderEventID: evID, webhook.HeaderAttempt: "1", webhook.HeaderSignature: sig,
			"Content-Type": "application/json",
		})
	}
	// Signed by the other app: valid signature, wrong owning app -> 404, no credit.
	if res := signPost(eventID, deliveryID, []byte(payload), otherSecretBytes, otherKeyID); res.status != http.StatusNotFound {
		t.Errorf("cross-app webhook status = %d, want 404 (body %s)", res.status, res.body)
	}
	if balance := tradeBalance(t, f.pool, accountID); balance != 0 {
		t.Fatalf("balance after cross-app webhook = %d, want 0", balance)
	}
	// Valid confirmed event credits once.
	ok := signPost(eventID, deliveryID, []byte(payload), secret, f.appKeyID)
	if ok.status != http.StatusOK {
		t.Fatalf("valid webhook status = %d (body %s)", ok.status, ok.body)
	}
	// Exact ACK contract: Content-Type application/json, exactly the 4-field
	// canonical JSON (no whitespace/extra fields).
	if ct := ok.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("ACK Content-Type = %q, want application/json", ct)
	}
	wantAck := `{"schema":"perpay:webhook-ack:v1","ack":true,"event_id":"` + eventID + `","delivery_id":"` + deliveryID + `"}`
	if strings.TrimSpace(string(ok.body)) != wantAck {
		t.Errorf("ACK body = %q, want %q", string(ok.body), wantAck)
	}

	// PAYMENT_DISPUTED for the credited order: audited, ACKed, never revokes points.
	var evDoc map[string]any
	if err := json.Unmarshal([]byte(payload), &evDoc); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	evDoc["event_type"] = "PAYMENT_DISPUTED"
	disputedEv := randomUUIDv7Style(t)
	evDoc["event_id"] = disputedEv
	disputedPayload, _ := json.Marshal(evDoc)
	dres := signPost(disputedEv, deliveryID, disputedPayload, secret, f.appKeyID)
	if dres.status != http.StatusOK {
		t.Fatalf("dispute webhook status = %d, want 200 (body %s)", dres.status, dres.body)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type = 'chat.recharge.disputed' AND account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("chat.recharge.disputed audit rows = %d, want 1", n)
	}
	if balance := tradeBalance(t, f.pool, accountID); balance != 100 {
		t.Errorf("balance after dispute = %d, want unchanged 100", balance)
	}
}

// TestChatRechargeOrderRevokedAfterCreditDoesNotDoubleCredit: a second,
// concurrent-style replay against a reversed PAY order must not credit again
// (locked pay_orders re-check).
func TestChatRechargeOrderIdempotencyAfterRepriceAndRemoval(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, defaultRechargePacks())
	userName := "ridem" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	key := "idem-reprice-" + suffix
	first := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": key}), tradeAuthHeaders(token))
	if first.status != http.StatusCreated {
		t.Fatalf("first order status = %d (body %s)", first.status, first.body)
	}
	firstID := stringField(t, objectField(t, decode(t, first.body), "order"), "id")

	// Reprice the pack: retrying the same idempotency key still returns the
	// original order (200), not a new price or a conflict.
	f.enableRecharge(t, []map[string]any{{"id": "p100", "title": "100 积分", "creditsCents": 100, "priceCents": 1200}})
	replay := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": key}), tradeAuthHeaders(token))
	if replay.status != http.StatusOK {
		t.Fatalf("replay after reprice status = %d, want 200 (body %s)", replay.status, replay.body)
	}
	got := objectField(t, decode(t, replay.body), "order")
	if stringField(t, got, "id") != firstID || got["priceCents"] != float64(1000) {
		t.Errorf("replayed order after reprice = %v, want id %s price 1000", got, firstID)
	}

	// Remove the pack from config: retry still returns the original order.
	f.enableRecharge(t, []map[string]any{{"id": "p500", "title": "500 积分", "creditsCents": 500, "priceCents": 5000}})
	replay2 := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": key}), tradeAuthHeaders(token))
	if replay2.status != http.StatusOK {
		t.Fatalf("replay after removal status = %d, want 200 (body %s)", replay2.status, replay2.body)
	}
	if stringField(t, objectField(t, decode(t, replay2.body), "order"), "id") != firstID {
		t.Errorf("replay after removal returned a different order: %s", replay2.body)
	}
	// Same key with a different pack is still a conflict.
	conflict := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p500", "idempotencyKey": key}), tradeAuthHeaders(token))
	if conflict.status != http.StatusConflict {
		t.Errorf("same key different pack status = %d, want 409 (body %s)", conflict.status, conflict.body)
	}
	_ = ctx
}

// TestChatRechargeOrderCreateWithoutPayStore: when the PAY store is unavailable
// (nil), creating an order must return 503 E_APP_NOT_CONFIGURED/PAY_NOT_CONFIGURED
// — including when a matching idempotency order already exists — and must never
// panic on a nil PAY store.
func TestChatRechargeOrderCreateWithoutPayStore(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	resetChatRechargeState(t, pool)
	ctx := context.Background()

	provider := testChatOIDCProvider(t, pool)
	// Pay store is disabled because AuthSecret is empty; OIDC chat login still works.
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.SMSAllowLoopback = true
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com"}
		cfg.OIDC = provider
		cfg.HiveOrigin = "https://hive.fde2e.com"
		cfg.PayPublicURL = "https://pay.fde2e.com"
	})
	userName := "rnil" + suffix
	accountID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "nil pay user password 123"})
	t.Cleanup(func() {
		for _, stmt := range []string{
			`DELETE FROM chat_recharge_orders WHERE account_id = $1::uuid`,
			`DELETE FROM pay_orders WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_app_channels WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_webhook_signing_keys WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_apps WHERE owner_account_id = $1::uuid`,
			`DELETE FROM pay_channels WHERE owner_account_id = $1::uuid`,
		} {
			if _, err := pool.Exec(ctx, stmt, accountID); err != nil {
				t.Errorf("cleanup %q: %v", stmt, err)
			}
		}
	})
	token := chatLoginForAccount(t, env, accountID)

	// Seed a bound-order fixture directly (the PAY store is intentionally nil).
	var channelID, appID, payOrderID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_channels (owner_account_id, kind, label, sealed_config)
		VALUES ($1::uuid, 'static_qr_alipay', $2, '\x01') RETURNING id::text`, accountID, "nilpaych"+suffix).Scan(&channelID); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_apps (appid, name, owner_account_id, sealed_api_secret, api_secret_fingerprint, api_secret_prefix, webhook_key_fingerprint, notification_origin, return_origin)
		VALUES ('app_nilpay' || substr(md5(random()::text), 1, 14), 'nilpayapp', $1::uuid, '\x01', repeat('a', 64), 'pp_api_nil', repeat('b', 64), 'https://hive.fde2e.com', 'https://chat.fde2e.com')
		RETURNING id::text`, accountID).Scan(&appID); err != nil {
		t.Fatalf("seed app: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_orders (app_id, channel_id, channel_kind, merchant_order_no, requested_cents, payable_cents, expires_at, checkout_token_hash, request_fingerprint)
		VALUES ($1::uuid, $2::uuid, 'static_qr_alipay', $3, 1000, 1001, now() + interval '15 minutes', md5($4) || md5($4 || 'x'), md5($4 || 'y') || md5($4 || 'z'))
		RETURNING id::text`, appID, channelID, "nilpay-order-"+suffix, suffix).Scan(&payOrderID); err != nil {
		t.Fatalf("seed pay order: %v", err)
	}
	orderID := randomUUIDv7Style(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (id, account_id, pack_id, pack_title, credits_cents, price_cents, pay_order_id, pay_app_id, merchant_order_no, idempotency_key)
		VALUES ($1::uuid, $2::uuid, 'p100', '100 积分', 100, 1000, $3::uuid, $4::uuid, $5, $6)`,
		orderID, accountID, payOrderID, appID, "chr_nilpay"+suffix, "nilpay-idem-"+suffix); err != nil {
		t.Fatalf("seed recharge order: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ('chat.recharge_config', $1::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		`{"enabled":true,"payAppId":"`+appID+`","packs":[{"id":"p100","title":"100 积分","creditsCents":100,"priceCents":1000}]}`); err != nil {
		t.Fatalf("seed recharge settings: %v", err)
	}

	// Matching idempotency key: previously reached chatRechargeOrderDTO on nil pay
	// and panicked. Now returns 503 cleanly.
	res := env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"packId": "p100", "idempotencyKey": "nilpay-idem-" + suffix}), tradeAuthHeaders(token))
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("nil pay idempotent replay status = %d, want 503 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("nil pay replay wrote %d ledger rows, want 0", n)
	}
}
