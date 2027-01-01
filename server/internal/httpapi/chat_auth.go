// Chat 站点（chat.fde2e.com）登录会话与专属 Magpie Key 获取。
//
// 边界：
//   - chat 前端（静态站）没有 Hive 会话 cookie（跨站），因此通过 Hive OIDC
//     （公共客户端 chat-web）授权后以 OIDC access token 调用
//     `/api/chat/auth/oidc/exchange` 换取 chat Bearer；令牌只作用在 /api/chat/* 路由上。
//   - 首次“使用 magpie 服务”时（GET /api/chat/config 或 /api/chat/key/ensure），
//     若该账号尚未绑定，则使用 chat 配置绑定的已启用 Magpie 服务（未配置时回退默认
//     启用服务）创建专属 gateway key，保存加密 secret，并按普通组默认额度写入 total cost
//     上限与 on/off 状态（余额 ≤ 0 为 off-key）。幂等：重复/并发调用只会创建一个 Magpie key。
//   - 返回给登录者的只有其本人专属 key；不暴露共享管理员 key、Web Key 或其他用户 Key。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	chatSessionTTL     = 30 * 24 * time.Hour
	chatBearerPrefix   = "Bearer "
	chatTokenBytes     = 32
	chatUserKeyNamePfx = "hive-"
)

// chatSessionAccount mirrors session.Account from a chat_sessions row.
func chatSessionAccount(row sqlcgen.GetChatSessionByTokenHashRow) session.Account {
	var expires *time.Time
	if row.InitialPasswordExpiresAt.Valid {
		t := row.InitialPasswordExpiresAt.Time
		expires = &t
	}
	return session.Account{
		ID:                       row.AccountID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: expires,
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.AccountCreatedAt.Time,
	}
}

// chatSessionSnapshot builds the session.Snapshot for a chat_sessions row.
// shared by chatAuthMiddleware and the /api/me/attributes chat Bearer fallback.
func chatSessionSnapshot(row sqlcgen.GetChatSessionByTokenHashRow) session.Snapshot {
	return session.Snapshot{
		SessionID:  row.ID,
		AccountID:  row.AccountID,
		TokenHash:  row.TokenHash,
		ExpiresAt:  row.ExpiresAt.Time,
		CreatedAt:  row.CreatedAt.Time,
		Account:    chatSessionAccount(row),
		AuthSource: session.AuthSourceToken,
	}
}

func readChatBearer(r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if raw == "" {
		return "", false
	}
	parts := strings.SplitN(raw, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}

// chatAuthMiddleware resolves an Authorization: Bearer chat session token and
// attaches a session.Snapshot for the handler. Optional: missing/invalid token
// leaves the request anonymous so handlers can choose their own response.
func (a *api) chatAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/chat/") {
			next.ServeHTTP(w, r)
			return
		}
		// The OIDC exchange authenticates with an OIDC access token, never a
		// chat session token; skip the pointless chat_sessions lookup there.
		if r.URL.Path == "/api/chat/auth/oidc/exchange" {
			next.ServeHTTP(w, r)
			return
		}
		// Channel publish is the only chat endpoint whose request body can be
		// 6MiB. Authenticate + apply content-length/inbound caps HERE, before
		// huma buffers the body, so an anonymous or invalid-token caller never
		// allocates the 6MiB body buffer.
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/chat/channel/") {
			handled, r2 := a.chatChannelPublishPrecheck(w, r)
			if handled {
				return
			}
			// Always release the precheck-reserved inbound slot/charge once the
			// request finished, whatever huma did (handler ran, empty-body 400,
			// chunked 413, 415/422, aborted upload, panic). Release is
			// sync.Once-guarded so the handler's own defer is idempotent
			// (P0-N2).
			defer chatChannelPublishBudgetFrom(r2.Context()).Release()
			next.ServeHTTP(w, r2)
			return
		}
		token, ok := readChatBearer(r)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		row, err := a.queries.GetChatSessionByTokenHash(r.Context(), session.HashToken(token))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				next.ServeHTTP(w, r)
				return
			}
			a.logger.Error("chat: resolve chat session failed", "error", err)
			apierr.Write(w, databaseError(err))
			return
		}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), chatSessionSnapshot(row))))
	})
}

// chatChannelPublishPrecheck is the pre-huma gate for POST /api/chat/channel/*:
//   - missing/invalid chat Bearer (unknown token) -> 401 without reading the
//     body at all (huma never buffers up to 6MiB for an anonymous caller);
//   - Content-Length above the frame cap -> 413 without reading the body;
//   - per-account publish rate limit -> 429 before the body is read;
//   - process-wide large-read slot (2) + inbound budget (16MiB) are reserved
//     before huma buffers the body; the charge is handed to the handler (via
//     context) to release after verification/delivery.
//
// It returns (handled=true) when it wrote the response; otherwise r2 carries
// the resolved session and the budget release for the handler.
func (a *api) chatChannelPublishPrecheck(w http.ResponseWriter, r *http.Request) (bool, *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, ok := readChatBearer(r)
	if !ok {
		_ = r.Body.Close()
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated,
			"请先登录 FDE2E 账号").WithAction("请通过 account.fde2e.com 登录授权 Chat"))
		return true, nil
	}
	row, err := a.queries.GetChatSessionByTokenHash(r.Context(), session.HashToken(token))
	if err != nil {
		_ = r.Body.Close()
		if errors.Is(err, pgx.ErrNoRows) {
			apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated,
				"请先登录 FDE2E 账号").WithAction("请通过 account.fde2e.com 登录授权 Chat"))
			return true, nil
		}
		a.logger.Error("chat: resolve chat session failed", "error", err)
		apierr.Write(w, databaseError(err))
		return true, nil
	}
	snap := session.Snapshot{
		SessionID:  row.ID,
		AccountID:  row.AccountID,
		TokenHash:  row.TokenHash,
		ExpiresAt:  row.ExpiresAt.Time,
		CreatedAt:  row.CreatedAt.Time,
		Account:    chatSessionAccount(row),
		AuthSource: session.AuthSourceToken,
	}
	// Reuse the handler's session status checks (banned / mustChangePassword /
	// external app gate) BEFORE reserving budget or letting huma buffer the
	// body, so a gated account cannot make huma read 6MiB only to 403 later
	// (P2-N20).
	gateCtx := withChatGateSurface(withSession(r.Context(), snap), "chat_session", chatOIDCClientID)
	if _, gateErr := a.chatRequireSession(gateCtx); gateErr != nil {
		_ = r.Body.Close()
		apierr.Write(w, gateErr)
		return true, nil
	}
	if r.ContentLength > int64(channelMaxFrameBytes)+4096 {
		_ = r.Body.Close()
		apierr.Write(w, apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeValidation, "频道帧超过大小上限"))
		return true, nil
	}
	if !a.commRateAllowed(snap.AccountID) {
		_ = r.Body.Close()
		apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "发布频率过高，请稍后再试"))
		return true, nil
	}
	if a.commHub == nil {
		return false, r.WithContext(withSession(r.Context(), snap))
	}
	largeSlotBytes := int64(channelMaxFrameBytes) + 4096
	if !a.commHub.acquireInboundLarge(largeSlotBytes) {
		_ = r.Body.Close()
		apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "服务繁忙，请稍后重试"))
		return true, nil
	}
	charge := largeSlotBytes
	if r.ContentLength > 0 && r.ContentLength < charge {
		charge = r.ContentLength
	}
	ok, release := a.commHub.chargeInbound(charge, int64(commInboundWait/time.Millisecond))
	if !ok {
		a.commHub.releaseInboundLarge(largeSlotBytes)
		_ = r.Body.Close()
		apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "服务繁忙，请稍后重试"))
		return true, nil
	}
	budget := &chatChannelPublishBudget{release: func() {
		release()
		a.commHub.releaseInboundLarge(largeSlotBytes)
	}}
	ctx := context.WithValue(withSession(r.Context(), snap), chatChannelPublishBudgetKey{}, budget)
	return false, r.WithContext(ctx)
}

type chatChannelPublishBudgetKey struct{}

type chatChannelPublishBudget struct {
	release func()
	once    sync.Once
}

// Release returns the middleware-reserved inbound charge + large-read slot.
func (b *chatChannelPublishBudget) Release() {
	if b == nil || b.release == nil {
		return
	}
	b.once.Do(b.release)
}

func chatChannelPublishBudgetFrom(ctx context.Context) *chatChannelPublishBudget {
	if v, ok := ctx.Value(chatChannelPublishBudgetKey{}).(*chatChannelPublishBudget); ok {
		return v
	}
	return nil
}

func (a *api) chatRequireSession(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated,
			"请先登录 FDE2E 账号").WithAction("请通过 account.fde2e.com 登录授权 Chat")
	}
	if snap.Account.Status == "banned" {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeAccountBanned,
			"账号已被禁用，请联系管理员")
	}
	if snap.Account.MustChangePassword {
		return session.Snapshot{}, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
			"首次登录须先在 FDE2E 账号中心修改初始密码，之后才能在 chat 使用").
			WithAction("请先登录 account.fde2e.com 修改初始密码")
	}
	if snap.Account.Realm != "internal" {
		// The WS hello path swaps the audit entry surface by attaching a
		// chatGateSurface to the context before calling chatRequireSession.
		via, clientID := "chat_session", chatOIDCClientID
		if surface, ok := ctx.Value(chatGateSurfaceKey{}).(chatGateSurface); ok {
			via, clientID = surface.via, surface.clientID
		}
		if gateErr := a.chatExternalAppGate(ctx, snap.AccountID, snap.Account.Username, snap.Account.Realm, via, clientID); gateErr != nil {
			return session.Snapshot{}, gateErr
		}
	}
	return snap, nil
}

// ---------------------------------------------------------------------------
// CORS helpers shared by the raw chat endpoints
// ---------------------------------------------------------------------------

func (a *api) chatCORSOrigin(origin string) (string, bool) {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return "", false
	}
	for _, allowed := range a.chatOrigins() {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(allowed), "/"), origin) {
			return origin, true
		}
	}
	return "", false
}

func (a *api) setChatCORS(w http.ResponseWriter, r *http.Request, allowCredentials bool) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	w.Header().Add("Vary", "Origin")
	allowed, ok := a.chatCORSOrigin(origin)
	if !ok {
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", allowed)
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Accept, Content-Type, Authorization, Last-Event-Id")
	if allowCredentials {
		h.Set("Access-Control-Allow-Credentials", "true")
	}
	return true
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type chatAccountDTO struct {
	ID          string `json:"id" doc:"账号 id"`
	Username    string `json:"username" doc:"用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
}

type chatAuthMeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Account chatAccountDTO `json:"account" doc:"当前登录账号"`
	}
}

type chatAuthLogoutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已退出"`
	}
}

type chatKeyStatusDTO struct {
	// Bound is true after the first Magpie service use created/attached the
	// user's own gateway key.
	Bound           bool       `json:"bound" doc:"是否已绑定专属 Magpie Key"`
	BaseURL         string     `json:"baseUrl,omitempty" doc:"Magpie 网关地址（用于 chat 直连）"`
	APIKey          string     `json:"apiKey,omitempty" doc:"登录者本人专属 Magpie Key（仅 /api/chat/key/ensure 返回）"`
	GroupKey        string     `json:"groupKey,omitempty" doc:"分组标识"`
	GroupName       string     `json:"groupName,omitempty" doc:"分组名称"`
	BalanceCents    int        `json:"balanceCents,omitempty" doc:"余额上限（分；Magpie total cost 上限）"`
	UsedCents       int        `json:"usedCents" doc:"已用积分（分；同步自 Magpie used.cost）"`
	RemainingCents  *int       `json:"remainingCents" nullable:"true" doc:"剩余积分（分；上限−已用；null＝未知/无限）"`
	UsageSyncedAt   *time.Time `json:"usageSyncedAt" nullable:"true" doc:"用量缓存最近同步时间（尚未同步为 null）"`
	Concurrency     int        `json:"concurrency,omitempty" doc:"并发上限"`
	MagpieKeyMasked string     `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
	CreatedAt       *time.Time `json:"createdAt,omitempty" doc:"绑定时间"`
}

type chatKeyPublicDTO struct {
	Bound           bool       `json:"bound" doc:"是否已绑定专属 Magpie Key"`
	GroupKey        string     `json:"groupKey" doc:"分组标识（未绑定默认 normal）"`
	GroupName       string     `json:"groupName,omitempty" doc:"分组名称"`
	BalanceCents    int        `json:"balanceCents" doc:"积分上限（分；即 Magpie total cost 上限，不等于剩余）"`
	UsedCents       int        `json:"usedCents" doc:"已用积分（分；同步自 Magpie used.cost）"`
	RemainingCents  *int       `json:"remainingCents" nullable:"true" doc:"剩余积分（分；上限−已用；null＝未知/无限）"`
	UsageSyncedAt   *time.Time `json:"usageSyncedAt" nullable:"true" doc:"用量缓存最近同步时间（尚未同步为 null）"`
	Concurrency     int        `json:"concurrency" doc:"并发上限"`
	MagpieKeyMasked string     `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
	BaseURL         string     `json:"baseUrl,omitempty" doc:"Magpie 网关地址"`
}

type chatKeyStatusOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatKeyPublicDTO
}

type chatKeyEnsureOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Bound           bool       `json:"bound" doc:"是否已绑定专属 Magpie Key"`
		BaseURL         string     `json:"baseUrl,omitempty" doc:"Magpie 网关地址"`
		APIKey          string     `json:"apiKey,omitempty" doc:"登录者本人专属 Magpie Key"`
		GroupKey        string     `json:"groupKey,omitempty" doc:"分组标识"`
		GroupName       string     `json:"groupName,omitempty" doc:"分组名称"`
		BalanceCents    int        `json:"balanceCents" doc:"积分上限（分；即 Magpie total cost 上限，不等于剩余）"`
		UsedCents       int        `json:"usedCents" doc:"已用积分（分；同步自 Magpie used.cost）"`
		RemainingCents  *int       `json:"remainingCents" nullable:"true" doc:"剩余积分（分；上限−已用；null＝未知/无限）"`
		UsageSyncedAt   *time.Time `json:"usageSyncedAt" nullable:"true" doc:"用量缓存最近同步时间（尚未同步为 null）"`
		Concurrency     int        `json:"concurrency" doc:"并发上限"`
		MagpieKeyMasked string     `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
		Created         bool       `json:"created" doc:"本次是否新建了绑定"`
	}
}

type chatRuntimeConfigDTO struct {
	Enabled           bool                   `json:"enabled" doc:"是否启用 Hive 托管的 chat 运行时"`
	BaseURL           string                 `json:"baseUrl,omitempty" doc:"默认网关地址（由绑定的 Magpie 服务派生）"`
	ShowModelSelector bool                   `json:"showModelSelector" doc:"聊天页是否显示模型选择器"`
	Model             string                 `json:"model,omitempty" doc:"默认模型（按登录用户分组解析）"`
	Models            []chatModelConfig      `json:"models" nullable:"false" doc:"可选模型列表（按登录用户分组解析；空＝网关全量）"`
	SystemPrompt      string                 `json:"systemPrompt,omitempty" doc:"附加系统提示词"`
	GroupKey          string                 `json:"groupKey" doc:"登录用户的 Magpie 分组标识（未绑定默认 normal）"`
	Recharge          chatRechargeRuntimeDTO `json:"recharge" doc:"Chat 积分充值是否启用（商品来自 /api/chat/products）"`
}

type chatConfigInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
}

type chatConfigOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Config  chatRuntimeConfigDTO `json:"config" doc:"运行时配置（不含任何共享 Key）"`
		Key     chatKeyPublicDTO     `json:"key" doc:"登录者的专属 Magpie Key 状态"`
		Account chatAccountDTO       `json:"account" doc:"当前登录账号"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerChatAuthOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-auth-oidc-exchange",
		Method:      http.MethodPost,
		Path:        "/api/chat/auth/oidc/exchange",
		Summary:     "Chat 站点用 OIDC access token 换取 chat Bearer 会话",
		Description: "请求头 Authorization: Bearer <OIDC opaque access_token>（公共客户端 chat-web 签发）；校验 token 归属 chat-web、未撤销未过期、scope 含 openid、账号 active 非 banned 且无需强改密后，签发 30 天 chat_sessions Bearer（仅可用于 /api/chat/*）；响应 `{token, account:{id,username,displayName}, expiresAt}`。失败统一 401，不泄露具体原因。",
		Tags:        []string{"chat", "auth"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 429, 500, 503},
	}, a.chatAuthOIDCExchange)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-auth-me",
		Method:      http.MethodGet,
		Path:        "/api/chat/auth/me",
		Summary:     "Chat 当前登录账号",
		Description: "用 Bearer chat 令牌返回当前登录账号信息。",
		Tags:        []string{"chat", "auth"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatAuthMe)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-auth-logout",
		Method:      http.MethodPost,
		Path:        "/api/chat/auth/logout",
		Summary:     "Chat 退出登录",
		Description: "吊销当前 chat Bearer 会话令牌；幂等。",
		Tags:        []string{"chat", "auth"},
		Middlewares: noStore,
		Errors:      []int{401, 500, 503},
	}, a.chatAuthLogout)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-runtime-config",
		Method:      http.MethodGet,
		Path:        "/api/chat/config",
		Summary:     "Chat 运行时配置（登录者）",
		Description: "返回 chat 运行时配置（绑定 Magpie 服务派生的 baseUrl、模型选择器开关、模型与提示词）与当前登录者的专属 Key 状态（仅掩码）；无可用 Magpie 服务时 enabled=false。Key 明文由 POST /api/chat/key/ensure 在首次使用时绑定并返回。",
		Tags:        []string{"chat"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 502, 503},
	}, a.chatRuntimeConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-key-ensure",
		Method:      http.MethodPost,
		Path:        "/api/chat/key/ensure",
		Summary:     "获取/首次创建登录者的专属 Magpie Key",
		Description: "若当前登录者尚未绑定 Magpie Key，则以 chat 配置绑定的已启用 Magpie 服务（未配置时回退默认启用服务）创建专属 Key 并保存加密凭据，同步并发、total cost 上限与 on/off 状态；幂等。响应返回该登录者本人的唯一 Key 明文（仅此接口）。",
		Tags:        []string{"chat"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 409, 500, 502, 503},
	}, a.chatKeyEnsure)
}

// ---------------------------------------------------------------------------
// chat auth handlers
// ---------------------------------------------------------------------------

func chatNewToken() (string, error) {
	buf := make([]byte, chatTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (a *api) chatAuthMe(ctx context.Context, _ *struct{}) (*chatAuthMeOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &chatAuthMeOutput{CacheControl: "no-store"}
	out.Body.Account = chatAccountDTO{
		ID:          snap.AccountID,
		Username:    snap.Account.Username,
		DisplayName: snap.Account.DisplayName,
	}
	return out, nil
}

func (a *api) chatAuthLogout(ctx context.Context, _ *struct{}) (*chatAuthLogoutOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if _, err := a.queries.RevokeChatSessionByTokenHash(ctx, snap.TokenHash); err != nil {
		return nil, internalError(a.logger, "chat logout revoke", err)
	}
	out := &chatAuthLogoutOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

// ---------------------------------------------------------------------------
// runtime config + key ensure
// ---------------------------------------------------------------------------

func magpieBindingPublic(row sqlcgen.GetMagpieUserKeyDetailByAccountRow) chatKeyPublicDTO {
	dto := chatKeyPublicDTO{
		Bound:           true,
		GroupKey:        row.GroupKey,
		GroupName:       row.GroupName,
		BalanceCents:    int(row.BalanceCents),
		Concurrency:     int(row.Concurrency),
		MagpieKeyMasked: row.MagpieKeyMasked,
		BaseURL:         row.BaseUrl,
	}
	fillChatKeyUsage(&dto, row.UsedCents, row.RemainingCents, row.UsageSyncedAt)
	return dto
}

// fillChatKeyUsage copies the cached usage columns onto the chat key DTO.
// remainingCents is nil when Magpie reports no total limit (unknown/unlimited).
func fillChatKeyUsage(dto *chatKeyPublicDTO, usedCents int32, remaining *int32, syncedAt pgtype.Timestamptz) {
	dto.UsedCents = int(usedCents)
	if remaining != nil {
		v := int(*remaining)
		dto.RemainingCents = &v
	}
	if syncedAt.Valid {
		t := syncedAt.Time
		dto.UsageSyncedAt = &t
	}
}

// unboundChatKeyPublicDTO returns the key view for an account without a
// Magpie binding: used=0, remaining=0 (spec: unbound users report 0/0) and no
// usageSyncedAt.
func unboundChatKeyPublicDTO(groupKey string) chatKeyPublicDTO {
	zero := 0
	return chatKeyPublicDTO{
		Bound:          false,
		GroupKey:       groupKey,
		BalanceCents:   0,
		UsedCents:      0,
		RemainingCents: &zero,
	}
}

func (a *api) chatRuntimeConfig(ctx context.Context, _ *chatConfigInput) (*chatConfigOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, _, cfgErr := a.chatLoadStored(ctx)
	if cfgErr != nil {
		return nil, cfgErr
	}
	out := &chatConfigOutput{CacheControl: "no-store"}
	// Resolve the logged-in user's group: bound Magpie key's group_key, else
	// normal. The runtime config's model/models are resolved along the group
	// inheritance chain (normal <- vip <- svip).
	groupKey := magpieDefaultGroupKey
	if detail, detailErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, snap.AccountID); detailErr == nil {
		groupKey = strings.TrimSpace(detail.GroupKey)
		if groupKey == "" {
			groupKey = magpieDefaultGroupKey
		}
		out.Body.Key = magpieBindingPublic(detail)
	} else if !errors.Is(detailErr, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "chat config load key", detailErr)
	} else {
		out.Body.Key = unboundChatKeyPublicDTO(groupKey)
	}
	resolvedModel, resolvedModels, resolveErr := chatResolveGroupModels(cfg, groupKey)
	if resolveErr != nil {
		// A stored group override that fails resolution did not come from a
		// validated PUT: fail closed instead of silently serving normal's model
		// list to a vip/svip user.
		a.logger.Error("chat runtime config group resolution failed", "error", resolveErr, "group_key", groupKey)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "Chat 应用配置数据损坏")
	}
	// Keep the key's groupKey consistent with the effective resolution group
	// (trim/fallback above), so config.groupKey and key.groupKey never
	// disagree on abnormal data.
	out.Body.Key.GroupKey = groupKey
	showModelSelector := cfg.ShowModelSelector
	out.Body.Config.Enabled = cfg.Enabled
	out.Body.Config.ShowModelSelector = showModelSelector
	out.Body.Config.Model = resolvedModel
	out.Body.Config.Models = resolvedModels
	out.Body.Config.SystemPrompt = cfg.SystemPrompt
	out.Body.Config.GroupKey = groupKey
	rechargeCfg, rechargeErr := a.chatLoadRechargeConfig(ctx)
	if rechargeErr != nil {
		return nil, rechargeErr
	}
	out.Body.Config.Recharge = chatRechargeRuntimeDTO{
		Enabled: rechargeCfg.Enabled && rechargeCfg.PayAppID != "",
	}
	if cfg.Enabled {
		// baseUrl is derived from the effective gateway service (configured
		// magpieServiceId when still enabled, else the default enabled service).
		// Without a usable service the runtime hides itself rather than handing
		// the chat site a dangling gateway address.
		if svc, svcErr := a.chatResolveGatewayServiceFrom(ctx, cfg); svcErr == nil {
			out.Body.Config.BaseURL = svc.BaseURL
			// A bound key still stored on the previously bound service is
			// migrated by the next /api/chat/key/ensure; until then both
			// config.baseUrl and key.baseUrl MUST name the effective service so
			// a client never sends one service's key to another address. When
			// chat is disabled or has no usable service the stored binding
			// keeps its own (old) baseUrl as a degraded read.
			if out.Body.Key.Bound {
				out.Body.Key.BaseURL = svc.BaseURL
			}
		} else if svcErr.Code == apierr.CodeAppNotConfigured {
			out.Body.Config.Enabled = false
		} else {
			// Internal/DB failures must not silently disable the runtime.
			return nil, svcErr
		}
	}
	out.Body.Account = chatAccountDTO{
		ID:          snap.AccountID,
		Username:    snap.Account.Username,
		DisplayName: snap.Account.DisplayName,
	}
	return out, nil
}

// chatEnsureUserKey returns the logged-in account's own Magpie gateway key,
// creating and persisting it on first use and migrating it when the admin has
// rebound chat to another Magpie service. It is idempotent and serialized per
// account with a transaction-level advisory lock; the effective service is
// re-resolved INSIDE the lock so a concurrent admin rebind (config PUT) can
// never make this request migrate a binding back onto a stale service.
func (a *api) chatEnsureUserKey(ctx context.Context, snap session.Snapshot) (string, bool, string, *apierr.Error) {
	lockKey := "magpie-binding:" + snap.AccountID
	// Use a DB transaction only to serialize; the external Magpie call happens
	// between BEGIN/COMMIT while holding an advisory lock shared with the
	// admin binding/grant write paths.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return "", false, "", internalError(a.logger, "chat key begin binding lock", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	if err := qtx.AcquireMagpieBindingLock(ctx, lockKey); err != nil {
		return "", false, "", internalError(a.logger, "chat key acquire binding lock", err)
	}

	// Re-resolve the effective gateway service under the lock: a previous
	// lock holder may have migrated the binding to the current service while we
	// waited, or the admin may have changed the chat binding.
	svc, _, svcErr := a.chatResolveGatewayServiceWith(ctx, qtx)
	row, rowErr := qtx.GetMagpieUserKeyByAccount(ctx, snap.AccountID)
	if rowErr != nil && !errors.Is(rowErr, pgx.ErrNoRows) {
		return "", false, "", internalError(a.logger, "chat key lookup", rowErr)
	}
	if svcErr != nil {
		// Keep an already-bound account usable when chat runtime config has no
		// usable gateway service (disabled/absent): return the stored binding
		// as-is; first-use binding still fails closed because there is nothing
		// to bind against. Internal/DB failures (including a corrupt config
		// document) are not business degradations and must propagate, matching
		// GET /api/chat/config.
		if rowErr == nil && svcErr.Code == apierr.CodeAppNotConfigured {
			storedBaseURL := ""
			if storedSvc, storedErr := qtx.GetMagpieServiceByID(ctx, row.ServiceID); storedErr == nil {
				storedBaseURL = storedSvc.BaseUrl
			}
			if err := tx.Commit(ctx); err != nil {
				return "", false, "", internalError(a.logger, "chat key commit existing", err)
			}
			plain, openErr := a.magpieOpen(row.MagpieKeySecretSealed, magpieUserKeyAAD(row.AccountID, row.ServiceID))
			if openErr != nil {
				return "", false, "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
					"已绑定的 Magpie Key 无法解密").WithAction("请联系管理员重新绑定或轮换 Key")
			}
			return plain, false, storedBaseURL, nil
		}
		return "", false, "", svcErr
	}

	webKey, openErr := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
	if openErr != nil {
		return "", false, "", apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"无法解密 Magpie 服务 Web Key").WithAction("请管理员在 Hive Magpie 管理页更新 Web Key")
	}

	baseURL := svc.BaseURL
	if rowErr == nil {
		if row.ServiceID == svc.ID {
			if err := tx.Commit(ctx); err != nil {
				return "", false, "", internalError(a.logger, "chat key commit existing", err)
			}
			plain, openErr := a.magpieOpen(row.MagpieKeySecretSealed, magpieUserKeyAAD(row.AccountID, row.ServiceID))
			if openErr != nil {
				return "", false, "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
					"已绑定的 Magpie Key 无法解密")
			}
			return plain, false, baseURL, nil
		}
		secret, created, rebindErr := a.chatRebindUserKey(ctx, tx, qtx, snap, row, svc, webKey)
		if rebindErr != nil {
			return "", false, "", rebindErr
		}
		return secret, created, svc.BaseURL, nil
	}

	groupRow, groupErr := qtx.GetMagpieGroup(ctx, magpieDefaultGroupKey)
	if groupErr != nil {
		return "", false, "", internalError(a.logger, "chat key load default group", groupErr)
	}
	keyName := chatUserKeyNamePfx + snap.Account.Username
	if len(keyName) > 120 {
		keyName = keyName[:120]
	}
	client := a.magpieClientFor(svc.BaseURL, webKey)
	created, secret, addErr := client.AddCallerKey(ctx, keyName)
	if addErr != nil {
		return "", false, "", magpieAdminError(addErr)
	}
	// Remove the freshly created Magpie key on any failure before the binding
	// is committed, so a failed first-use attempt leaves no orphan key behind.
	removeOrphan := func() {
		// Bound the cleanup call: it runs while the binding lock and tx
		// connection are held, so an unreachable gateway must not stall them.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if removeErr := client.RemoveCallerKey(cleanupCtx, created.ID); removeErr != nil {
			a.logger.Warn("chat key remove orphaned key failed", "error", removeErr)
		}
	}
	if _, callErr := client.SetConcurrency(ctx, created.ID, int(groupRow.Concurrency)); callErr != nil {
		a.logger.Warn("chat key apply concurrency failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, "", magpieAdminError(callErr)
	}
	if _, callErr := client.SetTotalCostLimit(ctx, created.ID, magpieCostDollarsFromCents(groupRow.DefaultBalanceCents)); callErr != nil {
		a.logger.Warn("chat key apply cost limit failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, "", magpieAdminError(callErr)
	}
	// Sync the key's on/off state with the default balance: Magpie's
	// total-cost cap can still admit a tiny first request below the cap, so
	// off-key is the only reliable zero-balance gate. A positive balance must
	// explicitly land on-key so the key is never left disabled.
	wantOff := groupRow.DefaultBalanceCents <= 0
	if _, callErr := client.SetKeyOff(ctx, created.ID, wantOff); callErr != nil {
		a.logger.Warn("chat key apply key state failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, "", magpieAdminError(callErr)
	}
	// Let the user's key read its own Magpie quota endpoints (quotas-key).
	// Failure follows the same orphan cleanup path: a key that cannot see its
	// quotas is not a valid binding.
	if _, callErr := client.SetQuotas(ctx, created.ID, true); callErr != nil {
		a.logger.Warn("chat key enable quotas failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, "", magpieAdminError(callErr)
	}
	sealed, sealErr := a.magpieSeal(secret, magpieUserKeyAAD(snap.AccountID, svc.ID))
	if sealErr != nil {
		removeOrphan()
		return "", false, "", sealErr
	}
	if _, err := qtx.InsertMagpieUserKey(ctx, sqlcgen.InsertMagpieUserKeyParams{
		AccountID:             snap.AccountID,
		ServiceID:             svc.ID,
		MagpieKeyID:           created.ID,
		MagpieKeyName:         created.Name,
		MagpieKeyMasked:       created.Masked,
		MagpieKeySecretSealed: sealed,
		GroupKey:              magpieDefaultGroupKey,
		BalanceCents:          groupRow.DefaultBalanceCents,
		QuotasEnabled:         true,
		UsedCents:             0,
		RemainingCents:        groupRow.DefaultBalanceCents,
	}); err != nil {
		removeOrphan()
		return "", false, "", internalError(a.logger, "chat key persist binding", err)
	}
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "magpie.binding.create",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("magpie.binding.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"accountId":       snap.AccountID,
			"username":        snap.Account.Username,
			"serviceId":       svc.ID,
			"serviceSlug":     svc.Slug,
			"magpieKeyId":     created.ID,
			"magpieKeyMasked": created.Masked,
			"groupKey":        magpieDefaultGroupKey,
			"balanceCents":    groupRow.DefaultBalanceCents,
			"keyOff":          groupRow.DefaultBalanceCents <= 0,
		},
	}); err != nil {
		removeOrphan()
		return "", false, "", internalError(a.logger, "chat key audit binding", err)
	}
	if err := tx.Commit(ctx); err != nil {
		removeOrphan()
		return "", false, "", internalError(a.logger, "chat key commit binding", err)
	}
	return secret, true, svc.BaseURL, nil
}

// chatRebindUserKey migrates an existing per-user key binding onto the
// effective Magpie service after the admin rebinds chat. The old gateway key
// is removed best-effort after the new binding commits; the new key carries
// the binding's current group concurrency, balance cap and on/off state
// (preferring the old key's real gateway Off flag when readable).
func (a *api) chatRebindUserKey(ctx context.Context, tx pgx.Tx, qtx *sqlcgen.Queries, snap session.Snapshot, row sqlcgen.GetMagpieUserKeyByAccountRow, svc chatGatewayService, webKey string) (string, bool, *apierr.Error) {
	groupKey := strings.TrimSpace(row.GroupKey)
	if groupKey == "" {
		groupKey = magpieDefaultGroupKey
	}
	groupRow, groupErr := qtx.GetMagpieGroup(ctx, groupKey)
	if errors.Is(groupErr, pgx.ErrNoRows) {
		groupKey = magpieDefaultGroupKey
		groupRow, groupErr = qtx.GetMagpieGroup(ctx, magpieDefaultGroupKey)
	}
	if groupErr != nil {
		return "", false, internalError(a.logger, "chat key load group for rebind", groupErr)
	}
	keyName := strings.TrimSpace(row.MagpieKeyName)
	if keyName == "" {
		keyName = chatUserKeyNamePfx + snap.Account.Username
	}
	if len(keyName) > 120 {
		keyName = keyName[:120]
	}
	// Prefer the old gateway key's real off state so an operator who manually
	// disabled the key does not get it silently re-enabled by a rebind. Fall
	// back to the stored balance derivation when the old service is unreachable.
	wantOff := row.BalanceCents <= 0
	if oldSvc, err := qtx.GetMagpieServiceByID(ctx, row.ServiceID); err == nil {
		if oldWebKey, openErr := a.magpieOpen(oldSvc.WebKeySealed, magpieServiceWebKeyAAD(oldSvc.ID)); openErr == nil {
			// Bound the legacy off-state probe: this runs while the per-account
			// binding lock and the transaction connection are held, so a slow or
			// unreachable old gateway must not stall the rebind for 25s.
			probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			oldClient := a.magpieClientFor(oldSvc.BaseUrl, oldWebKey)
			actualOff, ok := magpieKeyOffState(probeCtx, oldClient, row.MagpieKeyID)
			cancel()
			if ok {
				wantOff = actualOff
			}
		}
	}
	client := a.magpieClientFor(svc.BaseURL, webKey)
	created, secret, addErr := client.AddCallerKey(ctx, keyName)
	if addErr != nil {
		return "", false, magpieAdminError(addErr)
	}
	removeOrphan := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if removeErr := client.RemoveCallerKey(cleanupCtx, created.ID); removeErr != nil {
			a.logger.Warn("chat key remove orphaned rebind key failed", "error", removeErr)
		}
	}
	if _, callErr := client.SetConcurrency(ctx, created.ID, int(groupRow.Concurrency)); callErr != nil {
		a.logger.Warn("chat key rebind apply concurrency failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, magpieAdminError(callErr)
	}
	if _, callErr := client.SetTotalCostLimit(ctx, created.ID, magpieCostDollarsFromCents(row.BalanceCents)); callErr != nil {
		a.logger.Warn("chat key rebind apply cost limit failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, magpieAdminError(callErr)
	}
	if _, callErr := client.SetKeyOff(ctx, created.ID, wantOff); callErr != nil {
		a.logger.Warn("chat key rebind apply key state failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, magpieAdminError(callErr)
	}
	if _, callErr := client.SetQuotas(ctx, created.ID, true); callErr != nil {
		a.logger.Warn("chat key rebind enable quotas failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", false, magpieAdminError(callErr)
	}
	sealed, sealErr := a.magpieSeal(secret, magpieUserKeyAAD(snap.AccountID, svc.ID))
	if sealErr != nil {
		removeOrphan()
		return "", false, sealErr
	}
	if _, err := qtx.UpdateMagpieUserKeyService(ctx, sqlcgen.UpdateMagpieUserKeyServiceParams{
		ServiceID:             svc.ID,
		MagpieKeyID:           created.ID,
		MagpieKeyName:         created.Name,
		MagpieKeyMasked:       created.Masked,
		MagpieKeySecretSealed: sealed,
		AccountID:             snap.AccountID,
	}); err != nil {
		removeOrphan()
		return "", false, internalError(a.logger, "chat key persist rebind", err)
	}
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "magpie.binding.rebind",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("magpie.binding.rebind", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"accountId":       snap.AccountID,
			"username":        snap.Account.Username,
			"fromServiceId":   row.ServiceID,
			"fromMagpieKeyId": row.MagpieKeyID,
			"toServiceId":     svc.ID,
			"serviceSlug":     svc.Slug,
			"magpieKeyId":     created.ID,
			"magpieKeyMasked": created.Masked,
			"groupKey":        groupKey,
			"balanceCents":    row.BalanceCents,
			"keyOff":          wantOff,
		},
	}); err != nil {
		removeOrphan()
		return "", false, internalError(a.logger, "chat key audit rebind", err)
	}
	if err := tx.Commit(ctx); err != nil {
		removeOrphan()
		return "", false, internalError(a.logger, "chat key commit rebind", err)
	}
	a.chatRemoveOldServiceKey(ctx, snap, row.ServiceID, row.MagpieKeyID)
	return secret, true, nil
}

// chatRemoveOldServiceKey deletes the previous gateway key after a successful
// rebind. Failure leaves an orphan key on the old service but never fails the
// user's request; the new binding is already committed.
func (a *api) chatRemoveOldServiceKey(ctx context.Context, snap session.Snapshot, oldServiceID, oldKeyID string) {
	oldSvc, err := a.queries.GetMagpieServiceByID(ctx, oldServiceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		a.logger.Warn("chat key rebind load old service failed", "error", err)
		return
	}
	oldWebKey, openErr := a.magpieOpen(oldSvc.WebKeySealed, magpieServiceWebKeyAAD(oldSvc.ID))
	if openErr != nil {
		a.logger.Warn("chat key rebind open old service web key failed", "error", openErr)
		return
	}
	oldClient := a.magpieClientFor(oldSvc.BaseUrl, oldWebKey)
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if removeErr := oldClient.RemoveCallerKey(cleanupCtx, oldKeyID); removeErr != nil {
		a.logger.Warn("chat key rebind remove old gateway key failed",
			"account_id", snap.AccountID, "service_id", oldServiceID, "error", removeErr)
	}
}

func (a *api) chatKeyEnsure(ctx context.Context, _ *struct{}) (*chatKeyEnsureOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	plain, created, effectiveBaseURL, ensureErr := a.chatEnsureUserKey(ctx, snap)
	if ensureErr != nil {
		return nil, ensureErr
	}
	detail, detailErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, snap.AccountID)
	if detailErr != nil {
		return nil, internalError(a.logger, "chat key load binding detail", detailErr)
	}
	out := &chatKeyEnsureOutput{CacheControl: "no-store"}
	out.Body.Bound = true
	// Report the baseUrl of the gateway service resolved (and bound) under the
	// per-account lock rather than re-deriving it from the row after commit.
	out.Body.BaseURL = effectiveBaseURL
	if out.Body.BaseURL == "" {
		out.Body.BaseURL = detail.BaseUrl
	}
	out.Body.APIKey = plain
	out.Body.GroupKey = detail.GroupKey
	out.Body.GroupName = detail.GroupName
	out.Body.BalanceCents = int(detail.BalanceCents)
	out.Body.Concurrency = int(detail.Concurrency)
	out.Body.MagpieKeyMasked = detail.MagpieKeyMasked
	out.Body.Created = created
	out.Body.UsedCents = int(detail.UsedCents)
	if detail.RemainingCents != nil {
		v := int(*detail.RemainingCents)
		out.Body.RemainingCents = &v
	}
	if detail.UsageSyncedAt.Valid {
		t := detail.UsageSyncedAt.Time
		out.Body.UsageSyncedAt = &t
	}
	return out, nil
}

// chatCORSMiddleware adds allowlisted chat-site CORS headers to every
// /api/chat/ response and answers preflight OPTIONS before the session/huma
// stack. Bearer tokens (not cookies) authenticate chat requests, so
// credentials are not enabled.
func (a *api) chatCORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The public runtime config is not a huma operation: its own raw
		// handlers (chatPublicConfig / chatPublicConfigPreflight) already write
		// the exact GET/OPTIONS CORS headers. Skipping it here keeps the OPTIONS
		// route reachable instead of being answered by the generic 204 below.
		if r.URL.Path == "/api/chat/public-config" {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/chat/") && !oidcCORSPath(r.URL.Path) &&
			!isAccountAttributesPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		a.setChatCORS(w, r, false)
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// oidcCORSPath reports whether path is one of the OIDC protocol endpoints the
// public browser client chat-web calls cross-origin. The response CORS headers
// (chat origins only) are added the same way as /api/chat/; OPTIONS preflight
// is answered 204 even when the OIDC provider is not configured.
func oidcCORSPath(path string) bool {
	switch path {
	case "/oauth/token", "/oauth/userinfo", "/oauth/revoke", "/.well-known/openid-configuration":
		return true
	}
	return false
}
