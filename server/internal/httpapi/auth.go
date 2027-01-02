package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type loginInput struct {
	Body struct {
		Identifier string `json:"identifier" minLength:"1" maxLength:"254" doc:"用户名或邮箱（大小写不敏感）；邮箱解析到已绑定的账号身份"`
		Password   string `json:"password" minLength:"1" maxLength:"256" doc:"密码（只在请求体中出现，不写入日志/审计）"`
	}
}

type loginResponse struct {
	Account            AccountDTO `json:"account" doc:"当前账号快照"`
	MustChangePassword bool       `json:"mustChangePassword" doc:"是否需要先修改初始密码"`
}

type loginOutput struct {
	// SetCookies carries one or two Set-Cookie headers: hive_session always,
	// plus hive_accounts on accounts logins (multi-account mount). A slice
	// header makes huma append one header per entry.
	SetCookies []string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）及 accounts 登录时的多账户 hive_accounts Cookie"`
	Body       loginResponse
}

type meResponse struct {
	Account            AccountDTO      `json:"account"`
	Capabilities       []CapabilityDTO `json:"capabilities"`
	MustChangePassword bool            `json:"mustChangePassword"`
	// Email identity: primaryEmail is null when the account has no active
	// email; emails carries every active identity (mailbox/username/manual).
	PrimaryEmail *string            `json:"primaryEmail" nullable:"true"`
	Emails       []EmailIdentityDTO `json:"emails"`
	// SessionAudience tells the SPA which host audience this session belongs
	// to so the hive/accounts entry guards can detect a stale cookie from the
	// other audience. Machine credentials (PAT/CLI/chat bearer) carry no host
	// audience and return null.
	SessionAudience *string `json:"sessionAudience" nullable:"true" enum:"accounts,hive" doc:"会话受众：accounts＝账号中心/用户端；hive＝Hive 管理端；机器凭据（令牌）为 null"`
	// TokenLogin reports whether the current request acts with a URL-token
	// identity (AI employee API token kept in the page URL; shell identity badge).
	TokenLogin bool `json:"tokenLogin" doc:"当前请求是否以 URL 令牌身份访问（令牌登录）"`
}

// sessionAudienceValue returns a pointer copy of snap.Audience, or nil when
// the session has no host audience (machine credentials).
func sessionAudienceValue(snap session.Snapshot) *string {
	if snap.Audience == "" {
		return nil
	}
	v := snap.Audience
	return &v
}

// EmailIdentityDTO is one active account email.
type EmailIdentityDTO struct {
	ID         string     `json:"id"`
	Address    string     `json:"address"`
	Source     string     `json:"source" enum:"mailbox,username,manual,registration" doc:"身份来源"`
	IsPrimary  bool       `json:"isPrimary"`
	Verified   bool       `json:"verified" doc:"是否已验证（验证码或邮箱开通）"`
	VerifiedAt *time.Time `json:"verifiedAt,omitempty"`
}

type meOutput struct {
	Body meResponse
}

type logoutResponse struct {
	OK bool `json:"ok" doc:"登出总是成功（幂等）"`
}

type logoutOutput struct {
	SetCookies []string `header:"Set-Cookie" doc:"清除 hive_session / hive_accounts 的 Cookie；仍有其它挂载账户时改为下一个有效账户的 hive_session 与重排后的 hive_accounts"`
	Body       logoutResponse
}

func registerAuth(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-login",
		Method:      http.MethodPost,
		Path:        "/api/auth/login",
		Summary:     "用户名密码登录并建立会话",
		Description: "统一登录 FDE2E（不区分 realm/主体类型，无 loginType）；校验 argon2id 密码凭证，成功时在同一事务中写入 accounts 域会话与 login.ok 审计，审计写入失败则整体回滚（fail-closed）。",
		Tags:        []string{"auth"},
		Errors:      []int{401, 403, 422, 429, 500, 503},
	}, a.login)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-me",
		Method:      http.MethodGet,
		Path:        "/api/auth/me",
		Summary:     "当前账号快照与有效能力集",
		Description: "返回账号人话字段、消费方 can(x) 所需的有效能力集（已按过期时间派生），以及强改密状态。",
		Tags:        []string{"auth"},
		Errors:      []int{401, 403, 500, 503},
	}, a.me)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-logout",
		Method:      http.MethodPost,
		Path:        "/api/auth/logout",
		Summary:     "登出并清除会话 Cookie",
		Description: "幂等：会话不存在时仍清除 Cookie。浏览器会话存在时在同一事务中删除会话与写入 logout 审计。URL 令牌身份不删除任何会话、不发 Set-Cookie、不触发 backchannel，仅写 logout 审计并返回 {ok:true}。",
		Tags:        []string{"auth"},
		Errors:      []int{500, 503},
	}, a.logout)
}

func (a *api) login(ctx context.Context, in *loginInput) (*loginOutput, error) {
	meta := requestMetaFrom(ctx)
	loginMeta := map[string]any{"realm": "login"}
	ident, apiErr := parseLoginIdentifier(in.Body.Identifier)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.enforceLoginRateLimit(ctx, ident.normalized, meta); apiErr != nil {
		return nil, apiErr
	}

	row, err := a.queries.GetAccountByIdentifier(ctx, sqlcgen.GetAccountByIdentifierParams{
		Username: ident.username,
		Email:    ident.email,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Equalize timing with the found-account path so identifier existence
		// is not observable through response latency or a busy 429.
		if verifyErr := a.verifyDummyPassword(ctx, in.Body.Password); errors.Is(verifyErr, errPasswordVerifyBusy) {
			return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
		}
		if auditErr := a.auditLoginFailure(ctx, nil, ident.normalized, ident.via, "invalid_credentials", meta, loginMeta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}
	if err != nil {
		return nil, internalError(a.logger, "load account for login", err)
	}

	valid, verifyErr := a.verifyPassword(ctx, in.Body.Password, row.PasswordHash)
	if errors.Is(verifyErr, errPasswordVerifyBusy) {
		return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
	}
	if verifyErr != nil {
		a.logger.Error("stored password hash is malformed", "error", verifyErr, "account_id", row.ID)
		valid = false
	}
	if !valid {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, ident.normalized, ident.via, "invalid_credentials", meta, loginMeta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}

	// Banned accounts share the credential-failure response: with a correct
	// password the account state must still not be observable to an attacker.
	if row.Status == "banned" {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, ident.normalized, ident.via, "banned", meta, loginMeta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}

	if row.CredentialExpiresAt.Valid && row.CredentialExpiresAt.Time.Before(time.Now()) {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, ident.normalized, ident.via, "initial_password_expired", meta, loginMeta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusForbidden, apierr.CodeInitialPasswordExpired,
			"初始密码已过期，请联系管理员重置").WithAction("请联系管理员重置初始密码")
	}

	// Fail-closed: the session and the login.ok audit are committed together.
	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint session token", err)
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin login transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	if _, err := qtx.InsertSession(ctx, session.InsertParams(prepared, row.ID, meta.IP, meta.UserAgent)); err != nil {
		return nil, internalError(a.logger, "insert session", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &row.ID,
		ActorName: ident.normalized,
		EventType: "login.ok",
		Summary:   audit.Summary("login.ok", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"identifier": ident.normalized, "via": ident.via, "username": row.Username, "realm": row.Realm, "actorKind": row.ActorKind},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to issue a session", "error", err, "account_id", row.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit login transaction", err)
	}

	// Mailbox passwords are independent app passwords: Hive login never syncs
	// or follows the FDE2E password (change hive-account-domains).

	account := accountFromIdentifierRow(row)
	return &loginOutput{
		SetCookies: a.accountsLoginCookies(ctx, meta, prepared, row.ID),
		Body: loginResponse{
			Account:            accountDTO(account),
			MustChangePassword: account.MustChangePassword,
		},
	}, nil
}

const loginFailureLimit = 10

// enforceLoginRateLimit blocks brute-force bursts per identifier+IP. It runs
// before the account lookup so unknown identifiers are limited identically and
// the 429 itself reveals nothing about account existence.
func (a *api) enforceLoginRateLimit(ctx context.Context, identifier string, meta requestMeta) *apierr.Error {
	count, err := a.queries.CountRecentLoginFailures(ctx, sqlcgen.CountRecentLoginFailuresParams{
		Identifier: identifier,
		Ip:         meta.IP,
	})
	if err != nil {
		return internalError(a.logger, "count recent login failures", err)
	}
	if count < loginFailureLimit {
		return nil
	}
	if auditErr := audit.Insert(ctx, a.queries, audit.Event{
		ActorName: identifier,
		EventType: "login.rate_limited",
		Summary:   audit.Summary("login.rate_limited", "rate_limited"),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"identifier": identifier, "reason": "rate_limited"},
	}); auditErr != nil {
		a.logger.Error("audit write failed for login rate limit", "error", auditErr, "identifier", identifier)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录结果未能写入审计")
	}
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "登录尝试次数过多，请稍后再试").
		WithAction("请稍后再试或通过邮箱验证码登录")
}

// verifyDummyPassword burns the same argon2 parameters as a real verification
// so an unknown identifier cannot be distinguished by latency or a busy
// response. It waits for the same bounded slot as a known identifier.
func (a *api) verifyDummyPassword(ctx context.Context, password string) error {
	if err := a.acquirePasswordVerify(ctx); err != nil {
		return err
	}
	defer func() { <-a.passwordVerify }()
	_, _ = auth.VerifyPassword(dummyPasswordHash(), password)
	return nil
}

func (a *api) verifyPassword(ctx context.Context, password, encoded string) (bool, error) {
	if err := a.acquirePasswordVerify(ctx); err != nil {
		return false, err
	}
	defer func() { <-a.passwordVerify }()
	if a.verifyPasswordFn != nil {
		return a.verifyPasswordFn(password, encoded)
	}
	return auth.VerifyPassword(encoded, password)
}

// hashPassword runs auth.HashPassword behind the same gate every request-path
// verification uses. The slot covers only the hash: it is released as soon as
// the PHC string exists, so transaction/audit/mail tails never hold it. A
// busy gate returns errPasswordVerifyBusy; callers map that to
// passwordVerifyBusyError (429 + Retry-After), never to a validation or
// credential failure.
func (a *api) hashPassword(ctx context.Context, password string) (string, error) {
	if err := a.acquirePasswordVerify(ctx); err != nil {
		return "", err
	}
	defer func() { <-a.passwordVerify }()
	if a.hashPasswordFn != nil {
		return a.hashPasswordFn(password)
	}
	return auth.HashPassword(password)
}

// passwordVerifyBusyErrorFrom maps a busy argon2 slot onto the shared 429
// contract and returns nil for every other error. Every gated call site uses
// it so a busy slot can never degrade into a validation, credential or
// internal failure (change-password in particular must answer 429, not 401).
func passwordVerifyBusyErrorFrom(err error, message string) error {
	if errors.Is(err, errPasswordVerifyBusy) {
		return passwordVerifyBusyError(message)
	}
	return nil
}

// acquirePasswordVerify serialises argon2 across login and the mail
// self-reset path in the 48 MiB API container. The wait is bounded so a flood
// cannot pin request goroutines forever, and both known and unknown
// identifiers receive the same busy response.
func (a *api) acquirePasswordVerify(ctx context.Context) error {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case a.passwordVerify <- struct{}{}:
		return nil
	case <-ctx.Done():
		return errPasswordVerifyBusy
	case <-timer.C:
		return errPasswordVerifyBusy
	}
}

// passwordVerifyBusyError answers an occupied argon2 slot with the shared
// E_RATE_LIMITED contract. Retry-After is one second: a slot covers a single
// hash and is released as soon as it completes, so this is a conservative
// interactive hint.
func passwordVerifyBusyError(message string) error {
	apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, message).
		WithAction("请稍后再试")
	return huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {"1"}})
}

// auditLoginFailure writes login.fail with the caller's transaction-free
// handle. A failed audit write turns the login response into a 5xx: the
// product invariant is "no login happens without an audit fact".
func (a *api) auditLoginFailure(ctx context.Context, accountID *string, identifier, via, reason string, meta requestMeta, extra ...map[string]any) *apierr.Error {
	fields := map[string]any{"identifier": identifier, "via": via, "reason": reason}
	for _, m := range extra {
		for k, v := range m {
			fields[k] = v
		}
	}
	err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID,
		ActorName: identifier,
		EventType: "login.fail",
		Summary:   audit.Summary("login.fail", reason),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      fields,
	})
	if err != nil {
		a.logger.Error("audit write failed for login failure", "error", err, "identifier", identifier)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录结果未能写入审计")
	}
	return nil
}

// errPasswordVerifyBusy means the argon2 verification slot is occupied; the
// caller maps it to 429 instead of a credential failure.
var errPasswordVerifyBusy = errors.New("httpapi: password verification busy")

func (a *api) me(ctx context.Context, _ *struct{}) (*meOutput, error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		// Defensive: the session middleware should have rejected the request.
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录")
	}

	// Admins bypass every capability check in the backend, so /me publishes the
	// full catalog with source=admin. This keeps the console's CapabilityGate
	// and can(x) consistent with what the API actually allows without writing
	// synthetic capability_grants rows. Regular/sub accounts keep the stored
	// effective set (own grants + parent inheritance).
	var capabilities []CapabilityDTO
	if isAdmin(snap) {
		definitions, defErr := a.queries.ListCapabilityDefinitions(ctx)
		if defErr != nil {
			return nil, internalError(a.logger, "list capability definitions", defErr)
		}
		capabilities = adminCapabilityDTOs(definitions)
	} else {
		rows, rowsErr := a.queries.ListEffectiveCapabilities(ctx, snap.AccountID)
		if rowsErr != nil {
			return nil, internalError(a.logger, "list effective capabilities", rowsErr)
		}
		capabilities = capabilityDTOs(rows)
		capabilities = appendImpliedSMSCapabilities(capabilities)
		capabilities = appendImpliedDomainCapabilities(capabilities)
		capabilities = appendImpliedPayCapabilities(capabilities)
		capabilities = appendImpliedCloudCapabilities(capabilities)
		capabilities = a.appendPayAssignmentCapabilities(ctx, snap.AccountID, capabilities)
		scopeRows, scopeErr := a.queries.ListEffectiveDomainScopeRows(ctx, snap.AccountID)
		if scopeErr != nil {
			return nil, internalError(a.logger, "list effective domain scopes", scopeErr)
		}
		capabilities = decorateDomainScopes(capabilities, scopeRows)
	}

	// External customers have no email identity: never expose one for them,
	// even if a legacy row exists.
	emails := make([]EmailIdentityDTO, 0)
	var primaryEmail *string
	if snap.Account.Realm == "internal" {
		var err error
		emails, primaryEmail, err = a.accountEmailIdentities(ctx, snap.AccountID)
		if err != nil {
			return nil, internalError(a.logger, "list account emails", err)
		}
	}
	account := accountDTO(snap.Account)
	if primaryEmail != nil {
		account.Email = *primaryEmail
	}
	reqCount, reqErr := a.queries.CountOrgCreationRequestsByRequesterNonWithdrawn(ctx, snap.AccountID)
	if reqErr != nil {
		return nil, internalError(a.logger, "count org creation requests", reqErr)
	}
	account.OrgRequestCount = int(reqCount)
	orgCount, orgCountErr := a.queries.CountOrgsByAccount(ctx, snap.AccountID)
	if orgCountErr != nil {
		return nil, internalError(a.logger, "count account orgs", orgCountErr)
	}
	account.OrgCount = int(orgCount)
	cred, credErr := a.queries.GetPasswordCredential(ctx, snap.AccountID)
	if credErr != nil && !errors.Is(credErr, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "load password credential", credErr)
	}
	if credErr == nil {
		account.PasswordUpdatedAt = timePtr(cred.UpdatedAt)
	}
	avatarUpdatedAt, avatarErr := a.queries.GetAccountAvatarUpdatedAt(ctx, snap.AccountID)
	if avatarErr != nil && !errors.Is(avatarErr, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "load account avatar", avatarErr)
	}
	if avatarErr == nil {
		avatarURL := avatarBasePath(snap.AccountID)
		account.AvatarURL = &avatarURL
		account.AvatarUpdatedAt = timePtr(avatarUpdatedAt)
	}
	account.WorkMailbox = nil
	if snap.Account.Realm == "internal" && snap.Account.Status == "active" {
		address, mailErr := a.queries.GetActiveWorkMailboxAddressForAccount(ctx, snap.AccountID)
		if mailErr != nil && !errors.Is(mailErr, pgx.ErrNoRows) {
			return nil, internalError(a.logger, "load work mailbox", mailErr)
		}
		if mailErr == nil {
			v := address
			account.WorkMailbox = &v
		}
	}
	// Contact fields are admin-facing only; never exposed to /me for external
	// accounts (design §2: 不向外部泄露).
	if snap.Account.Realm != "internal" {
		account.ContactName, account.ContactEmail, account.ContactPhone = nil, nil, nil
	} else {
		account.ContactEmail = maskContactEmail(account.ContactEmail)
	}

	return &meOutput{Body: meResponse{
		Account:            account,
		Capabilities:       capabilities,
		MustChangePassword: snap.Account.MustChangePassword,
		PrimaryEmail:       primaryEmail,
		Emails:             emails,
		SessionAudience:    sessionAudienceValue(snap),
		TokenLogin:         snap.TokenSession(),
	}}, nil
}

// accountEmailIdentities returns every active account email plus the primary
// address (nil when none is marked primary).
func (a *api) accountEmailIdentities(ctx context.Context, accountID string) ([]EmailIdentityDTO, *string, error) {
	rows, err := a.queries.ListAccountEmails(ctx, accountID)
	if err != nil {
		return nil, nil, err
	}
	emails := make([]EmailIdentityDTO, 0, len(rows))
	var primary *string
	for _, row := range rows {
		address := row.Address
		verifiedAt := timePtr(row.VerifiedAt)
		emails = append(emails, EmailIdentityDTO{
			ID:         row.ID,
			Address:    address,
			Source:     row.Source,
			IsPrimary:  row.IsPrimary,
			Verified:   row.VerifiedAt.Valid,
			VerifiedAt: verifiedAt,
		})
		if row.IsPrimary {
			v := address
			primary = &v
		}
	}
	return emails, primary, nil
}

func (a *api) logout(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		// Idempotent logout: no session, just clear the hive_session cookie.
		return &logoutOutput{
			SetCookies: []string{a.sessions.ClearCookie()},
			Body:       logoutResponse{OK: true},
		}, nil
	}
	meta := requestMetaFrom(ctx)
	// URL-token identity: no DB session exists and the browser owner's cookie
	// belongs to someone else. Clear nothing (no Set-Cookie), delete no session
	// row and send no back-channel notification; only record that this token
	// identity ended its tab session.
	if snap.TokenSession() {
		if err := audit.Insert(ctx, a.queries, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "logout",
			Summary:    audit.Summary("logout", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "account",
			TargetID:   &snap.AccountID,
			Meta: map[string]any{
				"username":   snap.Account.Username,
				"tokenLogin": true,
				"tokenId":    snap.OriginTokenID,
			},
		}); err != nil {
			a.logger.Error("audit write failed; refusing to log out", "error", err, "account_id", snap.AccountID)
			return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登出失败，请稍后重试").
				WithHint("本次登出未能写入审计")
		}
		return &logoutOutput{Body: logoutResponse{OK: true}}, nil
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin logout transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	if _, _, err := a.sessions.DeleteByHash(ctx, qtx, snap.TokenHash); err != nil {
		return nil, internalError(a.logger, "delete session", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &snap.AccountID,
		ActorName: snap.Account.Username,
		EventType: "logout",
		Summary:   audit.Summary("logout", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"username": snap.Account.Username},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to log out", "error", err, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登出失败，请稍后重试").
			WithHint("本次登出未能写入审计")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit logout transaction", err)
	}
	// Back-channel logout: asynchronously tell every consented RP that this
	// browser session ended. A delivery failure never fails the logout.
	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(snap.AccountID, snap.SessionID)
	}
	// Multi-account: revoke only the current account and drop its token from
	// hive_accounts; other mounted accounts stay usable. When one remains it
	// becomes the new active hive_session; otherwise both cookies are cleared.
	// A hive-audience (management host) session never touches hive_accounts.
	meta = requestMetaFrom(ctx)
	if snap.Audience != session.AudienceAccounts {
		return &logoutOutput{
			SetCookies: []string{a.sessions.ClearCookie()},
			Body:       logoutResponse{OK: true},
		}, nil
	}
	cookies, apiErr := a.logoutCookies(ctx, meta, meta.SessionCookie)
	if apiErr != nil {
		return nil, apiErr
	}
	return &logoutOutput{SetCookies: cookies, Body: logoutResponse{OK: true}}, nil
}

// logoutCookies computes the Set-Cookie list after the current session was
// revoked. It removes currentToken from hive_accounts and re-validates the
// rest (audience=accounts, live, not banned). If any valid mounted account
// remains, the first becomes the active hive_session and is kept at the front
// of hive_accounts; otherwise both cookies are cleared.
func (a *api) logoutCookies(ctx context.Context, meta requestMeta, currentToken string) ([]string, *apierr.Error) {
	remaining := session.RemoveAccountToken(session.ParseAccountsCookie(meta.AccountsCookie), currentToken)
	mounted, apiErr := a.mountedAccounts(ctx, session.EncodeAccountsCookie(remaining), "")
	if apiErr != nil {
		return nil, apiErr
	}
	if len(mounted) == 0 {
		return []string{a.sessions.ClearCookie(), a.sessions.ClearAccountsCookie()}, nil
	}
	tokens := make([]string, 0, len(mounted))
	maxExpires := mounted[0].snap.ExpiresAt
	for _, entry := range mounted {
		tokens = append(tokens, entry.token)
		if entry.snap.ExpiresAt.After(maxExpires) {
			maxExpires = entry.snap.ExpiresAt
		}
	}
	active := mounted[0]
	return []string{
		a.sessions.Cookie(active.token, active.snap.ExpiresAt),
		a.sessions.AccountsCookie(tokens, maxExpires),
	}, nil
}

// appendImpliedSMSCapabilities publishes the sms:* capabilities that the
// backend's ordering rules imply (sms:admin ⇒ write/send/read; sms:write ⇒ read;
// sms:send ⇒ read). The console's can(x) is exact-match, so without these
// entries a stored global grant would be usable by the API yet hide the
// page/nav gate.
func appendImpliedSMSCapabilities(capabilities []CapabilityDTO) []CapabilityDTO {
	type meta struct{ name, description string }
	metas := map[string]meta{
		smsCapRead:  {"查看短信", "查看短信分组（频道）的通道、签名、模板、发送记录与用量"},
		smsCapSend:  {"发送短信", "通过已审核模板向号码发送短信"},
		smsCapWrite: {"编辑短信模板", "新建/修改/停用短信模板与签名"},
	}
	held := make(map[string]CapabilityDTO, len(capabilities))
	for _, cap := range capabilities {
		held[cap.Slug] = cap
	}
	implied := map[string][]string{
		smsCapSend:  {smsCapRead},
		smsCapWrite: {smsCapRead},
		smsCapAdmin: {smsCapWrite, smsCapSend, smsCapRead},
	}
	// Walk in dependency order so e.g. sms:admin implies write, which then
	// implies send/read.
	for _, source := range []string{smsCapAdmin, smsCapWrite, smsCapSend} {
		grant, ok := held[source]
		if !ok {
			continue
		}
		for _, slug := range implied[source] {
			if _, exists := held[slug]; exists {
				continue
			}
			m := metas[slug]
			dto := CapabilityDTO{
				Capability:  slug,
				Slug:        slug,
				Name:        m.name,
				Description: m.description,
				Group:       "sms",
				Source:      grant.Source,
				SourceLabel: grant.SourceLabel,
				ExpiresAt:   grant.ExpiresAt,
				Inherited:   grant.Inherited,
				Technical: CapabilityTechnical{
					Slug:      slug,
					Group:     "sms",
					Source:    grant.Source,
					Inherited: grant.Inherited,
				},
			}
			capabilities = append(capabilities, dto)
			held[slug] = dto
		}
	}
	return capabilities
}

// appendImpliedDomainCapabilities publishes domains:read when the account holds
// domains:write or domains:release, and domains:write when it holds
// domains:release (the backend's release implies write, which implies read).
// The console's can(x) is exact-match, so without these entries a stored
// release grant would be usable by the API yet hide the page/write gates.
func appendImpliedDomainCapabilities(capabilities []CapabilityDTO) []CapabilityDTO {
	held := make(map[string]CapabilityDTO, len(capabilities))
	for _, cap := range capabilities {
		held[cap.Slug] = cap
	}
	derive := func(slug, name, description string, grant CapabilityDTO) CapabilityDTO {
		return CapabilityDTO{
			Capability:  slug,
			Slug:        slug,
			Name:        name,
			Description: description,
			Group:       "domains",
			Source:      grant.Source,
			SourceLabel: grant.SourceLabel,
			ExpiresAt:   grant.ExpiresAt,
			Inherited:   grant.Inherited,
			Technical: CapabilityTechnical{
				Slug:      slug,
				Group:     "domains",
				Source:    grant.Source,
				Inherited: grant.Inherited,
			},
		}
	}
	releaseGrant, hasRelease := held["domains:release"]
	if _, hasWrite := held[capDomainsWrite]; !hasWrite && hasRelease {
		capabilities = append(capabilities, derive(capDomainsWrite, "申请与修改",
			"新增域名、修改解析与回源配置", releaseGrant))
	}
	_, hasRead := held[capDomainsRead]
	if hasRead {
		return capabilities
	}
	source := ""
	if _, ok := held[capDomainsWrite]; ok {
		source = capDomainsWrite
	} else if hasRelease {
		source = "domains:release"
	}
	if source == "" {
		return capabilities
	}
	grant := held[source]
	capabilities = append(capabilities, derive(capDomainsRead, "查看域名",
		"读取域名列表、DNS 解析记录", grant))
	return capabilities
}

// appendImpliedPayCapabilities publishes the pay:* capabilities that the
// backend's ordering rules imply (pay:admin ⇒ pay:operate ⇒ pay:read;
// pay:reconcile requires pay:operate so it does not add the read implication;
// pay:secrets is explicit and implies nothing). The console's can(x) is
// exact-match, so a stored global grant would otherwise hide the page/nav gate.
func appendImpliedPayCapabilities(capabilities []CapabilityDTO) []CapabilityDTO {
	type meta struct{ name, description string }
	metas := map[string]meta{
		capPayRead:    {"查看交易", "进入交易模块并查看应用、渠道、订单、流水与通知"},
		capPayOperate: {"操作交易", "创建/关闭订单、测试渠道、重试与补发通知"},
	}
	held := make(map[string]CapabilityDTO, len(capabilities))
	for _, cap := range capabilities {
		held[cap.Slug] = cap
	}
	implied := map[string][]string{
		capPayOperate: {capPayRead},
		capPayAdmin:   {capPayOperate, capPayRead},
	}
	for _, source := range []string{capPayAdmin, capPayOperate} {
		grant, ok := held[source]
		if !ok {
			continue
		}
		for _, slug := range implied[source] {
			if _, exists := held[slug]; exists {
				continue
			}
			m := metas[slug]
			dto := CapabilityDTO{
				Capability:  slug,
				Slug:        slug,
				Name:        m.name,
				Description: m.description,
				Group:       "pay",
				Source:      grant.Source,
				SourceLabel: grant.SourceLabel,
				ExpiresAt:   grant.ExpiresAt,
				Inherited:   grant.Inherited,
				Technical: CapabilityTechnical{
					Slug:      slug,
					Group:     "pay",
					Source:    grant.Source,
					Inherited: grant.Inherited,
				},
			}
			capabilities = append(capabilities, dto)
			held[slug] = dto
		}
	}
	return capabilities
}

// appendImpliedCloudCapabilities publishes cloud:read when the account holds
// cloud:operate. The backend ordering (moduleCapabilitySatisfied) already lets
// cloud:operate pass cloud:read gates, but the console's can(x) is exact-match;
// without this entry a stored cloud:operate grant would hide the /cloud page.
func appendImpliedCloudCapabilities(capabilities []CapabilityDTO) []CapabilityDTO {
	held := make(map[string]CapabilityDTO, len(capabilities))
	for _, cap := range capabilities {
		held[cap.Slug] = cap
	}
	grant, ok := held[capCloudOperate]
	if !ok {
		return capabilities
	}
	if _, exists := held[capCloudRead]; exists {
		return capabilities
	}
	dto := CapabilityDTO{
		Capability:  capCloudRead,
		Slug:        capCloudRead,
		Name:        "查看云资源",
		Description: "只读盘点云主机（UCloud ULightHost / UHost）跨地域列表、规格与 IP",
		Group:       "cloud",
		Source:      grant.Source,
		SourceLabel: grant.SourceLabel,
		ExpiresAt:   grant.ExpiresAt,
		Inherited:   grant.Inherited,
		Technical: CapabilityTechnical{
			Slug:      capCloudRead,
			Group:     "cloud",
			Source:    grant.Source,
			Inherited: grant.Inherited,
		},
	}
	capabilities = append(capabilities, dto)
	return capabilities
}

// payRoleLabel maps an assignment role to its console label.
func payAssignmentRoleLabel(role string) string {
	switch role {
	case "manage":
		return "管理"
	case "operate":
		return "操作"
	case "read":
		return "只读"
	default:
		return "只读"
	}
}

// appendPayAssignmentCapabilities derives per-app capability summaries
// (pay.app:<appid>:<role>) from pay_app_assignments so navigation and can(x)
// follow app assignment without writing synthetic capability_grants rows.
// These summaries are UI/console only and are NOT token scopes.
func (a *api) appendPayAssignmentCapabilities(ctx context.Context, accountID string, capabilities []CapabilityDTO) []CapabilityDTO {
	if a.pay == nil {
		return capabilities
	}
	assignments, err := a.pay.ListAccountAssignments(ctx, accountID)
	if err != nil || len(assignments) == 0 {
		if err != nil {
			a.logger.Warn("pay: derive assignment capabilities failed", "error", err)
		}
		return capabilities
	}
	held := make(map[string]bool, len(capabilities))
	for _, cap := range capabilities {
		held[cap.Slug] = true
	}
	for _, item := range assignments {
		slug := "pay.app:" + item.AppIDPublic + ":" + item.Role
		if held[slug] {
			continue
		}
		name := "交易应用「" + item.Name + "」" + payAssignmentRoleLabel(item.Role)
		capabilities = append(capabilities, CapabilityDTO{
			Capability:  slug,
			Slug:        slug,
			Name:        name,
			Description: "被分配的应用级交易能力摘要（console/can(x) 使用，不作为令牌 scope）",
			Group:       "pay",
			Source:      "pay_assignment",
			SourceLabel: humanize.CapabilitySourceLabel("pay_assignment"),
			Technical: CapabilityTechnical{
				Slug:   slug,
				Group:  "pay",
				Source: "pay_assignment",
			},
		})
	}
	return capabilities
}
