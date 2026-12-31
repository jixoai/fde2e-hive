package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestChatRechargeConcurrentSameIdempotencyKey covers review P0-1: concurrent
// creates with the same idempotency key must all succeed as replay (200) of
// one pending order, keep the shared PAY order OPEN, and never leave a
// pending recharge order bound to a CLOSED PAY order.
func TestChatRechargeConcurrentSameIdempotencyKey(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000201",
		"1000": "https://qr.alipay.com/fkx0000000000000000202",
	})
	productID := f.createProduct(t, "并发积分", 1000, 100, "chat-points")
	userName := "rconc" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	for round := 0; round < 5; round++ {
		// Cancel the previous round's order so each round starts clean.
		if round > 0 {
			cur := assertStatus(t, f.env.doAnon(t, http.MethodGet, "/api/chat/recharge/orders/current", "", tradeAuthHeaders(token)), http.StatusOK)
			if order, _ := cur["order"].(map[string]any); order != nil {
				assertStatus(t, f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders/"+stringField(t, order, "id")+"/cancel", "", tradeAuthHeaders(token)), http.StatusOK)
			}
		}
		key := "concurrent-" + suffix + "-" + string(rune('a'+round))
		body := mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": key})
		const workers = 4
		results := make([]httpResult, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				results[i] = f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", body, tradeAuthHeaders(token))
			}(i)
		}
		close(start)
		wg.Wait()
		var orderID string
		for i, res := range results {
			if res.status != http.StatusCreated && res.status != http.StatusOK {
				t.Fatalf("round %d worker %d status = %d (body %s), want 200/201", round, i, res.status, res.body)
			}
			got := stringField(t, objectField(t, decode(t, res.body), "order"), "id")
			if orderID == "" {
				orderID = got
			} else if got != orderID {
				t.Fatalf("round %d worker %d returned order %s, want shared %s", round, i, got, orderID)
			}
		}
		if n := countRows(t, f.pool, `SELECT count(*) FROM chat_recharge_orders WHERE idempotency_key = $1`, key); n != 1 {
			t.Fatalf("round %d recharge orders for key = %d, want 1", round, n)
		}
		var status, checkout string
		if err := f.pool.QueryRow(context.Background(), `
			SELECT r.status, o.checkout_status
			  FROM chat_recharge_orders r JOIN pay_orders o ON o.id = r.pay_order_id
			 WHERE r.id = $1::uuid`, orderID).Scan(&status, &checkout); err != nil {
			t.Fatalf("round %d load order: %v", round, err)
		}
		if status != "pending" || checkout != "OPEN" {
			t.Fatalf("round %d order = %s / pay %s, want pending / OPEN (P0-1 regression)", round, status, checkout)
		}
	}
}

// TestChatRechargeReplaceKeepsOrderOnValidationFailure covers review P1-1:
// replace=true must not cancel the old order when the new request fails its
// own validation (pool empty without amountCents).
func TestChatRechargeReplaceKeepsOrderOnValidationFailure(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000211"})
	productID := f.createProduct(t, "替换校准积分", 1000, 100, "chat-points")
	otherProduct := f.createProduct(t, "替换无池积分", 5000, 500, "chat-points")
	userName := "rrep" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	firstRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(token))
	if firstRes.status != http.StatusCreated {
		t.Fatalf("first order status = %d (body %s)", firstRes.status, firstRes.body)
	}
	firstOrder := objectField(t, decode(t, firstRes.body), "order")
	firstID := stringField(t, firstOrder, "id")
	firstPayID := stringField(t, firstOrder, "payOrderId")

	// otherProduct has no QR pool in range (4999 not configured): replace
	// without amountCents -> 400 and the old pending order stays intact.
	failed := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": otherProduct, "replace": true}), tradeAuthHeaders(token))
	if failed.status != http.StatusBadRequest {
		t.Fatalf("replace without amount status = %d, want 400 (body %s)", failed.status, failed.body)
	}
	if got := f.orderStatusByID(t, firstID); got != "pending" {
		t.Fatalf("old order status after failed replace = %s, want pending", got)
	}
	var checkout string
	if err := f.pool.QueryRow(context.Background(), `SELECT checkout_status FROM pay_orders WHERE id = $1::uuid`, firstPayID).Scan(&checkout); err != nil || checkout != "OPEN" {
		t.Fatalf("old pay order checkout = %q (%v), want OPEN", checkout, err)
	}

	// A successful replace on the same product reuses the replaced order's
	// own amount (999) instead of seeing it as busy.
	replaced := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "replace": true}), tradeAuthHeaders(token))
	if replaced.status != http.StatusCreated {
		t.Fatalf("replace on same product status = %d, want 201 (body %s)", replaced.status, replaced.body)
	}
	newOrder := objectField(t, decode(t, replaced.body), "order")
	if newOrder["status"] != "pending" || newOrder["payableCents"] != float64(999) {
		t.Fatalf("replaced order = %v, want pending/999", newOrder)
	}
}

// TestChatRechargeQueueUsesSnapshotPriceAfterReprice covers review P1-2: a
// queued order activated after the product was repriced must create its PAY
// order at the snapshot price so the webhook amount check can credit it.
func TestChatRechargeQueueUsesSnapshotPriceAfterReprice(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	env, srv := rechargeServerEnv(t, f.pool)
	f.env = env
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000221"})
	productID := f.createProduct(t, "改价积分", 1000, 100, "chat-points")
	userA := "rqpa" + suffix
	_, tokenA := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userA, 0)
	userB := "rqpb" + suffix
	_, tokenB := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userB, 0)

	resA := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenA))
	if resA.status != http.StatusCreated {
		t.Fatalf("A order status = %d (body %s)", resA.status, resA.body)
	}
	resB := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": productID}), tradeAuthHeaders(tokenB))
	if resB.status != http.StatusCreated {
		t.Fatalf("B order status = %d (body %s)", resB.status, resB.body)
	}
	orderB := objectField(t, decode(t, resB.body), "order")
	if orderB["status"] != "queued" {
		t.Fatalf("B order = %v, want queued", orderB)
	}
	orderBID := stringField(t, orderB, "id")

	// Reprice the product to 5000 while B waits in the queue, and configure a
	// matching 4999 code so the live-price candidates would differ from the
	// snapshot candidates (999).
	assertStatus(t, f.adminEnv.do(t, http.MethodPut, "/api/pay/products/"+productID,
		mustJSON(t, map[string]any{"priceCents": 5000}), nil), http.StatusOK)
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000221",
		"4999": "https://qr.alipay.com/fkx0000000000000000222",
	})

	srv.RunRechargeQueueSweepOnce(context.Background(), time.Now().UTC().Add(3*time.Minute))
	if got := f.orderStatusByID(t, orderBID); got != "pending" {
		t.Fatalf("B status after sweep = %s, want pending", got)
	}
	var price, requested, payable int64
	var payRequested, payPayable int64
	if err := f.pool.QueryRow(context.Background(), `
		SELECT r.price_cents, r.requested_amount_cents, r.payable_cents, o.requested_cents, o.payable_cents
		  FROM chat_recharge_orders r JOIN pay_orders o ON o.id = r.pay_order_id
		 WHERE r.id = $1::uuid`, orderBID).Scan(&price, &requested, &payable, &payRequested, &payPayable); err != nil {
		t.Fatalf("load activated B order: %v", err)
	}
	if price != 1000 || requested != 1000 || payRequested != 1000 {
		t.Fatalf("activated order price/requested/pay-requested = %d/%d/%d, want 1000/1000/1000 (snapshot price)", price, requested, payRequested)
	}
	if payable != 999 || payPayable != 999 {
		t.Fatalf("activated payable = %d/%d, want 999/999", payable, payPayable)
	}
	// Webhook range check uses row.price_cents ±10: 999 is inside 990..1010.
	if payable < price-10 || payable > price+10 {
		t.Fatalf("payable %d outside snapshot price range %d..%d", payable, price-10, price+10)
	}
}

// TestChatRechargeWSSubscribeReplaceAndPing covers review P1-3: a second
// subscribe replaces the first, ping answers pong, and the connection stays
// readable while pushes flow.
func TestChatRechargeWSSubscribeReplaceAndPing(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	env, _ := rechargeServerEnv(t, f.pool)
	f.env = env
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{
		"999":  "https://qr.alipay.com/fkx0000000000000000231",
		"4999": "https://qr.alipay.com/fkx0000000000000000232",
	})
	product1 := f.createProduct(t, "WS 一号", 1000, 100, "chat-points")
	product2 := f.createProduct(t, "WS 二号", 5000, 500, "chat-points")
	userName := "rwsp" + suffix
	_, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsRechargeURL(env), nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()
	sendWS := func(payload any) {
		raw, _ := json.Marshal(payload)
		wctx, wcancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer wcancel()
		if werr := conn.Write(wctx, websocket.MessageText, raw); werr != nil {
			t.Fatalf("ws write: %v", werr)
		}
	}
	readMsg := func() map[string]any {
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
	readStateFor := func(productID string) map[string]any {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			msg := readMsg()
			if msg["type"] == "recharge.state" && msg["productId"] == productID {
				return msg
			}
		}
		t.Fatalf("no recharge.state for product %s", productID)
		return nil
	}

	sendWS(map[string]any{"type": "hello", "token": token})
	sendWS(map[string]any{"type": "subscribe", "productId": product1})
	first := readStateFor(product1)
	if first["phase"] != "available" {
		t.Fatalf("first state = %v, want available", first)
	}
	// Replace the subscription: the second product's initial state must flow.
	sendWS(map[string]any{"type": "subscribe", "productId": product2})
	second := readStateFor(product2)
	if second["phase"] != "available" || second["qrPoolCount"] != float64(1) {
		t.Fatalf("replaced subscription state = %v, want available with 1 pool", second)
	}
	// Ping must answer pong without closing the socket.
	sendWS(map[string]any{"type": "ping"})
	gotPong := false
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		msg := readMsg()
		if msg["type"] == "pong" {
			gotPong = true
			break
		}
	}
	if !gotPong {
		t.Fatal("ping did not receive pong")
	}
	// A push for the new subscription still arrives after ping (connection alive).
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders", mustJSON(t, map[string]any{"productId": product2}), tradeAuthHeaders(token)); res.status != http.StatusCreated {
		t.Fatalf("order status = %d (body %s)", res.status, res.body)
	}
	active := readStateFor(product2)
	if active["phase"] != "order_active" {
		t.Fatalf("state after order = %v, want order_active", active)
	}
}
