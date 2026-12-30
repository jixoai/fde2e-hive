package paygateway

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/pay-kit/epay"
)

// EasyPay credential key names inside pay_apps.sealed_epay_config. Aliases are
// accepted so operator-entered configs keep working across documentation
// revisions.
const (
	epayV1KeyName          = "v1Key"
	epayV2PrivateKeyName   = "v2PrivateKey"
	epayV2AppPublicKeyName = "v2AppPublicKey"
)

type epayCreds struct {
	PID         string
	V1Key       string
	V2Private   *rsa.PrivateKey
	V2AppPublic *rsa.PublicKey
}

func loadEpayCreds(pid string, cfg map[string]string) (epayCreds, error) {
	creds := epayCreds{PID: pid}
	creds.V1Key = firstNonEmptyString(
		cfg[epayV1KeyName], cfg["v1_key"], cfg["md5Key"], cfg["md5_key"], cfg["key"],
	)
	privRaw := firstNonEmptyString(
		cfg[epayV2PrivateKeyName], cfg["v2_private_key"], cfg["v2PrivateKeyPEM"], cfg["privateKey"], cfg["private_key"],
	)
	pubRaw := firstNonEmptyString(
		cfg[epayV2AppPublicKeyName], cfg["v2_app_public_key"], cfg["v2PublicKey"], cfg["v2_public_key"], cfg["publicKey"], cfg["public_key"],
	)
	if privRaw != "" {
		key, err := epay.ParseRSAPrivateKey(privRaw)
		if err != nil {
			return creds, err
		}
		creds.V2Private = key
	}
	if pubRaw != "" {
		key, err := epay.ParseRSAPublicKey(pubRaw)
		if err != nil {
			return creds, err
		}
		creds.V2AppPublic = key
	}
	return creds, nil
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// epayAllowedFields is the accepted parameter set across EasyPay endpoints:
// the kit create whitelist plus the query/list/close control fields.
var epayAllowedFields = func() map[string]bool {
	out := make(map[string]bool)
	for _, name := range epay.CreateFields {
		out[name] = true
	}
	for _, name := range []string{"trade_no", "act", "page", "limit", "page_size", "status"} {
		out[name] = true
	}
	return out
}()

func validateEpayFields(params epay.Params) error {
	for name := range params {
		if !epayAllowedFields[name] {
			return &epay.Error{Code: epay.CodeInvalidParameters, Message: "parameter name is not in the allowed field set"}
		}
	}
	return nil
}

// requestedProtocol resolves V1 vs V2 from sign_type. When absent the endpoint
// default applies (V2 namespace /api/pay/* defaults to RSA, legacy V1
// endpoints default to MD5).
func requestedProtocol(params epay.Params, defaultV2 bool) epay.Protocol {
	switch strings.ToUpper(strings.TrimSpace(params["sign_type"])) {
	case "RSA":
		return epay.ProtocolV2
	case "MD5":
		return epay.ProtocolV1
	default:
		if defaultV2 {
			return epay.ProtocolV2
		}
		return epay.ProtocolV1
	}
}

// authenticateEpayRequest parses the form, resolves the app by pid, enforces
// the per-app bucket and verifies the signature for the selected protocol.
// It returns (params, protocol, app, creds, ok), matching parseAndVerifyEpay.
func (g *Gateway) authenticateEpayRequest(w http.ResponseWriter, r *http.Request, defaultV2 bool, create bool) (epay.Params, epay.Protocol, pay.App, epayCreds, bool) {
	params, protocol, app, creds, berr := g.parseAndVerifyEpayRequest(r, defaultV2, create)
	if berr != nil {
		if berr.Retry > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(berr.Retry)))
		}
		// Check whether a signing key is known so the failure envelope can be
		// signed when possible; the error is informational, never trusted.
		payload := map[string]any{"code": -1, "msg": berr.Message}
		if creds.V1Key != "" && protocol == epay.ProtocolV1 {
			payload = signV1Response(payload, creds.V1Key)
		} else if creds.V2Private != nil {
			payload = signV2Response(payload, creds.V2Private, g.now())
		}
		writeJSON(w, berr.Status, payload)
		return nil, protocol, pay.App{}, epayCreds{}, false
	}
	return params, protocol, app, creds, true
}

func (g *Gateway) parseAndVerifyEpay(r *http.Request, defaultV2 bool, create bool) (epay.Params, epay.Protocol, pay.App, epayCreds, *bodyError) {
	body, berr := readEpayBody(r)
	if berr != nil {
		return nil, epay.ProtocolV1, pay.App{}, epayCreds{}, berr
	}
	params, err := epay.Parse(r.URL.RawQuery, body, true)
	if err != nil {
		return nil, epay.ProtocolV1, pay.App{}, epayCreds{}, bodyErr(http.StatusBadRequest, "invalid_request", "表单参数格式无效")
	}
	protocol := requestedProtocol(params, defaultV2)
	if defaultV2 {
		if st := strings.ToUpper(strings.TrimSpace(params["sign_type"])); st != "" && st != "RSA" {
			return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "V2 接口仅接受 RSA 签名")
		}
		protocol = epay.ProtocolV2
	}
	if create {
		if err := epay.ValidateCreateFields(params); err != nil {
			return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusBadRequest, "invalid_request", "包含不支持的参数")
		}
	} else if err := validateEpayFields(params); err != nil {
		return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusBadRequest, "invalid_request", "包含不支持的参数")
	}
	pid := strings.TrimSpace(params["pid"])
	if pid == "" {
		return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "签名认证失败")
	}
	if allowed, retry := g.apiLimiter.allow("api:"+pid, g.now()); !allowed {
		return nil, protocol, pay.App{}, epayCreds{}, &bodyError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "请求过于频繁，请稍后重试", Retry: retry}
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	app, err := g.store.GetAppByEpayPid(ctx, pid)
	if err != nil {
		return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "签名认证失败")
	}
	_, cfg, err := g.store.EpayCredentials(ctx, app.ID)
	if err != nil {
		return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "签名认证失败")
	}
	creds, cerr := loadEpayCreds(pid, cfg)
	if cerr != nil {
		return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusServiceUnavailable, "pay_not_configured", "易支付凭据未配置或无效")
	}
	switch protocol {
	case epay.ProtocolV1:
		if creds.V1Key == "" || !epay.VerifyV1(params, creds.V1Key) {
			return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "签名认证失败")
		}
	case epay.ProtocolV2:
		if err := epay.AssertTimestamp(params, g.now()); err != nil {
			return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "时间戳超出允许窗口")
		}
		if creds.V2AppPublic == nil || !epay.VerifyV2(params, creds.V2AppPublic) {
			return nil, protocol, pay.App{}, epayCreds{}, bodyErr(http.StatusUnauthorized, "api_authentication_failed", "签名认证失败")
		}
	}
	if app.Status != pay.AppStatusActive {
		return nil, protocol, pay.App{}, epayCreds{}, &bodyError{Status: http.StatusServiceUnavailable, Code: "pay_site_paused", Message: "应用已暂停接单", Retry: time.Minute}
	}
	return params, protocol, app, creds, nil
}

func readEpayBody(r *http.Request) ([]byte, *bodyError) {
	if r.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, epay.MaxFormBytes+1))
	if err != nil {
		return nil, bodyErr(http.StatusBadRequest, "invalid_request", "读取请求体失败")
	}
	if len(body) > epay.MaxFormBytes {
		return nil, bodyErr(http.StatusRequestEntityTooLarge, "request_too_large", "表单参数过大")
	}
	return body, nil
}

// createEpayOrder validates the EasyPay create parameters and maps them to
// store.CreateOrder (money = original requested price in yuan).
func (g *Gateway) createEpayOrder(ctx context.Context, r *http.Request, app pay.App, params epay.Params, protocol epay.Protocol, creds epayCreds) (pay.OrderCreated, bool, *bodyError) {
	if err := epay.ValidateCreate(params); err != nil {
		return pay.OrderCreated{}, false, epayValidationBodyErr(err)
	}
	payType := strings.ToLower(strings.TrimSpace(params["type"]))
	if payType != "alipay" {
		return pay.OrderCreated{}, false, bodyErr(http.StatusBadRequest, "unsupported_payment_type", "仅支持 alipay 支付类型")
	}
	cents, err := epay.ValidateMoneyField(params)
	if err != nil {
		return pay.OrderCreated{}, false, epayValidationBodyErr(err)
	}
	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	name := epay.TruncateName(params["name"])
	if strings.TrimSpace(name) == "" {
		return pay.OrderCreated{}, false, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "缺少商品名称")
	}
	var notifyURL, returnURL *string
	if raw := strings.TrimSpace(params["notify_url"]); raw != "" {
		if err := epay.ValidateCallbackURL(raw, outTradeNo); err != nil {
			return pay.OrderCreated{}, false, epayValidationBodyErr(err)
		}
		v := raw
		notifyURL = &v
	}
	if raw := strings.TrimSpace(params["return_url"]); raw != "" {
		if err := epay.ValidateCallbackURL(raw, outTradeNo); err != nil {
			return pay.OrderCreated{}, false, epayValidationBodyErr(err)
		}
		v := raw
		returnURL = &v
	}
	// Persist the EasyPay protocol + pid + param for rendering notifications,
	// and set NotifyFormat explicitly (the order row is the source of truth;
	// metadata is never trusted for delivery format).
	metaMap := map[string]any{"epay_protocol": string(protocol), "epay_pid": creds.PID}
	if param, ok := params["param"]; ok && strings.TrimSpace(param) != "" {
		metaMap["epay_param"] = param
	}
	metadata, merr := json.Marshal(metaMap)
	if merr != nil {
		return pay.OrderCreated{}, false, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "请求参数无效")
	}
	meta := requestMetaFrom(r.Context())
	actor := pay.Actor{Name: "epay:" + app.AppID, IP: strPtrOrNil(meta.IP)}
	notifyFormat := pay.NotifyFormatEpayV1
	if protocol == epay.ProtocolV2 {
		notifyFormat = pay.NotifyFormatEpayV2
	}
	created, replay, oerr := g.store.CreateOrder(ctx, pay.OrderCreateInput{
		AppRowID:        app.ID,
		MerchantOrderNo: outTradeNo,
		RequestedCents:  cents,
		ProductName:     &name,
		NotifyURL:       notifyURL,
		ReturnURL:       returnURL,
		Metadata:        metadata,
		NotifyFormat:    notifyFormat,
	}, actor)
	if oerr != nil {
		return pay.OrderCreated{}, false, domainBodyError(oerr)
	}
	return created, replay, nil
}

func epayValidationBodyErr(err error) *bodyError {
	status := http.StatusBadRequest
	code := "invalid_request"
	var ee *epay.Error
	if errors.As(err, &ee) {
		switch ee.Code {
		case epay.CodeUnsupportedMethod:
			status = http.StatusNotImplemented
		case epay.CodeUnsupportedType:
			code = "unsupported_payment_type"
		case epay.CodeInvalidMoney:
			code = "invalid_money"
		case epay.CodeInvalidOrderNo:
			code = "invalid_out_trade_no"
		case epay.CodeInvalidReturnURL:
			code = "invalid_return_url"
		}
	}
	return bodyErr(status, code, epayErrorMessage(err))
}

func epayErrorMessage(err error) string {
	var ee *epay.Error
	if errors.As(err, &ee) {
		switch ee.Code {
		case epay.CodeInvalidMoney, epay.CodeMissingParameter:
			return "金额或必填参数无效"
		case epay.CodeInvalidOrderNo:
			return "out_trade_no 格式无效"
		case epay.CodeInvalidReturnURL:
			return "回调地址无效"
		case epay.CodeUnsupportedType:
			return "仅支持 alipay 支付类型"
		default:
			return "参数校验失败"
		}
	}
	return "参数校验失败"
}

func domainBodyError(err error) *bodyError {
	var pe *pay.Error
	if errors.As(err, &pe) {
		status := pe.Status
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		msg := pe.Message
		if msg == "" {
			msg = "请求失败"
		}
		return &bodyError{Status: status, Code: wireCode(pe.Code), Message: msg, Retry: pe.RetryAfter}
	}
	return bodyErr(http.StatusInternalServerError, "internal_error", "服务暂时不可用，请稍后重试")
}

// ---------------------------------------------------------------------------
// response signing helpers
// ---------------------------------------------------------------------------

// signV2Response adds timestamp/sign_type/sign to a scalar response map using
// the platform private key. Nested objects/arrays are skipped by the kit's
// SignV2Values (PerPay behavior).
func signV2Response(values map[string]any, key *rsa.PrivateKey, now time.Time) map[string]any {
	if values == nil {
		values = map[string]any{}
	}
	values["timestamp"] = strconv.FormatInt(now.Unix(), 10)
	values["sign_type"] = "RSA"
	if key != nil {
		signable := make(epay.Signable, len(values))
		for k, v := range values {
			signable[k] = v
		}
		if sig, err := epay.SignV2Values(signable, key); err == nil {
			values["sign"] = sig
		}
	}
	return values
}

// signV1Response adds sign_type/sign to a scalar response map using MD5.
func signV1Response(values map[string]any, key string) map[string]any {
	if values == nil {
		values = map[string]any{}
	}
	if key == "" {
		return values
	}
	params := epay.Params{}
	for k, v := range values {
		switch typed := v.(type) {
		case string:
			params[k] = typed
		case int:
			params[k] = strconv.Itoa(typed)
		case int64:
			params[k] = strconv.FormatInt(typed, 10)
		case bool:
			if typed {
				params[k] = "1"
			}
		}
	}
	if sig, err := epay.SignV1(params, key); err == nil {
		values["sign"] = sig
		values["sign_type"] = "MD5"
	}
	return values
}

// epayOrderFields maps an order to EasyPay's scalar fields.
func epayOrderFields(order pay.Order) map[string]any {
	money := ""
	if order.RequestedCents > 0 {
		if v, err := epay.MoneyFromCents(order.RequestedCents); err == nil {
			money = v
		}
	}
	payable := ""
	if v, err := epay.MoneyFromCents(order.PayableCents); err == nil {
		payable = v
	}
	tradeStatus := "WAIT_BUYER_PAY"
	if order.PaymentStatus == pay.PaymentStatusConfirmed {
		tradeStatus = "TRADE_SUCCESS"
	}
	name := ""
	if order.ProductName != nil {
		name = *order.ProductName
	}
	fields := map[string]any{
		"out_trade_no": order.MerchantOrderNo,
		"trade_no":     order.ID,
		"name":         name,
		"money":        money,
		"payable":      payable,
		"status":       order.PaymentStatus,
		"trade_status": tradeStatus,
		"order_status": order.CheckoutStatus,
	}
	if order.PaidAt != nil {
		fields["paid_at"] = order.PaidAt.UTC().Format(time.RFC3339)
	}
	if order.ClosedAt != nil {
		fields["closed_at"] = order.ClosedAt.UTC().Format(time.RFC3339)
	}
	return fields
}

// ---------------------------------------------------------------------------
// V1 endpoints: /submit.php, /mapi.php, /api.php, /api/merchant/*
// ---------------------------------------------------------------------------

func (g *Gateway) epaySubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeGatewayError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "请求方法不支持", 0)
		return
	}
	params, protocol, app, creds, berr := g.parseAndVerifyEpayRequest(r, false, true)
	if berr != nil {
		g.epaySubmitErrorPage(w, r, berr)
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	created, replay, berr := g.createEpayOrder(ctx, r, app, params, protocol, creds)
	if berr != nil {
		g.epaySubmitErrorPage(w, r, berr)
		return
	}
	token := created.CheckoutToken
	if replay && token == "" {
		var terr error
		token, terr = g.store.CheckoutToken(ctx, created.Order.ID)
		if terr != nil {
			g.epaySubmitErrorPage(w, r, domainBodyError(terr))
			return
		}
	}
	if token == "" {
		g.epaySubmitErrorPage(w, r, bodyErr(http.StatusConflict, "checkout_token_unavailable", "订单收银台令牌不可用，请重新创建订单"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, g.checkoutURL(token), http.StatusFound)
}

// parseAndVerifyEpayRequest is the non-writing EasyPay auth path shared by
// submit.php (which renders an HTML error page instead of JSON).
func (g *Gateway) parseAndVerifyEpayRequest(r *http.Request, defaultV2 bool, create bool) (epay.Params, epay.Protocol, pay.App, epayCreds, *bodyError) {
	params, protocol, app, creds, berr := g.parseAndVerifyEpay(r, defaultV2, create)
	return params, protocol, app, creds, berr
}

func (g *Gateway) epaySubmitErrorPage(w http.ResponseWriter, r *http.Request, berr *bodyError) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	if berr.Retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(berr.Retry)))
	}
	w.WriteHeader(berr.Status)
	_, _ = w.Write([]byte("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>支付请求失败</title></head><body><h1>支付请求失败</h1><p>" +
		html.EscapeString(berr.Message) + "</p></body></html>"))
}

func (g *Gateway) epayMapi(w http.ResponseWriter, r *http.Request) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, false, true)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	created, replay, berr := g.createEpayOrder(ctx, r, app, params, protocol, creds)
	if berr != nil {
		g.writeEpayFailure(w, r, berr, false, creds)
		return
	}
	token := created.CheckoutToken
	if replay && token == "" {
		var terr error
		token, terr = g.store.CheckoutToken(ctx, created.Order.ID)
		if terr != nil {
			g.writeEpayFailure(w, r, domainBodyError(terr), false, creds)
			return
		}
	}
	if token == "" {
		g.writeEpayFailure(w, r, bodyErr(http.StatusConflict, "checkout_token_unavailable", "订单收银台令牌不可用，请重新创建订单"), false, creds)
		return
	}
	order := created.Order
	money, _ := epay.MoneyFromCents(order.RequestedCents)
	writeJSON(w, http.StatusOK, map[string]any{
		"code":         1,
		"msg":          "ok",
		"trade_no":     order.ID,
		"out_trade_no": order.MerchantOrderNo,
		"money":        money,
		"payurl":       g.checkoutURL(token),
		"qrcode":       g.publicBase + "/api/public/v1/checkouts/" + token + "/qr.svg",
	})
}

// epayAPI handles GET/POST /api.php (act=query|order|orders).
func (g *Gateway) epayAPI(w http.ResponseWriter, r *http.Request) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, false, false)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	act := strings.ToLower(strings.TrimSpace(params["act"]))
	switch act {
	case "query", "order":
		order, berr := g.lookupEpayOrder(ctx, app, params)
		if berr != nil {
			g.writeEpayFailure(w, r, berr, protocol == epay.ProtocolV1, creds)
			return
		}
		fields := epayOrderFields(order)
		if act == "order" {
			token, terr := g.store.CheckoutToken(ctx, order.ID)
			if terr == nil && token != "" {
				fields["payurl"] = g.checkoutURL(token)
			}
		}
		code := 0
		if protocol == epay.ProtocolV1 {
			code = 1
		}
		payload := map[string]any{"code": code, "msg": "ok"}
		for k, v := range fields {
			payload[k] = v
		}
		if protocol == epay.ProtocolV1 {
			payload = signV1Response(payload, creds.V1Key)
		} else {
			payload = signV2Response(payload, creds.V2Private, g.now())
		}
		writeJSON(w, http.StatusOK, payload)
	case "orders":
		limit := parseIntQuery(r, "limit")
		if limit <= 0 {
			limit = 50
		}
		if limit > 200 {
			limit = 200
		}
		var statusFilter *string
		if s := strings.TrimSpace(params["status"]); s != "" {
			s = strings.ToUpper(s)
			statusFilter = &s
		}
		orders, err := g.store.ListOrders(ctx, pay.OrderFilter{AppID: &app.ID, PaymentStatus: statusFilter, Limit: limit})
		if err != nil {
			g.writeEpayFailure(w, r, domainBodyError(err), protocol == epay.ProtocolV1, creds)
			return
		}
		items := make([]map[string]any, 0, len(orders))
		for _, o := range orders {
			items = append(items, epayOrderFields(o))
		}
		code := 0
		if protocol == epay.ProtocolV1 {
			code = 1
		}
		payload := map[string]any{"code": code, "msg": "ok", "total": len(items), "data": items}
		if protocol == epay.ProtocolV1 {
			payload = signV1Response(payload, creds.V1Key)
		} else {
			payload = signV2Response(payload, creds.V2Private, g.now())
		}
		writeJSON(w, http.StatusOK, payload)
	default:
		g.writeEpayFailure(w, r, bodyErr(http.StatusBadRequest, "invalid_request", "act 仅支持 query、order 或 orders"), protocol == epay.ProtocolV1, creds)
	}
}

func (g *Gateway) lookupEpayOrder(ctx context.Context, app pay.App, params epay.Params) (pay.Order, *bodyError) {
	if outTradeNo := strings.TrimSpace(params["out_trade_no"]); outTradeNo != "" {
		order, err := g.store.GetOrderByMerchantNo(ctx, app.ID, outTradeNo)
		if err != nil {
			return pay.Order{}, domainBodyError(err)
		}
		return order, nil
	}
	if tradeNo := strings.TrimSpace(params["trade_no"]); tradeNo != "" {
		order, err := g.store.GetOrder(ctx, tradeNo)
		if err != nil {
			return pay.Order{}, domainBodyError(err)
		}
		if order.AppID != app.ID {
			return pay.Order{}, bodyErr(http.StatusNotFound, "order_not_found", "订单不存在")
		}
		return order, nil
	}
	return pay.Order{}, bodyErr(http.StatusUnprocessableEntity, "invalid_request", "缺少 out_trade_no 或 trade_no")
}

// writeEpayFailure writes an EasyPay failure envelope. V1 uses code=-1 (mapi)
// and V2 uses code=-1; both include msg. The HTTP status mirrors the failure
// class so callers can branch on status and still read code/msg.
func (g *Gateway) writeEpayFailure(w http.ResponseWriter, r *http.Request, berr *bodyError, v1 bool, creds epayCreds) {
	if berr.Retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(berr.Retry)))
	}
	payload := map[string]any{"code": -1, "msg": berr.Message}
	if !v1 {
		payload = signV2Response(payload, creds.V2Private, g.now())
	} else {
		payload = signV1Response(payload, creds.V1Key)
	}
	writeJSON(w, berr.Status, payload)
}

func (g *Gateway) epayMerchantInfo(w http.ResponseWriter, r *http.Request) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, false, false)
	if !ok {
		return
	}
	_ = params
	payload := map[string]any{
		"code":   0,
		"msg":    "ok",
		"pid":    creds.PID,
		"appid":  app.AppID,
		"name":   app.Name,
		"status": app.Status,
		"data": map[string]any{
			"appid":  app.AppID,
			"name":   app.Name,
			"status": app.Status,
			"pid":    creds.PID,
		},
	}
	if protocol == epay.ProtocolV1 {
		payload["code"] = 1
		payload = signV1Response(payload, creds.V1Key)
	} else {
		payload = signV2Response(payload, creds.V2Private, g.now())
	}
	writeJSON(w, http.StatusOK, payload)
}

func (g *Gateway) epayMerchantOrders(w http.ResponseWriter, r *http.Request) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, false, false)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	limit := 50
	if v := strings.TrimSpace(params["limit"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if v := strings.TrimSpace(params["page_size"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if v := strings.TrimSpace(params["page"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 1 {
			offset = (n - 1) * limit
		}
	}
	var statusFilter *string
	if s := strings.TrimSpace(params["status"]); s != "" {
		s = strings.ToUpper(s)
		statusFilter = &s
	}
	orders, err := g.store.ListOrders(ctx, pay.OrderFilter{AppID: &app.ID, PaymentStatus: statusFilter, Limit: limit, Offset: offset})
	if err != nil {
		g.writeEpayFailure(w, r, domainBodyError(err), protocol == epay.ProtocolV1, creds)
		return
	}
	items := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		items = append(items, epayOrderFields(o))
	}
	payload := map[string]any{
		"code":  0,
		"msg":   "ok",
		"page":  offset/limit + 1,
		"limit": limit,
		"data":  map[string]any{"orders": items, "count": len(items)},
	}
	if protocol == epay.ProtocolV1 {
		payload["code"] = 1
		payload = signV1Response(payload, creds.V1Key)
	} else {
		payload = signV2Response(payload, creds.V2Private, g.now())
	}
	writeJSON(w, http.StatusOK, payload)
}

// ---------------------------------------------------------------------------
// V2 endpoints: /api/pay/submit|create|query|close
// ---------------------------------------------------------------------------

func (g *Gateway) epayV2Submit(w http.ResponseWriter, r *http.Request) {
	g.epayV2CreateOrSubmit(w, r, "submit")
}

func (g *Gateway) epayV2Create(w http.ResponseWriter, r *http.Request) {
	g.epayV2CreateOrSubmit(w, r, "create")
}

func (g *Gateway) epayV2CreateOrSubmit(w http.ResponseWriter, r *http.Request, action string) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, true, true)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	created, replay, berr := g.createEpayOrder(ctx, r, app, params, protocol, creds)
	if berr != nil {
		g.writeEpayFailure(w, r, berr, false, creds)
		return
	}
	token := created.CheckoutToken
	if replay && token == "" {
		var terr error
		token, terr = g.store.CheckoutToken(ctx, created.Order.ID)
		if terr != nil {
			g.writeEpayFailure(w, r, domainBodyError(terr), false, creds)
			return
		}
	}
	if token == "" {
		g.writeEpayFailure(w, r, bodyErr(http.StatusConflict, "checkout_token_unavailable", "订单收银台令牌不可用，请重新创建订单"), false, creds)
		return
	}
	order := created.Order
	fields := epayOrderFields(order)
	payload := map[string]any{
		"code":   0,
		"msg":    "success",
		"pid":    creds.PID,
		"payurl": g.checkoutURL(token),
		"replay": replay,
		"data": map[string]any{
			"order_id":     order.ID,
			"out_trade_no": order.MerchantOrderNo,
			"trade_no":     order.ID,
			"payurl":       g.checkoutURL(token),
			"state_url":    g.checkoutStateURL(token),
			"expires_at":   order.ExpiresAt,
			"action":       action,
		},
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload = signV2Response(payload, creds.V2Private, g.now())
	writeJSON(w, http.StatusOK, payload)
}

func (g *Gateway) epayV2Query(w http.ResponseWriter, r *http.Request) {
	params, protocol, app, creds, ok := g.authenticateEpayRequest(w, r, true, false)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	order, berr := g.lookupEpayOrder(ctx, app, params)
	if berr != nil {
		g.writeEpayFailure(w, r, berr, false, creds)
		return
	}
	fields := epayOrderFields(order)
	payload := map[string]any{
		"code":   0,
		"msg":    "ok",
		"pid":    creds.PID,
		"action": "query",
		"data":   fields,
	}
	for k, v := range fields {
		payload[k] = v
	}
	_ = protocol
	payload = signV2Response(payload, creds.V2Private, g.now())
	writeJSON(w, http.StatusOK, payload)
}

func (g *Gateway) epayV2Close(w http.ResponseWriter, r *http.Request) {
	params, _, app, creds, ok := g.authenticateEpayRequest(w, r, true, false)
	if !ok {
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	order, berr := g.lookupEpayOrder(ctx, app, params)
	if berr != nil {
		g.writeEpayFailure(w, r, berr, false, creds)
		return
	}
	meta := requestMetaFrom(r.Context())
	actor := pay.Actor{Name: "epay:" + app.AppID, IP: strPtrOrNil(meta.IP)}
	updated, cerr := g.store.CloseOrder(ctx, order.ID, actor)
	if cerr != nil {
		g.writeEpayFailure(w, r, domainBodyError(cerr), false, creds)
		return
	}
	fields := epayOrderFields(updated)
	payload := map[string]any{
		"code":   0,
		"msg":    "ok",
		"pid":    creds.PID,
		"action": "close",
		"data":   fields,
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload = signV2Response(payload, creds.V2Private, g.now())
	writeJSON(w, http.StatusOK, payload)
}
