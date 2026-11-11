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
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type loginInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"64" doc:"用户名（大小写不敏感）"`
		Password string `json:"password" minLength:"1" maxLength:"256" doc:"密码（只在请求体中出现，不写入日志/审计）"`
	}
}

type loginResponse struct {
	Account            AccountDTO `json:"account" doc:"当前账号快照"`
	MustChangePassword bool       `json:"mustChangePassword" doc:"是否需要先修改初始密码"`
}

type loginOutput struct {
	// A string header keeps the OpenAPI header schema trivial; the value is
	// exactly http.Cookie.String() output.
	SetCookie string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）"`
	Body      loginResponse
}

type meResponse struct {
	Account            AccountDTO      `json:"account"`
	Capabilities       []CapabilityDTO `json:"capabilities"`
	MustChangePassword bool            `json:"mustChangePassword"`
}

type meOutput struct {
	Body meResponse
}

type logoutResponse struct {
	OK bool `json:"ok" doc:"登出总是成功（幂等）"`
}

type logoutOutput struct {
	SetCookie string `header:"Set-Cookie" doc:"清除 hive_session 的 Cookie"`
	Body      logoutResponse
}

func registerAuth(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-login",
		Method:      http.MethodPost,
		Path:        "/api/auth/login",
		Summary:     "用户名密码登录并建立会话",
		Description: "校验 argon2id 密码凭证；成功时在同一事务中写入会话与 login.ok 审计，审计写入失败则整体回滚（fail-closed）。",
		Tags:        []string{"auth"},
		Errors:      []int{401, 403, 422, 500, 503},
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
		Description: "幂等：会话不存在时仍清除 Cookie。会话存在时在同一事务中删除会话与写入 logout 审计。",
		Tags:        []string{"auth"},
		Errors:      []int{500, 503},
	}, a.logout)
}

func (a *api) login(ctx context.Context, in *loginInput) (*loginOutput, error) {
	meta := requestMetaFrom(ctx)
	username := auth.NormalizeUsername(in.Body.Username)

	row, err := a.queries.GetAccountByUsername(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		// Equalize timing with the found-account path so username existence is
		// not observable through response latency.
		_, _ = auth.VerifyPassword(dummyPasswordHash(), in.Body.Password)
		if auditErr := a.auditLoginFailure(ctx, nil, username, "invalid_credentials", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}
	if err != nil {
		return nil, internalError(a.logger, "load account for login", err)
	}

	valid, verifyErr := auth.VerifyPassword(row.PasswordHash, in.Body.Password)
	if verifyErr != nil {
		a.logger.Error("stored password hash is malformed", "error", verifyErr, "account_id", row.ID)
		valid = false
	}
	if !valid {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, username, "invalid_credentials", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "用户名或密码错误")
	}

	if row.Status == "banned" {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, username, "banned", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusForbidden, apierr.CodeAccountBanned, "账号已被禁用，请联系管理员")
	}

	if row.CredentialExpiresAt.Valid && row.CredentialExpiresAt.Time.Before(time.Now()) {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, username, "initial_password_expired", meta); auditErr != nil {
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
		ActorName: row.Username,
		EventType: "login.ok",
		Summary:   audit.Summary("login.ok", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"username": row.Username},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to issue a session", "error", err, "account_id", row.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit login transaction", err)
	}

	account := accountFromLoginRow(row)
	return &loginOutput{
		SetCookie: a.sessions.Cookie(prepared.Token, prepared.ExpiresAt),
		Body: loginResponse{
			Account:            accountDTO(account),
			MustChangePassword: account.MustChangePassword,
		},
	}, nil
}

// auditLoginFailure writes login.fail with the caller's transaction-free
// handle. A failed audit write turns the login response into a 5xx: the
// product invariant is "no login happens without an audit fact".
func (a *api) auditLoginFailure(ctx context.Context, accountID *string, username, reason string, meta requestMeta) *apierr.Error {
	err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID: accountID,
		ActorName: username,
		EventType: "login.fail",
		Summary:   audit.Summary("login.fail", reason),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"username": username, "reason": reason},
	})
	if err != nil {
		a.logger.Error("audit write failed for login failure", "error", err, "username", username)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录结果未能写入审计")
	}
	return nil
}

func (a *api) me(ctx context.Context, _ *struct{}) (*meOutput, error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		// Defensive: the session middleware should have rejected the request.
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录")
	}

	rows, err := a.queries.ListEffectiveCapabilities(ctx, sqlcgen.ListEffectiveCapabilitiesParams{
		AccountID:       snap.AccountID,
		ParentAccountID: nullableString(snap.Account.ParentAccountID),
	})
	if err != nil {
		return nil, internalError(a.logger, "list effective capabilities", err)
	}

	return &meOutput{Body: meResponse{
		Account:            accountDTO(snap.Account),
		Capabilities:       capabilityDTOs(rows),
		MustChangePassword: snap.Account.MustChangePassword,
	}}, nil
}

func (a *api) logout(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
	out := &logoutOutput{
		SetCookie: a.sessions.ClearCookie(),
		Body:      logoutResponse{OK: true},
	}

	snap, ok := SessionFromContext(ctx)
	if !ok {
		// Idempotent logout: no session, just clear the cookie.
		return out, nil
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
		IP:        requestMetaFrom(ctx).IP,
		UserAgent: requestMetaFrom(ctx).UserAgent,
		Meta:      map[string]any{"username": snap.Account.Username},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to log out", "error", err, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登出失败，请稍后重试").
			WithHint("本次登出未能写入审计")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit logout transaction", err)
	}
	return out, nil
}
