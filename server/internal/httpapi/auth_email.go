// Email identity auth slice: password login by email, one-time-code login and
// email-owned password reset.
//
// Contract (change feat-hive-email-identity):
//   - POST /api/auth/email/start          always 202 for valid input (anti-enumeration)
//   - POST /api/auth/email/verify         creates a session only for an active account+email
//   - POST /api/auth/password/email/start always 202 for valid input
//   - POST /api/auth/password/email/verify proves ownership, then rotates the password
//
// Verification codes are 6 digits, valid for 10 minutes, single-use, at most
// 5 attempts, and limited to 5 sends per email+IP per hour. Only an HMAC-SHA256
// digest is stored; the plaintext code exists only in the outgoing message and
// MUST NOT be logged or audited.
package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/systemmail"
)

const (
	emailCodePurposeLogin = "login"
	emailCodePurposeReset = "reset"

	emailCodeTTLSeconds  = 600
	emailCodeTTL         = emailCodeTTLSeconds * time.Second
	emailCodeMaxAttempts = 5
	emailCodeLength      = 6
)

func init() { registerAPISlice("auth-email", registerAuthEmail) }

func registerAuthEmail(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "auth-email-start",
		Method:        http.MethodPost,
		Path:          "/api/auth/email/start",
		Summary:       "发送邮箱登录验证码（始终 202）",
		Description:   "生成 6 位验证码并经 Stalwart 本地投递；无论邮箱是否绑定账号均返回 202，防枚举。每邮箱+IP 每小时最多 5 次，超限 429。",
		Tags:          []string{"auth"},
		Errors:        []int{400, 429, 500, 503},
		DefaultStatus: http.StatusAccepted,
	}, a.authEmailStart)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-email-verify",
		Method:      http.MethodPost,
		Path:        "/api/auth/email/verify",
		Summary:     "邮箱验证码登录",
		Description: "校验最新未消费验证码：10 分钟有效、最多 5 次尝试、单次消费；仅 account 与 account_email 均为 active 时建立会话。失败统一 401。",
		Tags:        []string{"auth"},
		Errors:      []int{400, 401, 500, 503},
	}, a.authEmailVerify)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "auth-password-email-start",
		Method:        http.MethodPost,
		Path:          "/api/auth/password/email/start",
		Summary:       "发送邮箱找回密码验证码（始终 202）",
		Description:   "与登录验证码相同的安全参数与限流；无论邮箱是否绑定账号均返回 202。",
		Tags:          []string{"auth"},
		Errors:        []int{400, 429, 500, 503},
		DefaultStatus: http.StatusAccepted,
	}, a.authPasswordEmailStart)

	huma.Register(humaAPI, huma.Operation{
		OperationID:      "auth-password-email-verify",
		Method:           http.MethodPost,
		Path:             "/api/auth/password/email/verify",
		Summary:          "邮箱验证码重置密码",
		Description:      "验证邮箱所有权后设置新密码；吊销该账号全部旧会话与 API 令牌，并写审计。",
		Tags:             []string{"auth"},
		Errors:           []int{400, 401, 500, 503},
		SkipValidateBody: true,
	}, a.authPasswordEmailVerify)
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type emailStartInput struct {
	Body struct {
		Email string `json:"email" minLength:"3" maxLength:"254" doc:"邮箱地址（大小写不敏感）"`
	}
}

type emailStartResponse struct {
	OK               bool `json:"ok" doc:"请求已受理（不代表邮箱一定绑定账号）"`
	ExpiresInSeconds int  `json:"expiresInSeconds" doc:"验证码有效期（秒）"`
}

type emailStartOutput struct {
	Body emailStartResponse
}

type emailVerifyInput struct {
	Body struct {
		Email string `json:"email" minLength:"3" maxLength:"254"`
		Code  string `json:"code" minLength:"6" maxLength:"6" doc:"6 位数字验证码"`
	}
}

type emailVerifyOutput struct {
	SetCookie string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）"`
	Body      loginResponse
}

type passwordEmailStartInput struct {
	Body struct {
		Email string `json:"email" minLength:"3" maxLength:"254"`
	}
}

type passwordEmailStartOutput struct {
	Body emailStartResponse
}

type passwordEmailVerifyInput struct {
	Body struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"newPassword" doc:"新密码（10-128 位）"`
	}
}

type passwordEmailVerifyResponse struct {
	OK bool `json:"ok" doc:"密码已重置，旧会话与令牌已吊销"`
}

type passwordEmailVerifyOutput struct {
	Body passwordEmailVerifyResponse
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (a *api) authEmailStart(ctx context.Context, in *emailStartInput) (*emailStartOutput, error) {
	return a.emailCodeStart(ctx, in.Body.Email, emailCodePurposeLogin)
}

func (a *api) authPasswordEmailStart(ctx context.Context, in *passwordEmailStartInput) (*passwordEmailStartOutput, error) {
	out, err := a.emailCodeStart(ctx, in.Body.Email, emailCodePurposeReset)
	if err != nil {
		return nil, err
	}
	return &passwordEmailStartOutput{Body: out.Body}, nil
}

func (a *api) emailCodeStart(ctx context.Context, rawEmail, purpose string) (*emailStartOutput, error) {
	email, apiErr := normalizeEmail(rawEmail)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)

	// Resolve the current identity. Unknown / banned / inactive addresses are
	// not an error: the code row is still written (for a uniform hourly limit)
	// but no mail is sent and the response stays 202.
	var accountID *string
	identity, err := a.queries.GetActiveAccountEmailByAddress(ctx, email)
	switch {
	case err == nil:
		// Ordinary users (kind=user) have no mailbox features: an email bound
		// to one is treated exactly like an unknown address (no mail, 202).
		if identity.AccountStatus == "active" && identity.Status == "active" && identity.AccountRealm == "internal" {
			id := identity.AccountID
			accountID = &id
		}
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return nil, internalError(a.logger, "resolve email identity", err)
	}

	code, err := generateEmailCode()
	if err != nil {
		return nil, internalError(a.logger, "generate email code", err)
	}
	codeHash := a.hashEmailCode(purpose, email, code)

	// Serialise count+insert for this address and invalidate older codes in the
	// same transaction. Without the advisory lock, concurrent starts all pass
	// the hourly count and leave multiple replayable codes behind.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin email code transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	if err := qtx.LockEmailCodeAddress(ctx, email); err != nil {
		return nil, internalError(a.logger, "lock email code address", err)
	}
	if _, err := qtx.InvalidateEmailLoginCodes(ctx, sqlcgen.InvalidateEmailLoginCodesParams{
		Address: email,
		Purpose: purpose,
	}); err != nil {
		return nil, internalError(a.logger, "invalidate previous email codes", err)
	}
	_, err = qtx.InsertEmailLoginCode(ctx, sqlcgen.InsertEmailLoginCodeParams{
		AccountID: accountID,
		Address:   email,
		Purpose:   purpose,
		CodeHash:  codeHash,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(emailCodeTTL), Valid: true},
		Ip:        meta.IP,
		UserAgent: meta.UserAgent,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Release the advisory lock/connection before the audit write: doing
		// the audit while holding a pool connection can exhaust the pool under
		// a concurrent burst. The invalidation rolls back, so a code issued
		// earlier in the hour stays usable.
		_ = tx.Rollback(ctx)
		if auditErr := a.auditEmailEvent(ctx, nil, "email.code.rate_limited", accountID, email, purpose, "rate_limited", meta, nil); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "验证码发送过于频繁，请稍后再试").
			WithHint("同一邮箱与 IP 每小时最多 5 次")
	}
	if err != nil {
		return nil, internalError(a.logger, "insert email login code", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit email login code", err)
	}

	delivered := false
	if accountID != nil {
		delivered = a.deliverEmailCode(ctx, email, purpose, code)
	}
	if auditErr := a.auditEmailEvent(ctx, nil, "email.code.send", accountID, email, purpose, "", meta, map[string]any{
		"delivered": delivered,
	}); auditErr != nil {
		return nil, auditErr
	}

	return &emailStartOutput{Body: emailStartResponse{
		OK:               true,
		ExpiresInSeconds: emailCodeTTLSeconds,
	}}, nil
}

// deliverEmailCode sends the code through the configured system mailer. The
// response never depends on delivery (anti-enumeration), and only the generated
// Message-ID/status reaches the logs — never the code.
func (a *api) deliverEmailCode(ctx context.Context, email, purpose, code string) bool {
	if a.systemMailer == nil {
		a.logger.Debug("system mailer not configured; email code not delivered", "purpose", purpose)
		return false
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	messageID, err := a.systemMailer.Send(sendCtx, emailCodeMessage(email, purpose, code))
	if err != nil {
		a.logger.Warn("system mail delivery failed", "messageId", messageID, "purpose", purpose, "error", err)
		return false
	}
	a.logger.Info("system mail delivered", "messageId", messageID, "purpose", purpose)
	return true
}

func (a *api) authEmailVerify(ctx context.Context, in *emailVerifyInput) (*emailVerifyOutput, error) {
	email, apiErr := normalizeEmail(in.Body.Email)
	if apiErr != nil {
		return nil, apiErr
	}
	code := strings.TrimSpace(in.Body.Code)
	if !isSixDigitCode(code) {
		return nil, authFlowValidationError("验证码须为 6 位数字", "body.code")
	}
	meta := requestMetaFrom(ctx)

	identity, apiErr := a.activeEmailIdentity(ctx, a.queries, email, emailCodePurposeLogin, meta)
	if apiErr != nil {
		return nil, apiErr
	}

	// Precheck outside the transaction: wrong codes increment attempts and
	// return a uniform 401 (a correct code is re-verified under FOR UPDATE).
	latest, err := a.queries.GetLatestEmailLoginCode(ctx, sqlcgen.GetLatestEmailLoginCodeParams{
		Address: email,
		Purpose: emailCodePurposeLogin,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.emailVerifyFailure(ctx, nil, email, emailCodePurposeLogin, "no_code", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "load email login code", err)
	}
	if latest.AccountID != identity.AccountID {
		return nil, a.emailVerifyFailure(ctx, nil, email, emailCodePurposeLogin, "email_mismatch", meta)
	}
	if latest.Attempts >= emailCodeMaxAttempts {
		return nil, a.emailVerifyFailure(ctx, &identity.AccountID, email, emailCodePurposeLogin, "attempts_exceeded", meta)
	}
	if !a.emailCodeMatches(latest.CodeHash, emailCodePurposeLogin, email, code) {
		if _, incErr := a.queries.IncrementEmailCodeAttempts(ctx, latest.ID); incErr != nil {
			return nil, internalError(a.logger, "increment email code attempts", incErr)
		}
		return nil, a.emailVerifyFailure(ctx, &identity.AccountID, email, emailCodePurposeLogin, "invalid_code", meta)
	}

	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint email login session", err)
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin email login transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	locked, err := qtx.GetLatestEmailLoginCodeForUpdate(ctx, sqlcgen.GetLatestEmailLoginCodeForUpdateParams{
		Address: email,
		Purpose: emailCodePurposeLogin,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.emailVerifyFailure(ctx, nil, email, emailCodePurposeLogin, "no_code", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "lock email login code", err)
	}
	if locked.ID != latest.ID || locked.Attempts >= emailCodeMaxAttempts ||
		!a.emailCodeMatches(locked.CodeHash, emailCodePurposeLogin, email, code) {
		if _, incErr := qtx.IncrementEmailCodeAttempts(ctx, locked.ID); incErr != nil {
			return nil, internalError(a.logger, "increment email code attempts", incErr)
		}
		if auditErr := a.auditEmailEvent(ctx, qtx, "login.email.fail", &identity.AccountID, email, emailCodePurposeLogin, "invalid_code", meta, nil); auditErr != nil {
			return nil, auditErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "commit email login failure", commitErr)
		}
		return nil, emailCodeInvalidError()
	}

	// Re-check the account/email inside the transaction: a ban or unbind that
	// raced the code request must not mint a session.
	current, err := qtx.GetActiveAccountEmailByAddress(ctx, email)
	if err != nil || current.AccountID != locked.AccountID || current.AccountStatus != "active" || current.Status != "active" || current.AccountRealm != "internal" {
		if _, incErr := qtx.ConsumeEmailLoginCode(ctx, locked.ID); incErr != nil {
			return nil, internalError(a.logger, "consume email code for inactive identity", incErr)
		}
		if auditErr := a.auditEmailEvent(ctx, qtx, "login.email.fail", &identity.AccountID, email, emailCodePurposeLogin, "identity_inactive", meta, nil); auditErr != nil {
			return nil, auditErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "commit email login inactive", commitErr)
		}
		return nil, emailCodeInvalidError()
	}

	consumed, err := qtx.ConsumeEmailLoginCode(ctx, locked.ID)
	if err != nil {
		return nil, internalError(a.logger, "consume email code", err)
	}
	if consumed == 0 {
		return nil, a.emailVerifyFailure(ctx, nil, email, emailCodePurposeLogin, "replayed", meta)
	}
	// A successful login burns every outstanding login code for this address,
	// not just the newest one.
	if _, err := qtx.InvalidateEmailLoginCodes(ctx, sqlcgen.InvalidateEmailLoginCodesParams{
		Address: email,
		Purpose: emailCodePurposeLogin,
	}); err != nil {
		return nil, internalError(a.logger, "invalidate older email login codes", err)
	}
	if err := qtx.MarkAccountEmailVerified(ctx, current.ID); err != nil {
		return nil, internalError(a.logger, "mark email verified", err)
	}
	if _, err := qtx.InsertSession(ctx, session.InsertParams(prepared, current.AccountID, meta.IP, meta.UserAgent)); err != nil {
		return nil, internalError(a.logger, "insert email login session", err)
	}
	snapshot, err := qtx.GetAccountByID(ctx, current.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "load account snapshot for email login", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &current.AccountID,
		ActorName: email,
		EventType: "login.email.ok",
		Summary:   audit.Summary("login.email.ok", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"identifier": email, "via": "email", "purpose": emailCodePurposeLogin},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to issue an email session", "error", err, "account_id", current.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit email login transaction", err)
	}

	account := accountFromGetRow(snapshot)
	return &emailVerifyOutput{
		SetCookie: a.sessions.Cookie(prepared.Token, prepared.ExpiresAt),
		Body: loginResponse{
			Account:            accountDTO(account),
			MustChangePassword: account.MustChangePassword,
		},
	}, nil
}

func (a *api) authPasswordEmailVerify(ctx context.Context, in *passwordEmailVerifyInput) (*passwordEmailVerifyOutput, error) {
	email, apiErr := normalizeEmail(in.Body.Email)
	if apiErr != nil {
		return nil, apiErr
	}
	code := strings.TrimSpace(in.Body.Code)
	if !isSixDigitCode(code) {
		return nil, authFlowValidationError("验证码须为 6 位数字", "body.code")
	}
	if err := auth.ValidatePasswordPolicy(in.Body.NewPassword); err != nil {
		return nil, authFlowValidationError("新密码须为 10-128 位", "body.newPassword")
	}
	meta := requestMetaFrom(ctx)

	identity, apiErr := a.activeEmailIdentity(ctx, a.queries, email, emailCodePurposeReset, meta)
	if apiErr != nil {
		return nil, apiErr
	}

	latest, err := a.queries.GetLatestEmailLoginCode(ctx, sqlcgen.GetLatestEmailLoginCodeParams{
		Address: email,
		Purpose: emailCodePurposeReset,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.passwordResetFailure(ctx, email, "no_code", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "load password reset code", err)
	}
	if latest.AccountID != identity.AccountID {
		return nil, a.passwordResetFailure(ctx, email, "email_mismatch", meta)
	}
	if latest.Attempts >= emailCodeMaxAttempts {
		return nil, a.passwordResetFailure(ctx, email, "attempts_exceeded", meta)
	}
	if !a.emailCodeMatches(latest.CodeHash, emailCodePurposeReset, email, code) {
		if _, incErr := a.queries.IncrementEmailCodeAttempts(ctx, latest.ID); incErr != nil {
			return nil, internalError(a.logger, "increment reset code attempts", incErr)
		}
		return nil, a.passwordResetFailure(ctx, email, "invalid_code", meta)
	}

	// Hash after the code proves ownership; an invalid code never burns argon2.
	// The hash runs behind the shared argon2 gate like every other request path.
	newHash, err := a.hashPassword(ctx, in.Body.NewPassword)
	if err != nil {
		if busyErr := passwordVerifyBusyErrorFrom(err, "密码校验繁忙，请稍后再试"); busyErr != nil {
			return nil, busyErr
		}
		return nil, internalError(a.logger, "hash reset password", err)
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin password reset transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	locked, err := qtx.GetLatestEmailLoginCodeForUpdate(ctx, sqlcgen.GetLatestEmailLoginCodeForUpdateParams{
		Address: email,
		Purpose: emailCodePurposeReset,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.passwordResetFailure(ctx, email, "no_code", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "lock password reset code", err)
	}
	if locked.ID != latest.ID || locked.Attempts >= emailCodeMaxAttempts ||
		!a.emailCodeMatches(locked.CodeHash, emailCodePurposeReset, email, code) {
		if _, incErr := qtx.IncrementEmailCodeAttempts(ctx, locked.ID); incErr != nil {
			return nil, internalError(a.logger, "increment reset code attempts", incErr)
		}
		if auditErr := a.auditEmailEvent(ctx, qtx, "password.reset.email.fail", &identity.AccountID, email, emailCodePurposeReset, "invalid_code", meta, nil); auditErr != nil {
			return nil, auditErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "commit password reset failure", commitErr)
		}
		return nil, emailCodeInvalidError()
	}

	current, err := qtx.GetActiveAccountEmailByAddress(ctx, email)
	if err != nil || current.AccountID != locked.AccountID || current.AccountStatus != "active" || current.Status != "active" || current.AccountRealm != "internal" {
		if _, incErr := qtx.ConsumeEmailLoginCode(ctx, locked.ID); incErr != nil {
			return nil, internalError(a.logger, "consume reset code for inactive identity", incErr)
		}
		if auditErr := a.auditEmailEvent(ctx, qtx, "password.reset.email.fail", &identity.AccountID, email, emailCodePurposeReset, "identity_inactive", meta, nil); auditErr != nil {
			return nil, auditErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "commit password reset inactive", commitErr)
		}
		return nil, emailCodeInvalidError()
	}

	consumed, err := qtx.ConsumeEmailLoginCode(ctx, locked.ID)
	if err != nil {
		return nil, internalError(a.logger, "consume reset code", err)
	}
	if consumed == 0 {
		return nil, a.passwordResetFailure(ctx, email, "replayed", meta)
	}
	// Rotating the password invalidates every outstanding code for this
	// account (login and reset), including older codes issued before the reset.
	if _, err := qtx.ConsumeEmailLoginCodesForAccount(ctx, current.AccountID); err != nil {
		return nil, internalError(a.logger, "invalidate email codes after password reset", err)
	}
	if _, err := qtx.UpdatePassword(ctx, sqlcgen.UpdatePasswordParams{
		AccountID:    current.AccountID,
		PasswordHash: newHash,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, emailCodeInvalidError()
		}
		return nil, internalError(a.logger, "update password after email reset", err)
	}
	revokedSessions, err := qtx.DeleteSessionsByAccount(ctx, current.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "revoke sessions after email reset", err)
	}
	revokedChat, err := qtx.RevokeChatSessionsByAccount(ctx, current.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "revoke chat sessions after email reset", err)
	}
	revokedTokens, err := qtx.RevokeAllAPITokensForAccount(ctx, current.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "revoke tokens after email reset", err)
	}
	revokedMemberTokens, err := qtx.DeleteTokenAPIMemberTokensByAccount(ctx, current.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "revoke token-api member tokens after email reset", err)
	}
	revokedOIDC, err := oidc.RevokeAccountTokens(ctx, qtx, current.AccountID, "password_reset")
	if err != nil {
		return nil, internalError(a.logger, "revoke OIDC tokens after email reset", err)
	}
	if err := qtx.MarkAccountEmailVerified(ctx, current.ID); err != nil {
		return nil, internalError(a.logger, "mark reset email verified", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &current.AccountID,
		ActorName: email,
		EventType: "password.reset.email",
		Summary:   audit.Summary("password.reset.email", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta: map[string]any{
			"identifier":          email,
			"via":                 "email",
			"revokedSessions":     revokedSessions,
			"revokedChatSessions": revokedChat,
			"revokedApiTokens":    revokedTokens,
			"revokedOidcTokens":   revokedOIDC,
			"revokedMemberTokens": revokedMemberTokens,
		},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to reset the password", "error", err, "account_id", current.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "重置密码失败，请稍后重试").
			WithHint("本次重置未能写入审计，密码未变更")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit password reset transaction", err)
	}
	// Credentials rotated: terminate live Token API member WebSockets now.
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(current.AccountID, "密码已重置，请重新登录")
	}
	// Best effort, after the reset is durable.
	a.syncMailboxPassword(ctx, current.AccountID, email, in.Body.NewPassword)
	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(current.AccountID, "")
	}
	return &passwordEmailVerifyOutput{Body: passwordEmailVerifyResponse{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// Verification helpers
// ---------------------------------------------------------------------------

func (a *api) activeEmailIdentity(ctx context.Context, q *sqlcgen.Queries, email, purpose string, meta requestMeta) (sqlcgen.GetActiveAccountEmailByAddressRow, *apierr.Error) {
	identity, err := q.GetActiveAccountEmailByAddress(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity, a.emailAuthFailure(ctx, nil, email, purpose, "no_identity", meta)
	}
	if err != nil {
		return identity, internalError(a.logger, "resolve email identity", err)
	}
	// Ordinary users (kind=user) have no mailbox features: email login and
	// password reset are refused with the uniform 401 anti-enumeration answer.
	if identity.Status != "active" || identity.AccountStatus != "active" || identity.AccountRealm != "internal" {
		return identity, a.emailAuthFailure(ctx, &identity.AccountID, email, purpose, "identity_inactive", meta)
	}
	return identity, nil
}

func (a *api) emailAuthFailure(ctx context.Context, accountID *string, email, purpose, reason string, meta requestMeta) *apierr.Error {
	eventType := "login.email.fail"
	if purpose == emailCodePurposeReset {
		eventType = "password.reset.email.fail"
	}
	if auditErr := a.auditEmailEvent(ctx, nil, eventType, accountID, email, purpose, reason, meta, nil); auditErr != nil {
		return auditErr
	}
	return emailCodeInvalidError()
}

func (a *api) emailVerifyFailure(ctx context.Context, accountID *string, email, purpose, reason string, meta requestMeta) *apierr.Error {
	if auditErr := a.auditEmailEvent(ctx, nil, "login.email.fail", accountID, email, purpose, reason, meta, nil); auditErr != nil {
		return auditErr
	}
	return emailCodeInvalidError()
}

func (a *api) passwordResetFailure(ctx context.Context, email, reason string, meta requestMeta) *apierr.Error {
	if auditErr := a.auditEmailEvent(ctx, nil, "password.reset.email.fail", nil, email, emailCodePurposeReset, reason, meta, nil); auditErr != nil {
		return auditErr
	}
	return emailCodeInvalidError()
}

func emailCodeInvalidError() *apierr.Error {
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "验证码无效或已过期").
		WithHint("请确认验证码或重新获取")
}

func (a *api) auditEmailEvent(
	ctx context.Context,
	q *sqlcgen.Queries,
	eventType string,
	accountID *string,
	email, purpose, reason string,
	meta requestMeta,
	extra map[string]any,
) *apierr.Error {
	if q == nil {
		q = a.queries
	}
	fields := map[string]any{"identifier": email, "purpose": purpose}
	if reason != "" {
		fields["reason"] = reason
	}
	for k, v := range extra {
		fields[k] = v
	}
	if err := audit.Insert(ctx, q, audit.Event{
		AccountID: accountID,
		ActorName: email,
		EventType: eventType,
		Summary:   audit.Summary(eventType, reason),
		Severity:  auditSeverity(eventType),
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      fields,
	}); err != nil {
		a.logger.Error("audit write failed for email auth event", "error", err, "event", eventType)
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "操作失败，请稍后重试").
			WithHint("本次操作结果未能写入审计")
	}
	return nil
}

func auditSeverity(eventType string) string {
	switch {
	case strings.HasSuffix(eventType, ".fail"), strings.HasSuffix(eventType, ".rate_limited"):
		return audit.SeverityWarning
	default:
		return audit.SeverityInfo
	}
}

// ---------------------------------------------------------------------------
// Code generation / HMAC storage
// ---------------------------------------------------------------------------

func generateEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generate email code: %w", err)
	}
	return fmt.Sprintf("%0*d", emailCodeLength, n.Int64()), nil
}

func (a *api) hashEmailCode(purpose, email, code string) string {
	mac := hmac.New(sha256.New, a.emailCodeKey())
	mac.Write([]byte(purpose))
	mac.Write([]byte{0})
	mac.Write([]byte(email))
	mac.Write([]byte{0})
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *api) emailCodeKey() []byte {
	sum := sha256.Sum256([]byte("hive-email-code:" + a.cfg.AuthSecret))
	return sum[:]
}

func (a *api) emailCodeMatches(storedHash, purpose, email, code string) bool {
	computed := a.hashEmailCode(purpose, email, code)
	return subtle.ConstantTimeCompare([]byte(storedHash), []byte(computed)) == 1
}

func isSixDigitCode(code string) bool {
	if len(code) != emailCodeLength {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Email / identifier normalization
// ---------------------------------------------------------------------------

type loginIdentifier struct {
	username   string // non-empty when the identifier is a username
	email      string // non-empty when the identifier is an email
	normalized string // stored/audited form (username or lower-case email)
	via        string // "username" | "email"
}

func parseLoginIdentifier(raw string) (loginIdentifier, *apierr.Error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return loginIdentifier{}, authFlowValidationError("请输入用户名或邮箱", "body.identifier")
	}
	if strings.Contains(trimmed, "@") {
		email, apiErr := normalizeEmail(trimmed)
		if apiErr != nil {
			return loginIdentifier{}, apiErr
		}
		return loginIdentifier{email: email, normalized: email, via: "email"}, nil
	}
	username := auth.NormalizeUsername(trimmed)
	if username == "" {
		return loginIdentifier{}, authFlowValidationError("请输入用户名或邮箱", "body.identifier")
	}
	return loginIdentifier{username: username, normalized: username, via: "username"}, nil
}

// normalizeEmail parses and lowercases a bare address. Display-name forms are
// rejected: the login identifier must be exactly an address.
func normalizeEmail(raw string) (string, *apierr.Error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 3 || len(trimmed) > 254 {
		return "", authFlowValidationError("邮箱地址不合法", "body.email")
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || parsed.Name != "" || !strings.EqualFold(parsed.Address, trimmed) {
		return "", authFlowValidationError("邮箱地址不合法", "body.email")
	}
	address := strings.ToLower(parsed.Address)
	at := strings.LastIndex(address, "@")
	if at <= 0 || at == len(address)-1 || !strings.Contains(address[at+1:], ".") {
		return "", authFlowValidationError("邮箱地址不合法", "body.email")
	}
	return address, nil
}

func emailCodeMessage(email, purpose, code string) systemmail.Message {
	switch purpose {
	case emailCodePurposeReset:
		return systemmail.Message{
			To:      email,
			Subject: "Hive 密码重置验证码",
			Text: fmt.Sprintf("你的 Hive 密码重置验证码是：%s\n\n"+
				"验证码 10 分钟内有效，仅可使用一次。若非本人操作，请忽略本邮件。\n", code),
			HTML: fmt.Sprintf(`<p>你的 Hive 密码重置验证码是：</p>
<p style="font-size:28px;font-weight:700;letter-spacing:6px">%s</p>
<p>验证码 10 分钟内有效，仅可使用一次。若非本人操作，请忽略本邮件。</p>`, code),
		}
	default:
		return systemmail.Message{
			To:      email,
			Subject: "Hive 登录验证码",
			Text: fmt.Sprintf("你的 Hive 登录验证码是：%s\n\n"+
				"验证码 10 分钟内有效，仅可使用一次。若非本人操作，请忽略本邮件。\n", code),
			HTML: fmt.Sprintf(`<p>你的 Hive 登录验证码是：</p>
<p style="font-size:28px;font-weight:700;letter-spacing:6px">%s</p>
<p>验证码 10 分钟内有效，仅可使用一次。若非本人操作，请忽略本邮件。</p>`, code),
		}
	}
}
