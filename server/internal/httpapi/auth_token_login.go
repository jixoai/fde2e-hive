// Token quick-login: exchange an AI employee API token for a browser session
// on the host the request arrived at (hive or accounts).
//
// Contract (spec token-browser-login):
//   - anonymous POST /api/auth/token/exchange {token}, no-store, rate limited
//     per IP and per token prefix bucket;
//   - only a live, unrevoked, unexpired api_token whose owner is an internal,
//     active, actor_kind=agent account is accepted (human/external/banned/
//     revoked/expired -> uniform 401 E_INVALID_CREDENTIALS + token.login.fail);
//   - the session audience is decided by the request Host (never crosses
//     audiences), expires no later than the token, records origin_token_id;
//   - no hive_accounts mount, no /authorize consent;
//   - token-login sessions are re-checked against the token on every request
//     and stay scope-capped; they are exempt from the mustChangePassword gate.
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

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type tokenExchangeInput struct {
	Body struct {
		Token string `json:"token" minLength:"1" maxLength:"512" doc:"AI 员工 API 令牌（只出现在请求体中，不写入 URL/日志/审计）"`
	}
}

type tokenExchangeOutput struct {
	CacheControl string   `header:"Cache-Control" doc:"no-store"`
	SetCookies   []string `header:"Set-Cookie" doc:"host-only 会话 Cookie（audience 由请求 Host 决定）；不写多账户挂载"`
	Body         loginResponse
}

func init() { registerAPISlice("auth-token-login", registerAuthTokenLogin) }

func registerAuthTokenLogin(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 令牌快速登录是浏览器入口（?token= 只在 SPA 剥离后经 POST body 交换 host-only 会话 cookie），CLI 凭据交换走 hive auth login 与 Bearer 令牌
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-token-exchange",
		Method:      http.MethodPost,
		Path:        "/api/auth/token/exchange",
		Summary:     "以 AI 员工 API 令牌换取浏览器会话（令牌快速登录）",
		Description: "匿名端点（no-store，按 IP 与令牌前缀限流）：仅接受有效未吊销未过期、属主为 internal active AI 员工（actor_kind=agent）的 api_tokens；成功签发 host-only 浏览器会话，受众由请求 Host 决定（account.fde2e.com→accounts，hive.fde2e.com→hive，绝不跨受众），会话到期不晚于令牌到期并记录 origin_token_id；不写多账户挂载、不走 /authorize consent；令牌会话豁免首登强改密门且按令牌 scopes 逐请求封顶。失败统一 401 E_INVALID_CREDENTIALS 并写 token.login.fail。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 422, 429, 500, 503},
	}, a.tokenExchange)
}

// tokenExchangeLimiter initializes and returns the per-IP / per-token-prefix
// budget for the anonymous exchange endpoint.
func (a *api) tokenExchangeLimiterFor() *oidcRateLimiter {
	if a.tokenLoginLimiter == nil {
		// 30 requests/min, burst 10 per bucket (same shape as sso exchange).
		a.tokenLoginLimiter = newOIDCRateLimiter(30, 10)
	}
	return a.tokenLoginLimiter
}

func (a *api) tokenExchange(ctx context.Context, in *tokenExchangeInput) (*tokenExchangeOutput, error) {
	meta := requestMetaFrom(ctx)
	raw := strings.TrimSpace(in.Body.Token)
	host := meta.Host
	audience := audienceForHost(host)

	// Rate limit: per source IP and per token display prefix bucket (so one
	// IP cannot brute force a single token fast, and a token cannot be tried
	// from many IPs without each IP bucket counting). The prefix is not secret
	// material (it is already returned in list responses) and never logged.
	limiter := a.tokenExchangeLimiterFor()
	ipKey := "token-login:ip:" + ipKeyValue(meta)
	if allowed, wait := limiter.allow(ipKey); !allowed {
		return nil, a.tokenExchangeRateLimited(ctx, host, audience, wait)
	}
	if raw != "" {
		prefix := raw
		if len(prefix) > tokenPrefixLength {
			prefix = prefix[:tokenPrefixLength]
		}
		if allowed, wait := limiter.allow("token-login:tok:" + hashSecret(prefix)); !allowed {
			return nil, a.tokenExchangeRateLimited(ctx, host, audience, wait)
		}
	}

	// Malformed candidates fail uniformly, with a failure audit and no lookup.
	if raw == "" || len(raw) > maxTokenCredentialLength {
		return nil, a.tokenLoginFailure(ctx, nil, nil, "malformed", host, audience)
	}

	candidate, err := a.queries.GetTokenLoginCandidate(ctx, hashSecret(raw))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.tokenLoginFailure(ctx, nil, nil, "token_not_found", host, audience)
	}
	if err != nil {
		return nil, internalError(a.logger, "load token login candidate", err)
	}

	accountID := candidate.AccountID
	// Distinguish failure reasons for the audit only; every response is one
	// uniform 401 (no existence/state oracle).
	reason := ""
	switch {
	case candidate.RevokedAt.Valid:
		reason = "token_not_found"
	case candidate.ExpiresAt.Valid && !candidate.ExpiresAt.Time.After(time.Now()):
		reason = "token_expired"
	case candidate.AttachmentInactive:
		reason = "token_attachment_off"
	case candidate.Status != "active":
		reason = "token_banned"
	case candidate.Realm != "internal" || candidate.ActorKind != "agent":
		reason = "token_owner_invalid"
	}
	if reason != "" {
		// AccountID is attached only when the token exists and belongs to a
		// real account; it is the audit subject, never echoed to the caller.
		return nil, a.tokenLoginFailure(ctx, &accountID, &candidate.ID, reason, host, audience)
	}

	prepared, prepErr := a.sessions.Prepare()
	if prepErr != nil {
		return nil, internalError(a.logger, "mint token-login session", prepErr)
	}
	// Session expiry: never later than the token expiry.
	expiresAt := prepared.ExpiresAt
	if candidate.ExpiresAt.Valid && candidate.ExpiresAt.Time.Before(expiresAt) {
		expiresAt = candidate.ExpiresAt.Time
	}
	loginPrepared := prepared
	loginPrepared.ExpiresAt = expiresAt

	tx, txErr := a.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(a.logger, "begin token login transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	if _, insertErr := qtx.InsertSession(ctx, session.InsertParamsForTokenLogin(loginPrepared, accountID, meta.IP, meta.UserAgent, audience, candidate.ID)); insertErr != nil {
		return nil, internalError(a.logger, "insert token-login session", insertErr)
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &accountID,
		ActorName:  candidate.Username,
		EventType:  "token.login",
		Summary:    audit.Summary("token.login", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "account",
		TargetID:   &accountID,
		Meta: map[string]any{
			"accountId":   accountID,
			"tokenId":     candidate.ID,
			"audience":    audience,
			"host":        host,
			"issuedVia":   candidate.IssuedVia,
			"tokenPrefix": candidate.Prefix,
		},
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing token login", "error", auditErr, "account_id", accountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit token login transaction", commitErr)
	}

	// Best-effort last_used_at touch (same as resolveToken).
	if _, touchErr := a.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1::text::uuid`, candidate.ID); touchErr != nil {
		a.logger.Warn("touch token last_used_at failed", "token_id", candidate.ID, "error", touchErr)
	}

	acct := session.Account{
		ID:                       accountID,
		Username:                 candidate.Username,
		DisplayName:              candidate.DisplayName,
		Realm:                    candidate.Realm,
		ActorKind:                candidate.ActorKind,
		Role:                     candidate.Role,
		Status:                   candidate.Status,
		MustChangePassword:       false, // token sessions are exempt from the forced change gate
		InitialPasswordExpiresAt: timePtr(candidate.InitialPasswordExpiresAt),
		CreatedVia:               candidate.CreatedVia,
		CreatedAt:                candidate.AccountCreatedAt.Time,
	}
	return &tokenExchangeOutput{
		CacheControl: "no-store",
		SetCookies:   []string{a.sessions.Cookie(prepared.Token, expiresAt)},
		Body: loginResponse{
			Account:            accountDTO(acct),
			MustChangePassword: false,
		},
	}, nil
}

// ipKeyValue renders the client IP bucket key (nil IP -> "unknown").
func ipKeyValue(meta requestMeta) string {
	if meta.IP == nil || *meta.IP == "" {
		return "unknown"
	}
	return *meta.IP
}

func (a *api) tokenExchangeRateLimited(ctx context.Context, host, audience string, wait time.Duration) error {
	meta := requestMetaFrom(ctx)
	_ = audit.Insert(ctx, a.queries, audit.Event{
		EventType: "token.login.fail", ActorName: "token", Summary: audit.Summary("token.login.fail", "rate_limited"),
		Severity: audit.SeverityWarning, IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		Meta: map[string]any{"reason": "rate_limited", "host": host, "audience": audience},
	})
	seconds := int(wait.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "尝试过于频繁，请稍后再试").
		WithHint("请稍等片刻再打开登录链接")
	return huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

// tokenLoginFailure writes token.login.fail (no token plaintext/hash) and
// returns the uniform 401.
func (a *api) tokenLoginFailure(ctx context.Context, accountID, tokenID *string, reason, host, audience string) *apierr.Error {
	meta := requestMetaFrom(ctx)
	fields := map[string]any{"reason": reason, "host": host, "audience": audience}
	if accountID != nil {
		fields["accountId"] = *accountID
	}
	if tokenID != nil {
		fields["tokenId"] = *tokenID
	}
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID, ActorName: "token", EventType: "token.login.fail",
		Summary: audit.Summary("token.login.fail", reason), Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		Meta: fields,
	})
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "登录链接已失效或已过期").
		WithAction("请向受托方重新生成登录链接，或使用 FDE2E 账号登录")
}
