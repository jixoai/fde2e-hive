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
		for _, table := range []string{"chat_recharge_orders", "points_ledger"} {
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
	channelID string
}

// newRechargeFixture seeds an admin, a PAY app bound to a fresh channel, and
// a fake Magpie service.
func newRechargeFixture(t *testing.T, suffix string) *rechargeFixture {
	t.Helper()
	pool := requireDatabase(t)
	resetChatRechargeState(t, pool)
	resetMagpieTables(t, pool)
	resetPointsLedgerTable(t, pool)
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
	return &rechargeFixture{pool: pool, env: env, adminEnv: adminEnv, adminName: adminName, fake: fake, appID: appID, appKeyID: keyID, channelID: chID}
}

func (f *rechargeFixture) putRechargeConfig(t *testing.T, body map[string]any) httpResult {
	t.Helper()
	return f.adminEnv.do(t, http.MethodPut, "/api/apps/chat/recharge-config", mustJSON(t, body), nil)
}

func (f *rechargeFixture) enableRecharge(t *testing.T, _ []map[string]any) {
	t.Helper()
	res := f.putRechargeConfig(t, map[string]any{
		"enabled": true, "payAppId": f.appID,
	})
	if res.status != http.StatusOK {
		t.Fatalf("enable recharge status = %d (body %s)", res.status, res.body)
	}
}

// setAmountQRCodes replaces the channel's unified per-amount QR library
// through the real admin channel update API.
func (f *rechargeFixture) setAmountQRCodes(t *testing.T, codes map[string]string) {
	t.Helper()
	res := f.adminEnv.do(t, http.MethodPut, "/api/pay/channels/"+f.channelID, mustJSON(t, map[string]any{
		"config": map[string]any{"amountQrCodes": codes},
	}), nil)
	if res.status != http.StatusOK {
		t.Fatalf("update channel amountQrCodes status = %d (body %s)", res.status, res.body)
	}
}

// createProduct creates one listed product on the fixture's PAY app via the
// admin API and returns its id.
func (f *rechargeFixture) createProduct(t *testing.T, name string, priceCents int64, creditsCents int, category string) string {
	t.Helper()
	body := map[string]any{
		"appId": f.appID, "category": category, "name": name,
		"priceCents": priceCents, "status": "listed",
	}
	if creditsCents > 0 {
		body["creditsCents"] = creditsCents
	}
	res := f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, body), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create product status = %d (body %s)", res.status, res.body)
	}
	return stringField(t, objectField(t, decode(t, res.body), "product"), "id")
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

	// Defaults: disabled, empty payAppId, no packs field.
	got := assertStatus(t, f.adminEnv.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil), http.StatusOK)
	if got["enabled"] != false || got["payAppId"] != "" {
		t.Errorf("default recharge config = %v", got)
	}
	if _, hasPacks := got["packs"]; hasPacks {
		t.Errorf("recharge config must not carry packs any more: %v", got)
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
	// Unknown fields (e.g. the removed packs array) are rejected by the schema.
	if res := f.putRechargeConfig(t, map[string]any{"enabled": false, "packs": []map[string]any{}}); res.status != http.StatusBadRequest && res.status != http.StatusUnprocessableEntity {
		t.Errorf("unknown field packs status = %d, want 400/422 (body %s)", res.status, res.body)
	}
	expectBad("bad pay app id", map[string]any{"enabled": true, "payAppId": "not-a-uuid"})
	expectBad("enabled without app", map[string]any{"enabled": true, "payAppId": ""})
	expectBad("unknown app", map[string]any{"enabled": true, "payAppId": randomUUIDv7Style(t)})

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
	expectBad("app without notification origin", map[string]any{"enabled": true, "payAppId": noOriginApp})

	badOriginApp := newApp("bad-origin", map[string]any{"notificationOrigin": "https://notify.example.com", "returnOrigin": "https://chat.fde2e.com"})
	expectBad("app notification origin not hive host", map[string]any{"enabled": true, "payAppId": badOriginApp})

	noReturnApp := newApp("no-return", map[string]any{"notificationOrigin": "https://hive.fde2e.com"})
	expectBad("app without return origin", map[string]any{"enabled": true, "payAppId": noReturnApp})

	noChannelApp := newApp("no-channel", map[string]any{"notificationOrigin": "https://hive.fde2e.com", "returnOrigin": "https://chat.fde2e.com"})
	expectBad("app without enabled channel binding", map[string]any{"enabled": true, "payAppId": noChannelApp})

	// Pause the good app: rejected while paused, restored after.
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+f.appID, mustJSON(t, map[string]any{"status": "paused"}), nil), http.StatusOK)
	expectBad("paused app", map[string]any{"enabled": true, "payAppId": f.appID})
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+f.appID, mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)

	// Valid save persists and round-trips.
	saved := assertStatus(t, f.putRechargeConfig(t, map[string]any{
		"enabled": true, "payAppId": f.appID,
	}), http.StatusOK)
	if saved["enabled"] != true || saved["payAppId"] != f.appID || saved["updatedBy"] != f.adminName {
		t.Errorf("saved recharge config = %v", saved)
	}
	got = assertStatus(t, f.adminEnv.do(t, http.MethodGet, "/api/apps/chat/recharge-config", "", nil), http.StatusOK)
	if got["enabled"] != true || got["payAppId"] != f.appID {
		t.Errorf("reloaded recharge config = %v", got)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type = 'chat.recharge.config.update'`); n != 1 {
		t.Errorf("chat.recharge.config.update audit rows = %d, want 1", n)
	}
}

func TestChatProductsListAndPoolCounters(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	// Product creation before enabling recharge is fine (admin product API).
	prodID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	f.createProduct(t, "500 积分", 5000, 500, "chat-points")
	f.createProduct(t, "其它分类", 2000, 0, "gift")
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"990":  "https://qr.alipay.com/fkx0000000000000000001",
		"999":  "https://qr.alipay.com/fkx0000000000000000002",
		"1000": "https://qr.alipay.com/fkx0000000000000000003",
		"1005": "https://qr.alipay.com/fkx0000000000000000004",
		"1011": "https://qr.alipay.com/fkx0000000000000000005",
	})
	userName := "rcat" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	// Category list: chat-points (2), gift (1).
	catRes := f.env.doAnon(t, http.MethodGet, "/api/chat/products/categories", "", tradeAuthHeaders(token))
	cats := assertStatus(t, catRes, http.StatusOK)["categories"].([]any)
	found := map[string]float64{}
	for _, raw := range cats {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("category item is not an object: %v", raw)
		}
		found[stringField(t, item, "category")] = item["count"].(float64)
	}
	if found["chat-points"] != 2 || found["gift"] != 1 {
		t.Fatalf("categories = %v", found)
	}
	// Missing category -> 400.
	if res := f.env.doAnon(t, http.MethodGet, "/api/chat/products", "", tradeAuthHeaders(token)); res.status != http.StatusUnprocessableEntity || !strings.Contains(string(res.body), "E_VALIDATION") {
		t.Errorf("missing category status = %d (body %s), want 422 E_VALIDATION", res.status, res.body)
	}
	// List by category: only chat-points products, pool counters filtered by ±0.10.
	list := assertStatus(t, f.env.doAnon(t, http.MethodGet, "/api/chat/products?category=chat-points&limit=10", "", tradeAuthHeaders(token)), http.StatusOK)
	items, _ := list["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("chat-points items = %d, want 2 (body %v)", len(items), list)
	}
	var target map[string]any
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("product item is not an object: %v", raw)
		}
		if stringField(t, item, "id") == prodID {
			target = item
		}
	}
	if target == nil {
		t.Fatalf("created product missing from list")
	}
	if target["qrPoolCount"] != float64(4) || target["qrPoolAvailable"] != float64(4) {
		t.Errorf("pool counters = %v/%v, want 4/4 (1011 out of range)", target["qrPoolCount"], target["qrPoolAvailable"])
	}
	if target["minPayableCents"] != float64(990) || target["maxPayableCents"] != float64(1010) {
		t.Errorf("payable range = %v..%v", target["minPayableCents"], target["maxPayableCents"])
	}
	if target["priceCents"] != float64(1000) || target["creditsCents"] != float64(100) && target["creditsCents"] != 100.0 {
		t.Errorf("product price/credits = %v/%v", target["priceCents"], target["creditsCents"])
	}
	// Pagination slices one item per page.
	page := assertStatus(t, f.env.doAnon(t, http.MethodGet, "/api/chat/products?category=chat-points&limit=1&offset=1", "", tradeAuthHeaders(token)), http.StatusOK)
	if items, _ := page["items"].([]any); len(items) != 1 {
		t.Errorf("paged items = %d, want 1", len(items))
	}
	// Anonymous rejected; disabled recharge -> 503.
	if res := f.env.doAnon(t, http.MethodGet, "/api/chat/products/categories", "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous products status = %d, want 401", res.status)
	}
	assertStatus(t, f.putRechargeConfig(t, map[string]any{"enabled": false, "payAppId": ""}), http.StatusOK)
	if res := f.env.doAnon(t, http.MethodGet, "/api/chat/products/categories", "", tradeAuthHeaders(token)); res.status != http.StatusServiceUnavailable {
		t.Errorf("disabled products status = %d, want 503 (body %s)", res.status, res.body)
	}
}

func TestPayProductsAPI(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.setAmountQRCodes(t, map[string]string{
		"990":  "https://qr.alipay.com/fkx0000000000000000010",
		"999":  "https://qr.alipay.com/fkx0000000000000000011",
		"1000": "https://qr.alipay.com/fkx0000000000000000012",
		"1005": "https://qr.alipay.com/fkx0000000000000000013",
		"1011": "https://qr.alipay.com/fkx0000000000000000014",
	})
	// Create product via API.
	created := assertStatus(t, f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "100 积分", "description": "100 积分包",
		"thumbnailUrl": "https://cdn.example.com/thumb.png",
		"priceCents":   1000, "creditsCents": 100, "status": "listed", "sortOrder": 5,
	}), nil), http.StatusCreated)
	product := objectField(t, created, "product")
	prodID := stringField(t, product, "id")
	if product["qrPoolCount"] != float64(4) || product["qrPoolAvailable"] != float64(4) {
		t.Errorf("created pool = %v/%v, want 4/4", product["qrPoolCount"], product["qrPoolAvailable"])
	}
	// A payload carrying a qrPool field is rejected (unknown property).
	bad := f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "带池字段", "priceCents": 1000, "qrPool": []string{"x"},
	}), nil)
	if bad.status != http.StatusUnprocessableEntity && bad.status != http.StatusBadRequest {
		t.Errorf("qrPool field accepted: status = %d (body %s)", bad.status, bad.body)
	}
	// Duplicate (app, category, name) -> 409.
	dup := f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "100 积分", "priceCents": 1000, "creditsCents": 100,
	}), nil)
	if dup.status != http.StatusConflict {
		t.Errorf("duplicate product status = %d, want 409 (body %s)", dup.status, dup.body)
	}
	// Invalid price -> pay_invalid (422 domain validation).
	if res := f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "太便宜", "priceCents": 5, "creditsCents": 5,
	}), nil); res.status != http.StatusUnprocessableEntity && res.status != http.StatusBadRequest {
		t.Errorf("price too low status = %d, want 422/400 (body %s)", res.status, res.body)
	}
	// chat-points products require creditsCents (recharge order state machine).
	if res := f.adminEnv.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "无积分", "priceCents": 1000,
	}), nil); res.status != http.StatusUnprocessableEntity && res.status != http.StatusBadRequest {
		t.Errorf("chat-points without credits status = %d, want 422/400 (body %s)", res.status, res.body)
	}
	// Update price/status/name.
	updated := assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/products/"+prodID, mustJSON(t, map[string]any{
		"priceCents": 1005, "status": "unlisted", "name": "改名积分",
	}), nil), http.StatusOK)
	up := objectField(t, updated, "product")
	if up["priceCents"] != float64(1005) || up["status"] != "unlisted" || up["name"] != "改名积分" {
		t.Errorf("updated product = %v", up)
	}
	// Update price 1005 -> pool covers 995..1015: 999,1000,1005,1011 (990 out) = 4.
	if up["qrPoolCount"] != float64(4) {
		t.Errorf("updated pool count = %v, want 4 (1011 now in range)", up["qrPoolCount"])
	}
	// List filter by app + category + status.
	list := assertStatus(t, f.adminEnv.do(t, http.MethodGet, "/api/pay/products?appId="+f.appID+"&category=chat-points&status=unlisted", "", nil), http.StatusOK)
	if items, _ := list["items"].([]any); len(items) != 1 {
		t.Errorf("filtered list = %d items, want 1", len(items))
	}
	// Non-capability account cannot list or write.
	plainName := "rplain" + suffix
	seedAccount(t, f.pool, accountSeed{Username: plainName, Password: "recharge user password 123"})
	_ = loginOK(t, f.env, plainName, "recharge user password 123")
	if res := f.env.do(t, http.MethodGet, "/api/pay/products", "", nil); res.status != http.StatusForbidden {
		t.Errorf("plain list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := f.env.do(t, http.MethodPost, "/api/pay/products", mustJSON(t, map[string]any{
		"appId": f.appID, "category": "chat-points", "name": "越权", "priceCents": 1000,
	}), nil); res.status != http.StatusForbidden {
		t.Errorf("plain create status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Audit rows written.
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type IN ('pay.product.created','pay.product.updated')`); n != 2 {
		t.Errorf("product audit rows = %d, want 2", n)
	}
	// Delete unreferenced product works; deleting a product referenced by a
	// recharge order returns 409 (unlist instead).
	otherID := f.createProduct(t, "删品", 2000, 200, "chat-points")
	if res := f.adminEnv.do(t, http.MethodDelete, "/api/pay/products/"+otherID, "", nil); res.status != http.StatusOK {
		t.Errorf("delete product status = %d (body %s)", res.status, res.body)
	}
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO chat_recharge_orders (id, account_id, product_id, product_name, product_category,
			credits_cents, price_cents, pay_app_id, status)
		SELECT gen_random_uuid(), a.id, $1::uuid, '引用商品', 'chat-points', 100, 1000, $2::uuid, 'cancelled'
		  FROM accounts a WHERE a.username LIKE 'radm%' LIMIT 1`, prodID, f.appID); err != nil {
		t.Fatalf("seed referencing recharge order: %v", err)
	}
	if res := f.adminEnv.do(t, http.MethodDelete, "/api/pay/products/"+prodID, "", nil); res.status != http.StatusConflict {
		t.Errorf("delete referenced product status = %d, want 409 (body %s)", res.status, res.body)
	}
}

func TestChatRechargeOrderAndWebhookCredit(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000021",
		"990":  "https://qr.alipay.com/fkx0000000000000000022",
		"1000": "https://qr.alipay.com/fkx0000000000000000023",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	userName := "rpay" + suffix
	accountID, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	// /api/chat/config exposes recharge enabled (no packs list any more).
	cfgRes := f.env.doAnon(t, http.MethodGet, "/api/chat/config", "", tradeAuthHeaders(token))
	if cfgRes.status != http.StatusOK {
		t.Fatalf("chat config status = %d (body %s)", cfgRes.status, cfgRes.body)
	}
	cfgBody := decode(t, cfgRes.body)
	rechargeCfg, _ := cfgBody["config"].(map[string]any)["recharge"].(map[string]any)
	if rechargeCfg["enabled"] != true {
		t.Errorf("chat config recharge = %v", rechargeCfg)
	}
	if _, hasPacks := rechargeCfg["packs"]; hasPacks {
		t.Errorf("chat config recharge must not carry packs: %v", rechargeCfg)
	}

	// Anonymous order creation is rejected by chat session gate.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous recharge order status = %d, want 401", res.status)
	}
	// Unknown product -> 404.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": randomUUIDv7Style(t)}), tradeAuthHeaders(token)); res.status != http.StatusNotFound {
		t.Fatalf("unknown product status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Create a recharge order (with idempotency key): negative tail -1 first (lucky red packet).
	createBody := mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": "idem-" + suffix})
	res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", createBody, tradeAuthHeaders(token))
	if res.status != http.StatusCreated {
		t.Fatalf("create recharge order status = %d (body %s)", res.status, res.body)
	}
	order := objectField(t, decode(t, res.body), "order")
	orderID := stringField(t, order, "id")
	payOrderID := stringField(t, order, "payOrderId")
	checkoutURL := stringField(t, order, "checkoutUrl")
	if !strings.HasPrefix(checkoutURL, "https://pay.fde2e.com/checkout/") {
		t.Errorf("checkoutUrl = %q", checkoutURL)
	}
	if order["status"] != "pending" || order["creditsCents"] != float64(100) || order["priceCents"] != float64(1000) {
		t.Errorf("recharge order = %v", order)
	}
	if order["payableCents"] != float64(999) || order["tailCents"] != float64(-1) {
		t.Errorf("locked amount = payable %v tail %v, want 999/-1 (lucky red packet)", order["payableCents"], order["tailCents"])
	}

	// The PAY order carries the hive webhook target, chat return target and
	// the locked negative-tail payable.
	var notifyURL, returnURL pgtype.Text
	var requested, payable int64
	if err := f.pool.QueryRow(ctx,
		`SELECT notify_url, return_url, requested_cents, payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&notifyURL, &returnURL, &requested, &payable); err != nil {
		t.Fatalf("load pay order: %v", err)
	}
	if notifyURL.String != "https://hive.fde2e.com/api/chat/recharge/pay-webhook" {
		t.Errorf("pay order notify_url = %q", notifyURL.String)
	}
	if returnURL.String != "https://chat.fde2e.com/?recharge=return" {
		t.Errorf("pay order return_url = %q", returnURL.String)
	}
	if requested != 1000 || payable != 999 {
		t.Errorf("pay order requested/payable = %d/%d, want 1000/999", requested, payable)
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

	// A second order while one is in progress -> 409 with details.activeOrder.
	conflict := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(token))
	if conflict.status != http.StatusConflict {
		t.Fatalf("second active order status = %d, want 409 (body %s)", conflict.status, conflict.body)
	}
	conflictBody := decode(t, conflict.body)
	details, _ := conflictBody["details"].(map[string]any)
	activeOrder, _ := details["activeOrder"].(map[string]any)
	if stringField(t, activeOrder, "id") != orderID {
		t.Errorf("409 details.activeOrder = %v, want id %s", details, orderID)
	}

	// Confirm the PAY order through the real reconcile path (entry match) so
	// the PAY order state the webhook handler re-checks is authoritative.
	store, err := pay.NewStore(f.pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	var lockedAmount int64
	if err := f.pool.QueryRow(ctx, `SELECT payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&lockedAmount); err != nil {
		t.Fatalf("load pay order payable: %v", err)
	}
	entries, entryErr := store.UpsertChannelEntries(ctx, f.channelID, []pay.EntryInput{{
		ExternalTxnID: "txn-recharge-" + suffix, AmountCents: lockedAmount,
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
	tamperedDoc := cloneJSONMap(eventDoc)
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
	// Magpie gateway limit was derived as balance+used (100+0=1.00) and left on.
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
	// Unknown order -> 503 retryable.
	otherDoc := cloneJSONMap(eventDoc)
	otherDoc["order_id"] = randomUUIDv7Style(t)
	otherEv := randomUUIDv7Style(t)
	otherDoc["event_id"] = otherEv
	otherBody, _ := json.Marshal(otherDoc)
	if res := signAndPost(otherEv, deliveryID, otherBody, secret, f.appKeyID); res.status != http.StatusServiceUnavailable {
		t.Errorf("unknown order webhook status = %d, want 503 (body %s)", res.status, res.body)
	}
}

func cloneJSONMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// TestChatRechargeWebhookCrossAppAndDispute covers negative paths that must not
// credit: a webhook signed by another app's key for a recharge order owned by a
// different app, and a PAYMENT_DISPUTED notice (audited, never credits/revokes).
func TestChatRechargeWebhookCrossAppAndDispute(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000031"})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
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
	var otherKeyID string
	if err := f.pool.QueryRow(ctx, `
		SELECT key_id::text FROM pay_webhook_signing_keys WHERE app_id = $1::uuid AND status = 'active'`, otherAppID).Scan(&otherKeyID); err != nil {
		t.Fatalf("lookup other app key id: %v", err)
	}
	// Create + confirm the recharge order via the real PAY reconcile path.
	createRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": "neg-" + suffix}), tradeAuthHeaders(token))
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
	var payable int64
	if err := f.pool.QueryRow(ctx, `SELECT payable_cents FROM pay_orders WHERE id = $1::uuid`, payOrderID).Scan(&payable); err != nil {
		t.Fatalf("load pay order: %v", err)
	}
	entries, err := store.UpsertChannelEntries(ctx, f.channelID, []pay.EntryInput{{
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

// TestChatRechargeOrderIdempotencyAfterRepriceAndRemoval: same idempotency key
// returns the original order even after the product is repriced or removed;
// a different product under the same key conflicts.
func TestChatRechargeOrderIdempotencyAfterRepriceAndRemoval(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000041"})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	otherProduct := f.createProduct(t, "500 积分", 5000, 500, "chat-points")
	userName := "ridem" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	key := "idem-reprice-" + suffix
	first := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": key}), tradeAuthHeaders(token))
	if first.status != http.StatusCreated {
		t.Fatalf("first order status = %d (body %s)", first.status, first.body)
	}
	firstID := stringField(t, objectField(t, decode(t, first.body), "order"), "id")

	// Reprice the product: retrying the same idempotency key still returns the
	// original order (200), not a new price or a conflict.
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/products/"+productID, mustJSON(t, map[string]any{
		"priceCents": 1200,
	}), nil), http.StatusOK)
	replay := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": key}), tradeAuthHeaders(token))
	if replay.status != http.StatusOK {
		t.Fatalf("replay after reprice status = %d, want 200 (body %s)", replay.status, replay.body)
	}
	got := objectField(t, decode(t, replay.body), "order")
	if stringField(t, got, "id") != firstID || got["priceCents"] != float64(1000) {
		t.Errorf("replayed order after reprice = %v, want id %s price 1000", got, firstID)
	}
	// Unlist the product: retry still returns the original order.
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/products/"+productID, mustJSON(t, map[string]any{
		"status": "unlisted",
	}), nil), http.StatusOK)
	replay2 := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": key}), tradeAuthHeaders(token))
	if replay2.status != http.StatusOK {
		t.Fatalf("replay after unlist status = %d, want 200 (body %s)", replay2.status, replay2.body)
	}
	if stringField(t, objectField(t, decode(t, replay2.body), "order"), "id") != firstID {
		t.Errorf("replay after unlist returned a different order: %s", replay2.body)
	}
	// Same key with a different product is a conflict.
	conflict := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": otherProduct, "idempotencyKey": key, "replace": true}), tradeAuthHeaders(token))
	// Note: replace cancels the active order first; the idempotent lookup
	// happens first and sees a different product under the same key -> 409.
	if conflict.status != http.StatusConflict {
		t.Errorf("same key different product status = %d, want 409 (body %s)", conflict.status, conflict.body)
	}
}

// TestChatRechargeOrderCreateWithoutPayStore: when the PAY store is unavailable
// (nil), creating an order must return 503 and must never panic.
func TestChatRechargeOrderCreateWithoutPayStore(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	resetChatRechargeState(t, pool)
	ctx := context.Background()

	provider := testChatOIDCProvider(t, pool)
	// Pay store is disabled because AuthSecret is empty; OIDC chat login still works.
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = "" // newTestEnv defaults a secret; this test needs the PAY store disabled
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
			`DELETE FROM pay_products WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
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

	var channelID, appID string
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
	if _, err := pool.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ('chat.recharge_config', $1::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		`{"enabled":true,"payAppId":"`+appID+`"}`); err != nil {
		t.Fatalf("seed recharge settings: %v", err)
	}

	// The PAY store is nil -> 503 before any product lookup reaches the store.
	res := env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": randomUUIDv7Style(t), "idempotencyKey": "nilpay-idem-" + suffix}), tradeAuthHeaders(token))
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("nil pay recharge order status = %d, want 503 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM chat_recharge_orders WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("nil pay recharge wrote %d orders, want 0", n)
	}
}

func (f *rechargeFixture) orderStatusByID(t *testing.T, orderID string) string {
	t.Helper()
	var status string
	if err := f.pool.QueryRow(context.Background(), `SELECT status FROM chat_recharge_orders WHERE id = $1::uuid`, orderID).Scan(&status); err != nil {
		t.Fatalf("load recharge order status %s: %v", orderID, err)
	}
	return status
}
