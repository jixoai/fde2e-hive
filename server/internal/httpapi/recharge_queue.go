// Chat 充值订单生命周期 + 队列 + 分配 + sweeper：
//
//   - 每账号最多一个充值中（queued|pending）订单（部分唯一索引兜底）。
//   - pending 订单 hold 一个精确金额（商品价格 ±0.10 元尾数，优先负尾数「幸运红包」），
//     有效期 5 分钟；activated_at+2 分钟为可回收点。
//   - 商品二维码池 = 应用绑定启用渠道的 amountQrCodes ∩ [price-10, price+10]；
//     池耗尽或候选金额全部被锁 → 订单 queued；释放（取消/回收/过期/入账）后由
//     assignQueuedForProduct 按 created_at FIFO 为首个 queued 订单分配可用金额并创建 PAY 订单。
//   - RunRechargeQueueSweep 由 API 进程每秒调用：过期 pending、回收超过 2 分钟且有排队的
//     最早 pending，然后为每个有待分配队列的商品分配。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

const (
	rechargeClosedUserCancelled = "user_cancelled"
	rechargeClosedReplaced      = "replaced"
	rechargeClosedRecycled      = "recycled"
	rechargeClosedExpired       = "expired"
)

// rechargeOrderCreateDraft carries the product + user context resolved before
// creating a PAY order.
type rechargeOrderCreateDraft struct {
	AccountID   string
	Username    string
	PayAppID    string
	Product     pay.Product
	IDemKey     *string
	AmountCents *int64
	Replace     bool
}

// chatRechargeOrderCreate handles POST /api/chat/recharge/orders.
func (a *api) chatRechargeOrderCreate(ctx context.Context, in *chatRechargeOrderCreateInput) (*chatRechargeOrderCreateOutput, error) {
	user, cfg, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	productID := strings.ToLower(strings.TrimSpace(in.Body.ProductID))
	if productID == "" || !payUUIDPattern(productID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：商品 id 无效").
			WithDetails(apierr.Detail{Message: "商品 id 格式无效", Location: "body.productId"})
	}
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)
	if utf8.RuneCountInString(idemKey) > 128 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：幂等键过长（上限 128）").
			WithDetails(apierr.Detail{Message: "幂等键过长", Location: "body.idempotencyKey"})
	}
	product, err := a.pay.GetProduct(ctx, productID)
	if err != nil {
		return nil, payMapError(a, "load recharge product", err)
	}
	// Idempotency replay resolves before the listed/app check: a retry of an
	// already-created order returns that order even after the product was
	// unlisted or repriced. A different product under the same key conflicts.
	if idemKey != "" {
		existing, xerr := scanChatRechargeOrder(a.pool.QueryRow(ctx,
			chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid AND r.idempotency_key = $2`, user.ID, idemKey))
		if xerr == nil {
			if existing.ProductID != productID {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "幂等键已用于其它充值订单").
					WithHint("同一 idempotencyKey 只能对应同一商品")
			}
			out := &chatRechargeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.Order = a.chatRechargeOrderDTO(ctx, existing)
			return out, nil
		}
		if !errors.Is(xerr, pgx.ErrNoRows) {
			return nil, internalError(a.logger, "chat recharge lookup idempotent order", xerr)
		}
	}
	if product.AppID != cfg.PayAppID || product.Status != pay.ProductStatusListed {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "商品不存在或未上架")
	}
	low, high := chatPayableRange(product.PriceCents)
	if in.Body.AmountCents != nil {
		amt := *in.Body.AmountCents
		if amt < low || amt > high {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：支付金额超出允许范围").
				WithDetailsObject(chatManualAmountDetails(low, high))
		}
	}
	// One in-progress (queued/pending) order per account.
	active, aerr := a.chatActiveRechargeOrder(ctx, user.ID)
	if aerr != nil {
		return nil, aerr
	}
	if active != nil && !in.Body.Replace {
		dto := a.chatRechargeOrderDTO(ctx, *active)
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "已有充值中的订单").
			WithHint("可选择取消旧单并新建，或继续原本的充值订单").
			WithDetailsObject(map[string]any{"activeOrder": dto})
	}
	if active != nil && in.Body.Replace {
		if _, cerr := a.cancelRechargeOrder(ctx, user.ID, active.ID, rechargeClosedReplaced); cerr != nil {
			return nil, cerr
		}
	}
	now := time.Now().UTC()
	candidates, cerr := a.pay.ProductQRCandidates(ctx, product.AppID, product.PriceCents)
	if cerr != nil {
		return nil, payMapError(a, "load recharge product qr pool", cerr)
	}
	// Pool-empty fallback: an explicit amountCents is required.
	if len(candidates) == 0 {
		if in.Body.AmountCents == nil {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "该商品未配置收款二维码，请填写支付金额").
				WithHint("支付金额可在原价 ±0.10 元之间选择").
				WithDetailsObject(chatManualAmountDetails(low, high))
		}
		channelIDs, lerr := a.pay.AppEnabledChannelIDs(ctx, product.AppID)
		if lerr != nil {
			return nil, payMapError(a, "load recharge channels", lerr)
		}
		if len(channelIDs) == 0 {
			return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured, "收款交易应用没有可用渠道")
		}
		amt := *in.Body.AmountCents
		busy, berr := a.pay.ChannelAmountBusy(ctx, channelIDs[0], amt, now)
		if berr != nil {
			return nil, payMapError(a, "check recharge amount", berr)
		}
		if busy {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该金额正在被占用或冷却中，请稍后重试或换一个金额")
		}
		return a.createPendingRechargeOrder(ctx, rechargeOrderCreateDraft{
			AccountID: user.ID, Username: user.Username, PayAppID: cfg.PayAppID, Product: product,
			IDemKey: nonEmptyPtr(idemKey), AmountCents: &amt,
		}, channelIDs[0], amt, now)
	}
	// QR-pool mode: pick the first free candidate amount (negative tails first).
	var chosen *pay.ProductQRCandidate
	for i := range candidates {
		c := candidates[i]
		if in.Body.AmountCents != nil && c.AmountCents != *in.Body.AmountCents {
			continue
		}
		busy, berr := a.pay.ChannelAmountBusy(ctx, c.ChannelID, c.AmountCents, now)
		if berr != nil {
			return nil, payMapError(a, "check recharge qr slot", berr)
		}
		if busy {
			continue
		}
		chosen = &candidates[i]
		break
	}
	if chosen == nil && in.Body.AmountCents != nil {
		// The user picked a valid amount that is not in the configured pool (or is busy):
		// try it directly on the first enabled channel before queueing.
		channelIDs, lerr := a.pay.AppEnabledChannelIDs(ctx, product.AppID)
		if lerr != nil {
			return nil, payMapError(a, "load recharge channels", lerr)
		}
		for _, channelID := range channelIDs {
			busy, berr := a.pay.ChannelAmountBusy(ctx, channelID, *in.Body.AmountCents, now)
			if berr != nil {
				return nil, payMapError(a, "check recharge amount", berr)
			}
			if !busy {
				amt := *in.Body.AmountCents
				chosen = &pay.ProductQRCandidate{ChannelID: channelID, AmountCents: amt}
				break
			}
		}
	}
	if chosen != nil {
		return a.createPendingRechargeOrder(ctx, rechargeOrderCreateDraft{
			AccountID: user.ID, Username: user.Username, PayAppID: cfg.PayAppID, Product: product,
			IDemKey: nonEmptyPtr(idemKey),
		}, chosen.ChannelID, chosen.AmountCents, now)
	}
	// Pool exhausted / every candidate amount locked: enqueue.
	row, qerr := a.insertQueuedRechargeOrder(ctx, rechargeOrderCreateDraft{
		AccountID: user.ID, Username: user.Username, PayAppID: cfg.PayAppID, Product: product,
		IDemKey: nonEmptyPtr(idemKey),
	})
	if qerr != nil {
		return nil, qerr
	}
	a.rechargeNotifyProduct(product.ID)
	out := &chatRechargeOrderCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Order = a.chatRechargeOrderDTO(ctx, row)
	return out, nil
}

func chatManualAmountDetails(low, high int64) map[string]any {
	return map[string]any{"manualAmountRequired": true, "minPayableCents": low, "maxPayableCents": high}
}

func nonEmptyPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// insertQueuedRechargeOrder creates a queued recharge order (no PAY order yet).
func (a *api) insertQueuedRechargeOrder(ctx context.Context, d rechargeOrderCreateDraft) (chatRechargeOrderRow, *apierr.Error) {
	orderID := randomUUIDv4()
	now := time.Now().UTC()
	_, err := a.pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (
			id, account_id, product_id, product_name, product_category, credits_cents, price_cents,
			pay_app_id, status, idempotency_key, created_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::uuid, 'queued', $9, $10)`,
		orderID, d.AccountID, d.Product.ID, d.Product.Name, d.Product.Category, csvCredits(d.Product.CreditsCents),
		d.Product.PriceCents, d.PayAppID, d.IDemKey, now)
	if err != nil {
		if isUniqueViolation(err) {
			// A concurrent create/cancel changed the active order: re-check.
			if active, aerr := a.chatActiveRechargeOrder(ctx, d.AccountID); aerr == nil && active != nil {
				return chatRechargeOrderRow{}, apierr.New(http.StatusConflict, apierr.CodeConflict, "已有充值中的订单").
					WithHint("可选择取消旧单并新建，或继续原本的充值订单").
					WithDetailsObject(map[string]any{"activeOrder": a.chatRechargeOrderDTO(ctx, *active)})
			}
		}
		return chatRechargeOrderRow{}, internalError(a.logger, "chat recharge insert queued order", err)
	}
	if err := a.auditRechargeOrder(ctx, d.AccountID, d.Username, "chat.recharge.order.created", map[string]any{
		"rechargeOrderId": orderID, "productId": d.Product.ID, "creditsCents": csvCreditsInt(d.Product.CreditsCents),
		"priceCents": int(d.Product.PriceCents), "status": rechargeStatusQueued,
	}); err != nil {
		a.logger.Warn("chat recharge queued audit failed", "error", err)
	}
	row, err := scanChatRechargeOrder(a.pool.QueryRow(ctx, chatRechargeOrderSelect+` WHERE r.id = $1::uuid`, orderID))
	if err != nil {
		return chatRechargeOrderRow{}, internalError(a.logger, "chat recharge load queued order", err)
	}
	return row, nil
}

// createPendingRechargeOrder creates the PAY order for (channel, payable) and
// inserts the pending recharge order bound to it.
func (a *api) createPendingRechargeOrder(ctx context.Context, d rechargeOrderCreateDraft, channelID string, payableCents int64, now time.Time) (*chatRechargeOrderCreateOutput, error) {
	app, appErr := a.pay.GetApp(ctx, d.PayAppID)
	if appErr != nil {
		return nil, payMapError(a, "load recharge pay app", appErr)
	}
	returnOrigin := ""
	if app.ReturnOrigin != nil {
		returnOrigin = strings.TrimRight(strings.TrimSpace(*app.ReturnOrigin), "/")
	}
	if returnOrigin == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured, "积分充值的收款交易应用未配置回跳域").
			WithAction("请联系管理员在交易应用详情页配置回跳域（如 https://chat.fde2e.com）")
	}
	notifyURL := a.hiveOriginBase() + "/api/chat/recharge/pay-webhook"
	returnURL := returnOrigin + "/?" + chatRechargeReturnQuery
	merchantOrderNo := "chr_" + randomHexToken(24)
	var payIdemKey *string
	if d.IDemKey != nil {
		hashed := "chat-recharge:" + sha256Hex(d.AccountID+":"+*d.IDemKey)
		merchantOrderNo = "chr_" + sha256Hex(d.AccountID + ":" + *d.IDemKey)[:24]
		payIdemKey = &hashed
	}
	productName := "Chat 积分充值：" + d.Product.Name
	note := "支付后自动到账积分"
	metadata, _ := json.Marshal(map[string]any{"source": "chat-recharge", "productId": d.Product.ID})
	expiresIn := chatRechargeOrderTTLSec
	actorID := d.AccountID
	exact := payableCents
	channel := channelID
	created, replay, createErr := a.pay.CreateOrder(ctx, pay.OrderCreateInput{
		AppRowID:          d.PayAppID,
		MerchantOrderNo:   merchantOrderNo,
		IdempotencyKey:    payIdemKey,
		RequestedCents:    d.Product.PriceCents,
		ExactPayableCents: &exact,
		ChannelID:         &channel,
		ProductName:       &productName,
		Note:              &note,
		NotifyURL:         &notifyURL,
		ReturnURL:         &returnURL,
		Metadata:          metadata,
		NotifyFormat:      pay.NotifyFormatWebhook,
		ExpiresInSeconds:  &expiresIn,
	}, pay.Actor{AccountID: &actorID, Name: d.Username})
	if createErr != nil {
		return nil, payMapError(a, "chat recharge create pay order", createErr)
	}
	if replay {
		existing, xerr := scanChatRechargeOrder(a.pool.QueryRow(ctx,
			chatRechargeOrderSelect+` WHERE r.pay_order_id = $1::uuid`, created.Order.ID))
		if xerr == nil {
			out := &chatRechargeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.Order = a.chatRechargeOrderDTO(ctx, existing)
			return out, nil
		}
	}
	orderID := randomUUIDv4()
	activatedAt := created.Order.CreatedAt
	if activatedAt.IsZero() {
		activatedAt = now
	}
	expiresAt := created.Order.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = now.Add(chatRechargeOrderTTLSec * time.Second)
	}
	requested := created.Order.RequestedCents
	payable := created.Order.PayableCents
	payOrderID := created.Order.ID
	merchantNo := created.Order.MerchantOrderNo
	_, err := a.pool.Exec(ctx, `
		INSERT INTO chat_recharge_orders (
			id, account_id, product_id, product_name, product_category, credits_cents, price_cents,
			requested_amount_cents, payable_cents, pay_order_id, pay_app_id, channel_id, merchant_order_no,
			status, idempotency_key, created_at, activated_at, expires_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10::uuid, $11::uuid, $12::uuid, $13,
		          'pending', $14, $15, $16, $17)`,
		orderID, d.AccountID, d.Product.ID, d.Product.Name, d.Product.Category, csvCredits(d.Product.CreditsCents),
		d.Product.PriceCents, requested, payable, payOrderID, d.PayAppID, channelID, merchantNo,
		d.IDemKey, now, activatedAt, expiresAt)
	if err != nil {
		// The PAY order holds the amount; close it immediately so the amount
		// returns to the pool.
		_ = a.pay.ReleaseOrderSlotsImmediate(ctx, payOrderID)
		if _, cerr := a.pay.CloseOrderImmediate(ctx, payOrderID, pay.SystemActor(), "recharge insert failed"); cerr != nil {
			a.logger.Warn("chat recharge close orphan pay order failed", "error", cerr)
		}
		if isUniqueViolation(err) {
			if active, aerr := a.chatActiveRechargeOrder(ctx, d.AccountID); aerr == nil && active != nil {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "已有充值中的订单").
					WithHint("可选择取消旧单并新建，或继续原本的充值订单").
					WithDetailsObject(map[string]any{"activeOrder": a.chatRechargeOrderDTO(ctx, *active)})
			}
		}
		return nil, internalError(a.logger, "chat recharge insert pending order", err)
	}
	if err := a.auditRechargeOrder(ctx, d.AccountID, d.Username, "chat.recharge.order.created", map[string]any{
		"rechargeOrderId": orderID, "payOrderId": payOrderID, "productId": d.Product.ID,
		"creditsCents": csvCreditsInt(d.Product.CreditsCents), "priceCents": int(d.Product.PriceCents),
		"payableCents": payable, "status": rechargeStatusPending,
	}); err != nil {
		a.logger.Warn("chat recharge pending audit failed", "error", err)
	}
	row, rerr := scanChatRechargeOrder(a.pool.QueryRow(ctx, chatRechargeOrderSelect+` WHERE r.id = $1::uuid`, orderID))
	if rerr != nil {
		return nil, internalError(a.logger, "chat recharge load pending order", rerr)
	}
	a.rechargeNotifyProduct(d.Product.ID)
	out := &chatRechargeOrderCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Order = a.chatRechargeOrderDTO(ctx, row)
	return out, nil
}

func csvCredits(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func csvCreditsInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func (a *api) auditRechargeOrder(ctx context.Context, accountID, username, eventType string, meta map[string]any) *apierr.Error {
	uid := accountID
	reqMeta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &uid,
		ActorName:  username,
		EventType:  eventType,
		TargetKind: "account",
		TargetID:   &uid,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         reqMeta.IP,
		UserAgent:  reqMeta.UserAgent,
		Meta:       meta,
	}); err != nil {
		return internalError(a.logger, "chat recharge order audit", err)
	}
	return nil
}

// chatActiveRechargeOrder returns the account's in-progress (queued/pending) order.
func (a *api) chatActiveRechargeOrder(ctx context.Context, accountID string) (*chatRechargeOrderRow, *apierr.Error) {
	row, err := scanChatRechargeOrder(a.pool.QueryRow(ctx,
		chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid AND r.status IN ('queued', 'pending')`, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, internalError(a.logger, "chat recharge load active order", err)
	}
	return &row, nil
}

func (a *api) chatRechargeOrderCurrent(ctx context.Context, _ *chatRechargeCurrentOrderInput) (*chatRechargeCurrentOrderOutput, error) {
	user, _, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	active, aerr := a.chatActiveRechargeOrder(ctx, user.ID)
	if aerr != nil {
		return nil, aerr
	}
	out := &chatRechargeCurrentOrderOutput{CacheControl: "no-store"}
	if active != nil {
		dto := a.chatRechargeOrderDTO(ctx, *active)
		out.Body.Order = &dto
	}
	return out, nil
}

func (a *api) chatRechargeOrderList(ctx context.Context, in *chatRechargeOrderListInput) (*chatRechargeOrderListOutput, error) {
	user, _, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	limit := chatRechargeHistoryMax
	if in.Limit > 0 {
		limit = in.Limit
	}
	if limit > chatRechargeHistoryMax {
		limit = chatRechargeHistoryMax
	}
	rows, err := a.pool.Query(ctx, chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid ORDER BY r.created_at DESC, r.id DESC LIMIT $2`, user.ID, limit)
	if err != nil {
		return nil, internalError(a.logger, "chat recharge list orders", err)
	}
	defer rows.Close()
	out := &chatRechargeOrderListOutput{CacheControl: "no-store"}
	for rows.Next() {
		row, serr := scanChatRechargeOrder(rows)
		if serr != nil {
			return nil, internalError(a.logger, "chat recharge scan order", serr)
		}
		out.Body.Items = append(out.Body.Items, a.chatRechargeOrderDTO(ctx, row))
	}
	if err := rows.Err(); err != nil {
		return nil, internalError(a.logger, "chat recharge list orders", err)
	}
	if out.Body.Items == nil {
		out.Body.Items = []chatRechargeOrderDTO{}
	}
	return out, nil
}

func (a *api) chatRechargeOrderCancel(ctx context.Context, in *chatRechargeOrderGetInput) (*chatRechargeOrderCancelOutput, error) {
	user, _, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	orderID := strings.ToLower(strings.TrimSpace(in.OrderID))
	if orderID == "" || !payUUIDPattern(orderID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "充值订单不存在")
	}
	row, cerr := a.cancelRechargeOrder(ctx, user.ID, orderID, rechargeClosedUserCancelled)
	if cerr != nil {
		return nil, cerr
	}
	out := &chatRechargeOrderCancelOutput{CacheControl: "no-store"}
	dto := a.chatRechargeOrderDTO(ctx, *row)
	out.Body.Order = dto
	return out, nil
}

// cancelRechargeOrder cancels one in-progress order owned by accountID. A
// pending order closes its PAY order immediately (zero cooldown) and returns
// the amount to the pool; queued orders just flip status. After release the
// queue is drained for the affected product.
func (a *api) cancelRechargeOrder(ctx context.Context, accountID, orderID, reason string) (*chatRechargeOrderRow, *apierr.Error) {
	row, err := scanChatRechargeOrder(a.pool.QueryRow(ctx,
		chatRechargeOrderSelect+` WHERE r.id = $1::uuid AND r.account_id = $2::uuid`, orderID, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "充值订单不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "chat recharge load order for cancel", err)
	}
	now := time.Now().UTC()
	switch row.Status {
	case rechargeStatusQueued:
		tag, uerr := a.pool.Exec(ctx, `
			UPDATE chat_recharge_orders
			   SET status = 'cancelled', cancelled_at = $2, closed_reason = $3
			 WHERE id = $1::uuid AND status = 'queued'`, orderID, now, reason)
		if uerr != nil {
			return nil, internalError(a.logger, "chat recharge cancel queued", uerr)
		}
		if tag.RowsAffected() == 0 {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "充值订单状态已变化")
		}
	case rechargeStatusPending:
		if row.PayOrderID != nil {
			payOrder, gerr := a.pay.GetOrder(ctx, *row.PayOrderID)
			if gerr != nil && !pay.IsCode(gerr, pay.CodeNotFound) {
				return nil, payMapError(a, "load recharge pay order for cancel", gerr)
			}
			if gerr == nil && payOrder.PaymentStatus == pay.PaymentStatusConfirmed {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "充值订单已支付，正在入账，不能取消")
			}
			if gerr == nil && payOrder.CheckoutStatus == pay.CheckoutStatusOpen {
				if _, cerr := a.pay.CloseOrderImmediate(ctx, payOrder.ID, pay.SystemActor(), reason); cerr != nil && !pay.IsCode(cerr, pay.CodeReconcileConflict) {
					return nil, payMapError(a, "close recharge pay order", cerr)
				}
			}
			if rerr := a.pay.ReleaseOrderSlotsImmediate(ctx, payOrder.ID); rerr != nil {
				a.logger.Warn("chat recharge release cooldown failed", "error", rerr)
			}
		}
		tag, uerr := a.pool.Exec(ctx, `
			UPDATE chat_recharge_orders
			   SET status = 'cancelled', cancelled_at = $2, closed_reason = $3
			 WHERE id = $1::uuid AND status = 'pending'`, orderID, now, reason)
		if uerr != nil {
			return nil, internalError(a.logger, "chat recharge cancel pending", uerr)
		}
		if tag.RowsAffected() == 0 {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "充值订单状态已变化")
		}
	default:
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "订单当前状态不可取消")
	}
	if err := a.auditRechargeOrder(ctx, accountID, "chat-user", "chat.recharge.order.cancelled", map[string]any{
		"rechargeOrderId": orderID, "productId": row.ProductID, "reason": reason,
	}); err != nil {
		a.logger.Warn("chat recharge cancel audit failed", "error", err)
	}
	updated, serr := scanChatRechargeOrder(a.pool.QueryRow(ctx, chatRechargeOrderSelect+` WHERE r.id = $1::uuid`, orderID))
	if serr != nil {
		return nil, internalError(a.logger, "chat recharge reload cancelled order", serr)
	}
	a.rechargeAfterRelease(ctx, row.ProductID)
	// If a product came from a queue elsewhere with the in-progress order
	// cancelled, the product is now free; notify its subscribers.
	return &updated, nil
}

// rechargeAfterRelease drains the queue for one product after an amount was
// released, then notifies WS subscribers.
func (a *api) rechargeAfterRelease(ctx context.Context, productID string) {
	if a.pay == nil {
		return
	}
	if _, err := a.assignQueuedForProduct(ctx, productID, time.Now().UTC()); err != nil {
		a.logger.Warn("chat recharge queue assign failed", "error", err, "product_id", productID)
	}
	a.rechargeNotifyProduct(productID)
}

// assignQueuedForProduct assigns free candidate amounts to queued orders of
// one product in FIFO order. Returns the number of queued orders activated.
func (a *api) assignQueuedForProduct(ctx context.Context, productID string, now time.Time) (int, error) {
	product, err := a.pay.GetProduct(ctx, productID)
	if err != nil {
		if pay.IsCode(err, pay.CodeNotFound) {
			return 0, nil
		}
		return 0, err
	}
	// Queued orders FIFO (bounded batch to avoid a hot loop).
	rows, err := a.pool.Query(ctx, `
		SELECT id::text, account_id::text, product_name, product_category, credits_cents, price_cents
		  FROM chat_recharge_orders
		 WHERE product_id = $1::uuid AND status = 'queued'
		 ORDER BY created_at, id
		 LIMIT 20`, productID)
	if err != nil {
		return 0, err
	}
	type queuedRow struct {
		id, accountID, productName, category string
		credits                              int
		price                                int64
	}
	queued := make([]queuedRow, 0)
	for rows.Next() {
		var q queuedRow
		if serr := rows.Scan(&q.id, &q.accountID, &q.productName, &q.category, &q.credits, &q.price); serr != nil {
			rows.Close()
			return 0, serr
		}
		queued = append(queued, q)
	}
	rows.Close()
	if errs := rows.Err(); errs != nil {
		return 0, errs
	}
	if len(queued) == 0 {
		return 0, nil
	}
	candidates, err := a.pay.ProductQRCandidates(ctx, product.AppID, product.PriceCents)
	if err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		return 0, nil
	}
	assigned := 0
	for _, q := range queued {
		// Re-check the order is still queued (it may have been cancelled meanwhile).
		var status string
		if qerr := a.pool.QueryRow(ctx, `SELECT status FROM chat_recharge_orders WHERE id = $1::uuid`, q.id).Scan(&status); qerr != nil || status != rechargeStatusQueued {
			continue
		}
		var chosen *pay.ProductQRCandidate
		for i := range candidates {
			busy, berr := a.pay.ChannelAmountBusy(ctx, candidates[i].ChannelID, candidates[i].AmountCents, now)
			if berr != nil {
				return assigned, berr
			}
			if !busy {
				chosen = &candidates[i]
				break
			}
		}
		if chosen == nil {
			break
		}
		if err := a.activateQueuedOrder(ctx, product, q.id, q.accountID, q.productName, q.category, q.credits, q.price, chosen.ChannelID, chosen.AmountCents, now); err != nil {
			if errors.Is(err, errRechargeAssignRace) {
				continue
			}
			return assigned, err
		}
		assigned++
	}
	return assigned, nil
}

var errRechargeAssignRace = errors.New("recharge assign race")

// activateQueuedOrder creates the PAY order for one queued recharge order and
// flips it to pending.
func (a *api) activateQueuedOrder(ctx context.Context, product pay.Product, orderID, accountID, productName, category string, credits int, price int64, channelID string, amountCents int64, now time.Time) error {
	cfg, cfgErr := a.chatLoadRechargeConfig(ctx)
	if cfgErr != nil {
		return fmt.Errorf("load recharge config: %s", cfgErr.Message)
	}
	if !cfg.Enabled || cfg.PayAppID == "" {
		return nil
	}
	app, appErr := a.pay.GetApp(ctx, cfg.PayAppID)
	if appErr != nil {
		return appErr
	}
	returnOrigin := ""
	if app.ReturnOrigin != nil {
		returnOrigin = strings.TrimRight(strings.TrimSpace(*app.ReturnOrigin), "/")
	}
	if returnOrigin == "" {
		return fmt.Errorf("recharge pay app has no return origin")
	}
	notifyURL := a.hiveOriginBase() + "/api/chat/recharge/pay-webhook"
	returnURL := returnOrigin + "/?" + chatRechargeReturnQuery
	merchantOrderNo := "chr_" + randomHexToken(24)
	productTitle := "Chat 积分充值：" + product.Name
	note := "支付后自动到账积分"
	metadata, _ := json.Marshal(map[string]any{"source": "chat-recharge", "productId": product.ID})
	expiresIn := chatRechargeOrderTTLSec
	actorID := accountID
	exact := amountCents
	channel := channelID
	created, _, createErr := a.pay.CreateOrder(ctx, pay.OrderCreateInput{
		AppRowID:          cfg.PayAppID,
		MerchantOrderNo:   merchantOrderNo,
		RequestedCents:    product.PriceCents,
		ExactPayableCents: &exact,
		ChannelID:         &channel,
		ProductName:       &productTitle,
		Note:              &note,
		NotifyURL:         &notifyURL,
		ReturnURL:         &returnURL,
		Metadata:          metadata,
		NotifyFormat:      pay.NotifyFormatWebhook,
		ExpiresInSeconds:  &expiresIn,
	}, pay.Actor{AccountID: &actorID, Name: "recharge-queue"})
	if createErr != nil {
		if pay.IsCode(createErr, pay.CodeSlotsExhausted) {
			return errRechargeAssignRace
		}
		return createErr
	}
	activatedAt := created.Order.CreatedAt
	if activatedAt.IsZero() {
		activatedAt = now
	}
	expiresAt := created.Order.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = now.Add(chatRechargeOrderTTLSeconds())
	}
	tag, err := a.pool.Exec(ctx, `
		UPDATE chat_recharge_orders
		   SET status = 'pending', pay_order_id = $2::uuid, channel_id = $3::uuid, merchant_order_no = $4,
		       requested_amount_cents = $5, payable_cents = $6, activated_at = $7, expires_at = $8
		 WHERE id = $1::uuid AND status = 'queued'`,
		orderID, created.Order.ID, channelID, created.Order.MerchantOrderNo, created.Order.RequestedCents, created.Order.PayableCents, activatedAt, expiresAt)
	if err != nil || tag.RowsAffected() != 1 {
		_ = a.pay.ReleaseOrderSlotsImmediate(ctx, created.Order.ID)
		_, _ = a.pay.CloseOrderImmediate(ctx, created.Order.ID, pay.SystemActor(), "recharge queue assign race")
		if err != nil {
			return err
		}
		return errRechargeAssignRace
	}
	_ = a.auditRechargeOrder(ctx, accountID, "recharge-queue", "chat.recharge.queue.assigned", map[string]any{
		"rechargeOrderId": orderID, "payOrderId": created.Order.ID, "productId": product.ID,
		"productName": productName, "category": category, "creditsCents": credits, "priceCents": int(price),
		"payableCents": created.Order.PayableCents,
	})
	return nil
}

func chatRechargeOrderTTLSeconds() time.Duration {
	return chatRechargeOrderTTLSec * time.Second
}

// RunRechargeQueueSweep runs one queue maintenance round:
//  1. expire pending orders past expires_at (PAY order closed, amount released);
//  2. recycle the earliest pending order per product when it is older than the
//     recycle point (2 minutes) and a queued order is waiting for that product;
//  3. drain queues for every product that has queued orders.
//
// It is safe to call repeatedly; each step claims rows with conditional
// updates so concurrent rounds cannot double-assign.
func (a *api) RunRechargeQueueSweep(ctx context.Context, now time.Time) {
	if a.pay == nil {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	a.expireRechargeOrders(ctx, now)
	a.recycleRechargeOrders(ctx, now)
	a.drainRechargeQueues(ctx, now)
	// Push updated countdown states to queue/pool subscribers on every tick:
	// the WS client displays per-second countdowns derived from etaAt, and the
	// queue head transitions to queue_head_soon (≤5s) only when a fresh state
	// is pushed as the remaining time crosses the threshold.
	a.NotifyRechargeSubscribers(now)
}

// NotifyRechargeSubscribers pushes the current state snapshot to every WS
// subscriber whose product has live subscribers (bounded: one snapshot per
// (account, product) pair per tick). Products without subscribers are skipped.
func (a *api) NotifyRechargeSubscribers(now time.Time) {
	if a.recharge == nil {
		return
	}
	products := a.recharge.activeProducts()
	if len(products) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, productID := range products {
		subs := a.recharge.subscribers(productID)
		if len(subs) == 0 {
			continue
		}
		seen := map[string]bool{}
		for _, sub := range subs {
			if seen[sub.accountID] {
				continue
			}
			seen[sub.accountID] = true
			state := a.rechargeStateForProduct(ctx, sub.accountID, productID, now)
			for _, target := range subs {
				if target.accountID != sub.accountID {
					continue
				}
				select {
				case target.stateCh <- state:
				default:
				}
			}
		}
	}
}

func (a *api) expireRechargeOrders(ctx context.Context, now time.Time) {
	rows, err := a.pool.Query(ctx, `
		SELECT id::text, account_id::text, product_id::text, pay_order_id::text
		  FROM chat_recharge_orders
		 WHERE status = 'pending' AND expires_at IS NOT NULL AND expires_at <= $1
		 ORDER BY expires_at
		 LIMIT 100`, now)
	if err != nil {
		a.logger.Warn("chat recharge expire query failed", "error", err)
		return
	}
	type expRow struct {
		id, accountID, productID, payOrderID string
	}
	list := make([]expRow, 0)
	for rows.Next() {
		var e expRow
		if serr := rows.Scan(&e.id, &e.accountID, &e.productID, &e.payOrderID); serr != nil {
			rows.Close()
			return
		}
		list = append(list, e)
	}
	rows.Close()
	for _, e := range list {
		if e.payOrderID != "" {
			payOrder, gerr := a.pay.GetOrder(ctx, e.payOrderID)
			if gerr == nil && payOrder.PaymentStatus == pay.PaymentStatusConfirmed {
				// Paid but webhook not processed yet: leave the order to the
				// webhook credit path (it will flip status=credited).
				continue
			}
			if gerr == nil && payOrder.CheckoutStatus == pay.CheckoutStatusOpen {
				if _, cerr := a.pay.CloseOrderImmediate(ctx, payOrder.ID, pay.SystemActor(), rechargeClosedExpired); cerr != nil && !pay.IsCode(cerr, pay.CodeReconcileConflict) {
					a.logger.Warn("chat recharge expire close pay order failed", "error", cerr)
				}
			}
			if rerr := a.pay.ReleaseOrderSlotsImmediate(ctx, payOrder.ID); rerr != nil {
				a.logger.Warn("chat recharge expire release cooldown failed", "error", rerr)
			}
		}
		tag, uerr := a.pool.Exec(ctx, `
			UPDATE chat_recharge_orders
			   SET status = 'expired', cancelled_at = $2, closed_reason = $3
			 WHERE id = $1::uuid AND status = 'pending'`, e.id, now, rechargeClosedExpired)
		if uerr != nil || tag.RowsAffected() != 1 {
			continue
		}
		_ = a.auditRechargeOrder(ctx, e.accountID, "recharge-queue", "chat.recharge.order.expired", map[string]any{
			"rechargeOrderId": e.id, "payOrderId": e.payOrderID, "productId": e.productID,
		})
		a.rechargeNotifyProduct(e.productID)
	}
}

func (a *api) recycleRechargeOrders(ctx context.Context, now time.Time) {
	// Earliest pending orders per product whose recycle point passed while at
	// least one queued order waits for that product.
	rows, err := a.pool.Query(ctx, `
		SELECT id::text, account_id::text, product_id::text, pay_order_id::text
		  FROM chat_recharge_orders r
		 WHERE r.status = 'pending'
		   AND r.activated_at IS NOT NULL
		   AND r.activated_at + make_interval(secs => $2) <= $1
		   AND EXISTS (
		       SELECT 1 FROM chat_recharge_orders q
		        WHERE q.product_id = r.product_id AND q.status = 'queued'
		   )
		 ORDER BY r.activated_at, r.id
		 LIMIT 100`, now, float64(chatRechargeRecycleSec))
	if err != nil {
		a.logger.Warn("chat recharge recycle query failed", "error", err)
		return
	}
	type recRow struct {
		id, accountID, productID, payOrderID string
	}
	list := make([]recRow, 0)
	for rows.Next() {
		var e recRow
		if serr := rows.Scan(&e.id, &e.accountID, &e.productID, &e.payOrderID); serr != nil {
			rows.Close()
			return
		}
		list = append(list, e)
	}
	rows.Close()
	for _, e := range list {
		if e.payOrderID != "" {
			payOrder, gerr := a.pay.GetOrder(ctx, e.payOrderID)
			if gerr == nil && payOrder.PaymentStatus == pay.PaymentStatusConfirmed {
				continue
			}
			if gerr == nil && payOrder.CheckoutStatus == pay.CheckoutStatusOpen {
				if _, cerr := a.pay.CloseOrderImmediate(ctx, payOrder.ID, pay.SystemActor(), rechargeClosedRecycled); cerr != nil && !pay.IsCode(cerr, pay.CodeReconcileConflict) {
					a.logger.Warn("chat recharge recycle close pay order failed", "error", cerr)
				}
			}
			if rerr := a.pay.ReleaseOrderSlotsImmediate(ctx, payOrder.ID); rerr != nil {
				a.logger.Warn("chat recharge recycle release cooldown failed", "error", rerr)
			}
		}
		tag, uerr := a.pool.Exec(ctx, `
			UPDATE chat_recharge_orders
			   SET status = 'cancelled', cancelled_at = $2, closed_reason = $3
			 WHERE id = $1::uuid AND status = 'pending'`, e.id, now, rechargeClosedRecycled)
		if uerr != nil || tag.RowsAffected() != 1 {
			continue
		}
		_ = a.auditRechargeOrder(ctx, e.accountID, "recharge-queue", "chat.recharge.order.recycled", map[string]any{
			"rechargeOrderId": e.id, "payOrderId": e.payOrderID, "productId": e.productID,
		})
		// Notify the recycled user's state (their order is gone).
		a.rechargeNotifyProduct(e.productID)
	}
}

func (a *api) drainRechargeQueues(ctx context.Context, now time.Time) {
	rows, err := a.pool.Query(ctx, `
		SELECT DISTINCT product_id::text FROM chat_recharge_orders WHERE status = 'queued'`)
	if err != nil {
		a.logger.Warn("chat recharge queue query failed", "error", err)
		return
	}
	productIDs := make([]string, 0)
	for rows.Next() {
		var id string
		if serr := rows.Scan(&id); serr == nil {
			productIDs = append(productIDs, id)
		}
	}
	rows.Close()
	for _, productID := range productIDs {
		assigned, aerr := a.assignQueuedForProduct(ctx, productID, now)
		if aerr != nil {
			a.logger.Warn("chat recharge assign queue failed", "error", aerr, "product_id", productID)
			continue
		}
		if assigned > 0 {
			a.rechargeNotifyProduct(productID)
		}
	}
}

// RechargeSweepInterval returns the configured sweep interval (default 1s).
func RechargeSweepInterval() time.Duration {
	if raw := strings.TrimSpace(getenv("HIVE_RECHARGE_SWEEP_INTERVAL_MS")); raw != "" {
		var ms int
		if _, err := fmt.Sscanf(raw, "%d", &ms); err == nil && ms >= 50 && ms <= 60000 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return time.Second
}

var getenv = os.Getenv

// StartRechargeSweeper runs RunRechargeQueueSweep on an interval until ctx is
// done; a failed round is logged and never stops the loop.
func (a *api) StartRechargeSweeper(ctx context.Context) {
	interval := RechargeSweepInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			roundCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			a.RunRechargeQueueSweep(roundCtx, time.Now().UTC())
			cancel()
		}
	}
}

var _ = pgtype.Int8{}
