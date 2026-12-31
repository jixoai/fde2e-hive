// Chat 充值队列 WebSocket（raw 路由 /api/chat/recharge/ws）：
//
//	首帧：{"type":"hello","token":"<chat Bearer>"} → 校验 chat_sessions（无效 close 4401 不重连）
//	订阅：{"type":"subscribe","productId":"<uuid>"} → 立即推送 recharge.state 并在每次
//	    下单/取消/回收/过期/入账/调度分配后推送最新状态。
//
// 状态机 phase：
//
//	unavailable     充值未启用/商品不存在
//	manual_amount   商品二维码池为空 → 前端回退手输金额（min/max range）
//	available       池内可用金额存在，可直接去支付
//	order_active    当前用户在本商品有一个 pending 订单（含 checkoutUrl/金额/回收/过期时间）
//	queued          当前用户在队列中（position/etaAt/etaSeconds）；队首且 eta ≤5s 时 phase=queue_head_soon
//	pool_busy       池内全部金额被锁且当前用户不在排队（etaAt=最早释放时刻）
//
// 推送的 state 是全量快照（前端不需要增量合并）。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

const (
	rechargeWSReadLimit         = 1 << 15
	rechargeWSWriteTimeout      = 10 * time.Second
	rechargeWSHelloTimeout      = 10 * time.Second
	rechargeWSCloseUnauthorized = websocket.StatusCode(4401)
	rechargeWSClosePolicy       = websocket.StatusCode(4403)
	rechargeWSQueueHeadSoonSec  = 5
)

type rechargeWSClientMessage struct {
	Type      string `json:"type"`
	Token     string `json:"token,omitempty"`
	ProductID string `json:"productId,omitempty"`
}

type rechargeStateOrder struct {
	// Values mirror chatRechargeOrderDTO (camelCase).
	ID              string     `json:"id"`
	ProductID       string     `json:"productId"`
	ProductName     string     `json:"productName"`
	ProductCategory string     `json:"productCategory"`
	CreditsCents    int        `json:"creditsCents"`
	PriceCents      int        `json:"priceCents"`
	RequestedCents  *int64     `json:"requestedCents,omitempty"`
	PayableCents    *int64     `json:"payableCents,omitempty"`
	TailCents       *int64     `json:"tailCents,omitempty"`
	PayOrderID      string     `json:"payOrderId,omitempty"`
	MerchantOrderNo string     `json:"merchantOrderNo,omitempty"`
	CheckoutURL     string     `json:"checkoutUrl,omitempty"`
	Status          string     `json:"status"`
	ActivatedAt     *time.Time `json:"activatedAt,omitempty"`
	RecycleAt       *time.Time `json:"recycleAt,omitempty"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	ClosedReason    *string    `json:"closedReason,omitempty"`
}

type rechargeStatePayload struct {
	Type            string              `json:"type"`
	ProductID       string              `json:"productId"`
	Phase           string              `json:"phase"`
	ServerTime      time.Time           `json:"serverTime"`
	Order           *rechargeStateOrder `json:"order,omitempty"`
	QueuePosition   int                 `json:"position,omitempty"`
	EtaAt           *time.Time          `json:"etaAt,omitempty"`
	EtaSeconds      *int                `json:"etaSeconds,omitempty"`
	QRPoolCount     int                 `json:"qrPoolCount"`
	QRPoolAvailable int                 `json:"qrPoolAvailable"`
	MinPayableCents int64               `json:"minPayableCents,omitempty"`
	MaxPayableCents int64               `json:"maxPayableCents,omitempty"`
	RecycleSeconds  int                 `json:"recycleSeconds"`
	ExpireSeconds   int                 `json:"expireSeconds"`
}

// rechargeWSHub tracks live subscribers grouped by product id. Each connection
// has a buffered send channel; a slow subscriber drops frames (the next state
// push is a full snapshot, and clients recompute on reconnect).
type rechargeWSHub struct {
	mu      sync.Mutex
	subs    map[string]map[*rechargeWSSubscriber]struct{}
	closers map[*websocket.Conn]struct{}
	closed  bool
}

type rechargeWSSubscriber struct {
	accountID string
	productID string
	stateCh   chan rechargeStatePayload
}

func newRechargeWSHub() *rechargeWSHub {
	return &rechargeWSHub{subs: make(map[string]map[*rechargeWSSubscriber]struct{}), closers: make(map[*websocket.Conn]struct{})}
}

func (h *rechargeWSHub) subscribe(accountID, productID string) *rechargeWSSubscriber {
	sub := &rechargeWSSubscriber{
		accountID: accountID, productID: productID,
		stateCh: make(chan rechargeStatePayload, 4),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[productID] == nil {
		h.subs[productID] = make(map[*rechargeWSSubscriber]struct{})
	}
	h.subs[productID][sub] = struct{}{}
	return sub
}

func (h *rechargeWSHub) unsubscribe(sub *rechargeWSSubscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if set, ok := h.subs[sub.productID]; ok {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.subs, sub.productID)
		}
	}
}

func (h *rechargeWSHub) subscribers(productID string) []*rechargeWSSubscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.subs[productID]
	out := make([]*rechargeWSSubscriber, 0, len(set))
	for sub := range set {
		out = append(out, sub)
	}
	return out
}

func (h *rechargeWSHub) activeProducts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.subs))
	for productID := range h.subs {
		out = append(out, productID)
	}
	return out
}

// registerConn tracks a live connection so shutdown closes hijacked sockets
// (http.Server.Shutdown does not manage hijacked WebSocket connections).
func (h *rechargeWSHub) registerConn(conn *websocket.Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.closers[conn] = struct{}{}
	return true
}

func (h *rechargeWSHub) unregisterConn(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.closers, conn)
}

func (h *rechargeWSHub) shutdown() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	conns := make([]*websocket.Conn, 0, len(h.closers))
	for conn := range h.closers {
		conns = append(conns, conn)
	}
	h.closers = make(map[*websocket.Conn]struct{})
	h.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close(websocket.StatusGoingAway, "server shutdown")
	}
}

func (a *api) rechargeHubRef() *rechargeWSHub {
	if a.recharge == nil {
		a.recharge = newRechargeWSHub()
	}
	return a.recharge
}

// rechargeNotifyProduct recomputes and pushes state to every subscriber of one
// product (each subscriber gets their own account-specific snapshot).
func (a *api) rechargeNotifyProduct(productID string) {
	if a.recharge == nil {
		return
	}
	subs := a.recharge.subscribers(productID)
	if len(subs) == 0 {
		return
	}
	byAccount := map[string][]*rechargeWSSubscriber{}
	for _, sub := range subs {
		byAccount[sub.accountID] = append(byAccount[sub.accountID], sub)
	}
	now := time.Now().UTC()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for accountID, list := range byAccount {
		state := a.rechargeStateForProduct(ctx, accountID, productID, now)
		for _, sub := range list {
			select {
			case sub.stateCh <- state:
			default:
			}
		}
	}
}

// rechargeStateForProduct computes the full state snapshot for one account and
// one product. Any error degrades to phase "unavailable" (with serverTime).
func (a *api) rechargeStateForProduct(ctx context.Context, accountID, productID string, now time.Time) rechargeStatePayload {
	state := rechargeStatePayload{
		Type: "recharge.state", ProductID: productID, Phase: "unavailable",
		ServerTime: now, RecycleSeconds: chatRechargeRecycleSec, ExpireSeconds: chatRechargeOrderTTLSec,
	}
	if a.pay == nil {
		return state
	}
	cfg, cfgErr := a.chatLoadRechargeConfig(ctx)
	if cfgErr != nil || !cfg.Enabled || cfg.PayAppID == "" {
		return state
	}
	product, perr := a.pay.GetProduct(ctx, productID)
	if perr != nil || product.AppID != cfg.PayAppID || product.Status != pay.ProductStatusListed {
		return state
	}
	low, high := chatPayableRange(product.PriceCents)
	state.MinPayableCents = low
	state.MaxPayableCents = high
	pool := a.pay.AttachProductPool(ctx, product, now)
	state.QRPoolCount = pool.QRPoolCount
	state.QRPoolAvailable = pool.QRPoolAvail
	if pool.QRPoolCount == 0 {
		state.Phase = "manual_amount"
	}
	// Pending orders are recycled (2min) only when a queued order waits for
	// this product; otherwise the amount is released at the order's expiry
	// (5min). pool_busy/queued ETA must reflect that rule (P2-9).
	hasQueued := a.rechargeProductHasQueued(ctx, productID)
	// Earliest time a candidate amount of this product becomes free.
	earliestBusyRelease := func() (time.Time, bool) {
		candidates, cerr := a.pay.ProductQRCandidates(ctx, product.AppID, product.PriceCents)
		if cerr != nil || len(candidates) == 0 {
			return time.Time{}, false
		}
		var earliest time.Time
		have := false
		for _, c := range candidates {
			orderID, cooldownUntil, busy, berr := a.pay.ChannelSlotForAmount(ctx, c.ChannelID, c.AmountCents, now)
			if berr != nil {
				continue
			}
			if !busy {
				// A free candidate exists: next sweep assigns immediately.
				return now, true
			}
			var freeAt time.Time
			if orderID != "" {
				if activated, ok := a.rechargePendingActivatedAt(ctx, orderID); ok {
					if hasQueued {
						freeAt = activated.Add(chatRechargeRecycleSec * time.Second)
					} else if expires, eerr := a.pay.PayOrderExpiresAt(ctx, orderID); eerr == nil {
						freeAt = expires
					} else {
						freeAt = activated.Add(chatRechargeOrderTTLSec * time.Second)
					}
					if freeAt.Before(now) {
						freeAt = now
					}
				} else if expires, eerr := a.pay.PayOrderExpiresAt(ctx, orderID); eerr == nil {
					freeAt = expires
				}
			}
			if freeAt.IsZero() && !cooldownUntil.IsZero() {
				freeAt = cooldownUntil
			}
			if freeAt.IsZero() {
				continue
			}
			if !have || freeAt.Before(earliest) {
				earliest = freeAt
				have = true
			}
		}
		return earliest, have
	}
	// Account's own orders for this product: prefer pending, then queued.
	row, rerr := scanChatRechargeOrder(a.pool.QueryRow(ctx,
		chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid AND r.product_id = $2::uuid AND r.status IN ('pending', 'queued') ORDER BY (r.status = 'pending') DESC, r.created_at LIMIT 1`,
		accountID, productID))
	if rerr == nil {
		dto := a.chatRechargeOrderDTO(ctx, row)
		stored := rechargeStateOrderFromDTO(dto)
		state.Order = &stored
		if row.Status == rechargeStatusPending {
			state.Phase = "order_active"
			// Next amount release after this order: recycle or expiry point.
			if row.ActivatedAt != nil {
				// ETA is the next amount release point for this order: recycle
				// (activated+2min) only when a queued order waits for this
				// product; otherwise expiry (expires_at, 5min).
				nextFree := row.ActivatedAt.Add(chatRechargeRecycleSec * time.Second)
				if !a.rechargeProductHasQueued(ctx, productID) && row.ExpiresAt != nil {
					nextFree = *row.ExpiresAt
				}
				t := nextFree.UTC()
				state.EtaAt = &t
				secs := int(t.Sub(now).Seconds())
				if secs < 0 {
					secs = 0
				}
				state.EtaSeconds = &secs
			}
			return state
		}
		// queued: FIFO position (1-based) and eta
		position := 1
		if cerr := a.pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM chat_recharge_orders
			 WHERE product_id = $1::uuid AND status = 'queued'
			   AND (created_at, id) < ($2::timestamptz, $3::uuid)`,
			productID, row.CreatedAt, row.ID).Scan(&position); cerr != nil {
			position = 1
		} else {
			position += 1
		}
		state.QueuePosition = position
		eta, hasEta := earliestBusyRelease()
		if hasEta {
			t := eta.UTC()
			state.EtaAt = &t
			secs := int(t.Sub(now).Seconds())
			if secs < 0 {
				secs = 0
			}
			state.EtaSeconds = &secs
		}
		if position == 1 {
			if !hasEta || !eta.After(now) || eta.Sub(now) <= rechargeWSQueueHeadSoonSec*time.Second {
				state.Phase = "queue_head_soon"
				secs := 1
				if hasEta {
					secs = int(eta.Sub(now).Round(time.Second).Seconds())
					if secs < 1 {
						secs = 1
					}
					if secs > rechargeWSQueueHeadSoonSec {
						secs = rechargeWSQueueHeadSoonSec
					}
				}
				state.EtaSeconds = &secs
			} else {
				state.Phase = "queued"
			}
		} else {
			state.Phase = "queued"
		}
		return state
	}
	if !errors.Is(rerr, pgx.ErrNoRows) {
		return state
	}
	if pool.QRPoolCount == 0 {
		state.Phase = "manual_amount"
		return state
	}
	if pool.QRPoolAvail > 0 {
		state.Phase = "available"
		return state
	}
	// Pool exhausted and this account is not queued.
	state.Phase = "pool_busy"
	if eta, ok := earliestBusyRelease(); ok {
		t := eta.UTC()
		state.EtaAt = &t
		secs := int(t.Sub(now).Seconds())
		if secs < 0 {
			secs = 0
		}
		state.EtaSeconds = &secs
	}
	return state
}

func rechargeStateOrderFromDTO(dto chatRechargeOrderDTO) rechargeStateOrder {
	return rechargeStateOrder{
		ID: dto.ID, ProductID: dto.ProductID, ProductName: dto.ProductName, ProductCategory: dto.ProductCategory,
		CreditsCents: dto.CreditsCents, PriceCents: dto.PriceCents, RequestedCents: dto.RequestedCents,
		PayableCents: dto.PayableCents, TailCents: dto.TailCents, PayOrderID: dto.PayOrderID,
		MerchantOrderNo: dto.MerchantOrderNo, CheckoutURL: dto.CheckoutURL, Status: dto.Status,
		ActivatedAt: dto.ActivatedAt, RecycleAt: dto.RecycleAt, ExpiresAt: dto.ExpiresAt,
		CreatedAt: dto.CreatedAt, ClosedReason: dto.ClosedReason,
	}
}

// rechargeProductHasQueued reports whether at least one queued order waits for
// the product (the condition that makes 2-minute recycling active).
func (a *api) rechargeProductHasQueued(ctx context.Context, productID string) bool {
	var exists bool
	if err := a.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM chat_recharge_orders WHERE product_id = $1::uuid AND status = 'queued')`,
		productID).Scan(&exists); err != nil {
		return false
	}
	return exists
}

// rechargePendingActivatedAt returns the activated_at of the pending recharge
// order bound to a PAY order id.
func (a *api) rechargePendingActivatedAt(ctx context.Context, payOrderID string) (time.Time, bool) {
	var activated *time.Time
	if err := a.pool.QueryRow(ctx, `SELECT activated_at FROM chat_recharge_orders WHERE pay_order_id = $1::uuid AND status = 'pending'`, payOrderID).Scan(&activated); err != nil {
		return time.Time{}, false
	}
	if activated == nil {
		return time.Time{}, false
	}
	return *activated, true
}

// chatRechargeWS is mounted directly on the chi router at
// /api/chat/recharge/ws. It authenticates in the first JSON frame (`hello`
// with the chat Bearer token), then accepts `subscribe {productId}` (which
// replaces any previous subscription) and `ping` (answers `pong`).
//
// The handler has two cooperating loops: this goroutine reads client frames
// and routes subscription changes to a writer goroutine that owns all
// connection writes (state pushes, pong). That keeps `subscribe` replaceable
// and `ping` reachable while pushes are in flight (P1-3).
func (a *api) chatRechargeWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(rechargeWSReadLimit)
	hub := a.rechargeHubRef()
	if !hub.registerConn(conn) {
		// Server is shutting down: reject new connections.
		_ = conn.Close(websocket.StatusGoingAway, "server shutdown")
		return
	}
	defer hub.unregisterConn(conn)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "")

	readFrame := func(timeout time.Duration) (rechargeWSClientMessage, error) {
		var msg rechargeWSClientMessage
		readCtx := ctx
		if timeout > 0 {
			var cancelTimeout context.CancelFunc
			readCtx, cancelTimeout = context.WithTimeout(ctx, timeout)
			defer cancelTimeout()
		}
		msgType, data, rerr := conn.Read(readCtx)
		if rerr != nil {
			return msg, rerr
		}
		if msgType != websocket.MessageText {
			return msg, errors.New("text frame required")
		}
		if jerr := json.Unmarshal(data, &msg); jerr != nil {
			return msg, errors.New("invalid json frame")
		}
		return msg, nil
	}

	hello, herr := readFrame(rechargeWSHelloTimeout)
	if herr != nil || strings.TrimSpace(hello.Type) != "hello" || strings.TrimSpace(hello.Token) == "" {
		_ = conn.Close(rechargeWSCloseUnauthorized, "hello required")
		return
	}
	sessionCtx, sessionCancel := context.WithTimeout(r.Context(), 5*time.Second)
	snap, authErr := a.commResolveHelloToken(sessionCtx, hello.Token)
	sessionCancel()
	if authErr != nil {
		code, reason := commHelloCloseForError(authErr)
		if code != rechargeWSCloseUnauthorized {
			a.logger.Error("chat recharge ws hello internal error", "status", authErr.Status(), "code", string(authErr.Code))
		}
		_ = conn.Close(code, reason)
		return
	}

	// Writer goroutine: sole owner of conn writes. Frames are pushed from
	// state pushes (per active subscription) and pong replies.
	type subscribeCmd struct {
		productID string
	}
	subCmd := make(chan subscribeCmd, 4)
	pongCh := make(chan struct{}, 4)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		var active *rechargeWSSubscriber
		defer func() {
			if active != nil {
				hub.unsubscribe(active)
			}
		}()
		writeMu := sync.Mutex{}
		writeRaw := func(raw []byte) error {
			writeMu.Lock()
			defer writeMu.Unlock()
			wctx, wcancel := context.WithTimeout(ctx, rechargeWSWriteTimeout)
			defer wcancel()
			return conn.Write(wctx, websocket.MessageText, raw)
		}
		writeState := func(state rechargeStatePayload) error {
			raw, jerr := json.Marshal(state)
			if jerr != nil {
				return jerr
			}
			return writeRaw(raw)
		}
		var activeCh <-chan rechargeStatePayload
		for {
			select {
			case <-ctx.Done():
				return
			case push := <-activeCh:
				if werr := writeState(push); werr != nil {
					cancel()
					return
				}
			case cmd := <-subCmd:
				if active != nil {
					hub.unsubscribe(active)
				}
				active = hub.subscribe(snap.AccountID, cmd.productID)
				activeCh = active.stateCh
				state := a.rechargeStateForProduct(ctx, snap.AccountID, cmd.productID, time.Now().UTC())
				if werr := writeState(state); werr != nil {
					cancel()
					return
				}
			case <-pongCh:
				if werr := writeRaw([]byte(`{"type":"pong"}`)); werr != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-writerDone
	}()

	// Reader loop: handle subscribe (replace) and ping without blocking on writes.
	for {
		msg, merr := readFrame(0)
		if merr != nil {
			return
		}
		switch msg.Type {
		case "subscribe":
			productID := strings.ToLower(strings.TrimSpace(msg.ProductID))
			if productID == "" || !payUUIDPattern(productID) {
				_ = conn.Close(rechargeWSClosePolicy, "invalid productId")
				return
			}
			select {
			case subCmd <- subscribeCmd{productID: productID}:
			case <-ctx.Done():
				return
			}
		case "ping":
			select {
			case pongCh <- struct{}{}:
			default:
			}
		default:
			_ = conn.Close(rechargeWSClosePolicy, "unknown message type")
			return
		}
	}
}
