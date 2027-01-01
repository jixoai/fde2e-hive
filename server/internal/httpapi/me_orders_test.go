package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// meOrdersAccountsEnv builds an accounts-capable env (OIDC provider + PAY
// store + Hive origin) and logs the given external user in with a browser
// session (accounts audience cookie).
func meOrdersAccountsEnv(t *testing.T, pool *pgxpool.Pool, username string) *testEnv {
	t.Helper()
	env := rechargeEnv(t, pool)
	loginOK(t, env, username, "recharge user password 123")
	return env
}

// meOrdersCreateChatOrder creates a recharge order through the real chat
// endpoint (the only production create surface) and returns the order object.
func meOrdersCreateChatOrder(t *testing.T, env *testEnv, chatToken, productID string) map[string]any {
	t.Helper()
	res := env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(chatToken))
	if res.status != http.StatusCreated {
		t.Fatalf("chat recharge order create status = %d (body %s)", res.status, res.body)
	}
	return objectField(t, decode(t, res.body), "order")
}

func meOrdersCheckoutToken(t *testing.T, checkoutURL string) string {
	t.Helper()
	const prefix = "https://pay.fde2e.com/checkout/"
	if !strings.HasPrefix(checkoutURL, prefix) {
		t.Fatalf("checkoutUrl = %q, want prefix %q", checkoutURL, prefix)
	}
	return strings.TrimPrefix(checkoutURL, prefix)
}

// TestMeOrdersListCancelAndActions covers the accounts user-order surface end
// to end: per-account isolation, auth boundaries, action flags, checkoutUrl
// rules, pagination, cancellation state machine (pending/queued/credited/expired),
// queue reassignment, audit persistence and the reduced projection.
func TestMeOrdersListCancelAndActions(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	// Pool: 999 (lucky red packet -1) and 1000 -> two pending slots.
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000201",
		"1000": "https://qr.alipay.com/fkx0000000000000000202",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")

	// User A -> pending 999; B -> pending 1000; C -> queued.
	userA, userB, userC := "moa"+suffix, "mob"+suffix, "moc"+suffix
	acctA, chatA := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userA, 0)
	_, chatB := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userB, 0)
	_, chatC := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userC, 0)
	orderA := meOrdersCreateChatOrder(t, f.env, chatA, productID)
	orderB := meOrdersCreateChatOrder(t, f.env, chatB, productID)
	orderC := meOrdersCreateChatOrder(t, f.env, chatC, productID)
	orderAID := stringField(t, orderA, "id")
	payAID := stringField(t, orderA, "payOrderId")
	orderCID := stringField(t, orderC, "id")
	if orderA["status"] != "pending" || orderB["status"] != "pending" || orderC["status"] != "queued" {
		t.Fatalf("seed statuses = %v/%v/%v, want pending/pending/queued", orderA["status"], orderB["status"], orderC["status"])
	}

	envA := meOrdersAccountsEnv(t, f.pool, userA)
	envB := meOrdersAccountsEnv(t, f.pool, userB)
	envC := meOrdersAccountsEnv(t, f.pool, userC)

	// --- Unauthenticated -> 401 ---
	anon := rechargeEnv(t, f.pool)
	if res := anon.do(t, http.MethodGet, "/api/me/orders", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous list status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := anon.do(t, http.MethodPost, "/api/me/orders/"+orderAID+"/cancel", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous cancel status = %d, want 401 (body %s)", res.status, res.body)
	}

	// --- Machine credential -> 403 E_FORBIDDEN (list + cancel) ---
	patA := "hive_pat_meorders_" + suffix
	seedPAT(t, f.pool, acctA, patA, "{account:read}")
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE token_hash = $1`, sha256HexOf(patA))
	})
	for _, req := range []struct{ method, path string }{
		{http.MethodGet, "/api/me/orders"},
		{http.MethodPost, "/api/me/orders/" + orderAID + "/cancel"},
	} {
		res := envA.doToken(t, req.method, req.path, "", patA)
		if res.status != http.StatusForbidden {
			t.Fatalf("machine token %s %s status = %d, want 403 (body %s)", req.method, req.path, res.status, res.body)
		}
		body := decode(t, res.body)
		if code, _ := body["code"].(string); code != "E_FORBIDDEN" {
			t.Errorf("machine token %s %s code = %v, want E_FORBIDDEN", req.method, req.path, body["code"])
		}
	}

	// --- A's list: only A's pending order, checkoutUrl for pending only ---
	listA := envA.do(t, http.MethodGet, "/api/me/orders", "", nil)
	if listA.status != http.StatusOK {
		t.Fatalf("A list status = %d (body %s)", listA.status, listA.body)
	}
	if got := listA.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("A list Cache-Control = %q, want no-store", got)
	}
	bodyA := decode(t, listA.body)
	itemsA := arrayField(t, bodyA, "items")
	if len(itemsA) != 1 {
		t.Fatalf("A list items = %d, want 1: %s", len(itemsA), listA.body)
	}
	itemA := itemsA[0].(map[string]any)
	if itemA["id"] != orderAID || itemA["status"] != "pending" {
		t.Fatalf("A list item = %v, want pending order %s", itemA, orderAID)
	}
	if itemA["productId"] != productID || itemA["productName"] != "100 积分" || itemA["productCategory"] != "chat-points" {
		t.Errorf("A product fields = %v", itemA)
	}
	if itemA["priceCents"] != float64(1000) || itemA["payableCents"] != float64(999) || itemA["tailCents"] != float64(-1) {
		t.Errorf("A amounts = price %v payable %v tail %v, want 1000/999/-1", itemA["priceCents"], itemA["payableCents"], itemA["tailCents"])
	}
	if itemA["creditsCents"] != float64(100) {
		t.Errorf("A creditsCents = %v, want 100", itemA["creditsCents"])
	}
	if itemA["canCancel"] != true || itemA["canPay"] != true {
		t.Errorf("A flags = canCancel %v canPay %v, want true/true", itemA["canCancel"], itemA["canPay"])
	}
	checkoutA, _ := itemA["checkoutUrl"].(string)
	tokenA := meOrdersCheckoutToken(t, checkoutA)
	if len(tokenA) != 43 {
		t.Errorf("A checkout token length = %d, want 43 (32 random bytes base64url)", len(tokenA))
	}
	if _, ok := itemA["recycleAt"].(string); !ok {
		t.Errorf("A recycleAt missing: %v", itemA)
	}
	if _, ok := itemA["expiresAt"].(string); !ok {
		t.Errorf("A expiresAt missing: %v", itemA)
	}
	if _, ok := itemA["createdAt"].(string); !ok {
		t.Errorf("A createdAt missing: %v", itemA)
	}
	// Projection must not expose PAY internals.
	for _, key := range []string{"payOrderId", "merchantOrderNo", "idempotencyKey", "payAppId", "channelId", "accountId"} {
		if _, ok := itemA[key]; ok {
			t.Errorf("A list leaked PAY-internal field %q: %v", key, itemA)
		}
	}

	// --- B sees only B; A/B lists never include other accounts' orders ---
	listB := assertStatus(t, envB.do(t, http.MethodGet, "/api/me/orders", "", nil), http.StatusOK)
	itemsB := arrayField(t, listB, "items")
	if len(itemsB) != 1 || itemsB[0].(map[string]any)["id"] != stringField(t, orderB, "id") {
		t.Fatalf("B list items = %v, want only B's order", itemsB)
	}
	itemB := itemsB[0].(map[string]any)
	if itemB["payableCents"] != float64(1000) || itemB["tailCents"] != float64(0) {
		t.Errorf("B amounts = payable %v tail %v, want 1000/0 (exact price)", itemB["payableCents"], itemB["tailCents"])
	}
	if itemB["canPay"] != true {
		t.Errorf("B canPay = %v, want true", itemB["canPay"])
	}
	orderBID := stringField(t, orderB, "id")
	for _, items := range [][]any{itemsA, itemsB} {
		for _, raw := range items {
			if id := raw.(map[string]any)["id"]; id == orderBID && items[0].(map[string]any)["id"] == orderAID {
				t.Errorf("A list leaked B's order")
			}
		}
	}
	for _, raw := range itemsB {
		if raw.(map[string]any)["id"] == orderAID {
			t.Errorf("B list leaked A's order")
		}
	}
	_ = itemsB

	// --- C's queued order: canCancel true, no checkoutUrl, canPay false ---
	listC := assertStatus(t, envC.do(t, http.MethodGet, "/api/me/orders", "", nil), http.StatusOK)
	itemsC := arrayField(t, listC, "items")
	if len(itemsC) != 1 {
		t.Fatalf("C list items = %d, want 1", len(itemsC))
	}
	itemC := itemsC[0].(map[string]any)
	if itemC["id"] != orderCID || itemC["status"] != "queued" {
		t.Fatalf("C item = %v, want queued %s", itemC, orderCID)
	}
	if itemC["canCancel"] != true || itemC["canPay"] != false {
		t.Errorf("C flags = canCancel %v canPay %v, want true/false", itemC["canCancel"], itemC["canPay"])
	}
	if cu, _ := itemC["checkoutUrl"].(string); cu != "" {
		t.Errorf("C queued checkoutUrl = %q, want empty", itemC["checkoutUrl"])
	}
	if _, has := itemC["payableCents"]; has {
		t.Errorf("C queued payableCents should be absent: %v", itemC)
	}

	// --- Not found: other account's order, unknown uuid, malformed id -> 404 ---
	for _, tc := range []struct {
		name   string
		env    *testEnv
		target string
	}{
		{"other account", envB, orderAID},
		{"unknown id", envA, randomUUIDv7Style(t)},
		{"malformed id", envA, "not-a-uuid"},
	} {
		res := tc.env.do(t, http.MethodPost, "/api/me/orders/"+tc.target+"/cancel", "", nil)
		if res.status != http.StatusNotFound {
			t.Errorf("%s cancel status = %d, want 404 (body %s)", tc.name, res.status, res.body)
		}
		body := decode(t, res.body)
		if body["code"] != "E_NOT_FOUND" || body["message"] != "订单不存在" {
			t.Errorf("%s cancel body = %v, want E_NOT_FOUND/订单不存在", tc.name, body)
		}
	}
	if got := f.orderStatusByID(t, orderAID); got != "pending" {
		t.Fatalf("A order after failed cancels = %s, want pending", got)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE event_type = 'me.order.cancelled'`); n != 0 {
		t.Errorf("me.order.cancelled rows after failed cancels = %d, want 0", n)
	}

	// --- Cancel queued C: immediately cancelled, no PAY order, audited ---
	resCancelC := envC.do(t, http.MethodPost, "/api/me/orders/"+orderCID+"/cancel", "", nil)
	if resCancelC.status != http.StatusOK {
		t.Fatalf("C cancel queued status = %d (body %s)", resCancelC.status, resCancelC.body)
	}
	if got := resCancelC.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("C cancel Cache-Control = %q, want no-store", got)
	}
	cancelledC := objectField(t, decode(t, resCancelC.body), "order")
	if cancelledC["status"] != "cancelled" || cancelledC["canCancel"] != false || cancelledC["canPay"] != false {
		t.Errorf("C cancelled order = %v, want cancelled/no actions", cancelledC)
	}
	if cancelledC["closedReason"] != "user_cancelled" {
		t.Errorf("C closedReason = %v, want user_cancelled", cancelledC["closedReason"])
	}
	if _, ok := cancelledC["cancelledAt"].(string); !ok {
		t.Errorf("C cancelledAt missing: %v", cancelledC)
	}
	if cu, _ := cancelledC["checkoutUrl"].(string); cu != "" {
		t.Errorf("C cancelled checkoutUrl = %q, want empty", cancelledC["checkoutUrl"])
	}
	var cStatus string
	var cPayOrderID *string
	var cReason *string
	if err := f.pool.QueryRow(context.Background(),
		`SELECT status, pay_order_id::text, closed_reason FROM chat_recharge_orders WHERE id = $1::uuid`, orderCID).
		Scan(&cStatus, &cPayOrderID, &cReason); err != nil {
		t.Fatalf("load C order: %v", err)
	}
	if cStatus != "cancelled" || cPayOrderID != nil || cReason == nil || *cReason != "user_cancelled" {
		t.Errorf("C DB row = status %s payOrder %v reason %v, want cancelled/nil/user_cancelled", cStatus, cPayOrderID, cReason)
	}
	acctC := meOrdersAccountID(t, f.pool, userC)
	var actorC, eventC, summaryC, metaC string
	if err := f.pool.QueryRow(context.Background(), `
		SELECT actor_name, event_type, summary, meta::text FROM audit_events
		 WHERE account_id = $1::uuid AND event_type = 'me.order.cancelled'`, acctC).
		Scan(&actorC, &eventC, &summaryC, &metaC); err != nil {
		t.Fatalf("load C cancel audit: %v", err)
	}
	if actorC != userC || eventC != "me.order.cancelled" || summaryC != "取消订单" {
		t.Errorf("C cancel audit = actor %q event %q summary %q, want %q/me.order.cancelled/取消订单", actorC, eventC, summaryC, userC)
	}
	for _, want := range []string{`"rechargeOrderId": "` + orderCID + `"`, `"productId": "` + productID + `"`, `"reason": "user_cancelled"`, `"status": "cancelled"`} {
		if !strings.Contains(metaC, want) {
			t.Errorf("C cancel audit meta %s missing %s", metaC, want)
		}
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'chat.recharge.order.cancelled'`, acctC); n != 0 {
		t.Errorf("C cancel wrote %d chat.recharge.order.cancelled rows, want 0 (me surface writes me.order.cancelled)", n)
	}

	// --- D queues behind A/B; cancelling A's pending frees 999 for D ---
	userD := "mod" + suffix
	_, chatD := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userD, 0)
	orderD := meOrdersCreateChatOrder(t, f.env, chatD, productID)
	orderDID := stringField(t, orderD, "id")
	if orderD["status"] != "queued" {
		t.Fatalf("D order = %v, want queued (pool fully occupied)", orderD)
	}

	resCancelA := envA.do(t, http.MethodPost, "/api/me/orders/"+orderAID+"/cancel", "", nil)
	if resCancelA.status != http.StatusOK {
		t.Fatalf("A cancel pending status = %d (body %s)", resCancelA.status, resCancelA.body)
	}
	cancelledA := objectField(t, decode(t, resCancelA.body), "order")
	if cancelledA["status"] != "cancelled" || cancelledA["canCancel"] != false || cancelledA["canPay"] != false {
		t.Errorf("A cancelled order = %v, want cancelled/no actions", cancelledA)
	}
	if _, has := cancelledA["checkoutUrl"]; has {
		t.Errorf("A cancelled order still exposes checkoutUrl: %v", cancelledA)
	}
	// A's PAY order is CLOSED, amount released zero-cooldown.
	var payStatus, payCheckout string
	if err := f.pool.QueryRow(context.Background(),
		`SELECT payment_status, checkout_status FROM pay_orders WHERE id = $1::uuid`, payAID).Scan(&payStatus, &payCheckout); err != nil {
		t.Fatalf("load A pay order: %v", err)
	}
	if payStatus != "UNPAID" || payCheckout != "CLOSED" {
		t.Errorf("A pay order = %s/%s, want UNPAID/CLOSED", payStatus, payCheckout)
	}
	if n := countRows(t, f.pool,
		`SELECT count(*) FROM pay_payment_slots WHERE order_id = $1::uuid AND released_at IS NOT NULL AND cooling_until = released_at`, payAID); n != 1 {
		t.Errorf("A slot zero-cooldown release rows = %d, want 1", n)
	}
	// D was promoted from queued to pending with A's released amount 999.
	var dStatus string
	var dPayable *int64
	var dPayOrderID *string
	if err := f.pool.QueryRow(context.Background(),
		`SELECT status, payable_cents, pay_order_id::text FROM chat_recharge_orders WHERE id = $1::uuid`, orderDID).
		Scan(&dStatus, &dPayable, &dPayOrderID); err != nil {
		t.Fatalf("load D order: %v", err)
	}
	if dStatus != "pending" || dPayable == nil || *dPayable != 999 || dPayOrderID == nil {
		t.Errorf("D after A cancel = status %s payable %v payOrder %v, want pending/999/present", dStatus, dPayable, dPayOrderID)
	}
	envD := meOrdersAccountsEnv(t, f.pool, userD)
	listD := assertStatus(t, envD.do(t, http.MethodGet, "/api/me/orders", "", nil), http.StatusOK)
	itemsD := arrayField(t, listD, "items")
	if len(itemsD) != 1 {
		t.Fatalf("D list items = %d, want 1", len(itemsD))
	}
	itemD := itemsD[0].(map[string]any)
	if itemD["status"] != "pending" || itemD["canCancel"] != true || itemD["canPay"] != true {
		t.Errorf("D promoted item = %v, want pending/canCancel/canPay", itemD)
	}
	if cu, _ := itemD["checkoutUrl"].(string); cu == "" {
		t.Errorf("D promoted order has no checkoutUrl")
	}
	// A's audit row for pending cancel.
	var actorA, summaryA, metaA string
	if err := f.pool.QueryRow(context.Background(), `
		SELECT actor_name, summary, meta::text FROM audit_events
		 WHERE account_id = $1::uuid AND event_type = 'me.order.cancelled'`, acctA).
		Scan(&actorA, &summaryA, &metaA); err != nil {
		t.Fatalf("load A cancel audit: %v", err)
	}
	if actorA != userA || summaryA != "取消订单" {
		t.Errorf("A cancel audit = actor %q summary %q, want %q/取消订单", actorA, summaryA, userA)
	}
	for _, want := range []string{`"rechargeOrderId": "` + orderAID + `"`, `"productId": "` + productID + `"`, `"reason": "user_cancelled"`} {
		if !strings.Contains(metaA, want) {
			t.Errorf("A cancel audit meta %s missing %s", metaA, want)
		}
	}

	// --- Cancelling already-cancelled -> 409; the order stays cancelled ---
	if res := envA.do(t, http.MethodPost, "/api/me/orders/"+orderAID+"/cancel", "", nil); res.status != http.StatusConflict {
		t.Fatalf("A cancel cancelled order status = %d, want 409 (body %s)", res.status, res.body)
	} else if code, _ := decode(t, res.body)["code"].(string); code != "E_CONFLICT" {
		t.Errorf("A cancel cancelled code = %q, want E_CONFLICT", code)
	}

	// --- Credited order -> 409 and no checkoutUrl (even though PAY order exists) ---
	if _, err := f.pool.Exec(context.Background(),
		`UPDATE chat_recharge_orders SET status = 'credited', credited_at = now() WHERE id = $1::uuid`, orderDID); err != nil {
		t.Fatalf("mark D credited: %v", err)
	}
	if res := envD.do(t, http.MethodPost, "/api/me/orders/"+orderDID+"/cancel", "", nil); res.status != http.StatusConflict {
		t.Fatalf("D cancel credited order status = %d, want 409 (body %s)", res.status, res.body)
	}
	if got := f.orderStatusByID(t, orderDID); got != "credited" {
		t.Errorf("D status after 409 = %s, want credited", got)
	}
	var dCHEckout string
	if err := f.pool.QueryRow(context.Background(), `SELECT checkout_status FROM pay_orders WHERE id = $1::uuid`, *dPayOrderID).Scan(&dCHEckout); err != nil {
		t.Fatalf("load D pay order: %v", err)
	}
	if dCHEckout != "OPEN" {
		t.Errorf("D pay order checkout after 409 = %s, want OPEN (unchanged)", dCHEckout)
	}
	listD2 := assertStatus(t, envD.do(t, http.MethodGet, "/api/me/orders", "", nil), http.StatusOK)
	itemD2 := arrayField(t, listD2, "items")[0].(map[string]any)
	if itemD2["status"] != "credited" || itemD2["canCancel"] != false || itemD2["canPay"] != false {
		t.Errorf("D credited item = %v, want credited/no actions", itemD2)
	}
	if _, has := itemD2["checkoutUrl"]; has {
		t.Errorf("credited order still exposes checkoutUrl: %v", itemD2)
	}
	if _, ok := itemD2["creditedAt"].(string); !ok {
		t.Errorf("credited order missing creditedAt: %v", itemD2)
	}

	// --- Expired order -> 409 and no checkoutUrl (PAY order link exists) ---
	if _, err := f.pool.Exec(context.Background(),
		`UPDATE chat_recharge_orders SET status = 'expired', closed_reason = 'expired' WHERE id = $1::uuid`, orderAID); err != nil {
		t.Fatalf("mark A expired: %v", err)
	}
	if res := envA.do(t, http.MethodPost, "/api/me/orders/"+orderAID+"/cancel", "", nil); res.status != http.StatusConflict {
		t.Fatalf("A cancel expired order status = %d, want 409 (body %s)", res.status, res.body)
	}
	if got := f.orderStatusByID(t, orderAID); got != "expired" {
		t.Errorf("A status after 409 = %s, want expired", got)
	}

	// --- Pagination: A now has 4 orders (orderA expired + 3 inserted rows) ---
	extraIDs := []string{randomUUIDv7Style(t), randomUUIDv7Style(t), randomUUIDv7Style(t)}
	for i, id := range extraIDs {
		// oldest first in extraIDs: -30m, -20m, -10m
		minutes := 30 - i*10
		if _, err := f.pool.Exec(context.Background(), `
			INSERT INTO chat_recharge_orders (
				id, account_id, product_id, product_name, product_category, credits_cents, price_cents,
				pay_app_id, status, created_at, cancelled_at, closed_reason
			) VALUES ($1::uuid, $2::uuid, $3::uuid, '100 积分', 'chat-points', 100, 1000,
			          $4::uuid, 'cancelled', now() - make_interval(mins => $5), now() - make_interval(mins => $5), 'user_cancelled')`,
			id, acctA, productID, f.appID, minutes); err != nil {
			t.Fatalf("insert pagination order %d: %v", i, err)
		}
	}

	pageRes := envA.do(t, http.MethodGet, "/api/me/orders?limit=2&offset=0", "", nil)
	if pageRes.status != http.StatusOK {
		t.Fatalf("page1 status = %d (body %s)", pageRes.status, pageRes.body)
	}
	page1 := decode(t, pageRes.body)
	if total := numberField(t, page1, "total"); total != 4 {
		t.Errorf("page1 total = %v, want 4 (body %s)", total, pageRes.body)
	}
	if limit := numberField(t, page1, "limit"); limit != 2 {
		t.Errorf("page1 limit = %v, want 2", limit)
	}
	if offset := numberField(t, page1, "offset"); offset != 0 {
		t.Errorf("page1 offset = %v, want 0", offset)
	}
	page1Items := arrayField(t, page1, "items")
	if len(page1Items) != 2 {
		t.Fatalf("page1 items = %d, want 2", len(page1Items))
	}
	// Newest first: orderA (created ~now), then extraIDs[2] (-10m).
	if got := page1Items[0].(map[string]any)["id"]; got != orderAID {
		t.Errorf("page1[0].id = %v, want %s (newest first)", got, orderAID)
	}
	if got := page1Items[1].(map[string]any)["id"]; got != extraIDs[2] {
		t.Errorf("page1[1].id = %v, want %s", got, extraIDs[2])
	}
	page2 := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders?limit=2&offset=2", "", nil), http.StatusOK)
	page2Items := arrayField(t, page2, "items")
	if len(page2Items) != 2 || page2Items[0].(map[string]any)["id"] != extraIDs[1] || page2Items[1].(map[string]any)["id"] != extraIDs[0] {
		t.Errorf("page2 items = %v, want [%s %s]", page2Items, extraIDs[1], extraIDs[0])
	}
	page3 := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders?limit=10&offset=4", "", nil), http.StatusOK)
	if items := arrayField(t, page3, "items"); len(items) != 0 {
		t.Errorf("page3 items = %d, want 0", len(items))
	}
	if _, ok := page3["items"].([]any); !ok {
		t.Errorf("page3 items is not an array (must be non-nil): %s", page3)
	}
	// Empty page must still be a JSON array, never null.
	emptyRes := envA.do(t, http.MethodGet, "/api/me/orders?limit=10&offset=99", "", nil)
	emptyBody := assertStatus(t, emptyRes, http.StatusOK)
	if _, ok := emptyBody["items"].([]any); !ok {
		t.Errorf("empty page items = %v, want [] not null", emptyBody["items"])
	}

	// Default limit 20; limit=0 -> 20; >50 clamps to 50.
	def := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders", "", nil), http.StatusOK)
	if got := numberField(t, def, "limit"); got != 20 {
		t.Errorf("default limit = %v, want 20", got)
	}
	if got := numberField(t, def, "offset"); got != 0 {
		t.Errorf("default offset = %v, want 0", got)
	}
	if got := numberField(t, def, "total"); got != 4 {
		t.Errorf("default total = %v, want 4", got)
	}
	zero := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders?limit=0", "", nil), http.StatusOK)
	if got := numberField(t, zero, "limit"); got != 20 {
		t.Errorf("limit=0 -> %v, want 20", got)
	}
	clamped := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders?limit=100", "", nil), http.StatusOK)
	if got := numberField(t, clamped, "limit"); got != 50 {
		t.Errorf("limit=100 -> %v, want 50 (clamped)", got)
	}
	if items := arrayField(t, clamped, "items"); len(items) != 4 {
		t.Errorf("limit=100 items = %d, want 4", len(items))
	}

	// Invalid limit/offset -> 400 E_VALIDATION.
	for _, query := range []string{"limit=-1", "limit=abc", "limit=1.5", "offset=-1", "offset=abc", "offset=1.5"} {
		res := envA.do(t, http.MethodGet, "/api/me/orders?"+query, "", nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("query %q status = %d, want 400 (body %s)", query, res.status, res.body)
			continue
		}
		body := decode(t, res.body)
		if body["code"] != "E_VALIDATION" {
			t.Errorf("query %q code = %v, want E_VALIDATION", query, body["code"])
		}
	}

	// Full list leaks no PAY internals in any item.
	fullList := assertStatus(t, envA.do(t, http.MethodGet, "/api/me/orders?limit=50", "", nil), http.StatusOK)
	for _, raw := range arrayField(t, fullList, "items") {
		item := raw.(map[string]any)
		for _, key := range []string{"payOrderId", "merchantOrderNo", "idempotencyKey", "payAppId", "channelId", "accountId"} {
			if _, ok := item[key]; ok {
				t.Errorf("list item leaked PAY-internal field %q: %v", key, item)
			}
		}
	}
}

// TestMeOrdersWithoutPayStore proves the list still works when the PAY store is
// unconfigured (no AUTH_SECRET): orders come from chat_recharge_orders, the
// checkoutUrl is omitted, canPay is false, and cancel answers 503.
func TestMeOrdersWithoutPayStore(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999": "https://qr.alipay.com/fkx0000000000000000231",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	userName := "rnilme" + suffix
	accountID, chatToken := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	order := meOrdersCreateChatOrder(t, f.env, chatToken, productID)
	orderID := stringField(t, order, "id")
	if order["status"] != "pending" {
		t.Fatalf("seed order = %v, want pending", order)
	}

	// Same pool, but AuthSecret empty -> the PAY store is nil.
	provider := testChatOIDCProvider(t, f.pool)
	noPayEnv := newTestEnv(t, f.pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = "" // newTestEnv defaults a secret; this test needs the PAY store disabled
		cfg.SMSAllowLoopback = true
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com"}
		cfg.OIDC = provider
		cfg.HiveOrigin = "https://hive.fde2e.com"
		cfg.PayPublicURL = "https://pay.fde2e.com"
	})
	loginOK(t, noPayEnv, userName, "recharge user password 123")

	res := noPayEnv.do(t, http.MethodGet, "/api/me/orders", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("list without pay status = %d, want 200 (body %s)", res.status, res.body)
	}
	body := decode(t, res.body)
	items := arrayField(t, body, "items")
	if len(items) != 1 {
		t.Fatalf("list without pay items = %d, want 1", len(items))
	}
	item := items[0].(map[string]any)
	if item["id"] != orderID || item["status"] != "pending" {
		t.Fatalf("list without pay item = %v, want pending %s", item, orderID)
	}
	if cu, _ := item["checkoutUrl"].(string); cu != "" {
		t.Errorf("unconfigured PAY checkoutUrl = %q, want empty", item["checkoutUrl"])
	}
	if item["canCancel"] != true || item["canPay"] != false {
		t.Errorf("unconfigured PAY flags = canCancel %v canPay %v, want true/false", item["canCancel"], item["canPay"])
	}

	// Cancel without PAY store -> 503 pay_not_configured and the order is untouched.
	cancelRes := noPayEnv.do(t, http.MethodPost, "/api/me/orders/"+orderID+"/cancel", "", nil)
	if cancelRes.status != http.StatusServiceUnavailable {
		t.Fatalf("cancel without pay status = %d, want 503 (body %s)", cancelRes.status, cancelRes.body)
	}
	cancelBody := decode(t, cancelRes.body)
	if code, _ := cancelBody["code"].(string); code != "pay_not_configured" {
		t.Errorf("cancel without pay code = %q, want pay_not_configured", code)
	}
	if got := f.orderStatusByID(t, orderID); got != "pending" {
		t.Errorf("order status after 503 = %s, want pending", got)
	}
	// No me.order.cancelled audit row was written.
	if n := countRows(t, f.pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'me.order.cancelled'`, accountID); n != 0 {
		t.Errorf("503 cancel wrote %d audit rows, want 0", n)
	}
}

func meOrdersAccountID(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM accounts WHERE username = $1`, username).Scan(&id); err != nil {
		t.Fatalf("lookup account %s: %v", username, err)
	}
	return id
}
