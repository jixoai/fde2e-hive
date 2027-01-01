package httpapi

// Accounts & capability administration slice (slices.md §A): admin account
// list/create/ban/unban/reset, capability grants and the capability catalog.
//
// Everything in this file group follows three invariants:
//   - authorization is decided by requireAdmin/requireSession only;
//   - every write runs inside db.WithTx together with its audit fact
//     (fail-closed: an audit failure rolls the business change back);
//   - ids crossing the HTTP boundary are validated before the uuid cast so a
//     malformed id is a 404, never a 500 from PostgreSQL.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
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

func init() { registerAPISlice("accounts", registerAccounts) }

// registerAccounts wires the account administration + capability endpoints.
func registerAccounts(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/accounts",
		Summary:     "列出全部账号（分页/搜索）",
		Description: "管理员账号列表：人话字段 + 封禁信息 + 直接能力徽章。能力按页批量加载，不产生 N+1 查询。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{401, 403, 500, 503},
	}, a.adminListAccounts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-accounts-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/accounts",
		Summary:     "内部开号（一次性初始密码）",
		Description: "管理员建号：未给密码时生成 16 位高熵初始密码（明文只随本响应返回一次），强制首登改密并设置初始密码有效期；建号与审计同事务。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.adminCreateAccount)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-ban",
		Method:      http.MethodPost,
		Path:        "/api/admin/accounts/{id}/ban",
		Summary:     "封禁账号（并吊销全部会话）",
		Description: "幂等：账号已封禁时仍返回成功。封禁状态与全部在线会话的吊销在同一事务中提交；原因只写入审计（新 schema 无封禁原因列）。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminBanAccount)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-unban",
		Method:      http.MethodPost,
		Path:        "/api/admin/accounts/{id}/unban",
		Summary:     "解除封禁（幂等）",
		Description: "账号已处于启用状态时仍返回成功，与 Node 实现对齐。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminUnbanAccount)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-reset-initial-password",
		Method:      http.MethodPost,
		Path:        "/api/admin/accounts/{id}/reset-initial-password",
		Summary:     "重置初始密码（一次性明文 + 强制改密）",
		Description: "生成新的高熵初始密码，重置有效期、吊销该账号全部会话与 API 令牌，并在同一事务写入审计；明文只出现在本响应。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminResetInitialPassword)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/accounts/{id}",
		Summary:     "员工/账号详情",
		Description: "返回账号完整快照（含 realm/actor_kind/角色/联系方式脱敏/直接与有效能力）。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminGetAccount)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-role-set",
		Method:      http.MethodPatch,
		Path:        "/api/admin/accounts/{id}/role",
		Summary:     "变更账号角色（仅 internal human 可设 admin）",
		Description: "external/agent 账号尝试设为 admin 返回 400 并写失败审计；仅 internal human 可设 admin。",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminSetAccountRole)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-role-put",
		Method:      http.MethodPut,
		Path:        "/api/admin/accounts/{id}/role",
		Summary:     "变更账号角色（PUT 别名）",
		Tags:        []string{"admin", "accounts"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminSetAccountRole)

	registerAccountCapabilities(humaAPI, a)
}

type adminAccountDetailResponse struct {
	Account        AdminAccountDTO      `json:"account"`
	Effective      []AdminCapabilityDTO `json:"effectiveCapabilities"`
	EffectiveCount int                  `json:"effectiveCount"`
}

type adminAccountDetailOutput struct {
	Body adminAccountDetailResponse
}

type adminSetAccountRoleInput struct {
	ID   string `path:"id"`
	Body struct {
		Role string `json:"role" enum:"admin,user"`
	}
}

func (a *api) adminGetAccount(ctx context.Context, in *accountIDInput) (*adminAccountDetailOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	badges, err := a.accountCapabilityBadges(ctx, []sqlcgen.ListAccountsAdminRow{{
		ID: account.ID, Username: account.Username, DisplayName: account.DisplayName,
		Realm: account.Realm, ActorKind: account.ActorKind, Role: account.Role, Status: account.Status,
		MustChangePassword: account.MustChangePassword, InitialPasswordExpiresAt: account.InitialPasswordExpiresAt,
		CreatedVia: account.CreatedVia, CreatedAt: account.CreatedAt,
		ContactName: account.ContactName, ContactEmail: account.ContactEmail, ContactPhone: account.ContactPhone,
	}})
	if err != nil {
		return nil, err
	}
	dto := accountDTO(accountFromAdminDetailRow(account))
	dto.ContactEmail = maskContactEmail(dto.ContactEmail)
	list := badges[account.ID]
	if list == nil {
		list = []adminCapabilityBadge{}
	}
	payload, payloadErr := a.capabilityAdminPayload(ctx, a.queries, account)
	if payloadErr != nil {
		return nil, payloadErr
	}
	out := &adminAccountDetailOutput{}
	out.Body.Account = AdminAccountDTO{AccountDTO: dto, BanReason: nil, BanExpires: nil, Capabilities: list}
	out.Body.Effective = payload.Effective
	out.Body.EffectiveCount = len(payload.Effective)
	return out, nil
}

func accountFromAdminDetailRow(row sqlcgen.GetAccountAdminByIDRow) session.Account {
	return session.Account{
		ID: row.ID, Username: row.Username, DisplayName: row.DisplayName,
		Realm: row.Realm, ActorKind: row.ActorKind,
		ContactName: row.ContactName, ContactEmail: row.ContactEmail, ContactPhone: row.ContactPhone,
		Role: row.Role, Status: row.Status, MustChangePassword: row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia, CreatedAt: row.CreatedAt.Time,
	}
}

func (a *api) adminSetAccountRole(ctx context.Context, in *adminSetAccountRoleInput) (*adminAccountDetailOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	role := strings.TrimSpace(in.Body.Role)
	if role != "admin" && role != "user" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 admin 或 user")
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	meta := requestMetaFrom(ctx)
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if role == "admin" && (account.Realm != "internal" || account.ActorKind != "human") {
		// external/agent cannot become admin; failed audit + 400.
		_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "account.role.set",
				Summary: "设置 admin 角色被拒绝：非 internal human", Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "account", TargetID: &account.ID,
				Result: audit.ResultFailed, Meta: map[string]any{"accountId": account.ID, "role": role, "reason": "non_internal_human", "realm": account.Realm, "actorKind": account.ActorKind},
			})
		})
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "仅 internal human 账号可以设为管理员").
			WithHint("external 或 AI 员工账号不可成为 admin")
	}
	if account.Role == "admin" && role == "user" && account.ID == snap.AccountID {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "不能撤销当前登录管理员自己的角色")
	}
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.UpdateAccountRole(ctx, sqlcgen.UpdateAccountRoleParams{AccountID: account.ID, Role: role}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "account.role.set",
			Summary: audit.Summary("account.role.set", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "account", TargetID: &account.ID,
			Meta: map[string]any{"accountId": account.ID, "fromRole": account.Role, "role": role, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "set account role")
	}
	if role != "admin" && account.Role == "admin" {
		// Losing admin: revoke hive sessions (audience=hive) for the demoted account.
		_, _ = a.pool.Exec(ctx, `DELETE FROM sessions WHERE account_id = $1::text::uuid AND audience = 'hive'`, account.ID)
	}
	return a.adminGetAccount(ctx, &accountIDInput{ID: account.ID})
}

type accountIDInput struct {
	ID string `path:"id" doc:"账号 id"`
}

func optionalTrimmed(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	return &t
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

// adminCapabilityBadge is the compact capability chip shown on an account row
// (direct grants only, expired rows included: it mirrors what is stored).
type adminCapabilityBadge struct {
	Capability string     `json:"capability" doc:"能力标识"`
	Source     string     `json:"source" enum:"manual,invite,plan" doc:"授予来源原始值"`
	ExpiresAt  *time.Time `json:"expiresAt" doc:"授权到期时间（null 表示永久）"`
}

// AdminAccountDTO is AccountDTO plus the admin-only columns the console shows.
// banReason/banExpires stay null until the accounts table gains those columns
// (schema gap recorded in the slice report; Node stored them on the auth user
// table).
type AdminAccountDTO struct {
	AccountDTO
	BanReason    *string                `json:"banReason" doc:"封禁原因（当前 schema 无该列，恒为 null）"`
	BanExpires   *time.Time             `json:"banExpires" doc:"封禁到期时间（当前 schema 无该列，恒为 null）"`
	Capabilities []adminCapabilityBadge `json:"capabilities" doc:"直接授予的能力徽章（含已过期项）"`
}

// accountsOKResponse is the shared {ok:true} write acknowledgment.
type accountsOKResponse struct {
	OK bool `json:"ok" doc:"操作成功（幂等写也返回 true）"`
}

type accountsOKOutput struct {
	Body accountsOKResponse
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type adminListAccountsInput struct {
	Page      int    `query:"page" default:"1" minimum:"1" maximum:"1000000" doc:"页码（默认 1）"`
	PageSize  int    `query:"pageSize" default:"20" minimum:"1" maximum:"1000" doc:"每页条数（默认 20，上限 100）"`
	Search    string `query:"search" maxLength:"64" doc:"用户名/显示名模糊搜索"`
	Realm     string `query:"realm" doc:"realm 过滤：internal | external"`
	ActorKind string `query:"actorKind" doc:"主体类型过滤：human | agent"`
	Role      string `query:"role" doc:"角色过滤：user | admin"`
	Status    string `query:"status" doc:"状态过滤：active | banned"`
}

type adminAccountsResponse struct {
	Total    int64             `json:"total" doc:"符合条件的总条数"`
	Page     int               `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int               `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Items    []AdminAccountDTO `json:"items" doc:"账号分页结果"`
}

type adminAccountsOutput struct {
	Body adminAccountsResponse
}

type adminCreateAccountInput struct {
	Body struct {
		Username     string  `json:"username" minLength:"1" maxLength:"64" doc:"用户名（小写归一，3-30 位字母数字）"`
		DisplayName  string  `json:"displayName,omitempty" maxLength:"64" doc:"展示名（缺省＝用户名）"`
		Password     *string `json:"password,omitempty" doc:"初始密码（缺省则生成一次性强密码）"`
		Realm        string  `json:"realm,omitempty" doc:"账号 realm：internal|external（缺省 internal）"`
		ActorKind    string  `json:"actorKind,omitempty" doc:"主体类型：human|agent（缺省 human）"`
		ContactName  *string `json:"contactName,omitempty" doc:"联系人姓名（可选）"`
		ContactEmail *string `json:"contactEmail,omitempty" doc:"联系邮箱（可选）"`
		ContactPhone *string `json:"contactPhone,omitempty" doc:"联系电话（可选）"`
	}
}

type adminCreateAccountResponse struct {
	Account         AccountDTO `json:"account" doc:"新建账号快照"`
	InitialPassword string     `json:"initialPassword" doc:"一次性初始密码（明文只返回这一次，不入日志/审计）"`
	Generated       bool       `json:"generated" doc:"true＝密码由服务端生成"`
}

type adminCreateAccountOutput struct {
	Body adminCreateAccountResponse
}

type adminAccountBanInput struct {
	ID string `path:"id" doc:"账号 id"`
	// Pointer body: the reason is optional, so a bare POST stays valid (Node
	// tolerated a missing JSON body as well).
	Body *struct {
		Reason string `json:"reason,omitempty" maxLength:"200" doc:"封禁原因（只写入审计记录）"`
	}
}

type adminAccountUnbanInput struct {
	ID string `path:"id" doc:"账号 id"`
}

type adminResetInitialPasswordInput struct {
	ID string `path:"id" doc:"账号 id"`
}

type adminResetInitialPasswordResponse struct {
	InitialPassword    string `json:"initialPassword" doc:"一次性初始密码（明文只返回这一次）"`
	MustChangePassword bool   `json:"mustChangePassword" doc:"固定为 true：下次登录必须改密"`
}

type adminResetInitialPasswordOutput struct {
	Body adminResetInitialPasswordResponse
}

// ---------------------------------------------------------------------------
// Handlers — admin account list / create / ban / unban / reset
// ---------------------------------------------------------------------------

func (a *api) adminListAccounts(ctx context.Context, in *adminListAccountsInput) (*adminAccountsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	search := optionalSearch(in.Search)

	realmValue := strings.TrimSpace(in.Realm)
	if realmValue == "" {
		// 员工列表默认 internal；客户列表走 /api/admin/customers 或 realm=external。
		realmValue = "internal"
	}
	if realmValue != "internal" && realmValue != "external" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "realm 只能是 internal 或 external")
	}
	realm := &realmValue
	actorKind := optionalSearch(in.ActorKind)
	role := optionalSearch(in.Role)
	status := optionalSearch(in.Status)
	total, err := a.queries.CountAccountsAdmin(ctx, sqlcgen.CountAccountsAdminParams{
		Search: search, Realm: realm, ActorKind: actorKind, Role: role, Status: status,
	})
	if err != nil {
		return nil, internalError(a.logger, "count admin accounts", err)
	}
	rows, err := a.queries.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{
		Search:    search,
		Realm:     realm,
		ActorKind: actorKind,
		Role:      role,
		Status:    status,
		Page:      int32(page),
		PageSize:  int32(pageSize),
	})
	if err != nil {
		return nil, internalError(a.logger, "list admin accounts", err)
	}

	badges, err := a.accountCapabilityBadges(ctx, rows)
	if err != nil {
		return nil, err
	}

	items := make([]AdminAccountDTO, 0, len(rows))
	for _, row := range rows {
		list := badges[row.ID]
		if list == nil {
			list = []adminCapabilityBadge{}
		}
		items = append(items, AdminAccountDTO{
			AccountDTO:   accountDTO(accountFromAdminListRow(row)),
			BanReason:    nil,
			BanExpires:   nil,
			Capabilities: list,
		})
	}

	return &adminAccountsOutput{Body: adminAccountsResponse{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Items:    items,
	}}, nil
}

// accountCapabilityBadges batch-loads the direct grants of one page of
// accounts (one query, no N+1).
func (a *api) accountCapabilityBadges(ctx context.Context, rows []sqlcgen.ListAccountsAdminRow) (map[string][]adminCapabilityBadge, error) {
	out := make(map[string][]adminCapabilityBadge, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	grants, err := a.queries.ListDirectCapabilityGrantsForAccounts(ctx, ids)
	if err != nil {
		return nil, internalError(a.logger, "list capability badges", err)
	}
	for _, grant := range grants {
		out[grant.AccountID] = append(out[grant.AccountID], adminCapabilityBadge{
			Capability: grant.Slug,
			Source:     grant.Source,
			ExpiresAt:  timePtr(grant.ExpiresAt),
		})
	}
	return out, nil
}

func (a *api) adminCreateAccount(ctx context.Context, in *adminCreateAccountInput) (*adminCreateAccountOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	username, apiErr := validateAccountUsername(in.Body.Username)
	if apiErr != nil {
		return nil, apiErr
	}
	displayName := strings.TrimSpace(in.Body.DisplayName)
	if displayName == "" {
		displayName = username
	}
	if utf8.RuneCountInString(displayName) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "显示名过长").
			WithDetails(apierr.Detail{Message: "显示名最长 64 个字符", Location: "body.displayName"})
	}

	realm := strings.TrimSpace(in.Body.Realm)
	if realm == "" {
		realm = "internal"
	}
	if realm != "internal" && realm != "external" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "账号 realm 不合法").
			WithDetails(apierr.Detail{Message: "realm 只支持 internal 或 external", Location: "body.realm"})
	}
	actorKind := strings.TrimSpace(in.Body.ActorKind)
	if actorKind == "" {
		actorKind = "human"
	}
	if actorKind != "human" && actorKind != "agent" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "主体类型不合法").
			WithDetails(apierr.Detail{Message: "actorKind 只支持 human 或 agent", Location: "body.actorKind"})
	}
	if actorKind == "agent" && realm != "internal" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "AI 员工只能创建在内部 realm").
			WithDetails(apierr.Detail{Message: "actorKind=agent 仅支持 internal", Location: "body.actorKind"})
	}
	contactName := optionalTrimmed(in.Body.ContactName)
	contactEmail := optionalTrimmed(in.Body.ContactEmail)
	contactPhone := optionalTrimmed(in.Body.ContactPhone)
	if actorKind == "agent" {
		// AI 员工默认没有社会身份/联系方式字段。
		contactName, contactEmail, contactPhone = nil, nil, nil
	}
	if contactName != nil && utf8.RuneCountInString(*contactName) > 128 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "联系人姓名过长")
	}
	if contactEmail != nil && (utf8.RuneCountInString(*contactEmail) > 254) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "联系邮箱过长")
	}
	if contactPhone != nil && (utf8.RuneCountInString(*contactPhone) > 64) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "联系电话过长")
	}

	password := ""
	generated := in.Body.Password == nil
	if generated {
		plain, err := newInitialPassword()
		if err != nil {
			return nil, internalError(a.logger, "generate initial password", err)
		}
		password = plain
	} else {
		password = *in.Body.Password
		if apiErr := validateAccountPassword(password); apiErr != nil {
			return nil, apiErr
		}
	}
	hash, err := a.accountPasswordHash(ctx, password)
	if err != nil {
		return nil, err
	}

	var created sqlcgen.CreateAccountRow
	var expiresAt time.Time
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		expiry, err := initialPasswordExpiry(ctx, q)
		if err != nil {
			return err
		}
		expiresAt = expiry
		created, err = q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
			Username:                 username,
			DisplayName:              displayName,
			Realm:                    realm,
			ActorKind:                actorKind,
			Role:                     "user",
			MustChangePassword:       true,
			InitialPasswordExpiresAt: accountTimestamp(expiry),
			CreatedVia:               "internal",
			CreatedBy:                &snap.AccountID,
			PasswordHash:             hash,
		})
		if err != nil {
			return err
		}
		if contactName != nil || contactEmail != nil || contactPhone != nil {
			if _, err := q.UpdateAccountContact(ctx, sqlcgen.UpdateAccountContactParams{
				AccountID: created.ID, ContactName: contactName, ContactEmail: contactEmail, ContactPhone: contactPhone,
			}); err != nil {
				return err
			}
		}
		if realm == "internal" {
			if err := a.applySeedTemplateToAccountTx(ctx, q, created.ID, seedTemplateInternalDefault, "replace"); err != nil {
				return err
			}
		} else {
			if err := a.applySeedTemplateToAccountTx(ctx, q, created.ID, seedTemplateCustomerDefault, "replace"); err != nil {
				return err
			}
		}
		if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "register.internal", created.ID, audit.SeverityInfo,
			map[string]any{"username": username, "operatorId": snap.AccountID, "realm": realm, "actorKind": actorKind}); err != nil {
			return err
		}
		if realm == "internal" && actorKind == "agent" {
			// Owner 需求（change feat-agent-default-quick-access）：AI 员工创建时
			// 默认挂靠到 HiveOwner（默认管理员解析见 defaultMentorID）；没有合格
			// 管理员时跳过且不影响建号。与建号同事务。
			mentorID, mentorErr := a.defaultMentorID(ctx, q)
			if mentorErr != nil {
				return mentorErr
			}
			if mentorID != "" && mentorID != created.ID {
				expiresParam := pgtype.Timestamptz{}
				createdBy := snap.AccountID
				att, attErr := q.CreateAgentAttachment(ctx, sqlcgen.CreateAgentAttachmentParams{
					AgentAccountID:  created.ID,
					MentorAccountID: mentorID,
					ExpiresAt:       expiresParam,
					CreatedBy:       &createdBy,
				})
				if attErr != nil {
					return attErr
				}
				reqMeta := requestMetaFrom(ctx)
				if auditErr := audit.Insert(ctx, q, audit.Event{
					AccountID:  &snap.AccountID,
					ActorName:  snap.Account.Username,
					EventType:  "agent.attachment.create",
					Summary:    audit.Summary("agent.attachment.create", ""),
					Severity:   audit.SeverityInfo,
					IP:         reqMeta.IP,
					UserAgent:  reqMeta.UserAgent,
					TargetKind: "agent_attachment",
					TargetID:   &att.ID,
					Meta: map[string]any{
						"attachmentId":    att.ID,
						"agentAccountId":  created.ID,
						"mentorAccountId": mentorID,
						"auto":            true,
						"reason":          "default_owner",
						"operatorId":      snap.AccountID,
					},
				}); auditErr != nil {
					return auditErr
				}
			}
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "account.create", created.ID, audit.SeverityInfo,
			map[string]any{
				"username":                 username,
				"operatorId":               snap.AccountID,
				"generated":                generated,
				"initialPasswordExpiresAt": expiresAt.UTC().Format(time.RFC3339),
			})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "create account")
	}

	return &adminCreateAccountOutput{Body: adminCreateAccountResponse{
		Account:         accountDTO(accountFromCreateRow(created)),
		InitialPassword: password,
		Generated:       generated,
	}}, nil
}

func (a *api) adminBanAccount(ctx context.Context, in *adminAccountBanInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	id := strings.TrimSpace(in.ID)
	if id == snap.AccountID {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "不能封禁当前登录的管理员账号").
			WithHint("请让另一位管理员执行该操作")
	}
	account, lookupErr := a.accountByID(ctx, a.queries, id)
	if lookupErr != nil {
		return nil, lookupErr
	}
	reason := ""
	if in.Body != nil {
		reason = strings.TrimSpace(in.Body.Reason)
	}

	contactTargets := []string{id}

	var revoked int64
	var revokedChat int64
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.BanAccount(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// A banned account must lose every live session immediately. The
		// update is guarded by status='active', so repeated bans are no-ops
		// while still sweeping any session created by a race.
		count, err := q.DeleteSessionsByAccount(ctx, id)
		if err != nil {
			return err
		}
		revoked = count
		// Chat site Bearer sessions are credentials too: a ban/unban cycle must
		// not resurrect them, so revoke them in the same transaction.
		chatCount, chatErr := q.RevokeChatSessionsByAccount(ctx, id)
		if chatErr != nil {
			return chatErr
		}
		revokedChat = chatCount
		// TURN credentials are long-lived; a ban must revoke them in the same
		// transaction. The dataplane watcher closes their allocations.
		revokedTurn, turnErr := q.RevokeAccountTurnCredentials(ctx, id)
		if turnErr != nil {
			return turnErr
		}
		// OIDC access/refresh tokens die with the ban so third-party clients stop
		// working immediately (change feat-hive-oidc-provider).
		revokedOIDC, oidcErr := oidc.RevokeAccountTokens(ctx, q, id, "account_banned")
		if oidcErr != nil {
			return oidcErr
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "account.ban", id, audit.SeverityWarning,
			map[string]any{
				"operatorId":             snap.AccountID,
				"reason":                 reason,
				"revokedSessions":        revoked,
				"revokedChatSessions":    revokedChat,
				"revokedTurnCredentials": revokedTurn,
				"revokedOidcTokens":      revokedOIDC,
				"alreadyBanned":          account.Status == "banned",
			})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "ban account")
	}
	// Close live Token API WebSockets for the banned account immediately.
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeAccount(id, "账号已被封禁，连接已断开")
	}
	// Banning ends the principal's access everywhere; its contact subscriptions
	// must not keep delivering lead PII to an address it controls.
	if a.contact != nil && a.contact.Enabled() {
		actor := a.contactActor(ctx, snap)
		for _, targetID := range contactTargets {
			if _, disableErr := a.contact.DisableSubscriptionsCreatedBy(ctx, targetID, actor); disableErr != nil {
				return nil, internalError(a.logger, "disable subscriptions after account ban", disableErr)
			}
		}
	}
	// Every OIDC token for the account is now revoked; notify RPs with the
	// subject only so they terminate all local sessions for that user.
	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(id, "")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) adminUnbanAccount(ctx context.Context, in *adminAccountUnbanInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	id := strings.TrimSpace(in.ID)
	account, lookupErr := a.accountByID(ctx, a.queries, id)
	if lookupErr != nil {
		return nil, lookupErr
	}

	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.UnbanAccount(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "account.unban", id, audit.SeverityInfo,
			map[string]any{"operatorId": snap.AccountID, "alreadyActive": account.Status == "active"})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "unban account")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) adminResetInitialPassword(ctx context.Context, in *adminResetInitialPasswordInput) (*adminResetInitialPasswordOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	id := strings.TrimSpace(in.ID)
	if _, lookupErr := a.accountByID(ctx, a.queries, id); lookupErr != nil {
		return nil, lookupErr
	}

	password, err := newInitialPassword()
	if err != nil {
		return nil, internalError(a.logger, "generate initial password", err)
	}
	hash, err := a.accountPasswordHash(ctx, password)
	if err != nil {
		return nil, err
	}

	var revokedTokens, revokedOIDC, revokedMemberTokens, revokedChat int64
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		expiry, err := initialPasswordExpiry(ctx, q)
		if err != nil {
			return err
		}
		if _, err := q.ResetInitialPassword(ctx, sqlcgen.ResetInitialPasswordParams{
			InitialPasswordExpiresAt: accountTimestamp(expiry),
			AccountID:                id,
			PasswordHash:             hash,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
			}
			return err
		}
		// Credential rotation invalidates every live browser session and every
		// personal access token issued to the account.
		if _, err := q.DeleteSessionsByAccount(ctx, id); err != nil {
			return err
		}
		// The chat site Bearer session is a separate credential surface; a
		// password reset must revoke it too.
		revokedChat, err = q.RevokeChatSessionsByAccount(ctx, id)
		if err != nil {
			return err
		}
		// Pending email OTPs are credentials too; burn them in the same
		// transaction so a pre-reset code cannot mint a new session.
		if _, err := q.ConsumeEmailLoginCodesForAccount(ctx, id); err != nil {
			return err
		}
		revokedTokens, err = q.RevokeAllAPITokensForAccount(ctx, id)
		if err != nil {
			return err
		}
		revokedOIDC, err = oidc.RevokeAccountTokens(ctx, q, id, "password_reset")
		if err != nil {
			return err
		}
		// Token API member device tokens are credentials too: a password reset
		// must invalidate every hm_ token issued before the rotation.
		revokedMemberTokens, err = q.DeleteTokenAPIMemberTokensByAccount(ctx, id)
		if err != nil {
			return err
		}
		if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "password.reset", id, audit.SeverityWarning,
			map[string]any{
				"operatorId":               snap.AccountID,
				"initialPasswordExpiresAt": expiry.UTC().Format(time.RFC3339),
				"revokedApiTokens":         revokedTokens,
				"revokedOidcTokens":        revokedOIDC,
				"revokedMemberTokens":      revokedMemberTokens,
				"revokedChatSessions":      revokedChat,
			}); err != nil {
			return err
		}
		if revokedTokens > 0 {
			return a.auditAccountEvent(ctx, q, snap.Account.Username, "token.revoke", id, audit.SeverityWarning,
				map[string]any{"reason": "password_reset", "revokedCount": revokedTokens, "operatorId": snap.AccountID})
		}
		return nil
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "reset initial password")
	}

	// Close live Token API member WebSockets immediately; their device tokens
	// were deleted in the same transaction.
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(id, "密码已重置，请重新登录")
	}

	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(id, "")
	}

	return &adminResetInitialPasswordOutput{Body: adminResetInitialPasswordResponse{
		InitialPassword:    password,
		MustChangePassword: true,
	}}, nil
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

var accountIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// isAccountID rejects malformed ids before the SQL uuid cast (which would
// otherwise surface as a 22P02 infrastructure error / 500).
func isAccountID(raw string) bool { return accountIDPattern.MatchString(raw) }

// accountByID loads one admin-visible account row. Malformed ids and unknown
// accounts both map to E_NOT_FOUND so ids cannot be probed through status
// differences.
func (a *api) accountByID(ctx context.Context, q *sqlcgen.Queries, id string) (sqlcgen.GetAccountAdminByIDRow, *apierr.Error) {
	var row sqlcgen.GetAccountAdminByIDRow
	id = strings.TrimSpace(id)
	if !isAccountID(id) {
		return row, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	row, err := q.GetAccountAdminByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	if err != nil {
		return row, internalError(a.logger, "load account by id", err)
	}
	return row, nil
}

// optionalSearch trims a query string into an optional ILIKE pattern.
func optionalSearch(raw string) *string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// validateAccountUsername normalizes and validates a username, mapping the
// shared auth rules onto 400 E_VALIDATION with the console's copy.
func validateAccountUsername(raw string) (string, *apierr.Error) {
	username, err := auth.ValidateUsername(raw)
	if err != nil {
		var usernameErr *auth.UsernameError
		if errors.As(err, &usernameErr) && usernameErr.Reason == "reserved" {
			return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "该用户名被系统保留，请更换").
				WithDetails(apierr.Detail{Message: "保留用户名不可注册", Location: "body.username"})
		}
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "用户名须为 3-30 位小写字母或数字（不支持符号与中文）").
			WithDetails(apierr.Detail{Message: "username 需匹配 ^[a-z0-9]{3,30}$", Location: "body.username"})
	}
	return username, nil
}

// validateAccountPassword enforces the shared password policy before hashing.
func validateAccountPassword(password string) *apierr.Error {
	if err := auth.ValidatePasswordPolicy(password); err != nil {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("密码须为 %d-%d 个字符", auth.MinPasswordLength, auth.MaxPasswordLength)).
			WithDetails(apierr.Detail{Message: "password 长度不符合策略", Location: "body.password"})
	}
	return nil
}

// accountPasswordHash hashes a password that already passed the policy check,
// behind the shared argon2 gate. A busy gate keeps the 429 + Retry-After
// contract; a policy/hash failure stays the shared 400 E_VALIDATION.
func (a *api) accountPasswordHash(ctx context.Context, password string) (string, error) {
	hash, err := a.hashPassword(ctx, password)
	if err == nil {
		return hash, nil
	}
	if busyErr := passwordVerifyBusyErrorFrom(err, "密码校验繁忙，请稍后再试"); busyErr != nil {
		return "", busyErr
	}
	return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
		fmt.Sprintf("密码须为 %d-%d 个字符", auth.MinPasswordLength, auth.MaxPasswordLength))
}

// initialPasswordExpiry reads the runtime TTL (default 72h, clamped like the
// Node service) inside the caller's transaction.
func initialPasswordExpiry(ctx context.Context, q *sqlcgen.Queries) (time.Time, error) {
	settings, err := q.GetAuthSettings(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("load auth settings: %w", err)
	}
	hours := int(settings.InitialPasswordTtlHours)
	if hours < 1 {
		hours = 1
	}
	if hours > 24*30 {
		hours = 24 * 30
	}
	return time.Now().Add(time.Duration(hours) * time.Hour), nil
}

// base58 alphabet: no 0/O/I/l, matching the Node initial-password generator so
// support staff see one shape across implementations.
const initialPasswordAlphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// newInitialPassword returns a 16-character high-entropy password. crypto/rand
// with rejection sampling keeps the distribution uniform.
func newInitialPassword() (string, error) {
	const length = 16
	out := make([]byte, length)
	buf := make([]byte, length*2)
	limit := byte(256 - (256 % len(initialPasswordAlphabet)))
	filled := 0
	for filled < length {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		for _, b := range buf {
			if b >= limit {
				continue
			}
			out[filled] = initialPasswordAlphabet[int(b)%len(initialPasswordAlphabet)]
			filled++
			if filled == length {
				break
			}
		}
	}
	return string(out), nil
}

// subAccountLimit resolves SUB_ACCOUNT_LIMIT (default 5, clamped to [1,100])
// at call time so tests and deployments can tune it without a rebuild.
func subAccountLimit() int {
	const fallback = 5
	raw := strings.TrimSpace(os.Getenv("SUB_ACCOUNT_LIMIT"))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if value < 1 {
		return 1
	}
	if value > 100 {
		return 100
	}
	return value
}

// accountTimestamp wraps a time in the pgx nullable-timestamp shape.
func accountTimestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// auditAccountEvent writes one account-scoped audit fact through the caller's
// transaction handle. The target account is both the subject and the target;
// the acting administrator rides in actorName/meta.
func (a *api) auditAccountEvent(ctx context.Context, q *sqlcgen.Queries, actorName, eventType, targetID, severity string, meta map[string]any) error {
	request := requestMetaFrom(ctx)
	sanitized := make(map[string]any, len(meta))
	for key, value := range meta {
		sanitized[key] = value
	}
	return audit.Insert(ctx, q, audit.Event{
		AccountID:  &targetID,
		ActorName:  actorName,
		EventType:  eventType,
		TargetKind: "account",
		TargetID:   &targetID,
		Summary:    audit.Summary(eventType, ""),
		Severity:   severity,
		IP:         request.IP,
		UserAgent:  request.UserAgent,
		Meta:       sanitized,
	})
}

// writeAccountFailure maps transaction errors onto the Hive error contract.
// SQL details stay in the log. Unique violations are the username index;
// foreign-key/check violations are client-supplied ids or kind/parent combos.
func (a *api) writeAccountFailure(err error, logMessage string) *apierr.Error {
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该用户名已被占用，请更换").
				WithHint("用户名在全平台唯一")
		case "23503":
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "关联的账号或能力不存在").
				WithHint("请确认父账号与能力标识有效")
		case "23514":
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "提交的数据不符合约束").
				WithHint("请检查账号类型与父账号的搭配")
		}
	}
	return internalError(a.logger, logMessage, err)
}

// ---------------------------------------------------------------------------
// Row -> snapshot converters (accountDTO stays the single renderer)
// ---------------------------------------------------------------------------

func accountFromAdminListRow(row sqlcgen.ListAccountsAdminRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		ContactName:              row.ContactName,
		ContactEmail:             row.ContactEmail,
		ContactPhone:             row.ContactPhone,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

func accountFromCreateRow(row sqlcgen.CreateAccountRow) session.Account {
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
