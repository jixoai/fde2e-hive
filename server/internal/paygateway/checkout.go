package paygateway

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jixoai/pay-kit/epay"
	"github.com/jixoai/pay-kit/qr"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// ---------------------------------------------------------------------------
// health
// ---------------------------------------------------------------------------

func (g *Gateway) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (g *Gateway) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := g.store.Ping(ctx); err != nil {
		g.logger.Warn("pay gateway readiness probe failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------------------
// public checkout state API (per-IP rate limited)
// ---------------------------------------------------------------------------

// PublicCheckoutData is the public checkout state DTO. It intentionally
// carries no PII: no buyer identity, no notification target, no channel owner.
type PublicCheckoutData struct {
	OrderID              string                `json:"orderId"`
	OrderStatus          string                `json:"orderStatus"`
	PaymentStatus        string                `json:"paymentStatus"`
	PaymentBasis         string                `json:"paymentBasis"`
	RequestedAmountCents int64                 `json:"requestedAmountCents"`
	PayableAmountCents   int64                 `json:"payableAmountCents"`
	ReceivedAmountCents  *int64                `json:"receivedAmountCents,omitempty"`
	Currency             string                `json:"currency"`
	ProductName          string                `json:"productName,omitempty"`
	Note                 *string               `json:"note,omitempty"`
	ExpiresAt            time.Time             `json:"expiresAt"`
	PaidAt               *time.Time            `json:"paidAt,omitempty"`
	ClosedAt             *time.Time            `json:"closedAt,omitempty"`
	Token                string                `json:"token"`
	StateURL             string                `json:"stateUrl"`
	QRURL                string                `json:"qrUrl"`
	Display              PublicCheckoutDisplay `json:"display"`
	Check                PublicCheckoutCheck   `json:"check"`
	ReturnPath           string                `json:"returnPath,omitempty"`
	QRBlurred            bool                  `json:"qrBlurred,omitempty"`
	ServerTime           time.Time             `json:"serverTime"`
}

type PublicCheckoutDisplay struct {
	Title            string `json:"title"`
	Brand            string `json:"brand"`
	Payee            string `json:"payee"`
	Payable          string `json:"payable"`
	Original         string `json:"original"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
	// TailCents is payable - requested: negative = 幸运红包 (lucky red packet
	// discount), positive = 手续费 (handling fee), 0 = none.
	TailCents int64 `json:"tailCents"`
	// TailKind classifies TailCents: lucky_red_packet | fee | none.
	TailKind string `json:"tailKind"`
}

type PublicCheckoutCheck struct {
	CanCheck      bool       `json:"canCheck"`
	LastCheckedAt *time.Time `json:"lastCheckedAt,omitempty"`
}

// checkoutTailKind classifies the payable-requested difference.
func checkoutTailKind(tailCents int64) string {
	switch {
	case tailCents < 0:
		return "lucky_red_packet"
	case tailCents > 0:
		return "fee"
	default:
		return "none"
	}
}

func checkoutTokenParam(r *http.Request) string {
	token := chi.URLParam(r, "token")
	// The checkout token is 32 random bytes base64url (43 chars) per spec; a
	// shorter value can never resolve to an order, so reject it before hashing.
	if len(token) < checkoutTokenMinLen || len(token) > maxCheckoutTokenLen {
		return ""
	}
	for _, c := range token {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' || c == '_') {
			return ""
		}
	}
	return token
}

func (g *Gateway) loadCheckoutOrder(r *http.Request) (pay.Order, string, *bodyError) {
	token := checkoutTokenParam(r)
	if token == "" {
		return pay.Order{}, "", bodyErr(http.StatusNotFound, "order_not_found", "收银台链接无效或已过期")
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	order, err := g.store.GetOrderByCheckoutToken(ctx, token)
	if err != nil {
		if pay.IsCode(err, pay.CodeNotFound) {
			return pay.Order{}, "", bodyErr(http.StatusNotFound, "order_not_found", "收银台链接无效或已过期")
		}
		return pay.Order{}, "", domainBodyError(err)
	}
	return order, token, nil
}

func (g *Gateway) publicCheckoutData(order pay.Order, token string) PublicCheckoutData {
	now := g.now()
	expiresIn := int(order.ExpiresAt.Sub(now).Seconds())
	if expiresIn < 0 {
		expiresIn = 0
	}
	payable := ""
	if v, err := epay.MoneyFromCents(order.PayableCents); err == nil {
		payable = v
	}
	original := ""
	if v, err := epay.MoneyFromCents(order.RequestedCents); err == nil {
		original = v
	} else {
		// Fall back to a plain cents rendering so the tail note still shows.
		original = strconv.FormatInt(order.RequestedCents, 10) + " 分"
	}
	title := ""
	if order.ProductName != nil {
		title = *order.ProductName
	}
	displayTitle := "支付订单"
	if strings.TrimSpace(title) != "" {
		displayTitle = title
	}
	// Only UNPAID orders offer the manual "check payment" probe.
	canCheck := order.PaymentStatus == pay.PaymentStatusUnpaid && order.CheckoutStatus == pay.CheckoutStatusOpen
	// A closed/expired/disputed order blurs the QR code so a stale code is not
	// scanned (the amount may already be reassigned by the recharge queue).
	qrBlurred := order.CheckoutStatus != pay.CheckoutStatusOpen || order.PaymentStatus == pay.PaymentStatusDisputed
	out := PublicCheckoutData{
		OrderID:              order.ID,
		OrderStatus:          order.CheckoutStatus,
		PaymentStatus:        order.PaymentStatus,
		PaymentBasis:         order.Basis,
		RequestedAmountCents: order.RequestedCents,
		PayableAmountCents:   order.PayableCents,
		ReceivedAmountCents:  order.ReceivedCents,
		Currency:             "CNY",
		ProductName:          title,
		Note:                 order.Note,
		ExpiresAt:            order.ExpiresAt,
		PaidAt:               order.PaidAt,
		ClosedAt:             order.ClosedAt,
		Token:                token,
		StateURL:             g.checkoutStateURL(token),
		QRURL:                g.publicBase + "/api/public/v1/checkouts/" + token + "/qr.svg",
		Display: PublicCheckoutDisplay{
			Title:            displayTitle,
			Brand:            originHost(g.publicBase),
			Payee:            "收款方",
			Payable:          payable,
			Original:         original,
			ExpiresInSeconds: expiresIn,
			TailCents:        order.PayableCents - order.RequestedCents,
			TailKind:         checkoutTailKind(order.PayableCents - order.RequestedCents),
		},
		Check:      PublicCheckoutCheck{CanCheck: canCheck},
		QRBlurred:  qrBlurred,
		ServerTime: now.UTC(),
	}
	if order.ReturnURL != nil && strings.TrimSpace(*order.ReturnURL) != "" {
		out.ReturnPath = "/checkout/" + token + "/return"
	}
	return out
}

func originHost(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	return raw
}

func (g *Gateway) publicCheckoutState(w http.ResponseWriter, r *http.Request) {
	order, token, berr := g.loadCheckoutOrder(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": g.publicCheckoutData(order, token)})
}

// publicCheckoutCheck triggers a bounded synchronous channel scan so a buyer
// who just paid can see the confirmation without waiting for the scheduler.
// It is rate limited per IP (the public middleware) and per order token.
func (g *Gateway) publicCheckoutCheck(w http.ResponseWriter, r *http.Request) {
	order, _, berr := g.loadCheckoutOrder(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	if order.PaymentStatus != pay.PaymentStatusUnpaid || order.CheckoutStatus != pay.CheckoutStatusOpen {
		writeGatewayError(w, r, http.StatusConflict, "order_not_open", "订单已不在待支付状态", 0)
		return
	}
	if allowed, retry := g.apiLimiter.allow("check:"+order.ID, g.now()); !allowed {
		writeGatewayError(w, r, http.StatusTooManyRequests, "rate_limited", "查询过于频繁，请稍后重试", retry)
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	if _, err := g.store.ScanChannelNow(ctx, order.ChannelID); err != nil {
		// The scan may fail transiently (provider outage); the state still
		// reports current truth. Log and continue with the refreshed order.
		g.logger.Warn("checkout check scan failed", "order_id", order.ID, "error", err)
	}
	refreshed, err := g.store.GetOrder(ctx, order.ID)
	if err != nil {
		writePayError(w, r, g.logger, "publicCheckoutCheck refresh", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": g.publicCheckoutData(refreshed, checkoutTokenParam(r))})
}

// publicCheckoutQRSVG renders the channel collection code as an inline SVG.
func (g *Gateway) publicCheckoutQRSVG(w http.ResponseWriter, r *http.Request) {
	order, _, berr := g.loadCheckoutOrder(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	// A closed/expired/disputed order must not expose a scannable code (the
	// amount may already be reassigned by the recharge queue).
	if order.CheckoutStatus != pay.CheckoutStatusOpen || order.PaymentStatus == pay.PaymentStatusDisputed {
		writeGatewayError(w, r, http.StatusNotFound, "qr_unavailable", "收款码已失效", 0)
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	payload, err := g.store.ChannelCodePayloadForAmount(ctx, order.ChannelID, order.PayableCents)
	if err != nil || strings.TrimSpace(payload) == "" {
		writeGatewayError(w, r, http.StatusNotFound, "qr_unavailable", "收款码暂不可用", 0)
		return
	}
	svg, err := qr.RenderCollectionCodeSVG(payload, qr.SVGOptions{ECC: qr.ECCMedium, PixelSize: 8})
	if err != nil {
		writeGatewayError(w, r, http.StatusNotFound, "qr_unavailable", "收款码暂不可用", 0)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(svg))
}

// publicCheckoutMissingAsset answers the not-yet-implemented checkout asset
// endpoints (logo.png / assets/{kind}) with a clear 404 JSON (phase 1 ships no
// uploaded brand assets).
func (g *Gateway) publicCheckoutMissingAsset(w http.ResponseWriter, r *http.Request) {
	if _, _, berr := g.loadCheckoutOrder(r); berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	writeGatewayError(w, r, http.StatusNotFound, "asset_not_found", "该收银台素材未配置", 0)
}

// checkoutReturn is the browser return URL once a buyer finishes (or aborts)
// payment: it redirects to the order's return_url when configured, otherwise
// renders a short status page.
func (g *Gateway) checkoutReturn(w http.ResponseWriter, r *http.Request) {
	order, token, berr := g.loadCheckoutOrder(r)
	if berr != nil {
		writeGatewayError(w, r, berr.Status, berr.Code, berr.Message, berr.Retry)
		return
	}
	if order.ReturnURL != nil && strings.TrimSpace(*order.ReturnURL) != "" {
		target := strings.TrimSpace(*order.ReturnURL)
		// Append out_trade_no only when the URL has no query conflict; EasyPay
		// return URLs may already include out_trade_no.
		if !strings.Contains(target, "out_trade_no=") {
			sep := "?"
			if strings.Contains(target, "?") {
				sep = "&"
			}
			target += sep + "out_trade_no=" + urlQueryEscape(order.MerchantOrderNo)
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	writeCheckoutPage(w, g.publicBase, g.publicCheckoutData(order, token))
}

func urlQueryEscape(s string) string {
	return url.QueryEscape(s)
}

// ---------------------------------------------------------------------------
// SSR checkout page
// ---------------------------------------------------------------------------

func (g *Gateway) checkoutPage(w http.ResponseWriter, r *http.Request) {
	order, token, berr := g.loadCheckoutOrder(r)
	if berr != nil {
		writeCheckoutErrorPage(w, berr.Status, berr.Message)
		return
	}
	writeCheckoutPage(w, g.publicBase, g.publicCheckoutData(order, token))
}

// writeCheckoutPage renders the self-contained SSR checkout HTML (no external
// assets, no inline scripts beyond the tiny status poller). CSP allows only
// same-origin connect/img and inline styles.
func writeCheckoutPage(w http.ResponseWriter, publicBase string, data PublicCheckoutData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)

	title := html.EscapeString(data.Display.Title)
	payable := html.EscapeString(data.Display.Payable)
	original := html.EscapeString(data.Display.Original)
	productNote := ""
	if data.Note != nil && strings.TrimSpace(*data.Note) != "" {
		productNote = `<p class="note">` + html.EscapeString(*data.Note) + `</p>`
	}
	stateText := "等待支付"
	stateClass := "pending"
	switch data.PaymentStatus {
	case pay.PaymentStatusConfirmed:
		stateText = "支付成功"
		stateClass = "paid"
	case pay.PaymentStatusDisputed:
		stateText = "订单争议中"
		stateClass = "disputed"
	default:
		if data.OrderStatus == pay.CheckoutStatusClosed {
			stateText = "订单已关闭"
			stateClass = "closed"
		} else if data.OrderStatus == pay.CheckoutStatusExpired || data.Display.ExpiresInSeconds <= 0 {
			stateText = "订单已过期"
			stateClass = "closed"
		}
	}
	checkButton := ""
	if data.Check.CanCheck {
		checkButton = `<button id="check" type="button">我已支付，立即核实</button>`
	}
	tailNote := ""
	if tail := data.Display.TailCents; tail < 0 && len(original) > 0 {
		tailNote = `<p class="original">原价 ¥` + original + ` <span class="tail lucky">幸运红包 −¥` + tailYuan(-tail) + `</span></p>`
	} else if tail > 0 && len(original) > 0 {
		tailNote = `<p class="original">原价 ¥` + original + ` <span class="tail fee">手续费 +¥` + tailYuan(tail) + `</span></p>`
	} else if len(original) > 0 {
		tailNote = `<p class="original">原价 ¥` + original + `</p>`
	}
	returnLink := ""
	if data.ReturnPath != "" {
		returnLink = `<a class="return" id="return-link" href="` + html.EscapeString(publicBase+data.ReturnPath) + `">返回商户</a>`
	}
	page := `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>` + title + ` · 支付</title>
<style>
:root{color-scheme:light dark}
*{box-sizing:border-box}
body{margin:0;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;background:#f5f6f8;color:#1c1c1e;display:flex;min-height:100vh;align-items:center;justify-content:center;padding:16px}
.card{width:100%;max-width:420px;background:#fff;border-radius:16px;padding:24px;box-shadow:0 8px 30px rgba(0,0,0,.08)}
h1{font-size:20px;margin:0 0 4px}
.note{color:#6b7280;font-size:13px;margin:4px 0 0}
.amount{font-size:36px;font-weight:700;margin:16px 0 4px;letter-spacing:.5px}
.amount small{font-size:14px;font-weight:500;color:#6b7280}
.original{color:#8a8f98;font-size:13px;margin:0 0 16px}
.qr{display:flex;justify-content:center;margin:16px 0;background:#fff;border-radius:12px;padding:12px;border:1px solid #eceef1}
.qr img{width:220px;height:220px;display:block}
.state{display:inline-flex;align-items:center;gap:8px;font-size:14px;padding:6px 12px;border-radius:999px;background:#eef2ff;color:#3730a3}
.state.paid{background:#e8f7ee;color:#166534}
.state.closed{background:#f1f2f4;color:#4b5563}
.state.disputed{background:#fdecea;color:#9b1c1c}
.countdown{font-size:14px;color:#4b5563;margin-top:8px}
button{width:100%;margin-top:16px;padding:12px 16px;border:0;border-radius:10px;background:#111827;color:#fff;font-size:15px;font-weight:600;cursor:pointer}
button:disabled{opacity:.6;cursor:default}
.meta{margin-top:16px;padding-top:12px;border-top:1px solid #eceef1;font-size:12px;color:#6b7280;word-break:break-all}
.foot{margin-top:12px;color:#9ca3af;font-size:12px;text-align:center}
.tail{font-weight:600}
.tail.lucky{color:#b45309}
.tail.fee{color:#4b5563}
.qr{position:relative}
.qr-mask{position:absolute;inset:0;display:flex;align-items:center;justify-content:center;border-radius:12px;background:rgba(255,255,255,.72);color:#4b5563;font-size:14px;font-weight:600}
.qr-mask[hidden]{display:none}
.qr.blurred img{filter:blur(10px);opacity:.35}
.return{display:block;margin-top:12px;padding:10px 16px;border:1px solid #d1d5db;border-radius:10px;color:#111827;font-size:14px;font-weight:500;text-align:center;text-decoration:none}
.return:active{background:#f3f4f6}
@media (prefers-color-scheme:dark){body{background:#0f1115;color:#f3f4f6}.card{background:#181b21;box-shadow:none}.meta{border-color:#262a33}.qr{background:#fff}}
</style>
</head>
<body>
<main class="card">
<h1>` + title + `</h1>
` + productNote + `
<div class="amount">¥<span id="payable">` + payable + `</span> <small>CNY</small></div>
` + tailNote + `
<div class="qr" id="qr-box"><img id="qr-img" src="` + html.EscapeString(publicBase+"/api/public/v1/checkouts/"+data.Token+"/qr.svg") + `" alt="支付宝收款码" width="220" height="220"><div class="qr-mask" id="qr-mask" hidden><span>二维码已失效</span></div></div>
<div><span id="state" class="state ` + stateClass + `">` + stateText + `</span></div>
<div class="countdown" id="countdown">请在 <span id="count">` + strconv.Itoa(data.Display.ExpiresInSeconds) + `</span> 秒内完成支付</div>
` + checkButton + `
` + returnLink + `
<div class="meta">订单号：<span id="merchant-no">` + html.EscapeString(data.OrderID) + `</span></div>
<p class="foot">支付成功后页面会自动刷新，请勿关闭</p>
</main>
<script>
(function(){
  var token = ` + jsonString(data.Token) + `;
  var remaining = ` + strconv.Itoa(data.Display.ExpiresInSeconds) + `;
  var done = ` + boolJSON(data.PaymentStatus != pay.PaymentStatusUnpaid || data.OrderStatus != pay.CheckoutStatusOpen) + `;
  var countEl = document.getElementById("count");
  var stateEl = document.getElementById("state");
  var countdownEl = document.getElementById("countdown");
  var checkBtn = document.getElementById("check");
  var qrBox = document.getElementById("qr-box");
  var qrMask = document.getElementById("qr-mask");
  var initialBlurred = ` + boolJSON(data.QRBlurred) + `;
  function applyBlur(blurred){
    if (!qrBox || !qrMask) return;
    qrBox.className = blurred ? "qr blurred" : "qr";
    qrMask.hidden = !blurred;
  }
  if (initialBlurred) applyBlur(true);
  if (countdownEl && remaining > 0) {
    var timer = setInterval(function(){
      remaining -= 1;
      if (countEl) countEl.textContent = String(Math.max(remaining, 0));
      if (remaining <= 0) {
        clearInterval(timer);
        if (countdownEl) countdownEl.textContent = "订单已过期，请返回商户重新下单";
      }
    }, 1000);
  }
  function render(data){
    if (!data) return;
    if (data.display && data.display.payable) {
      var p = document.getElementById("payable"); if (p) p.textContent = data.display.payable;
    }
    var text = "等待支付", cls = "pending";
    if (data.paymentStatus === "CONFIRMED") { text = "支付成功"; cls = "paid"; }
    else if (data.paymentStatus === "DISPUTED") { text = "订单争议中"; cls = "disputed"; }
    else if (data.orderStatus === "CLOSED") { text = "订单已关闭"; cls = "closed"; }
    else if (data.orderStatus === "EXPIRED" || (data.display && data.display.expiresInSeconds <= 0)) { text = "订单已过期"; cls = "closed"; }
    if (stateEl) { stateEl.textContent = text; stateEl.className = "state " + cls; }
    if (data.qrBlurred) applyBlur(true);
    if (data.paymentStatus !== "UNPAID" || data.orderStatus !== "OPEN") {
      done = true;
      if (checkBtn) checkBtn.disabled = true;
      if (countdownEl) countdownEl.textContent = "交易状态已更新";
      if (data.paymentStatus === "CONFIRMED" && data.display && data.display.expiresInSeconds >= 0) {
        // no auto-redirect: the merchant return_url is followed via /return
      }
    }
  }
  function poll(){
    fetch(` + jsonString(publicBase+"/api/public/v1/checkouts/"+data.Token) + `, {credentials:"omit", cache:"no-store"})
      .then(function(r){ return r.ok ? r.json() : null; })
      .then(function(body){ if (body && body.data) render(body.data); })
      .catch(function(){});
  }
  if (!done) { setInterval(poll, 3000); }
  if (checkBtn) {
    checkBtn.addEventListener("click", function(){
      checkBtn.disabled = true;
      fetch(` + jsonString(publicBase+"/api/public/v1/checkouts/"+data.Token+"/check") + `, {method:"POST", credentials:"omit", cache:"no-store"})
        .then(function(r){ return r.ok ? r.json() : null; })
        .then(function(body){ if (body && body.data) render(body.data); })
        .catch(function(){})
        .finally(function(){ if (!done) { setTimeout(function(){ checkBtn.disabled = false; }, 2000); } });
    });
  }
})();
</script>
</body>
</html>`
	_, _ = w.Write([]byte(page))
}

func jsonString(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(raw)
}

func tailYuan(cents int64) string {
	if cents < 0 {
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	fracStr := strconv.Itoa(int(frac))
	if frac < 10 {
		fracStr = "0" + fracStr
	}
	return strconv.FormatInt(whole, 10) + "." + fracStr
}

func boolJSON(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func writeCheckoutErrorPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>收银台不可用</title></head><body style="font-family:-apple-system,sans-serif;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0;background:#f5f6f8"><div style="background:#fff;border-radius:16px;padding:24px;max-width:360px;text-align:center"><h1 style="font-size:18px;margin:0 0 8px">收银台不可用</h1><p style="color:#6b7280;font-size:14px;margin:0">` + html.EscapeString(message) + `</p></div></body></html>`))
}
