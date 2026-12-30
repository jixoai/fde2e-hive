package pay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jixoai/pay-kit/epay"
	"github.com/jixoai/pay-kit/webhook"
)

// deliveryServer is a fake webhook receiver that records requests and can be
// scripted per request.
type deliveryServer struct {
	mu       sync.Mutex
	requests []recordedDelivery
	status   func(n int, req recordedDelivery) (int, []byte, http.Header)
	counter  atomic.Int32
}

type recordedDelivery struct {
	Method   string
	Path     string
	RawQuery string
	Headers  map[string]string
	Header   http.Header
	Body     []byte
}

func (d *deliveryServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rec := recordedDelivery{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Body: body, Headers: map[string]string{}}
	for k := range r.Header {
		rec.Headers[k] = r.Header.Get(k)
	}
	rec.Header = r.Header.Clone()
	d.mu.Lock()
	d.requests = append(d.requests, rec)
	statusFn := d.status
	n := int(d.counter.Add(1))
	d.mu.Unlock()
	status, respBody, header := 200, []byte(`{}`), http.Header{}
	if statusFn != nil {
		status, respBody, header = statusFn(n, rec)
	}
	for k, vals := range header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(status)
	_, _ = w.Write(respBody)
}

func (d *deliveryServer) recorded() []recordedDelivery {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]recordedDelivery(nil), d.requests...)
}

// setupDeliverable creates env + channel/app/order/entry and auto-matches so
// one delivery is queued pointing at targetURL.
func setupDeliverable(t *testing.T, targetURL string) (*testEnv, Order, Delivery, *AppCreated) {
	t.Helper()
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "dep-ch")
	app := env.createApp(t, env.acctA, "dep-app")
	env.bind(t, app.App.ID, ch.ID)
	// Point the app notification origin at the fake receiver host; order-level
	// notify_url overrides with the full target path.
	origin := serverOrigin(t, targetURL)
	if _, err := env.store.UpdateApp(ctx, app.App.ID, AppPatch{NotificationOrigin: &origin}, env.actor); err != nil {
		t.Fatalf("UpdateApp origin: %v", err)
	}
	order := env.createOrder(t, app.App.ID, 1234, "DEP-1", nil).Order
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("DEP-TXN", order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("deliveries = %d, %v", len(deliveries), err)
	}
	// Rewrite target URL to the exact receiver path so path assertions work.
	if _, err := env.pool.Exec(ctx, `UPDATE pay_webhook_deliveries SET target_url = $2 WHERE id = $1::uuid`, deliveries[0].ID, targetURL); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE pay_orders SET notify_url = $2 WHERE id = $1::uuid`, order.ID, targetURL); err != nil {
		t.Fatal(err)
	}
	deliveries[0].TargetURL = targetURL
	return env, order, deliveries[0], &app
}

func serverOrigin(t *testing.T, target string) string {
	t.Helper()
	u := strings.TrimPrefix(target, "http://")
	if i := strings.Index(u, "/"); i >= 0 {
		u = u[:i]
	}
	return "https://" + u
}

func TestDeliveryACKAndSignatureVerification(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		eventID := req.Header.Get(webhook.HeaderEventID)
		deliveryID := req.Header.Get(webhook.HeaderDeliveryID)
		ack, _ := webhook.NewAck(eventID, deliveryID)
		body, _ := webhook.EncodeAck(ack)
		return 200, body, http.Header{"Content-Type": []string{"application/json"}}
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	target := srv.URL + "/notify"

	env, order, delivery, app := setupDeliverable(t, target)
	ctx := context.Background()
	processed, err := env.store.ProcessDueDeliveries(ctx, 10, "test-worker")
	if err != nil {
		t.Fatalf("ProcessDueDeliveries: %v", err)
	}
	if processed != 1 {
		t.Fatalf("processed = %d, want 1", processed)
	}
	reqs := ds.recorded()
	if len(reqs) != 1 {
		t.Fatalf("received %d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Method != http.MethodPost || req.Path != "/notify" {
		t.Fatalf("request = %s %s", req.Method, req.Path)
	}
	// Signature verifies with the app's active key secret and binds all five ids.
	secretRaw, err := env.store.signingKeySecret(ctx, app.WebhookKeyID)
	if err != nil {
		t.Fatal(err)
	}
	headers := webhook.HeadersFromMap(req.Headers)
	verified, err := webhook.Verify(webhook.VerifyInput{
		Headers: headers, Body: req.Body, Secret: secretRaw,
	}, webhook.WithVerificationTime(env.now))
	if err != nil {
		t.Fatalf("webhook verify: %v", err)
	}
	if verified.DeliveryID != delivery.ID || verified.EventID != delivery.EventID {
		t.Fatalf("verified ids = %s/%s", verified.DeliveryID, verified.EventID)
	}
	if headers.Attempt != "1" || headers.KeyID != app.WebhookKeyID {
		t.Fatalf("headers attempt=%s key=%s", headers.Attempt, headers.KeyID)
	}
	// Payload parses as the v2 event document.
	ev, err := webhook.ParseEvent(req.Body)
	if err != nil {
		t.Fatalf("ParseEvent: %v", err)
	}
	if ev.EventType != "PAYMENT_CONFIRMED" || ev.OrderID != order.ID || ev.ReceivedAmountCents != order.PayableCents {
		t.Fatalf("event payload = %+v", ev)
	}
	// Tampered body fails verification.
	tampered := append([]byte(nil), req.Body...)
	tampered[len(tampered)-2] ^= 0x01
	if _, err := webhook.Verify(webhook.VerifyInput{Headers: headers, Body: tampered, Secret: secretRaw}, webhook.WithVerificationTime(env.now)); err == nil {
		t.Fatal("tampered body verified")
	}

	got, err := env.store.GetDelivery(ctx, delivery.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != DeliverySucceeded || got.Attempt != 1 || got.LastStatus == nil || *got.LastStatus != 200 {
		t.Fatalf("delivery after ACK = %+v", got)
	}
	if len(got.Ack) == 0 {
		t.Fatal("ACK not recorded")
	}
	// A succeeded delivery can be resent (new delivery_no), within limits.
	resent, err := env.store.ResendDelivery(ctx, delivery.ID, env.actor)
	if err != nil {
		t.Fatalf("ResendDelivery: %v", err)
	}
	if resent.DeliveryNo != 2 || resent.Status != DeliveryQueued || resent.EventID != delivery.EventID {
		t.Fatalf("resent = %+v", resent)
	}
	// Second and third resend succeed, fourth within the hour is rate-limited.
	for i := 0; i < 2; i++ {
		if _, err := env.store.ResendDelivery(ctx, delivery.ID, env.actor); err != nil {
			t.Fatalf("resend %d: %v", i+2, err)
		}
	}
	_, err = env.store.ResendDelivery(ctx, delivery.ID, env.actor)
	assertCode(t, err, CodeRateLimited)
	var pe *Error
	if asPayError(err, &pe) && pe.Status != 429 {
		t.Fatalf("resend limit status = %d, want 429", pe.Status)
	}
	// Next hour allows resend again.
	env.now = env.now.Add(61 * time.Minute)
	if _, err := env.store.ResendDelivery(ctx, delivery.ID, env.actor); err != nil {
		t.Fatalf("resend next hour: %v", err)
	}
}

// setupPlainDelivery creates a deliverable whose target uses https://example.com
// and does not need a local server (tests use DeliveryHTTPClient override or
// expect no network).
func setupPlainDelivery(t *testing.T) (*testEnv, Order, Delivery) {
	t.Helper()
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "plain-ch")
	app := env.createApp(t, env.acctA, "plain-app")
	env.bind(t, app.App.ID, ch.ID)
	order := env.createOrder(t, app.App.ID, 777, "PLAIN-1", nil).Order
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("PLAIN-TXN", order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("deliveries = %d %v", len(deliveries), err)
	}
	return env, order, deliveries[0]
}

func TestDeliveryBackoffDeadAnd4xxTermination(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 500, []byte("oops"), nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	env, _, delivery, _ := setupDeliverable(t, srv.URL+"/notify")
	ctx := context.Background()

	// First attempt: 500 → queued with backoff 5s*2^1 = 10s.
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	d, _ := env.store.GetDelivery(ctx, delivery.ID)
	if d.Status != DeliveryQueued || d.Attempt != 1 || d.LastStatus == nil || *d.LastStatus != 500 {
		t.Fatalf("after 500 = %+v", d)
	}
	if got := d.NextAttemptAt.Sub(env.now); got != 10*time.Second {
		t.Fatalf("backoff after attempt 1 = %v, want 10s", got)
	}
	// Not due before next_attempt_at → not processed.
	env.now = env.now.Add(9 * time.Second)
	if processed, _ := env.store.ProcessDueDeliveries(ctx, 10, "w"); processed != 0 {
		t.Fatalf("processed %d before due", processed)
	}
	// Advance to due; keep failing until dead after 8 attempts.
	for i := 2; i <= 8; i++ {
		d, _ = env.store.GetDelivery(ctx, delivery.ID)
		env.now = d.NextAttemptAt
		if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
			t.Fatal(err)
		}
	}
	d, _ = env.store.GetDelivery(ctx, delivery.ID)
	if d.Status != DeliveryDead || d.Attempt != 8 {
		t.Fatalf("after 8 failures = %+v", d)
	}
	// Backoff caps at 1h: check the delay before the 8th failure was capped.
	// (attempt 7 → 5s*2^7 = 640s > 600s... capped at 1h? 640s > 3600? no. Use formula check.)
	if got := deliveryBackoff(20); got != deliveryBackoffMax {
		t.Fatalf("backoff cap = %v, want %v", got, deliveryBackoffMax)
	}
	// Dead delivery can be manually retried (requeued immediately).
	retried, err := env.store.RetryDelivery(ctx, delivery.ID, env.actor)
	if err != nil {
		t.Fatalf("RetryDelivery: %v", err)
	}
	if retried.Status != DeliveryQueued || retried.NextAttemptAt.After(env.now) {
		t.Fatalf("retried = %+v", retried)
	}
	if env.auditCount(t, "pay.notification.retried", delivery.ID) != 1 {
		t.Fatal("retry audit missing")
	}

	// 4xx (not 429) terminates immediately as dead.
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 400, []byte("bad"), nil
	}
	env.now = env.now.Add(time.Second)
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	d, _ = env.store.GetDelivery(ctx, delivery.ID)
	if d.Status != DeliveryDead || d.Attempt != 9 {
		t.Fatalf("after 4xx = %+v", d)
	}
	// 429 is retryable and honors Retry-After (fresh delivery so attempts stay < 8).
	ds2 := &deliveryServer{}
	ds2.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 429, []byte("slow"), http.Header{"Retry-After": []string{"120"}}
	}
	srv2 := httptest.NewServer(ds2)
	defer srv2.Close()
	env2, _, delivery2, _ := setupDeliverable(t, srv2.URL+"/notify")
	if _, err := env2.store.ProcessDueDeliveries(context.Background(), 10, "w"); err != nil {
		t.Fatal(err)
	}
	d2, _ := env2.store.GetDelivery(context.Background(), delivery2.ID)
	if d2.Status != DeliveryQueued || d2.Attempt != 1 {
		t.Fatalf("after 429 = %+v", d2)
	}
	if min := env2.now.Add(120 * time.Second); d2.NextAttemptAt.Before(min) {
		t.Fatalf("Retry-After not honored: next=%v want >= %v", d2.NextAttemptAt, min)
	}
}

func TestDeliveryInvalidACKIsRetryable(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 200, []byte(`{"ok":true}`), nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	env, _, delivery, _ := setupDeliverable(t, srv.URL+"/notify")
	if _, err := env.store.ProcessDueDeliveries(context.Background(), 10, "w"); err != nil {
		t.Fatal(err)
	}
	d, _ := env.store.GetDelivery(context.Background(), delivery.ID)
	if d.Status != DeliveryQueued || d.Attempt != 1 || d.LastError == nil || *d.LastError != "ack_invalid" {
		t.Fatalf("invalid ACK handling = %+v", d)
	}
}

func TestDeliverySSRFTargetRejected(t *testing.T) {
	env, _, delivery := setupPlainDelivery(t)
	ctx := context.Background()
	cases := []string{
		"https://127.0.0.1/notify",
		"https://169.254.169.254/latest/meta-data",
		"http://example.com/notify", // non-https
		"https://localhost/notify",  // loopback hostname
		"https://10.0.0.5/notify",   // private
	}
	env.store.AllowLocalhostCallbacks = false
	for _, target := range cases {
		if _, err := env.pool.Exec(ctx, `UPDATE pay_webhook_deliveries SET target_url = $2 WHERE id = $1::uuid`, delivery.ID, target); err != nil {
			t.Fatal(err)
		}
		// Reset status/attempt to queued for each case.
		if _, err := env.pool.Exec(ctx, `UPDATE pay_webhook_deliveries SET status = 'queued', attempt = 0, next_attempt_at = $2, leased_until = NULL WHERE id = $1::uuid`, delivery.ID, env.now); err != nil {
			t.Fatal(err)
		}
		// Process: target must be rejected without dialing, marked dead.
		if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
			t.Fatal(err)
		}
		d, _ := env.store.GetDelivery(ctx, delivery.ID)
		if d.Status != DeliveryDead || d.LastError == nil || *d.LastError != "webhook_target_invalid" {
			t.Fatalf("target %s: delivery = %+v", target, d)
		}
	}
	// Also test the validator directly rejects non-public IPs even with https.
	for _, target := range []string{"https://192.168.1.1/x", "https://[::1]/x", "https://metadata.google.internal/x", "https://localhost/x"} {
		if err := env.store.validateDeliveryTarget(target); err == nil {
			t.Errorf("validateDeliveryTarget(%q) accepted", target)
		}
	}
	// A redirect response must not be followed: 3xx → retry and no second request.
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 302, nil, http.Header{"Location": []string{"http://127.0.0.1:1/evil"}}
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	env.store.AllowLocalhostCallbacks = true
	env.store.DeliveryHTTPClient = &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if _, err := env.pool.Exec(ctx, `UPDATE pay_webhook_deliveries SET target_url = $2, status = 'queued', attempt = 0, next_attempt_at = $3, leased_until = NULL WHERE id = $1::uuid`, delivery.ID, srv.URL+"/notify", env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	if len(ds.recorded()) != 1 {
		t.Fatalf("redirect followed: %d requests", len(ds.recorded()))
	}
	d, _ := env.store.GetDelivery(ctx, delivery.ID)
	if d.Status != DeliveryQueued || d.LastStatus == nil || *d.LastStatus != 302 {
		t.Fatalf("after 3xx = %+v", d)
	}
}

func TestDeliveryLeaseExpiryRecovery(t *testing.T) {
	env, _, delivery := setupPlainDelivery(t)
	ctx := context.Background()
	// Simulate a crashed worker: leased row with expired leased_until.
	if _, err := env.pool.Exec(ctx, `
		UPDATE pay_webhook_deliveries SET status = 'leased', leased_until = $2 WHERE id = $1::uuid`, delivery.ID, env.now.Add(-5*time.Second)); err != nil {
		t.Fatal(err)
	}
	claims, err := env.store.ClaimDueDeliveries(ctx, 10, "recovery-worker")
	if err != nil {
		t.Fatalf("ClaimDueDeliveries: %v", err)
	}
	if len(claims) != 1 || claims[0].Delivery.ID != delivery.ID {
		t.Fatalf("claims = %d", len(claims))
	}
	// Another worker cannot claim while leased.
	if claims2, _ := env.store.ClaimDueDeliveries(ctx, 10, "other-worker"); len(claims2) != 0 {
		t.Fatalf("second worker claimed leased delivery")
	}
}

func TestDeliveryPayloadRevokedNotSent(t *testing.T) {
	env, order, delivery := setupPlainDelivery(t)
	ctx := context.Background()
	// Dispute the order before delivery goes out.
	rev, err := env.store.ReverseOrder(ctx, ReverseInput{OrderID: order.ID, Reason: "test", OperationID: "rev-dep", Actor: env.actor})
	if err != nil {
		t.Fatalf("ReverseOrder: %v", err)
	}
	_ = rev
	// The old PAYMENT_CONFIRMED delivery must not be sent; claim marks it dead.
	claims, err := env.store.ClaimDueDeliveries(ctx, 10, "w")
	if err != nil {
		t.Fatal(err)
	}
	claimedDisputed := false
	for _, c := range claims {
		if c.Delivery.ID == delivery.ID {
			t.Fatal("revoked delivery was claimed for sending")
		}
		if c.Event.ID == rev.EventID {
			claimedDisputed = true
		}
	}
	if !claimedDisputed {
		t.Fatal("PAYMENT_DISPUTED delivery was not claimed")
	}
	d, _ := env.store.GetDelivery(ctx, delivery.ID)
	if d.Status != DeliveryDead || d.LastError == nil || *d.LastError != "event_revoked" {
		t.Fatalf("revoked delivery = %+v", d)
	}
	// The new PAYMENT_DISPUTED event has its own delivery.
	dels, err := env.store.ListDeliveries(ctx, nil, nil, 20)
	if err != nil {
		t.Fatal(err)
	}
	var disputedID string
	for _, x := range dels {
		if x.OrderID == order.ID && x.EventID == rev.EventID && x.DeliveryNo == 1 {
			disputedID = x.ID
		}
	}
	if disputedID == "" {
		t.Fatal("disputed delivery missing")
	}
	// Resending the disputed event works; resending the revoked confirmed event fails.
	if _, err := env.store.ResendDelivery(ctx, delivery.ID, env.actor); err == nil {
		t.Fatal("resend of revoked event succeeded")
	}
	if _, err := env.store.ResendDelivery(ctx, disputedID, env.actor); err != nil {
		t.Fatalf("resend disputed event: %v", err)
	}
}

func TestEpayOrderDeliveryUsesEpaySignedNotify(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 200, []byte("success"), nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	target := srv.URL + "/notify?shop=1"

	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "epay-ch")
	app := env.createApp(t, env.acctA, "epay-app")
	env.bind(t, app.App.ID, ch.ID)
	const md5Key = "epay-v1-md5-secret-key"
	if err := env.store.SetEpayConfig(ctx, app.App.ID, "10001", map[string]string{"v1Key": md5Key}, env.actor); err != nil {
		t.Fatalf("SetEpayConfig: %v", err)
	}
	origin := serverOrigin(t, target)
	if _, err := env.store.UpdateApp(ctx, app.App.ID, AppPatch{NotificationOrigin: &origin}, env.actor); err != nil {
		t.Fatal(err)
	}
	// Order metadata from the EasyPay gateway marks it as an epay_v1 order.
	order, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "EPAY-1", RequestedCents: 1000,
		ProductName: strPtr("易支付商品"), NotifyURL: &target,
		Metadata:     json.RawMessage(`{"epay_protocol":"epay_v1","epay_pid":"10001","epay_param":"p1"}`),
		NotifyFormat: NotifyFormatEpayV1,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("EPAY-TXN", order.Order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil || len(deliveries) != 1 || deliveries[0].NotifyFormat != "epay_v1" {
		t.Fatalf("deliveries = %+v, %v", deliveries, err)
	}
	processed, err := env.store.ProcessDueDeliveries(ctx, 10, "w")
	if err != nil || processed != 1 {
		t.Fatalf("ProcessDueDeliveries = %d, %v", processed, err)
	}
	reqs := ds.recorded()
	if len(reqs) != 1 {
		t.Fatalf("received %d requests", len(reqs))
	}
	req := reqs[0]
	if req.Method != http.MethodGet {
		t.Fatalf("epay notify method = %s, want GET", req.Method)
	}
	// Parse the delivered query and verify the EasyPay V1 signature + fields.
	rawQuery := req.RawQuery
	params, err := epay.Parse(rawQuery, nil, false)
	if err != nil {
		t.Fatalf("parse epay notify query %q: %v", rawQuery, err)
	}
	if !epay.VerifyV1(params, md5Key) {
		t.Fatalf("epay notify signature invalid: %v", params)
	}
	if params["out_trade_no"] != "EPAY-1" || params["param"] != "p1" || params["trade_status"] != "TRADE_SUCCESS" || params["money"] != "10.00" || params["pid"] != "10001" {
		t.Fatalf("epay notify fields = %v", params)
	}
	d, _ := env.store.GetDelivery(ctx, deliveries[0].ID)
	if d.Status != DeliverySucceeded || d.Attempt != 1 {
		t.Fatalf("epay delivery = %+v", d)
	}
}

// TestNativeOrderMetadataCannotSpoofNotifyFormat proves the delivery protocol
// comes from pay_orders.notify_format, never from client metadata: a native
// order whose metadata claims epay_protocol stays perpay:webhook:v1 with a
// signing key_id, and no EasyPay callback is sent.
func TestNativeOrderMetadataCannotSpoofNotifyFormat(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		ack, _ := webhook.NewAck(req.Header.Get(webhook.HeaderEventID), req.Header.Get(webhook.HeaderDeliveryID))
		body, _ := json.Marshal(ack)
		return 200, body, nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	target := srv.URL + "/notify"

	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "spoof-ch")
	app := env.createApp(t, env.acctA, "spoof-app")
	env.bind(t, app.App.ID, ch.ID)
	origin := serverOrigin(t, target)
	if _, err := env.store.UpdateApp(ctx, app.App.ID, AppPatch{NotificationOrigin: &origin}, env.actor); err != nil {
		t.Fatal(err)
	}
	// Native API surface: NotifyFormat webhook (default) even when metadata
	// carries EasyPay keys (gateway strips them; the store also ignores them).
	order, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "NATIVE-SPOOF", RequestedCents: 500,
		ProductName: strPtr("原生商品"), NotifyURL: &target,
		Metadata: json.RawMessage(`{"epay_protocol":"epay_v1","epay_pid":"10001"}`),
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	// Also prove a native-created (webhook) order with a pre-seeded active
	// EasyPay config still delivers as webhook and carries a key_id.
	if err := env.store.SetEpayConfig(ctx, app.App.ID, "10001", map[string]string{"v1Key": "spoof-key"}, env.actor); err != nil {
		t.Fatal(err)
	}
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("SPOOF-TXN", order.Order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("deliveries = %+v, %v", deliveries, err)
	}
	if deliveries[0].NotifyFormat != NotifyFormatWebhook || deliveries[0].KeyID == "" {
		t.Fatalf("native order delivery format = %q keyId=%q, want webhook with key", deliveries[0].NotifyFormat, deliveries[0].KeyID)
	}
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	reqs := ds.recorded()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].Header.Get(webhook.HeaderSignature) == "" {
		t.Fatalf("expected one signed POST webhook, got %+v", reqs)
	}
}

// TestEpayDisputeDeliveryIsDeadNotFakeAck proves a PAYMENT_DISPUTED event on
// an EasyPay order terminates visibly (dead + error) instead of recording a
// synthetic 200 success without sending anything.
func TestEpayDisputeDeliveryIsDeadNotFakeAck(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 200, []byte("success"), nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	target := srv.URL + "/notify?shop=1"

	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "epay-dispute-ch")
	app := env.createApp(t, env.acctA, "epay-dispute-app")
	env.bind(t, app.App.ID, ch.ID)
	if err := env.store.SetEpayConfig(ctx, app.App.ID, "10002", map[string]string{"v1Key": "epay-v1-md5-secret-key"}, env.actor); err != nil {
		t.Fatal(err)
	}
	origin := serverOrigin(t, target)
	if _, err := env.store.UpdateApp(ctx, app.App.ID, AppPatch{NotificationOrigin: &origin}, env.actor); err != nil {
		t.Fatal(err)
	}
	order, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "EPAY-DISPUTE", RequestedCents: 1000,
		ProductName: strPtr("易支付商品"), NotifyURL: &target,
		Metadata:     json.RawMessage(`{"epay_protocol":"epay_v1","epay_pid":"10002"}`),
		NotifyFormat: NotifyFormatEpayV1,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("EPAY-DISPUTE-TXN", order.Order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	// Deliver the confirmation first so the order is CONFIRMED.
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.ReverseOrder(ctx, ReverseInput{OrderID: order.Order.ID, Reason: "退款", Actor: env.actor}); err != nil {
		t.Fatalf("ReverseOrder: %v", err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	var disputed Delivery
	for _, d := range deliveries {
		if d.NotifyFormat == NotifyFormatEpayV1 && d.Status == DeliveryQueued {
			disputed = d
		}
	}
	if disputed.ID == "" {
		t.Fatalf("dispute delivery missing in %+v", deliveries)
	}
	before := len(ds.recorded())
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	got, err := env.store.GetDelivery(ctx, disputed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != DeliveryDead || got.LastError == nil || *got.LastError != "epay_non_confirmed_unsupported" {
		t.Fatalf("disputed epay delivery = %+v, want dead epay_non_confirmed_unsupported", got)
	}
	if got.LastStatus != nil {
		t.Fatalf("disputed epay delivery lastStatus = %v, want nil (no HTTP sent)", *got.LastStatus)
	}
	if len(ds.recorded()) != before {
		t.Fatalf("dispute delivery sent %d HTTP calls, want 0", len(ds.recorded())-before)
	}
}

// TestEpayV2OrderDeliveryUsesV2RsaSignedNotify covers the EasyPay V2 notify
// path end-to-end: order notify_format=epay_v2 signs the GET callback with the
// app's RSA private key (sign_type=RSA, timestamp, base64 signature) and
// VerifyV2 accepts it with the matching public key.
func TestEpayV2OrderDeliveryUsesV2RsaSignedNotify(t *testing.T) {
	ds := &deliveryServer{}
	ds.status = func(n int, req recordedDelivery) (int, []byte, http.Header) {
		return 200, []byte("success"), nil
	}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	target := srv.URL + "/notify?shop=1"
	privPEM, pubPEM := testRSAKeyPair(t)

	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "epay-v2-ch")
	app := env.createApp(t, env.acctA, "epay-v2-app")
	env.bind(t, app.App.ID, ch.ID)
	if err := env.store.SetEpayConfig(ctx, app.App.ID, "20002", map[string]string{"v2PrivateKey": privPEM}, env.actor); err != nil {
		t.Fatal(err)
	}
	origin := serverOrigin(t, target)
	if _, err := env.store.UpdateApp(ctx, app.App.ID, AppPatch{NotificationOrigin: &origin}, env.actor); err != nil {
		t.Fatal(err)
	}
	order, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "EPAY-V2-1", RequestedCents: 2500,
		ProductName: strPtr("易支付V2商品"), NotifyURL: &target,
		Metadata:     json.RawMessage(`{"epay_protocol":"epay_v2","epay_pid":"20002","epay_param":"p2"}`),
		NotifyFormat: NotifyFormatEpayV2,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("EPAY-V2-TXN", order.Order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, nil, 10)
	if err != nil || len(deliveries) != 1 || deliveries[0].NotifyFormat != NotifyFormatEpayV2 {
		t.Fatalf("deliveries = %+v, %v", deliveries, err)
	}
	if _, err := env.store.ProcessDueDeliveries(ctx, 10, "w"); err != nil {
		t.Fatal(err)
	}
	reqs := ds.recorded()
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet {
		t.Fatalf("received %+v", reqs)
	}
	params, err := epay.Parse(reqs[0].RawQuery, nil, false)
	if err != nil {
		t.Fatalf("parse epay v2 notify: %v", err)
	}
	pub, err := epay.ParseRSAPublicKey(pubPEM)
	if err != nil {
		t.Fatalf("parse public key: %v", err)
	}
	if params["sign_type"] != "RSA" || params["timestamp"] == "" {
		t.Fatalf("v2 notify fields = %v", params)
	}
	if !epay.VerifyV2(params, pub) {
		t.Fatalf("epay v2 notify signature invalid: %v", params)
	}
	if params["out_trade_no"] != "EPAY-V2-1" || params["money"] != "25.00" || params["param"] != "p2" || params["pid"] != "20002" {
		t.Fatalf("epay v2 notify values = %v", params)
	}
	d, _ := env.store.GetDelivery(ctx, deliveries[0].ID)
	if d.Status != DeliverySucceeded || d.Attempt != 1 {
		t.Fatalf("epay v2 delivery = %+v", d)
	}
}

var _ = fmt.Sprintf
var _ = json.Marshal
