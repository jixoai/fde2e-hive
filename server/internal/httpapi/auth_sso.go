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

type ssoConsentInput struct {
	Body struct {
		RedirectTo string `json:"redirectTo" minLength:"1" maxLength:"2048" doc:"hive 管理端回跳地址（仅 hive origin 下的路径）"`
	}
}

type ssoConsentResponse struct {
	SSOCode string `json:"ssoCode" doc:"一次性 sso_code（明文只在本响应出现一次）"`
}

type ssoConsentOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	Body         ssoConsentResponse
}

type ssoConsentDenyOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	Body         struct {
		OK bool `json:"ok" doc:"已记录拒绝授权"`
	}
}

type ssoExchangeInput struct {
	Body struct {
		Code string `json:"code" minLength:"16" maxLength:"256" doc:"sso issue 返回的一次性 code"`
	}
}

type ssoExchangeOutput struct {
	CacheControl string   `header:"Cache-Control" doc:"no-store"`
	SetCookies   []string `header:"Set-Cookie" doc:"hive host-only 会话 Cookie（audience=hive）；不写 hive_accounts"`
	Body         loginResponse
}

func init() { registerAPISlice("auth-sso", registerAuthSSO) }

func registerAuthSSO(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 授权确认是用户在浏览器中的显式安全决定（选择账户并点击允许后才签发一次性 sso_code），CLI 机器凭据不得代签用户授权
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-sso-consent",
		Method:      http.MethodPost,
		Path:        "/api/auth/sso/consent",
		Summary:     "用户显式允许后签发一次性 sso_code（accounts 授权确认页）",
		Description: "仅 accounts 浏览器会话可用（hive 管理端会话与机器凭据一律 403）：校验 redirectTo 白名单与账号 internal（internal 账号 human 与 agent）active 非 mustChangePassword（否则 403 + sso.issue.fail 审计），写 sso.consent.approve 审计并在同一事务签发 ≥32B 随机 code（库内只存 sha256、TTL 60s、绑定 accountId+redirectTo+target=hive）。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 422, 500, 503},
	}, a.ssoConsent)

	// hive-cli:ignore: 授权确认页的取消动作是用户在浏览器中的显式拒绝（写 sso.consent.deny 审计、不签发 sso_code），CLI 不得代持网页授权流程
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-sso-consent-deny",
		Method:      http.MethodPost,
		Path:        "/api/auth/sso/consent/deny",
		Summary:     "用户取消授权（写拒绝审计，不签发 sso_code）",
		Description: "仅 accounts 浏览器会话可用（hive 管理端会话与机器凭据一律 403）：校验 redirectTo 白名单后写 sso.consent.deny 审计（result=failed, reason=user_denied），不签发 code。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 422, 500, 503},
	}, a.ssoConsentDeny)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-sso-exchange",
		Method:      http.MethodPost,
		Path:        "/api/auth/sso/exchange",
		Summary:     "用一次性 sso_code 换取 hive host-only 管理会话",
		Description: "匿名白名单端点（限流、no-store）：单次消费 code，校验账号 realm=internal、active 且非 mustChangePassword（human 与 agent 均可，不要求 role=admin）后建立 audience=hive 会话；重放/过期/external/banned/mustChange 一律 401 并写审计。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 429, 500, 503},
	}, a.ssoExchange)
}

func (a *api) ssoConsent(ctx context.Context, in *ssoConsentInput) (*ssoConsentOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能授权登录 Hive 管理端").
			WithHint("请使用 accounts 浏览器会话")
	}
	if snap.Audience != session.AudienceAccounts {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅 accounts 会话可以授权登录 Hive 管理端").
			WithHint("请使用 account.fde2e.com 的浏览器会话")
	}
	// hive 对所有 internal 账号（human 与 agent）开放（Owner 2026-12-31）：admin 与普通员工均可签发；
	// external、banned 与 mustChangePassword 仍拒绝并写失败审计。
	if reason := hiveSessionDenialReason(snap.Account.Realm, snap.Account.Status, snap.Account.MustChangePassword); reason != "" {
		return nil, a.ssoIssueFailure(ctx, snap, reason)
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
			EventType:  "sso.consent.approve",
			Summary:    audit.Summary("sso.consent.approve", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "account",
			TargetID:   &snap.AccountID,
			Meta: map[string]any{
				"redirectTo": redirectTo,
				"target":     ssoTargetHive,
				"audience":   session.AudienceHive,
				"accountId":  snap.AccountID,
				"ttlSeconds": int(ssoCodeTTL.Seconds()),
			},
		})
	})
	if err != nil {
		return nil, internalError(a.logger, "store sso code", err)
	}
	return &ssoConsentOutput{
		CacheControl: "no-store",
		Body:         ssoConsentResponse{SSOCode: code},
	}, nil
}

func (a *api) ssoConsentDeny(ctx context.Context, in *ssoConsentInput) (*ssoConsentDenyOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能取消授权").
			WithHint("请使用 accounts 浏览器会话")
	}
	if snap.Audience != session.AudienceAccounts {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅 accounts 会话可以取消授权").
			WithHint("请使用 account.fde2e.com 的浏览器会话")
	}
	redirectTo, apiErr := a.validateSSORedirectTo(in.Body.RedirectTo)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "sso.consent.deny",
		Summary:    audit.Summary("sso.consent.deny", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Result:     audit.ResultFailed,
		Meta: map[string]any{
			"reason":     "user_denied",
			"redirectTo": redirectTo,
			"target":     ssoTargetHive,
			"audience":   session.AudienceHive,
			"accountId":  snap.AccountID,
		},
	}); err != nil {
		return nil, internalError(a.logger, "write sso.consent.deny audit", err)
	}
	var out ssoConsentDenyOutput
	out.CacheControl = "no-store"
	out.Body.OK = true
	return &out, nil
}

func (a *api) ssoIssueFailure(ctx context.Context, snap session.Snapshot, reason string) *apierr.Error {
	meta := requestMetaFrom(ctx)
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "sso.issue.fail",
		Summary: audit.Summary("sso.issue.fail", reason), Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		Meta: map[string]any{"reason": reason},
	})
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "当前账号不能进入 Hive 管理端").
		WithHint("仅 FDE2E 内部账号可以进入 Hive 管理端")
}

// hiveSessionDenialReason is the single gate for "may this account hold a hive
// session": internal (human or agent), active, not forced to change the initial
// password. Role and actor kind are deliberately NOT part of the check (hive
// self-service pages are capability-gated; /api/admin/* keeps its own
// internal-human-admin gate via isInternalAdminSnapshot).
func hiveSessionDenialReason(realm, status string, mustChangePassword bool) string {
	switch {
	case realm != "internal":
		return "not_internal_human"
	case status != "active":
		return "account_inactive"
	case mustChangePassword:
		return "password_change_required"
	}
	return ""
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
	// All internal accounts (human and agent) active and not mustChangePassword
	// may exchange; role is not part of this boundary.
	reason := hiveSessionDenialReason(account.Realm, account.Status, account.MustChangePassword)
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
	// hive audience session only: never touched hive_accounts (the mounted
	// accounts cookie belongs to the accounts host).
	out := &ssoExchangeOutput{
		CacheControl: "no-store",
		SetCookies:   []string{a.sessions.Cookie(prepared.Token, prepared.ExpiresAt)},
		Body:         loginResponse{Account: accountDTO(acct), MustChangePassword: false},
	}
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
