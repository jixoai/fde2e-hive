// Auth flows slice: registration discovery (policy / username availability),
// the two public registration legs (open, invite registration) and the self-service
// password change. The contract source is apps/web/src/lib/api.ts; behaviour
// follows the accounts spec (change hive-account-domains).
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
	"time"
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

	// Seed template ids (migration 0040): customer default / enterprise seat /
	// internal staff default / admin.
	seedTemplateCustomerDefault = "c0000000-0000-4000-8000-000000000001"
	seedTemplateEnterpriseSeat  = "c0000000-0000-4000-8000-000000000002"
	seedTemplateInternalDefault = "c0000000-0000-4000-8000-000000000003"
	seedTemplateAdmin           = "c0000000-0000-4000-8000-000000000004"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type authFlowPolicyResponse struct {
	Mode              string `json:"mode" enum:"open,invite,closed" doc:"当前外部注册模式"`
	Realm             string `json:"realm" enum:"external" doc:"此策略作用于 external 外部客户 realm"`
	UsernamePattern   string `json:"usernamePattern" doc:"用户名正则（与校验器同源）"`
	UsernameMinLength int    `json:"usernameMinLength" doc:"用户名最短长度"`
	UsernameMaxLength int    `json:"usernameMaxLength" doc:"用户名最长长度"`
	InternalMode      string `json:"internalMode" enum:"invite" doc:"内部员工注册策略（仅管理员代开与内部邀请）"`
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
	MustChangePassword bool       `json:"mustChangePassword" doc:"是否需要首登改密"`
}

type authFlowRegisterOutput struct {
	SetCookies []string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）及多账户 hive_accounts Cookie"`
	Body       authFlowRegisterResponse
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
		Summary:     "外部注册策略（当前模式与用户名规则）",
		Description: "公开接口：返回外部客户注册的当前模式（open/invite/closed）与用户名规则；内部员工仅管理员代开与内部邀请，恒不可公网自助注册。",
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
		Description: "公开接口（外部 realm 专用）：策略门 → 用户名/密码校验 → 建 external human 账号 + 客户默认模板能力 + 会话 + register.open 审计（同一事务，审计失败即回滚）。",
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
		Description:      "公开接口：策略门 → 行锁核销邀请码 → 按邀请 realm 建号（internal 邀请建 internal 账号并强制首登改密；external/组织邀请建 external 账号并加入组织）+ 会话 + 核销记录 + 预置能力 + 审计（同一事务）。",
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
		Realm:             "external",
		UsernamePattern:   auth.UsernamePattern.String(),
		UsernameMinLength: auth.UsernameMinLength,
		UsernameMaxLength: auth.UsernameMaxLength,
		InternalMode:      "invite",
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
			WithHint("管理员已将外部注册策略设为「" + authFlowModeLabel(mode) + "」").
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
		created     sqlcgen.CreateAccountRow
		auditFailed bool
	)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		exists, err := q.UsernameExists(ctx, username)
		if err != nil {
			return err
		}
		if exists {
			return errAuthFlowUsernameTaken
		}
		// External registration: realm=external, actor_kind=human, no work
		// mailbox and no account_emails identity; customer default template
		// grants applied.
		created, err = q.CreateAccount(ctx, authFlowCreateAccountParams(username, displayName, passwordHash, "open", "external", "human", false))
		if err != nil {
			return err
		}
		if err := a.applySeedTemplateToAccountTx(ctx, q, created.ID, seedTemplateCustomerDefault, "replace"); err != nil {
			return err
		}
		if _, err := q.InsertSession(ctx, session.InsertParams(prepared, created.ID, meta.IP, meta.UserAgent)); err != nil {
			return err
		}
		if err := authFlowAuditRegister(ctx, q, "register.open", created.ID, username, meta, map[string]any{
			"realm": "external", "actorKind": "human", "templateId": seedTemplateCustomerDefault,
		}); err != nil {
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

	return authFlowRegisterResult(ctx, created, prepared, a, meta, false), nil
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
		created     sqlcgen.CreateAccountRow
		rejection   string
		auditFailed bool
		inviteRealm string
		orgID       string
		templateID  string
		mustChange  bool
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
		inviteRealm = invite.Realm
		if inviteRealm != "internal" && inviteRealm != "external" {
			rejection = "invalid_realm"
			if err := authFlowAuditInviteRegistrationReject(ctx, q, rejection, meta); err != nil {
				auditFailed = true
				return err
			}
			return nil
		}
		orgID = invite.OrgID
		templateID = invite.TemplateID
		mustChange = inviteRealm == "internal"

		// Lock the organization seat count before creating/joining a member.
		if orgID != "" {
			if err := q.LockOrgSeats(ctx, orgID); err != nil {
				return err
			}
			org, orgErr := q.GetOrgByID(ctx, orgID)
			if errors.Is(orgErr, pgx.ErrNoRows) {
				rejection = "org_missing"
				return nil
			}
			if orgErr != nil {
				return orgErr
			}
			if org.Status != "active" {
				rejection = "org_inactive"
				return nil
			}
			limit := defaultSeatLimit
			if org.SeatLimit != nil && *org.SeatLimit > 0 {
				limit = int(*org.SeatLimit)
			}
			seats, err := q.CountOrgActiveSeats(ctx, orgID)
			if err != nil {
				return err
			}
			if int(seats) >= limit {
				rejection = "seats_full"
				return nil
			}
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
		// invalid code cannot burn argon2 CPU.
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

		// Internal invites require a one-time initial password (mustChangePassword
		// + 72h TTL); the registration password is that initial password.
		var expiry *time.Time
		if mustChange {
			exp, expErr := initialPasswordExpiry(ctx, q)
			if expErr != nil {
				return expErr
			}
			expiry = &exp
		}
		created, err = q.CreateAccount(ctx, authFlowCreateAccountParamsWithExpiry(
			username, displayName, passwordHash, "invite", inviteRealm, "human", mustChange, expiry))
		if err != nil {
			return err
		}
		if inviteRealm == "internal" {
			if err := a.applySeedTemplateToAccountTx(ctx, q, created.ID, seedTemplateInternalDefault, "replace"); err != nil {
				return err
			}
		} else {
			if err := a.applySeedTemplateToAccountTx(ctx, q, created.ID, seedTemplateCustomerDefault, "replace"); err != nil {
				return err
			}
		}
		if templateID != "" {
			if _, err := a.applyTemplateToAccountTx(ctx, q, created.ID, templateID, "replace", &meta, nil); err != nil {
				return err
			}
		} else if inviteRealm == "external" && orgID != "" {
			// Organization invite: enterprise seat template on the org grants.
			if err := a.applyTemplateToOrgTx(ctx, q, orgID, seedTemplateEnterpriseSeat, "append"); err != nil {
				return err
			}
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
		if orgID != "" {
			role := "member"
			if inviteRealm == "external" {
				if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{
					OrgID: orgID, AccountID: created.ID, Role: role, InvitedBy: nil,
				}); err != nil {
					return err
				}
			}
		}
		if _, err := q.InsertSession(ctx, session.InsertParams(prepared, created.ID, meta.IP, meta.UserAgent)); err != nil {
			return err
		}
		auditExtra := map[string]any{"inviteId": invite.ID, "realm": inviteRealm}
		if orgID != "" {
			auditExtra["orgId"] = orgID
		}
		if auditErr := authFlowAuditRegister(ctx, q, "invite.redeem", created.ID, username, meta, auditExtra); auditErr != nil {
			auditFailed = true
			return auditErr
		}
		if auditErr := authFlowAuditRegister(ctx, q, "register.invite", created.ID, username, meta, auditExtra); auditErr != nil {
			auditFailed = true
			return auditErr
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errPasswordVerifyBusy):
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
		if rejection == "seats_full" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该组织的成员席位已满").
				WithHint("请联系组织管理员调整席位上限或移除成员").
				WithAction("稍后重试或联系管理员")
		}
		return nil, authFlowInviteRegistrationRejectionError()
	}

	return authFlowRegisterResult(ctx, created, prepared, a, meta, mustChange), nil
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
	if snap.Scoped() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能修改密码").
			WithHint("改密只接受浏览器登录会话").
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
		revokedChat, err = q.RevokeChatSessionsByAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		revokedTokens, err = q.RevokeAllAPITokensForAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		revokedOIDC, err = oidc.RevokeAccountTokens(ctx, q, snap.AccountID, "password_change")
		if err != nil {
			return err
		}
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

// authFlowRegistrationMode reads the stored external registration policy and
// degrades an unknown value to open (the settings writer validates the enum;
// the reader must never brick registration).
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

func authFlowCreateAccountParams(username, displayName, passwordHash, createdVia, realm, actorKind string, mustChange bool) sqlcgen.CreateAccountParams {
	return authFlowCreateAccountParamsWithExpiry(username, displayName, passwordHash, createdVia, realm, actorKind, mustChange, nil)
}

func authFlowCreateAccountParamsWithExpiry(username, displayName, passwordHash, createdVia, realm, actorKind string, mustChange bool, expiry *time.Time) sqlcgen.CreateAccountParams {
	params := sqlcgen.CreateAccountParams{
		Username:                 username,
		DisplayName:              displayName,
		Realm:                    realm,
		ActorKind:                actorKind,
		Role:                     "user",
		MustChangePassword:       mustChange,
		InitialPasswordExpiresAt: pgtype.Timestamptz{},
		CreatedVia:               createdVia,
		CreatedBy:                nil,
		PasswordHash:             passwordHash,
	}
	if expiry != nil {
		params.InitialPasswordExpiresAt = accountTimestamp(*expiry)
	}
	return params
}

func authFlowAccountFromCreateRow(row sqlcgen.CreateAccountRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

func authFlowRegisterResult(ctx context.Context, created sqlcgen.CreateAccountRow, prepared session.PreparedSession, a *api, meta requestMeta, mustChange bool) *authFlowRegisterOutput {
	account := accountDTO(authFlowAccountFromCreateRow(created))
	return &authFlowRegisterOutput{
		SetCookies: a.accountsLoginCookies(ctx, meta, prepared, created.ID),
		Body: authFlowRegisterResponse{
			Account:            account,
			MustChangePassword: mustChange,
		},
	}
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
		Result:    audit.ResultFailed,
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
