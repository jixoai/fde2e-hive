package paygateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/pay-kit/epay"
	"github.com/jixoai/pay-kit/sign"
)

func doCheap(t *testing.T, h http.Handler, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

// signedNativeRequestAt signs against the gateway clock so the ±5min window
// always passes in tests.
func signedNativeRequestAt(t *testing.T, secret []byte, appid, method, target string, body []byte, now time.Time) map[string]string {
	t.Helper()
	nonce, err := sign.NewNonce()
	if err != nil {
		t.Fatalf("nonce: %v", err)
	}
	auth, err := sign.Sign(sign.SignInput{
		Secret:    secret,
		Method:    method,
		Target:    target,
		Body:      body,
		ClientID:  appid,
		Timestamp: strconv.FormatInt(now.Unix(), 10),
		Nonce:     nonce,
	})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return map[string]string{
		sign.HeaderClientID:         auth.ClientID,
		sign.HeaderTimestamp:        auth.Timestamp,
		sign.HeaderNonce:            auth.Nonce,
		sign.HeaderSignatureVersion: auth.Version,
		sign.HeaderSignature:        auth.Signature,
	}
}

func formatUnix(now time.Time) string {
	return strconv.FormatInt(now.Unix(), 10)
}

func TestGatewayRouteIsolation(t *testing.T) {
	env := newGWEnv(t)
	g := env.gateway(t, nil)
	handler := g.Router()

	// Control-plane, admin and unrelated paths must all be 404 on the gateway.
	for _, path := range []string{
		"/admin", "/api/admin/v1/sites", "/api/pay/apps", "/api/pay/channels", "/api/pay/orders",
		"/api/auth/me", "/api/sms/groups", "/api/tunnels",
	} {
		rec := doCheap(t, handler, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("gateway %s = %d, want 404 (body %s)", path, rec.Code, rec.Body.String())
		}
	}

	// Health probes stay reachable.
	if rec := doCheap(t, handler, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("/healthz = %d, want 200", rec.Code)
	}
	if rec := doCheap(t, handler, http.MethodGet, "/readyz", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("/readyz = %d, want 200", rec.Code)
	}
}

// TestMainAPIHasNoGatewayRoutes proves the isolation in the other direction:
// the main Hive handler does not mount any gateway protocol path.
func TestMainAPIHasNoGatewayRoutes(t *testing.T) {
	env := newGWEnv(t)
	logger := testSilentLogger()
	h := httpapi.NewHandler(httpapi.Config{Addr: "127.0.0.1:0", Version: "test"}, env.pool, logger)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/checkout/x"},
		{http.MethodGet, "/submit.php"},
		{http.MethodPost, "/mapi.php"},
		{http.MethodPost, "/api/v1/orders"},
		{http.MethodGet, "/api/v1/system/status"},
		{http.MethodGet, "/api/public/v1/checkouts/x"},
	} {
		rec := doCheap(t, h, tc.method, tc.path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("main API %s %s = %d, want 404 (body %.120s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestNativeAPISignatureEndToEnd(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "小满")
	created := env.createApp(t, "小满的空间")
	env.bind(t, created.App.ID, ch.ID)
	secret := appSecretKey(t, created)
	g := env.gateway(t, nil)
	h := g.Router()
	now := env.now

	// 1) Create order -> 201 with checkout url + token.
	body := []byte(`{"merchant_order_no":"M-1001","idempotency_key":"idem-1","amount_cents":1000,"product_name":"测试商品","note":"备注"}`)
	headers := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", body, now)
	rec := doCheap(t, h, http.MethodPost, "/api/v1/orders", body, headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create order status = %d, want 201; body %s", rec.Code, rec.Body.String())
	}
	createBody := decodeMap(t, rec.Body.Bytes())
	data := createBody["data"].(map[string]any)
	orderID := data["order_id"].(string)
	if orderID == "" || data["merchant_order_no"] != "M-1001" {
		t.Fatalf("create response data = %v", data)
	}
	if int64(data["requested_amount_cents"].(float64)) != 1000 || int64(data["payable_amount_cents"].(float64)) != 999 {
		t.Fatalf("amounts = requested %v payable %v (want 999 lucky-red-packet tail)", data["requested_amount_cents"], data["payable_amount_cents"])
	}
	if data["currency"] != "CNY" {
		t.Fatalf("currency = %v", data["currency"])
	}
	checkout := data["checkout"].(map[string]any)
	if checkout["status"] != "OPEN" || !strings.HasPrefix(checkout["checkout_url"].(string), "https://pay.fde2e.com/checkout/") {
		t.Fatalf("checkout = %v", checkout)
	}
	token := checkout["token"].(string)
	if len(token) < 40 {
		t.Fatalf("token too short: %q", token)
	}
	payment := data["payment"].(map[string]any)
	if payment["status"] != "UNPAID" || payment["basis"] != "NONE" {
		t.Fatalf("payment = %v", payment)
	}

	// 2) Idempotent replay (same idempotency_key + payload) -> 200 same order.
	body2 := []byte(`{"merchant_order_no":"M-1001","idempotency_key":"idem-1","amount_cents":1000,"product_name":"测试商品","note":"备注"}`)
	headers2 := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", body2, now)
	rec2 := doCheap(t, h, http.MethodPost, "/api/v1/orders", body2, headers2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("idempotent replay status = %d, want 200; body %s", rec2.Code, rec2.Body.String())
	}
	data2 := decodeMap(t, rec2.Body.Bytes())["data"].(map[string]any)
	if data2["order_id"] != orderID {
		t.Fatalf("replay order_id = %v, want %s", data2["order_id"], orderID)
	}
	replayToken, _ := data2["checkout"].(map[string]any)["token"].(string)
	firstToken := decodeMap(t, rec.Body.Bytes())["data"].(map[string]any)["checkout"].(map[string]any)["token"].(string)
	if replayToken == "" || replayToken != firstToken {
		t.Fatalf("replay token = %q, want original %q (no rotation)", replayToken, firstToken)
	}
	// Original checkout link must still resolve after the replay.
	if recOld := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+firstToken, nil, nil); recOld.Code != http.StatusOK {
		t.Fatalf("original checkout token after replay status = %d, want 200", recOld.Code)
	}

	// 3) Same idempotency key, different payload -> 409 conflict.
	body3 := []byte(`{"merchant_order_no":"M-1001","idempotency_key":"idem-1","amount_cents":2000}`)
	headers3 := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", body3, now)
	rec3 := doCheap(t, h, http.MethodPost, "/api/v1/orders", body3, headers3)
	if rec3.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409; body %s", rec3.Code, rec3.Body.String())
	}
	if code := decodeMap(t, rec3.Body.Bytes())["error"].(map[string]any)["code"]; code != "idempotency_conflict" {
		t.Fatalf("conflict code = %v, want idempotency_conflict", code)
	}

	// 4) Replayed nonce on a fresh request -> 409 api_nonce_replayed.
	getHeaders := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodGet, "/api/v1/orders/"+orderID, nil, now)
	recGet := doCheap(t, h, http.MethodGet, "/api/v1/orders/"+orderID, nil, getHeaders)
	if recGet.Code != http.StatusOK {
		t.Fatalf("get order status = %d; body %s", recGet.Code, recGet.Body.String())
	}
	recReplay := doCheap(t, h, http.MethodGet, "/api/v1/orders/"+orderID, nil, getHeaders)
	if recReplay.Code != http.StatusConflict {
		t.Fatalf("nonce replay status = %d, want 409; body %s", recReplay.Code, recReplay.Body.String())
	}
	if code := decodeMap(t, recReplay.Body.Bytes())["error"].(map[string]any)["code"]; code != "api_nonce_replayed" {
		t.Fatalf("nonce replay code = %v, want api_nonce_replayed", code)
	}

	// 5) Bad signature -> 401 api_authentication_failed (no appid oracle).
	bad := signedNativeRequestAt(t, bytes.Repeat([]byte{1}, 32), created.App.AppID, http.MethodGet, "/api/v1/orders/"+orderID, nil, now)
	if rec := doCheap(t, h, http.MethodGet, "/api/v1/orders/"+orderID, nil, bad); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature status = %d, want 401", rec.Code)
	}
	unknown := signedNativeRequestAt(t, secret, "app_unknown_0000000000000000", http.MethodGet, "/api/v1/orders/"+orderID, nil, now)
	if rec := doCheap(t, h, http.MethodGet, "/api/v1/orders/"+orderID, nil, unknown); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown app status = %d, want 401", rec.Code)
	}

	// 6) by-merchant-no lookup and close action.
	byNoHeaders := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodGet, "/api/v1/orders/by-merchant-no/M-1001", nil, now)
	recNo := doCheap(t, h, http.MethodGet, "/api/v1/orders/by-merchant-no/M-1001", nil, byNoHeaders)
	if recNo.Code != http.StatusOK {
		t.Fatalf("by-merchant-no status = %d; body %s", recNo.Code, recNo.Body.String())
	}
	closeHeaders := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders/"+orderID+"/actions/close", nil, now)
	recClose := doCheap(t, h, http.MethodPost, "/api/v1/orders/"+orderID+"/actions/close", nil, closeHeaders)
	if recClose.Code != http.StatusOK {
		t.Fatalf("close status = %d; body %s", recClose.Code, recClose.Body.String())
	}
	if status := decodeMap(t, recClose.Body.Bytes())["data"].(map[string]any)["checkout"].(map[string]any)["status"]; status != "CLOSED" {
		t.Fatalf("closed checkout status = %v, want CLOSED", status)
	}
}

func TestNativeAPIRejectsPIIAndOversizeBody(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "渠道")
	created := env.createApp(t, "PII 测试")
	env.bind(t, created.App.ID, ch.ID)
	secret := appSecretKey(t, created)
	g := env.gateway(t, nil)
	h := g.Router()
	now := env.now

	// Unknown fields (PII like buyer_phone / buyer_name) are rejected 422.
	pii := []byte(`{"merchant_order_no":"M-PII-1","amount_cents":1000,"buyer_phone":"13800138000"}`)
	headers := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", pii, now)
	rec := doCheap(t, h, http.MethodPost, "/api/v1/orders", pii, headers)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PII field status = %d, want 422; body %s", rec.Code, rec.Body.String())
	}

	// Oversize body -> 413.
	big := []byte(`{"merchant_order_no":"` + strings.Repeat("x", maxNativeBodyBytes) + `","amount_cents":1000}`)
	headersBig := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", big, now)
	recBig := doCheap(t, h, http.MethodPost, "/api/v1/orders", big, headersBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status = %d, want 413; body %s", recBig.Code, recBig.Body.String())
	}

	// Non-CNY currency rejected.
	usd := []byte(`{"merchant_order_no":"M-USD","amount_cents":1000,"currency":"USD"}`)
	headersUSD := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", usd, now)
	recUSD := doCheap(t, h, http.MethodPost, "/api/v1/orders", usd, headersUSD)
	if recUSD.Code != http.StatusUnprocessableEntity {
		t.Fatalf("USD status = %d, want 422", recUSD.Code)
	}
}

func TestNativeRateLimit429WithRetryAfter(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "限流渠道")
	created := env.createApp(t, "限流测试")
	env.bind(t, created.App.ID, ch.ID)
	g := env.gateway(t, func(cfg *Config) {
		cfg.APIRequestsPerSecond = 0.001
		cfg.APIBurst = 1
	})
	h := g.Router()
	now := env.now

	// First request consumes the only token (may 404/422; any status counts).
	h1 := signedNativeRequestAt(t, appSecretKey(t, created), created.App.AppID, http.MethodGet, "/api/v1/system/status", nil, now)
	_ = doCheap(t, h, http.MethodGet, "/api/v1/system/status", nil, h1)
	h2 := signedNativeRequestAt(t, appSecretKey(t, created), created.App.AppID, http.MethodGet, "/api/v1/system/status", nil, now)
	rec := doCheap(t, h, http.MethodGet, "/api/v1/system/status", nil, h2)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("burst=1 second request status = %d, want 429; body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response has no Retry-After header")
	}
}

func epayFormParams(pid, outTradeNo, money string) epay.Params {
	return epay.Params{
		"pid":          pid,
		"type":         "alipay",
		"out_trade_no": outTradeNo,
		"notify_url":   "https://notify.example.com/pay/notify",
		"return_url":   "https://notify.example.com/pay/return",
		"name":         "测试商品",
		"money":        money,
		"sitename":     "测试站点",
	}
}

func postEpayForm(t *testing.T, h http.Handler, path string, params epay.Params, query bool) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := epay.Encode(params)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if query {
		return doCheap(t, h, http.MethodGet, path+"?"+encoded, nil, nil)
	}
	return doCheap(t, h, http.MethodPost, path, []byte(encoded), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

func TestEpayV1SubmitMapiQueryAndMerchant(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "易支付渠道")
	created := env.createApp(t, "易支付应用")
	env.bind(t, created.App.ID, ch.ID)
	const pid = "10001"
	const md5Key = "epay-v1-md5-secret-key"
	env.setEpay(t, created.App.ID, pid, md5Key, "")
	g := env.gateway(t, nil)
	h := g.Router()

	// V1 /mapi.php create.
	params := epayFormParams(pid, "EP-1001", "10.00")
	sig, err := epay.SignV1(params, md5Key)
	if err != nil {
		t.Fatal(err)
	}
	params["sign"] = sig
	params["sign_type"] = "MD5"
	rec := postEpayForm(t, h, "/mapi.php", params, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("mapi status = %d; body %s", rec.Code, rec.Body.String())
	}
	mapiBody := decodeMap(t, rec.Body.Bytes())
	if int(mapiBody["code"].(float64)) != 1 || mapString(mapiBody, "out_trade_no") != "EP-1001" {
		t.Fatalf("mapi response = %v", mapiBody)
	}
	payurl, _ := mapiBody["payurl"].(string)
	if !strings.HasPrefix(payurl, "https://pay.fde2e.com/checkout/") {
		t.Fatalf("mapi payurl = %q", payurl)
	}

	// V1 /api.php act=query.
	query := epay.Params{"pid": pid, "act": "query", "out_trade_no": "EP-1001", "sign_type": "MD5"}
	qsig, _ := epay.SignV1(query, md5Key)
	query["sign"] = qsig
	recQuery := postEpayForm(t, h, "/api.php", query, true)
	if recQuery.Code != http.StatusOK {
		t.Fatalf("api.php query status = %d; body %s", recQuery.Code, recQuery.Body.String())
	}
	qBody := decodeMap(t, recQuery.Body.Bytes())
	if int(qBody["code"].(float64)) != 1 || qBody["money"] != "10.00" {
		t.Fatalf("api.php query body = %v", qBody)
	}
	if qBody["sign_type"] != "MD5" || qBody["sign"] == "" {
		t.Fatalf("api.php query response not signed: %v", qBody)
	}

	// V1 /api.php act=order returns payurl.
	orderParams := epay.Params{"pid": pid, "act": "order", "out_trade_no": "EP-1001", "sign_type": "MD5"}
	osig, _ := epay.SignV1(orderParams, md5Key)
	orderParams["sign"] = osig
	recOrder := postEpayForm(t, h, "/api.php", orderParams, true)
	if recOrder.Code != http.StatusOK {
		t.Fatalf("api.php order status = %d; body %s", recOrder.Code, recOrder.Body.String())
	}
	if p, _ := decodeMap(t, recOrder.Body.Bytes())["payurl"].(string); !strings.HasPrefix(p, "https://pay.fde2e.com/checkout/") {
		t.Fatalf("api.php order payurl = %q", p)
	}
	// Repeated act=order must return the same payurl (token never rotates).
	recOrder2 := postEpayForm(t, h, "/api.php", orderParams, true)
	p2, _ := decodeMap(t, recOrder2.Body.Bytes())["payurl"].(string)
	p1, _ := decodeMap(t, recOrder.Body.Bytes())["payurl"].(string)
	if p1 == "" || p2 != p1 {
		t.Fatalf("repeated act=order payurl = %q, want %q", p2, p1)
	}

	// V1 /api/merchant/info.
	info := epay.Params{"pid": pid, "sign_type": "MD5"}
	isig, _ := epay.SignV1(info, md5Key)
	info["sign"] = isig
	recInfo := postEpayForm(t, h, "/api/merchant/info", info, true)
	if recInfo.Code != http.StatusOK {
		t.Fatalf("merchant info status = %d; body %s", recInfo.Code, recInfo.Body.String())
	}
	if decodeMap(t, recInfo.Body.Bytes())["pid"] != pid {
		t.Fatalf("merchant info = %s", recInfo.Body.String())
	}

	// V1 /submit.php redirects 302 to the checkout page.
	submit := epayFormParams(pid, "EP-1002", "12.50")
	ssig, _ := epay.SignV1(submit, md5Key)
	submit["sign"] = ssig
	submit["sign_type"] = "MD5"
	recSubmit := postEpayForm(t, h, "/submit.php", submit, false)
	if recSubmit.Code != http.StatusFound {
		t.Fatalf("submit.php status = %d, want 302; body %s", recSubmit.Code, recSubmit.Body.String())
	}
	loc := recSubmit.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://pay.fde2e.com/checkout/") {
		t.Fatalf("submit.php Location = %q", loc)
	}

	// Wrong signature -> 401.
	bad := epayFormParams(pid, "EP-1003", "1.00")
	bad["sign"] = strings.Repeat("0", 32)
	bad["sign_type"] = "MD5"
	if rec := postEpayForm(t, h, "/mapi.php", bad, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad V1 signature status = %d, want 401", rec.Code)
	}

	// Non-alipay type -> 400.
	usdt := epayFormParams(pid, "EP-1004", "1.00")
	usdt["type"] = "usdt"
	usig, _ := epay.SignV1(usdt, md5Key)
	usdt["sign"] = usig
	usdt["sign_type"] = "MD5"
	if rec := postEpayForm(t, h, "/mapi.php", usdt, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported type status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}

	// V2 endpoint rejects V1 signed params when sign_type says RSA / default.
	if rec := postEpayForm(t, h, "/api/pay/create", params, false); rec.Code != http.StatusUnauthorized {
		// V1 sig sent to a V2 endpoint with sign_type=MD5 would be verified as V1;
		// send explicitly V2 without sig.
		t.Fatalf("v2 create with mismatched params status = %d", rec.Code)
	}
}

func mapString(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func TestEpayV2CreateQueryCloseWithRSA(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "RSA 渠道")
	created := env.createApp(t, "RSA 应用")
	env.bind(t, created.App.ID, ch.ID)
	const pid = "10002"
	// One RSA keypair: the app signs requests with priv; the gateway verifies
	// with pub and signs responses with the platform private (same key in tests).
	privPEM, pubPEM := gwRSAKeys(t)
	privKey, err := epay.ParseRSAPrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	pubKey, err := epay.ParseRSAPublicKey(pubPEM)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetEpayConfig(context.Background(), created.App.ID, pid, map[string]string{
		epayV1KeyName:          "unused",
		epayV2PrivateKeyName:   privPEM,
		epayV2AppPublicKeyName: pubPEM,
	}, env.actor); err != nil {
		t.Fatalf("SetEpayConfig: %v", err)
	}
	g := env.gateway(t, nil)
	h := g.Router()

	params := epayFormParams(pid, "V2-2001", "18.88")
	params["timestamp"] = formatUnix(env.now)
	params["sign_type"] = "RSA"
	sig, err := epay.SignV2(params, privKey)
	if err != nil {
		t.Fatal(err)
	}
	params["sign"] = sig
	rec := postEpayForm(t, h, "/api/pay/create", params, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("v2 create status = %d; body %s", rec.Code, rec.Body.String())
	}
	body := decodeMap(t, rec.Body.Bytes())
	if int(body["code"].(float64)) != 0 {
		t.Fatalf("v2 create code = %v", body["code"])
	}
	if !strings.HasPrefix(mapString(body, "payurl"), "https://pay.fde2e.com/checkout/") {
		t.Fatalf("v2 payurl = %v", body["payurl"])
	}
	// The response signature must verify with the platform public key.
	signable := epay.Signable{}
	for k, v := range body {
		signable[k] = v
	}
	if !epay.VerifyV2Values(signable, pubKey) {
		t.Fatalf("v2 response signature invalid: %v", body)
	}

	// V2 query by out_trade_no.
	query := epay.Params{"pid": pid, "out_trade_no": "V2-2001", "sign_type": "RSA", "timestamp": formatUnix(env.now)}
	qsig, err := epay.SignV2(query, privKey)
	if err != nil {
		t.Fatal(err)
	}
	query["sign"] = qsig
	recQuery := postEpayForm(t, h, "/api/pay/query", query, false)
	if recQuery.Code != http.StatusOK {
		t.Fatalf("v2 query status = %d; body %s", recQuery.Code, recQuery.Body.String())
	}
	qBody := decodeMap(t, recQuery.Body.Bytes())
	if int(qBody["code"].(float64)) != 0 || qBody["out_trade_no"] != "V2-2001" {
		t.Fatalf("v2 query = %v", qBody)
	}
	// V2 close.
	closeParams := epay.Params{"pid": pid, "out_trade_no": "V2-2001", "sign_type": "RSA", "timestamp": formatUnix(env.now)}
	csig, _ := epay.SignV2(closeParams, privKey)
	closeParams["sign"] = csig
	recClose := postEpayForm(t, h, "/api/pay/close", closeParams, false)
	if recClose.Code != http.StatusOK {
		t.Fatalf("v2 close status = %d; body %s", recClose.Code, recClose.Body.String())
	}
	cBody := decodeMap(t, recClose.Body.Bytes())
	if int(cBody["code"].(float64)) != 0 || cBody["order_status"] != "CLOSED" {
		t.Fatalf("v2 close = %v", cBody)
	}

	// Expired timestamp -> 401.
	stale := epay.Params{
		"pid": pid, "type": "alipay", "out_trade_no": "V2-OLD", "name": "商品", "money": "1.00",
		"notify_url": "https://notify.example.com/n", "return_url": "https://notify.example.com/r",
		"sign_type": "RSA", "timestamp": formatUnix(env.now.Add(-10 * time.Minute)),
	}
	staleSig, _ := epay.SignV2(stale, privKey)
	stale["sign"] = staleSig
	if rec := postEpayForm(t, h, "/api/pay/create", stale, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stale v2 timestamp status = %d, want 401; body %s", rec.Code, rec.Body.String())
	}
}

func TestCheckoutStateQRAndReturn(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "收银台渠道")
	created := env.createApp(t, "收银台应用")
	env.bind(t, created.App.ID, ch.ID)
	g := env.gateway(t, nil)
	h := g.Router()

	// Create an order through the store to obtain a checkout token.
	order, _, err := env.store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: created.App.ID, MerchantOrderNo: "CHK-1", RequestedCents: 1000,
		ProductName: gwStr("收银台商品"), NotifyURL: gwStr("https://notify.example.com/n"),
		ReturnURL: gwStr("https://notify.example.com/r"),
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	token := order.CheckoutToken
	if token == "" {
		t.Fatal("no checkout token")
	}

	// Public state JSON.
	rec := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout state status = %d; body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	state := decodeMap(t, rec.Body.Bytes())["data"].(map[string]any)
	if state["orderStatus"] != "OPEN" || state["paymentStatus"] != "UNPAID" || state["currency"] != "CNY" {
		t.Fatalf("state = %v", state)
	}
	if int64(state["payableAmountCents"].(float64)) != 999 {
		t.Fatalf("payable = %v (want 999)", state["payableAmountCents"])
	}
	display := state["display"].(map[string]any)
	if display["title"] != "收银台商品" {
		t.Fatalf("display = %v", display)
	}
	// No PII / secrets in public state.
	rawState := string(rec.Body.Bytes())
	for _, forbidden := range []string{"13800138000", created.App.AppID, "notify.example.com", "privateKey"} {
		if strings.Contains(rawState, forbidden) {
			t.Errorf("public checkout state leaked %q", forbidden)
		}
	}

	// QR SVG.
	recQR := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token+"/qr.svg", nil, nil)
	if recQR.Code != http.StatusOK {
		t.Fatalf("qr.svg status = %d; body %.100s", recQR.Code, recQR.Body.String())
	}
	if ct := recQR.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
		t.Errorf("qr.svg content-type = %q", ct)
	}
	if !strings.Contains(recQR.Body.String(), "<svg") {
		t.Fatal("qr.svg body is not SVG")
	}

	// SSR checkout page.
	recPage := doCheap(t, h, http.MethodGet, "/checkout/"+token, nil, nil)
	if recPage.Code != http.StatusOK {
		t.Fatalf("checkout page status = %d", recPage.Code)
	}
	if ct := recPage.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("checkout page content-type = %q", ct)
	}
	if !strings.Contains(recPage.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("missing CSP: %q", recPage.Header().Get("Content-Security-Policy"))
	}
	mustContain(t, recPage.Body.String(), "收银台商品")
	mustContain(t, recPage.Body.String(), token)
	// return_url is configured -> the page renders a return-to-merchant link
	// pointing at the gateway's /return redirect; public state exposes only the
	// relative path (never the merchant return host).
	mustContain(t, recPage.Body.String(), "返回商户")
	mustContain(t, recPage.Body.String(), "https://pay.fde2e.com/checkout/"+token+"/return")
	if state["returnPath"] != "/checkout/"+token+"/return" {
		t.Errorf("returnPath = %v", state["returnPath"])
	}
	if strings.Contains(rawState, "notify.example.com") {
		t.Error("return path leaked merchant return host")
	}

	// Missing asset -> 404 JSON.
	if rec := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token+"/logo.png", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("logo.png status = %d, want 404", rec.Code)
	}

	// Unknown token -> 404.
	if rec := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/invalid-token-value-xxxxxxxxxxxxxxxxxxxx", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token status = %d, want 404", rec.Code)
	}

	// Return redirects to return_url (302).
	recRet := doCheap(t, h, http.MethodGet, "/checkout/"+token+"/return", nil, nil)
	if recRet.Code != http.StatusFound {
		t.Fatalf("return status = %d, want 302; body %.120s", recRet.Code, recRet.Body.String())
	}
	if loc := recRet.Header().Get("Location"); !strings.HasPrefix(loc, "https://notify.example.com/r") {
		t.Errorf("return Location = %q", loc)
	}

	// Check action (may invoke provider scan; provider unreachable is tolerated
	// and state is refreshed).
	recCheck := doCheap(t, h, http.MethodPost, "/api/public/v1/checkouts/"+token+"/check", nil, nil)
	if recCheck.Code != http.StatusOK {
		t.Fatalf("check status = %d; body %s", recCheck.Code, recCheck.Body.String())
	}
}

func TestCheckoutPerIPRateLimit(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "IP 渠道")
	created := env.createApp(t, "IP 应用")
	env.bind(t, created.App.ID, ch.ID)
	g := env.gateway(t, func(cfg *Config) {
		cfg.PublicRequestsPerSecond = 0.001
		cfg.PublicBurst = 2
	})
	h := g.Router()
	order, _, err := env.store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: created.App.ID, MerchantOrderNo: "IP-1", RequestedCents: 500,
	}, env.actor)
	if err != nil {
		t.Fatal(err)
	}
	var last *httptest.ResponseRecorder
	for i := 0; i < 3; i++ {
		last = doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+order.CheckoutToken, nil, nil)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("third public request status = %d, want 429", last.Code)
	}
	if last.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}
}

func TestBodyErrorsAndUnifiedEnvelope(t *testing.T) {
	env := newGWEnv(t)
	g := env.gateway(t, nil)
	h := g.Router()
	rec := doCheap(t, h, http.MethodGet, "/nope", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	body := decodeMap(t, rec.Body.Bytes())
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("error envelope missing: %s", rec.Body.String())
	}
	if errObj["code"] == "" || errObj["request_id"] == "" {
		t.Fatalf("error detail = %v", errObj)
	}
	// Query URL must never be printed in logs; we only assert the route's
	// response still carries the request id header.
	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing X-Request-Id response header")
	}
	_ = url.Values{}
}

func TestGatewayRejectsShortCheckoutTokenAndControlPlaneWrites(t *testing.T) {
	env := newGWEnv(t)
	g := env.gateway(t, nil)
	h := g.Router()

	// Short token (<43 chars) is rejected without touching the DB.
	for _, path := range []string{"/checkout/short", "/api/public/v1/checkouts/short"} {
		rec := doCheap(t, h, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	// Control-plane write paths must not exist on the gateway either.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/pay/apps"},
		{http.MethodPost, "/api/pay/channels"},
		{http.MethodPost, "/api/pay/orders"},
		{http.MethodGet, "/api/pay/apps/00000000-0000-0000-0000-000000000000"},
		{http.MethodPost, "/api/admin/v1/sites"},
		{http.MethodGet, "/admin/"},
	} {
		rec := doCheap(t, h, tc.method, tc.path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("gateway %s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
	// /api/pay/<easypay namespace> stays reachable only on the exact whitelisted
	// verbs (submit/create/query/close), so a wrong verb is 405 not 404.
	rec := doCheap(t, h, http.MethodGet, "/api/pay/submit", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/pay/submit = %d, want 405/404", rec.Code)
	}
}

// TestNativeCreateRejectsCrossOriginWebhookAndHTTPS is the SSRF/URL gate on
// the order-creation surface: order-level notify_url/return_url must match the
// app-configured origin host and use https.
func TestNativeCreateRejectsCrossOriginWebhookAndHTTPS(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "SSRF 渠道")
	created := env.createApp(t, "SSRF 应用")
	env.bind(t, created.App.ID, ch.ID)
	g := env.gateway(t, nil)
	h := g.Router()
	secret := appSecretKey(t, created)
	now := env.now

	cases := []struct {
		name string
		body string
	}{
		{"cross-host notify_url", `{"merchant_order_no":"SSRF-1","amount_cents":1000,"notify_url":"https://evil.example.org/hook"}`},
		{"cross-host return_url", `{"merchant_order_no":"SSRF-2","amount_cents":1000,"return_url":"https://evil.example.org/r"}`},
		{"private-ip notify_url", `{"merchant_order_no":"SSRF-3","amount_cents":1000,"notify_url":"https://127.0.0.1/hook"}`},
		{"metadata notify_url", `{"merchant_order_no":"SSRF-4","amount_cents":1000,"notify_url":"https://169.254.169.254/latest/meta-data"}`},
	}
	for _, tc := range cases {
		body := []byte(tc.body)
		headers := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", body, now)
		rec := doCheap(t, h, http.MethodPost, "/api/v1/orders", body, headers)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s status = %d, want 422; body %s", tc.name, rec.Code, rec.Body.String())
		}
		if rec.Code == http.StatusUnprocessableEntity {
			code := decodeMap(t, rec.Body.Bytes())["error"].(map[string]any)["code"]
			if code != "webhook_target_invalid" {
				t.Errorf("%s code = %v, want webhook_target_invalid", tc.name, code)
			}
		}
	}

	// Same host as the configured notification_origin succeeds.
	okBody := []byte(`{"merchant_order_no":"SSRF-OK","amount_cents":1000,"notify_url":"https://notify.example.com/hook"}`)
	okHeaders := signedNativeRequestAt(t, secret, created.App.AppID, http.MethodPost, "/api/v1/orders", okBody, now)
	if rec := doCheap(t, h, http.MethodPost, "/api/v1/orders", okBody, okHeaders); rec.Code != http.StatusCreated {
		t.Fatalf("same-host notify_url status = %d; body %s", rec.Code, rec.Body.String())
	}
}

func TestCheckoutQRSVGSelectsAmountQRCode(t *testing.T) {
	env := newGWEnv(t)
	// Create a channel whose per-amount QR library has a distinct code for the
	// order's exact payable amount; the default code is different.
	priv, pub := gwRSAKeys(t)
	defaultPayload := "https://qr.alipay.com/fkx1234567890"
	amountPayload := "https://qr.alipay.com/fkx199408nxiqtix9svw5a6"
	ch, err := env.store.CreateChannel(context.Background(), pay.ChannelCreateInput{
		OwnerAccountID: env.acct,
		Kind:           pay.ChannelKindStaticQRAlipay,
		Label:          "按金额码渠道",
		Config: pay.ChannelConfig{
			AlipayAppID:        "2026000000000001",
			PrivateKeyPEM:      priv,
			AlipayPublicKeyPEM: pub,
			QRCodePayload:      defaultPayload,
			AmountQRCodes:      map[string]string{"1003": amountPayload},
			Endpoint:           "https://openapi.alipay.com",
		},
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	created := env.createApp(t, "按金额码应用")
	env.bind(t, created.App.ID, ch.ID)

	order, _, err := env.store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: created.App.ID, MerchantOrderNo: "AMT-1", RequestedCents: 1000,
		ProductName: gwStr("按金额码商品"), NotifyURL: gwStr("https://notify.example.com/n"),
		ReturnURL: gwStr("https://notify.example.com/r"),
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if order.Order.PayableCents != 999 {
		t.Fatalf("payable = %d, want 999 (negative tail slot allocated)", order.Order.PayableCents)
	}
	// Make the per-amount code correspond to the actually allocated payable.
	updatedCfg := pay.ChannelConfig{
		AlipayAppID:        "2026000000000001",
		PrivateKeyPEM:      priv,
		AlipayPublicKeyPEM: pub,
		QRCodePayload:      defaultPayload,
		AmountQRCodes:      map[string]string{fmt.Sprintf("%d", order.Order.PayableCents): amountPayload},
		Endpoint:           "https://openapi.alipay.com",
	}
	if _, err := env.store.UpdateChannel(context.Background(), ch.ID, pay.ChannelPatch{Config: &updatedCfg}, env.actor); err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}

	g := env.gateway(t, nil)
	h := g.Router()
	token := order.CheckoutToken
	recDefault := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token+"/qr.svg", nil, nil)
	if recDefault.Code != http.StatusOK {
		t.Fatalf("qr.svg status = %d; body %s", recDefault.Code, recDefault.Body.String())
	}

	// Compare against a control channel/order that has only the default code.
	ctrl := env.createChannel(t, "默认码渠道")
	ctrlApp := env.createApp(t, "默认码应用")
	env.bind(t, ctrlApp.App.ID, ctrl.ID)
	ctrlOrder, _, err := env.store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: ctrlApp.App.ID, MerchantOrderNo: "AMT-CTRL", RequestedCents: 1000,
		ProductName: gwStr("默认码商品"), NotifyURL: gwStr("https://notify.example.com/n"),
		ReturnURL: gwStr("https://notify.example.com/r"),
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder ctrl: %v", err)
	}
	if ctrlOrder.Order.PayableCents != order.Order.PayableCents {
		t.Fatalf("control payable = %d, want %d", ctrlOrder.Order.PayableCents, order.Order.PayableCents)
	}
	recCtrl := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+ctrlOrder.CheckoutToken+"/qr.svg", nil, nil)
	if recCtrl.Code != http.StatusOK {
		t.Fatalf("ctrl qr.svg status = %d", recCtrl.Code)
	}
	if recDefault.Body.String() == recCtrl.Body.String() {
		t.Fatalf("amount QR svg equals default QR svg; per-amount payload not used")
	}
	if !strings.Contains(recDefault.Body.String(), "<svg") {
		t.Fatal("amount qr.svg is not SVG")
	}
}

func TestCheckoutTailKindAndBlur(t *testing.T) {
	env := newGWEnv(t)
	ch := env.createChannel(t, "打码码渠道")
	app := env.createApp(t, "打码码应用")
	env.bind(t, app.App.ID, ch.ID)
	order, _, err := env.store.CreateOrder(context.Background(), pay.OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "BLUR-1", RequestedCents: 1000,
		ProductName: gwStr("打码商品"), NotifyURL: gwStr("https://notify.example.com/n"),
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	g := env.gateway(t, nil)
	h := g.Router()
	token := order.CheckoutToken
	// Open order: qr.svg renders and display carries tailCents -1 (lucky red packet).
	recOpen := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token+"/qr.svg", nil, nil)
	if recOpen.Code != http.StatusOK {
		t.Fatalf("open qr.svg status = %d", recOpen.Code)
	}
	stateOpen := decodeMap(t, doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token, nil, nil).Body.Bytes())
	dataOpen := stateOpen["data"].(map[string]any)
	if blurred, _ := dataOpen["qrBlurred"].(bool); blurred {
		t.Errorf("open order qrBlurred = true, want false")
	}
	dispOpen := dataOpen["display"].(map[string]any)
	if dispOpen["tailCents"] != float64(-1) || dispOpen["tailKind"] != "lucky_red_packet" {
		t.Errorf("open display tailCents/tailKind = %v/%v, want -1/lucky_red_packet", dispOpen["tailCents"], dispOpen["tailKind"])
	}
	if checkoutTailKind(0) != "none" || checkoutTailKind(3) != "fee" || checkoutTailKind(-2) != "lucky_red_packet" {
		t.Errorf("checkoutTailKind mapping = %q/%q/%q", checkoutTailKind(0), checkoutTailKind(3), checkoutTailKind(-2))
	}
	pageOpen := doCheap(t, h, http.MethodGet, "/checkout/"+token, nil, nil)
	if !strings.Contains(pageOpen.Body.String(), "幸运红包") || strings.Contains(pageOpen.Body.String(), "含唯一识别尾数") {
		t.Errorf("open checkout page missing 幸运红包 note or still has old wording")
	}
	// Close the order: page hides QR (blurred), state reports qrBlurred, qr.svg 404s.
	if _, err := env.store.CloseOrderImmediate(context.Background(), order.Order.ID, pay.SystemActor(), "test"); err != nil {
		t.Fatalf("CloseOrderImmediate: %v", err)
	}
	stateClosed := decodeMap(t, doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token, nil, nil).Body.Bytes())
	dataClosed := stateClosed["data"].(map[string]any)
	if blurred, _ := dataClosed["qrBlurred"].(bool); !blurred {
		t.Errorf("closed order qrBlurred = false, want true")
	}
	pageClosed := doCheap(t, h, http.MethodGet, "/checkout/"+token, nil, nil)
	body := pageClosed.Body.String()
	if !strings.Contains(body, "二维码已失效") {
		t.Errorf("closed checkout page missing 二维码已失效 mask")
	}
	if strings.Contains(body, `id="check"`) {
		t.Errorf("closed checkout page still renders the check-payment button")
	}
	if rec := doCheap(t, h, http.MethodGet, "/api/public/v1/checkouts/"+token+"/qr.svg", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("closed qr.svg status = %d, want 404", rec.Code)
	}
}
