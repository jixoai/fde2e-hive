// Chat 积分充值（PAY 联动 + 商品货架 + 充值订单状态机 + 队列/WS）：
//
//	GET/PUT /api/apps/chat/recharge-config   管理员读写充值配置（启用开关 + 收款交易应用 id）
//	GET     /api/chat/products/categories    商品分类列表（登录者）
//	GET     /api/chat/products               商品列表（按分类分页，含动态二维码池计数）
//	POST    /api/chat/recharge/orders        创建充值订单（productId, amountCents?, idempotencyKey?, replace?）
//	GET     /api/chat/recharge/orders/current 当前充值中订单
//	GET     /api/chat/recharge/orders        最近充值订单列表
//	POST    /api/chat/recharge/orders/{id}/cancel 取消充值中订单（释放金额）
//	GET     /api/chat/recharge/ws            充值队列与状态推送 WebSocket（首帧 hello 鉴权）
//	POST    /api/chat/recharge/pay-webhook   PAY 通知回调（raw 路由；perpay:webhook:v1 验签 → 入账）
//
// 积分语义：chat 的积分即 magpie_user_keys.balance_cents（Hive 钱包中的可花费余额，分）。
// 充值流程：用户下单 → PAY 生成订单与收银台链接 → 用户付款 → PAY scheduler 对账确认并
// 以 PAYMENT_CONFIRMED webhook 回调本服务 → 验签后在同一事务内增加余额（balance += credits）
// 并同步内部派生的 Magpie limit（balance + used）与 on/off + 写 points_ledger(reason=recharge)
// + 记审计。同一充值订单只入账一次（chat_recharge_orders.status credited + points_ledger 唯一索引兜底），
// 重复回调幂等 ACK。
// 语义：商品来自 pay_products（category=chat-points 由 /pay/products 上架）；每个用户最多一个
// 「充值中」（queued/pending）订单；pending 有效期 5 分钟、activated_at+2 分钟为可回收点；
// 二维码池耗尽或金额被锁时进入 queued，由秒级 sweeper 在释放/回收后按队列顺序分配。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jixoai/pay-kit/webhook"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

const (
	chatRechargeSettingKey  = "chat.recharge_config"
	chatRechargeOrderTTLSec = 300 // 5 分钟收银台有效期
	chatRechargeRecycleSec  = 120 // 支付中订单可被回收给排队用户的时间点
	chatRechargeWebhookMax  = 64 * 1024
	chatDefaultHiveOrigin   = "https://hive.fde2e.com"
	chatDefaultPayPublicURL = "https://pay.fde2e.com"
	chatRechargeReturnQuery = "recharge=return"
	chatPointsCategory      = "chat-points"
	chatRechargeHistoryMax  = 50
)

// chatRechargeStored is the JSON document kept in settings.value under
// chatRechargeSettingKey.
type chatRechargeStored struct {
	Enabled   bool   `json:"enabled"`
	PayAppID  string `json:"payAppId,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}

func chatDefaultRechargeStored() chatRechargeStored {
	return chatRechargeStored{Enabled: false, PayAppID: ""}
}

type chatRechargeRuntimeDTO struct {
	Enabled bool `json:"enabled" doc:"是否启用积分充值（商品来自 /api/chat/products）"`
}

type chatRechargeConfigDTO struct {
	Enabled   bool   `json:"enabled" doc:"是否启用 Chat 积分充值"`
	PayAppID  string `json:"payAppId" doc:"收款用交易应用行 id（/pay/apps 详情 URL 中的 id）"`
	UpdatedBy string `json:"updatedBy,omitempty" doc:"最近一次保存人用户名"`
}

type chatRechargeConfigGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatRechargeConfigDTO
}

type chatRechargeConfigPutInput struct {
	Body struct {
		Enabled  bool   `json:"enabled" doc:"是否启用 Chat 积分充值"`
		PayAppID string `json:"payAppId,omitempty" doc:"收款用交易应用行 id（启用时必填）"`
	}
}

type chatRechargeConfigPutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatRechargeConfigDTO
}

type chatRechargeOrderStatus = string

const (
	rechargeStatusQueued    = "queued"
	rechargeStatusPending   = "pending"
	rechargeStatusCredited  = "credited"
	rechargeStatusCancelled = "cancelled"
	rechargeStatusExpired   = "expired"
)

type chatRechargeOrderDTO struct {
	ID              string     `json:"id" doc:"充值订单 id"`
	ProductID       string     `json:"productId" doc:"商品 id"`
	ProductName     string     `json:"productName" doc:"商品名称（下单时快照）"`
	ProductCategory string     `json:"productCategory" doc:"商品分类（下单时快照）"`
	CreditsCents    int        `json:"creditsCents" doc:"到账积分"`
	PriceCents      int        `json:"priceCents" doc:"商品原价（人民币分）"`
	RequestedCents  *int64     `json:"requestedCents,omitempty" doc:"PAY 下单原价（人民币分）"`
	PayableCents    *int64     `json:"payableCents,omitempty" doc:"锁定应付金额（人民币分；原价 ±0.10 元尾数）"`
	TailCents       *int64     `json:"tailCents,omitempty" doc:"尾数差（payable-requested 分；负=幸运红包，正=手续费）"`
	PayOrderID      string     `json:"payOrderId,omitempty" doc:"PAY 订单 id（queued 时为空）"`
	MerchantOrderNo string     `json:"merchantOrderNo,omitempty" doc:"PAY 商户订单号"`
	CheckoutURL     string     `json:"checkoutUrl,omitempty" doc:"PAY 收银台链接（买家打开付款；queued 时为空）"`
	Status          string     `json:"status" enum:"queued,pending,credited,cancelled,expired" doc:"订单状态"`
	ActivatedAt     *time.Time `json:"activatedAt,omitempty" doc:"进入支付中的时间（2 分钟后可被回收）"`
	RecycleAt       *time.Time `json:"recycleAt,omitempty" doc:"可被回收时间点（activatedAt+2 分钟）"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty" doc:"收银台/订单过期时间（activatedAt+5 分钟）"`
	CreatedAt       time.Time  `json:"createdAt" doc:"创建时间"`
	CancelledAt     *time.Time `json:"cancelledAt,omitempty" doc:"取消时间"`
	ClosedReason    *string    `json:"closedReason,omitempty" doc:"关闭原因 user_cancelled|replaced|recycled|expired"`
	CreditedAt      *time.Time `json:"creditedAt,omitempty" doc:"到账时间"`
}

type chatRechargeOrderCreateInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	Body struct {
		ProductID      string `json:"productId" doc:"商品 id（/api/chat/products 返回）"`
		AmountCents    *int64 `json:"amountCents,omitempty" doc:"手动金额（商品无二维码池时必填；范围 price±10 分）"`
		IdempotencyKey string `json:"idempotencyKey,omitempty" doc:"幂等键（1..128）；同账号同键重放返回同一订单"`
		Replace        bool   `json:"replace,omitempty" doc:"已有充值中订单时：true=取消旧单并新建；false/缺省=409 E_CONFLICT（details.activeOrder 带旧单摘要）"`
	}
}

type chatRechargeOrderCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order chatRechargeOrderDTO `json:"order" doc:"充值订单"`
	}
}

type chatRechargeOrderGetInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	OrderID string `path:"id" doc:"充值订单 id"`
}

type chatRechargeCurrentOrderInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
}

type chatRechargeCurrentOrderOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order *chatRechargeOrderDTO `json:"order,omitempty" doc:"当前充值中（queued/pending）订单；无则为空"`
	}
}

type chatRechargeOrderListInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"50" doc:"返回条数（默认 20，≤50）"`
}

type chatRechargeOrderListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []chatRechargeOrderDTO `json:"items" doc:"最近充值订单（含已到账/已取消/已过期）"`
	}
}

type chatRechargeOrderCancelInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	OrderID string `path:"id" doc:"充值订单 id"`
}

type chatRechargeOrderCancelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order chatRechargeOrderDTO `json:"order" doc:"取消后的订单"`
	}
}

func init() {
	registerAPISlice("chat-recharge", registerChatRechargeOperations)
}

func registerChatRechargeOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-recharge-config-get",
		Method:      http.MethodGet,
		Path:        "/api/apps/chat/recharge-config",
		Summary:     "读取 Chat 积分充值配置（管理员）",
		Description: "返回 Chat 积分充值配置：是否启用与收款交易应用 id。商品由 /pay/products（category=chat-points）上架。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.getChatRechargeConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-recharge-config-put",
		Method:      http.MethodPut,
		Path:        "/api/apps/chat/recharge-config",
		Summary:     "保存 Chat 积分充值配置（管理员）",
		Description: "整体保存 Chat 积分充值配置；启用时校验：收款交易应用存在且 active、应用已配置通知回调域（与 Hive 同主机）与回跳域、应用绑定至少一个启用渠道。写入与审计同事务。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.putChatRechargeConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-products-categories",
		Method:      http.MethodGet,
		Path:        "/api/chat/products/categories",
		Summary:     "Chat 充值商品分类列表",
		Description: "chat Bearer。返回当前收款交易应用中 listed 商品的分类列表（含每个分类的商品数）。未启用积分充值返回 503 E_APP_NOT_CONFIGURED。",
		Tags:        []string{"chat", "recharge"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatProductsCategories)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-products-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/products",
		Summary:     "Chat 充值商品列表",
		Description: "chat Bearer。按分类分页返回 listed 商品（category 必填；limit 默认 20 ≤50；offset）。每项含名称/描述/缩略图/价格/可选到账积分/财态二维码池计数（qrPoolCount/qrPoolAvailable：价格 ±0.10 元区间内渠道按金额收款码数）与可支付范围（minPayableCents/maxPayableCents）。category 为 required 查询参数，缺失由 schema 校验返回 422 E_VALIDATION。",
		Tags:        []string{"chat", "recharge"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatProductsList)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分充值下单面：订单归属与 PAY 收银台跳转绑定 chat Bearer 会话，CLI 不得代持站点会话或代替用户付款
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-recharge-order-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/recharge/orders",
		Summary:       "创建 Chat 充值订单",
		Description:   "chat Bearer。请求 {productId, amountCents?, idempotencyKey?, replace?}：按商品创建充值订单并锁定应付金额（价格 ±0.10 元尾数，优先负尾数「幸运红包」）；二维码池可用时直接创建 5 分钟有效期的 PAY 订单（status=pending，返回 checkoutUrl，2 分钟后可被回收）；池耗尽/金额被锁时进入排队（status=queued，无 checkoutUrl）。同账号同幂等键重放返回原单 200；已有充值中订单时未带 replace → 409 E_CONFLICT 且 details.activeOrder 带旧单摘要；replace=true 先取消旧单再新建。商品无二维码池时 amountCents 必填（缺省 400 且 details 带 minPayableCents/maxPayableCents）。未启用返回 503 E_APP_NOT_CONFIGURED；商品不存在 404。",
		Tags:          []string{"chat", "recharge"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatRechargeOrderCreate)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分充值订单面：订单归属绑定 chat Bearer 会话，CLI 不得代持站点会话
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-recharge-order-current",
		Method:      http.MethodGet,
		Path:        "/api/chat/recharge/orders/current",
		Summary:     "Chat 当前充值中订单",
		Description: "chat Bearer。返回当前充值中（queued/pending）订单（含锁定应付金额与收银台链接/回收倒计时）；没有则 order 为空。",
		Tags:        []string{"chat", "recharge"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatRechargeOrderCurrent)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分充值订单面：订单归属绑定 chat Bearer 会话，CLI 不得代持站点会话
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-recharge-orders-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/recharge/orders",
		Summary:     "Chat 最近充值订单列表",
		Description: "chat Bearer。按创建时间倒序返回登录者最近充值订单（含已到账/已取消/已过期；limit 默认 20 ≤50）。",
		Tags:        []string{"chat", "recharge"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatRechargeOrderList)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分充值订单面：取消订单绑定 chat Bearer 会话，CLI 不得代持站点会话
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-recharge-order-cancel",
		Method:      http.MethodPost,
		Path:        "/api/chat/recharge/orders/{id}/cancel",
		Summary:     "取消 Chat 充值中订单",
		Description: "chat Bearer。取消登录者自己的充值中订单：queued 直接置 cancelled；pending 关闭 PAY 订单并立即释放锁定金额（冷却归零），再按队列顺序为队首分配；已到账/已关闭订单 409 E_CONFLICT。",
		Tags:        []string{"chat", "recharge"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.chatRechargeOrderCancel)
}

// ---------------------------------------------------------------------------
// config load / save
// ---------------------------------------------------------------------------

func (a *api) chatLoadRechargeConfig(ctx context.Context) (chatRechargeStored, *apierr.Error) {
	cfg := chatDefaultRechargeStored()
	row, err := a.queries.GetSetting(ctx, chatRechargeSettingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, internalError(a.logger, "read chat recharge config", err)
	}
	if len(row.Value) > 0 {
		var stored chatRechargeStored
		if jerr := json.Unmarshal(row.Value, &stored); jerr != nil {
			a.logger.Error("chat recharge config value is corrupt", "error", jerr)
			return cfg, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "Chat 积分充值配置数据损坏")
		}
		cfg.Enabled = stored.Enabled
		cfg.PayAppID = strings.TrimSpace(stored.PayAppID)
		cfg.UpdatedBy = stored.UpdatedBy
	}
	return cfg, nil
}

func chatRechargeConfigResponse(cfg chatRechargeStored) chatRechargeConfigDTO {
	return chatRechargeConfigDTO{
		Enabled:   cfg.Enabled,
		PayAppID:  cfg.PayAppID,
		UpdatedBy: cfg.UpdatedBy,
	}
}

// hiveOriginBase is the Hive origin used for the recharge PAY webhook URL
// (trimmed, default https://hive.fde2e.com).
func (a *api) hiveOriginBase() string {
	origin := strings.TrimRight(a.hiveOrigin(), "/")
	if origin == "" {
		return chatDefaultHiveOrigin
	}
	return origin
}

func (a *api) payPublicBase() string {
	base := strings.TrimRight(strings.TrimSpace(a.cfg.PayPublicURL), "/")
	if base == "" {
		base = chatDefaultPayPublicURL
	}
	return base
}

func (a *api) getChatRechargeConfig(ctx context.Context, _ *struct{}) (*chatRechargeConfigGetOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	cfg, apiErr := a.chatLoadRechargeConfig(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	return &chatRechargeConfigGetOutput{CacheControl: "no-store", Body: chatRechargeConfigResponse(cfg)}, nil
}

func (a *api) putChatRechargeConfig(ctx context.Context, in *chatRechargeConfigPutInput) (*chatRechargeConfigPutOutput, error) {
	snap, err := requireAdminConsole(ctx)
	if err != nil {
		return nil, err
	}
	if in.Body.Enabled {
		if a.pay == nil {
			return nil, payUnconfigured()
		}
	}
	appID := strings.ToLower(strings.TrimSpace(in.Body.PayAppID))
	if appID != "" && !payUUIDPattern(appID) {
		return nil, chatValidationError("收款交易应用 id 格式无效", "body.payAppId")
	}
	if in.Body.Enabled {
		if appID == "" {
			return nil, chatValidationError("启用积分充值需要选择收款交易应用", "body.payAppId")
		}
		app, appErr := a.pay.GetApp(ctx, appID)
		if appErr != nil {
			if pay.IsCode(appErr, pay.CodeNotFound) {
				return nil, chatValidationError("收款交易应用不存在", "body.payAppId")
			}
			return nil, payMapError(a, "load recharge pay app", appErr)
		}
		if app.Status != pay.AppStatusActive {
			return nil, chatValidationError("收款交易应用必须是启用中（active）状态", "body.payAppId")
		}
		notifyOrigin := ""
		if app.NotificationOrigin != nil {
			notifyOrigin = strings.TrimRight(strings.TrimSpace(*app.NotificationOrigin), "/")
		}
		if notifyOrigin == "" {
			return nil, chatValidationError("收款交易应用未配置「通知回调域」，需设为 Hive 域名（如 "+a.hiveOriginBase()+"）", "body.payAppId")
		}
		if !sameOriginHost(a.hiveOriginBase(), notifyOrigin) {
			return nil, chatValidationError("收款交易应用的「通知回调域」必须与 Hive 同主机（"+a.hiveOriginBase()+"）", "body.payAppId")
		}
		returnOrigin := ""
		if app.ReturnOrigin != nil {
			returnOrigin = strings.TrimRight(strings.TrimSpace(*app.ReturnOrigin), "/")
		}
		if returnOrigin == "" {
			return nil, chatValidationError("收款交易应用未配置「回跳域」（如 https://chat.fde2e.com）", "body.payAppId")
		}
		bindings, bindErr := a.pay.ListAppChannels(ctx, appID)
		if bindErr != nil {
			return nil, payMapError(a, "list recharge app channels", bindErr)
		}
		hasEnabled := false
		for _, binding := range bindings {
			if binding.Enabled {
				hasEnabled = true
				break
			}
		}
		if !hasEnabled {
			return nil, chatValidationError("收款交易应用尚未绑定启用渠道", "body.payAppId")
		}
	}
	next := chatRechargeStored{
		Enabled:   in.Body.Enabled,
		PayAppID:  appID,
		UpdatedBy: snap.Account.Username,
	}
	encoded, encodeErr := encodeJSONValue(next)
	if encodeErr != nil {
		return nil, internalError(a.logger, "encode chat recharge config", encodeErr)
	}
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, upsertErr := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
			Key:   chatRechargeSettingKey,
			Value: encoded,
		}); upsertErr != nil {
			return upsertErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: snap.Account.Username,
			EventType: "chat.recharge.config.update",
			Summary:   audit.Summary("chat.recharge.config.update", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta: map[string]any{
				"enabled":  next.Enabled,
				"payAppId": next.PayAppID,
				"keyId":    chatRechargeSettingKey,
			},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "update chat recharge config", txErr)
	}
	return &chatRechargeConfigPutOutput{CacheControl: "no-store", Body: chatRechargeConfigResponse(next)}, nil
}

// sameOriginHost reports whether two absolute URLs share the same host:port.
func sameOriginHost(a, b string) bool {
	return originHostOf(a) != "" && strings.EqualFold(originHostOf(a), originHostOf(b))
}

func originHostOf(raw string) string {
	// Mirrors the PAY gateway's callback host check (scheme://host[:port]).
	rest := strings.TrimSpace(raw)
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	} else {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.Index(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	return strings.ToLower(rest)
}

// ---------------------------------------------------------------------------
// recharge order DTO / row
// ---------------------------------------------------------------------------

// chatRechargeOrderRow is the canonical projection of one chat_recharge_orders row.
type chatRechargeOrderRow struct {
	ID                   string
	AccountID            string
	ProductID            string
	ProductName          string
	ProductCategory      string
	CreditsCents         int
	PriceCents           int64
	RequestedAmountCents *int64
	PayableCents         *int64
	PayOrderID           *string
	PayAppID             string
	ChannelID            *string
	MerchantOrderNo      *string
	Status               string
	IdempotencyKey       *string
	CreatedAt            time.Time
	ActivatedAt          *time.Time
	ExpiresAt            *time.Time
	CancelledAt          *time.Time
	ClosedReason         *string
	CreditedAt           *time.Time
	CreditedBalanceAfter *int
}

const chatRechargeOrderSelect = `
	SELECT r.id::text, r.account_id::text, r.product_id::text, r.product_name, r.product_category, r.credits_cents, r.price_cents,
	       r.requested_amount_cents, r.payable_cents, r.pay_order_id::text, r.pay_app_id::text, r.channel_id::text,
	       r.merchant_order_no, r.status, r.idempotency_key, r.created_at, r.activated_at, r.expires_at,
	       r.cancelled_at, r.closed_reason, r.credited_at, r.credited_balance_after_cents
	  FROM chat_recharge_orders r`

func scanChatRechargeOrder(row pgx.Row) (chatRechargeOrderRow, error) {
	var out chatRechargeOrderRow
	var reqCents, payable pgtype.Int8
	var payOrderID, channelID, merchantNo, reason pgtype.Text
	var idem pgtype.Text
	var activatedAt, expiresAt, cancelledAt, creditedAt pgtype.Timestamptz
	var balanceAfter pgtype.Int4
	if err := row.Scan(&out.ID, &out.AccountID, &out.ProductID, &out.ProductName, &out.ProductCategory, &out.CreditsCents, &out.PriceCents,
		&reqCents, &payable, &payOrderID, &out.PayAppID, &channelID,
		&merchantNo, &out.Status, &idem, &out.CreatedAt, &activatedAt, &expiresAt,
		&cancelledAt, &reason, &creditedAt, &balanceAfter); err != nil {
		return chatRechargeOrderRow{}, err
	}
	out.RequestedAmountCents = int64PtrFrom(reqCents)
	out.PayableCents = int64PtrFrom(payable)
	out.PayOrderID = textPtrVal(payOrderID)
	out.ChannelID = textPtrVal(channelID)
	out.MerchantOrderNo = textPtrVal(merchantNo)
	out.ClosedReason = textPtrVal(reason)
	out.IdempotencyKey = textPtrVal(idem)
	out.ActivatedAt = tsPtrVal(activatedAt)
	out.ExpiresAt = tsPtrVal(expiresAt)
	out.CancelledAt = tsPtrVal(cancelledAt)
	out.CreditedAt = tsPtrVal(creditedAt)
	if balanceAfter.Valid {
		v := int(balanceAfter.Int32)
		out.CreditedBalanceAfter = &v
	}
	return out, nil
}

func textPtrVal(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func int64PtrFrom(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func tsPtrVal(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func (a *api) chatRechargeOrderDTO(ctx context.Context, row chatRechargeOrderRow) chatRechargeOrderDTO {
	dto := chatRechargeOrderDTO{
		ID: row.ID, ProductID: row.ProductID, ProductName: row.ProductName, ProductCategory: row.ProductCategory,
		CreditsCents: row.CreditsCents, PriceCents: int(row.PriceCents),
		RequestedCents: row.RequestedAmountCents, PayableCents: row.PayableCents,
		Status: row.Status, CreatedAt: row.CreatedAt, ActivatedAt: row.ActivatedAt,
		ExpiresAt: row.ExpiresAt, CancelledAt: row.CancelledAt, ClosedReason: row.ClosedReason, CreditedAt: row.CreditedAt,
	}
	if row.PayOrderID != nil {
		dto.PayOrderID = *row.PayOrderID
	}
	if row.MerchantOrderNo != nil {
		dto.MerchantOrderNo = *row.MerchantOrderNo
	}
	if row.PayableCents != nil && row.RequestedAmountCents != nil {
		tail := *row.PayableCents - *row.RequestedAmountCents
		dto.TailCents = &tail
	}
	if row.ActivatedAt != nil {
		t := row.ActivatedAt.Add(chatRechargeRecycleSec * time.Second)
		dto.RecycleAt = &t
	}
	if row.PayOrderID != nil && a.pay != nil {
		if token, err := a.pay.CheckoutToken(ctx, *row.PayOrderID); err == nil && token != "" {
			if row.Status == rechargeStatusPending || row.Status == rechargeStatusCredited {
				dto.CheckoutURL = a.payPublicBase() + "/checkout/" + token
			}
		}
	}
	return dto
}

// ---------------------------------------------------------------------------
// PAY webhook (raw route)
// ---------------------------------------------------------------------------

func writeRechargeWebhookJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeRechargeWebhookError(w http.ResponseWriter, status int, code, message string) {
	writeRechargeWebhookJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}

func (a *api) chatRechargeWebhookAuditFailed(ctx context.Context, accountID, actor, reason, payOrderID string) {
	event := audit.Event{
		ActorName:  actor,
		EventType:  "chat.recharge.failed",
		TargetKind: "pay_order",
		Summary:    audit.Summary("chat.recharge.failed", reason),
		Severity:   audit.SeverityWarning,
		Result:     audit.ResultFailed,
		Meta:       map[string]any{"reason": reason, "payOrderId": payOrderID},
	}
	if accountID != "" {
		id := accountID
		event.AccountID = &id
		event.TargetKind = "account"
		event.TargetID = &id
	}
	meta := requestMetaFrom(ctx)
	event.IP = meta.IP
	event.UserAgent = meta.UserAgent
	if err := audit.Insert(ctx, a.queries, event); err != nil {
		a.logger.Warn("chat recharge failed audit write failed", "error", err)
	}
}

func (a *api) chatRechargePayWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.pay == nil {
		writeRechargeWebhookError(w, http.StatusServiceUnavailable, "pay_not_configured", "交易服务尚未配置")
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(r.Body, chatRechargeWebhookMax+1))
	if readErr != nil {
		writeRechargeWebhookError(w, http.StatusBadRequest, "invalid_body", "读取请求体失败")
		return
	}
	if len(body) > chatRechargeWebhookMax {
		writeRechargeWebhookError(w, http.StatusRequestEntityTooLarge, "too_large", "请求体过大")
		return
	}
	headers := webhook.HeadersFromValues(r.Header)
	secret, appRowID, secretErr := a.pay.WebhookSigningSecret(ctx, headers.KeyID)
	if secretErr != nil {
		if !pay.IsCode(secretErr, pay.CodeNotFound) {
			a.logger.Error("chat recharge webhook load signing key failed", "error", secretErr)
			writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "签名密钥读取失败")
			return
		}
		writeRechargeWebhookError(w, http.StatusUnauthorized, "invalid_signature", "签名校验失败")
		return
	}
	verified, verifyErr := webhook.Verify(webhook.VerifyInput{Secret: secret, Headers: headers, Body: body},
		webhook.WithVerificationTime(time.Now()))
	if verifyErr != nil {
		writeRechargeWebhookError(w, http.StatusUnauthorized, "invalid_signature", "签名校验失败")
		return
	}
	ev, parseErr := webhook.ParseEvent(body)
	if parseErr != nil {
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "invalid_event", "事件载荷无效")
		return
	}
	if ev.EventID != verified.EventID {
		writeRechargeWebhookError(w, http.StatusBadRequest, "event_mismatch", "事件标识与签名头不一致")
		return
	}
	writeAck := func() {
		ack, ackErr := webhook.NewAck(ev.EventID, verified.DeliveryID)
		if ackErr != nil {
			writeRechargeWebhookError(w, http.StatusInternalServerError, "ack_failed", "ACK 生成失败")
			return
		}
		encoded, encErr := webhook.EncodeAck(ack)
		if encErr != nil {
			writeRechargeWebhookError(w, http.StatusInternalServerError, "ack_failed", "ACK 编码失败")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	}

	row, rowErr := scanChatRechargeOrder(a.pool.QueryRow(ctx,
		chatRechargeOrderSelect+` WHERE r.pay_order_id = $1::uuid`, ev.OrderID))
	if errors.Is(rowErr, pgx.ErrNoRows) {
		// The recharge row is committed before the checkout URL is returned, so
		// an unknown order is normally not ours. Answer retryable (5xx) rather
		// than 404 so a rejected 4xx never marks a still-committing paid order
		// permanently dead on the PAY side.
		a.logger.Warn("chat recharge webhook unknown order", "order_id", ev.OrderID)
		writeRechargeWebhookError(w, http.StatusServiceUnavailable, "order_not_found", "充值订单不存在或尚未就绪")
		return
	}
	if rowErr != nil {
		a.logger.Error("chat recharge webhook load order failed", "error", rowErr)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "读取充值订单失败")
		return
	}
	if row.PayAppID != appRowID {
		writeRechargeWebhookError(w, http.StatusNotFound, "order_not_found", "充值订单不存在")
		return
	}
	if row.MerchantOrderNo == nil || ev.MerchantOrderNo != *row.MerchantOrderNo {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "merchant_order_mismatch", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "order_mismatch", "商户订单号不一致")
		return
	}

	switch ev.EventType {
	case webhook.EventPaymentConfirmed:
		// handled below
	case webhook.EventPaymentDisputed:
		a.chatRechargeDisputed(ctx, row, ev)
		writeAck()
		return
	case webhook.EventRefundUpdated:
		writeAck()
		return
	default:
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "unsupported_event", "不支持的事件类型")
		return
	}

	requested := row.PriceCents
	if row.RequestedAmountCents != nil {
		requested = *row.RequestedAmountCents
	}
	if ev.PaymentStatus != pay.PaymentStatusConfirmed ||
		ev.RequestedAmountCents != requested ||
		ev.PayableAmountCents < row.PriceCents+pay.ProductTailMinSlot ||
		ev.PayableAmountCents > row.PriceCents+pay.ProductTailMaxSlot ||
		row.PayableCents == nil || ev.PayableAmountCents != *row.PayableCents ||
		ev.ReceivedAmountCents < ev.PayableAmountCents {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "amount_mismatch", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "amount_mismatch", "支付金额与充值订单不一致")
		return
	}
	if row.Status == rechargeStatusCredited {
		writeAck()
		return
	}
	if row.Status != rechargeStatusPending {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "state_conflict", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusConflict, "state_conflict", "充值订单状态已变化")
		return
	}

	// Credit transaction: lock the recharge order first, then the per-account
	// magpie-binding advisory lock (same ordering as other balance writes).
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		a.logger.Error("chat recharge webhook begin tx failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	var lockedStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM chat_recharge_orders WHERE id = $1::uuid FOR UPDATE`, row.ID).Scan(&lockedStatus); err != nil {
		a.logger.Error("chat recharge webhook lock order failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if lockedStatus == rechargeStatusCredited {
		writeAck()
		return
	}
	if lockedStatus != rechargeStatusPending {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "state_conflict", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusConflict, "state_conflict", "充值订单状态已变化")
		return
	}
	// Re-verify the authoritative PAY order state inside the lock; FOR UPDATE
	// serializes against a concurrent ReverseOrder flipping it to DISPUTED.
	var payStatus string
	var payReceived pgtype.Int8
	if err := tx.QueryRow(ctx, `SELECT payment_status, received_cents FROM pay_orders WHERE id = $1::uuid AND app_id = $2::uuid FOR UPDATE`,
		derefText(row.PayOrderID), row.PayAppID).Scan(&payStatus, &payReceived); err != nil {
		a.logger.Error("chat recharge webhook load pay order failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if payStatus != pay.PaymentStatusConfirmed || !payReceived.Valid || row.PayableCents == nil || payReceived.Int64 < *row.PayableCents {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "pay_order_state_mismatch", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusConflict, "pay_order_not_confirmed", "PAY 订单未确认或金额不足")
		return
	}
	qtx := a.queries.WithTx(tx)
	if err := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+strings.ToLower(row.AccountID)); err != nil {
		a.logger.Error("chat recharge webhook acquire lock failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	detail, detailErr := qtx.GetMagpieUserKeyDetailByAccount(ctx, row.AccountID)
	if errors.Is(detailErr, pgx.ErrNoRows) {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "binding_missing", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusServiceUnavailable, "binding_missing", "账号尚未绑定积分账户，请登录 Chat 后重试")
		return
	}
	if detailErr != nil {
		a.logger.Error("chat recharge webhook load binding failed", "error", detailErr)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	gateway := &settlementGateway{clients: map[string]*magpie.Client{}}
	rollback := func() {
		_ = tx.Rollback(ctx)
		a.settlementGatewayRollback(ctx, gateway)
	}
	// Pre-operation balance comes from the fresh gateway costLeft when the
	// probe is available (reflecting spend since the last sync), else the
	// cached row; recharge adds credits to that wallet balance.
	state, _, probeErr := a.settlementGatewayProbe(ctx, qtx, detail, gateway)
	if probeErr != nil {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "gateway_sync_failed", derefText(row.PayOrderID))
		status := probeErr.Status()
		if status < 500 {
			status = http.StatusBadGateway
		}
		writeRechargeWebhookError(w, status, "gateway_sync_failed", "积分网关同步失败")
		return
	}
	newBalance := int64(state.balance) + int64(row.CreditsCents)
	if newBalance > magpieMaxBalanceCents {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "balance_limit_exceeded", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "balance_limit_exceeded", "积分余额将超过单账号最大额度")
		return
	}
	if syncErr := a.settlementGatewaySync(ctx, qtx, detail, state, int(newBalance), gateway); syncErr != nil {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "gateway_sync_failed", derefText(row.PayOrderID))
		status := syncErr.Status()
		if status < 500 {
			status = http.StatusBadGateway
		}
		writeRechargeWebhookError(w, status, "gateway_sync_failed", "积分网关同步失败")
		return
	}
	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newBalance),
		AccountID:    row.AccountID,
	}); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook update balance failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	// points_ledger.balance_after_cents records the wallet balance after the
	// credit (= new balance).
	balanceAfter := int(newBalance)
	if _, err := qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             row.AccountID,
		DeltaCents:            int32(row.CreditsCents),
		BalanceAfterCents:     int32(balanceAfter),
		CounterpartyAccountID: nil,
		CounterpartyUsername:  "",
		Reason:                "recharge",
		RefID:                 row.ID,
		Memo:                  "",
	}); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook insert ledger failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	now := queryClockNow(ctx, tx)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if tag, err := tx.Exec(ctx, `
		UPDATE chat_recharge_orders
		   SET status = 'credited', credited_at = $2, credited_balance_after_cents = $3
		 WHERE id = $1::uuid AND status = 'pending'`, row.ID, now, balanceAfter); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook mark credited failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	} else if tag.RowsAffected() != 1 {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "state_conflict", derefText(row.PayOrderID))
		writeRechargeWebhookError(w, http.StatusConflict, "state_conflict", "充值订单状态已变化")
		return
	}
	accountID := row.AccountID
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &accountID,
		ActorName:  "pay-webhook",
		EventType:  "chat.recharge.credited",
		TargetKind: "account",
		TargetID:   &accountID,
		Summary:    audit.Summary("chat.recharge.credited", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"accountId":         accountID,
			"rechargeOrderId":   row.ID,
			"payOrderId":        derefText(row.PayOrderID),
			"productId":         row.ProductID,
			"creditsCents":      row.CreditsCents,
			"priceCents":        int(row.PriceCents),
			"balanceAfterCents": balanceAfter,
		},
	}); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook audit failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		a.settlementGatewayRollback(ctx, gateway)
		a.logger.Error("chat recharge webhook commit failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	committed = true
	// Release the locked amount immediately (no cooldown) and hand it to the
	// queue head if anyone is waiting; push state to WS subscribers.
	if row.PayOrderID != nil {
		if rerr := a.pay.ReleaseOrderSlotsImmediate(ctx, *row.PayOrderID); rerr != nil {
			a.logger.Warn("chat recharge release slot cooldown failed", "error", rerr)
		}
	}
	a.rechargeAfterRelease(ctx, row.ProductID)
	a.logger.Info("chat recharge credited",
		"account_id", accountID, "recharge_order_id", row.ID, "pay_order_id", derefText(row.PayOrderID),
		"credits_cents", row.CreditsCents)
	writeAck()
}

// chatRechargeDisputed records a PAYMENT_DISPUTED notice for an operator to
// follow up. It never revokes credited points automatically (avoid negative
// balances); the audit row is the follow-up fact and the delivery is ACKed.
func (a *api) chatRechargeDisputed(ctx context.Context, row chatRechargeOrderRow, ev webhook.Event) {
	accountID := row.AccountID
	summary := audit.Summary("chat.recharge.disputed", "")
	if err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &accountID,
		ActorName:  "pay-webhook",
		EventType:  "chat.recharge.disputed",
		TargetKind: "account",
		TargetID:   &accountID,
		Summary:    summary,
		Severity:   audit.SeverityWarning,
		Meta: map[string]any{
			"accountId":       accountID,
			"rechargeOrderId": row.ID,
			"payOrderId":      derefText(row.PayOrderID),
			"productId":       row.ProductID,
			"creditsCents":    row.CreditsCents,
			"reason":          ev.EventType,
		},
	}); err != nil {
		a.logger.Warn("chat recharge disputed audit write failed", "error", err)
	}
	a.logger.Warn("chat recharge payment disputed", "recharge_order_id", row.ID, "pay_order_id", derefText(row.PayOrderID))
	a.rechargeNotifyProduct(row.ProductID)
}

// queryClockNow reads the database clock through tx (falls back to app clock
// when the query fails); used so credited_at is consistent with DB time.
func queryClockNow(ctx context.Context, tx pgx.Tx) time.Time {
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}
	}
	return now.UTC()
}

func derefText(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func randomHexToken(n int) string {
	const digits = "0123456789abcdef"
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("httpapi: crypto/rand unavailable: " + err.Error())
	}
	for i := range buf {
		buf[i] = digits[int(buf[i])%len(digits)]
	}
	return string(buf)
}
