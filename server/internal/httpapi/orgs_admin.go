// Admin org management API (change hive-account-domains task 3.3) and customer
// management + lead conversion (task 3.2).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"github.com/danielgtaylor/huma/v2"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

type adminOrgSummaryDTO struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Slug             *string   `json:"slug"`
	Status           string    `json:"status"`
	OwnerAccountID   string    `json:"ownerAccountId"`
	OwnerUsername    string    `json:"ownerUsername"`
	OwnerDisplayName string    `json:"ownerDisplayName"`
	SeatLimit        *int      `json:"seatLimit"`
	SeatsUsed        int       `json:"seatsUsed"`
	MemberCount      int       `json:"memberCount"`
	AppCount         int       `json:"appCount"`
	CreatedAt        time.Time `json:"createdAt"`
}

type adminOrgsPageOutput struct {
	Body struct {
		Total    int64                `json:"total"`
		Page     int                  `json:"page"`
		PageSize int                  `json:"pageSize"`
		Items    []adminOrgSummaryDTO `json:"items"`
	}
}

type adminOrgsListInput struct {
	Page     int    `query:"page" default:"1"`
	PageSize int    `query:"pageSize" default:"20"`
	Search   string `query:"search" maxLength:"64"`
	Status   string `query:"status"`
}

type adminOrgDetailOutput struct {
	Body struct {
		Org            adminOrgSummaryDTO      `json:"org"`
		Members        []orgMemberDTO          `json:"members"`
		Invitations    []orgInvitationDTO      `json:"invitations"`
		Grants         []orgCapabilityGrantDTO `json:"grants"`
		Authorizations []appAuthorizationDTO   `json:"authorizations"`
	}
}

type orgCapabilityGrantDTO struct {
	Slug       string  `json:"slug"`
	Name       string  `json:"name"`
	Source     string  `json:"source"`
	TemplateID *string `json:"templateId"`
	AppKey     *string `json:"appKey"`
	GrantedAt  string  `json:"grantedAt,omitempty"`
}

type adminOrgUpdateInput struct {
	ID   string `path:"id"`
	Body struct {
		Name      *string `json:"name,omitempty"`
		Slug      *string `json:"slug,omitempty"`
		SeatLimit *int    `json:"seatLimit,omitempty"`
		Status    *string `json:"status,omitempty" enum:"active,suspended"`
		Reason    *string `json:"reason,omitempty" doc:"状态变更原因（只写入审计）"`
	}
}

type adminOrgMemberInput struct {
	ID   string `path:"id"`
	Body struct {
		Username    string  `json:"username,omitempty" doc:"外部成员用户名（已有账号则加入；不存在则创建 external human 账号后加入）"`
		AccountID   string  `json:"accountId,omitempty" doc:"账号 id（与 username 二选一）"`
		Role        string  `json:"role,omitempty" enum:"owner,admin,member"`
		ExpiresAt   *string `json:"expiresAt,omitempty"`
		DisplayName *string `json:"displayName,omitempty" doc:"新建账号时的展示名（缺省＝用户名）"`
		Password    *string `json:"password,omitempty" doc:"新建账号时的初始密码（缺省生成一次性强密码）"`
	}
}

type adminOrgMemberAddOutput struct {
	Body struct {
		OK              bool          `json:"ok" doc:"操作成功"`
		Account         *AccountDTO   `json:"account,omitempty" doc:"新建账号快照（仅新建时返回）"`
		InitialPassword *string       `json:"initialPassword,omitempty" doc:"一次性初始密码（仅新建时返回）"`
		Generated       bool          `json:"generated,omitempty" doc:"true＝初始密码由服务端生成"`
		Member          *orgMemberDTO `json:"member,omitempty" doc:"组织成员关系"`
	}
}

type adminOrgMemberRoleInput struct {
	ID        string `path:"id"`
	AccountID string `path:"accountId"`
	Body      struct {
		Role string `json:"role" enum:"owner,admin,member"`
	}
}

type adminOrgMemberRemoveInput struct {
	ID        string `path:"id"`
	AccountID string `path:"accountId"`
}

type adminOrgGrantsInput struct {
	ID   string `path:"id"`
	Body struct {
		Slug      string   `json:"slug,omitempty" doc:"能力 slug（添加/移除）"`
		ExpiresAt *string  `json:"expiresAt,omitempty"`
		Slugs     []string `json:"slugs,omitempty" doc:"整套替换的 slug 列表（PUT）"`
	}
}

func init() { registerAPISlice("admin-orgs-customers", registerAdminOrgsAndCustomers) }

func registerAdminOrgsAndCustomers(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-orgs-list", Method: http.MethodGet, Path: "/api/admin/orgs",
		Summary: "组织列表（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 500, 503},
	}, a.adminOrgsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-get", Method: http.MethodGet, Path: "/api/admin/orgs/{id}",
		Summary: "组织详情（成员/邀请/授权，管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminOrgGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-update", Method: http.MethodPatch, Path: "/api/admin/orgs/{id}",
		Summary: "更新组织（名称/slug/席位上限/封禁停用恢复，管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-member-add", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/members",
		Summary: "向组织添加成员（管理员；支持现有账号加入或按 username 新建 external human 账号）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgMemberAdd)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-member-role", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/members/{accountId}/role",
		Summary: "设置组织成员角色（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgMemberRole)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-member-role-patch", Method: http.MethodPatch, Path: "/api/admin/orgs/{id}/members/{accountId}/role",
		Summary: "设置组织成员角色（PATCH 别名，管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgMemberRole)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-member-remove", Method: http.MethodDelete, Path: "/api/admin/orgs/{id}/members/{accountId}",
		Summary: "移除组织成员（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 409, 500, 503},
	}, a.adminOrgMemberRemove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-grants-get", Method: http.MethodGet, Path: "/api/admin/orgs/{id}/grants",
		Summary: "组织能力授权列表（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminOrgGrantsGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-grant-set", Method: http.MethodPut, Path: "/api/admin/orgs/{id}/grants",
		Summary: "整套设置组织能力（管理员；仅 external-grantable）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminOrgGrantSet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-grant-add", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/grants",
		Summary: "向组织授予能力（管理员；internal-only 拒绝）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminOrgGrantAdd)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-grant-remove", Method: http.MethodDelete, Path: "/api/admin/orgs/{id}/grants/{slug}",
		Summary: "从组织回收能力（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminOrgGrantRemove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-grant-apply-template", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/grants/apply-template",
		Summary: "将权限模板套用到组织（管理员；写入 org_capability_grants）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgGrantApplyTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-invitations-list", Method: http.MethodGet, Path: "/api/admin/orgs/{id}/invitations",
		Summary: "组织邀请列表（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminOrgInvitationsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-invitation-create", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/invitations",
		Summary: "创建组织邀请（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminOrgInvitationCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-invitation-revoke", Method: http.MethodPost, Path: "/api/admin/orgs/{id}/invitations/{invitationId}/revoke",
		Summary: "吊销组织邀请（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{401, 403, 404, 409, 500, 503},
	}, a.adminOrgInvitationRevoke)

	// ── customers ───────────────────────────────────────────────────────────
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-customers-list", Method: http.MethodGet, Path: "/api/admin/customers",
		Summary: "客户列表（个人/企业判定，管理员）",
		Tags:    []string{"admin", "customers"},
		Errors:  []int{401, 403, 500, 503},
	}, a.adminCustomersList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-customer-get", Method: http.MethodGet, Path: "/api/admin/customers/{id}",
		Summary: "客户详情（组织归属/席位/授权，管理员）",
		Tags:    []string{"admin", "customers"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminCustomerGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-customer-template-apply", Method: http.MethodPost, Path: "/api/admin/customers/{id}/template",
		Summary: "为客户套用权限模板（管理员）",
		Tags:    []string{"admin", "customers"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminCustomerTemplateApply)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-customer-lead-convert", Method: http.MethodPost, Path: "/api/admin/customers/convert-lead",
		Summary: "线索转客户（幂等；可选开户，保留来源线索 id）",
		Tags:    []string{"admin", "customers"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminCustomerConvertLead)
}

// ---------------------------------------------------------------------------
// admin orgs
// ---------------------------------------------------------------------------

func (a *api) adminOrgsList(ctx context.Context, in *adminOrgsListInput) (*adminOrgsPageOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	search := optionalSearch(in.Search)
	status := optionalSearch(in.Status)
	total, err := a.queries.CountOrgsAdmin(ctx, sqlcgen.CountOrgsAdminParams{Search: search, Status: status})
	if err != nil {
		return nil, internalError(a.logger, "count orgs", err)
	}
	rows, err := a.queries.ListOrgsAdmin(ctx, sqlcgen.ListOrgsAdminParams{
		Search: search, Status: status, Page: int32(page), PageSize: int32(pageSize),
	})
	if err != nil {
		return nil, internalError(a.logger, "list orgs", err)
	}
	out := &adminOrgsPageOutput{}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	out.Body.Items = make([]adminOrgSummaryDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, adminOrgSummaryDTO{
			ID: row.ID, Name: row.Name, Slug: row.Slug, Status: row.Status,
			OwnerAccountID: row.OwnerAccountID, OwnerUsername: row.OwnerUsername, OwnerDisplayName: row.OwnerDisplayName,
			SeatLimit: seatLimitPtr(row.SeatLimit), SeatsUsed: int(row.SeatsUsed), MemberCount: int(row.MemberCount),
			AppCount: int(row.AppCount), CreatedAt: row.CreatedAt.Time,
		})
	}
	return out, nil
}

func (a *api) adminOrgGet(ctx context.Context, in *orgIDInput) (*adminOrgDetailOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	org, err := a.queries.GetOrgByID(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load org", err)
	}
	seats, err := a.queries.CountOrgActiveSeats(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "count seats", err)
	}
	summary := adminOrgSummaryDTO{
		ID: org.ID, Name: org.Name, Slug: org.Slug, Status: org.Status,
		OwnerAccountID: org.OwnerAccountID, OwnerUsername: org.OwnerUsername, OwnerDisplayName: org.OwnerDisplayName,
		SeatLimit: seatLimitPtr(org.SeatLimit), SeatsUsed: int(seats), CreatedAt: org.CreatedAt.Time,
	}
	members, err := a.queries.ListOrgMembers(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org members", err)
	}
	memberDTOs := make([]orgMemberDTO, 0, len(members))
	for _, row := range members {
		joined := row.JoinedAt.Time
		memberDTOs = append(memberDTOs, orgMemberDTO{AccountID: row.AccountID, Username: &row.Username, DisplayName: row.DisplayName, Role: row.Role, Status: row.Status, JoinedAt: &joined})
	}
	invites, err := a.queries.ListOrgInvitations(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org invitations", err)
	}
	inviteDTOs := make([]orgInvitationDTO, 0, len(invites))
	for _, row := range invites {
		inviteDTOs = append(inviteDTOs, orgInvitationDTOFromRow(row, time.Now()))
	}
	grantRows, err := a.queries.ListOrgCapabilityGrants(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org grants", err)
	}
	grantDTOs := make([]orgCapabilityGrantDTO, 0, len(grantRows))
	for _, row := range grantRows {
		grantDTOs = append(grantDTOs, orgCapabilityGrantDTO{
			Slug: row.Slug, Name: row.Name, Source: row.Source,
			TemplateID: nullableString(row.TemplateID), AppKey: row.AppKey, GrantedAt: row.CreatedAt.Time.UTC().Format(time.RFC3339),
		})
	}
	authRows, err := a.queries.ListAppAuthorizationsForOrg(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org app authorizations", err)
	}
	authDTOs := make([]appAuthorizationDTO, 0, len(authRows))
	for _, row := range authRows {
		created := row.CreatedAt.Time
		authDTOs = append(authDTOs, appAuthorizationDTO{
			ID: row.ID, AppKey: row.AppKey, SubjectType: "org", OrgID: &row.OrgID,
			Status: row.Status, Source: row.Source, TemplateID: nullableString(row.TemplateID),
			GrantedBy: nullableString(row.GrantedBy), CreatedAt: &created,
		})
	}
	out := &adminOrgDetailOutput{}
	out.Body.Org = summary
	out.Body.Members = memberDTOs
	out.Body.Invitations = inviteDTOs
	out.Body.Grants = grantDTOs
	out.Body.Authorizations = authDTOs
	return out, nil
}

type adminOrgSummaryOutput struct {
	Body adminOrgSummaryDTO
}

func (a *api) adminOrgUpdate(ctx context.Context, in *adminOrgUpdateInput) (*adminOrgSummaryOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	meta := requestMetaFrom(ctx)
	var out adminOrgSummaryOutput
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		name := org.Name
		slug := org.Slug
		seatLimit := org.SeatLimit
		if in.Body.Name != nil {
			name = strings.TrimSpace(*in.Body.Name)
			if name == "" || utf8.RuneCountInString(name) > 64 {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "组织名称须为 1-64 个字符")
			}
		}
		if in.Body.Slug != nil {
			trimmed := strings.ToLower(strings.TrimSpace(*in.Body.Slug))
			if trimmed == "" {
				slug = nil
			} else {
				if !orgSlugPattern.MatchString(trimmed) {
					return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "slug 格式不合法").
						WithHint("slug 须为 2-63 位小写字母/数字/连字符，且以字母或数字开头")
				}
				slug = &trimmed
			}
		}
		if in.Body.SeatLimit != nil {
			if *in.Body.SeatLimit < 1 || *in.Body.SeatLimit > 100 {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "seatLimit 须在 1-100 之间")
			}
			v := int32(*in.Body.SeatLimit)
			seatLimit = &v
		}
		if org.Status == "dissolved" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "已解散组织不可修改")
		}
		if in.Body.Status != nil && *in.Body.Status != "" && *in.Body.Status != "active" && *in.Body.Status != "suspended" {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "status 只能是 active 或 suspended")
		}
		updated, err := q.UpdateOrgProfile(ctx, sqlcgen.UpdateOrgProfileParams{OrgID: org.ID, Name: name, Slug: slug, SeatLimit: seatLimit})
		if err != nil {
			return err
		}
		statusChanged := ""
		effectiveStatus := updated.Status
		if in.Body.Status != nil && *in.Body.Status != "" && *in.Body.Status != org.Status {
			statusRow, statusErr := q.SetOrgStatus(ctx, sqlcgen.SetOrgStatusParams{OrgID: org.ID, Status: *in.Body.Status, ActorID: &snap.AccountID})
			if statusErr != nil {
				if errors.Is(statusErr, pgx.ErrNoRows) {
					return apierr.New(http.StatusConflict, apierr.CodeConflict, "已解散组织不可修改")
				}
				return statusErr
			}
			effectiveStatus = statusRow.Status
			statusChanged = *in.Body.Status
		}
		seats, _ := q.CountOrgActiveSeats(ctx, org.ID)
		out.Body = adminOrgSummaryDTO{
			ID: updated.ID, Name: updated.Name, Slug: updated.Slug, Status: effectiveStatus,
			OwnerAccountID: org.OwnerAccountID, OwnerUsername: org.OwnerUsername, OwnerDisplayName: org.OwnerDisplayName,
			SeatLimit: seatLimitPtr(updated.SeatLimit), SeatsUsed: int(seats), CreatedAt: org.CreatedAt.Time,
		}
		metaFields := map[string]any{"orgId": org.ID, "name": name}
		if in.Body.SeatLimit != nil {
			metaFields["seatLimit"] = *in.Body.SeatLimit
		}
		if statusChanged != "" {
			metaFields["status"] = statusChanged
		}
		if in.Body.Reason != nil && strings.TrimSpace(*in.Body.Reason) != "" {
			metaFields["reason"] = strings.TrimSpace(*in.Body.Reason)
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.update",
			Summary: audit.Summary("org.update", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID, Meta: metaFields,
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "组织 slug 已被占用")
		}
		return nil, a.writeAccountFailure(err, "update org")
	}
	return &out, nil
}

func (a *api) adminOrgMemberAdd(ctx context.Context, in *adminOrgMemberInput) (*adminOrgMemberAddOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	role := strings.TrimSpace(in.Body.Role)
	if role == "" {
		role = "member"
	}
	if role != "member" && role != "admin" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 admin 或 member")
	}
	meta := requestMetaFrom(ctx)

	// Resolve or validate the member account before touching the transaction.
	existingUsername := strings.TrimSpace(in.Body.Username)
	accountIDInput := strings.TrimSpace(in.Body.AccountID)
	createUsername := ""
	createDisplayName := ""
	createPassword := ""
	createGenerated := false
	var createExpiry time.Time
	createHash := ""
	if accountIDInput == "" && existingUsername != "" {
		row, lookupErr := a.queries.GetAccountByUsername(ctx, existingUsername)
		if errors.Is(lookupErr, pgx.ErrNoRows) {
			// New external human member account created on the fly (CLI/console
			// org member creation). The admin selects a password or lets the
			// server generate a one-time strong password.
			username, uerr := validateAccountUsername(existingUsername)
			if uerr != nil {
				return nil, uerr
			}
			createUsername = username
			createDisplayName = username
			if in.Body.DisplayName != nil && strings.TrimSpace(*in.Body.DisplayName) != "" {
				createDisplayName = strings.TrimSpace(*in.Body.DisplayName)
			}
			if utf8.RuneCountInString(createDisplayName) > 64 {
				return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "显示名过长").
					WithDetails(apierr.Detail{Message: "显示名最长 64 个字符", Location: "body.displayName"})
			}
			createGenerated = in.Body.Password == nil
			if createGenerated {
				plain, genErr := newInitialPassword()
				if genErr != nil {
					return nil, internalError(a.logger, "generate initial password", genErr)
				}
				createPassword = plain
			} else {
				createPassword = *in.Body.Password
				if perr := validateAccountPassword(createPassword); perr != nil {
					return nil, perr
				}
			}
			hash, hashErr := a.accountPasswordHash(ctx, createPassword)
			if hashErr != nil {
				return nil, hashErr
			}
			createHash = hash
		} else if lookupErr != nil {
			return nil, internalError(a.logger, "lookup org member account", lookupErr)
		} else {
			_ = row
		}
	} else if accountIDInput == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请提供 username 或 accountId")
	}

	var (
		seatAudit func()
		outAcct   *AccountDTO
		outMember *orgMemberDTO
	)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可添加成员")
		}
		var account sqlcgen.GetAccountByIDRow
		if createUsername != "" {
			exists, existsErr := q.UsernameExists(ctx, createUsername)
			if existsErr != nil {
				return existsErr
			}
			if exists {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "该用户名已被占用")
			}
			expiry, expErr := initialPasswordExpiry(ctx, q)
			if expErr != nil {
				return expErr
			}
			createExpiry = expiry
			createdRow, createErr := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
				Username: createUsername, DisplayName: createDisplayName, Realm: "external", ActorKind: "human",
				Role: "user", MustChangePassword: true, InitialPasswordExpiresAt: accountTimestamp(expiry),
				CreatedVia: "internal", CreatedBy: &snap.AccountID, PasswordHash: createHash,
			})
			if createErr != nil {
				return createErr
			}
			if tplErr := a.applySeedTemplateToAccountTx(ctx, q, createdRow.ID, seedTemplateCustomerDefault, "replace"); tplErr != nil {
				return tplErr
			}
			if auditErr := a.auditAccountEvent(ctx, q, snap.Account.Username, "register.internal", createdRow.ID, audit.SeverityInfo,
				map[string]any{"username": createUsername, "operatorId": snap.AccountID, "realm": "external", "actorKind": "human", "createdVia": "org_member"}); auditErr != nil {
				return auditErr
			}
			if auditErr := a.auditAccountEvent(ctx, q, snap.Account.Username, "account.create", createdRow.ID, audit.SeverityInfo,
				map[string]any{"username": createUsername, "operatorId": snap.AccountID, "generated": createGenerated, "initialPasswordExpiresAt": createExpiry.UTC().Format(time.RFC3339)}); auditErr != nil {
				return auditErr
			}
			account, err = q.GetAccountByID(ctx, createdRow.ID)
			if err != nil {
				return err
			}
			dto := accountDTO(accountFromGetRow(account))
			outAcct = &dto
		} else if accountIDInput != "" {
			if !isAccountID(accountIDInput) {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "accountId 不合法")
			}
			account, err = q.GetAccountByID(ctx, accountIDInput)
		} else {
			row, rErr := q.GetAccountByUsername(ctx, existingUsername)
			if rErr != nil {
				return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
			}
			account, err = q.GetAccountByID(ctx, row.ID)
		}
		if err != nil {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
		}
		if account.Realm != "external" || account.ActorKind != "human" {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "组织成员必须是 external human 账号")
		}
		if account.Status != "active" {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "只能添加 active 账号")
		}
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		member, existingErr := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: account.ID})
		if existingErr == nil && member.Status == "active" && !orgMemberExpired(member.ExpiresAt, time.Now()) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该账号已是组织成员")
		}
		limit := defaultSeatLimit
		if org.SeatLimit != nil && *org.SeatLimit > 0 {
			limit = int(*org.SeatLimit)
		} else {
			limit = subAccountLimit()
		}
		seats, err := q.CountOrgActiveSeats(ctx, org.ID)
		if err != nil {
			return err
		}
		if int(seats) >= limit {
			seatAudit = func() {
				_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
					return audit.Insert(ctx, q, audit.Event{
						AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.add",
						Summary: "添加组织成员被拒绝：席位已满", Severity: audit.SeverityWarning,
						IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
						Result: audit.ResultFailed, Meta: map[string]any{"orgId": org.ID, "accountId": account.ID, "reason": "seats_full", "seatLimit": limit},
					})
				})
			}
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该组织的成员席位已满").
				WithHint("当前上限 " + itoa(limit) + "，请调整席位上限或移除成员")
		}
		var expiresAt pgtype.Timestamptz
		if in.Body.ExpiresAt != nil && strings.TrimSpace(*in.Body.ExpiresAt) != "" {
			parsed, ok := parseTimestampValue(*in.Body.ExpiresAt)
			if !ok {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "expiresAt 不合法")
			}
			expiresAt = pgtype.Timestamptz{Time: parsed, Valid: true}
		}
		if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{
			OrgID: org.ID, AccountID: account.ID, Role: role, InvitedBy: &snap.AccountID,
			ExpiresAt: expiresAt,
		}); err != nil {
			return err
		}
		username := account.Username
		displayName := account.DisplayName
		memberDTO := orgMemberDTO{
			AccountID: account.ID, Username: &username, DisplayName: displayName,
			Role: role, Status: "active",
		}
		outMember = &memberDTO
		if auditErr := audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.add",
			Summary: audit.Summary("org.member.add", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": account.ID, "username": account.Username, "role": role, "operatorId": snap.AccountID, "created": outAcct != nil},
		}); auditErr != nil {
			return auditErr
		}
		if outAcct != nil {
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.create",
				Summary: "组织成员账号创建并加入组织", Severity: audit.SeverityInfo,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "account", TargetID: &account.ID,
				Meta: map[string]any{"orgId": org.ID, "accountId": account.ID, "username": account.Username, "role": role, "operatorId": snap.AccountID},
			})
		}
		return nil
	})
	if err != nil {
		if seatAudit != nil {
			seatAudit()
		}
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "add org member")
	}
	out := &adminOrgMemberAddOutput{}
	out.Body.OK = true
	out.Body.Member = outMember
	if outAcct != nil {
		out.Body.Account = outAcct
		p := createPassword
		out.Body.InitialPassword = &p
		out.Body.Generated = createGenerated
	}
	return out, nil
}

func (a *api) adminOrgMemberRole(ctx context.Context, in *adminOrgMemberRoleInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	role := strings.TrimSpace(in.Body.Role)
	if role != "owner" && role != "admin" && role != "member" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 owner/admin/member")
	}
	if !isAccountID(strings.TrimSpace(in.AccountID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可变更角色")
		}
		target, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if err != nil {
			return err
		}
		if role == "owner" {
			if target.Status != "active" || orgMemberExpired(target.ExpiresAt, time.Now()) {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "目标成员不是 active 状态")
			}
			if target.Role == "owner" && org.OwnerAccountID == in.AccountID {
				return errAdminOrgNoop
			}
			// Order matters because org_members' BEFORE trigger requires a role='owner'
			// row to match orgs.owner_account_id: update the org owner first, then
			// insert/promote the new owner row, then demote the old owner member.
			if _, err := q.SetOrgOwner(ctx, sqlcgen.SetOrgOwnerParams{OrgID: org.ID, OwnerAccountID: in.AccountID}); err != nil {
				return err
			}
			if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID, Role: "owner"}); err != nil {
				return err
			}
			if _, err := q.DemoteOrgOwnerMember(ctx, sqlcgen.DemoteOrgOwnerMemberParams{OrgID: org.ID, AccountID: org.OwnerAccountID, Role: "admin"}); err != nil {
				return err
			}
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.owner.transfer",
				Summary: audit.Summary("org.owner.transfer", ""), Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
				Meta: map[string]any{"orgId": org.ID, "fromAccountId": org.OwnerAccountID, "toAccountId": in.AccountID, "operatorId": snap.AccountID},
			})
		}
		if target.Role == "owner" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能变更 owner 角色；请使用 owner 转让")
		}
		if _, err := q.UpdateOrgMemberRole(ctx, sqlcgen.UpdateOrgMemberRoleParams{OrgID: org.ID, AccountID: in.AccountID, Role: role}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.role",
			Summary: audit.Summary("org.member.role", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": in.AccountID, "role": role, "fromRole": target.Role, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		if errors.Is(err, errAdminOrgNoop) {
			return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
		}
		return nil, a.writeAccountFailure(err, "set org member role")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

var errAdminOrgNoop = errors.New("org admin noop")

func (a *api) adminOrgMemberRemove(ctx context.Context, in *adminOrgMemberRemoveInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.AccountID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可移除成员")
		}
		target, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if err != nil {
			return err
		}
		if target.Role == "owner" || org.OwnerAccountID == in.AccountID {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能移除组织 owner；请先转让 owner")
		}
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		affected, err := q.RemoveOrgMember(ctx, sqlcgen.RemoveOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if err != nil {
			return err
		}
		if affected == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if revErr := revokeTokenAccessForMemberTx(ctx, q, in.AccountID); revErr != nil {
			return revErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.remove",
			Summary: audit.Summary("org.member.remove", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": in.AccountID, "operatorId": snap.AccountID, "revokedTokenAccess": true},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "remove org member")
	}
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(in.AccountID, "已被移出组织，成员访问已失效")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type adminOrgGrantsOutput struct {
	Body struct {
		Items []orgCapabilityGrantDTO `json:"items"`
	}
}

func (a *api) adminOrgGrantsGet(ctx context.Context, in *orgIDInput) (*adminOrgGrantsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if _, err := a.queries.GetOrgByID(ctx, in.ID); err != nil {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	rows, err := a.queries.ListOrgCapabilityGrants(ctx, in.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org grants", err)
	}
	out := &adminOrgGrantsOutput{}
	out.Body.Items = make([]orgCapabilityGrantDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, orgCapabilityGrantDTO{Slug: row.Slug, Name: row.Name, Source: row.Source,
			TemplateID: nullableString(row.TemplateID), AppKey: row.AppKey, GrantedAt: row.CreatedAt.Time.UTC().Format(time.RFC3339)})
	}
	return out, nil
}

func (a *api) adminOrgGrantSet(ctx context.Context, in *adminOrgGrantsInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可修改授权")
		}
		slugs := make([]string, 0, len(in.Body.Slugs))
		seen := map[string]bool{}
		for _, raw := range in.Body.Slugs {
			slug := strings.TrimSpace(raw)
			if slug == "" || seen[slug] {
				continue
			}
			seen[slug] = true
			def, defErr := q.GetCapabilityDefinition(ctx, slug)
			if defErr != nil {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力不存在："+slug)
			}
			if def.RealmScope == "internal" {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal-only 能力不能授予组织："+slug)
			}
			slugs = append(slugs, slug)
		}
		existing, err := q.ListOrgCapabilityGrants(ctx, org.ID)
		if err != nil {
			return err
		}
		before := map[string]bool{}
		for _, row := range existing {
			before[row.Slug] = true
		}
		if _, err := q.DeleteOrgManualCapabilityGrantsNotIn(ctx, sqlcgen.DeleteOrgManualCapabilityGrantsNotInParams{OrgID: org.ID, KeepSlugs: slugs}); err != nil {
			return err
		}
		if len(slugs) > 0 {
			records := make([]map[string]any, 0, len(slugs))
			for _, slug := range slugs {
				records = append(records, map[string]any{"slug": slug, "source": "manual", "template_id": nil})
			}
			raw, mErr := json.Marshal(records)
			if mErr != nil {
				return mErr
			}
			if err := q.UpsertOrgManualCapabilityGrants(ctx, sqlcgen.UpsertOrgManualCapabilityGrantsParams{OrgID: org.ID, GrantedBy: &snap.AccountID, Grants: raw}); err != nil {
				return err
			}
		}
		added := []string{}
		for _, slug := range slugs {
			if !before[slug] {
				added = append(added, slug)
			}
		}
		removed := []string{}
		for _, row := range existing {
			if row.Source != "manual" {
				continue
			}
			if !seen[row.Slug] {
				removed = append(removed, row.Slug)
			}
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.grants.set",
			Summary: audit.Summary("org.grants.set", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "addedSlugs": added, "removedSlugs": removed, "totalSlugs": len(slugs)},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "set org grants")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) adminOrgGrantAdd(ctx context.Context, in *adminOrgGrantsInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	slug := strings.TrimSpace(in.Body.Slug)
	if slug == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请提供 slug")
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可授予能力")
		}
		def, defErr := q.GetCapabilityDefinition(ctx, slug)
		if defErr != nil {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力不存在："+slug)
		}
		if def.RealmScope == "internal" {
			_ = audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.grant.add",
				Summary: "向组织授予 internal-only 能力被拒绝", Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
				Result: audit.ResultFailed, Meta: map[string]any{"orgId": org.ID, "slug": slug, "reason": "internal_only"},
			})
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal-only 能力不能授予组织："+slug)
		}
		var expiresAt *time.Time
		if in.Body.ExpiresAt != nil && strings.TrimSpace(*in.Body.ExpiresAt) != "" {
			parsed, ok := parseTimestampValue(*in.Body.ExpiresAt)
			if !ok {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "expiresAt 不合法")
			}
			expiresAt = &parsed
		}
		records := []map[string]any{{"slug": slug, "source": "manual", "template_id": nil, "expires_at": expiresAt}}
		raw, mErr := json.Marshal(records)
		if mErr != nil {
			return mErr
		}
		if err := q.UpsertOrgManualCapabilityGrants(ctx, sqlcgen.UpsertOrgManualCapabilityGrantsParams{OrgID: org.ID, GrantedBy: &snap.AccountID, Grants: raw}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.grant.add",
			Summary: audit.Summary("org.grant.add", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "slug": slug, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "grant org capability")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type adminOrgGrantSlugInput struct {
	ID   string `path:"id"`
	Slug string `path:"slug"`
}

func (a *api) adminOrgGrantRemove(ctx context.Context, in *adminOrgGrantSlugInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.GetOrgByID(ctx, in.ID); errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		} else if err != nil {
			return err
		}
		removed, err := q.DeleteOrgCapabilityGrantBySlug(ctx, sqlcgen.DeleteOrgCapabilityGrantBySlugParams{OrgID: in.ID, Slug: in.Slug})
		if err != nil {
			return err
		}
		if removed == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该组织没有此项能力")
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.grant.remove",
			Summary: audit.Summary("org.grant.remove", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &in.ID,
			Meta: map[string]any{"orgId": in.ID, "slug": in.Slug, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "remove org capability")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type adminOrgApplyTemplateInput struct {
	ID   string `path:"id"`
	Body struct {
		TemplateID  string `json:"templateId" doc:"权限模板 id"`
		Mode        string `json:"mode,omitempty" enum:"replace,append" doc:"缺省 append"`
		DryRun      bool   `json:"dryRun,omitempty"`
		Confirmed   bool   `json:"confirmed,omitempty"`
		PreviewHash string `json:"previewHash,omitempty"`
	}
}

func (a *api) adminOrgGrantApplyTemplate(ctx context.Context, in *adminOrgApplyTemplateInput) (*templateApplyOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if _, err := a.queries.GetOrgByID(ctx, in.ID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		return nil, internalError(a.logger, "load org", err)
	}
	templateID := strings.TrimSpace(in.Body.TemplateID)
	if !isAccountID(templateID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "templateId 不合法")
	}
	mode := in.Body.Mode
	if mode == "" {
		mode = templateModeAppend
	}
	results, applied, apiErr := a.resolveTemplateApplyTargets(ctx, snap, templateID, mode, nil, []string{in.ID}, in.Body.DryRun, in.Body.Confirmed, strings.TrimSpace(in.Body.PreviewHash))
	if apiErr != nil {
		return nil, apiErr
	}
	out := &templateApplyOutput{}
	out.Body.TemplateID = templateID
	out.Body.Mode = mode
	out.Body.Results = results
	out.Body.Applied = applied
	out.Body.Preview = in.Body.DryRun
	return out, nil
}

func (a *api) adminOrgInvitationsList(ctx context.Context, in *orgIDInput) (*orgInvitationsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if _, err := a.queries.GetOrgByID(ctx, in.ID); err != nil {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	rows, err := a.queries.ListOrgInvitations(ctx, in.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org invitations", err)
	}
	out := &orgInvitationsOutput{}
	out.Body.Items = make([]orgInvitationDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, orgInvitationDTOFromRow(row, time.Now()))
	}
	return out, nil
}

func (a *api) adminOrgInvitationCreate(ctx context.Context, in *orgInvitationCreateInput) (*orgCreateInvitationOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	org, err := a.queries.GetOrgByID(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load org", err)
	}
	if org.Status != "active" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可创建邀请")
	}
	role := strings.TrimSpace(in.Body.Role)
	if role == "" {
		role = "member"
	}
	if role != "admin" && role != "member" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 admin 或 member")
	}
	maxUses := 1
	if in.Body.MaxUses != nil {
		maxUses = *in.Body.MaxUses
	}
	if maxUses < 1 || maxUses > 100 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "maxUses 须在 1-100 之间")
	}
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	if in.Body.ExpiresAt != nil && strings.TrimSpace(*in.Body.ExpiresAt) != "" {
		parsed, ok := parseTimestampValue(*in.Body.ExpiresAt)
		if !ok || !parsed.After(time.Now()) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "expiresAt 必须是未来的 ISO 8601 时间")
		}
		expiresAt = parsed
	}
	var targetUsername, targetEmail *string
	if in.Body.Target != nil && strings.TrimSpace(*in.Body.Target) != "" {
		t := strings.TrimSpace(*in.Body.Target)
		if strings.Contains(t, "@") {
			t = strings.ToLower(t)
			targetEmail = &t
		} else {
			t = strings.ToLower(t)
			targetUsername = &t
		}
	}
	var templateID *string
	if in.Body.TemplateID != nil && strings.TrimSpace(*in.Body.TemplateID) != "" {
		tpl, tplErr := a.queries.GetPermissionTemplateByID(ctx, strings.TrimSpace(*in.Body.TemplateID))
		if tplErr != nil {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板不存在")
		}
		if tpl.Scope == "internal" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal 模板不能用于组织邀请")
		}
		templateID = &tpl.ID
	}
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return nil, internalError(a.logger, "generate invite code", err)
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(sum[:])
	hint := "****" + code[len(code)-4:]
	meta := requestMetaFrom(ctx)
	var row sqlcgen.InsertOrgInvitationRow
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err = q.InsertOrgInvitation(ctx, sqlcgen.InsertOrgInvitationParams{
			OrgID: org.ID, CodeHash: codeHash, CodeHint: hint,
			TargetUsername: targetUsername, TargetEmail: targetEmail, Role: role,
			TemplateID: templateID, ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
			MaxUses: int32(maxUses), CreatedBy: &snap.AccountID,
		})
		if err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.create",
			Summary: audit.Summary("org.invitation.create", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_invitation", TargetID: &row.ID,
			Meta: map[string]any{"orgId": org.ID, "invitationId": row.ID, "role": role, "maxUses": maxUses, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "create org invitation")
	}
	exp := row.ExpiresAt.Time
	created := row.CreatedAt.Time
	var target *string
	if targetUsername != nil {
		target = targetUsername
	} else if targetEmail != nil {
		target = targetEmail
	}
	out := &orgCreateInvitationOutput{}
	out.Body.Invitation = orgInvitationDTO{ID: row.ID, Target: target, Role: row.Role, Status: row.Status, ExpiresAt: &exp, CreatedAt: &created}
	out.Body.Code = &code
	return out, nil
}

func (a *api) adminOrgInvitationRevoke(ctx context.Context, in *orgInvitationRevokeInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) || !isAccountID(strings.TrimSpace(in.InvitationID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邀请不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.GetOrgByID(ctx, in.ID); err != nil {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		row, err := q.RevokeOrgInvitation(ctx, sqlcgen.RevokeOrgInvitationParams{ID: in.InvitationID, OrgID: in.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请不存在或已吊销")
		}
		if err != nil {
			return err
		}
		_ = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.revoke",
			Summary: audit.Summary("org.invitation.revoke", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_invitation", TargetID: &in.InvitationID,
			Meta: map[string]any{"orgId": in.ID, "invitationId": in.InvitationID, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "revoke org invitation")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// customers
// ---------------------------------------------------------------------------

type customerSummaryDTO struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Banned      bool      `json:"banned"`
	Kind        string    `json:"kind" enum:"personal,enterprise"`
	OrgCount    int       `json:"orgCount"`
	CreatedAt   time.Time `json:"createdAt"`
	Realm       string    `json:"realm" enum:"external"`
	ActorKind   string    `json:"actorKind" enum:"human"`
}

type adminCustomersPageOutput struct {
	Body struct {
		Total    int64                `json:"total"`
		Page     int                  `json:"page"`
		PageSize int                  `json:"pageSize"`
		Items    []customerSummaryDTO `json:"items"`
	}
}

type adminCustomersListInput struct {
	Page     int    `query:"page" default:"1"`
	PageSize int    `query:"pageSize" default:"20"`
	Search   string `query:"search" maxLength:"64"`
	Status   string `query:"status"`
}

func (a *api) adminCustomersList(ctx context.Context, in *adminCustomersListInput) (*adminCustomersPageOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	search := optionalSearch(in.Search)
	status := optionalSearch(in.Status)
	total, err := a.queries.CountCustomersAdmin(ctx, sqlcgen.CountCustomersAdminParams{Search: search, Status: status})
	if err != nil {
		return nil, internalError(a.logger, "count customers", err)
	}
	rows, err := a.queries.ListCustomersAdmin(ctx, sqlcgen.ListCustomersAdminParams{Search: search, Status: status, Page: int32(page), PageSize: int32(pageSize)})
	if err != nil {
		return nil, internalError(a.logger, "list customers", err)
	}
	out := &adminCustomersPageOutput{}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	out.Body.Items = make([]customerSummaryDTO, 0, len(rows))
	for _, row := range rows {
		kind := "personal"
		// 拥有或属于非 dissolved 组织 → 企业客户
		if row.OrgCount > 0 || row.IsOrgOwner {
			kind = "enterprise"
		}
		out.Body.Items = append(out.Body.Items, customerSummaryDTO{
			ID: row.ID, Username: row.Username, DisplayName: row.DisplayName,
			Banned: row.Status == "banned", Kind: kind, OrgCount: int(row.OrgCount),
			CreatedAt: row.CreatedAt.Time, Realm: "external", ActorKind: "human",
		})
	}
	return out, nil
}

type customerDetailOutput struct {
	Body struct {
		Customer              customerSummaryDTO    `json:"customer"`
		Orgs                  []customerOrgDTO      `json:"orgs"`
		DirectCapabilities    []string              `json:"directCapabilities"`
		EffectiveCapabilities []string              `json:"effectiveCapabilities"`
		AppAuthorizations     []appAuthorizationDTO `json:"appAuthorizations"`
		ContactPhone          *string               `json:"contactPhone"`
		ContactEmail          *string               `json:"contactEmail"`
		ContactName           *string               `json:"contactName"`
	}
}

type customerOrgDTO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Role         string `json:"role"`
	MemberStatus string `json:"memberStatus"`
	IsOwner      bool   `json:"isOwner"`
}

func (a *api) adminCustomerGet(ctx context.Context, in *orgIDInput) (*customerDetailOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if account.Realm != "external" {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "客户不存在")
	}
	orgRows, err := a.queries.OrgMembershipForAccount(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "load customer orgs", err)
	}
	orgs := make([]customerOrgDTO, 0, len(orgRows))
	enterprise := false
	for _, row := range orgRows {
		if row.IsOwner || row.Status != "dissolved" {
			enterprise = true
		}
		orgs = append(orgs, customerOrgDTO{ID: row.ID, Name: row.Name, Status: row.Status, Role: row.Role, MemberStatus: row.MemberStatus, IsOwner: row.IsOwner})
	}
	eff, err := a.queries.ListEffectiveCapabilities(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "load effective capabilities", err)
	}
	effSlugs := make([]string, 0, len(eff))
	for _, row := range eff {
		effSlugs = append(effSlugs, row.Slug)
	}
	directRows, err := a.queries.ListTemplateSlugsByAccount(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "load direct grants", err)
	}
	directSlugs := make([]string, 0, len(directRows))
	for _, slug := range directRows {
		directSlugs = append(directSlugs, slug)
	}
	authRows, err := a.queries.ListAppAuthorizationsForAccount(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "load customer authorizations", err)
	}
	authDTOs := make([]appAuthorizationDTO, 0, len(authRows))
	for _, row := range authRows {
		created := row.CreatedAt.Time
		authDTOs = append(authDTOs, appAuthorizationDTO{
			ID: row.ID, AppKey: row.AppKey, SubjectType: "account", AccountID: &row.AccountID,
			Status: row.Status, Source: row.Source, TemplateID: nullableString(row.TemplateID),
			GrantedBy: nullableString(row.GrantedBy), CreatedAt: &created,
		})
	}
	kind := "personal"
	if enterprise {
		kind = "enterprise"
	}
	out := &customerDetailOutput{}
	out.Body.Customer = customerSummaryDTO{
		ID: account.ID, Username: account.Username, DisplayName: account.DisplayName,
		Banned: account.Status == "banned", Kind: kind, OrgCount: len(orgs),
		CreatedAt: account.CreatedAt.Time, Realm: "external", ActorKind: "human",
	}
	out.Body.Orgs = orgs
	out.Body.DirectCapabilities = directSlugs
	out.Body.EffectiveCapabilities = effSlugs
	out.Body.AppAuthorizations = authDTOs
	out.Body.ContactPhone = account.ContactPhone
	out.Body.ContactEmail = maskContactEmail(account.ContactEmail)
	out.Body.ContactName = account.ContactName
	return out, nil
}

func maskContactEmail(v *string) *string {
	if v == nil || *v == "" {
		return nil
	}
	at := strings.Index(*v, "@")
	if at <= 1 {
		return v
	}
	masked := (*v)[:1] + "***" + (*v)[at:]
	return &masked
}

type customerTemplateApplyInput struct {
	ID   string `path:"id"`
	Body struct {
		TemplateID  string `json:"templateId"`
		Mode        string `json:"mode,omitempty" enum:"replace,append"`
		DryRun      bool   `json:"dryRun,omitempty"`
		Confirmed   bool   `json:"confirmed,omitempty"`
		PreviewHash string `json:"previewHash,omitempty" doc:"dryRun 返回的预览哈希；不一致返回 409"`
	}
}

func (a *api) adminCustomerTemplateApply(ctx context.Context, in *customerTemplateApplyInput) (*templateApplyOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "客户不存在")
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if account.Realm != "external" {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "客户不存在")
	}
	results, applied, apiErr := a.resolveTemplateApplyTargets(ctx, snap, strings.TrimSpace(in.Body.TemplateID), in.Body.Mode, []string{in.ID}, nil, in.Body.DryRun, in.Body.Confirmed, strings.TrimSpace(in.Body.PreviewHash))
	if apiErr != nil {
		return nil, apiErr
	}
	mode := in.Body.Mode
	if mode == "" {
		mode = templateModeReplace
	}
	out := &templateApplyOutput{}
	out.Body.TemplateID = in.Body.TemplateID
	out.Body.Mode = mode
	out.Body.Results = results
	out.Body.Applied = applied
	out.Body.Preview = in.Body.DryRun
	return out, nil
}

type convertLeadInput struct {
	Body struct {
		SubmissionID    string  `json:"submissionId" doc:"来源联系线索 id"`
		Username        string  `json:"username,omitempty" doc:"可选开户 username（不提供则只关联已有客户）"`
		DisplayName     *string `json:"displayName,omitempty"`
		Password        *string `json:"password,omitempty" doc:"可选初始密码（缺省生成一次性）"`
		LinkedAccountID string  `json:"linkedAccountId,omitempty" doc:"可选关联已有 external 客户 id"`
	}
}

type convertLeadOutput struct {
	Body struct {
		SubmissionID    string  `json:"submissionId"`
		AccountID       string  `json:"accountId"`
		Created         bool    `json:"created"`
		AlreadyLinked   bool    `json:"alreadyLinked"`
		CreatedVia      string  `json:"createdVia,omitempty"`
		InitialPassword *string `json:"initialPassword,omitempty" doc:"一次性初始密码（仅创建时返回）"`
	}
}

func (a *api) adminCustomerConvertLead(ctx context.Context, in *convertLeadInput) (*convertLeadOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	submissionID := strings.TrimSpace(in.Body.SubmissionID)
	if !isAccountID(submissionID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "submissionId 不合法")
	}
	sub, err := a.queries.GetContactSubmissionByID(ctx, submissionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "线索不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load contact submission", err)
	}
	// Idempotent: an already linked lead returns the linked customer without creating.
	if sub.CustomerAccountID != "" {
		out := &convertLeadOutput{}
		out.Body.SubmissionID = submissionID
		out.Body.AccountID = sub.CustomerAccountID
		out.Body.AlreadyLinked = true
		if sub.CustomerCreatedVia != "" {
			out.Body.CreatedVia = sub.CustomerCreatedVia
		}
		return out, nil
	}

	var linkedAccount sqlcgen.GetAccountAdminByIDRow
	if strings.TrimSpace(in.Body.LinkedAccountID) != "" {
		if !isAccountID(strings.TrimSpace(in.Body.LinkedAccountID)) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "linkedAccountId 不合法")
		}
		acc, lookupErr := a.accountByID(ctx, a.queries, strings.TrimSpace(in.Body.LinkedAccountID))
		if lookupErr != nil {
			return nil, lookupErr
		}
		if acc.Realm != "external" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "只能关联 external 客户账号")
		}
		linkedAccount = acc
	}

	meta := requestMetaFrom(ctx)
	var (
		accountID  string
		created    bool
		createdVia string
		password   string
	)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		// Re-check inside tx for concurrent conversion idempotency (row lock).
		current, lockErr := q.GetContactSubmissionForUpdate(ctx, submissionID)
		if lockErr != nil {
			return lockErr
		}
		if current.CustomerAccountID != "" {
			accountID = current.CustomerAccountID
			createdVia = current.CustomerCreatedVia
			return nil
		}
		if linkedAccount.ID != "" {
			accountID = linkedAccount.ID
			createdVia = "linked"
		} else {
			username := strings.TrimSpace(in.Body.Username)
			if username == "" {
				return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请提供 username（开户）或 linkedAccountId（关联已有客户）")
			}
			username, uerr := validateAccountUsername(username)
			if uerr != nil {
				return uerr
			}
			displayName := username
			if in.Body.DisplayName != nil && strings.TrimSpace(*in.Body.DisplayName) != "" {
				displayName = strings.TrimSpace(*in.Body.DisplayName)
			} else if strings.TrimSpace(sub.ContactName) != "" {
				displayName = sub.ContactName
			}
			if utf8.RuneCountInString(displayName) > 64 {
				displayName = string([]rune(displayName)[:64])
			}
			generated := true
			if in.Body.Password != nil && *in.Body.Password != "" {
				generated = false
				password = *in.Body.Password
				if apiErr := validateAccountPassword(password); apiErr != nil {
					return apiErr
				}
			} else {
				p, genErr := newInitialPassword()
				if genErr != nil {
					return genErr
				}
				password = p
			}
			usernameExists, existsErr := q.UsernameExists(ctx, username)
			if existsErr != nil {
				return existsErr
			}
			if usernameExists {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "用户名已被占用")
			}
			hash, hashErr := a.accountPasswordHash(ctx, password)
			if hashErr != nil {
				return hashErr
			}
			expiry, expErr := initialPasswordExpiry(ctx, q)
			if expErr != nil {
				return expErr
			}
			createdRow, createErr := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
				Username: username, DisplayName: displayName, Realm: "external", ActorKind: "human",
				Role: "user", MustChangePassword: true, InitialPasswordExpiresAt: accountTimestamp(expiry),
				CreatedVia: "internal", CreatedBy: &snap.AccountID, PasswordHash: hash,
			})
			if createErr != nil {
				return createErr
			}
			accountID = createdRow.ID
			created = true
			createdVia = "created"
			if err := a.applySeedTemplateToAccountTx(ctx, q, accountID, seedTemplateCustomerDefault, "replace"); err != nil {
				return err
			}
			_ = generated
		}
		if _, err := q.LinkContactSubmissionCustomer(ctx, sqlcgen.LinkContactSubmissionCustomerParams{
			AccountID: &accountID, CreatedVia: createdVia, SubmissionID: submissionID,
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "customer.lead.convert",
			Summary: audit.Summary("customer.lead.convert", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "account", TargetID: &accountID,
			Meta: map[string]any{"submissionId": submissionID, "accountId": accountID, "created": created, "createdVia": createdVia, "operatorId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "convert lead")
	}
	out := &convertLeadOutput{}
	out.Body.SubmissionID = submissionID
	out.Body.AccountID = accountID
	out.Body.Created = created
	out.Body.CreatedVia = createdVia
	if created {
		p := password
		out.Body.InitialPassword = &p
	}
	return out, nil
}
