package paygateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/pay-kit/sign"
)

const (
	// nonceReserve is added to the clock-skew window when computing the nonce
	// TTL so a request at the edge of the window cannot reuse a recently
	// pruned nonce.
	nonceReserve = 2 * time.Minute
)

// authenticatedApp is the cryptographic app identity behind one native API
// request.
type authenticatedApp struct {
	app      pay.App
	secret   []byte
	verified sign.Verified
}

// nativeAuth verifies the five X-PerPay-* headers with HMAC and consumes the
// nonce. Every failure returns the same 401 api_authentication_failed (no
// appid existence oracle). The body must already be read (exact bytes).
func (g *Gateway) nativeAuth(r *http.Request, body []byte) (*authenticatedApp, *bodyError) {
	headers := r.Header
	auth := sign.Authentication{
		Version:   headers.Get(sign.HeaderSignatureVersion),
		ClientID:  headers.Get(sign.HeaderClientID),
		Timestamp: headers.Get(sign.HeaderTimestamp),
		Nonce:     headers.Get(sign.HeaderNonce),
		Signature: headers.Get(sign.HeaderSignature),
	}
	if auth.ClientID == "" || auth.Timestamp == "" || auth.Nonce == "" || auth.Signature == "" {
		return nil, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "请求签名认证失败")
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	app, err := g.store.GetAppByAppID(ctx, auth.ClientID)
	if err != nil {
		return nil, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "请求签名认证失败")
	}
	secret, err := g.store.APISecretRaw(ctx, app.ID)
	if err != nil {
		return nil, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "请求签名认证失败")
	}
	verified, verr := sign.Verify(sign.VerifyInput{
		Secret:         secret,
		Method:         r.Method,
		Target:         requestTarget(r),
		Body:           body,
		Authentication: auth,
	}, sign.WithVerificationTime(g.now()))
	if verr != nil {
		return nil, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "请求签名认证失败")
	}
	// Consume the nonce after a successful signature check: a bad signature
	// must not burn a nonce (anti-DoS), a valid one can only be used once.
	nonceTTL := sign.DefaultMaxClockSkew + nonceReserve
	if err := g.store.RecordNonce(ctx, auth.ClientID, verified.Nonce, g.now().Add(nonceTTL)); err != nil {
		if pay.IsCode(err, pay.CodeNonceReplayed) {
			return nil, bodyErr(http.StatusConflict, "api_nonce_replayed", "请求 nonce 已使用")
		}
		return nil, bodyErr(http.StatusInternalServerError, "internal_error", "服务暂时不可用，请稍后重试")
	}
	return &authenticatedApp{app: app, secret: secret, verified: verified}, nil
}

// requestTarget reconstructs the signed origin-form target (path + raw query)
// from the incoming request. Go's server parsing keeps URL.EscapedPath and
// RawQuery; the canonicalizer re-normalizes them.
func requestTarget(r *http.Request) string {
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if r.URL.RawQuery == "" {
		return path
	}
	return path + "?" + r.URL.RawQuery
}

// requireAPIApp authenticates the native API request and applies the per-app
// token bucket. Returns the app or writes the error and returns nil.
func (g *Gateway) requireAPIApp(w http.ResponseWriter, r *http.Request, body []byte) (*authenticatedApp, bool) {
	// Read appid first so the per-app bucket can throttle unauthenticated
	// floods against a known appid before touching HMAC/DB.
	clientID := strings.TrimSpace(r.Header.Get(sign.HeaderClientID))
	if allowed, retry := g.apiLimiter.allow("api:"+clientID, g.now()); !allowed {
		writeGatewayError(w, r, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后重试", retry)
		return nil, false
	}
	auth, berr := g.nativeAuth(r, body)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return nil, false
	}
	if auth.app.Status != pay.AppStatusActive {
		writeGatewayError(w, r, http.StatusServiceUnavailable, "pay_site_paused", "应用已暂停接单", time.Minute)
		return nil, false
	}
	return auth, true
}

// readNativeBody reads at most maxNativeBodyBytes; a larger body is 413.
func readNativeBody(r *http.Request) ([]byte, *bodyError) {
	limited := io.LimitReader(r.Body, maxNativeBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, bodyErr(http.StatusBadRequest, "invalid_request", "读取请求体失败")
	}
	if len(body) > maxNativeBodyBytes {
		return nil, bodyErr(http.StatusRequestEntityTooLarge, "request_too_large", "请求体超过 16 KiB 上限")
	}
	return body, nil
}

// nativeOrderRequest is the POST /api/v1/orders body.
type nativeOrderRequest struct {
	MerchantOrderNo string          `json:"merchant_order_no"`
	IdempotencyKey  *string         `json:"idempotency_key,omitempty"`
	AmountCents     *int64          `json:"amount_cents"`
	RequestedCents  *int64          `json:"requested_cents,omitempty"` // accepted alias
	Currency        string          `json:"currency,omitempty"`
	ProductName     *string         `json:"product_name,omitempty"`
	Note            *string         `json:"note,omitempty"`
	NotifyURL       *string         `json:"notify_url,omitempty"`
	ReturnURL       *string         `json:"return_url,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
}

// PII gate: the native API intentionally does not accept buyer identity
// fields; unknown keys are rejected to keep the surface closed (and to avoid
// silently storing PII in metadata/notes).
var allowedNativeOrderKeys = map[string]bool{
	"merchant_order_no": true, "idempotency_key": true,
	"amount_cents": true, "requested_cents": true, "currency": true,
	"product_name": true, "note": true, "notify_url": true, "return_url": true,
	"metadata": true,
}

func decodeStrictOrderBody(body []byte) (nativeOrderRequest, *bodyError) {
	if len(body) == 0 {
		return nativeOrderRequest{}, bodyErr(http.StatusBadRequest, "invalid_request", "请求体不能为空")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nativeOrderRequest{}, bodyErr(http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
	}
	for key := range raw {
		if !allowedNativeOrderKeys[key] {
			return nativeOrderRequest{}, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "不支持的字段："+key)
		}
	}
	var req nativeOrderRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nativeOrderRequest{}, bodyErr(http.StatusBadRequest, "invalid_request", "请求体格式无效")
	}
	if req.AmountCents == nil && req.RequestedCents != nil {
		req.AmountCents = req.RequestedCents
	}
	if req.AmountCents == nil {
		return nativeOrderRequest{}, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "缺少 amount_cents")
	}
	if c := strings.ToUpper(strings.TrimSpace(req.Currency)); c != "" && c != "CNY" {
		return nativeOrderRequest{}, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "仅支持 CNY")
	}
	if strings.TrimSpace(req.MerchantOrderNo) == "" {
		return nativeOrderRequest{}, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "缺少 merchant_order_no")
	}
	return req, nil
}

// nativeOrderData is the native API order DTO (PerPay-compatible field names).
type nativeOrderData struct {
	OrderID              string             `json:"order_id"`
	MerchantOrderNo      string             `json:"merchant_order_no"`
	Version              int                `json:"version"`
	RequestedAmountCents int64              `json:"requested_amount_cents"`
	PayableAmountCents   int64              `json:"payable_amount_cents"`
	ReceivedAmountCents  int64              `json:"received_amount_cents"`
	Currency             string             `json:"currency"`
	Checkout             nativeCheckoutPart `json:"checkout"`
	Payment              nativePaymentPart  `json:"payment"`
	ProductName          string             `json:"product_name,omitempty"`
	Note                 *string            `json:"note,omitempty"`
	CreatedAt            time.Time          `json:"created_at"`
	ExpiresAt            time.Time          `json:"expires_at"`
	PaidAt               *time.Time         `json:"paid_at,omitempty"`
	ConfirmedAt          *time.Time         `json:"confirmed_at,omitempty"`
	ClosedAt             *time.Time         `json:"closed_at,omitempty"`
}

type nativeCheckoutPart struct {
	Status      string     `json:"status"`
	CheckoutURL string     `json:"checkout_url"`
	StateURL    string     `json:"state_url"`
	Token       string     `json:"token,omitempty"`
	ExpiresAt   time.Time  `json:"expires_at"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
}

type nativePaymentPart struct {
	Status string `json:"status"`
	Basis  string `json:"basis"`
}

func (g *Gateway) checkoutURL(token string) string {
	return g.publicBase + "/checkout/" + token
}

func (g *Gateway) checkoutStateURL(token string) string {
	return g.publicBase + "/api/public/v1/checkouts/" + token
}

func (g *Gateway) toNativeOrder(order pay.Order, token string) nativeOrderData {
	received := int64(0)
	if order.ReceivedCents != nil {
		received = *order.ReceivedCents
	}
	product := ""
	if order.ProductName != nil {
		product = *order.ProductName
	}
	data := nativeOrderData{
		OrderID:              order.ID,
		MerchantOrderNo:      order.MerchantOrderNo,
		Version:              order.Version,
		RequestedAmountCents: order.RequestedCents,
		PayableAmountCents:   order.PayableCents,
		ReceivedAmountCents:  received,
		Currency:             "CNY",
		Checkout: nativeCheckoutPart{
			Status:    order.CheckoutStatus,
			ExpiresAt: order.ExpiresAt,
			ClosedAt:  order.ClosedAt,
		},
		Payment: nativePaymentPart{
			Status: order.PaymentStatus,
			Basis:  order.Basis,
		},
		ProductName: product,
		Note:        order.Note,
		CreatedAt:   order.CreatedAt,
		ExpiresAt:   order.ExpiresAt,
		PaidAt:      order.PaidAt,
		ConfirmedAt: order.ConfirmedAt,
		ClosedAt:    order.ClosedAt,
	}
	if token != "" {
		data.Checkout.Token = token
		data.Checkout.CheckoutURL = g.checkoutURL(token)
		data.Checkout.StateURL = g.checkoutStateURL(token)
	}
	return data
}

// ---------------------------------------------------------------------------
// native API handlers
// ---------------------------------------------------------------------------

func (g *Gateway) nativeCreateOrder(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	req, berr := decodeStrictOrderBody(body)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	meta := requestMetaFrom(r.Context())
	actor := pay.Actor{Name: "gateway:" + auth.app.AppID, IP: strPtrOrNil(meta.IP)}
	var metadata json.RawMessage
	if len(req.Metadata) > 0 {
		// Native API orders always deliver perpay:webhook:v1. Strip the
		// EasyPay delivery keys from client metadata so it cannot spoof the
		// notify protocol or pid; the order row's NotifyFormat is authoritative.
		var metaMap map[string]any
		if err := json.Unmarshal(req.Metadata, &metaMap); err == nil && metaMap != nil {
			for _, key := range []string{"epay_protocol", "epay_pid", "epay_param"} {
				delete(metaMap, key)
			}
			if cleaned, merr := json.Marshal(metaMap); merr == nil {
				metadata = cleaned
			} else {
				metadata = req.Metadata
			}
		} else {
			metadata = req.Metadata
		}
	}
	created, replay, err := g.store.CreateOrder(ctx, pay.OrderCreateInput{
		AppRowID:        auth.app.ID,
		MerchantOrderNo: req.MerchantOrderNo,
		IdempotencyKey:  req.IdempotencyKey,
		RequestedCents:  *req.AmountCents,
		ProductName:     req.ProductName,
		Note:            req.Note,
		NotifyURL:       req.NotifyURL,
		ReturnURL:       req.ReturnURL,
		Metadata:        metadata,
		NotifyFormat:    pay.NotifyFormatWebhook,
	}, actor)
	if err != nil {
		writePayError(w, r, g.logger, "nativeCreateOrder", err)
		return
	}
	token := created.CheckoutToken
	if replay && token == "" {
		// Fallback: if the replay response lacks the token, reuse the stored
		// sealed token (never rotate it, or the buyer's existing link breaks).
		token, err = g.store.CheckoutToken(ctx, created.Order.ID)
		if err != nil {
			writePayError(w, r, g.logger, "nativeCreateOrder replay token", err)
			return
		}
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"data": g.toNativeOrder(created.Order, token)})
}

func (g *Gateway) nativeGetOrder(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	orderID := strings.TrimSpace(chiParam(r, "orderId"))
	if orderID == "" {
		writeGatewayError(w, r, http.StatusNotFound, "order_not_found", "订单不存在", 0)
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	order, err := g.store.GetOrder(ctx, orderID)
	if err != nil {
		writePayError(w, r, g.logger, "nativeGetOrder", err)
		return
	}
	if order.AppID != auth.app.ID {
		// Cross-app read must not leak existence.
		writeGatewayError(w, r, http.StatusNotFound, "order_not_found", "订单不存在", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": g.toNativeOrder(order, "")})
}

func (g *Gateway) nativeGetOrderByMerchantNo(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	merchantNo := strings.TrimSpace(chiParam(r, "merchantOrderNo"))
	ctx, cancel := requestContext(r)
	defer cancel()
	order, err := g.store.GetOrderByMerchantNo(ctx, auth.app.ID, merchantNo)
	if err != nil {
		writePayError(w, r, g.logger, "nativeGetOrderByMerchantNo", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": g.toNativeOrder(order, "")})
}

func (g *Gateway) nativeCloseOrder(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	orderID := strings.TrimSpace(chiParam(r, "orderId"))
	ctx, cancel := requestContext(r)
	defer cancel()
	existing, err := g.store.GetOrder(ctx, orderID)
	if err != nil {
		writePayError(w, r, g.logger, "nativeCloseOrder get", err)
		return
	}
	if existing.AppID != auth.app.ID {
		writeGatewayError(w, r, http.StatusNotFound, "order_not_found", "订单不存在", 0)
		return
	}
	meta := requestMetaFrom(r.Context())
	actor := pay.Actor{Name: "gateway:" + auth.app.AppID, IP: strPtrOrNil(meta.IP)}
	updated, err := g.store.CloseOrder(ctx, orderID, actor)
	if err != nil {
		writePayError(w, r, g.logger, "nativeCloseOrder", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": g.toNativeOrder(updated, "")})
}

func (g *Gateway) nativeGetEvent(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	eventID := strings.TrimSpace(chiParam(r, "eventId"))
	ctx, cancel := requestContext(r)
	defer cancel()
	ev, err := g.store.GetEvent(ctx, eventID)
	if err != nil {
		writePayError(w, r, g.logger, "nativeGetEvent", err)
		return
	}
	if ev.AppID != auth.app.ID {
		writeGatewayError(w, r, http.StatusNotFound, "event_not_found", "事件不存在", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"event_id":      ev.ID,
		"order_id":      ev.OrderID,
		"event_type":    ev.EventType,
		"order_version": ev.OrderVersion,
		"occurred_at":   ev.OccurredAt,
		"revoked":       ev.Revoked,
		"payload":       jsonBody(ev.Payload),
	}})
}

func (g *Gateway) nativeSystemStatus(w http.ResponseWriter, r *http.Request) {
	body, berr := readNativeBody(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	auth, ok := g.requireAPIApp(w, r, body)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"status":           "ok",
		"app_status":       auth.app.Status,
		"appid":            auth.app.AppID,
		"currency":         "CNY",
		"server_time":      g.now().UTC(),
		"protocol_version": sign.SignatureVersion,
	}})
}

func strPtrOrNil(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func chiParam(r *http.Request, name string) string {
	return chi.URLParam(r, name)
}

func parseIntQuery(r *http.Request, name string) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}
