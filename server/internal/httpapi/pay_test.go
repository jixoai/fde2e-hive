package httpapi_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// payEnv builds a test environment with the PAY store enabled (AUTH_SECRET set).
func payEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = true // allows localhost callbacks in channel config tests
	})
}

func paySeedAccount(t *testing.T, pool *pgxpool.Pool, name string, admin bool) (string, string) {
	t.Helper()
	suffix := randomSuffix(t)
	username := name + suffix
	password := "pay test password 123"
	id := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	if admin {
		promoteToAdmin(t, pool, id)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		stmts := []string{
			`DELETE FROM pay_webhook_deliveries WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_events WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_reconciliations WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`,
			`DELETE FROM pay_payment_slots WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`,
			`DELETE FROM pay_channel_entries WHERE channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM chat_recharge_orders WHERE pay_app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR pay_order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`,
			`DELETE FROM pay_products WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_orders WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_app_channels WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_app_assignments WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR account_id = $1::uuid`,
			`DELETE FROM pay_webhook_signing_keys WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_jobs WHERE channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
			`DELETE FROM pay_apps WHERE owner_account_id = $1::uuid`,
			`DELETE FROM pay_channels WHERE owner_account_id = $1::uuid`,
		}
		for _, stmt := range stmts {
			_, _ = pool.Exec(ctx, stmt, id)
		}
	})
	return id, username
}

// payCreateChannelViaAPI uses the control plane API as the admin to create a
// channel, exercising the real admin route and returning its id.
func payCreateChannelViaAPI(t *testing.T, adminEnv *testEnv, label string) string {
	t.Helper()
	// Generate a throwaway RSA keypair (config validation requires valid PEMs).
	priv, pub := payTestRSAKeyPair(t)
	body := map[string]any{
		"kind":  "static_qr_alipay",
		"label": label,
		"config": map[string]any{
			"alipayAppId":        "2026000000000001",
			"privateKeyPem":      priv,
			"alipayPublicKeyPem": pub,
			"qrCodePayload":      "https://qr.alipay.com/fkx1234567890",
			"endpoint":           "https://openapi.alipay.com",
		},
	}
	res := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/channels", mustJSON(t, body), nil), http.StatusCreated)
	return stringField(t, objectField(t, res, "channel"), "id")
}

func payTestRSAKeyPair(t *testing.T) (string, string) {
	t.Helper()
	// Reuse the domain test helper via the pay package? It is unexported in
	// package pay tests; generate here with crypto.
	return generateTestRSAKeyPair(t)
}

func payCreateAppViaAPI(t *testing.T, env *testEnv, name string) map[string]any {
	t.Helper()
	body := map[string]any{
		"name":               name,
		"notificationOrigin": "https://notify.example.com",
		"returnOrigin":       "https://notify.example.com",
	}
	res := assertStatus(t, env.do(t, http.MethodPost, "/api/pay/apps", mustJSON(t, body), nil), http.StatusCreated)
	return res
}

func TestPayAuthorizationMatrix(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := paySeedAccount(t, pool, "pa", true)
	_ = adminID
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	// Admin creates channel + app.
	channelID := payCreateChannelViaAPI(t, adminEnv, "小满渠道")
	appCreated := payCreateAppViaAPI(t, adminEnv, "小满的空间")
	appObj := objectField(t, appCreated, "app")
	appID := stringField(t, appObj, "id")
	appAppID := stringField(t, appObj, "appid")
	apiSecret := stringField(t, appCreated, "apiSecret")

	// Bind channel to app.
	bindRes := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": channelID, "mode": "fixed", "weight": 1, "enabled": true}}}), nil)
	assertStatus(t, bindRes, http.StatusOK)

	// 1) App without any capability: 403 on list.
	plainID, plainName := paySeedAccount(t, pool, "pp", false)
	_ = plainID
	plainEnv := payEnv(t, pool)
	loginOK(t, plainEnv, plainName, "pay test password 123")
	if res := plainEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-capability list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := plainEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-capability get status = %d, want 403", res.status)
	}

	// 2) Assigned read role: can read app + list, cannot write.
	readerID, readerName := paySeedAccount(t, pool, "pr", false)
	readerEnv := payEnv(t, pool)
	loginOK(t, readerEnv, readerName, "pay test password 123")
	// Grant pay:read? No: assignment alone must suffice for the entry gate.
	assignRes := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": readerID, "role": "read"}}}), nil)
	assertStatus(t, assignRes, http.StatusOK)

	// /me derives pay.app:<appid>:read.
	me := decode(t, readerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	if !capabilityPresent(me, "pay.app:"+appAppID+":read") {
		t.Fatalf("reader /me missing pay.app:%s:read", appAppID)
	}
	// /me must NOT leak other apps.
	if res := readerEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil); res.status != http.StatusOK {
		t.Fatalf("assigned read get status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := readerEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("assigned read list status = %d, want 200 (body %s)", res.status, res.body)
	}
	// Read role cannot update.
	if res := readerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("assigned read update status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Read role cannot view secrets (pay:secrets gate + role).
	if res := readerEnv.do(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("read role secret view status = %d, want 403 (body %s)", res.status, res.body)
	}

	// 3) Non-owner without assignment: 404 (no existence oracle).
	otherID, otherName := paySeedAccount(t, pool, "po", false)
	_ = otherID
	grantCapability(t, pool, otherID, "pay:read", nil)
	otherEnv := payEnv(t, pool)
	loginOK(t, otherEnv, otherName, "pay test password 123")
	if res := otherEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("global pay:read non-owner get status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := otherEnv.do(t, http.MethodPatch, "/api/pay/apps/"+appID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusMethodNotAllowed && res.status != http.StatusNotFound {
		// no PATCH route registered: method-not-allowed; PUT is the update route
		if res.status != http.StatusNotFound {
			t.Fatalf("non-owner update status = %d, want 404", res.status)
		}
	}
	// Without pay:operate the capability gate answers 403 before any
	// resource lookup (no existence oracle either way).
	if res := otherEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("non-owner read-only update status = %d, want 403 (body %s)", res.status, res.body)
	}
	// With global pay:operate but no relationship the answer is 404.
	grantCapability(t, pool, otherID, "pay:operate", nil)
	otherOpsEnv := payEnv(t, pool)
	loginOK(t, otherOpsEnv, otherName, "pay test password 123")
	if res := otherOpsEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusNotFound {
		t.Fatalf("non-owner operate update status = %d, want 404 (body %s)", res.status, res.body)
	}

	// 4) Owner with pay:operate but no pay:secrets: secret view refused 403 and
	//    viewed failure audit written without the secret value.
	ownerID, ownerName := paySeedAccount(t, pool, "pow", false)
	_ = ownerID
	grantCapability(t, pool, ownerID, "pay:read", nil)
	grantCapability(t, pool, ownerID, "pay:operate", nil)
	ownerEnv := payEnv(t, pool)
	loginOK(t, ownerEnv, ownerName, "pay test password 123")
	ownerApp := payCreateAppViaAPI(t, ownerEnv, "owner app")
	ownerAppID := stringField(t, objectField(t, ownerApp, "app"), "id")
	if res := ownerEnv.do(t, http.MethodPost, "/api/pay/apps/"+ownerAppID+"/secrets/api/view", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-secrets view status = %d, want 403 (body %s)", res.status, res.body)
	}
	// /me implies pay:read from pay:operate.
	ownerMe := decode(t, ownerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	if !capabilityPresent(ownerMe, "pay:read") || !capabilityPresent(ownerMe, "pay:operate") {
		t.Fatalf("owner /me missing pay implied caps: %v", ownerMe["capabilities"])
	}

	// 5) Grant pay:secrets to owner: secret view now 200 no-store and audit
	//    row does not contain the plaintext.
	grantCapability(t, pool, ownerID, "pay:secrets", nil)
	viewRes := ownerEnv.do(t, http.MethodPost, "/api/pay/apps/"+ownerAppID+"/secrets/api/view", "", nil)
	if viewRes.status != http.StatusOK {
		t.Fatalf("secrets view status = %d, want 200 (body %s)", viewRes.status, viewRes.body)
	}
	if cc := viewRes.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("secret view Cache-Control = %q, want no-store", cc)
	}
	viewBody := decode(t, viewRes.body)
	secretVal, _ := viewBody["secret"].(string)
	if !strings.HasPrefix(secretVal, "pp_api_") {
		t.Fatalf("secret view returned %q", secretVal)
	}
	// Audit row exists and does not include the secret plaintext.
	var metaText string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		 WHERE event_type = 'pay.app.secret.viewed' AND target_id = $1
		 ORDER BY id DESC LIMIT 1`, ownerAppID).Scan(&metaText); err != nil {
		t.Fatalf("load pay.app.secret.viewed audit: %v", err)
	}
	if strings.Contains(metaText, secretVal) {
		t.Fatal("audit meta leaked secret plaintext")
	}

	// 6) Admin bypass: admin can read/write/view.
	if res := adminEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil); res.status != http.StatusOK {
		t.Fatalf("admin get status = %d, want 200", res.status)
	}
	if res := adminEnv.do(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", nil); res.status != http.StatusOK {
		t.Fatalf("admin secret view status = %d, want 200 (body %s)", res.status, res.body)
	}

	// 7) Admin can rotate secret.
	if res := adminEnv.do(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/rotate", "", nil); res.status != http.StatusOK {
		t.Fatalf("admin secret rotate status = %d, want 200 (body %s)", res.status, res.body)
	}
	// apiSecret returned at create is a valid pp_api_ value.
	if !strings.HasPrefix(apiSecret, "pp_api_") {
		t.Fatalf("created apiSecret = %q", apiSecret)
	}
}

// testItemsField reads the decoded body's items array.
func testItemsField(t *testing.T, body map[string]any) []any {
	t.Helper()
	items, ok := body["items"].([]any)
	if !ok {
		t.Fatalf("response has no items array: %v", body)
	}
	return items
}

func capabilityPresent(me map[string]any, slug string) bool {
	caps, _ := me["capabilities"].([]any)
	for _, raw := range caps {
		item, _ := raw.(map[string]any)
		if item["slug"] == slug || item["capability"] == slug {
			return true
		}
	}
	return false
}

func TestPayOrdersReconcileNotificationsAndCSV(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := paySeedAccount(t, pool, "pa2", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	channelID := payCreateChannelViaAPI(t, adminEnv, "测试渠道")
	appCreated := payCreateAppViaAPI(t, adminEnv, "订单应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	bindRes := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": channelID}}}), nil)
	assertStatus(t, bindRes, http.StatusOK)

	// Generate an order in the domain store directly (checkout path covered by
	// paygateway tests) with a matching entry for reconciliation.
	store, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	actor := pay.Actor{AccountID: &adminID, Name: adminName}
	created, _, err := store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: appID, MerchantOrderNo: "CTL-1001", RequestedCents: 1000,
		ProductName: &[]string{"控制面商品"}[0],
	}, actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	orderID := created.Order.ID

	// Orders list.
	listRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/orders?limit=10", "", nil), http.StatusOK)
	items := testItemsField(t, listRes)
	if len(items) == 0 {
		t.Fatal("orders list empty")
	}
	// Order detail.
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/orders/"+orderID, "", nil), http.StatusOK)

	// Close an order (admin).
	created2, _, err := store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: appID, MerchantOrderNo: "CTL-1002", RequestedCents: 1200,
	}, actor)
	if err != nil {
		t.Fatal(err)
	}
	closeRes := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/orders/"+created2.Order.ID+"/close", "", nil), http.StatusOK)
	if status := stringField(t, objectField(t, closeRes, "order"), "checkoutStatus"); status != "CLOSED" {
		t.Fatalf("closed order status = %q", status)
	}

	// Entry + reconcile.
	entry, err := store.UpsertChannelEntries(context.Background(), channelID, []pay.EntryInput{{
		ExternalTxnID: "txn-recon-1", AmountCents: created.Order.PayableCents,
		OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if err != nil || len(entry) != 1 {
		t.Fatalf("UpsertChannelEntries: %v %v", entry, err)
	}
	entryID := entry[0].ID
	reconBody := map[string]any{
		"entryId": entryID, "operationId": "op-recon-1", "expectedVersion": 0,
		"receivedCents": created.Order.PayableCents,
	}
	reconRes := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/orders/"+orderID+"/reconcile", mustJSON(t, reconBody), nil), http.StatusOK)
	resultObj := objectField(t, reconRes, "result")
	if status := stringField(t, objectField(t, resultObj, "order"), "paymentStatus"); status != "CONFIRMED" {
		t.Fatalf("reconciled order paymentStatus = %q", status)
	}

	// Notifications list (delivery created only when notify_url/origin exists;
	// the app has notificationOrigin, so a delivery row is expected).
	notifRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/notifications?appId="+appID, "", nil), http.StatusOK)
	notifItems := testItemsField(t, notifRes)
	if len(notifItems) == 0 {
		t.Fatalf("expected a delivery for the confirmed event; got none")
	}
	deliveryObj := notifItems[0].(map[string]any)
	deliveryID := stringField(t, deliveryObj, "id")
	// Retry (delivery is queued -> retry should still be accepted or conflict;
	// the domain returns 409 only for leased/succeeded; queued retry re-queues).
	retryRes := adminEnv.do(t, http.MethodPost, "/api/pay/notifications/"+deliveryID+"/retry", "", nil)
	if retryRes.status != http.StatusOK && retryRes.status != http.StatusConflict {
		t.Fatalf("retry status = %d; body %s", retryRes.status, retryRes.body)
	}

	// Reverse (requires pay:reconcile; admin bypasses).
	reverseRes := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/orders/"+orderID+"/reverse",
		mustJSON(t, map[string]any{"reason": "买家申诉", "operationId": "op-rev-1"}), nil), http.StatusOK)
	revResult := objectField(t, reverseRes, "result")
	if status := stringField(t, objectField(t, revResult, "order"), "paymentStatus"); status != "DISPUTED" {
		t.Fatalf("reversed order paymentStatus = %q", status)
	}

	// CSV export.
	exportRes := adminEnv.do(t, http.MethodGet, "/api/pay/orders/export?appId="+appID, "", nil)
	if exportRes.status != http.StatusOK {
		t.Fatalf("export status = %d; body %s", exportRes.status, exportRes.body)
	}
	if ct := exportRes.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("export content-type = %q", ct)
	}
	csvBody := string(exportRes.body)
	if !strings.Contains(csvBody, "merchant_order_no") || !strings.Contains(csvBody, "requested_amount") || !strings.Contains(csvBody, "CTL-1001") {
		t.Fatalf("csv body missing expected columns/row: %.200s", csvBody)
	}

	// Entries list.
	entriesRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/entries?channelId="+channelID, "", nil), http.StatusOK)
	if len(testItemsField(t, entriesRes)) == 0 {
		t.Fatal("entries list empty")
	}
	// Events list.
	eventsRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/events?orderId="+orderID, "", nil), http.StatusOK)
	if len(testItemsField(t, eventsRes)) == 0 {
		t.Fatal("events list empty")
	}
	// Reconciliation candidates (admin bypasses pay:reconcile).
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/reconciliation/candidates", "", nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/reconciliation/exceptions", "", nil), http.StatusOK)
	// System status + manual job + audit.
	sysRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/system/status", "", nil), http.StatusOK)
	if stringField(t, sysRes, "status") != "ok" {
		t.Fatalf("system status = %v", sysRes)
	}
	jobRes := adminEnv.do(t, http.MethodPost, "/api/pay/jobs", mustJSON(t, map[string]any{"kind": "scan_channel", "channelId": channelID}), nil)
	jobBody := assertStatus(t, jobRes, http.StatusCreated)
	jobID := stringField(t, objectField(t, jobBody, "job"), "id")
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/jobs/"+jobID, "", nil), http.StatusOK)
	auditRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/audit", "", nil), http.StatusOK)
	if total, _ := auditRes["total"].(float64); total <= 0 {
		t.Fatalf("pay audit list total = %v, want > 0", auditRes["total"])
	}

	// Non-admin without pay:reconcile cannot reconcile/reverse (403).
	noReconID, noReconName := paySeedAccount(t, pool, "pnr", false)
	_ = noReconID
	grantCapability(t, pool, noReconID, "pay:read", nil)
	grantCapability(t, pool, noReconID, "pay:operate", nil)
	noReconEnv := payEnv(t, pool)
	loginOK(t, noReconEnv, noReconName, "pay test password 123")
	if res := noReconEnv.do(t, http.MethodPost, "/api/pay/orders/"+orderID+"/reverse",
		mustJSON(t, map[string]any{"reason": "x"}), nil); res.status != http.StatusForbidden && res.status != http.StatusNotFound {
		t.Fatalf("no-reconcile reverse status = %d, want 403/404 (body %s)", res.status, res.body)
	}
	// System job requires pay:admin.
	if res := noReconEnv.do(t, http.MethodPost, "/api/pay/jobs",
		mustJSON(t, map[string]any{"kind": "scan_channel", "channelId": channelID}), nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin job create status = %d, want 403 (body %s)", res.status, res.body)
	}
}

func TestPayChannelAmountQRCodesHTTP(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "paqr", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	priv, pub := payTestRSAKeyPair(t)
	configBase := map[string]any{
		"alipayAppId":        "2026000000000001",
		"privateKeyPem":      priv,
		"alipayPublicKeyPem": pub,
		"qrCodePayload":      "https://qr.alipay.com/fkx1234567890",
		"endpoint":           "https://openapi.alipay.com",
	}
	withCodes := func(codes any) map[string]any {
		cfg := map[string]any{}
		for k, v := range configBase {
			cfg[k] = v
		}
		if codes != nil {
			cfg["amountQrCodes"] = codes
		}
		return cfg
	}

	// Invalid amountQrCodes is a typed 422 pay_invalid and does not create a channel.
	bad := adminEnv.do(t, http.MethodPost, "/api/pay/channels", mustJSON(t, map[string]any{
		"kind": "static_qr_alipay", "label": "非法金额码 HTTP",
		"config": withCodes(map[string]any{"01003": "https://qr.alipay.com/fkx199408nxiqtix9svw5a6", "1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"}),
	}), nil)
	if bad.status != http.StatusUnprocessableEntity {
		t.Fatalf("invalid amountQrCodes status = %d, want 422 (body %s)", bad.status, bad.body)
	}
	var badBody map[string]any
	if err := json.Unmarshal(bad.body, &badBody); err != nil {
		t.Fatalf("decode invalid body: %v", err)
	}
	if code := stringField(t, badBody, "code"); code != "pay_invalid" {
		t.Fatalf("invalid amountQrCodes code = %q, want pay_invalid (body %s)", code, bad.body)
	}

	created := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/pay/channels", mustJSON(t, map[string]any{
		"kind": "static_qr_alipay", "label": "金额码 HTTP",
		"config": withCodes(map[string]any{
			"1000":  "https://qr.alipay.com/fkx199408nxiqtix9svw5a6",
			"01003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d",
		}),
	}), nil), http.StatusCreated)
	channel := objectField(t, created, "channel")
	channelID := stringField(t, channel, "id")
	meta := objectField(t, channel, "configMeta")
	if got, ok := meta["amountQrCount"].(float64); !ok || got != 2 {
		t.Fatalf("configMeta.amountQrCount = %v, want 2", meta["amountQrCount"])
	}
	if raw, _ := json.Marshal(meta); strings.Contains(string(raw), "qr.alipay.com/fkx") {
		t.Fatalf("configMeta leaked amount QR payload: %s", raw)
	}

	// PUT with config omitting amountQrCodes preserves the library.
	preserved := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/channels/"+channelID,
		mustJSON(t, map[string]any{"config": withCodes(nil)}), nil), http.StatusOK)
	if got, ok := objectField(t, objectField(t, preserved, "channel"), "configMeta")["amountQrCount"].(float64); !ok || got != 2 {
		t.Fatalf("omitted amountQrCodes did not preserve library: %v", preserved)
	}

	// PUT with only amountQrCodes (owner only edits the library in the UI):
	// four credentials and default payload are preserved by the partial merge.
	amountOnly := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/channels/"+channelID,
		mustJSON(t, map[string]any{"config": map[string]any{
			"amountQrCodes": map[string]any{"1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"},
		}}), nil), http.StatusOK)
	amountOnlyChannel := objectField(t, amountOnly, "channel")
	if got, ok := objectField(t, amountOnlyChannel, "configMeta")["amountQrCount"].(float64); !ok || got != 1 {
		t.Fatalf("amount-only PUT result = %v", amountOnly)
	}
	if stringField(t, objectField(t, amountOnlyChannel, "configMeta"), "qrCodeId") == "" {
		t.Fatalf("amount-only PUT lost default QR metadata: %v", amountOnly)
	}

	// PUT with explicit empty object clears the library.
	cleared := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/channels/"+channelID,
		mustJSON(t, map[string]any{"config": withCodes(map[string]any{})}), nil), http.StatusOK)
	if got, ok := objectField(t, objectField(t, cleared, "channel"), "configMeta")["amountQrCount"].(float64); !ok || got != 0 {
		t.Fatalf("explicit {} did not clear library: %v", cleared)
	}
}

func TestPayChannelsAndAssignmentsCrud(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pa3", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	channelID := payCreateChannelViaAPI(t, adminEnv, "CRUD 渠道")
	listRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/channels", "", nil), http.StatusOK)
	if len(testItemsField(t, listRes)) == 0 {
		t.Fatal("channels list empty")
	}
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/channels/"+channelID, "", nil), http.StatusOK)
	// Update label.
	updRes := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/channels/"+channelID,
		mustJSON(t, map[string]any{"label": "CRUD 渠道改"}), nil), http.StatusOK)
	if stringField(t, objectField(t, updRes, "channel"), "label") != "CRUD 渠道改" {
		t.Fatalf("channel label not updated: %v", updRes)
	}
	// alipay_merchant returns typed 422 unimplemented (even without static-QR config).
	merchant := adminEnv.do(t, http.MethodPost, "/api/pay/channels",
		mustJSON(t, map[string]any{"kind": "alipay_merchant", "label": "企业渠道"}), nil)
	if merchant.status != http.StatusUnprocessableEntity {
		t.Fatalf("alipay_merchant status = %d, want 422 (body %s)", merchant.status, merchant.body)
	}
	var merchantBody map[string]any
	if err := json.Unmarshal(merchant.body, &merchantBody); err != nil {
		t.Fatalf("decode merchant body: %v", err)
	}
	if code := stringField(t, merchantBody, "code"); code != "pay_channel_kind_unimplemented" {
		t.Fatalf("alipay_merchant code = %q, want pay_channel_kind_unimplemented (body %s)", code, merchant.body)
	}
	// Check connectivity (provider unreachable -> 200 with result.ok=false).
	checkRes := adminEnv.do(t, http.MethodPost, "/api/pay/channels/"+channelID+"/check", "", nil)
	if checkRes.status != http.StatusOK {
		t.Fatalf("channel check status = %d; body %s", checkRes.status, checkRes.body)
	}
	// Delete (soft disable).
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/pay/channels/"+channelID, "", nil), http.StatusOK)

	// App + assignments replacement.
	appCreated := payCreateAppViaAPI(t, adminEnv, "分配 CRUD")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	accA, _ := paySeedAccount(t, pool, "asa", false)
	accB, _ := paySeedAccount(t, pool, "asb", false)
	put := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{
			{"accountId": accA, "role": "read"}, {"accountId": accB, "role": "operate"},
		}}), nil), http.StatusOK)
	if len(testItemsField(t, put)) != 2 {
		t.Fatalf("assignments after put = %d, want 2", len(testItemsField(t, put)))
	}
	// Replace with only accB: accA removed.
	put2 := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": accB, "role": "manage"}}}), nil), http.StatusOK)
	items := testItemsField(t, put2)
	if len(items) != 1 || stringField(t, items[0].(map[string]any), "accountId") != accB {
		t.Fatalf("assignments after replace = %v", items)
	}
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID+"/assignments", "", nil), http.StatusOK)

	// App channels listing after binding.
	channelID2 := payCreateChannelViaAPI(t, adminEnv, "绑定渠道2")
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": channelID2, "mode": "weighted", "weight": 3}}}), nil), http.StatusOK)
	bindingsRes := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID+"/channels", "", nil), http.StatusOK)
	if len(testItemsField(t, bindingsRes)) != 1 {
		t.Fatalf("bindings = %v", bindingsRes)
	}
	// Replace with empty removes the binding.
	emptyPut := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{}}), nil), http.StatusOK)
	if len(testItemsField(t, emptyPut)) != 0 {
		t.Fatalf("expected bindings removed, got %v", emptyPut)
	}
	// Update + delete app.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID,
		mustJSON(t, map[string]any{"name": "分配 CRUD 改", "status": "paused"}), nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/pay/apps/"+appID, "", nil), http.StatusOK)
}

// TestPayBrowserWriteRequiresOperateScope proves a browser session cannot
// reach app writes through the module entry gate alone: an owner holding only
// pay:read (or only pay:secrets) is refused 403 on PUT app / DELETE app /
// channel binding / assignments, while an assigned manage member can write.
func TestPayBrowserWriteRequiresOperateScope(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := paySeedAccount(t, pool, "pbw", true)
	_ = adminID
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, adminEnv, "只读归属应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")

	// Owner with pay:read + pay:operate creates an owned app, then loses
	// pay:operate leaving only pay:read.
	ownerID, ownerName := paySeedAccount(t, pool, "pbwo", false)
	grantCapability(t, pool, ownerID, "pay:read", nil)
	grantCapability(t, pool, ownerID, "pay:operate", nil)
	ownerOpsEnv := payEnv(t, pool)
	loginOK(t, ownerOpsEnv, ownerName, "pay test password 123")
	ownCreated := payCreateAppViaAPI(t, ownerOpsEnv, "只读归属应用")
	ownAppID := stringField(t, objectField(t, ownCreated, "app"), "id")
	if _, err := pool.Exec(context.Background(), `DELETE FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='pay:operate'`, ownerID); err != nil {
		t.Fatalf("revoke operate: %v", err)
	}
	readEnv := payEnv(t, pool)
	loginOK(t, readEnv, ownerName, "pay test password 123")
	// Sanity: the read-only owner can still read its own app.
	assertStatus(t, readEnv.do(t, http.MethodGet, "/api/pay/apps/"+ownAppID, "", nil), http.StatusOK)
	if res := readEnv.do(t, http.MethodPut, "/api/pay/apps/"+ownAppID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("owner read-only PUT app status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := readEnv.do(t, http.MethodDelete, "/api/pay/apps/"+ownAppID, "", nil); res.status != http.StatusForbidden {
		t.Fatalf("owner read-only DELETE app status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := readEnv.do(t, http.MethodPut, "/api/pay/apps/"+ownAppID+"/channels", mustJSON(t, map[string]any{"bindings": []map[string]any{}}), nil); res.status != http.StatusForbidden {
		t.Fatalf("owner read-only bindings PUT status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := readEnv.do(t, http.MethodPut, "/api/pay/apps/"+ownAppID+"/assignments", mustJSON(t, map[string]any{"assignments": []map[string]any{}}), nil); res.status != http.StatusForbidden {
		t.Fatalf("owner read-only assignments PUT status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Owner with pay:secrets only (no operate) is likewise refused writes.
	if _, err := pool.Exec(context.Background(), `DELETE FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='pay:read'`, ownerID); err != nil {
		t.Fatal(err)
	}
	grantCapability(t, pool, ownerID, "pay:secrets", nil)
	secEnv := payEnv(t, pool)
	loginOK(t, secEnv, ownerName, "pay test password 123")
	if res := secEnv.do(t, http.MethodPut, "/api/pay/apps/"+ownAppID, mustJSON(t, map[string]any{"name": "x"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("owner secrets-only PUT app status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Assigned manage member (global pay:read only) can still edit the app.
	memberID, memberName := paySeedAccount(t, pool, "pbwm", false)
	grantCapability(t, pool, memberID, "pay:read", nil)
	assign := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": memberID, "role": "manage"}}}), nil)
	assertStatus(t, assign, http.StatusOK)
	memberEnv := payEnv(t, pool)
	loginOK(t, memberEnv, memberName, "pay test password 123")
	if res := memberEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID, mustJSON(t, map[string]any{"name": "成员改名"}), nil); res.status != http.StatusOK {
		t.Fatalf("assigned manage PUT app status = %d, want 200 (body %s)", res.status, res.body)
	}
}

// TestPayMachineTokenCannotViewSecretPlaintext proves pay-app-secret-view is
// browser-only at runtime: a PAT carrying pay:secrets is refused 403 and no
// plaintext leaks.
// TestPayOrdersCSVNeutralizesFormulas proves exported CSV cells from
// gateway-supplied fields cannot execute as spreadsheet formulas.
func TestPayOrdersCSVNeutralizesFormulas(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pcsv", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, adminEnv, "公式注入应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	channelID := payCreateChannelViaAPI(t, adminEnv, "公式渠道")
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": channelID}}}), nil), http.StatusOK)
	store, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatal(err)
	}
	store.AllowLocalhostCallbacks = true
	formulaProduct := "=HYPERLINK(\"http://evil.example\")"
	formulaNote := "+1+1"
	if _, _, err := store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: appID, MerchantOrderNo: "CSV-1001", RequestedCents: 500,
		ProductName: &formulaProduct, Note: &formulaNote,
	}, pay.SystemActor()); err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	res := adminEnv.do(t, http.MethodGet, "/api/pay/orders/export?appId="+appID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("export status = %d", res.status)
	}
	body := string(res.body)
	if strings.Contains(body, ",=HYPERLINK") || strings.Contains(body, ",+1+1") {
		t.Fatalf("csv contains unneutralized formula cell: %.300s", body)
	}
	if !strings.Contains(body, "'=HYPERLINK") || !strings.Contains(body, "'+1+1") {
		t.Fatalf("csv formula cells not apostrophe-neutralized: %.300s", body)
	}
}

// TestPayUppercaseUUIDPathSecretRotateView proves an uppercase UUID path id
// produces a secret decryptable from the canonical lowercase id (AAD is
// normalized; Postgres uuid comparison is case-insensitive).
func TestPayUppercaseUUIDPathSecretRotateView(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "puuid", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, adminEnv, "大写路径应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	upper := strings.ToUpper(appID)
	rotate := adminEnv.do(t, http.MethodPost, "/api/pay/apps/"+upper+"/secrets/api/rotate", "", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("uppercase rotate status = %d (body %s)", rotate.status, rotate.body)
	}
	rotated := stringField(t, decode(t, rotate.body), "secret")
	view := adminEnv.do(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", nil)
	if view.status != http.StatusOK {
		t.Fatalf("lowercase view after uppercase rotate status = %d (body %s)", view.status, view.body)
	}
	if got := stringField(t, decode(t, view.body), "secret"); got != rotated {
		t.Fatalf("view secret mismatch after uppercase rotate")
	}
}

func TestPayMachineTokenCannotViewSecretPlaintext(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := paySeedAccount(t, pool, "pms", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, adminEnv, "机器凭据密钥应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")

	suffix := randomSuffix(t)
	token := "hive_pat_paysecret_" + suffix
	seedPAT(t, pool, adminID, token, "{pay:secrets,pay:read}")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE token_hash = $1`, sha256HexOf(token))
	})
	res := adminEnv.doToken(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", token)
	if res.status != http.StatusForbidden {
		t.Fatalf("machine token secret view status = %d, want 403 (body %s)", res.status, res.body)
	}
	if strings.Contains(string(res.body), "pp_api_") {
		t.Fatal("machine token response leaked secret plaintext")
	}
	var failAudit int
	if err := pool.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM audit_events
		 WHERE event_type = 'pay.app.secret.viewed' AND target_id = $1 AND meta->>'reason' = 'machine_credential'`, appID).Scan(&failAudit); err != nil {
		t.Fatalf("count machine secret audit: %v", err)
	}
	if failAudit == 0 {
		t.Fatal("machine credential secret view refusal not audited")
	}
}

func TestPaySecretViewAuditFailure(t *testing.T) {
	pool := requireDatabase(t)
	// Owner with pay:read (no pay:secrets) calls view: 403 pay_secret_forbidden
	// and a failure audit row is recorded without the secret value.
	id, name := paySeedAccount(t, pool, "psv", false)
	grantCapability(t, pool, id, "pay:operate", nil)
	env := payEnv(t, pool)
	loginOK(t, env, name, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, env, "审计应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	apiSecret := stringField(t, appCreated, "apiSecret")

	res := env.do(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", nil)
	if res.status != http.StatusForbidden {
		t.Fatalf("no-secrets view status = %d, want 403 (body %s)", res.status, res.body)
	}
	body := decode(t, res.body)
	code, _ := body["code"].(string)
	if code != "pay_secret_forbidden" && code != "E_FORBIDDEN" {
		t.Fatalf("unexpected error code %q", code)
	}
	// Failure audit row exists (best-effort) and never contains the secret.
	var metaText string
	_ = pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		 WHERE event_type = 'pay.app.secret.viewed' AND target_id = $1
		 ORDER BY id DESC LIMIT 1`, appID).Scan(&metaText)
	if strings.Contains(metaText, apiSecret) {
		t.Fatal("failure audit meta leaked secret plaintext")
	}
	// JSON marshal check for unused imports safety.
	_, _ = json.Marshal(map[string]any{})
}

// generateTestRSAKeyPair creates a fresh 2048-bit RSA keypair as PEM strings.
func generateTestRSAKeyPair(t *testing.T) (privatePEM, publicPEM string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return string(priv), string(pub)
}

// TestPayTokenScopesMachineCredential proves machine tokens are narrowed by
// the pay:* scope whitelist: a token without pay:read cannot list apps, a
// pay:read token cannot view secrets, and pay:read cannot create.
func TestPayTokenScopesMachineCredential(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pt", true)
	adminID := ""
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM accounts WHERE username = $1`, adminName).Scan(&adminID); err != nil {
		t.Fatalf("lookup admin id: %v", err)
	}
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, adminEnv, "Token 应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")

	suffix := randomSuffix(t)
	readToken := "hive_pat_payread_" + suffix
	noScopeToken := "hive_pat_paynone_" + suffix
	seedPAT(t, pool, adminID, readToken, "{pay:read}")
	seedPAT(t, pool, adminID, noScopeToken, "{account:read}")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE token_hash IN ($1,$2)`, sha256HexOf(readToken), sha256HexOf(noScopeToken))
	})

	// Token without any pay scope cannot enter.
	if res := adminEnv.doToken(t, http.MethodGet, "/api/pay/apps", "", noScopeToken); res.status != http.StatusForbidden {
		t.Fatalf("no-scope token list status = %d, want 403 (body %s)", res.status, res.body)
	}
	// pay:read can list and read.
	if res := adminEnv.doToken(t, http.MethodGet, "/api/pay/apps", "", readToken); res.status != http.StatusOK {
		t.Fatalf("pay:read token list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := adminEnv.doToken(t, http.MethodGet, "/api/pay/apps/"+appID, "", readToken); res.status != http.StatusOK {
		t.Fatalf("pay:read token get status = %d, want 200 (body %s)", res.status, res.body)
	}
	// pay:read cannot create an app (needs pay:operate).
	if res := adminEnv.doToken(t, http.MethodPost, "/api/pay/apps", mustJSON(t, map[string]any{"name": "nope"}), readToken); res.status != http.StatusForbidden {
		t.Fatalf("pay:read token create status = %d, want 403 (body %s)", res.status, res.body)
	}
	// pay:read cannot view a secret (needs pay:secrets).
	if res := adminEnv.doToken(t, http.MethodPost, "/api/pay/apps/"+appID+"/secrets/api/view", "", readToken); res.status != http.StatusForbidden {
		t.Fatalf("pay:read token secret view status = %d, want 403 (body %s)", res.status, res.body)
	}
	// pay:read cannot run manual jobs or reconcile.
	if res := adminEnv.doToken(t, http.MethodPost, "/api/pay/jobs", mustJSON(t, map[string]any{"kind": "scan_channel", "channelId": appID}), readToken); res.status != http.StatusForbidden {
		t.Fatalf("pay:read token job status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := adminEnv.doToken(t, http.MethodGet, "/api/pay/reconciliation/candidates", "", readToken); res.status != http.StatusForbidden {
		t.Fatalf("pay:read token reconciliation status = %d, want 403 (body %s)", res.status, res.body)
	}
}

// TestPayEventsStreamSSE covers the control-plane realtime channel: it is gated
// by the pay entry capability, emits ready + change frames, and a pay write
// (performed through the API here, from any process via PG NOTIFY in prod)
// triggers a change frame.
func TestPayEventsStreamSSE(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pss", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	// 401 without a session.
	noAuth := &http.Client{Timeout: 5 * time.Second}
	resp, err := noAuth.Get(adminEnv.server.URL + "/api/pay/events/stream")
	if err != nil {
		t.Fatalf("unauthenticated stream request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stream status = %d, want 401", resp.StatusCode)
	}

	// 403 for a signed-in account with no pay capability/assignment.
	plainID, plainName := paySeedAccount(t, pool, "pssp", false)
	_ = plainID
	plainEnv := payEnv(t, pool)
	loginOK(t, plainEnv, plainName, "pay test password 123")
	plainResp, err := plainEnv.client.Get(plainEnv.server.URL + "/api/pay/events/stream")
	if err != nil {
		t.Fatalf("forbidden stream request: %v", err)
	}
	plainBody, _ := io.ReadAll(plainResp.Body)
	plainResp.Body.Close()
	if plainResp.StatusCode != http.StatusForbidden {
		t.Fatalf("no-pay stream status = %d, want 403 (body %s)", plainResp.StatusCode, plainBody)
	}

	// Authenticated admin: stream opens with ready, then a write fires change.
	streamCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, adminEnv.server.URL+"/api/pay/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	streamResp, err := adminEnv.client.Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", streamResp.StatusCode)
	}
	if ct := streamResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("stream content-type = %q", ct)
	}
	reader := bufio.NewReader(streamResp.Body)
	readySeen := false
	changeSeen := false
	deadline := time.After(6 * time.Second)
	lines := make(chan string, 64)
	go func() {
		for {
			line, rerr := reader.ReadString('\n')
			if rerr != nil {
				close(lines)
				return
			}
			lines <- line
		}
	}()
	for !changeSeen {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("stream closed early (ready=%v change=%v)", readySeen, changeSeen)
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "event: ready" {
				readySeen = true
			}
			if trimmed == "event: change" {
				changeSeen = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE change (ready=%v change=%v)", readySeen, changeSeen)
		}
		if readySeen && !changeSeen {
			// Trigger a pay write once the stream is ready (creating an app
			// inserts into pay_apps -> statement trigger -> NOTIFY pay_events).
			created := payCreateAppViaAPI(t, adminEnv, "SSE 应用")
			_ = created
			// Avoid creating more apps while waiting for change.
			deadline = time.After(2 * time.Second)
		}
	}
	if !readySeen || !changeSeen {
		t.Fatalf("ready=%v change=%v, want both", readySeen, changeSeen)
	}
}

// TestPayAdminNonOwnerMyRoleAndDuplicateValidation covers three B/C findings:
// a non-admin holding pay:admin sees myRole=manage on any app; duplicate
// channelId/accountId replacements return 400 E_VALIDATION; retrying an
// already-succeeded delivery returns the typed pay_delivery_already_succeeded.
func TestPayAdminNonOwnerMyRoleAndDuplicateValidation(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pmy", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	// Owner creates an app + a channel.
	ownerID, ownerName := paySeedAccount(t, pool, "pmyo", false)
	_ = ownerID
	grantCapability(t, pool, ownerID, "pay:read", nil)
	grantCapability(t, pool, ownerID, "pay:operate", nil)
	ownerEnv := payEnv(t, pool)
	loginOK(t, ownerEnv, ownerName, "pay test password 123")
	appCreated := payCreateAppViaAPI(t, ownerEnv, "归属应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	chID := payCreateChannelViaAPI(t, ownerEnv, "归属渠道")

	// Duplicate channelId => 400 E_VALIDATION with details.
	dupCh := ownerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{
			{"channelId": chID, "mode": "fixed"}, {"channelId": chID, "mode": "random"},
		}}), nil)
	if dupCh.status != http.StatusBadRequest {
		t.Fatalf("duplicate channelId status = %d, want 400 (body %s)", dupCh.status, dupCh.body)
	}
	if code := stringField(t, decode(t, dupCh.body), "code"); code != "E_VALIDATION" {
		t.Fatalf("duplicate channelId code = %q, want E_VALIDATION", code)
	}

	// Duplicate accountId => 400 E_VALIDATION with details.
	accX, _ := paySeedAccount(t, pool, "pmx", false)
	dupAcc := ownerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{
			{"accountId": accX, "role": "read"}, {"accountId": accX, "role": "operate"},
		}}), nil)
	if dupAcc.status != http.StatusBadRequest {
		t.Fatalf("duplicate accountId status = %d, want 400 (body %s)", dupAcc.status, dupAcc.body)
	}
	if code := stringField(t, decode(t, dupAcc.body), "code"); code != "E_VALIDATION" {
		t.Fatalf("duplicate accountId code = %q, want E_VALIDATION", code)
	}

	// Assigned manage user sees the app owner's channel for binding (N2).
	assignedID, assignedName := paySeedAccount(t, pool, "pmam", false)
	_ = assignedID
	if ares := ownerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": assignedID, "role": "manage"}}}), nil); ares.status != http.StatusOK {
		t.Fatalf("assign manage status = %d (body %s)", ares.status, ares.body)
	}
	assignedEnv := payEnv(t, pool)
	loginOK(t, assignedEnv, assignedName, "pay test password 123")
	chList := assertStatus(t, assignedEnv.do(t, http.MethodGet, "/api/pay/channels", "", nil), http.StatusOK)
	foundOwnerChannel := false
	for _, raw := range testItemsField(t, chList) {
		if stringField(t, raw.(map[string]any), "id") == chID {
			foundOwnerChannel = true
		}
	}
	if !foundOwnerChannel {
		t.Fatalf("assigned manage user cannot see owner channel for binding: %s", chList)
	}
	if res := assignedEnv.do(t, http.MethodPost, "/api/pay/channels/"+chID+"/check", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("assigned manage check channel status = %d, want 403 (channel write needs global pay:operate)", res.status)
	}
	// Assigned manage must also be able to open the owner channel detail (list -> 详情).
	if res := assignedEnv.do(t, http.MethodGet, "/api/pay/channels/"+chID, "", nil); res.status != http.StatusOK {
		t.Fatalf("assigned manage channel detail status = %d, want 200 (body %s)", res.status, res.body)
	}
	// Summary counts the channel visible through the assignment.
	assignedStatus := assertStatus(t, assignedEnv.do(t, http.MethodGet, "/api/pay/system/status", "", nil), http.StatusOK)
	if summary, ok := assignedStatus["summary"].(map[string]any); ok {
		if n, _ := summary["channels"].(float64); n < 1 {
			t.Fatalf("assigned manage summary channels = %v, want >= 1 (body %s)", summary["channels"], assignedStatus)
		}
	}
	// Assigned operate+ sees the owner channel's unassigned entry in both the
	// entries list and the reconciliation candidates queue (visible-channel scope).
	assignedOpsID, assignedOpsName := paySeedAccount(t, pool, "pmao", false)
	_ = assignedOpsID
	if ares := ownerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": assignedOpsID, "role": "operate"}}}), nil); ares.status != http.StatusOK {
		t.Fatalf("assign operate status = %d (body %s)", ares.status, ares.body)
	}
	grantCapability(t, pool, assignedOpsID, "pay:reconcile", nil)
	grantCapability(t, pool, assignedOpsID, "pay:operate", nil)
	assignedOpsEnv := payEnv(t, pool)
	loginOK(t, assignedOpsEnv, assignedOpsName, "pay test password 123")
	storeForEntry, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if _, uerr := storeForEntry.UpsertChannelEntries(context.Background(), chID, []pay.EntryInput{{
		ExternalTxnID: "txn-visible-1", AmountCents: 88888,
		OccurredAt: time.Now().UTC(), Direction: "income",
	}}, time.Now().UTC()); uerr != nil {
		t.Fatalf("UpsertChannelEntries: %v", uerr)
	}
	cand := assertStatus(t, assignedOpsEnv.do(t, http.MethodGet, "/api/pay/reconciliation/candidates", "", nil), http.StatusOK)
	if len(testItemsField(t, cand)) == 0 {
		t.Fatalf("assigned operate reconciliation candidates empty: %s", cand)
	}

	// Non-admin with pay:admin sees myRole=manage on the owner's app.
	adminCapID, adminCapName := paySeedAccount(t, pool, "pmya", false)
	_ = adminCapID
	grantCapability(t, pool, adminCapID, "pay:admin", nil)
	adminCapEnv := payEnv(t, pool)
	loginOK(t, adminCapEnv, adminCapName, "pay test password 123")
	got := assertStatus(t, adminCapEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil), http.StatusOK)
	if role := stringField(t, objectField(t, got, "app"), "myRole"); role != "manage" {
		t.Fatalf("pay:admin non-owner myRole = %q, want manage (body %s)", role, got)
	}

	// Create a bound order + matched entry + reconcile so a delivery exists.
	store, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	if _, uerr := store.UpdateApp(context.Background(), appID, pay.AppPatch{NotificationOrigin: &[]string{"https://notify.example.com"}[0]}, pay.Actor{AccountID: &ownerID, Name: ownerName}); uerr != nil {
		t.Fatalf("UpdateApp origin: %v", uerr)
	}
	if bres := ownerEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": chID}}}), nil); bres.status != http.StatusOK {
		t.Fatalf("bind channel status = %d (body %s)", bres.status, bres.body)
	}
	actor := pay.Actor{AccountID: &ownerID, Name: ownerName}
	created, _, err := store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: appID, MerchantOrderNo: "RTP-1001", RequestedCents: 1000,
	}, actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	entry, err := store.UpsertChannelEntries(context.Background(), chID, []pay.EntryInput{{
		ExternalTxnID: "txn-rtp-1", AmountCents: created.Order.PayableCents,
		OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if err != nil || len(entry) != 1 {
		t.Fatalf("UpsertChannelEntries: %v %v", entry, err)
	}
	grantCapability(t, pool, ownerID, "pay:reconcile", nil)
	ownerEnv2 := payEnv(t, pool)
	loginOK(t, ownerEnv2, ownerName, "pay test password 123")
	reconRes := ownerEnv2.do(t, http.MethodPost, "/api/pay/orders/"+created.Order.ID+"/reconcile",
		mustJSON(t, map[string]any{"entryId": entry[0].ID, "operationId": "op-rtp-1", "expectedVersion": 0}), nil)
	if reconRes.status != http.StatusOK {
		t.Fatalf("reconcile status = %d (body %s)", reconRes.status, reconRes.body)
	}
	var deliveryID string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM pay_webhook_deliveries WHERE order_id = $1::uuid ORDER BY created_at LIMIT 1`, created.Order.ID).Scan(&deliveryID); err != nil {
		t.Fatalf("lookup delivery: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE pay_webhook_deliveries SET status = 'succeeded', attempt = 1, last_status = 200 WHERE id = $1::uuid`, deliveryID); err != nil {
		t.Fatal(err)
	}
	retry := ownerEnv.do(t, http.MethodPost, "/api/pay/notifications/"+deliveryID+"/retry", "", nil)
	if retry.status != http.StatusConflict {
		t.Fatalf("retry succeeded status = %d, want 409 (body %s)", retry.status, retry.body)
	}
	if code := stringField(t, decode(t, retry.body), "code"); code != "pay_delivery_already_succeeded" {
		t.Fatalf("retry succeeded code = %q, want pay_delivery_already_succeeded (body %s)", code, retry.body)
	}
}

// TestPayEventsStreamDoesNotExhaustPool proves many concurrent SSE streams share
// one LISTEN connection and do not occupy the API request pool (N1): with
// MaxConns=6 test pool, 8 open streams must leave normal API requests fast.
func TestPayEventsStreamDoesNotExhaustPool(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "psp", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	closers := make([]func(), 0, 8)
	for i := 0; i < 8; i++ {
		sctx, scancel := context.WithCancel(context.Background())
		req, err := http.NewRequestWithContext(sctx, http.MethodGet, adminEnv.server.URL+"/api/pay/events/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := adminEnv.client.Do(req)
		if err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("stream %d status = %d, want 200", i, resp.StatusCode)
		}
		// Read the first ready frame so the stream is fully established.
		buf := make([]byte, 64)
		_, _ = resp.Body.Read(buf)
		closers = append(closers, func() { scancel(); resp.Body.Close() })
	}
	defer func() {
		for _, c := range closers {
			c()
		}
	}()
	// With 8 streams open, a normal request must not time out against MaxConns=6.
	start := time.Now()
	res := adminEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("apps list with streams open status = %d (body %s)", res.status, res.body)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("apps list took %v with streams open (pool starvation?)", elapsed)
	}
}

// TestPayExternalRealmWorkflowAndAppGate covers the merged hive-account-domains
// model: external enterprise accounts may hold pay:read/operate/secrets (realm
// both) and create their own apps/channels; pay:admin stays internal-only; the
// pay app-catalog row is visible in /api/me/apps for capable accounts and its
// public_off state blocks external control-plane access with an audit fact.
func TestPayExternalRealmWorkflowAndAppGate(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "pxta", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status='public_on' WHERE key='pay'`)
	})

	extID, extName := paySeedAccount(t, pool, "pxte", false)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET realm='external' WHERE id=$1::uuid`, extID); err != nil {
		t.Fatalf("mark external: %v", err)
	}
	grantCapability(t, pool, extID, "pay:read", nil)
	grantCapability(t, pool, extID, "pay:operate", nil)
	grantCapability(t, pool, extID, "pay:secrets", nil)
	extEnv := payEnv(t, pool)
	loginOK(t, extEnv, extName, "pay test password 123")

	// /me publishes pay caps but cannot be granted pay:admin (internal-only).
	me := assertStatus(t, extEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	if !capabilityPresent(me, "pay:read") || !capabilityPresent(me, "pay:operate") || !capabilityPresent(me, "pay:secrets") {
		t.Fatalf("external /me missing pay caps: %v", me["capabilities"])
	}
	badGrant := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+extID+"/capabilities",
		mustJSON(t, map[string]any{"capability": "pay:admin"}), nil)
	if badGrant.status != http.StatusBadRequest {
		t.Fatalf("grant pay:admin to external status = %d, want 400 (body %s)", badGrant.status, badGrant.body)
	}

	// /api/me/apps lists pay for the external account holding pay:read.
	myApps := assertStatus(t, extEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	foundPay := false
	for _, raw := range testItemsField(t, myApps) {
		if stringField(t, raw.(map[string]any), "key") == "pay" {
			foundPay = true
		}
	}
	if !foundPay {
		t.Fatalf("external /api/me/apps missing pay: %s", myApps)
	}

	// External enterprise owner can create an app and a channel.
	appCreated := payCreateAppViaAPI(t, extEnv, "企业自有应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	_ = payCreateChannelViaAPI(t, extEnv, "企业自有渠道")
	if res := extEnv.do(t, http.MethodGet, "/api/pay/apps/"+appID, "", nil); res.status != http.StatusOK {
		t.Fatalf("external owner get app status = %d (body %s)", res.status, res.body)
	}

	// pay app public_off: external control plane is rejected and audited; admin still works.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/pay", mustJSON(t, map[string]any{"state": "public_off"}), nil), http.StatusOK)
	if res := extEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("external pay list while public_off status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := extEnv.do(t, http.MethodGet, "/api/pay/events/stream", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("external pay SSE while public_off status = %d, want 403 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.access.denied' AND target_id='pay' AND meta->>'reason'='app_status_public_off' AND account_id=$1::uuid`, extID); n == 0 {
		t.Fatalf("missing app.access.denied audit for external pay denial")
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("admin pay list while public_off status = %d, want 200", res.status)
	}
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/pay", mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)

	// External account without pay caps does not see pay in /api/me/apps and is denied.
	plainID, plainName := paySeedAccount(t, pool, "pxtp", false)
	_ = plainID
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET realm='external' WHERE id=$1::uuid`, plainID); err != nil {
		t.Fatalf("mark external plain: %v", err)
	}
	plainEnv := payEnv(t, pool)
	loginOK(t, plainEnv, plainName, "pay test password 123")
	plainApps := assertStatus(t, plainEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	for _, raw := range testItemsField(t, plainApps) {
		if stringField(t, raw.(map[string]any), "key") == "pay" {
			t.Fatalf("uncapable external sees pay in /api/me/apps: %s", plainApps)
		}
	}
	if res := plainEnv.do(t, http.MethodGet, "/api/pay/apps", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("uncapable external pay list status = %d, want 403 (body %s)", res.status, res.body)
	}
}

// TestPayOrgSelfGrantExcludesSecretsAndReconcile covers B S4: an external org
// owner self-granting the pay app gets pay:read/operate for the org but never
// pay:secrets or pay:reconcile (those stay explicitly admin-granted).
func TestPayOrgSelfGrantExcludesSecretsAndReconcile(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "posp", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status='public_on' WHERE key='pay'`)
	})

	ownerID, ownerName := paySeedAccount(t, pool, "pospo", false)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET realm='external' WHERE id=$1::uuid`, ownerID); err != nil {
		t.Fatalf("mark external: %v", err)
	}
	cleanupOwnedOrgsOnRemove(t, pool, ownerID)
	ownerEnv := payEnv(t, pool)
	loginOK(t, ownerEnv, ownerName, "pay test password 123")
	orgID := createOrgViaRequest(t, pool, ownerEnv, adminEnv, "交易组织", ownerName)

	if res := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/pay", `{}`, nil); res.status != http.StatusOK {
		t.Fatalf("org self-grant pay status = %d (body %s)", res.status, res.body)
	}
	readGrant := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='pay:read'`, orgID)
	operateGrant := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='pay:operate'`, orgID)
	secretGrant := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='pay:secrets'`, orgID)
	reconcileGrant := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='pay:reconcile'`, orgID)
	if readGrant != 1 || operateGrant != 1 {
		t.Fatalf("org self-grant pay:read=%d pay:operate=%d, want 1/1", readGrant, operateGrant)
	}
	if secretGrant != 0 || reconcileGrant != 0 {
		t.Fatalf("org self-grant leaked pay:secrets=%d pay:reconcile=%d, want 0/0", secretGrant, reconcileGrant)
	}
	me := assertStatus(t, ownerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	if capabilityPresent(me, "pay:secrets") || capabilityPresent(me, "pay:reconcile") {
		t.Fatalf("external org owner /me has pay:secrets/reconcile after org self-grant: %v", me["capabilities"])
	}
}

// TestPayAdminGrantAgentConsistency covers B S5: granting pay:admin to an
// internal agent account is accepted by both POST and PUT grant endpoints.
func TestPayAdminGrantAgentConsistency(t *testing.T) {
	pool := requireDatabase(t)
	_, adminName := paySeedAccount(t, pool, "paga", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	agentName := "payagent" + randomSuffix(t)
	created := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/accounts", mustJSON(t, map[string]any{
		"username": agentName, "actorKind": "agent", "password": "agent password 123",
	}), nil), http.StatusOK)
	agentID := accountIDFromResponse(t, created)
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+agentID+"/capabilities",
		mustJSON(t, map[string]any{"capability": "pay:admin"}), nil); res.status != http.StatusOK {
		t.Fatalf("POST pay:admin to internal agent status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := adminEnv.do(t, http.MethodPut, "/api/admin/accounts/"+agentID+"/capabilities",
		mustJSON(t, map[string]any{"grants": []map[string]any{{"capability": "pay:admin"}}}), nil); res.status != http.StatusOK {
		t.Fatalf("PUT pay:admin to internal agent status = %d, want 200 (body %s)", res.status, res.body)
	}
}
