// Chat 积分充值（PAY 联动，change feat-chat-points-recharge）：
//
//	GET  /api/apps/chat/recharge-config   管理员读取积分充值配置（启用的交易应用 + 积分包）
//	PUT  /api/apps/chat/recharge-config   管理员整体保存配置（校验应用/回调域/渠道绑定）
//	POST /api/chat/recharge/orders        chat Bearer 创建充值订单（PAY 下单 → 返回收银台链接）
//	POST /api/chat/recharge/pay-webhook   PAY 通知回调（raw 路由；perpay:webhook:v1 验签 → 入账）
//
// 积分语义：chat 的积分即 magpie_user_keys.balance_cents（Magpie total cost 上限，分）。
// 充值流程：用户下单 → PAY 生成订单与收银台链接 → 用户付款 → PAY scheduler 对账确认并
// 以 PAYMENT_CONFIRMED webhook 回调本服务 → 验签后在同一事务内提高 Magpie cost 上限 +
// 写 points_ledger(reason=recharge) + 记审计 + 发 account:<id> 事件。同一充值订单只入账
// 一次（chat_recharge_orders.status credited + points_ledger 唯一索引兜底），重复回调幂等 ACK。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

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
	chatRechargeMaxPacks    = 50
	chatRechargeTitleMaxRun = 80
	chatRechargeOrderTTLSec = 900 // 15 分钟收银台有效期
	chatRechargeWebhookMax  = 64 * 1024
	chatDefaultHiveOrigin   = "https://hive.fde2e.com"
	chatDefaultPayPublicURL = "https://pay.fde2e.com"
	chatRechargeReturnQuery = "recharge=return"
)

var chatRechargePackIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// chatRechargePack is one points pack in the stored configuration.
type chatRechargePack struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	CreditsCents int    `json:"creditsCents"`
	PriceCents   int    `json:"priceCents"`
}

// chatRechargeStored is the JSON document kept in settings.value under
// chatRechargeSettingKey.
type chatRechargeStored struct {
	Enabled   bool               `json:"enabled"`
	PayAppID  string             `json:"payAppId,omitempty"`
	Packs     []chatRechargePack `json:"packs"`
	UpdatedBy string             `json:"updatedBy,omitempty"`
}

func chatDefaultRechargePacks() []chatRechargePack {
	return []chatRechargePack{
		{ID: "p100", Title: "100 积分", CreditsCents: 100, PriceCents: 1000},
		{ID: "p500", Title: "500 积分", CreditsCents: 500, PriceCents: 5000},
		{ID: "p1000", Title: "1000 积分", CreditsCents: 1000, PriceCents: 10000},
	}
}

func chatDefaultRechargeStored() chatRechargeStored {
	return chatRechargeStored{
		Enabled:  false,
		PayAppID: "",
		Packs:    chatDefaultRechargePacks(),
	}
}

// chatRechargePackDTO is the public/admin wire projection of one pack.
type chatRechargePackDTO struct {
	ID           string `json:"id" doc:"积分包 id"`
	Title        string `json:"title" doc:"积分包名称"`
	CreditsCents int    `json:"creditsCents" doc:"到账积分（balanceCents 增量）"`
	PriceCents   int    `json:"priceCents" doc:"售价（人民币分）"`
}

type chatRechargePackInput struct {
	ID           string `json:"id" doc:"积分包 id（2..32 位小写字母/数字/_/-）"`
	Title        string `json:"title" doc:"积分包名称（1..80 字）"`
	CreditsCents int    `json:"creditsCents" doc:"到账积分（1..100000000）"`
	PriceCents   int    `json:"priceCents" doc:"售价（人民币分，1..9999999998）"`
}

// chatRechargeRuntimeDTO is embedded in GET /api/chat/config so the chat site
// can render the top-up packs and whether recharge is available.
type chatRechargeRuntimeDTO struct {
	Enabled bool                  `json:"enabled" doc:"是否启用积分充值"`
	Packs   []chatRechargePackDTO `json:"packs" nullable:"false" doc:"可购买的积分包"`
}

type chatRechargeConfigDTO struct {
	Enabled   bool                  `json:"enabled" doc:"是否启用 Chat 积分充值"`
	PayAppID  string                `json:"payAppId" doc:"收款用交易应用行 id（/pay/apps 详情 URL 中的 id）"`
	Packs     []chatRechargePackDTO `json:"packs" nullable:"false" doc:"积分包列表"`
	UpdatedBy string                `json:"updatedBy,omitempty" doc:"最近一次保存人用户名"`
}

type chatRechargeConfigGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatRechargeConfigDTO
}

type chatRechargeConfigPutInput struct {
	Body struct {
		Enabled  bool                    `json:"enabled" doc:"是否启用 Chat 积分充值"`
		PayAppID string                  `json:"payAppId,omitempty" doc:"收款用交易应用行 id（启用时必填）"`
		Packs    []chatRechargePackInput `json:"packs" doc:"积分包列表（启用时至少 1 个）"`
	}
}

type chatRechargeConfigPutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatRechargeConfigDTO
}

type chatRechargeOrderCreateInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	Body struct {
		PackID         string `json:"packId" doc:"积分包 id"`
		IdempotencyKey string `json:"idempotencyKey,omitempty" doc:"幂等键（1..128）；同一账号同键重复提交返回同一订单"`
	}
}

type chatRechargeOrderDTO struct {
	ID              string     `json:"id" doc:"充值订单 id"`
	PackID          string     `json:"packId" doc:"积分包 id"`
	PackTitle       string     `json:"packTitle" doc:"积分包名称"`
	CreditsCents    int        `json:"creditsCents" doc:"到账积分"`
	PriceCents      int        `json:"priceCents" doc:"应付原价（人民币分；实付含唯一尾数）"`
	PayOrderID      string     `json:"payOrderId" doc:"PAY 订单 id"`
	MerchantOrderNo string     `json:"merchantOrderNo" doc:"PAY 商户订单号"`
	CheckoutURL     string     `json:"checkoutUrl" doc:"PAY 收银台链接（买家打开付款）"`
	Status          string     `json:"status" enum:"pending,credited" doc:"订单状态"`
	ExpiresAt       time.Time  `json:"expiresAt" doc:"收银台/订单过期时间"`
	CreatedAt       time.Time  `json:"createdAt" doc:"创建时间"`
	CreditedAt      *time.Time `json:"creditedAt,omitempty" doc:"到账时间"`
}

type chatRechargeOrderCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order chatRechargeOrderDTO `json:"order" doc:"充值订单"`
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
		Description: "返回 Chat 积分充值配置：是否启用、收款交易应用 id 与积分包列表（积分包定义到账积分 creditsCents 与售价 priceCents）。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.getChatRechargeConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-recharge-config-put",
		Method:      http.MethodPut,
		Path:        "/api/apps/chat/recharge-config",
		Summary:     "保存 Chat 积分充值配置（管理员）",
		Description: "整体保存 Chat 积分充值配置；启用时校验：收款交易应用存在且 active、应用已配置通知回调域（与 Hive 同主机）与回跳域、应用绑定至少一个启用渠道、积分包列表至少 1 个（id 唯一、到账积分 1..100000000、售价 1..9999999998）。写入与审计同事务。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.putChatRechargeConfig)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分充值下单面：订单归属与 PAY 收银台跳转绑定 chat Bearer 会话，CLI 不得代持站点会话或代替用户付款
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-recharge-order-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/recharge/orders",
		Summary:       "创建 Chat 积分充值订单",
		Description:   "chat Bearer。请求 {packId, idempotencyKey?}：按当前积分充值配置为登录者创建 PAY 订单（金额=积分包售价；通知回调 Hive 的 PAY webhook；回跳 chat 站点），返回 {order} 含 checkoutUrl（PAY 收银台链接）与过期时间。同账号 + 同 idempotencyKey 重复提交幂等返回同一订单（200）。未启用/未配置返回 503 E_APP_NOT_CONFIGURED；积分包不存在 400 E_VALIDATION。",
		Tags:          []string{"chat", "recharge"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.chatRechargeOrderCreate)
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
		if stored.Packs != nil {
			cfg.Packs = stored.Packs
		}
	}
	if cfg.Packs == nil {
		cfg.Packs = []chatRechargePack{}
	}
	return cfg, nil
}

func chatRechargePacksDTO(packs []chatRechargePack) []chatRechargePackDTO {
	out := make([]chatRechargePackDTO, 0, len(packs))
	for _, pack := range packs {
		out = append(out, chatRechargePackDTO{
			ID: pack.ID, Title: pack.Title, CreditsCents: pack.CreditsCents, PriceCents: pack.PriceCents,
		})
	}
	return out
}

func chatRechargeConfigResponse(cfg chatRechargeStored) chatRechargeConfigDTO {
	return chatRechargeConfigDTO{
		Enabled:   cfg.Enabled,
		PayAppID:  cfg.PayAppID,
		Packs:     chatRechargePacksDTO(cfg.Packs),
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
	if len(in.Body.Packs) > chatRechargeMaxPacks {
		return nil, chatValidationError("积分包数量过多（上限 50）", "body.packs")
	}
	packs := make([]chatRechargePack, 0, len(in.Body.Packs))
	seen := map[string]bool{}
	for i, item := range in.Body.Packs {
		loc := "body.packs[" + itoa64(int64(i)) + "]"
		id := strings.TrimSpace(item.ID)
		if !chatRechargePackIDPattern.MatchString(id) {
			return nil, chatValidationError("积分包 id 须为 2..32 位小写字母/数字/_/-", loc+".id")
		}
		if seen[id] {
			return nil, chatValidationError("积分包 id 重复："+id, loc+".id")
		}
		seen[id] = true
		title := strings.TrimSpace(item.Title)
		if title == "" || utf8.RuneCountInString(title) > chatRechargeTitleMaxRun || chatContainsControl(title) {
			return nil, chatValidationError("积分包名称须为 1..80 个字符且不含控制字符", loc+".title")
		}
		if item.CreditsCents < 1 || item.CreditsCents > magpieMaxBalanceCents {
			return nil, chatValidationError("到账积分须在 1 到 100000000 之间", loc+".creditsCents")
		}
		if item.PriceCents < 1 || int64(item.PriceCents) > 9_999_999_998 {
			return nil, chatValidationError("售价须在 1 到 9999999998 分之间", loc+".priceCents")
		}
		packs = append(packs, chatRechargePack{
			ID: id, Title: title, CreditsCents: item.CreditsCents, PriceCents: item.PriceCents,
		})
	}
	if in.Body.Enabled {
		if appID == "" {
			return nil, chatValidationError("启用积分充值需要选择收款交易应用", "body.payAppId")
		}
		if len(packs) == 0 {
			return nil, chatValidationError("启用积分充值至少需要 1 个积分包", "body.packs")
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
		Packs:     packs,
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
				"enabled":    next.Enabled,
				"payAppId":   next.PayAppID,
				"packsCount": len(next.Packs),
				"keyId":      chatRechargeSettingKey,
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
// recharge order create
// ---------------------------------------------------------------------------

func chatRechargeOrderDTOFromRow(row chatRechargeOrderRow, checkoutURL string) chatRechargeOrderDTO {
	dto := chatRechargeOrderDTO{
		ID: row.ID, PackID: row.PackID, PackTitle: row.PackTitle,
		CreditsCents: row.CreditsCents, PriceCents: row.PriceCents,
		PayOrderID: row.PayOrderID, MerchantOrderNo: row.MerchantOrderNo,
		CheckoutURL: checkoutURL, Status: row.Status,
		ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, CreditedAt: row.CreditedAt,
	}
	return dto
}

// chatRechargeOrderRow is the joined recharge-order + pay-order view used by
// the create response, idempotent replays and webhook lookups.
type chatRechargeOrderRow struct {
	ID                   string
	AccountID            string
	PackID               string
	PackTitle            string
	CreditsCents         int
	PriceCents           int
	PayOrderID           string
	PayAppID             string
	MerchantOrderNo      string
	Status               string
	IdempotencyKey       *string
	ExpiresAt            time.Time
	CreatedAt            time.Time
	CreditedAt           *time.Time
	CreditedBalanceAfter *int
}

const chatRechargeOrderSelect = `
	SELECT r.id::text, r.account_id::text, r.pack_id, r.pack_title, r.credits_cents, r.price_cents,
	       r.pay_order_id::text, r.pay_app_id::text, r.merchant_order_no, r.status, r.idempotency_key,
	       o.expires_at, r.created_at, r.credited_at, r.credited_balance_after_cents
	  FROM chat_recharge_orders r
	  JOIN pay_orders o ON o.id = r.pay_order_id`

func scanChatRechargeOrder(row pgx.Row) (chatRechargeOrderRow, error) {
	var out chatRechargeOrderRow
	var idem pgtype.Text
	var creditedAt pgtype.Timestamptz
	var balanceAfter pgtype.Int4
	if err := row.Scan(&out.ID, &out.AccountID, &out.PackID, &out.PackTitle, &out.CreditsCents, &out.PriceCents,
		&out.PayOrderID, &out.PayAppID, &out.MerchantOrderNo, &out.Status, &idem,
		&out.ExpiresAt, &out.CreatedAt, &creditedAt, &balanceAfter); err != nil {
		return chatRechargeOrderRow{}, err
	}
	if idem.Valid {
		v := idem.String
		out.IdempotencyKey = &v
	}
	if creditedAt.Valid {
		t := creditedAt.Time
		out.CreditedAt = &t
	}
	if balanceAfter.Valid {
		v := int(balanceAfter.Int32)
		out.CreditedBalanceAfter = &v
	}
	return out, nil
}

func (a *api) chatRechargeOrderDTO(ctx context.Context, row chatRechargeOrderRow, payOrderID string) chatRechargeOrderDTO {
	checkoutURL := ""
	if a.pay != nil {
		if token, err := a.pay.CheckoutToken(ctx, payOrderID); err == nil && token != "" {
			checkoutURL = a.payPublicBase() + "/checkout/" + token
		}
	}
	return chatRechargeOrderDTOFromRow(row, checkoutURL)
}

func (a *api) chatRechargeOrderCreate(ctx context.Context, in *chatRechargeOrderCreateInput) (*chatRechargeOrderCreateOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.chatLoadRechargeConfig(ctx)
	if cfgErr != nil {
		return nil, cfgErr
	}
	if !cfg.Enabled || cfg.PayAppID == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Chat 积分充值尚未启用").
			WithAction("请联系管理员在 FDE2E Chat 应用配置中启用积分充值")
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	packID := strings.TrimSpace(in.Body.PackID)
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)
	if utf8.RuneCountInString(idemKey) > 128 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：幂等键过长（上限 128）").
			WithDetails(apierr.Detail{Message: "幂等键过长", Location: "body.idempotencyKey"})
	}
	// Idempotency resolves before pack lookup: a retry of an already-created
	// order returns that same order even after the pack is renamed, repriced or
	// removed from the current config. A different pack under the same key is a
	// conflict.
	if idemKey != "" {
		existing, err := scanChatRechargeOrder(a.pool.QueryRow(ctx,
			chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid AND r.idempotency_key = $2`, snap.AccountID, idemKey))
		if err == nil {
			if existing.PackID != packID {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "幂等键已用于其它充值订单").
					WithHint("同一 idempotencyKey 只能对应同一积分包")
			}
			out := &chatRechargeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.Order = a.chatRechargeOrderDTO(ctx, existing, existing.PayOrderID)
			return out, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, internalError(a.logger, "chat recharge lookup idempotent order", err)
		}
	}
	var pack *chatRechargePack
	for i := range cfg.Packs {
		if cfg.Packs[i].ID == packID {
			pack = &cfg.Packs[i]
			break
		}
	}
	if pack == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：积分包不存在").
			WithDetails(apierr.Detail{Message: "积分包不存在", Location: "body.packId"})
	}
	app, appErr := a.pay.GetApp(ctx, cfg.PayAppID)
	if appErr != nil {
		if pay.IsCode(appErr, pay.CodeNotFound) {
			return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured, "积分充值的收款交易应用不存在").
				WithAction("请联系管理员在 FDE2E Chat 应用配置中修正收款交易应用")
		}
		return nil, payMapError(a, "chat recharge load pay app", appErr)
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
	if idemKey != "" {
		hashed := "chat-recharge:" + sha256Hex(snap.AccountID+":"+idemKey)
		merchantOrderNo = "chr_" + sha256Hex(snap.AccountID + ":" + idemKey)[:24]
		payIdemKey = &hashed
	}
	productName := "Chat 积分充值：" + pack.Title
	note := "支付后自动到账积分"
	metadata, _ := json.Marshal(map[string]any{"source": "chat-recharge", "packId": pack.ID})
	expiresIn := chatRechargeOrderTTLSec
	actorID := snap.AccountID
	created, replay, createErr := a.pay.CreateOrder(ctx, pay.OrderCreateInput{
		AppRowID:         cfg.PayAppID,
		MerchantOrderNo:  merchantOrderNo,
		IdempotencyKey:   payIdemKey,
		RequestedCents:   int64(pack.PriceCents),
		ProductName:      &productName,
		Note:             &note,
		NotifyURL:        &notifyURL,
		ReturnURL:        &returnURL,
		Metadata:         metadata,
		NotifyFormat:     pay.NotifyFormatWebhook,
		ExpiresInSeconds: &expiresIn,
	}, pay.Actor{AccountID: &actorID, Name: snap.Account.Username})
	if createErr != nil {
		return nil, payMapError(a, "chat recharge create pay order", createErr)
	}
	if replay {
		existing, err := scanChatRechargeOrder(a.pool.QueryRow(ctx,
			chatRechargeOrderSelect+` WHERE r.pay_order_id = $1::uuid`, created.Order.ID))
		if err == nil {
			out := &chatRechargeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.Order = a.chatRechargeOrderDTO(ctx, existing, existing.PayOrderID)
			return out, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, internalError(a.logger, "chat recharge lookup replayed pay order", err)
		}
	}
	now := time.Now().UTC()
	orderID := randomUUIDv4()
	var idemPtr *string
	if idemKey != "" {
		v := idemKey
		idemPtr = &v
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "chat recharge begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	meta := requestMetaFrom(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO chat_recharge_orders (
			id, account_id, pack_id, pack_title, credits_cents, price_cents,
			pay_order_id, pay_app_id, merchant_order_no, status, idempotency_key, created_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::uuid, $8::uuid, $9, 'pending', $10, $11)`,
		orderID, snap.AccountID, pack.ID, pack.Title, pack.CreditsCents, pack.PriceCents,
		created.Order.ID, cfg.PayAppID, created.Order.MerchantOrderNo, idemPtr, now); err != nil {
		if isUniqueViolation(err) && idemKey != "" {
			_ = tx.Rollback(ctx)
			existing, lookupErr := scanChatRechargeOrder(a.pool.QueryRow(ctx,
				chatRechargeOrderSelect+` WHERE r.account_id = $1::uuid AND r.idempotency_key = $2`, snap.AccountID, idemKey))
			if lookupErr == nil {
				out := &chatRechargeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
				out.Body.Order = a.chatRechargeOrderDTO(ctx, existing, existing.PayOrderID)
				return out, nil
			}
			return nil, internalError(a.logger, "chat recharge lookup concurrent idempotent order", lookupErr)
		}
		return nil, internalError(a.logger, "chat recharge insert order", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "chat.recharge.order.created",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("chat.recharge.order.created", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"rechargeOrderId": orderID,
			"payOrderId":      created.Order.ID,
			"packId":          pack.ID,
			"creditsCents":    pack.CreditsCents,
			"priceCents":      pack.PriceCents,
		},
	}); err != nil {
		return nil, internalError(a.logger, "chat recharge order audit", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "chat recharge commit order", err)
	}
	checkoutURL := ""
	if created.CheckoutToken != "" {
		checkoutURL = a.payPublicBase() + "/checkout/" + created.CheckoutToken
	}
	dto := chatRechargeOrderDTO{
		ID: orderID, PackID: pack.ID, PackTitle: pack.Title,
		CreditsCents: pack.CreditsCents, PriceCents: pack.PriceCents,
		PayOrderID: created.Order.ID, MerchantOrderNo: created.Order.MerchantOrderNo,
		CheckoutURL: checkoutURL, Status: "pending",
		ExpiresAt: created.Order.ExpiresAt, CreatedAt: now,
	}
	out := &chatRechargeOrderCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Order = dto
	return out, nil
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
	if ev.MerchantOrderNo != row.MerchantOrderNo {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "merchant_order_mismatch", row.PayOrderID)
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

	if ev.PaymentStatus != pay.PaymentStatusConfirmed ||
		ev.RequestedAmountCents != int64(row.PriceCents) ||
		ev.PayableAmountCents < int64(row.PriceCents) ||
		ev.ReceivedAmountCents < int64(row.PriceCents) {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "amount_mismatch", row.PayOrderID)
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "amount_mismatch", "支付金额与充值订单不一致")
		return
	}
	if row.Status == "credited" {
		writeAck()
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
	if lockedStatus == "credited" {
		writeAck()
		return
	}
	// Re-verify the authoritative PAY order state inside the lock; FOR UPDATE
	// serializes against a concurrent ReverseOrder flipping it to DISPUTED.
	var payStatus string
	var payReceived pgtype.Int8
	if err := tx.QueryRow(ctx, `SELECT payment_status, received_cents FROM pay_orders WHERE id = $1::uuid AND app_id = $2::uuid FOR UPDATE`,
		row.PayOrderID, row.PayAppID).Scan(&payStatus, &payReceived); err != nil {
		a.logger.Error("chat recharge webhook load pay order failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if payStatus != pay.PaymentStatusConfirmed || !payReceived.Valid || payReceived.Int64 < int64(row.PriceCents) {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "pay_order_state_mismatch", row.PayOrderID)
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
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "binding_missing", row.PayOrderID)
		writeRechargeWebhookError(w, http.StatusServiceUnavailable, "binding_missing", "账号尚未绑定积分账户，请登录 Chat 后重试")
		return
	}
	if detailErr != nil {
		a.logger.Error("chat recharge webhook load binding failed", "error", detailErr)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	newCap := int64(detail.BalanceCents) + int64(row.CreditsCents)
	if newCap > magpieMaxBalanceCents {
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "cap_exceeded", row.PayOrderID)
		writeRechargeWebhookError(w, http.StatusUnprocessableEntity, "cap_exceeded", "积分将超过账号上限")
		return
	}
	gateway := &tradeSettlementGateway{clients: map[string]*magpie.Client{}}
	rollback := func() {
		_ = tx.Rollback(ctx)
		a.tradeGatewayRollback(ctx, gateway)
	}
	if syncErr := a.tradeGatewaySync(ctx, qtx, detail, int(newCap), gateway); syncErr != nil {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "gateway_sync_failed", row.PayOrderID)
		status := syncErr.Status()
		if status < 500 {
			status = http.StatusBadGateway
		}
		writeRechargeWebhookError(w, status, "gateway_sync_failed", "积分网关同步失败")
		return
	}
	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newCap),
		AccountID:    row.AccountID,
	}); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook update balance failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if _, err := qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             row.AccountID,
		DeltaCents:            int32(row.CreditsCents),
		BalanceAfterCents:     int32(newCap),
		CounterpartyAccountID: nil,
		CounterpartyUsername:  "",
		Reason:                "recharge",
		RefID:                 row.ID,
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
		 WHERE id = $1::uuid AND status = 'pending'`, row.ID, now, newCap); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook mark credited failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	} else if tag.RowsAffected() != 1 {
		rollback()
		a.chatRechargeWebhookAuditFailed(ctx, row.AccountID, "pay-webhook", "state_conflict", row.PayOrderID)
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
			"payOrderId":        row.PayOrderID,
			"packId":            row.PackID,
			"creditsCents":      row.CreditsCents,
			"priceCents":        row.PriceCents,
			"balanceAfterCents": int(newCap),
		},
	}); err != nil {
		rollback()
		a.logger.Error("chat recharge webhook audit failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	eventData, _ := json.Marshal(map[string]any{
		"type":            "points.recharged",
		"rechargeOrderId": row.ID,
		"payOrderId":      row.PayOrderID,
		"packId":          row.PackID,
		"creditsCents":    row.CreditsCents,
		"balanceCents":    int(newCap),
	})
	env, evErr := tradeInsertEvent(ctx, qtx, "account:"+accountID, accountID, eventData)
	if evErr != nil {
		rollback()
		a.logger.Error("chat recharge webhook insert event failed", "error", evErr)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		a.tradeGatewayRollback(ctx, gateway)
		a.logger.Error("chat recharge webhook commit failed", "error", err)
		writeRechargeWebhookError(w, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
		return
	}
	committed = true
	a.tradeBroadcastEvent(ctx, env)
	a.logger.Info("chat recharge credited",
		"account_id", accountID, "recharge_order_id", row.ID, "pay_order_id", row.PayOrderID,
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
			"payOrderId":      row.PayOrderID,
			"packId":          row.PackID,
			"creditsCents":    row.CreditsCents,
			"reason":          ev.EventType,
		},
	}); err != nil {
		a.logger.Warn("chat recharge disputed audit write failed", "error", err)
	}
	a.logger.Warn("chat recharge payment disputed", "recharge_order_id", row.ID, "pay_order_id", row.PayOrderID)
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
