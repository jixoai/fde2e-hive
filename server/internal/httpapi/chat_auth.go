// Chat 站点（chat.fde2e.com）登录会话与专属 Magpie Key 获取。
//
// 边界：
//   - chat 前端（静态站）没有 Hive 会话 cookie（跨站），因此通过独立登录接口
//     换取 Bearer 令牌；令牌只作用在 /api/chat/* 路由上。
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
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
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
	parent := ""
	if value, ok := row.ParentAccountID.(string); ok {
		parent = value
	}
	var expires *time.Time
	if row.InitialPasswordExpiresAt.Valid {
		t := row.InitialPasswordExpiresAt.Time
		expires = &t
	}
	return session.Account{
		ID:                       row.AccountID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Kind:                     row.Kind,
		ParentAccountID:          parent,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: expires,
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.AccountCreatedAt.Time,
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
		snap := session.Snapshot{
			SessionID:  row.ID,
			AccountID:  row.AccountID,
			TokenHash:  row.TokenHash,
			ExpiresAt:  row.ExpiresAt.Time,
			CreatedAt:  row.CreatedAt.Time,
			Account:    chatSessionAccount(row),
			AuthSource: session.AuthSourceToken,
		}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), snap)))
	})
}

func (a *api) chatRequireSession(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated,
			"请先登录 Hive 账号").WithAction("请使用 Hive 用户名和密码登录")
	}
	if snap.Account.Status == "banned" {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeAccountBanned,
			"账号已被禁用，请联系管理员")
	}
	if snap.Account.MustChangePassword {
		return session.Snapshot{}, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
			"首次登录须先在 Hive 控制台修改初始密码，之后才能在 chat 使用").
			WithAction("请先登录 hive.fde2e.com 修改初始密码")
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
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Accept, Content-Type, Authorization")
	if allowCredentials {
		h.Set("Access-Control-Allow-Credentials", "true")
	}
	return true
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type chatAuthLoginInput struct {
	Body struct {
		Identifier string `json:"identifier" doc:"Hive 用户名或邮箱"`
		Password   string `json:"password" doc:"Hive 密码"`
	}
}

type chatAccountDTO struct {
	ID          string `json:"id" doc:"账号 id"`
	Username    string `json:"username" doc:"用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
}

type chatAuthLoginOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Token     string         `json:"token" doc:"chat Bearer 令牌（只在本响应出现，请立即保存）"`
		Account   chatAccountDTO `json:"account" doc:"当前登录账号"`
		ExpiresAt time.Time      `json:"expiresAt" doc:"令牌过期时间"`
	}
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
	Concurrency     int        `json:"concurrency,omitempty" doc:"并发上限"`
	MagpieKeyMasked string     `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
	CreatedAt       *time.Time `json:"createdAt,omitempty" doc:"绑定时间"`
}

type chatKeyPublicDTO struct {
	Bound           bool   `json:"bound" doc:"是否已绑定专属 Magpie Key"`
	GroupKey        string `json:"groupKey" doc:"分组标识（未绑定默认 normal）"`
	GroupName       string `json:"groupName,omitempty" doc:"分组名称"`
	BalanceCents    int    `json:"balanceCents" doc:"余额上限（分）"`
	Concurrency     int    `json:"concurrency" doc:"并发上限"`
	MagpieKeyMasked string `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
	BaseURL         string `json:"baseUrl,omitempty" doc:"Magpie 网关地址"`
}

type chatKeyStatusOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatKeyPublicDTO
}

type chatKeyEnsureOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Bound           bool   `json:"bound" doc:"是否已绑定专属 Magpie Key"`
		BaseURL         string `json:"baseUrl,omitempty" doc:"Magpie 网关地址"`
		APIKey          string `json:"apiKey,omitempty" doc:"登录者本人专属 Magpie Key"`
		GroupKey        string `json:"groupKey,omitempty" doc:"分组标识"`
		GroupName       string `json:"groupName,omitempty" doc:"分组名称"`
		BalanceCents    int    `json:"balanceCents" doc:"余额上限（分）"`
		Concurrency     int    `json:"concurrency" doc:"并发上限"`
		MagpieKeyMasked string `json:"magpieKeyMasked,omitempty" doc:"Key 掩码"`
		Created         bool   `json:"created" doc:"本次是否新建了绑定"`
	}
}

type chatRuntimeConfigDTO struct {
	Enabled           bool              `json:"enabled" doc:"是否启用 Hive 托管的 chat 运行时"`
	BaseURL           string            `json:"baseUrl,omitempty" doc:"默认网关地址（由绑定的 Magpie 服务派生）"`
	ShowModelSelector bool              `json:"showModelSelector" doc:"聊天页是否显示模型选择器"`
	Model             string            `json:"model,omitempty" doc:"默认模型（按登录用户分组解析）"`
	Models            []chatModelConfig `json:"models" nullable:"false" doc:"可选模型列表（按登录用户分组解析；空＝网关全量）"`
	SystemPrompt      string            `json:"systemPrompt,omitempty" doc:"附加系统提示词"`
	GroupKey          string            `json:"groupKey" doc:"登录用户的 Magpie 分组标识（未绑定默认 normal）"`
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
		OperationID: "chat-auth-login",
		Method:      http.MethodPost,
		Path:        "/api/chat/auth/login",
		Summary:     "Chat 站点登录（Hive 账号）",
		Description: "验证 Hive 用户名/密码并签发仅可用于 /api/chat/* 的 Bearer 会话令牌；不建立 Hive cookie 会话。",
		Tags:        []string{"chat", "auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 429, 500, 503},
	}, a.chatAuthLogin)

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

func (a *api) chatAuthLogin(ctx context.Context, in *chatAuthLoginInput) (*chatAuthLoginOutput, error) {
	meta := requestMetaFrom(ctx)
	ident, apiErr := parseLoginIdentifier(in.Body.Identifier)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.enforceChatLoginRateLimit(ctx, ident.normalized, meta); apiErr != nil {
		return nil, apiErr
	}
	row, err := a.queries.GetAccountByIdentifier(ctx, sqlcgen.GetAccountByIdentifierParams{
		Username: ident.username,
		Email:    ident.email,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if verifyErr := a.verifyDummyPassword(ctx, in.Body.Password); errors.Is(verifyErr, errPasswordVerifyBusy) {
			return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
		}
		if auditErr := a.auditChatLoginFailure(ctx, nil, ident.normalized, "invalid_credentials", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}
	if err != nil {
		return nil, internalError(a.logger, "chat login load account", err)
	}
	valid, verifyErr := a.verifyPassword(ctx, in.Body.Password, row.PasswordHash)
	if errors.Is(verifyErr, errPasswordVerifyBusy) {
		return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
	}
	if verifyErr != nil {
		a.logger.Error("chat login stored password hash is malformed", "account_id", row.ID)
		valid = false
	}
	if !valid {
		if auditErr := a.auditChatLoginFailure(ctx, &row.ID, ident.normalized, "invalid_credentials", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}
	if row.Status == "banned" {
		if auditErr := a.auditChatLoginFailure(ctx, &row.ID, ident.normalized, "banned", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}
	if row.CredentialExpiresAt.Valid && row.CredentialExpiresAt.Time.Before(time.Now()) {
		if auditErr := a.auditChatLoginFailure(ctx, &row.ID, ident.normalized, "initial_password_expired", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusForbidden, apierr.CodeInitialPasswordExpired,
			"初始密码已过期，请联系管理员重置")
	}
	if row.MustChangePassword {
		return nil, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
			"首次登录须先修改初始密码，之后才能在 chat 使用").
			WithAction("请先登录 hive.fde2e.com 修改初始密码")
	}
	token, mintErr := chatNewToken()
	if mintErr != nil {
		return nil, internalError(a.logger, "chat login mint token", mintErr)
	}
	expiresAt := time.Now().Add(chatSessionTTL)
	metaPin := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if err := q.InsertChatSession(ctx, sqlcgen.InsertChatSessionParams{
			TokenHash: session.HashToken(token),
			AccountID: row.ID,
			Ip:        metaPin.IP,
			UserAgent: metaPin.UserAgent,
			ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &row.ID,
			ActorName: ident.normalized,
			EventType: "chat.login.ok",
			Summary:   audit.Summary("chat.login.ok", ""),
			Severity:  audit.SeverityInfo,
			IP:        metaPin.IP,
			UserAgent: metaPin.UserAgent,
			Meta:      map[string]any{"identifier": ident.normalized, "username": row.Username},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "chat login persist session", txErr)
	}
	out := &chatAuthLoginOutput{CacheControl: "no-store"}
	out.Body.Token = token
	out.Body.ExpiresAt = expiresAt
	out.Body.Account = chatAccountDTO{ID: row.ID, Username: row.Username, DisplayName: row.DisplayName}
	return out, nil
}

func chatNewToken() (string, error) {
	buf := make([]byte, chatTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (a *api) auditChatLoginFailure(ctx context.Context, accountID *string, identifier, reason string, meta requestMeta) *apierr.Error {
	err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID,
		ActorName: identifier,
		EventType: "chat.login.fail",
		Summary:   audit.Summary("chat.login.fail", reason),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"identifier": identifier, "reason": reason, "client": "chat"},
	})
	if err != nil {
		a.logger.Error("chat: audit login failure failed", "error", err)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试")
	}
	return nil
}

func (a *api) enforceChatLoginRateLimit(ctx context.Context, identifier string, meta requestMeta) *apierr.Error {
	count, err := a.queries.CountRecentLoginFailures(ctx, sqlcgen.CountRecentLoginFailuresParams{
		Identifier: identifier,
		Ip:         meta.IP,
	})
	if err != nil {
		return internalError(a.logger, "count recent chat login failures", err)
	}
	if count < loginFailureLimit {
		return nil
	}
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "登录尝试次数过多，请稍后再试").
		WithAction("请稍后再试")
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
	return dto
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
		out.Body.Key.GroupKey = groupKey
	}
	resolvedModel, resolvedModels, resolveErr := chatResolveGroupModels(cfg, groupKey)
	if resolveErr != nil {
		a.logger.Error("chat runtime config group resolution failed; falling back to normal", "error", resolveErr)
		groupKey = magpieDefaultGroupKey
		resolvedModel, resolvedModels, _ = chatResolveGroupModels(cfg, groupKey)
		out.Body.Key.GroupKey = groupKey
	}
	showModelSelector := cfg.ShowModelSelector
	out.Body.Config.Enabled = cfg.Enabled
	out.Body.Config.ShowModelSelector = showModelSelector
	out.Body.Config.Model = resolvedModel
	out.Body.Config.Models = resolvedModels
	out.Body.Config.SystemPrompt = cfg.SystemPrompt
	out.Body.Config.GroupKey = groupKey
	if cfg.Enabled {
		// baseUrl is derived from the effective gateway service (configured
		// magpieServiceId when still enabled, else the default enabled service).
		// Without a usable service the runtime hides itself rather than handing
		// the chat site a dangling gateway address.
		if svc, svcErr := a.chatResolveGatewayServiceFrom(ctx, cfg); svcErr == nil {
			out.Body.Config.BaseURL = svc.BaseURL
		} else {
			out.Body.Config.Enabled = false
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
// creating and persisting it on first use. It is idempotent and serialized per
// account with a transaction-level advisory lock.
func (a *api) chatEnsureUserKey(ctx context.Context, snap session.Snapshot) (string, *apierr.Error) {
	// Fast path: existing binding.
	if row, err := a.queries.GetMagpieUserKeyByAccount(ctx, snap.AccountID); err == nil {
		plain, openErr := a.magpieOpen(row.MagpieKeySecretSealed, magpieUserKeyAAD(row.AccountID, row.ServiceID))
		if openErr != nil {
			return "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
				"已绑定的 Magpie Key 无法解密").WithAction("请联系管理员重新绑定或轮换 Key")
		}
		return plain, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", internalError(a.logger, "chat key lookup", err)
	}

	// Slow path: create the binding under a per-account advisory lock so two
	// tabs racing on first use cannot create two Magpie keys.
	svc, _, svcErr := a.chatResolveGatewayService(ctx)
	if svcErr != nil {
		return "", svcErr
	}
	webKey, openErr := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
	if openErr != nil {
		return "", apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"无法解密 Magpie 服务 Web Key").WithAction("请管理员在 Hive Magpie 管理页更新 Web Key")
	}
	groupRow, groupErr := a.queries.GetMagpieGroup(ctx, magpieDefaultGroupKey)
	if groupErr != nil {
		return "", internalError(a.logger, "chat key load default group", groupErr)
	}
	keyName := chatUserKeyNamePfx + snap.Account.Username
	if len(keyName) > 120 {
		keyName = keyName[:120]
	}

	lockKey := "magpie-binding:" + snap.AccountID
	// Use a DB transaction only to serialize; the external Magpie call happens
	// between BEGIN/COMMIT while holding an advisory lock.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return "", internalError(a.logger, "chat key begin binding lock", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	if err := qtx.AcquireMagpieBindingLock(ctx, lockKey); err != nil {
		return "", internalError(a.logger, "chat key acquire binding lock", err)
	}
	// Re-check after acquiring the lock.
	if row, err := qtx.GetMagpieUserKeyByAccount(ctx, snap.AccountID); err == nil {
		if err := tx.Commit(ctx); err != nil {
			return "", internalError(a.logger, "chat key commit existing", err)
		}
		plain, openErr := a.magpieOpen(row.MagpieKeySecretSealed, magpieUserKeyAAD(row.AccountID, row.ServiceID))
		if openErr != nil {
			return "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
				"已绑定的 Magpie Key 无法解密")
		}
		return plain, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", internalError(a.logger, "chat key recheck", err)
	}
	client := a.magpieClientFor(svc.BaseURL, webKey)
	created, secret, addErr := client.AddCallerKey(ctx, keyName)
	if addErr != nil {
		return "", magpieAdminError(addErr)
	}
	// Remove the freshly created Magpie key on any failure before the binding
	// is committed, so a failed first-use attempt leaves no orphan key behind.
	removeOrphan := func() {
		if removeErr := client.RemoveCallerKey(context.WithoutCancel(ctx), created.ID); removeErr != nil {
			a.logger.Warn("chat key remove orphaned key failed", "error", removeErr)
		}
	}
	if callErr := client.SetConcurrency(ctx, created.ID, int(groupRow.Concurrency)); callErr != nil {
		a.logger.Warn("chat key apply concurrency failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", magpieAdminError(callErr)
	}
	if callErr := client.SetTotalCostLimit(ctx, created.ID, magpieCostDollarsFromCents(groupRow.DefaultBalanceCents)); callErr != nil {
		a.logger.Warn("chat key apply cost limit failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", magpieAdminError(callErr)
	}
	// Sync the key's on/off state with the default balance: Magpie's
	// total-cost cap can still admit a tiny first request below the cap, so
	// off-key is the only reliable zero-balance gate. A positive balance must
	// explicitly land on-key so the key is never left disabled.
	wantOff := groupRow.DefaultBalanceCents <= 0
	if callErr := client.SetKeyOff(ctx, created.ID, wantOff); callErr != nil {
		a.logger.Warn("chat key apply key state failed; removing orphaned key", "error", callErr)
		removeOrphan()
		return "", magpieAdminError(callErr)
	}
	sealed, sealErr := a.magpieSeal(secret, magpieUserKeyAAD(snap.AccountID, svc.ID))
	if sealErr != nil {
		removeOrphan()
		return "", sealErr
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
	}); err != nil {
		removeOrphan()
		return "", internalError(a.logger, "chat key persist binding", err)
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
		return "", internalError(a.logger, "chat key audit binding", err)
	}
	if err := tx.Commit(ctx); err != nil {
		removeOrphan()
		return "", internalError(a.logger, "chat key commit binding", err)
	}
	return secret, nil
}

func (a *api) chatKeyEnsure(ctx context.Context, _ *struct{}) (*chatKeyEnsureOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	_, beforeErr := a.queries.GetMagpieUserKeyByAccount(ctx, snap.AccountID)
	existedBefore := beforeErr == nil
	plain, ensureErr := a.chatEnsureUserKey(ctx, snap)
	if ensureErr != nil {
		return nil, ensureErr
	}
	detail, detailErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, snap.AccountID)
	if detailErr != nil {
		return nil, internalError(a.logger, "chat key load binding detail", detailErr)
	}
	out := &chatKeyEnsureOutput{CacheControl: "no-store"}
	out.Body.Bound = true
	out.Body.BaseURL = detail.BaseUrl
	out.Body.APIKey = plain
	out.Body.GroupKey = detail.GroupKey
	out.Body.GroupName = detail.GroupName
	out.Body.BalanceCents = int(detail.BalanceCents)
	out.Body.Concurrency = int(detail.Concurrency)
	out.Body.MagpieKeyMasked = detail.MagpieKeyMasked
	out.Body.Created = !existedBefore
	return out, nil
}

// chatCORSMiddleware adds allowlisted chat-site CORS headers to every
// /api/chat/ response and answers preflight OPTIONS before the session/huma
// stack. Bearer tokens (not cookies) authenticate chat requests, so
// credentials are not enabled.
func (a *api) chatCORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/chat/") {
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
