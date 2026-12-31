// Chat 站点（chat.fde2e.com）经 Hive OIDC 公共客户端 chat-web 换取 chat Bearer 会话。
//
// 流程：浏览器完成 OIDC 授权码 + PKCE S256 后拿到 opaque access_token，随即以
// Authorization: Bearer <OIDC access token> 调用本接口；服务端解密 opaque token、
// 校验 oidc_access_tokens 行归属 chat-web/未撤销/未过期/scope 含 openid 且账号
// active/非 banned/非 mustChangePassword，成功后签发 30 天 chat_sessions Bearer。
// 失败统一 401（不泄露具体原因），审计 chat.login.fail 记录 reason。
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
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

const chatOIDCClientID = "chat-web"

// chatGateSurfaceKey carries the audit entry surface (via/clientId) used by
// chatRequireSession when the external app gate denies access. Defined here so
// the WS hello path and the REST session path share the gate and audit shape.
type chatGateSurfaceKey struct{}

type chatGateSurface struct {
	via      string
	clientID string
}

func withChatGateSurface(ctx context.Context, via, clientID string) context.Context {
	return context.WithValue(ctx, chatGateSurfaceKey{}, chatGateSurface{via: via, clientID: clientID})
}

type chatAuthOIDCExchangeInput struct {
	Authorization string `header:"Authorization" doc:"Bearer <OIDC opaque access_token>（chat-web 公共客户端签发）"`
	// Body is optional: the chat client posts an empty JSON object.
	Body *struct{} `json:"body,omitempty"`
}

type chatAuthOIDCExchangeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Token     string         `json:"token" doc:"chat Bearer 令牌（只在本响应出现，请立即保存）"`
		Account   chatAccountDTO `json:"account" doc:"当前登录账号"`
		ExpiresAt time.Time      `json:"expiresAt" doc:"令牌过期时间"`
	}
}

func chatOIDCInvalidTokenError() *apierr.Error {
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "登录凭证无效或已过期").
		WithAction("请重新通过 Hive 登录")
}

// enforceChatExchangeRateLimit bounds anonymous OIDC exchange calls per client
// IP. Each failed exchange writes a chat.login.fail audit row, so without a
// budget a random-Bearer loop is a DB write amplifier; the 429 is keyed on IP
// only and reveals nothing about accounts.
func (a *api) enforceChatExchangeRateLimit(ctx context.Context) error {
	meta := requestMetaFrom(ctx)
	key := "unknown"
	if meta.IP != nil && *meta.IP != "" {
		key = *meta.IP
	}
	allowed, wait := a.chatExchangeLimiter.allow(key)
	if allowed {
		return nil
	}
	seconds := int(wait.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	limitErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "登录请求过于频繁").
		WithAction("请稍后再试或重新通过 Hive 登录")
	return huma.ErrorWithHeaders(limitErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

func (a *api) chatOIDCAuditFailure(ctx context.Context, accountID *string, actorName, reason string) *apierr.Error {
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID,
		ActorName: actorName,
		EventType: "chat.login.fail",
		Summary:   audit.Summary("chat.login.fail", reason),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"via": "oidc", "clientId": chatOIDCClientID, "reason": reason},
	}); err != nil {
		a.logger.Error("chat: audit login failure failed", "error", err)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试")
	}
	return chatOIDCInvalidTokenError()
}

// chatExternalAppGate enforces Chat app status for external accounts at OIDC
// exchange: public_off stop service (readable 403 + failed audit), beta list
// membership, or public_on with an active app authorization / capability.
// via/clientId record the entry surface in the chat.login.fail audit meta
// ("oidc"/"chat-web" for the OIDC exchange; "chat_ws"/"chat-ws" for WebSocket
// hello; "chat_session"/"chat-web" for REST chat sessions).
func (a *api) chatExternalAppGate(ctx context.Context, accountID, username, realm, via, clientID string) *apierr.Error {
	app, err := a.queries.GetApplicationByKey(ctx, "chat")
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return internalError(a.logger, "chat exchange load app", err)
	}
	meta := requestMetaFrom(ctx)
	deny := func(code apierr.Code, message, reason string, status int) *apierr.Error {
		_ = audit.Insert(ctx, a.queries, audit.Event{
			AccountID: &accountID, ActorName: username, EventType: "chat.login.fail",
			Summary: audit.Summary("chat.login.fail", reason), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
			TargetKind: "application", TargetID: &app.Key,
			Meta: map[string]any{"via": via, "clientId": clientID, "appKey": "chat", "reason": reason, "realm": realm},
		})
		return apierr.New(status, code, message).WithAction("请联系管理员或稍后再试")
	}
	switch app.Status {
	case "public_off":
		return deny(apierr.CodeForbidden, "Chat 已停止服务，当前无法登录", "chat_app_stopped", http.StatusForbidden)
	case "internal_only":
		return deny(apierr.CodeForbidden, "Chat 未对当前账号开放", "chat_app_internal_only", http.StatusForbidden)
	case "beta":
		inList, lerr := a.queries.IsSubjectInAppBetaList(ctx, sqlcgen.IsSubjectInAppBetaListParams{AppKey: "chat", AccountID: accountID})
		if lerr != nil {
			return internalError(a.logger, "chat beta list check", lerr)
		}
		if !inList {
			return deny(apierr.CodeForbidden, "Chat 仅对名单内客户开放", "chat_not_in_beta_list", http.StatusForbidden)
		}
	case "public_on":
		// public_on external users need an active app authorization OR a granted
		// chat capability (capability rule). Migration backfilled app_authorizations.
		hasAuth, herr := a.queries.HasActiveAppAuthorization(ctx, sqlcgen.HasActiveAppAuthorizationParams{AppKey: "chat", AccountID: accountID})
		if herr != nil {
			return internalError(a.logger, "chat app authorization check", herr)
		}
		if !hasAuth {
			held, capErr := a.effectiveCapabilities(ctx, session.Snapshot{AccountID: accountID, Account: session.Account{ID: accountID, Realm: realm, Username: username}})
			if capErr != nil {
				return capErr
			}
			granted := false
			for _, slug := range app.AllowedCapabilities {
				if held[slug] {
					granted = true
					break
				}
			}
			if !granted {
				return deny(apierr.CodeForbidden, "Chat 未开通当前账号的访问授权", "chat_not_authorized", http.StatusForbidden)
			}
		}
	}
	return nil
}

func (a *api) chatAuthOIDCExchange(ctx context.Context, in *chatAuthOIDCExchangeInput) (*chatAuthOIDCExchangeOutput, error) {
	if a.oidc == nil {
		return nil, notConfiguredError()
	}
	if apiErr := a.enforceChatExchangeRateLimit(ctx); apiErr != nil {
		return nil, apiErr
	}
	raw := strings.TrimSpace(in.Authorization)
	if raw == "" {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	parts := strings.SplitN(raw, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	accessToken := strings.TrimSpace(parts[1])

	decrypted, err := a.oidc.Crypto().Decrypt(accessToken)
	if err != nil {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	idParts := strings.SplitN(decrypted, ":", 2)
	if len(idParts) != 2 || idParts[0] == "" || idParts[1] == "" {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	tokenID, subject := idParts[0], idParts[1]
	// A decrypted payload whose id is not a UUID can never match an access
	// token row and would otherwise turn the ::uuid cast into a 5xx; reject it
	// as an invalid token so the contract's uniform 401 holds.
	if !isValidUUID(tokenID) || !isValidUUID(subject) {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}

	row, err := a.queries.GetOIDCAccessTokenByID(ctx, tokenID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	if err != nil {
		return nil, internalError(a.logger, "chat oidc exchange load access token", err)
	}
	if row.AccountID != subject {
		return nil, a.chatOIDCAuditFailure(ctx, nil, chatOIDCClientID, "invalid_token")
	}
	if row.RevokedAt.Valid {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "revoked")
	}
	if !row.ExpiresAt.Valid || !row.ExpiresAt.Time.After(time.Now()) {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "expired")
	}
	if row.ClientID != chatOIDCClientID {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "client_mismatch")
	}
	if a.oidc != nil && row.Issuer != a.oidc.Issuer() {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "issuer_mismatch")
	}
	// Disabling the public chat-web client is an admin security switch: it
	// must also stop exchanging live access tokens for new chat sessions, not
	// only new authorize/token calls.
	clientRow, clientErr := a.queries.GetOIDCClientByClientID(ctx, chatOIDCClientID)
	if errors.Is(clientErr, pgx.ErrNoRows) {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "client_disabled")
	}
	if clientErr != nil {
		return nil, internalError(a.logger, "chat oidc exchange load client", clientErr)
	}
	if clientRow.Disabled {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "client_disabled")
	}
	hasOpenID := false
	for _, scope := range row.Scopes {
		if scope == "openid" {
			hasOpenID = true
			break
		}
	}
	if !hasOpenID {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "invalid_scope")
	}

	account, err := a.queries.GetAccountByID(ctx, row.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		id := row.AccountID
		return nil, a.chatOIDCAuditFailure(ctx, &id, chatOIDCClientID, "account_inactive")
	}
	if err != nil {
		return nil, internalError(a.logger, "chat oidc exchange load account", err)
	}
	if account.Status != "active" {
		id := account.ID
		return nil, a.chatOIDCAuditFailure(ctx, &id, account.Username, "account_inactive")
	}
	if account.MustChangePassword {
		id := account.ID
		return nil, a.chatOIDCAuditFailure(ctx, &id, account.Username, "password_change_required")
	}
	// Chat product app stop-service/beta gate for external accounts: public_off
	// or beta-not-in-list rejects exchange with a readable reason + failed audit.
	if account.Realm != "internal" {
		if appGateErr := a.chatExternalAppGate(ctx, account.ID, account.Username, account.Realm, "oidc", chatOIDCClientID); appGateErr != nil {
			return nil, appGateErr
		}
	}

	token, mintErr := chatNewToken()
	if mintErr != nil {
		return nil, internalError(a.logger, "chat oidc exchange mint token", mintErr)
	}
	expiresAt := time.Now().Add(chatSessionTTL)
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if err := q.InsertChatSession(ctx, sqlcgen.InsertChatSessionParams{
			TokenHash: session.HashToken(token),
			AccountID: account.ID,
			Ip:        meta.IP,
			UserAgent: meta.UserAgent,
			ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &account.ID,
			ActorName: account.Username,
			EventType: "chat.login.ok",
			Summary:   audit.Summary("chat.login.ok", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta: map[string]any{
				"via":      "oidc",
				"clientId": chatOIDCClientID,
				"issuer":   "accounts",
				"username": account.Username,
			},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "chat oidc exchange persist session", txErr)
	}
	out := &chatAuthOIDCExchangeOutput{CacheControl: "no-store"}
	out.Body.Token = token
	out.Body.ExpiresAt = expiresAt
	out.Body.Account = chatAccountDTO{ID: account.ID, Username: account.Username, DisplayName: account.DisplayName}
	return out, nil
}
