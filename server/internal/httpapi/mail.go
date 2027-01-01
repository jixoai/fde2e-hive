package httpapi

// Work-mail control-plane HTTP surface (change feat-hive-mail-service).
//
// Self-service: GET /api/mail/me, POST /api/mail/me/password.
// Admin: /api/admin/mailboxes, /api/admin/mail-aliases, /api/admin/mail/*.
//
// The mail data plane (SMTP/IMAP/JMAP) is Stalwart; Hive never proxies mail
// traffic. A disabled mail service returns a readable 503 and the rest of the
// console keeps working.

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("mail", registerMail) }

func registerMail(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "mail-me-get",
		Method:      http.MethodGet,
		Path:        "/api/mail/me",
		Summary:     "我的工作邮箱",
		Description: "返回当前账号的邮箱地址、状态、配额/用量、别名、webmail 与 IMAP/SMTP 客户端参数。无邮箱返回 404 E_MAIL_NOT_FOUND。",
		Tags:        []string{"mail"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.mailMe)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "mail-me-password-reset",
		Method:      http.MethodPost,
		Path:        "/api/mail/me/password",
		Summary:     "重置我的邮箱密码",
		Description: "校验当前 Hive 密码后生成新的邮箱密码，明文只在本次响应出现一次。",
		Tags:        []string{"mail"},
		Errors:      []int{400, 401, 403, 404, 409, 429, 500, 503},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
	}, a.mailResetOwnPassword)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mailboxes-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/mailboxes",
		Summary:     "邮箱列表",
		Description: "分页列表，支持 status/ownerType/q 筛选。",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.adminListMailboxes)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "admin-mailboxes-create",
		Method:        http.MethodPost,
		Path:          "/api/admin/mailboxes",
		Summary:       "开通邮箱",
		Description:   "为账号或 AI 员工创建待开通邮箱；引擎调用由 reconciler 异步完成，创建不返回密码（用重置密码获取一次性明文）。",
		Tags:          []string{"admin", "mail"},
		Errors:        []int{400, 401, 403, 409, 429, 500, 503},
		DefaultStatus: http.StatusCreated,
	}, a.adminCreateMailbox)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mailboxes-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/mailboxes/{id}",
		Summary:     "邮箱详情",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminGetMailbox)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mailboxes-update",
		Method:      http.MethodPatch,
		Path:        "/api/admin/mailboxes/{id}",
		Summary:     "更新邮箱（配额/展示名/停用/恢复）",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminUpdateMailbox)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mailboxes-delete",
		Method:      http.MethodDelete,
		Path:        "/api/admin/mailboxes/{id}",
		Summary:     "删除邮箱",
		Description: "软删 Hive 记录并异步删除邮件引擎账户；confirmAddress 必须等于邮箱地址。",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminDeleteMailbox)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mailboxes-password-reset",
		Method:      http.MethodPost,
		Path:        "/api/admin/mailboxes/{id}/reset-password",
		Summary:     "管理员重置邮箱密码",
		Description: "一次性返回新密码；明文不落库、不进日志。",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{401, 403, 404, 409, 429, 500, 503},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
	}, a.adminResetMailboxPassword)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-aliases-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/mail-aliases",
		Summary:     "邮箱别名列表",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.adminListAliases)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-aliases-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/mail-aliases",
		Summary:     "新增邮箱别名",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 404, 409, 429, 500, 503},
	}, a.adminCreateAlias)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-aliases-delete",
		Method:      http.MethodDelete,
		Path:        "/api/admin/mail-aliases/{id}",
		Summary:     "删除邮箱别名",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminDeleteAlias)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-reconcile",
		Method:      http.MethodPost,
		Path:        "/api/admin/mail/reconcile",
		Summary:     "手动触发邮件 reconciler",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{401, 403, 500, 503},
	}, a.adminReconcileMail)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-health",
		Method:      http.MethodGet,
		Path:        "/api/admin/mail/health",
		Summary:     "邮件服务健康",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{401, 403, 500, 503},
	}, a.adminMailHealth)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-mail-jobs-retry",
		Method:      http.MethodPost,
		Path:        "/api/admin/mail/jobs/retry",
		Summary:     "重试失败的邮件任务",
		Description: "把 failed 任务重置为 pending；可按 mailboxId 限定一个邮箱。",
		Tags:        []string{"admin", "mail"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminRetryMailJobs)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type mailClientSettings struct {
	IMAPHost       string `json:"imapHost"`
	IMAPPort       int    `json:"imapPort"`
	IMAPSecure     bool   `json:"imapSecure"`
	SMTPHost       string `json:"smtpHost"`
	SMTPPort       int    `json:"smtpPort"`
	SMTPSecure     bool   `json:"smtpSecure"`
	SubmissionPort int    `json:"submissionPort"`
	Username       string `json:"username"`
}

type mailAliasDTO struct {
	ID        string    `json:"id"`
	Address   string    `json:"address"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

type mailboxDTO struct {
	ID               string              `json:"id"`
	Address          string              `json:"address"`
	LocalPart        string              `json:"localPart"`
	Domain           string              `json:"domain"`
	OwnerType        string              `json:"ownerType"`
	OwnerAccountID   *string             `json:"ownerAccountId"`
	OwnerUsername    *string             `json:"ownerUsername"`
	OwnerDisplayName *string             `json:"ownerDisplayName"`
	DisplayName      string              `json:"displayName"`
	Status           string              `json:"status"`
	QuotaBytes       int64               `json:"quotaBytes"`
	UsedBytes        int64               `json:"usedBytes"`
	PasswordSetAt    *time.Time          `json:"passwordSetAt"`
	CreatedAt        time.Time           `json:"createdAt"`
	WebmailURL       string              `json:"webmailUrl,omitempty"`
	Aliases          []mailAliasDTO      `json:"aliases,omitempty"`
	Client           *mailClientSettings `json:"client,omitempty"`
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type mailMeOutput struct {
	Body mailboxDTO
}

type mailResetPasswordInput struct {
	Body struct {
		CurrentPassword string `json:"currentPassword" minLength:"10" maxLength:"128" doc:"当前 FDE2E 登录密码"`
		Mode            string `json:"mode,omitempty" doc:"random | manual（缺省 random）"`
		NewPassword     string `json:"newPassword,omitempty" doc:"manual 模式的新邮箱密码（10-128 位）"`
		ConfirmPassword string `json:"confirmPassword,omitempty" doc:"manual 模式再次输入新邮箱密码"`
	}
}

type mailResetPasswordResponse struct {
	OK            bool       `json:"ok"`
	Mode          string     `json:"mode" enum:"random,manual"`
	Password      string     `json:"password,omitempty" doc:"random 模式的一次性明文；其它模式不返回"`
	PasswordSetAt *time.Time `json:"passwordSetAt,omitempty"`
}

type mailResetPasswordOutput struct {
	Body mailResetPasswordResponse
}

type adminMailboxesInput struct {
	Page      int    `query:"page" default:"1"`
	PageSize  int    `query:"pageSize" default:"20"`
	Status    string `query:"status"`
	OwnerType string `query:"ownerType"`
	Realm     string `query:"realm"`
	Q         string `query:"q"`
}

type adminMailboxesOutput struct {
	Body struct {
		Total    int          `json:"total"`
		Page     int          `json:"page"`
		PageSize int          `json:"pageSize"`
		Items    []mailboxDTO `json:"items"`
	}
}

type adminMailboxCreateInput struct {
	Body struct {
		OwnerType      string  `json:"ownerType" enum:"account" doc:"邮箱归属类型（收敛为 account）"`
		OwnerAccountID *string `json:"ownerAccountId,omitempty" doc:"账号 id（含 AI 员工账号）"`
		LocalPart      string  `json:"localPart,omitempty" doc:"地址 local part；默认用户名"`
		DisplayName    string  `json:"displayName,omitempty"`
		QuotaBytes     int64   `json:"quotaBytes,omitempty" doc:"配额字节；缺省用服务默认值"`
	}
}

type adminMailboxCreateOutput struct {
	Status int
	Body   struct {
		Mailbox mailboxDTO `json:"mailbox"`
	}
}

type adminMailboxInput struct {
	ID string `path:"id" doc:"邮箱 id"`
}

type adminMailboxOutput struct {
	Body mailboxDTO
}

type adminMailboxUpdateInput struct {
	ID   string `path:"id"`
	Body struct {
		DisplayName *string `json:"displayName,omitempty"`
		QuotaBytes  *int64  `json:"quotaBytes,omitempty"`
		Status      *string `json:"status,omitempty" enum:"active,suspended"`
	}
}

type adminMailboxDeleteInput struct {
	ID   string `path:"id"`
	Body struct {
		ConfirmAddress string `json:"confirmAddress" doc:"必须等于要删除的邮箱地址"`
	}
}

type adminMailboxPasswordResetInput struct {
	ID   string `path:"id"`
	Body *struct {
		Mode            string `json:"mode,omitempty" doc:"random | manual（缺省 random）"`
		NewPassword     string `json:"newPassword,omitempty" doc:"manual 模式的新邮箱密码（10-128 位）"`
		ConfirmPassword string `json:"confirmPassword,omitempty"`
	}
}

type adminMailboxPasswordResetOutput struct {
	Body struct {
		OK       bool   `json:"ok"`
		Mode     string `json:"mode" enum:"random,manual"`
		Password string `json:"password,omitempty" doc:"random 模式的一次性明文；manual 不返回"`
	}
}

const (
	mailPasswordModeRandom = "random"
	mailPasswordModeManual = "manual"
)

type adminAliasesInput struct {
	MailboxID string `query:"mailboxId" doc:"邮箱 id"`
}

type adminAliasesOutput struct {
	Body struct {
		Total int            `json:"total"`
		Items []mailAliasDTO `json:"items"`
	}
}

type adminAliasCreateInput struct {
	Body struct {
		MailboxID string `json:"mailboxId"`
		Address   string `json:"address" doc:"别名地址（完整地址或 local part）"`
	}
}

type adminAliasCreateOutput struct {
	Body struct {
		Alias mailAliasDTO `json:"alias"`
	}
}

type adminAliasInput struct {
	ID string `path:"id"`
}

type adminMailOKOutput struct {
	Body struct {
		OK bool `json:"ok"`
	}
}

type adminMailJobsRetryInput struct {
	Body struct {
		MailboxID string `json:"mailboxId,omitempty" doc:"可选：只重试该邮箱的任务"`
	}
}

type adminMailJobsRetryOutput struct {
	Body struct {
		Retried int64 `json:"retried"`
	}
}

type adminMailHealthOutput struct {
	Body mail.HealthStatus
}

// ---------------------------------------------------------------------------
// Self-service
// ---------------------------------------------------------------------------

func (a *api) mailMe(ctx context.Context, _ *struct{}) (*mailMeOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	// Self-service read: browser sessions keep their capability-based authority;
	// machine credentials and URL-token identities must carry mail:read explicitly.
	if snap.Scoped() && !snap.HasScope(mailScopeRead) {
		return nil, webmailTokenScopeDenied(mailScopeRead)
	}
	if apiErr := a.requireInternalOnlyCapability(ctx, snap, "mail.basic"); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	mailbox, err := mail.GetMailboxByAccount(ctx, a.pool, snap.AccountID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeMailNotFound, "当前账号还没有工作邮箱").
				WithHint("管理员开通后会自动出现").WithAction("请联系管理员开通")
		}
		return nil, internalError(a.logger, "load own mailbox", err)
	}
	ok, err := a.mail.HasMailCapability(ctx, a.pool, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "check mail capability", err)
	}
	if !ok {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "工作邮箱能力未开通").
			WithHint("账号缺少 mail.basic 能力").WithAction("请联系管理员")
	}
	aliases, err := mail.ListAliases(ctx, a.pool, mailbox.ID)
	if err != nil {
		return nil, internalError(a.logger, "list own aliases", err)
	}
	dto := toMailboxDTO(mailbox, aliases, a.mail, true)
	return &mailMeOutput{Body: dto}, nil
}

func (a *api) mailResetOwnPassword(ctx context.Context, in *mailResetPasswordInput) (*mailResetPasswordOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	// Changing one's Hive password proves possession of the password itself.
	// A token must not stand in for that proof, regardless of its scopes.
	if snap.Machine() {
		return nil, webmailBrowserOnly("修改邮箱密码需要校验当前 Hive 密码，只能在浏览器会话中完成，机器凭据不得代持")
	}
	// Token-login sessions carry no proof of the current Hive password either;
	// resetting the mailbox password stays a browser-login-only operation.
	if snap.TokenSession() {
		return nil, webmailBrowserOnly("令牌登录身份不能重置邮箱密码：需要浏览器登录并校验当前 Hive 密码")
	}
	if apiErr := a.requireInternalOnlyCapability(ctx, snap, "mail.basic"); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	// The shared argon2 slot (capacity 1, bounded wait) covers only the hash
	// check. The account read happens before the slot, and the slot is released
	// before the mailbox lookup/engine write/audit below so slow mail work does
	// not block logins. The manual acquire (instead of verifyPassword) keeps
	// BeginPasswordAttempt behind the gate: a busy system must not consume one
	// of the user's five failed-password attempts.
	row, err := a.queries.GetAccountByUsername(ctx, snap.Account.Username)
	if err != nil {
		return nil, internalError(a.logger, "load account credentials", err)
	}
	if err := a.acquirePasswordVerify(ctx); err != nil {
		return nil, passwordVerifyBusyError("密码校验繁忙，请稍后再试")
	}
	// releaseSlot is idempotent and deferred so every early return or panic
	// frees the single argon2 slot. The explicit call after VerifyPassword
	// releases it before the mailbox lookup/engine write/audit below.
	var releaseOnce sync.Once
	releaseSlot := func() { releaseOnce.Do(func() { <-a.passwordVerify }) }
	defer releaseSlot()
	if allowed, _ := a.mail.BeginPasswordAttempt(snap.AccountID); !allowed {
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "密码尝试次数过多").
			WithHint("请稍后重试或联系管理员重置").WithAction("稍后再试")
	}
	verified := false
	defer func() { a.mail.FinishPasswordAttempt(snap.AccountID, verified) }()
	valid, verifyErr := auth.VerifyPassword(row.PasswordHash, in.Body.CurrentPassword)
	releaseSlot()
	if verifyErr != nil || !valid {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "当前密码不正确")
	}
	verified = true
	mailbox, err := mail.GetMailboxByAccount(ctx, a.pool, snap.AccountID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeMailNotFound, "当前账号还没有工作邮箱")
		}
		return nil, internalError(a.logger, "load own mailbox", err)
	}

	mode, apiErr := normalizeMailPasswordMode(in.Body.Mode, false)
	if apiErr != nil {
		return nil, apiErr
	}
	actor := actorFrom(ctx, snap)
	var out mailResetPasswordOutput
	out.Body.Mode = mode
	switch mode {
	case mailPasswordModeRandom:
		password, err := a.mail.ResetPassword(ctx, mailbox.ID, actor)
		if err != nil {
			return nil, mailAPIError(err)
		}
		now := time.Now().UTC()
		out.Body.OK = true
		out.Body.Password = password
		out.Body.PasswordSetAt = &now
	case mailPasswordModeManual:
		newPassword, apiErr := validateManualMailPassword(in.Body.NewPassword, in.Body.ConfirmPassword)
		if apiErr != nil {
			return nil, apiErr
		}
		if err := a.mail.SetMailboxPassword(ctx, mailbox.ID, newPassword, actor); err != nil {
			return nil, mailAPIError(err)
		}
		now := time.Now().UTC()
		out.Body.OK = true
		out.Body.PasswordSetAt = &now
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// Admin: mailboxes
// ---------------------------------------------------------------------------

func (a *api) adminListMailboxes(ctx context.Context, in *adminMailboxesInput) (*adminMailboxesOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := validateMailboxFilter(in.Status, in.OwnerType); err != nil {
		return nil, err
	}
	realm := strings.TrimSpace(in.Realm)
	if realm != "" && realm != "internal" && realm != "external" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "realm 只能是 internal 或 external")
	}
	page, pageSize, _ := normalizeMailPage(in.Page, in.PageSize)
	items, total, err := mail.ListMailboxes(ctx, a.pool, mail.ListFilter{
		Status: in.Status, OwnerType: in.OwnerType, Realm: realm, Q: in.Q, Page: page, PageSize: pageSize,
	})
	if err != nil {
		return nil, internalError(a.logger, "list mailboxes", err)
	}
	// Work mailboxes only belong to internal accounts (human + AI employees);
	// external customer mailboxes are never listed.
	internalOnly := items[:0]
	for i := range items {
		if items[i].OwnerAccountID != nil {
			var ownerRealm string
			if qErr := a.pool.QueryRow(ctx, `SELECT realm FROM accounts WHERE id = $1::uuid`, *items[i].OwnerAccountID).Scan(&ownerRealm); qErr == nil && ownerRealm != "internal" {
				continue
			}
		}
		internalOnly = append(internalOnly, items[i])
	}
	items = internalOnly
	dtos := make([]mailboxDTO, 0, len(items))
	for i := range items {
		// includeClient: the reset dialog shows IMAP/SMTP parameters, especially
		// for agent mailboxes that have no Hive login surface.
		dtos = append(dtos, toMailboxDTO(&items[i], nil, a.mail, true))
	}
	var out adminMailboxesOutput
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	out.Body.Items = dtos
	return &out, nil
}

func (a *api) adminGetMailbox(ctx context.Context, in *adminMailboxInput) (*adminMailboxOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := validateMailID(in.ID, "path.id"); err != nil {
		return nil, err
	}
	mailbox, err := mail.GetMailboxByID(ctx, a.pool, in.ID)
	if err != nil {
		return nil, mailAPIError(err)
	}
	aliases, err := mail.ListAliases(ctx, a.pool, mailbox.ID)
	if err != nil {
		return nil, internalError(a.logger, "list aliases", err)
	}
	return &adminMailboxOutput{Body: toMailboxDTO(mailbox, aliases, a.mail, true)}, nil
}

func (a *api) adminCreateMailbox(ctx context.Context, in *adminMailboxCreateInput) (*adminMailboxCreateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	// Permission and scope checks above run before the budget is consumed, so
	// an unauthorised caller cannot exhaust an admin's quota. The limit itself
	// still precedes every validation/DB/engine write below.
	if err := a.enforceMailAdminRateLimit(ctx, snap, a.mailAdminWriteLimiter, "mailbox-create", "创建邮箱"); err != nil {
		return nil, err
	}
	if in.Body.OwnerAccountID != nil && *in.Body.OwnerAccountID != "" {
		if err := validateMailID(*in.Body.OwnerAccountID, "body.ownerAccountId"); err != nil {
			return nil, err
		}
	}
	ownerType := strings.ToLower(strings.TrimSpace(in.Body.OwnerType))
	if ownerType == "agent" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "ownerType=agent 已移除；AI 员工邮箱请使用 ownerType=account 并指定 AI 员工账号").
			WithHint("邮箱归属已收敛为 account（关联标准账号，含 AI 员工账号）")
	}
	if ownerType == "" {
		ownerType = "account"
	}
	mailbox, err := a.mail.CreateMailbox(ctx, mail.CreateMailboxParams{
		OwnerType:      ownerType,
		OwnerAccountID: in.Body.OwnerAccountID,
		LocalPart:      in.Body.LocalPart,
		DisplayName:    in.Body.DisplayName,
		QuotaBytes:     in.Body.QuotaBytes,
		CreatedBy:      &snap.AccountID,
		Actor:          actorFrom(ctx, snap),
	})
	if err != nil {
		return nil, mailAPIError(err)
	}
	var out adminMailboxCreateOutput
	out.Status = http.StatusCreated
	out.Body.Mailbox = toMailboxDTO(mailbox, nil, a.mail, false)
	return &out, nil
}

func (a *api) adminUpdateMailbox(ctx context.Context, in *adminMailboxUpdateInput) (*adminMailboxOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := validateMailID(in.ID, "path.id"); err != nil {
		return nil, err
	}
	mailbox, err := a.mail.UpdateMailbox(ctx, mail.UpdateMailboxParams{
		ID:          in.ID,
		DisplayName: in.Body.DisplayName,
		QuotaBytes:  in.Body.QuotaBytes,
		Status:      in.Body.Status,
		Actor:       actorFrom(ctx, snap),
	})
	if err != nil {
		return nil, mailAPIError(err)
	}
	return &adminMailboxOutput{Body: toMailboxDTO(mailbox, nil, a.mail, false)}, nil
}

func (a *api) adminDeleteMailbox(ctx context.Context, in *adminMailboxDeleteInput) (*adminMailOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := validateMailID(in.ID, "path.id"); err != nil {
		return nil, err
	}
	mailbox, err := mail.GetMailboxByID(ctx, a.pool, in.ID)
	if err != nil {
		return nil, mailAPIError(err)
	}
	if in.Body.ConfirmAddress != mailbox.Address {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "确认地址不匹配").
			WithDetails(apierr.Detail{Message: "confirmAddress 必须等于 " + mailbox.Address, Location: "body.confirmAddress"})
	}
	if err := a.mail.DeleteMailbox(ctx, in.ID, actorFrom(ctx, snap)); err != nil {
		return nil, mailAPIError(err)
	}
	return &adminMailOKOutput{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

func (a *api) adminResetMailboxPassword(ctx context.Context, in *adminMailboxPasswordResetInput) (*adminMailboxPasswordResetOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := a.enforceMailAdminRateLimit(ctx, snap, a.mailAdminResetLimiter, "password-reset", "密码重置"); err != nil {
		return nil, err
	}
	if err := validateMailID(in.ID, "path.id"); err != nil {
		return nil, err
	}
	mode := ""
	var newPassword, confirmPassword string
	if in.Body != nil {
		mode = in.Body.Mode
		newPassword = in.Body.NewPassword
		confirmPassword = in.Body.ConfirmPassword
	}
	mode, apiErr = normalizeMailPasswordMode(mode, true)
	if apiErr != nil {
		return nil, apiErr
	}
	actor := actorFrom(ctx, snap)
	var out adminMailboxPasswordResetOutput
	out.Body.Mode = mode
	switch mode {
	case mailPasswordModeRandom:
		password, err := a.mail.ResetPassword(ctx, in.ID, actor)
		if err != nil {
			return nil, mailAPIError(err)
		}
		out.Body.OK = true
		out.Body.Password = password
	case mailPasswordModeManual:
		password, apiErr := validateManualMailPassword(newPassword, confirmPassword)
		if apiErr != nil {
			return nil, apiErr
		}
		if err := a.mail.SetMailboxPassword(ctx, in.ID, password, actor); err != nil {
			return nil, mailAPIError(err)
		}
		out.Body.OK = true
	}
	return &out, nil
}

// normalizeMailPasswordMode applies the default (random) and accepts only
// random|manual. follow_hive is removed: mailbox passwords are independent app
// passwords and never sync with the FDE2E login password.
func normalizeMailPasswordMode(raw string, admin bool) (string, *apierr.Error) {
	_ = admin
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return mailPasswordModeRandom, nil
	}
	switch mode {
	case mailPasswordModeRandom, mailPasswordModeManual:
		return mode, nil
	case "follow_hive":
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "mode=follow_hive 已移除").
			WithHint("邮箱密码为独立 app password，不再跟随 FDE2E 登录密码").
			WithAction("请选择 random 或 manual")
	default:
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "mode 不合法").
			WithDetails(apierr.Detail{Message: "必须是 random 或 manual", Location: "body.mode"})
	}
}

func validateManualMailPassword(newPassword, confirmPassword string) (string, *apierr.Error) {
	if err := auth.ValidatePasswordPolicy(newPassword); err != nil {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱密码须为 10-128 位").
			WithDetails(apierr.Detail{Message: "邮箱密码须为 10-128 位", Location: "body.newPassword"})
	}
	if newPassword != confirmPassword {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "两次输入的邮箱密码不一致").
			WithDetails(apierr.Detail{Message: "两次输入的邮箱密码不一致", Location: "body.confirmPassword"})
	}
	return newPassword, nil
}

// ---------------------------------------------------------------------------
// Admin: aliases
// ---------------------------------------------------------------------------

func (a *api) adminListAliases(ctx context.Context, in *adminAliasesInput) (*adminAliasesOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if in.MailboxID == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "mailboxId 必填")
	}
	if err := validateMailID(in.MailboxID, "query.mailboxId"); err != nil {
		return nil, err
	}
	aliases, err := mail.ListAliases(ctx, a.pool, in.MailboxID)
	if err != nil {
		return nil, internalError(a.logger, "list aliases", err)
	}
	var out adminAliasesOutput
	out.Body.Total = len(aliases)
	out.Body.Items = make([]mailAliasDTO, 0, len(aliases))
	for _, alias := range aliases {
		out.Body.Items = append(out.Body.Items, mailAliasDTO{
			ID: alias.ID, Address: alias.Address, Status: alias.Status, CreatedAt: alias.CreatedAt,
		})
	}
	return &out, nil
}

func (a *api) adminCreateAlias(ctx context.Context, in *adminAliasCreateInput) (*adminAliasCreateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := a.enforceMailAdminRateLimit(ctx, snap, a.mailAdminWriteLimiter, "alias-create", "新增别名"); err != nil {
		return nil, err
	}
	if err := validateMailID(in.Body.MailboxID, "body.mailboxId"); err != nil {
		return nil, err
	}
	alias, err := a.mail.CreateAlias(ctx, mail.CreateAliasParams{
		MailboxID: in.Body.MailboxID,
		Address:   in.Body.Address,
		CreatedBy: &snap.AccountID,
		Actor:     actorFrom(ctx, snap),
	})
	if err != nil {
		return nil, mailAPIError(err)
	}
	var out adminAliasCreateOutput
	out.Body.Alias = mailAliasDTO{ID: alias.ID, Address: alias.Address, Status: alias.Status, CreatedAt: alias.CreatedAt}
	return &out, nil
}

func (a *api) adminDeleteAlias(ctx context.Context, in *adminAliasInput) (*adminMailOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if err := validateMailID(in.ID, "path.id"); err != nil {
		return nil, err
	}
	if err := a.mail.DeleteAlias(ctx, in.ID, actorFrom(ctx, snap)); err != nil {
		return nil, mailAPIError(err)
	}
	return &adminMailOKOutput{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// Admin: ops
// ---------------------------------------------------------------------------

func (a *api) adminReconcileMail(ctx context.Context, _ *struct{}) (*adminMailOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if !a.mail.ReconcileOnce(ctx) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "邮件同步正在运行").
			WithHint("请稍后刷新查看结果")
	}
	a.mail.RecordReconcile(ctx, actorFrom(ctx, snap))
	return &adminMailOKOutput{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

func (a *api) adminRetryMailJobs(ctx context.Context, in *adminMailJobsRetryInput) (*adminMailJobsRetryOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	if in.Body.MailboxID != "" {
		if err := validateMailID(in.Body.MailboxID, "body.mailboxId"); err != nil {
			return nil, err
		}
	}
	retried, err := a.mail.RetryFailedJobs(ctx, in.Body.MailboxID, actorFrom(ctx, snap))
	if err != nil {
		return nil, mailAPIError(err)
	}
	var out adminMailJobsRetryOutput
	out.Body.Retried = retried
	return &out, nil
}

func (a *api) adminMailHealth(ctx context.Context, _ *struct{}) (*adminMailHealthOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, mailScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.mail == nil || !a.mail.Enabled() {
		return nil, mailUnavailable()
	}
	return &adminMailHealthOutput{Body: a.mail.Health(ctx)}, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func noStoreMiddleware(ctx huma.Context, next func(huma.Context)) {
	ctx.SetHeader("Cache-Control", "no-store")
	next(ctx)
}

func mailUnavailable() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeMailEngineUnavailable, "邮件服务未配置或暂不可用").
		WithHint("MAIL_ENGINE_URL / MAIL_ADMIN_PASSWORD 未配置，或 Stalwart 未启动").
		WithAction("请检查邮件服务部署")
}

func mailAPIError(err error) *apierr.Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mail.ErrDisabled):
		return mailUnavailable()
	case errors.Is(err, mail.ErrNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeMailNotFound, "邮箱或别名不存在")
	case errors.Is(err, mail.ErrAddressConflict):
		return apierr.New(http.StatusConflict, apierr.CodeMailAddressConflict, "邮箱地址已被占用").
			WithHint("该地址已作为邮箱或别名存在")
	case errors.Is(err, mail.ErrOwnerConflict):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该账号或员工已经有邮箱")
	case errors.Is(err, mail.ErrInvalidAddress):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱地址不合法").
			WithHint("local part 3–64 位小写字母数字，可含 . _ -，不能以符号开头/结尾")
	case errors.Is(err, mail.ErrQuotaRange):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱配额超出允许范围")
	case errors.Is(err, mail.ErrInvalidState):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "当前状态不允许该操作")
	case errors.Is(err, mail.ErrMailboxPending):
		return apierr.New(http.StatusConflict, apierr.CodeMailPending, "邮箱正在开通中，请稍后再试")
	case errors.Is(err, mail.ErrEngineUnavailable):
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeMailEngineUnavailable, "邮件引擎暂时不可用")
	default:
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "邮件服务暂时不可用")
	}
}

func actorFrom(ctx context.Context, snap session.Snapshot) mail.Actor {
	meta := requestMetaFrom(ctx)
	id := snap.AccountID
	return mail.Actor{AccountID: &id, Name: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
}

func toMailboxDTO(m *mail.Mailbox, aliases []mail.Alias, svc *mail.Service, includeClient bool) mailboxDTO {
	dto := mailboxDTO{
		ID: m.ID, Address: m.Address, LocalPart: m.LocalPart, Domain: m.Domain,
		OwnerType: m.OwnerType, OwnerAccountID: m.OwnerAccountID,
		OwnerUsername: m.OwnerUsername, OwnerDisplayName: m.OwnerDisplayName,
		DisplayName: m.DisplayName, Status: m.Status,
		QuotaBytes: m.QuotaBytes, UsedBytes: m.UsedBytes,
		PasswordSetAt: m.PasswordSetAt,
		CreatedAt:     m.CreatedAt,
	}
	if svc != nil {
		cfg := svc.PublicConfig()
		dto.WebmailURL = cfg.WebmailURL
		if includeClient {
			dto.Client = &mailClientSettings{
				IMAPHost: cfg.Hostname, IMAPPort: cfg.IMAPPort, IMAPSecure: cfg.IMAPSecure,
				SMTPHost: cfg.Hostname, SMTPPort: cfg.SMTPPort, SMTPSecure: cfg.SMTPSecure,
				SubmissionPort: cfg.SubmissionPort, Username: m.Address,
			}
		}
	}
	if aliases != nil {
		dto.Aliases = make([]mailAliasDTO, 0, len(aliases))
		for _, alias := range aliases {
			dto.Aliases = append(dto.Aliases, mailAliasDTO{
				ID: alias.ID, Address: alias.Address, Status: alias.Status, CreatedAt: alias.CreatedAt,
			})
		}
	}
	return dto
}

var mailIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// validateMailID rejects malformed UUIDs before they reach `$1::uuid`, where
// PostgreSQL would otherwise surface a 500 instead of a readable 400.
func validateMailID(id, field string) *apierr.Error {
	if mailIDPattern.MatchString(id) {
		return nil
	}
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "id 不合法").
		WithDetails(apierr.Detail{Message: "必须是 UUID", Location: field})
}

func validateMailboxFilter(status, ownerType string) *apierr.Error {
	switch status {
	case "", "pending", "active", "suspended", "deleted":
	default:
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "status 不合法")
	}
	switch ownerType {
	case "", "account":
	default:
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "ownerType 不合法（已收敛为 account）")
	}
	return nil
}

func normalizeMailPage(page, size int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size, (page - 1) * size
}
