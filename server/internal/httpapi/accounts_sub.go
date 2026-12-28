package httpapi

// Sub-account administration (slices.md §A): a personal account (or an
// administrator) opens child accounts under a personal parent. Capabilities
// are never copied: the child inherits them at read time through
// ListEffectiveCapabilities, so parent grant changes take effect immediately.
//
// Quota safety: the "count children then insert" window is serialised per
// parent with AcquireSubAccountQuotaLock (pg advisory xact lock), so two
// concurrent requests cannot exceed SUB_ACCOUNT_LIMIT.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func registerSubAccounts(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "sub-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/accounts/sub",
		Summary:     "列出子账号（分页/搜索）",
		Description: "主账号只能看到自己的子账号（parentAccountId 缺省＝自己）；管理员可查看全部或按父账号过滤；子账号自身返回 403。",
		Tags:        []string{"accounts", "sub"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listSubAccounts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sub-account-create",
		Method:      http.MethodPost,
		Path:        "/api/accounts/sub",
		Summary:     "开通子账号（一次性初始密码）",
		Description: "父账号必须是 personal 主账号；配额在事务内用咨询锁串行化；未给密码时生成一次性强密码；强制首登改密；建号与审计同事务。",
		Tags:        []string{"accounts", "sub"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.createSubAccount)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

// SubAccountDTO is AccountDTO plus the parent's username for context.
type SubAccountDTO struct {
	AccountDTO
	ParentUsername *string `json:"parentUsername" doc:"父账号用户名"`
}

type subAccountsResponse struct {
	Total    int64           `json:"total" doc:"符合条件的总条数"`
	Page     int             `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int             `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Limit    int             `json:"limit" doc:"每个主账号的子账号配额"`
	Items    []SubAccountDTO `json:"items" doc:"子账号分页结果"`
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type subAccountsListInput struct {
	Page            int    `query:"page" default:"1" minimum:"1" maximum:"1000000" doc:"页码（默认 1）"`
	PageSize        int    `query:"pageSize" default:"20" minimum:"1" maximum:"1000" doc:"每页条数（默认 20，上限 100）"`
	Search          string `query:"search" maxLength:"64" doc:"用户名/显示名模糊搜索"`
	ParentAccountID string `query:"parentAccountId" maxLength:"64" doc:"父账号过滤（管理员可指定；主账号缺省＝自己）"`
}

type subAccountsOutput struct {
	Body subAccountsResponse
}

type createSubAccountInput struct {
	Body struct {
		Username        string  `json:"username" minLength:"1" maxLength:"64" doc:"用户名（小写归一，3-30 位字母数字）"`
		DisplayName     string  `json:"displayName,omitempty" maxLength:"64" doc:"展示名（缺省＝用户名）"`
		Password        *string `json:"password,omitempty" doc:"初始密码（缺省则生成一次性强密码）"`
		ParentAccountID string  `json:"parentAccountId,omitempty" maxLength:"64" doc:"父账号 id（管理员可指定；主账号缺省＝自己）"`
	}
}

type createSubAccountResponse struct {
	Account         AccountDTO `json:"account" doc:"新建子账号快照"`
	InitialPassword string     `json:"initialPassword" doc:"一次性初始密码（明文只返回这一次）"`
	Generated       bool       `json:"generated" doc:"true＝密码由服务端生成"`
	ParentAccountID string     `json:"parentAccountId" doc:"子账号所属的父账号 id"`
}

type createSubAccountOutput struct {
	Body createSubAccountResponse
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (a *api) listSubAccounts(ctx context.Context, in *subAccountsListInput) (*subAccountsOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Account.Kind == "sub" {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "子账号不能管理子账号").
			WithHint("请使用主账号或管理员账号操作")
	}

	requested := strings.TrimSpace(in.ParentAccountID)
	if requested != "" && !isAccountID(requested) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "父账号参数不合法").
			WithDetails(apierr.Detail{Message: "parentAccountId 必须是账号 id", Location: "query.parentAccountId"})
	}

	// Non-admins are pinned to their own account; admins may widen or filter.
	var parentFilter *string
	if isAdmin(snap) {
		if requested != "" {
			parentFilter = &requested
		}
	} else {
		if requested != "" && requested != snap.AccountID {
			return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能查看自己的子账号").
				WithHint("parentAccountId 与当前账号不一致")
		}
		own := snap.AccountID
		parentFilter = &own
	}

	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	search := optionalSearch(in.Search)

	total, err := a.queries.CountSubAccounts(ctx, sqlcgen.CountSubAccountsParams{
		ParentAccountID: parentFilter,
		Search:          search,
	})
	if err != nil {
		return nil, internalError(a.logger, "count sub accounts", err)
	}
	rows, err := a.queries.ListSubAccounts(ctx, sqlcgen.ListSubAccountsParams{
		ParentAccountID: parentFilter,
		Search:          search,
		Page:            int32(page),
		PageSize:        int32(pageSize),
	})
	if err != nil {
		return nil, internalError(a.logger, "list sub accounts", err)
	}

	items := make([]SubAccountDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, SubAccountDTO{
			AccountDTO:     accountDTO(accountFromSubRow(row)),
			ParentUsername: row.ParentUsername,
		})
	}
	return &subAccountsOutput{Body: subAccountsResponse{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Limit:    subAccountLimit(),
		Items:    items,
	}}, nil
}

func (a *api) createSubAccount(ctx context.Context, in *createSubAccountInput) (*createSubAccountOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Account.Kind == "sub" {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "子账号不能开通子账号").
			WithHint("请使用主账号或管理员账号操作")
	}

	requested := strings.TrimSpace(in.Body.ParentAccountID)
	parentID := snap.AccountID
	if requested != "" {
		if !isAdmin(snap) && requested != snap.AccountID {
			return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能为自己开通子账号").
				WithHint("parentAccountId 与当前账号不一致")
		}
		parentID = requested
	}

	// The parent must be an existing personal account: a sub account cannot
	// have children (accounts_sub_has_parent + the product's two-level model).
	parent, lookupErr := a.accountByID(ctx, a.queries, parentID)
	if lookupErr != nil {
		if lookupErr.Status() == http.StatusNotFound {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "父账号不存在").
				WithDetails(apierr.Detail{Message: "parentAccountId 未匹配任何账号", Location: "body.parentAccountId"})
		}
		return nil, lookupErr
	}
	if parent.Kind != "personal" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "子账号不能再开子账号").
			WithHint("父账号必须是 personal 主账号")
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

	limit := subAccountLimit()
	var created sqlcgen.CreateAccountRow
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		// Serialise quota accounting for this parent; the lock releases with
		// the transaction (commit or rollback).
		if err := q.AcquireSubAccountQuotaLock(ctx, parentID); err != nil {
			return err
		}
		current, err := q.CountSubAccounts(ctx, sqlcgen.CountSubAccountsParams{ParentAccountID: &parentID})
		if err != nil {
			return err
		}
		if current >= int64(limit) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict,
				"每个主账号最多开通 "+strconv.Itoa(limit)+" 个子账号").
				WithHint("请先停用或删除不再使用的子账号")
		}

		expiry, err := initialPasswordExpiry(ctx, q)
		if err != nil {
			return err
		}
		created, err = q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
			Username:                 username,
			DisplayName:              displayName,
			Kind:                     "sub",
			ParentAccountID:          &parentID,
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
		if err := seedDefaultModuleCapabilities(ctx, q, created.ID); err != nil {
			return err
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "account.sub.create", created.ID, audit.SeverityInfo,
			map[string]any{
				"username":                 username,
				"parentAccountId":          parentID,
				"operatorId":               snap.AccountID,
				"generated":                generated,
				"initialPasswordExpiresAt": expiry.UTC().Format(time.RFC3339),
			})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "create sub account")
	}

	return &createSubAccountOutput{Body: createSubAccountResponse{
		Account:         accountDTO(accountFromCreateRow(created)),
		InitialPassword: password,
		Generated:       generated,
		ParentAccountID: parentID,
	}}, nil
}
