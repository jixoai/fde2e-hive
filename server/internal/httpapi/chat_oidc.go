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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const chatOIDCClientID = "chat-web"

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

func (a *api) chatAuthOIDCExchange(ctx context.Context, in *chatAuthOIDCExchangeInput) (*chatAuthOIDCExchangeOutput, error) {
	if a.oidc == nil {
		return nil, notConfiguredError()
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
