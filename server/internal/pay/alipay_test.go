package pay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeAlipayServer verifies V3 request signatures and signs responses.
type fakeAlipayServer struct {
	t         *testing.T
	appPub    *rsa.PublicKey
	alipayKey *rsa.PrivateKey
	handler   func(req *http.Request) (int, []byte)
	calls     atomic.Int32
}

func (f *fakeAlipayServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls.Add(1)
	// Verify Authorization header: ALIPAY-SHA256withRSA auth,sign=base64
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "ALIPAY-SHA256withRSA ") {
		f.t.Errorf("missing/bad Authorization header: %q", auth)
		w.WriteHeader(401)
		return
	}
	rest := strings.TrimPrefix(auth, "ALIPAY-SHA256withRSA ")
	parts := strings.SplitN(rest, ",sign=", 2)
	if len(parts) != 2 {
		f.t.Errorf("authorization malformed")
		w.WriteHeader(401)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		f.t.Errorf("bad signature base64")
		w.WriteHeader(401)
		return
	}
	signingString := parts[0] + "\n" + "GET" + "\n" + r.URL.RequestURI() + "\n" + "\n"
	digest := sha256.Sum256([]byte(signingString))
	if err := rsa.VerifyPKCS1v15(f.appPub, crypto.SHA256, digest[:], sig); err != nil {
		f.t.Errorf("request signature invalid: %v", err)
		w.WriteHeader(401)
		return
	}
	if !strings.Contains(parts[0], "app_id=2026000000000001") {
		f.t.Errorf("auth string missing app_id: %s", parts[0])
		w.WriteHeader(401)
		return
	}
	status, body := f.handler(r)
	// Sign response: "<timestamp>\n<nonce>\n<body>\n"
	ts := fmt.Sprintf("%d", time.Now().Unix())
	nonce := "responsenonce123"
	respDigest := sha256.Sum256([]byte(ts + "\n" + nonce + "\n" + string(body) + "\n"))
	respSig, _ := rsa.SignPKCS1v15(rand.Reader, f.alipayKey, crypto.SHA256, respDigest[:])
	w.Header().Set("Alipay-Timestamp", ts)
	w.Header().Set("Alipay-Nonce", nonce)
	w.Header().Set("Alipay-Signature", base64.StdEncoding.EncodeToString(respSig))
	w.Header().Set("Alipay-Trace-Id", "trace-123")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func newFakeAlipay(t *testing.T, handler func(req *http.Request) (int, []byte)) (*httptest.Server, ChannelConfig) {
	t.Helper()
	appKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	platformKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	appPrivPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(appKey)})
	appPubDER, _ := x509.MarshalPKIXPublicKey(&appKey.PublicKey)
	appPubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: appPubDER})
	platformPubDER, _ := x509.MarshalPKIXPublicKey(&platformKey.PublicKey)
	platformPubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: platformPubDER})
	fake := &fakeAlipayServer{t: t, appPub: &appKey.PublicKey, alipayKey: platformKey, handler: handler}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	cfg := ChannelConfig{
		AlipayAppID:        "2026000000000001",
		PrivateKeyPEM:      string(appPrivPEM),
		AlipayPublicKeyPEM: string(platformPubPEM),
		QRCodePayload:      testChannelQR,
		Endpoint:           srv.URL,
	}
	_ = appPubPEM
	return srv, cfg
}

func TestAlipayClientQueryPageSignedAndParsed(t *testing.T) {
	var gotQuery string
	_, cfg := newFakeAlipay(t, func(r *http.Request) (int, []byte) {
		gotQuery = r.URL.RequestURI()
		body, _ := json.Marshal(map[string]any{
			"page_no":    1,
			"page_size":  2,
			"total_size": 3,
			"detail_list": []map[string]any{
				{
					"account_log_id":  "LOG-1",
					"trans_dt":        "2026-01-02 10:00:00",
					"trans_amount":    "12.34",
					"direction":       "收入",
					"other_account":   "13800138000",
					"trans_memo":      "收款",
					"alipay_order_no": "2026010222001",
				},
				{
					"account_log_id": "LOG-2",
					"trans_dt":       "2026-01-02 10:01:00",
					"trans_amount":   "5.00",
					"direction":      "支出",
					"other_account":  "10001",
					"trans_memo":     "提现",
				},
			},
		})
		return 200, body
	})
	client, err := NewAlipayClient(cfg, true)
	if err != nil {
		t.Fatalf("NewAlipayClient: %v", err)
	}
	page, err := client.QueryPage(context.Background(), LedgerQueryRequest{
		StartTime: "2026-01-02 00:00:00",
		EndTime:   "2026-01-02 23:59:59",
		PageNo:    1,
		PageSize:  2,
	})
	if err != nil {
		t.Fatalf("QueryPage: %v", err)
	}
	if page.PageNo != 1 || page.PageSize != 2 || page.TotalSize != 3 || !page.HasMore {
		t.Fatalf("page metadata = %+v", page)
	}
	if page.TraceID != "trace-123" {
		t.Fatalf("traceId = %q", page.TraceID)
	}
	if len(page.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(page.Entries))
	}
	// Sorted canonical query: end_time, page_no, page_size, start_time.
	wantQuery := "/v3/alipay/data/bill/accountlog/query?end_time=2026-01-02%2023%3A59%3A59&page_no=1&page_size=2&start_time=2026-01-02%2000%3A00%3A00"
	if gotQuery != wantQuery {
		t.Fatalf("query = %s\nwant  = %s", gotQuery, wantQuery)
	}
	e0 := page.Entries[0]
	if e0.ProviderEntryID != "LOG-1" || e0.AmountCents != 1234 || e0.Direction != "income" {
		t.Fatalf("entry 0 = %+v", e0)
	}
	if !e0.OccurredAt.Equal(time.Date(2026, 1, 2, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("entry 0 occurred = %v (want 02:00 UTC = 10:00 CST)", e0.OccurredAt)
	}
	if e0.Payer != "13800138000" || e0.Memo != "收款" || e0.RawRef["payerMasked"] == "13800138000" {
		t.Fatalf("entry 0 payer/rawref = %q %q %v", e0.Payer, e0.Memo, e0.RawRef)
	}
	e1 := page.Entries[1]
	if e1.AmountCents != -500 || e1.Direction != "expense" {
		t.Fatalf("entry 1 = %+v", e1)
	}
}

func TestAlipayClientErrorClassification(t *testing.T) {
	cases := []struct {
		status int
		kind   ProviderErrorKind
		retry  bool
	}{
		{401, ProviderErrAuthentication, false},
		{403, ProviderErrAuthorization, false},
		{429, ProviderErrRateLimited, true},
		{500, ProviderErrTransient, true},
		{503, ProviderErrTransient, true},
		{400, ProviderErrPermanent, false},
	}
	for _, tc := range cases {
		_, cfg := newFakeAlipay(t, func(r *http.Request) (int, []byte) {
			return tc.status, []byte(`{"error":"nope"}`)
		})
		client, _ := NewAlipayClient(cfg, true)
		_, err := client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 00:00:00", EndTime: "2026-01-02 01:00:00", PageNo: 1, PageSize: 10})
		if err == nil {
			t.Fatalf("status %d: nil error", tc.status)
		}
		pe, ok := err.(*ProviderError)
		if !ok {
			t.Fatalf("status %d: error type %T", tc.status, err)
		}
		if pe.Kind != tc.kind || pe.Retryable != tc.retry {
			t.Fatalf("status %d: kind=%s retry=%v, want %s/%v", tc.status, pe.Kind, pe.Retryable, tc.kind, tc.retry)
		}
		if strings.Contains(pe.Error(), "2026000000000001") {
			t.Fatalf("error leaks appId: %s", pe.Error())
		}
	}
}

func TestAlipayClientRejectsBadResponseSignature(t *testing.T) {
	// Server signs with a different key than the configured Alipay public key.
	appKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	signingKey, _ := rsa.GenerateKey(rand.Reader, 2048)    // platform key the test server signs with
	configuredKey, _ := rsa.GenerateKey(rand.Reader, 2048) // different key configured as Alipay's public key
	wrongKey := signingKey
	appPriv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(appKey)})
	configuredPubDER, _ := x509.MarshalPKIXPublicKey(&configuredKey.PublicKey)
	wrongPub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: configuredPubDER})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := []byte(`{"page_no":1,"page_size":10,"total_size":0,"detail_list":[]}`)
		ts := "1700000000"
		nonce := "n"
		digest := sha256.Sum256([]byte(ts + "\n" + nonce + "\n" + string(body) + "\n"))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, wrongKey, crypto.SHA256, digest[:])
		w.Header().Set("Alipay-Timestamp", ts)
		w.Header().Set("Alipay-Nonce", nonce)
		w.Header().Set("Alipay-Signature", base64.StdEncoding.EncodeToString(sig))
		w.WriteHeader(200)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	cfg := ChannelConfig{AlipayAppID: "2026000000000001", PrivateKeyPEM: string(appPriv), AlipayPublicKeyPEM: string(wrongPub), Endpoint: srv.URL}
	client, err := NewAlipayClient(cfg, true)
	if err != nil {
		t.Fatalf("NewAlipayClient: %v", err)
	}
	_, err = client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 00:00:00", EndTime: "2026-01-02 01:00:00", PageNo: 1, PageSize: 10})
	if err == nil {
		t.Fatal("bad signature accepted")
	}
	pe, ok := err.(*ProviderError)
	if !ok || pe.Kind != ProviderErrSignature || pe.Code != "response_signature_invalid" {
		t.Fatalf("error = %v", err)
	}
}

func TestAlipayClientValidationAndEndpoint(t *testing.T) {
	priv, pub := testRSAKeyPair(t)
	// Non-official endpoint rejected in production mode.
	cfg := ChannelConfig{AlipayAppID: "2026", PrivateKeyPEM: priv, AlipayPublicKeyPEM: pub, Endpoint: "https://example.com"}
	if _, err := NewAlipayClient(cfg, false); err == nil {
		t.Fatal("non-official endpoint accepted")
	}
	// Public key cannot be a private key.
	cfg = ChannelConfig{AlipayAppID: "2026", PrivateKeyPEM: priv, AlipayPublicKeyPEM: priv, Endpoint: "https://openapi.alipay.com"}
	if _, err := NewAlipayClient(cfg, false); err == nil {
		t.Fatal("private key accepted as public key")
	}
	// Window validation.
	client, err := NewAlipayClient(ChannelConfig{AlipayAppID: "2026", PrivateKeyPEM: priv, AlipayPublicKeyPEM: pub}, false)
	if err != nil {
		t.Fatalf("NewAlipayClient official: %v", err)
	}
	_, err = client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 01:00:00", EndTime: "2026-01-02 00:00:00", PageNo: 1, PageSize: 10})
	if err == nil {
		t.Fatal("inverted window accepted")
	}
	// Page size above max rejected.
	_, err = client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 00:00:00", EndTime: "2026-01-02 01:00:00", PageNo: 1, PageSize: 5000})
	if err == nil {
		t.Fatal("oversize page accepted")
	}
}

func TestAlipayClientPaginationSecondPage(t *testing.T) {
	_, cfg := newFakeAlipay(t, func(r *http.Request) (int, []byte) {
		body, _ := json.Marshal(map[string]any{
			"page_no":    2,
			"page_size":  1,
			"total_size": 2,
			"detail_list": []map[string]any{{
				"account_log_id": "LOG-2", "trans_dt": "2026-01-02 10:01:00", "trans_amount": "1.00", "direction": "income",
			}},
		})
		return 200, body
	})
	client, _ := NewAlipayClient(cfg, true)
	page, err := client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 00:00:00", EndTime: "2026-01-02 23:59:59", PageNo: 2, PageSize: 1})
	if err != nil {
		t.Fatalf("QueryPage page 2: %v", err)
	}
	if page.HasMore || len(page.Entries) != 1 || page.Entries[0].ProviderEntryID != "LOG-2" {
		t.Fatalf("page 2 = %+v", page)
	}
}

func TestAlipayClientDetailedResponseShape(t *testing.T) {
	_, cfg := newFakeAlipay(t, func(r *http.Request) (int, []byte) {
		return 200, []byte(`{"page_no":1,"page_size":10,"total_size":1,"detail_list":[{"accountLogId":"x"}]}`)
	})
	client, _ := NewAlipayClient(cfg, true)
	_, err := client.QueryPage(context.Background(), LedgerQueryRequest{StartTime: "2026-01-02 00:00:00", EndTime: "2026-01-02 01:00:00", PageNo: 1, PageSize: 10})
	if err == nil {
		t.Fatal("camelCase unsupported representation accepted")
	}
}
