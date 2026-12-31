package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// rechargeServerEnv builds a Server (not started) plus an httptest client on
// the same handler, so tests can run the queue sweeper on the same instance
// the HTTP client talks to.
func rechargeServerEnv(t *testing.T, pool *pgxpool.Pool) (*testEnv, *httpapi.Server) {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	provider := testChatOIDCProvider(t, pool)
	cfg := httpapi.Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		SessionTTL:        time.Hour,
		CookieSecure:      false,
		AuthSecret:        testAuthSecret,
		SMSAllowLoopback:  true,
		ChatClientOrigins: []string{"https://chat.fde2e.com", "http://localhost:8090"},
		OIDC:              provider,
		HiveOrigin:        "https://hive.fde2e.com",
		PayPublicURL:      "https://pay.fde2e.com",
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httpapi.New(cfg, pool, logger)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	env := &testEnv{server: ts, client: ts.Client(), pool: pool, oidc: cfg.OIDC}
	return env, server
}

func wsRechargeURL(env *testEnv) string {
	return "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/chat/recharge/ws"
}

func TestChatRechargeQueueLifecycleAndSweep(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	env, srv := rechargeServerEnv(t, f.pool)
	f.env = env // switch the fixture to the server-backed env for sweeps
	f.enableRecharge(t, nil)
	// Pool: only 999 (lucky red packet -1) and 1000 configured -> two slots.
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000101",
		"1000": "https://qr.alipay.com/fkx0000000000000000102",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")

	userA := "rqa" + suffix
	acctA, tokenA := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userA, 0)
	userB := "rqb" + suffix
	_, tokenB := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userB, 0)
	userC := "rqc" + suffix
	_, tokenC := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userC, 0)
	_ = acctA

	// A: first order picks the lucky-red-packet amount 999 (negative tail first).
	resA := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenA))
	if resA.status != http.StatusCreated {
		t.Fatalf("user A order status = %d (body %s)", resA.status, resA.body)
	}
	orderA := objectField(t, decode(t, resA.body), "order")
	if orderA["status"] != "pending" || orderA["payableCents"] != float64(999) || orderA["tailCents"] != float64(-1) {
		t.Fatalf("A order = %v, want pending/999/-1", orderA)
	}
	if cu, _ := orderA["checkoutUrl"].(string); !strings.HasPrefix(cu, "https://pay.fde2e.com/checkout/") {
		t.Errorf("A checkoutUrl = %v", orderA["checkoutUrl"])
	}
	orderAID := stringField(t, orderA, "id")
	payAID := stringField(t, orderA, "payOrderId")

	// B: second order picks 1000.
	resB := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenB))
	if resB.status != http.StatusCreated {
		t.Fatalf("user B order status = %d (body %s)", resB.status, resB.body)
	}
	orderB := objectField(t, decode(t, resB.body), "order")
	if orderB["status"] != "pending" || orderB["payableCents"] != float64(1000) {
		t.Fatalf("B order = %v, want pending/1000", orderB)
	}

	// C: pool exhausted -> queued (no checkoutUrl, no pay order).
	resC := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenC))
	if resC.status != http.StatusCreated {
		t.Fatalf("user C order status = %d (body %s)", resC.status, resC.body)
	}
	orderC := objectField(t, decode(t, resC.body), "order")
	if orderC["status"] != "queued" {
		t.Fatalf("C order = %v, want queued without pay order", orderC)
	}
	if cu, _ := orderC["checkoutUrl"].(string); cu != "" {
		t.Errorf("C queued checkoutUrl = %v, want empty", orderC["checkoutUrl"])
	}
	if po, _ := orderC["payOrderId"].(string); po != "" {
		t.Errorf("C queued payOrderId = %v, want empty", orderC["payOrderId"])
	}
	orderCID := stringField(t, orderC, "id")

	// Queue must not be assigned before the 2-minute recycle point.
	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC().Add(30*time.Second))
	if got := f.orderStatusByID(t, orderCID); got != "queued" {
		t.Fatalf("C status after 30s sweep = %s, want queued", got)
	}
	if got := f.orderStatusByID(t, orderAID); got != "pending" {
		t.Fatalf("A status after 30s sweep = %s, want pending", got)
	}

	// At t+3min (>2min recycle point), the earliest paying order A is recycled
	// and its amount (999) is handed to the waiting C in the same sweep.
	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC().Add(3*time.Minute))
	if got := f.orderStatusByID(t, orderAID); got != "cancelled" {
		t.Fatalf("A status after 3min sweep = %s, want cancelled (recycled)", got)
	}
	var reason string
	if err := f.pool.QueryRow(context.Background(), `SELECT closed_reason FROM chat_recharge_orders WHERE id = $1::uuid`, orderAID).Scan(&reason); err != nil || reason != "recycled" {
		t.Fatalf("A closed_reason = %q (%v), want recycled", reason, err)
	}
	// A's PAY order is closed and its slot released with zero cooldown.
	var payStatus, payCheckout string
	if err := f.pool.QueryRow(context.Background(), `SELECT payment_status, checkout_status FROM pay_orders WHERE id = $1::uuid`, payAID).Scan(&payStatus, &payCheckout); err != nil {
		t.Fatalf("load A pay order: %v", err)
	}
	if payStatus != "UNPAID" || payCheckout != "CLOSED" {
		t.Errorf("A pay order = %s/%s, want UNPAID/CLOSED", payStatus, payCheckout)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM pay_payment_slots WHERE order_id = $1::uuid AND released_at IS NOT NULL AND cooling_until = released_at`, payAID); n != 1 {
		t.Errorf("A slot zero-cooldown release rows = %d, want 1", n)
	}
	// C became pending with the recycled amount 999 and a checkout link.
	var cStatus string
	var cPayable *int64
	if err := f.pool.QueryRow(context.Background(), `SELECT status, payable_cents FROM chat_recharge_orders WHERE id = $1::uuid`, orderCID).Scan(&cStatus, &cPayable); err != nil {
		t.Fatalf("load C order: %v", err)
	}
	if cStatus != "pending" || cPayable == nil || *cPayable != 999 {
		t.Fatalf("C order after recycle = status %s payable %v, want pending/999", cStatus, cPayable)
	}
	currentC := assertStatus(t, f.env.doAnon(t, http.MethodGet, "/api/chat/recharge/orders/current", "", tradeAuthHeaders(tokenC)), http.StatusOK)
	currentCOrder, _ := currentC["order"].(map[string]any)
	if currentCOrder == nil || currentCOrder["status"] != "pending" {
		t.Fatalf("C current order = %v, want pending with checkoutUrl", currentC)
	}
	if cu, _ := currentCOrder["checkoutUrl"].(string); !strings.HasPrefix(cu, "https://pay.fde2e.com/checkout/") {
		t.Fatalf("C current checkoutUrl = %v", currentCOrder["checkoutUrl"])
	}
	// Only the EARLIEST pending order per product is recycled: B's pending
	// order is past the 2-minute point too but stays pending (review P2-1).
	if got := f.orderStatusByID(t, stringField(t, orderB, "id")); got != "pending" {
		t.Fatalf("B status after 3min sweep = %s, want pending (only earliest recycled)", got)
	}

	// Cancel C's pending order: closes PAY order, releases amount immediately,
	// and allows another user to take it right away (no cooldown).
	cancelRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders/"+orderCID+"/cancel", "", tradeAuthHeaders(tokenC))
	if cancelRes.status != http.StatusOK {
		t.Fatalf("cancel C status = %d (body %s)", cancelRes.status, cancelRes.body)
	}
	if st := f.orderStatusByID(t, orderCID); st != "cancelled" {
		t.Fatalf("C status after cancel = %s, want cancelled", st)
	}
	// Cancelling again -> 409.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders/"+orderCID+"/cancel", "", tradeAuthHeaders(tokenC)); res.status != http.StatusConflict {
		t.Errorf("cancel cancelled order status = %d, want 409 (body %s)", res.status, res.body)
	}
	// C can now create a new order on the freed 999 amount.
	resC2 := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenC))
	if resC2.status != http.StatusCreated {
		t.Fatalf("C re-order status = %d (body %s)", resC2.status, resC2.body)
	}
	orderC2 := objectField(t, decode(t, resC2.body), "order")
	if orderC2["status"] != "pending" || orderC2["payableCents"] != float64(999) {
		t.Fatalf("C re-order = %v, want pending/999 (freed amount reused immediately)", orderC2)
	}

	// 5-minute expiry: advance past expires_at of B (still pending) and C2 ->
	// expired, PAY orders closed, amounts released with zero cooldown.
	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC().Add(6*time.Minute))
	if got := f.orderStatusByID(t, stringField(t, orderB, "id")); got != "expired" {
		t.Fatalf("B status after 6min sweep = %s, want expired", got)
	}
	var bPayCheckout string
	if err := f.pool.QueryRow(context.Background(), `SELECT checkout_status FROM pay_orders WHERE id = $1::uuid`, stringField(t, orderB, "payOrderId")).Scan(&bPayCheckout); err != nil || bPayCheckout != "CLOSED" {
		t.Fatalf("B pay order checkout = %q (%v), want CLOSED", bPayCheckout, err)
	}
	if got := f.orderStatusByID(t, stringField(t, orderC2, "id")); got != "expired" {
		t.Fatalf("C2 status after 6min sweep = %s, want expired", got)
	}
	// A fresh pending order for user B after all slots were freed proves the
	// freed amount is reusable, then expires at the next sweep (end to end).
	resB2 := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenB))
	if resB2.status != http.StatusCreated {
		t.Fatalf("B re-order status = %d (body %s)", resB2.status, resB2.body)
	}
	orderB2 := objectField(t, decode(t, resB2.body), "order")
	if orderB2["status"] != "pending" || orderB2["payableCents"] != float64(999) {
		t.Fatalf("B re-order = %v, want pending/999", orderB2)
	}
	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC().Add(6*time.Minute))
	if got := f.orderStatusByID(t, stringField(t, orderB2, "id")); got != "expired" {
		t.Fatalf("B2 status after 6min sweep = %s, want expired", got)
	}
	// History list includes the expired/cancelled orders newest first.
	list := assertStatus(t, f.env.doAnon(t, http.MethodGet, "/api/chat/recharge/orders?limit=10", "", tradeAuthHeaders(tokenB)), http.StatusOK)
	items, _ := list["items"].([]any)
	if len(items) < 1 {
		t.Fatalf("history items empty: %v", list)
	}
	firstItem, _ := items[0].(map[string]any)
	if firstItem == nil || firstItem["status"] != "expired" {
		t.Errorf("B latest history item = %v, want expired", items[0])
	}
}

func TestChatRechargeOrderReplaceAndConflict(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000111",
		"1000": "https://qr.alipay.com/fkx0000000000000000112",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	otherProduct := f.createProduct(t, "500 积分", 5000, 500, "chat-points")
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000111",
		"1000": "https://qr.alipay.com/fkx0000000000000000112",
		"4999": "https://qr.alipay.com/fkx0000000000000000113",
	})
	userName := "rqr" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	first := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(token))
	if first.status != http.StatusCreated {
		t.Fatalf("first order status = %d (body %s)", first.status, first.body)
	}
	firstOrder := objectField(t, decode(t, first.body), "order")
	firstID := stringField(t, firstOrder, "id")
	firstPayID := stringField(t, firstOrder, "payOrderId")

	// Second create without replace -> 409 with details.activeOrder summary.
	conflict := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(token))
	if conflict.status != http.StatusConflict {
		t.Fatalf("second create status = %d, want 409 (body %s)", conflict.status, conflict.body)
	}
	cb := decode(t, conflict.body)
	details, _ := cb["details"].(map[string]any)
	active, _ := details["activeOrder"].(map[string]any)
	if active == nil || active["id"] != firstID {
		t.Errorf("409 details.activeOrder = %v, want first order %s", details, firstID)
	} else if cu, _ := active["checkoutUrl"].(string); cu == "" {
		t.Errorf("409 activeOrder checkoutUrl missing: %v", active)
	}

	// replace=true cancels the old order and creates a new one (different product).
	replaced := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": otherProduct, "replace": true}), tradeAuthHeaders(token))
	if replaced.status != http.StatusCreated {
		t.Fatalf("replace create status = %d (body %s)", replaced.status, replaced.body)
	}
	newOrder := objectField(t, decode(t, replaced.body), "order")
	if newOrder["status"] != "pending" || newOrder["payableCents"] != float64(4999) {
		t.Fatalf("replaced order = %v, want pending/4999", newOrder)
	}
	if st := f.orderStatusByID(t, firstID); st != "cancelled" {
		t.Fatalf("old order status after replace = %s, want cancelled", st)
	}
	var oldReason string
	if err := f.pool.QueryRow(context.Background(), `SELECT closed_reason FROM chat_recharge_orders WHERE id = $1::uuid`, firstID).Scan(&oldReason); err != nil || oldReason != "replaced" {
		t.Fatalf("old order closed_reason = %q (%v), want replaced", oldReason, err)
	}
	// Old PAY order closed + slot released immediately: amount 999 is reusable.
	var oldCheckout string
	if err := f.pool.QueryRow(context.Background(), `SELECT checkout_status FROM pay_orders WHERE id = $1::uuid`, firstPayID).Scan(&oldCheckout); err != nil || oldCheckout != "CLOSED" {
		t.Errorf("old pay order checkout = %q (%v), want CLOSED", oldCheckout, err)
	}
}

func TestChatRechargeManualAmountFallback(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	// No amountQrCodes configured: product QR pool is empty.
	productID := f.createProduct(t, "手工金额积分", 1000, 100, "chat-points")
	otherUser := "rqm2" + suffix
	_, otherToken := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, otherUser, 0)
	userName := "rqm" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	// Missing amountCents -> 400 with min/max range details.
	res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(token))
	if res.status != http.StatusBadRequest {
		t.Fatalf("pool-empty without amount status = %d, want 400 (body %s)", res.status, res.body)
	}
	body := decode(t, res.body)
	details, _ := body["details"].(map[string]any)
	if details["minPayableCents"] != float64(990) || details["maxPayableCents"] != float64(1010) || details["manualAmountRequired"] != true {
		t.Errorf("manual amount details = %v, want 990..1010", details)
	}
	// Out-of-range amount -> 400 details.
	resBad := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID, "amountCents": 1200}), tradeAuthHeaders(token))
	if resBad.status != http.StatusBadRequest {
		t.Errorf("out-of-range amount status = %d, want 400 (body %s)", resBad.status, resBad.body)
	}
	// Valid amount creates a pending order locking that exact amount.
	ok := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID, "amountCents": 1003}), tradeAuthHeaders(token))
	if ok.status != http.StatusCreated {
		t.Fatalf("manual amount order status = %d (body %s)", ok.status, ok.body)
	}
	order := objectField(t, decode(t, ok.body), "order")
	if order["status"] != "pending" || order["payableCents"] != float64(1003) || order["tailCents"] != float64(3) {
		t.Fatalf("manual amount order = %v, want pending/1003/tail +3", order)
	}
	// Another user requesting the same amount while it is locked -> 409.
	dup := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID, "amountCents": 1003}), tradeAuthHeaders(otherToken))
	if dup.status != http.StatusConflict {
		t.Errorf("locked amount status = %d, want 409 (body %s)", dup.status, dup.body)
	}
}

func TestChatRechargeWebSocketStateMachine(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	env, srv := rechargeServerEnv(t, f.pool)
	f.env = env
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999": "https://qr.alipay.com/fkx0000000000000000121",
	})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	userA := "rws" + suffix
	_, tokenA := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userA, 0)
	userB := "rwsb" + suffix
	_, tokenB := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userB, 0)

	// Invalid hello token closes with 4401 and sends nothing.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	badConn, _, err := websocket.Dial(ctx, wsRechargeURL(env), nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer badConn.CloseNow()
	sendWS := func(conn *websocket.Conn, payload any) {
		raw, _ := json.Marshal(payload)
		wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer wcancel()
		if werr := conn.Write(wctx, websocket.MessageText, raw); werr != nil {
			t.Fatalf("ws write: %v", werr)
		}
	}
	sendWS(badConn, map[string]any{"type": "hello", "token": "not-a-token"})
	if _, _, rerr := badConn.Read(ctx); rerr == nil {
		t.Fatal("invalid hello returned a message, want close 4401")
	} else {
		var cerr websocket.CloseError
		if !errors.As(rerr, &cerr) || cerr.Code != 4401 {
			t.Fatalf("invalid hello close = %v, want 4401", rerr)
		}
	}

	// User A connects, subscribes -> initial state available.
	connA, _, err := websocket.Dial(ctx, wsRechargeURL(env), nil)
	if err != nil {
		t.Fatalf("dial ws A: %v", err)
	}
	defer connA.CloseNow()
	sendWS(connA, map[string]any{"type": "hello", "token": tokenA})
	sendWS(connA, map[string]any{"type": "subscribe", "productId": productID})
	readState := func(conn *websocket.Conn) map[string]any {
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer rcancel()
		_, data, rerr := conn.Read(rctx)
		if rerr != nil {
			t.Fatalf("ws read: %v", rerr)
		}
		var msg map[string]any
		if jerr := json.Unmarshal(data, &msg); jerr != nil {
			t.Fatalf("ws decode: %v", jerr)
		}
		return msg
	}
	initial := readState(connA)
	if initial["type"] != "recharge.state" || initial["phase"] != "available" {
		t.Fatalf("initial state = %v, want recharge.state/available", initial)
	}
	if initial["qrPoolCount"] != float64(1) || initial["qrPoolAvailable"] != float64(1) {
		t.Errorf("initial pool = %v/%v, want 1/1", initial["qrPoolCount"], initial["qrPoolAvailable"])
	}

	// User B connects & subscribes while pool has 1 free slot; then B takes the
	// only amount -> B gets order_active push; A gets pool_busy push.
	connB, _, err := websocket.Dial(ctx, wsRechargeURL(env), nil)
	if err != nil {
		t.Fatalf("dial ws B: %v", err)
	}
	defer connB.CloseNow()
	sendWS(connB, map[string]any{"type": "hello", "token": tokenB})
	sendWS(connB, map[string]any{"type": "subscribe", "productId": productID})
	if st := readState(connB); st["phase"] != "available" {
		t.Fatalf("B initial state = %v, want available", st)
	}
	resB := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenB))
	if resB.status != http.StatusCreated {
		t.Fatalf("B order status = %d (body %s)", resB.status, resB.body)
	}
	orderB := objectField(t, decode(t, resB.body), "order")
	bState := readState(connB)
	if bState["phase"] != "order_active" {
		t.Fatalf("B state after order = %v, want order_active", bState)
	}
	orderState, _ := bState["order"].(map[string]any)
	if orderState == nil || orderState["payableCents"] != float64(999) || orderState["status"] != "pending" {
		t.Errorf("B pushed order = %v, want pending/payable 999", bState["order"])
	}
	aState := readState(connA)
	if aState["phase"] != "pool_busy" {
		t.Fatalf("A state after B locks pool = %v, want pool_busy", aState)
	}
	if aState["etaAt"] == nil {
		t.Errorf("A pool_busy state missing etaAt: %v", aState)
	}

	// A orders -> queued (pool full), receives queued/queue_head_soon push.
	resA := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenA))
	if resA.status != http.StatusCreated {
		t.Fatalf("A queued order status = %d (body %s)", resA.status, resA.body)
	}
	aQueued := readState(connA)
	t.Logf("A queued state: %v", aQueued)
	if aQueued["phase"] != "queued" && aQueued["phase"] != "queue_head_soon" {
		t.Fatalf("A state after queue = %v, want queued/queue_head_soon", aQueued)
	}
	if aQueued["position"] != float64(1) {
		t.Errorf("A queue position = %v, want 1", aQueued["position"])
	}
	// Because the only active order's recycle point is 2 minutes away, A is
	// queued (not queue_head_soon) with an etaAt.
	if aQueued["phase"] != "queued" {
		t.Fatalf("A phase = %v, want queued (eta 2min away)", aQueued["phase"])
	}
	if aQueued["etaSeconds"] == nil || aQueued["etaSeconds"].(float64) < 100 {
		t.Errorf("A etaSeconds = %v, want ~120", aQueued["etaSeconds"])
	}

	// Move B's pending order back so its 2-minute recycle point is ~3 seconds
	// away, then run one sweep tick: the queue head A must receive a fresh
	// queue_head_soon state (etaSeconds 1..5) without any assignment happening.
	if _, err := f.pool.Exec(context.Background(), `
		UPDATE chat_recharge_orders
		   SET activated_at = now() - interval '117 seconds',
		       expires_at = now() - interval '117 seconds' + interval '300 seconds'
		 WHERE id = $1::uuid`, stringField(t, orderB, "id")); err != nil {
		t.Fatalf("shift B activation: %v", err)
	}
	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC())
	headState := map[string]any{}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rctx, rcancel := context.WithTimeout(context.Background(), 1*time.Second)
		_, data, rerr := connA.Read(rctx)
		rcancel()
		if rerr != nil {
			break
		}
		var msg map[string]any
		if json.Unmarshal(data, &msg) == nil && msg["type"] == "recharge.state" {
			headState = msg
			if msg["phase"] == "queue_head_soon" {
				break
			}
		}
	}
	if headState["phase"] != "queue_head_soon" {
		t.Fatalf("queue head state after sweep tick = %v, want queue_head_soon", headState)
	}
	if secs, _ := headState["etaSeconds"].(float64); secs < 1 || secs > 5 {
		t.Errorf("queue_head_soon etaSeconds = %v, want 1..5", headState["etaSeconds"])
	}
}
