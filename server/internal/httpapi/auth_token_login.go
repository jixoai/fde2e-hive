// URL token quick-login: the AI employee API token lives in the page URL
// (?token= / #token=) and is sent on every request as X-Hive-Token (or as the
// `token` query param on GET/HEAD resource channels that cannot set headers).
// It is NEVER written to the database: no session row, no cookie, no
// hive_accounts mount. Because the browser cookie jar is untouched, one
// browser can hold multiple AI employee links in parallel tabs.
//
// Contract (spec token-browser-login):
//   - anonymous GET /api/auth/token/validate (no-store, rate limited per IP
//     and per token prefix bucket, token read ONLY from X-Hive-Token header);
//   - only a live, unrevoked, unexpired api_token whose owner is an internal,
//     active, actor_kind=agent account is accepted (human/external/banned/
//     revoked/expired/attachment-inactive -> uniform 401 E_INVALID_CREDENTIALS
//   - token.login.fail);
//   - success writes token.login audit (fail-closed), best-effort touches
//     last_used_at, and returns account + audience from the request Host;
//   - per-request authentication resolves the same token via
//     resolveURLTokenLogin, produces a Snapshot with AuthSource=url_token and
//     OriginTokenID set (TokenSession()=true) so all existing scope caps,
//     mustChange exemption and admin refusals keep applying.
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
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const urlTokenHeader = "X-Hive-Token"

var errInvalidURLToken = errors.New("url token: invalid or expired")

// invalidURLTokenError is the uniform 401 for any invalid, revoked, expired,
// disabled or missing URL-token credential (no existence/state oracle).
func invalidURLTokenError() *apierr.Error {
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "登录链接已失效或已过期").
		WithAction("请向受托方重新生成登录链接，或使用 FDE2E 账号登录")
}

type tokenValidateInput struct {
	Token string `header:"X-Hive-Token" doc:"AI 员工 API 令牌（只在请求头中携带，不写入 URL 查询、请求体、审计或日志）"`
}

type tokenValidateResponse struct {
	Account            AccountDTO `json:"account" doc:"当前账号快照"`
	MustChangePassword bool       `json:"mustChangePassword" doc:"固定 false：令牌身份豁免首登强改密门"`
	TokenLogin         bool       `json:"tokenLogin" doc:"固定 true：当前请求以 URL 令牌身份访问"`
	Audience           string     `json:"audience" enum:"accounts,hive" doc:"由请求 Host 决定的受众（account.fde2e.com→accounts，hive.fde2e.com→hive）"`
}

type tokenValidateOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	Body         tokenValidateResponse
}

func init() { registerAPISlice("auth-token-login", registerAuthTokenLogin) }

func registerAuthTokenLogin(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 令牌快速登录是浏览器入口（令牌常留页面地址栏，浏览器以 X-Hive-Token 头或 GET query token 调校验端点），CLI 凭据走 hive auth login 与 Bearer 令牌
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-token-validate",
		Method:      http.MethodGet,
		Path:        "/api/auth/token/validate",
		Summary:     "校验 URL 令牌登录身份（令牌快速登录）",
		Description: "匿名端点（no-store，按 IP 与令牌前缀限流），仅从请求头 X-Hive-Token 读取令牌（绝不读查询串/请求体）：仅接受有效、未吊销、未过期、挂靠有效且属主为 internal active AI 员工（actor_kind=agent）的 api_tokens；成功返回 {account, mustChangePassword:false, tokenLogin:true, audience}（受众由请求 Host 决定，绝不跨受众），写 token.login 审计并 best-effort 更新 last_used_at；不写 sessions 行、不发 Set-Cookie、不写 hive_accounts。失败统一 401 E_INVALID_CREDENTIALS「登录链接已失效或已过期」并写 token.login.fail；限流返回 429 E_RATE_LIMITED + Retry-After。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 422, 429, 500, 503},
	}, a.tokenValidate)
}

// tokenLoginLimiterFor initializes and returns the per-IP / per-token-prefix
// budget for the anonymous token validation endpoint.
func (a *api) tokenLoginLimiterFor() *oidcRateLimiter {
	if a.tokenLoginLimiter == nil {
		// 30 requests/min, burst 10 per bucket (same shape as sso exchange).
		a.tokenLoginLimiter = newOIDCRateLimiter(30, 10)
	}
	return a.tokenLoginLimiter
}

// urlTokenCheck is the outcome of a URL-token candidate lookup. Reason is
// empty when the token is valid for quick-login; otherwise it is the readable
// audit reason. AccountID/TokenID are attached only when the token row exists.
type urlTokenCheck struct {
	Candidate sqlcgen.GetTokenLoginCandidateRow
	AccountID *string
	TokenID   *string
	Reason    string
}

// lookupURLTokenCandidate hashes the raw token and loads its candidate row,
// classifying every rejection reason for audit. A DB error is returned as-is
// (the caller maps it to 500/503); invalid tokens are not errors.
func (a *api) lookupURLTokenCandidate(ctx context.Context, raw string) (urlTokenCheck, error) {
	if raw == "" || len(raw) > maxTokenCredentialLength {
		return urlTokenCheck{Reason: "malformed"}, nil
	}
	candidate, err := a.queries.GetTokenLoginCandidate(ctx, hashSecret(raw))
	if errors.Is(err, pgx.ErrNoRows) {
		return urlTokenCheck{Reason: "token_not_found"}, nil
	}
	if err != nil {
		return urlTokenCheck{}, err
	}
	accountID := candidate.AccountID
	tokenID := candidate.ID
	return urlTokenCheck{
		Candidate: candidate,
		AccountID: &accountID,
		TokenID:   &tokenID,
		Reason:    tokenLoginFailureReason(candidate),
	}, nil
}

// tokenLoginFailureReason classifies why a token cannot quick-login. Every
// reason maps to the same uniform 401 response (no existence/state oracle).
func tokenLoginFailureReason(candidate sqlcgen.GetTokenLoginCandidateRow) string {
	switch {
	case candidate.RevokedAt.Valid:
		return "token_not_found"
	case candidate.ExpiresAt.Valid && !candidate.ExpiresAt.Time.After(time.Now()):
		return "token_expired"
	case candidate.AttachmentInactive:
		return "token_attachment_off"
	case candidate.Status != "active":
		return "token_banned"
	case candidate.Realm != "internal" || candidate.ActorKind != "agent":
		return "token_owner_invalid"
	default:
		return ""
	}
}

// resolveURLTokenLogin resolves a raw URL token into a per-request Snapshot.
// It never writes the database. reason is non-empty when the token is invalid
// (errInvalidURLToken); accountID/tokenID are populated for audit when known.
func (a *api) resolveURLTokenLogin(ctx context.Context, raw, host string) (snap session.Snapshot, reason string, accountID, tokenID *string, err error) {
	check, lookupErr := a.lookupURLTokenCandidate(ctx, raw)
	if lookupErr != nil {
		return snap, "", nil, nil, lookupErr
	}
	if check.Reason != "" {
		return snap, check.Reason, check.AccountID, check.TokenID, errInvalidURLToken
	}
	return buildURLTokenSnapshot(check.Candidate, raw, host), "", check.AccountID, check.TokenID, nil
}

// buildURLTokenSnapshot constructs the request snapshot for a validated token.
// SessionID stays empty (no DB session row exists); OriginTokenID is set so
// TokenSession() and every existing scope/audience/mustChange guard applies.
func buildURLTokenSnapshot(candidate sqlcgen.GetTokenLoginCandidateRow, raw, host string) session.Snapshot {
	return buildURLTokenSnapshotWithAudience(candidate, session.HashToken(raw), audienceForHost(host))
}

// buildURLTokenSnapshotWithAudience is the shared snapshot builder for a
// URL-token identity with an explicit TokenHash and Audience (the per-request
// resolver and the long-lived stream revalidation both use it).
func buildURLTokenSnapshotWithAudience(candidate sqlcgen.GetTokenLoginCandidateRow, tokenHash, audience string) session.Snapshot {
	snap := session.Snapshot{
		SessionID:      "",
		AccountID:      candidate.AccountID,
		TokenHash:      tokenHash,
		CreatedAt:      time.Now(),
		Audience:       audience,
		AuthSource:     session.AuthSourceURLToken,
		TokenScopes:    candidate.Scopes,
		TokenIssuedVia: candidate.IssuedVia,
		OriginTokenID:  candidate.ID,
		Account: session.Account{
			ID:                       candidate.AccountID,
			Username:                 candidate.Username,
			DisplayName:              candidate.DisplayName,
			Realm:                    candidate.Realm,
			ActorKind:                candidate.ActorKind,
			Role:                     candidate.Role,
			Status:                   candidate.Status,
			MustChangePassword:       false, // token identities are exempt from the forced change gate
			InitialPasswordExpiresAt: timePtr(candidate.InitialPasswordExpiresAt),
			CreatedVia:               candidate.CreatedVia,
			CreatedAt:                candidate.AccountCreatedAt.Time,
		},
	}
	if candidate.ExpiresAt.Valid {
		snap.ExpiresAt = candidate.ExpiresAt.Time
	}
	return snap
}

// tokenValidate is the anonymous validation endpoint the SPA calls before
// rendering a token-login page. It never creates a session or cookie.
func (a *api) tokenValidate(ctx context.Context, in *tokenValidateInput) (*tokenValidateOutput, error) {
	meta := requestMetaFrom(ctx)
	host := meta.Host
	audience := audienceForHost(host)
	raw := strings.TrimSpace(in.Token)

	// Rate limit: per source IP and per token display prefix bucket (same keys
	// as the previous exchange). The prefix is not secret material and never
	// logged.
	limiter := a.tokenLoginLimiterFor()
	ipKey := "token-login:ip:" + ipKeyValue(meta)
	if allowed, wait := limiter.allow(ipKey); !allowed {
		return nil, a.tokenLoginRateLimited(ctx, host, audience, wait)
	}
	if raw != "" {
		prefix := raw
		if len(prefix) > tokenPrefixLength {
			prefix = prefix[:tokenPrefixLength]
		}
		if allowed, wait := limiter.allow("token-login:tok:" + hashSecret(prefix)); !allowed {
			return nil, a.tokenLoginRateLimited(ctx, host, audience, wait)
		}
	}

	snap, reason, accountID, tokenID, err := a.resolveURLTokenLogin(ctx, raw, host)
	if err != nil {
		if errors.Is(err, errInvalidURLToken) {
			return nil, a.tokenLoginFailure(ctx, accountID, tokenID, reason, host, audience)
		}
		return nil, internalError(a.logger, "load token login candidate", err)
	}

	// Fail-closed on the success audit: no session/cookie is minted, but a
	// login without its audit fact must not be acknowledged as valid.
	if auditErr := audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "token.login",
		Summary:    audit.Summary("token.login", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Meta: map[string]any{
			"accountId":   snap.AccountID,
			"tokenId":     snap.OriginTokenID,
			"audience":    audience,
			"host":        host,
			"issuedVia":   snap.TokenIssuedVia,
			"tokenPrefix": strings.TrimSpace(in.Token)[:min(len(strings.TrimSpace(in.Token)), tokenPrefixLength)],
		},
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing token login", "error", auditErr, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，请稍后重试")
	}

	// Best-effort last_used_at touch (validation is the only place that writes
	// it; per-request authentication never touches the DB for this).
	if _, touchErr := a.queries.TouchAPITokenLastUsedByID(ctx, snap.OriginTokenID); touchErr != nil {
		a.logger.Warn("touch token last_used_at failed", "token_id", snap.OriginTokenID, "error", touchErr)
	}

	return &tokenValidateOutput{
		CacheControl: "no-store",
		Body: tokenValidateResponse{
			Account:            accountDTO(snap.Account),
			MustChangePassword: false,
			TokenLogin:         true,
			Audience:           audience,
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

func (a *api) tokenLoginRateLimited(ctx context.Context, host, audience string, wait time.Duration) error {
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
	return invalidURLTokenError()
}
