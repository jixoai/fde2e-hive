// Auth flows slice: registration discovery (policy / username availability),
// the two public registration legs (open, invite registration) and the self-service
// password change. The contract source is apps/web/src/lib/api.ts; behaviour
// follows the Node implementation in apps/api/src/http/routes/auth.ts.
//
// Every mutating handler commits its business writes (account, credential,
// session, invite registration bookkeeping) and its audit fact inside one db.WithTx call:
// an audit write failure rolls the whole registration/password change back.
package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	authFlowModeOpen   = "open"
	authFlowModeInvite = "invite"
	authFlowModeClosed = "closed"

	// The login request bound from the Node contract; change-password accepts
	// an over-long current password rather than rejecting it as malformed on
	// the way to a 401.
	authFlowOldPasswordMaxLength = 256
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type authFlowPolicyResponse struct {
	Mode              string `json:"mode" enum:"open,invite,closed" doc:"当前注册模式"`
	UsernamePattern   string `json:"usernamePattern" doc:"用户名正则（与校验器同源）"`
	UsernameMinLength int    `json:"usernameMinLength" doc:"用户名最短长度"`
	UsernameMaxLength int    `json:"usernameMaxLength" doc:"用户名最长长度"`
}

type authFlowPolicyOutput struct {
	Body authFlowPolicyResponse
}

type authFlowUsernameAvailableInput struct {
	Username string `query:"username" required:"true" doc:"待预检用户名（未规范化值亦可）"`
}

type authFlowUsernameAvailableResponse struct {
	Username  string  `json:"username" doc:"规范化后的用户名"`
	Available bool    `json:"available" doc:"是否可用"`
	Reason    *string `json:"reason" nullable:"true" doc:"不可用原因：format/reserved/taken；可用时为 null"`
}

type authFlowUsernameAvailableOutput struct {
	Body authFlowUsernameAvailableResponse
}

type authFlowRegisterOpenInput struct {
	Body struct {
		Username    string  `json:"username" doc:"用户名（3-30 位小写字母或数字）"`
		Password    string  `json:"password" doc:"密码（10-128 位）"`
		DisplayName *string `json:"displayName,omitempty" doc:"显示名（缺省＝用户名，最多 64 字符）"`
	}
}

type authFlowRegisterInviteRegistrationInput struct {
	Body struct {
		Username    string  `json:"username" doc:"用户名（3-30 位小写字母或数字）"`
		Password    string  `json:"password" doc:"密码（10-128 位）"`
		DisplayName *string `json:"displayName,omitempty" doc:"显示名（缺省＝用户名，最多 64 字符）"`
		InviteCode  string  `json:"inviteCode" doc:"邀请码"`
	}
}

type authFlowRegisterResponse struct {
	Account            AccountDTO `json:"account" doc:"新账号快照"`
	MustChangePassword bool       `json:"mustChangePassword" doc:"注册账号永不需要强制改密"`
}

type authFlowRegisterOutput struct {
	SetCookie string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）"`
	Body      authFlowRegisterResponse
}

type authFlowChangePasswordInput struct {
	Body struct {
		OldPassword string `json:"oldPassword" doc:"当前密码"`
		NewPassword string `json:"newPassword" doc:"新密码（10-128 位，不得与当前密码相同）"`
	}
}

type authFlowChangePasswordResponse struct {
	OK                 bool `json:"ok" doc:"是否成功"`
	MustChangePassword bool `json:"mustChangePassword" doc:"改密后强改密旗标恒为 false"`
}

type authFlowChangePasswordOutput struct {
	Body authFlowChangePasswordResponse
}

// ---------------------------------------------------------------------------
// Registration
// ---------------------------------------------------------------------------

func registerAuthFlows(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-registration-policy",
		Method:      http.MethodGet,
		Path:        "/api/auth/registration-policy",
		Summary:     "注册策略（当前模式与用户名规则）",
		Description: "公开接口：返回管理员配置的注册模式（open/invite/closed）与用户名规则。模式缺失或非法时按 open 降级（与 Node 契约一致）。",
		Tags:        []string{"auth"},
		Errors:      []int{500, 503},
	}, a.authFlowPolicy)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-username-availability",
		Method:      http.MethodGet,
		Path:        "/api/auth/username-available",
		Summary:     "用户名可用性预检",
		Description: "公开接口：按同一用户名校验器返回 format/reserved/taken；可用时 reason 为 null。已存在的半开账号同样占名。",
		Tags:        []string{"auth"},
		Errors:      []int{500, 503},
		// The contract treats a missing/empty username as a format failure
		// (reason=format), not as a framework 422.
		SkipValidateParams: true,
	}, a.authFlowUsernameAvailable)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-register-open",
		Method:      http.MethodPost,
		Path:        "/api/auth/register/open",
		Summary:     "开放注册（建号即会话）",
		Description: "公开接口：策略门 → 用户名/密码校验 → 建号 + 会话 + register.open 审计（同一事务，审计失败即回滚）。",
		Tags:        []string{"auth"},
		Errors:      []int{400, 403, 409, 500, 503},
		// Field-level validation is done in the handler so every policy
		// failure is a 400 E_VALIDATION with a field location (Node parity),
		// while huma keeps the schema shape in OpenAPI.
		SkipValidateBody: true,
	}, a.authFlowRegisterOpen)

	huma.Register(humaAPI, huma.Operation{
		OperationID:      "auth-register-invite",
		Method:           http.MethodPost,
		Path:             "/api/auth/register/invite",
		Summary:          "邀请注册（消耗邀请码）",
		Description:      "公开接口：策略门 → 行锁核销邀请码 → 建号 + 会话 + 核销记录 + 预置能力 + 审计（同一事务）。四态拒绝对外统一文案防枚举。",
		Tags:             []string{"auth"},
		Errors:           []int{400, 403, 409, 500, 503},
		SkipValidateBody: true,
	}, a.authFlowRegisterInviteRegistration)

	huma.Register(humaAPI, huma.Operation{
		OperationID:      "auth-password-change",
		Method:           http.MethodPost,
		Path:             "/api/auth/password",
		Summary:          "修改密码（吊销他端会话；清强改密旗标）",
		Description:      "需浏览器会话（强改密门放行）。校验旧密码 → 轮换凭证 → 保留当前会话并吊销同账号其它会话 → password.change 审计（同一事务）。机器凭据不可改密。",
		Tags:             []string{"auth"},
		Errors:           []int{400, 401, 403, 409, 500, 503},
		SkipValidateBody: true,
	}, a.authFlowChangePassword)
}

func (a *api) authFlowPolicy(ctx context.Context, _ *struct{}) (*authFlowPolicyOutput, error) {
	mode, apiErr := a.authFlowRegistrationMode(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	return &authFlowPolicyOutput{Body: authFlowPolicyResponse{
		Mode:              mode,
		UsernamePattern:   auth.UsernamePattern.String(),
		UsernameMinLength: auth.UsernameMinLength,
		UsernameMaxLength: auth.UsernameMaxLength,
	}}, nil
}

func (a *api) authFlowUsernameAvailable(ctx context.Context, in *authFlowUsernameAvailableInput) (*authFlowUsernameAvailableOutput, error) {
	username, err := auth.ValidateUsername(in.Username)
	if err != nil {
		reason := "format"
		var uerr *auth.UsernameError
		if errors.As(err, &uerr) && uerr.Reason == "reserved" {
			reason = "reserved"
		}
		return &authFlowUsernameAvailableOutput{Body: authFlowUsernameAvailableResponse{
			Username:  auth.NormalizeUsername(in.Username),
			Available: false,
			Reason:    &reason,
		}}, nil
	}

	taken, dbErr := a.queries.UsernameExists(ctx, username)
	if dbErr != nil {
		return nil, internalError(a.logger, "check username availability", dbErr)
	}
	if taken {
		reason := "taken"
		return &authFlowUsernameAvailableOutput{Body: authFlowUsernameAvailableResponse{
			Username:  username,
			Available: false,
			Reason:    &reason,
		}}, nil
	}
	return &authFlowUsernameAvailableOutput{Body: authFlowUsernameAvailableResponse{
		Username:  username,
		Available: true,
		Reason:    nil,
	}}, nil
}

func (a *api) authFlowRegisterOpen(ctx context.Context, in *authFlowRegisterOpenInput) (*authFlowRegisterOutput, error) {
	mode, apiErr := a.authFlowRegistrationMode(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if mode != authFlowModeOpen {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "当前未开放注册").
			WithHint("管理员已将注册策略设为「" + authFlowModeLabel(mode) + "」").
			WithAction("请联系管理员获取邀请码")
	}

	username, displayName, apiErr := authFlowValidateRegistration(in.Body.Username, in.Body.Password, in.Body.DisplayName)
	if apiErr != nil {
		return nil, apiErr
	}

	passwordHash, err := a.hashPassword(ctx, in.Body.Password)
	if err != nil {
		if busyErr := passwordVerifyBusyErrorFrom(err, "注册请求过于频繁，请稍后再试"); busyErr != nil {
			return nil, busyErr
		}
		return nil, internalError(a.logger, "hash registration password", err)
	}
	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint registration session", err)
	}
	meta := requestMetaFrom(ctx)

	var (
		created      sqlcgen.CreateAccountRow
		primaryEmail string
		auditFailed  bool
	)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		exists, err := q.UsernameExists(ctx, username)
		if err != nil {
			return err
		}
		if exists {
			return errAuthFlowUsernameTaken
		}
		created, err = q.CreateAccount(ctx, authFlowCreateAccountParams(username, displayName, passwordHash, "open"))
		if err != nil {
			return err
		}
		primaryEmail, err = a.insertRegistrationEmail(ctx, q, created.ID, username)
		if err != nil {
			return err
		}
		if _, err := q.InsertSession(ctx, session.InsertParams(prepared, created.ID, meta.IP, meta.UserAgent)); err != nil {
			return err
		}
		if err := authFlowAuditRegister(ctx, q, "register.open", created.ID, username, meta, nil); err != nil {
			auditFailed = true
			return err
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errAuthFlowUsernameTaken), authFlowIsUniqueViolation(err):
			return nil, authFlowUsernameTakenError()
		case auditFailed:
			return nil, authFlowAuditFailureError()
		default:
			return nil, internalError(a.logger, "register open account", err)
		}
	}

	return authFlowRegisterResult(created, prepared, a, primaryEmail), nil
}

func (a *api) authFlowRegisterInviteRegistration(ctx context.Context, in *authFlowRegisterInviteRegistrationInput) (*authFlowRegisterOutput, error) {
	mode, apiErr := a.authFlowRegistrationMode(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if mode != authFlowModeInvite {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "当前未开放邀请注册").
			WithHint("管理员已将注册策略设为「" + authFlowModeLabel(mode) + "」").
			WithAction("请联系管理员确认注册方式")
	}

	username, displayName, apiErr := authFlowValidateRegistration(in.Body.Username, in.Body.Password, in.Body.DisplayName)
	if apiErr != nil {
		return nil, apiErr
	}
	inviteCode, apiErr := authFlowValidateInviteCode(in.Body.InviteCode)
	if apiErr != nil {
		return nil, apiErr
	}
	codeHash := authFlowInviteCodeHash(inviteCode)

	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint registration session", err)
	}
	meta := requestMetaFrom(ctx)

	var (
		created      sqlcgen.CreateAccountRow
		rejection    string
		primaryEmail string
		auditFailed  bool
	)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		invite, err := q.GetInviteRegistrationByCodeHashForUpdate(ctx, codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			rejection = "not_found"
			if err := authFlowAuditInviteRegistrationReject(ctx, q, rejection, meta); err != nil {
				auditFailed = true
				return err
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch invite.DerivedStatus {
		case "revoked", "expired", "exhausted":
			rejection = invite.DerivedStatus
			if err := authFlowAuditInviteRegistrationReject(ctx, q, rejection, meta); err != nil {
				auditFailed = true
				return err
			}
			return nil
		}

		if _, err := q.IncrementInviteRegistrationUsedCount(ctx, invite.ID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// Lost a concurrent redemption despite the row lock; the
				// conditional UPDATE is the second guard.
				rejection = "exhausted"
				if err := authFlowAuditInviteRegistrationReject(ctx, q, rejection, meta); err != nil {
					auditFailed = true
					return err
				}
				return nil
			}
			return err
		}

		// Password hashing happens after the invite proves usable, so an
		// invalid code cannot burn argon2 CPU; the row lock is held for the
		// same span the Node hook does (lock -> create). The hash itself runs
		// behind the shared argon2 gate.
		passwordHash, err := a.hashPassword(ctx, in.Body.Password)
		if err != nil {
			return err
		}
		exists, err := q.UsernameExists(ctx, username)
		if err != nil {
			return err
		}
		if exists {
			return errAuthFlowUsernameTaken
		}
		created, err = q.CreateAccount(ctx, authFlowCreateAccountParams(username, displayName, passwordHash, "invite"))
		if err != nil {
			return err
		}
		primaryEmail, err = a.insertRegistrationEmail(ctx, q, created.ID, username)
		if err != nil {
			return err
		}
		if err := q.InsertInviteRegistrationRedemption(ctx, sqlcgen.InsertInviteRegistrationRedemptionParams{
			InviteRegistrationID: invite.ID,
			AccountID:            created.ID,
			Ip:                   meta.IP,
		}); err != nil {
			return err
		}
		if _, err := q.InsertInviteRegistrationGrants(ctx, sqlcgen.InsertInviteRegistrationGrantsParams{
			AccountID:            created.ID,
			InviteRegistrationID: invite.ID,
		}); err != nil {
			return err
		}
		if _, err := q.InsertSession(ctx, session.InsertParams(prepared, created.ID, meta.IP, meta.UserAgent)); err != nil {
			return err
		}
		if err := authFlowAuditRegister(ctx, q, "invite.redeem", created.ID, username, meta, map[string]any{
			"inviteId": invite.ID,
		}); err != nil {
			auditFailed = true
			return err
		}
		if err := authFlowAuditRegister(ctx, q, "register.invite", created.ID, username, meta, nil); err != nil {
			auditFailed = true
			return err
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errPasswordVerifyBusy):
			// The argon2 slot was occupied: the transaction rolled back before
			// any account write, so answer the shared 429 retry contract.
			return nil, passwordVerifyBusyError("注册请求过于频繁，请稍后再试")
		case errors.Is(err, errAuthFlowUsernameTaken), authFlowIsUniqueViolation(err):
			return nil, authFlowUsernameTakenError()
		case auditFailed:
			return nil, authFlowAuditFailureError()
		default:
			return nil, internalError(a.logger, "register invite account", err)
		}
	}
	if rejection != "" {
		return nil, authFlowInviteRegistrationRejectionError()
	}

	return authFlowRegisterResult(created, prepared, a, primaryEmail), nil
}

// ---------------------------------------------------------------------------
// Password change
// ---------------------------------------------------------------------------

func (a *api) authFlowChangePassword(ctx context.Context, in *authFlowChangePasswordInput) (*authFlowChangePasswordOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	// Machine credentials are not a password owner: a PAT cannot rotate the
	// password (and the forced-change gate does not exempt tokens either).
	if snap.Machine() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能修改密码").
			WithHint("改密只接受浏览器会话").
			WithAction("请在控制台登录后修改密码")
	}

	oldPassword := in.Body.OldPassword
	newPassword := in.Body.NewPassword
	if n := utf8.RuneCountInString(oldPassword); n == 0 || n > authFlowOldPasswordMaxLength {
		return nil, authFlowValidationError("请输入当前密码", "body.oldPassword")
	}
	if err := auth.ValidatePasswordPolicy(newPassword); err != nil {
		return nil, authFlowValidationError("新密码须为 10-128 位", "body.newPassword")
	}
	if newPassword == oldPassword {
		return nil, authFlowPasswordSameError()
	}

	credential, err := a.queries.GetPasswordCredential(ctx, snap.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, authFlowInvalidOldPasswordError()
	}
	if err != nil {
		return nil, internalError(a.logger, "load password credential", err)
	}
	// Both verifications and the new hash run behind the shared argon2 gate,
	// one acquire/release each: an interactive request must never hold the
	// single slot across the transaction. A busy slot is a 429, never a
	// credential failure ("当前密码不正确") or a silent same-password pass.
	valid, verifyErr := a.verifyPassword(ctx, oldPassword, credential.PasswordHash)
	if busyErr := passwordVerifyBusyErrorFrom(verifyErr, "密码校验繁忙，请稍后再试"); busyErr != nil {
		return nil, busyErr
	}
	if verifyErr != nil {
		a.logger.Error("stored password hash is malformed", "error", verifyErr, "account_id", snap.AccountID)
		valid = false
	}
	if !valid {
		return nil, authFlowInvalidOldPasswordError()
	}
	// Same-password guard beyond string equality: a differently encoded but
	// equal value must not satisfy the forced-change gate. A busy slot here is
	// also a 429: silently treating it as "not the same password" would let a
	// caller past the guard on an unverified comparison.
	same, sameErr := a.verifyPassword(ctx, newPassword, credential.PasswordHash)
	if busyErr := passwordVerifyBusyErrorFrom(sameErr, "密码校验繁忙，请稍后再试"); busyErr != nil {
		return nil, busyErr
	}
	if sameErr == nil && same {
		return nil, authFlowPasswordSameError()
	}

	newHash, err := a.hashPassword(ctx, newPassword)
	if err != nil {
		if busyErr := passwordVerifyBusyErrorFrom(err, "密码校验繁忙，请稍后再试"); busyErr != nil {
			return nil, busyErr
		}
		return nil, internalError(a.logger, "hash new password", err)
	}
	meta := requestMetaFrom(ctx)

	var (
		revokedSessions     int64
		revokedTokens       int64
		revokedOIDC         int64
		revokedMemberTokens int64
		revokedChat         int64
		auditFailed         bool
	)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		// Optimistic guard: the verification above ran outside the
		// transaction; a concurrent rotation must not be silently overwritten.
		current, err := q.GetPasswordCredential(ctx, snap.AccountID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errAuthFlowCredentialChanged
		}
		if err != nil {
			return err
		}
		if current.PasswordHash != credential.PasswordHash {
			return errAuthFlowCredentialChanged
		}
		if _, err := q.UpdatePassword(ctx, sqlcgen.UpdatePasswordParams{
			AccountID:    snap.AccountID,
			PasswordHash: newHash,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errAuthFlowCredentialChanged
			}
			return err
		}
		// A password rotation must also burn pending email login/reset codes;
		// otherwise an OTP issued before the change survives it.
		if _, err := q.ConsumeEmailLoginCodesForAccount(ctx, snap.AccountID); err != nil {
			return err
		}
		revokedSessions, err = q.DeleteOtherSessionsByAccount(ctx, sqlcgen.DeleteOtherSessionsByAccountParams{
			AccountID:     snap.AccountID,
			KeepTokenHash: snap.TokenHash,
		})
		if err != nil {
			return err
		}
		// Chat site Bearer tokens are separate from the Hive console session;
		// a credential rotation must invalidate all of them (the current chat
		// page re-authenticates with the new password).
		revokedChat, err = q.RevokeChatSessionsByAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		// Credential rotation must also invalidate machine credentials;
		// otherwise a stolen PAT survives the password change.
		revokedTokens, err = q.RevokeAllAPITokensForAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		// A credential rotation must also invalidate OIDC access/refresh tokens
		// (change feat-hive-oidc-provider: revocation target <= 5 minutes; this
		// makes it immediate).
		revokedOIDC, err = oidc.RevokeAccountTokens(ctx, q, snap.AccountID, "password_change")
		if err != nil {
			return err
		}
		// Token API member device tokens are credentials and must die with the
		// password rotation too (the member WS bind also rejects stale tokens).
		revokedMemberTokens, err = q.DeleteTokenAPIMemberTokensByAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		if err := audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: snap.Account.Username,
			EventType: "password.change",
			Summary:   audit.Summary("password.change", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta: map[string]any{
				"revokedSessions":     revokedSessions,
				"revokedChatSessions": revokedChat,
				"revokedApiTokens":    revokedTokens,
				"revokedOidcTokens":   revokedOIDC,
				"revokedMemberTokens": revokedMemberTokens,
			},
		}); err != nil {
			auditFailed = true
			return err
		}
		if revokedTokens > 0 {
			// Revocation fact row (accounts spec): ids are not exposed by the
			// bulk query, so the count is recorded instead.
			if err := audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID,
				ActorName: snap.Account.Username,
				EventType: "token.revoke",
				Summary:   audit.Summary("token.revoke", ""),
				Severity:  audit.SeverityInfo,
				IP:        meta.IP,
				UserAgent: meta.UserAgent,
				Meta:      map[string]any{"reason": "password_change", "count": revokedTokens},
			}); err != nil {
				auditFailed = true
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errAuthFlowCredentialChanged) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "密码已在其他会话被修改，请重新登录").
			WithAction("请重新登录后重试")
	}
	if err != nil {
		if auditFailed {
			return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "修改密码失败，请稍后重试").
				WithHint("本次改密未能写入审计，密码未变更")
		}
		return nil, internalError(a.logger, "change password", err)
	}

	// Credentials rotated: terminate live Token API member WebSockets now.
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(snap.AccountID, "密码已变更，请重新登录")
	}
	// Best effort, after the password rotation is durable.
	a.syncMailboxPassword(ctx, snap.AccountID, snap.Account.Username, newPassword)
	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(snap.AccountID, "")
	}

	return &authFlowChangePasswordOutput{Body: authFlowChangePasswordResponse{
		OK:                 true,
		MustChangePassword: false,
	}}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

var (
	errAuthFlowUsernameTaken     = errors.New("auth flows: username already taken")
	errAuthFlowCredentialChanged = errors.New("auth flows: password credential rotated concurrently")
)

// authFlowModeLabel renders the raw registration mode for user-facing hints.
func authFlowModeLabel(mode string) string {
	switch mode {
	case authFlowModeOpen:
		return "开放注册"
	case authFlowModeInvite:
		return "邀请注册"
	case authFlowModeClosed:
		return "关闭注册"
	default:
		return mode
	}
}

// authFlowRegistrationMode reads the stored policy and degrades an unknown
// value to open, matching the Node accessor (the settings writer validates the
// enum; the reader must never brick registration).
func (a *api) authFlowRegistrationMode(ctx context.Context) (string, *apierr.Error) {
	row, err := a.queries.GetAuthSettings(ctx)
	if err != nil {
		return "", internalError(a.logger, "load auth settings", err)
	}
	switch row.RegistrationMode {
	case authFlowModeOpen, authFlowModeInvite, authFlowModeClosed:
		return row.RegistrationMode, nil
	default:
		return authFlowModeOpen, nil
	}
}

func authFlowValidateRegistration(rawUsername, password string, displayName *string) (username, name string, apiErr *apierr.Error) {
	username, apiErr = authFlowValidateUsername(rawUsername)
	if apiErr != nil {
		return "", "", apiErr
	}
	if err := auth.ValidatePasswordPolicy(password); err != nil {
		return "", "", authFlowValidationError("密码须为 10-128 位", "body.password")
	}

	name = username
	if displayName != nil {
		trimmed := strings.TrimSpace(*displayName)
		if trimmed != "" {
			if utf8.RuneCountInString(trimmed) > 64 {
				return "", "", authFlowValidationError("显示名过长（最多 64 个字符）", "body.displayName")
			}
			if authFlowContainsControlCharacters(trimmed) {
				return "", "", authFlowValidationError("显示名包含非法字符", "body.displayName")
			}
			name = trimmed
		}
	}
	return username, name, nil
}

func authFlowValidateUsername(raw string) (string, *apierr.Error) {
	username, err := auth.ValidateUsername(raw)
	if err == nil {
		return username, nil
	}
	var uerr *auth.UsernameError
	if errors.As(err, &uerr) && uerr.Reason == "reserved" {
		return "", authFlowValidationError("该用户名被系统保留，请更换", "body.username")
	}
	return "", authFlowValidationError("用户名须为 3-30 位小写字母或数字（不支持符号与中文）", "body.username")
}

func authFlowValidateInviteCode(raw string) (string, *apierr.Error) {
	if authFlowContainsControlCharacters(raw) {
		return "", authFlowValidationError("邀请码包含非法字符", "body.inviteCode")
	}
	code := strings.TrimSpace(raw)
	if code == "" {
		return "", authFlowValidationError("请输入邀请码", "body.inviteCode")
	}
	if utf8.RuneCountInString(code) > 64 {
		return "", authFlowValidationError("邀请码过长", "body.inviteCode")
	}
	return code, nil
}

// authFlowNormalizeInviteCode mirrors the Node normalization
// (trim, uppercase, whitespace/underscore -> "-", collapse, trim edge dashes).
// The database stores sha256(normalized code), so creation and redemption must
// agree on this canonical form.
func authFlowNormalizeInviteCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if unicode.IsSpace(r) || r == '_' {
			b.WriteByte('-')
			continue
		}
		b.WriteRune(r)
	}
	normalized := b.String()
	for strings.Contains(normalized, "--") {
		normalized = strings.ReplaceAll(normalized, "--", "-")
	}
	return strings.Trim(normalized, "-")
}

func authFlowInviteCodeHash(raw string) string {
	sum := sha256.Sum256([]byte(authFlowNormalizeInviteCode(raw)))
	return hex.EncodeToString(sum[:])
}

func authFlowContainsControlCharacters(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func authFlowCreateAccountParams(username, displayName, passwordHash, createdVia string) sqlcgen.CreateAccountParams {
	return sqlcgen.CreateAccountParams{
		Username:                 username,
		DisplayName:              displayName,
		Kind:                     "personal",
		ParentAccountID:          nil,
		Role:                     "user",
		MustChangePassword:       false,
		InitialPasswordExpiresAt: pgtype.Timestamptz{}, // NULL: self-registered accounts have no initial-password TTL
		CreatedVia:               createdVia,
		CreatedBy:                nil,
		PasswordHash:             passwordHash,
	}
}

func authFlowAccountFromCreateRow(row sqlcgen.CreateAccountRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Kind:                     row.Kind,
		ParentAccountID:          row.ParentAccountID,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

func authFlowRegisterResult(created sqlcgen.CreateAccountRow, prepared session.PreparedSession, a *api, primaryEmail string) *authFlowRegisterOutput {
	account := accountDTO(authFlowAccountFromCreateRow(created))
	account.Email = primaryEmail
	return &authFlowRegisterOutput{
		SetCookie: a.sessions.Cookie(prepared.Token, prepared.ExpiresAt),
		Body: authFlowRegisterResponse{
			Account:            account,
			MustChangePassword: false,
		},
	}
}

// insertRegistrationEmail writes username@<mail-domain> as the new account's
// primary identity. It is best effort by design: when the address is already
// reserved (mailbox/alias/another identity) registration still succeeds, and a
// later mailbox creation can upgrade the identity.
func (a *api) insertRegistrationEmail(ctx context.Context, q *sqlcgen.Queries, accountID, username string) (string, error) {
	address := username + "@" + a.mailDomain
	inserted, err := q.InsertAccountEmailIfFree(ctx, sqlcgen.InsertAccountEmailIfFreeParams{
		AccountID:  accountID,
		Address:    address,
		Source:     "registration",
		IsPrimary:  true,
		VerifiedAt: pgtype.Timestamptz{},
	})
	if err != nil {
		return "", err
	}
	if inserted == 0 {
		return "", nil
	}
	return address, nil
}

// authFlowAuditRegister writes a registration-side audit fact through the
// caller's transaction handle.
func authFlowAuditRegister(ctx context.Context, q *sqlcgen.Queries, eventType, accountID, username string, meta requestMeta, extra map[string]any) error {
	metaFields := map[string]any{"username": username}
	for k, v := range extra {
		metaFields[k] = v
	}
	return audit.Insert(ctx, q, audit.Event{
		AccountID: &accountID,
		ActorName: username,
		EventType: eventType,
		Summary:   audit.Summary(eventType, ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      metaFields,
	})
}

// authFlowAuditInviteRegistrationReject records one rejection fact. The four rejection
// states share one event type and differ only in meta.reason; the plaintext
// code is never persisted.
func authFlowAuditInviteRegistrationReject(ctx context.Context, q *sqlcgen.Queries, reason string, meta requestMeta) error {
	return audit.Insert(ctx, q, audit.Event{
		EventType: "invite.reject",
		Summary:   audit.Summary("invite.reject", reason),
		Severity:  audit.SeverityWarning,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"reason": reason},
	})
}

func authFlowIsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// --- error constructors (one shape per failure, reused by every leg) ---

func authFlowValidationError(message, location string) *apierr.Error {
	e := apierr.New(http.StatusBadRequest, apierr.CodeValidation, message)
	if location != "" {
		e = e.WithDetails(apierr.Detail{Message: message, Location: location})
	}
	return e
}

func authFlowUsernameTakenError() *apierr.Error {
	return apierr.New(http.StatusConflict, apierr.CodeConflict, "该用户名已被占用，请更换").
		WithHint("用户名全局唯一（含已停用账号）").
		WithAction("请更换用户名后重试")
}

func authFlowInviteRegistrationRejectionError() *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邀请码无效或不可用").
		WithHint("邀请码可能不存在、已吊销、已过期或已用尽").
		WithAction("请向管理员确认邀请码")
}

func authFlowInvalidOldPasswordError() *apierr.Error {
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "当前密码不正确").
		WithAction("请重新输入当前密码")
}

func authFlowPasswordSameError() *apierr.Error {
	return authFlowValidationError("新密码不能与当前密码相同", "body.newPassword")
}

func authFlowAuditFailureError() *apierr.Error {
	return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "注册失败，请稍后重试").
		WithHint("本次注册未能写入审计，账号未创建")
}

func init() { registerAPISlice("auth-flows", registerAuthFlows) }
