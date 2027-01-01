package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jixoai/pay-kit/webhook"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// TestChatRechargeWebhookLedgerUsesBalance proves the recharge credit adds to
// the wallet balance (balance += credits) and records the post-credit balance
// in the ledger (not a cap−used remainder).
func TestChatRechargeWebhookLedgerUsesBalance(t *testing.T) {
	suffix := randomSuffix(t)
	f := newRechargeFixture(t, suffix)
	f.enableRecharge(t, nil)
	f.setAmountQRCodes(t, map[string]string{"999": "https://qr.alipay.com/fkx0000000000000000091"})
	productID := f.createProduct(t, "100 积分", 1000, 100, "chat-points")
	userName := "rrem" + suffix
	accountID, token := rechargeSeedBoundUser(t, f.env, f.pool, f.fake, userName, 0)
	ctx := context.Background()

	// Seed the user's wallet: balance 0, already spent 33 cents. The gateway
	// record mirrors the zero balance (costLeft 0) with used 0.33.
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

	// Create the recharge order.
	createRes := f.env.doAnon(t, http.MethodPost, "/api/chat/recharge/orders",
		mustJSON(t, map[string]any{"productId": productID, "idempotencyKey": "rem-" + suffix}), tradeAuthHeaders(token))
	if createRes.status != http.StatusCreated {
		t.Fatalf("create recharge order status = %d (body %s)", createRes.status, createRes.body)
	}
	order := objectField(t, decode(t, createRes.body), "order")
	orderID := stringField(t, order, "id")
	payOrderID := stringField(t, order, "payOrderId")

	// Confirm the PAY order through the real reconcile path.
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
		ExternalTxnID: "txn-rem-" + suffix, AmountCents: payable,
		OccurredAt: time.Now().UTC(), Direction: "income", Payer: "13800138000",
	}}, time.Now().UTC())
	if entryErr != nil || len(entries) != 1 {
		t.Fatalf("UpsertChannelEntries: %v / %d", entryErr, len(entries))
	}
	if _, err := store.ReconcileOrder(ctx, pay.ReconcileInput{
		OrderID: payOrderID, EntryID: entries[0].ID, OperationID: "op-rem-" + suffix,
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

	// Wallet balance is 100 (old 0 + credits 100); used stays 33; the ledger
	// records the post-credit balance 100 and the gateway limit is
	// (100+33)/100 = 1.33.
	if bal := tradeBalance(t, f.pool, accountID); bal != 100 {
		t.Errorf("balance after credit = %d, want 100", bal)
	}
	if n := countRows(t, f.pool,
		`SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge' AND ref_id = $2 AND delta_cents = 100 AND balance_after_cents = 100`,
		accountID, orderID); n != 1 {
		var gotAfter int
		_ = f.pool.QueryRow(ctx, `SELECT balance_after_cents FROM points_ledger WHERE account_id = $1::uuid AND reason = 'recharge'`, accountID).Scan(&gotAfter)
		t.Errorf("recharge ledger balance_after_cents = %d, want 100 (post-credit balance)", gotAfter)
	}
	if key, ok := tradeFakeKey(t, f.fake, "mk-"+userName); !ok || key.Limit == nil || key.Limit.Cost != 1.33 || key.Off {
		t.Errorf("gateway key after credit = %+v, want total 1.33 on", key)
	}
}
