// SSO one-time code: accounts login -> hive host-only management session
// (change hive-account-domains tasks 2.1 / design §3).
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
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

const (
	ssoCodeTTL         = 60 * time.Second
	ssoCodeRandomBytes = 32
	ssoTargetHive      = "hive"
)

type ssoIssueInput struct {
	Body struct {
		RedirectTo string `json:"redirectTo" minLength:"1" maxLength:"2048" doc:"hive 管理端回跳地址（仅 hive origin 下的路径）"`
	}
}

type ssoIssueResponse struct {
	SSOCode string `json:"ssoCode" doc:"一次性 sso_code（明文只在本响应出现一次）"`
}

type ssoIssueOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ssoIssueResponse
}

type ssoExchangeInput struct {
	Body struct {
		Code string `json:"code" minLength:"16" maxLength:"256" doc:"sso issue 返回的一次性 code"`
	}
}

type ssoExchangeOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	SetCookie    string `header:"Set-Cookie" doc:"hive host-only 会话 Cookie（audience=hive）"`
	Body         loginResponse
}

func init() { registerAPISlice("auth-sso", registerAuthSSO) }

func registerAuthSSO(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-sso-issue",
		Method:      http.MethodPost,
		Path:        "/api/auth/sso/issue",
		Summary:     "签发一次性 sso_code（accounts 登录后回跳 hive）",
		Description: "仅 accounts 域且 internal admin 会话可用：校验 redirectTo 白名单，签发 ≥32B 随机 code（库内只存 sha256、TTL 60s、绑定 accountId+redirectTo+target=hive）。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 429, 500, 503},
	}, a.ssoIssue)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-sso-exchange",
		Method:      http.MethodPost,
		Path:        "/api/auth/sso/exchange",
		Summary:     "用一次性 sso_code 换取 hive host-only 管理会话",
		Description: "匿名白名单端点（限流、no-store）：单次消费 code，校验账号 realm=internal、active、role=admin、human 且非 mustChangePassword 后建立 audience=hive 会话；重放/过期/非 admin 一律 401 并写审计。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 429, 500, 503},
	}, a.ssoExchange)
}

func (a *api) ssoIssue(ctx context.Context, in *ssoIssueInput) (*ssoIssueOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能签发 SSO code").
			WithHint("请使用 accounts 浏览器会话")
	}
	if snap.Audience != session.AudienceAccounts {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅 accounts 会话可以签发 sso_code")
	}
	if !isInternalAdminSnapshot(snap) || snap.Account.Banned() || snap.Account.MustChangePassword {
		return nil, a.ssoIssueFailure(ctx, snap, "not_internal_admin")
	}
	redirectTo, apiErr := a.validateSSORedirectTo(in.Body.RedirectTo)
	if apiErr != nil {
		return nil, apiErr
	}
	buf := make([]byte, ssoCodeRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return nil, internalError(a.logger, "generate sso code", err)
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	hash := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(hash[:])
	meta := requestMetaFrom(ctx)
	expiresAt := time.Now().Add(ssoCodeTTL)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.InsertSSOCode(ctx, sqlcgen.InsertSSOCodeParams{
			CodeHash:   codeHash,
			AccountID:  snap.AccountID,
			RedirectTo: redirectTo,
			Target:     ssoTargetHive,
			ExpiresAt:  pgtype.Timestamptz{Time: expiresAt, Valid: true},
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "sso.issue",
			Summary:    audit.Summary("sso.issue", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "account",
			TargetID:   &snap.AccountID,
			Meta:       map[string]any{"redirectTo": redirectTo, "target": ssoTargetHive, "ttlSeconds": int(ssoCodeTTL.Seconds())},
		})
	})
	if err != nil {
		return nil, internalError(a.logger, "store sso code", err)
	}
	return &ssoIssueOutput{CacheControl: "no-store", Body: ssoIssueResponse{SSOCode: code}}, nil
}

func (a *api) ssoIssueFailure(ctx context.Context, snap session.Snapshot, reason string) *apierr.Error {
	meta := requestMetaFrom(ctx)
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "sso.issue.fail",
		Summary: audit.Summary("sso.issue.fail", reason), Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		Meta: map[string]any{"reason": reason},
	})
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "当前账号不能签发 sso_code").
		WithHint("仅 internal admin 可在 accounts 域签发")
}

func (a *api) validateSSORedirectTo(raw string) (string, *apierr.Error) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > 2048 {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法").
			WithDetails(apierr.Detail{Message: "redirectTo 必填且不超过 2048 字符", Location: "body.redirectTo"})
	}
	if containsControlOrSpace(value) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法").
			WithDetails(apierr.Detail{Message: "redirectTo 不能含控制字符或空白", Location: "body.redirectTo"})
	}
	hiveOrigin := strings.TrimRight(a.hiveOrigin(), "/")
	if strings.HasPrefix(value, "//") {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不允许协议相对地址").
			WithDetails(apierr.Detail{Message: "仅允许 hive 管理端路径或绝对地址", Location: "body.redirectTo"})
	}
	if strings.HasPrefix(value, "/") {
		// A "/" path must stay a same-origin path in every browser URL parser:
		// reject backslashes (raw or percent-decoded), non-canonical paths and
		// any parse that yields scheme/host/opaque components.
		u, err := url.Parse(value)
		if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" {
			return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
		}
		if strings.ContainsAny(value, "\\") || strings.Contains(u.Path, "\\") {
			return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法").
				WithDetails(apierr.Detail{Message: "路径不得包含反斜杠", Location: "body.redirectTo"})
		}
		if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
			return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
		}
		out := (&url.URL{Path: u.Path}).EscapedPath()
		if out == "" {
			out = "/"
		}
		if strings.HasPrefix(out, "//") {
			return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
		}
		if u.RawQuery != "" {
			out += "?" + u.RawQuery
		}
		if u.Fragment != "" {
			out += "#" + u.EscapedFragment()
		}
		return out, nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
	}
	origin := u.Scheme + "://" + u.Host
	if !strings.EqualFold(origin, hiveOrigin) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 只能指向 hive 管理端").
			WithHint("允许的 origin：" + hiveOrigin).
			WithDetails(apierr.Detail{Message: "外部地址拒绝回跳", Location: "body.redirectTo"})
	}
	out := (&url.URL{Path: u.Path}).EscapedPath()
	if out == "" {
		out = "/"
	}
	if strings.HasPrefix(out, "//") || strings.Contains(u.Path, "\\") || strings.Contains(out, "\\") {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirectTo 不合法")
	}
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out, nil
}

// containsControlOrSpace reports whether value contains C0/C1 control characters
// or whitespace (including tab/newline), which URL parsers and browsers may
// strip or reinterpret inside redirect targets.
func containsControlOrSpace(value string) bool {
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return true
		}
	}
	return false
}

func (a *api) hiveOrigin() string {
	if v := strings.TrimSpace(a.cfg.HiveOrigin); v != "" {
		return v
	}
	return "https://hive.fde2e.com"
}

func (a *api) ssoExchange(ctx context.Context, in *ssoExchangeInput) (*ssoExchangeOutput, error) {
	code := strings.TrimSpace(in.Body.Code)
	if len(code) < 16 || len(code) > 256 {
		return nil, a.ssoExchangeFailure(ctx, nil, "invalid_code")
	}
	meta := requestMetaFrom(ctx)
	if a.ssoExchangeLimiter == nil {
		a.ssoExchangeLimiter = newOIDCRateLimiter(30, 10)
	}
	ip := ""
	if meta.IP != nil {
		ip = *meta.IP
	}
	if allowed, wait := a.ssoExchangeLimiter.allow("sso:" + ip); !allowed {
		_ = audit.Insert(ctx, a.queries, audit.Event{
			EventType: "sso.exchange.fail", ActorName: "sso", Summary: audit.Summary("sso.exchange.fail", "rate_limited"),
			Severity: audit.SeverityWarning, IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
			Meta: map[string]any{"reason": "rate_limited"},
		})
		seconds := int(wait.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "请求过于频繁，请稍后再试")
		return nil, huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
	}
	hash := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(hash[:])
	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint hive session", err)
	}
	// Consume the code in the same transaction that writes the session and
	// audit, so a replay can never mint another session.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin sso exchange", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	row, consumeErr := qtx.ConsumeSSOCode(ctx, codeHash)
	if errors.Is(consumeErr, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		return nil, a.ssoExchangeFailure(ctx, nil, "invalid_or_expired")
	}
	if consumeErr != nil {
		return nil, internalError(a.logger, "consume sso code", consumeErr)
	}
	accountID, redirectTo, target := row.AccountID, row.RedirectTo, row.Target
	if target != ssoTargetHive {
		_ = tx.Rollback(ctx)
		return nil, a.ssoExchangeFailure(ctx, &accountID, "invalid_target")
	}
	account, accountErr := qtx.GetAccountByID(ctx, accountID)
	if errors.Is(accountErr, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		return nil, a.ssoExchangeFailure(ctx, &accountID, "account_missing")
	}
	if accountErr != nil {
		return nil, internalError(a.logger, "load sso account", accountErr)
	}
	reason := ""
	switch {
	case account.Realm != "internal" || account.ActorKind != "human":
		reason = "not_internal_human"
	case account.Role != "admin":
		reason = "not_admin"
	case account.Status != "active":
		reason = "account_inactive"
	case account.MustChangePassword:
		reason = "password_change_required"
	}
	if reason != "" {
		_ = tx.Rollback(ctx)
		return nil, a.ssoExchangeFailure(ctx, &accountID, reason)
	}
	if _, err := qtx.InsertSession(ctx, session.InsertParamsWithAudience(prepared, account.ID, meta.IP, meta.UserAgent, session.AudienceHive)); err != nil {
		return nil, internalError(a.logger, "insert hive session", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &account.ID,
		ActorName:  account.Username,
		EventType:  "sso.exchange",
		Summary:    audit.Summary("sso.exchange", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "account",
		TargetID:   &account.ID,
		Meta:       map[string]any{"redirectTo": redirectTo, "target": ssoTargetHive, "audience": session.AudienceHive},
	}); err != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit sso exchange", err)
	}
	acct := session.Account{
		ID: account.ID, Username: account.Username, DisplayName: account.DisplayName,
		Realm: account.Realm, ActorKind: account.ActorKind, Role: account.Role,
		Status: account.Status, MustChangePassword: account.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(account.InitialPasswordExpiresAt),
		CreatedVia:               account.CreatedVia, CreatedAt: account.UpdatedAt.Time,
	}
	out := &ssoExchangeOutput{CacheControl: "no-store"}
	out.SetCookie = a.sessions.Cookie(prepared.Token, prepared.ExpiresAt)
	out.Body = loginResponse{Account: accountDTO(acct), MustChangePassword: false}
	return out, nil
}

// ssoExchangeFailure writes a unified failure audit and returns a uniform 401.
func (a *api) ssoExchangeFailure(ctx context.Context, accountID *string, reason string) *apierr.Error {
	meta := requestMetaFrom(ctx)
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID, ActorName: "sso", EventType: "sso.exchange.fail",
		Summary: audit.Summary("sso.exchange.fail", reason), Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		Meta: map[string]any{"reason": reason},
	})
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "登录凭证无效或已过期").
		WithAction("请重新登录 FDE2E 账号")
}
