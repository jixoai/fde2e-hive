// accounts 用户端「订单」面（当前登录用户自己的充值订单）：
//
//	GET  /api/me/orders                列出本人订单（按创建时间倒序，limit/offset 分页）
//	POST /api/me/orders/{id}/cancel    取消本人 queued/pending 订单（pending 关闭 PAY 订单并释放锁定金额）
//
// 边界：仅 accounts 浏览器会话的人类账号（requireMeOrdersSession 拒机器凭据 403）；
// /api/me/ 前缀由 isAccountsAudiencePath 限定 accounts 受众（hive 管理端会话 403）。
// 订单归属唯一真源是 chat_recharge_orders.account_id（由会话绑定，不接受客户端指定
// accountId）；他人/不存在订单一律 404 不泄露存在性。checkoutUrl 仅在 pending 且 PAY
// 已配置时由密文 checkout token 生成；queued/已关闭/已到账/已过期不下发。
package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	meOrdersDefaultLimit = 20
	meOrdersMaxLimit     = 50
)

// meOrderDTO is the accounts user-order projection: it intentionally omits PAY
// internals (payOrderId / merchantOrderNo / channel / idempotency key) and
// adds the two action flags the orders page drives.
type meOrderDTO struct {
	ID              string     `json:"id" doc:"订单 id"`
	ProductID       string     `json:"productId" doc:"商品 id"`
	ProductName     string     `json:"productName" doc:"商品名称（下单时快照）"`
	ProductCategory string     `json:"productCategory" doc:"商品分类（下单时快照）"`
	CreditsCents    int        `json:"creditsCents" doc:"到账积分"`
	PriceCents      int        `json:"priceCents" doc:"商品原价（人民币分）"`
	RequestedCents  *int64     `json:"requestedCents,omitempty" doc:"PAY 下单原价（人民币分）"`
	PayableCents    *int64     `json:"payableCents,omitempty" doc:"锁定应付金额（人民币分；原价 ±0.10 元尾数）"`
	TailCents       *int64     `json:"tailCents,omitempty" doc:"尾数差（payable-requested 分；负=幸运红包，正=手续费）"`
	Status          string     `json:"status" enum:"queued,pending,credited,cancelled,expired" doc:"订单状态"`
	ActivatedAt     *time.Time `json:"activatedAt,omitempty" doc:"进入支付中的时间（2 分钟后可被回收）"`
	RecycleAt       *time.Time `json:"recycleAt,omitempty" doc:"可被回收时间点（activatedAt+2 分钟）"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty" doc:"收银台/订单过期时间（activatedAt+5 分钟）"`
	CreatedAt       time.Time  `json:"createdAt" doc:"创建时间"`
	CancelledAt     *time.Time `json:"cancelledAt,omitempty" doc:"取消时间"`
	ClosedReason    *string    `json:"closedReason,omitempty" doc:"关闭原因 user_cancelled|replaced|recycled|expired"`
	CreditedAt      *time.Time `json:"creditedAt,omitempty" doc:"到账时间"`
	CheckoutURL     string     `json:"checkoutUrl,omitempty" doc:"PAY 收银台链接（仅 pending 且 PAY 已配置时下发；买家打开付款）"`
	CanCancel       bool       `json:"canCancel" doc:"是否可取消（queued|pending）"`
	CanPay          bool       `json:"canPay" doc:"是否可继续支付（pending 且已生成 checkoutUrl）"`
}

type meOrdersListInput struct {
	// Query values are strings so absent/empty, non-integer and out-of-range
	// inputs stay distinguishable (malformed → 400 E_VALIDATION).
	Limit  string `query:"limit" doc:"每页条数（缺省/0 按 20；>50 截断为 50；负值或非整数返回 400 E_VALIDATION）"`
	Offset string `query:"offset" doc:"偏移量（缺省按 0；负值或非整数返回 400 E_VALIDATION）"`
}

type meOrdersListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items  []meOrderDTO `json:"items" doc:"当前账号的订单（按创建时间倒序）"`
		Total  int64        `json:"total" doc:"当前账号订单总数"`
		Limit  int          `json:"limit" doc:"本次生效的每页条数"`
		Offset int          `json:"offset" doc:"本次生效的偏移量"`
	}
}

type meOrderCancelInput struct {
	OrderID string `path:"id" doc:"订单 id"`
}

type meOrderCancelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order meOrderDTO `json:"order" doc:"取消后的订单"`
	}
}

func init() { registerAPISlice("me-orders", registerMeOrders) }

func registerMeOrders(humaAPI huma.API, a *api) {
	// hive-cli:ignore: accounts 用户端订单自助面只接受浏览器会话：requireMeOrdersSession 拒机器凭据，checkoutUrl 收银台跳转需用户本人浏览器完成，CLI 不得代持站点会话或代替用户付款
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-orders-list",
		Method:      http.MethodGet,
		Path:        "/api/me/orders",
		Summary:     "我的订单列表",
		Description: "accounts 浏览器会话（人类账号；机器凭据 403 E_FORBIDDEN，未登录 401）。只返回当前账号的订单（chat_recharge_orders.account_id = 会话账号，不接受客户端指定账号），按创建时间倒序；limit 缺省/0 按 20、>50 截断为 50、负值或非整数 400 E_VALIDATION；offset 缺省 0、负值或非整数 400 E_VALIDATION。返回 {items, total, limit, offset}（no-store）；每项投影商品/状态/金额/时间与 checkoutUrl（仅 pending 且 PAY 已配置时下发）、canCancel（queued|pending）、canPay（pending 且有 checkoutUrl）；不含 PAY 内部字段（payOrderId/merchantOrderNo/幂等键）。PAY 未配置时列表仍可用（checkoutUrl 为空、canPay=false）。",
		Tags:        []string{"me", "orders"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500},
	}, a.meOrdersList)

	// hive-cli:ignore: accounts 用户端订单自助面只接受浏览器会话：requireMeOrdersSession 拒机器凭据，checkoutUrl 收银台跳转需用户本人浏览器完成，CLI 不得代持站点会话或代替用户付款
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-order-cancel",
		Method:      http.MethodPost,
		Path:        "/api/me/orders/{id}/cancel",
		Summary:     "取消我的订单",
		Description: "accounts 浏览器会话（人类账号；机器凭据 403 E_FORBIDDEN，未登录 401）。仅取消本人订单：queued 直接置 cancelled；pending 关闭 PAY 订单并立即释放锁定金额（冷却归零），再按队列顺序为队首分配；已到账/已取消/已过期 409 E_CONFLICT；未知/他人/非法 id 统一 404 E_NOT_FOUND（不泄露存在性）；PAY 未配置 503 pay_not_configured。成功返回 {order} 投影（no-store）并写审计 me.order.cancelled（meta: rechargeOrderId/productId/status/reason）。",
		Tags:        []string{"me", "orders"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.meOrderCancel)
}

// requireMeOrdersSession enforces the accounts user-order boundary: an
// accounts browser session of a human account. Machine credentials (PAT/CLI)
// are refused 403; unauthenticated requests are 401 from requireSession. The
// accounts host audience is enforced earlier by the session middleware
// (/api/me/ prefix is an accounts-audience path).
func requireMeOrdersSession(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if snap.Scoped() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "用户订单仅支持浏览器登录会话").
			WithHint("API 令牌/CLI 不能读取或取消用户订单")
	}
	if snap.Account.ActorKind != "human" {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "用户订单仅支持人类账号")
	}
	return snap, nil
}

func (a *api) meOrdersList(ctx context.Context, in *meOrdersListInput) (*meOrdersListOutput, error) {
	snap, apiErr := requireMeOrdersSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	limit, limitErr := parseMeOrdersLimit(in.Limit)
	if limitErr != nil {
		return nil, limitErr
	}
	offset, offsetErr := parseMeOrdersOffset(in.Offset)
	if offsetErr != nil {
		return nil, offsetErr
	}
	var total int64
	if cerr := a.pool.QueryRow(ctx,
		`SELECT count(*) FROM chat_recharge_orders WHERE account_id = $1::uuid`, snap.AccountID).Scan(&total); cerr != nil {
		return nil, internalError(a.logger, "me orders count", cerr)
	}
	rows, qerr := a.pool.Query(ctx,
		chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid ORDER BY r.created_at DESC, r.id DESC LIMIT $2 OFFSET $3`,
		snap.AccountID, limit, offset)
	if qerr != nil {
		return nil, internalError(a.logger, "me orders list", qerr)
	}
	defer rows.Close()
	items := make([]meOrderDTO, 0)
	for rows.Next() {
		row, serr := scanChatRechargeOrder(rows)
		if serr != nil {
			return nil, internalError(a.logger, "me orders scan", serr)
		}
		items = append(items, a.meOrderDTO(ctx, row))
	}
	if rerr := rows.Err(); rerr != nil {
		return nil, internalError(a.logger, "me orders list rows", rerr)
	}
	out := &meOrdersListOutput{CacheControl: "no-store"}
	out.Body.Items = items
	out.Body.Total = total
	out.Body.Limit = limit
	out.Body.Offset = offset
	return out, nil
}

func (a *api) meOrderCancel(ctx context.Context, in *meOrderCancelInput) (*meOrderCancelOutput, error) {
	snap, apiErr := requireMeOrdersSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	orderID := strings.ToLower(strings.TrimSpace(in.OrderID))
	if orderID == "" || !payUUIDPattern(orderID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "订单不存在")
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	updated, cerr := a.cancelRechargeOrderWithAudit(ctx, snap.AccountID, orderID, rechargeClosedUserCancelled,
		snap.Account.Username, "me.order.cancelled", map[string]any{"status": rechargeStatusCancelled}, true)
	if cerr != nil {
		if cerr.Code == apierr.CodeNotFound {
			// Unified 404 copy: unknown, malformed and other-account ids are
			// indistinguishable (no existence oracle).
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "订单不存在")
		}
		return nil, cerr
	}
	out := &meOrderCancelOutput{CacheControl: "no-store"}
	out.Body.Order = a.meOrderDTO(ctx, *updated)
	return out, nil
}

// meOrderDTO projects one recharge order row for the accounts user surface.
func (a *api) meOrderDTO(ctx context.Context, row chatRechargeOrderRow) meOrderDTO {
	dto := meOrderDTO{
		ID: row.ID, ProductID: row.ProductID, ProductName: row.ProductName, ProductCategory: row.ProductCategory,
		CreditsCents: row.CreditsCents, PriceCents: int(row.PriceCents),
		RequestedCents: row.RequestedAmountCents, PayableCents: row.PayableCents,
		Status: row.Status, CreatedAt: row.CreatedAt, ActivatedAt: row.ActivatedAt,
		ExpiresAt: row.ExpiresAt, CancelledAt: row.CancelledAt, ClosedReason: row.ClosedReason, CreditedAt: row.CreditedAt,
	}
	if row.PayableCents != nil && row.RequestedAmountCents != nil {
		tail := *row.PayableCents - *row.RequestedAmountCents
		dto.TailCents = &tail
	}
	if row.ActivatedAt != nil {
		t := row.ActivatedAt.Add(chatRechargeRecycleSec * time.Second)
		dto.RecycleAt = &t
	}
	// checkoutUrl is handed out for pending orders only (the accounts spec
	// never re-opens checkout for credited/closed orders; chat keeps its own
	// DTO behavior unchanged).
	if row.Status == rechargeStatusPending && row.PayOrderID != nil && a.pay != nil {
		if token, err := a.pay.CheckoutToken(ctx, *row.PayOrderID); err == nil && token != "" {
			dto.CheckoutURL = a.payPublicBase() + "/checkout/" + token
		}
	}
	dto.CanCancel = row.Status == rechargeStatusQueued || row.Status == rechargeStatusPending
	dto.CanPay = row.Status == rechargeStatusPending && dto.CheckoutURL != ""
	return dto
}

// parseMeOrdersLimit parses the optional limit query value: empty/0 → 20,
// 1..50 → as given, >50 → 50; negative/non-integer → 400 E_VALIDATION.
func parseMeOrdersLimit(raw string) (int, *apierr.Error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return meOrdersDefaultLimit, nil
	}
	n, ok := meOrdersParseUnsigned(v)
	if !ok {
		return 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：limit 须为非负整数（默认 20，最大 50）").
			WithDetails(apierr.Detail{Message: "limit 格式无效或为负值", Location: "query.limit"})
	}
	if n == 0 {
		return meOrdersDefaultLimit, nil
	}
	if n > meOrdersMaxLimit {
		return meOrdersMaxLimit, nil
	}
	return n, nil
}

// parseMeOrdersOffset parses the optional offset query value: empty → 0;
// non-negative integers pass through; negative/non-integer → 400 E_VALIDATION.
func parseMeOrdersOffset(raw string) (int, *apierr.Error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, nil
	}
	n, ok := meOrdersParseUnsigned(v)
	if !ok {
		return 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：offset 须为非负整数").
			WithDetails(apierr.Detail{Message: "offset 格式无效或为负值", Location: "query.offset"})
	}
	return n, nil
}

// meOrdersParseUnsigned accepts decimal digits only (no sign, no overflow to
// negative after Atoi).
func meOrdersParseUnsigned(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
