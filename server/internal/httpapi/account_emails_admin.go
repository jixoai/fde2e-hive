package httpapi

// Account email identity administration (change feat-hive-email-identity, task
// 3.3): list / add / soft-disable / re-enable login emails and switch the
// primary one. mailbox, username and registration identities are written by
// their own lifecycles (mail reconciler, open registration, backfill); this
// slice only creates source=manual rows and changes state on existing ones.
//
// "Delete" is a soft disable on purpose: account_emails is the login-identity
// history, so a removed address stays queryable (disabled) and can be
// re-enabled later. Removing a mailbox never removes its login identity.
//
// Invariants:
//   - Authorization is requireAdmin only. The token-scope whitelist has no
//     account:admin scope, so this slice follows accounts.go: the console role
//     is the only gate (admin browser session, or an admin's CLI token carrying
//     the full whitelist). Non-admin sessions are refused with 403.
//   - Every write runs in one db.WithTx together with its audit fact
//     (fail-closed: an audit failure rolls the business change back).
//   - The primary switch clears every active primary and then sets the target
//     inside one transaction, after LockAccountEmails. A single
//     `is_primary = (id = ...)` UPDATE depends on row processing order and can
//     trip account_emails_primary_active_uq mid-statement.
//   - The last active identity cannot be disabled: login would become
//     impossible even though the account still exists. Disabling the current
//     primary promotes the oldest remaining active identity, so an account that
//     had a primary keeps one. A caller may still explicitly create an
//     identity with primary=false when no primary exists (the DB allows it);
//     the list payload then reports primaryEmail=null.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func init() { registerAPISlice("account-emails", registerAccountEmails) }

func registerAccountEmails(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-emails-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/accounts/{id}/emails",
		Summary:     "账号邮箱身份（含已停用）",
		Description: "管理面读取账号全部邮箱身份：active 与 disabled 都返回（disabled 行是登录身份历史，不代表删除）。primaryEmail 为主邮箱地址，无主邮箱时为 null。",
		Tags:        []string{"admin", "accounts", "email-identity"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminListAccountEmails)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "admin-account-email-add",
		Method:        http.MethodPost,
		Path:          "/api/admin/accounts/{id}/emails",
		Summary:       "新增账号邮箱身份",
		Description:   "管理员手工添加登录邮箱：地址 trim/lower 并校验格式；active 集合内全局唯一，已被登录身份或工作邮箱/别名占用时 409。账号尚无 active 邮箱时默认成为主邮箱。新增与审计同事务。",
		Tags:          []string{"admin", "accounts", "email-identity"},
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
		DefaultStatus: http.StatusCreated,
	}, a.adminAddAccountEmail)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-email-update",
		Method:      http.MethodPatch,
		Path:        "/api/admin/accounts/{id}/emails/{emailId}",
		Summary:     "设置主邮箱 / 停用或启用邮箱身份",
		Description: "isPrimary=true 原子切换主邮箱（旧主邮箱取消与新主邮箱设置同事务）；active=false 软停用（保留历史行），active=true 重新启用。不能停用最后一个 active 邮箱（409）；停用主邮箱时自动把最早的其它 active 邮箱提升为主邮箱。",
		Tags:        []string{"admin", "accounts", "email-identity"},
		Errors:      []int{401, 403, 404, 409, 422, 500, 503},
	}, a.adminUpdateAccountEmail)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

// AdminAccountEmailDTO is one login identity row as the console shows it.
// status and active are both present: status is the stored fact
// (active|disabled) and active is the boolean the console filters on.
type AdminAccountEmailDTO struct {
	ID         string     `json:"id"`
	Address    string     `json:"address"`
	Source     string     `json:"source" enum:"mailbox,username,manual,registration" doc:"身份来源"`
	IsPrimary  bool       `json:"isPrimary" doc:"是否主邮箱（active 集合内每个账号最多一个）"`
	Active     bool       `json:"active" doc:"active 身份参与登录/找回；false 为软停用（保留历史）"`
	Status     string     `json:"status" enum:"active,disabled" doc:"库内状态原值"`
	Verified   bool       `json:"verified" doc:"是否已验证（验证码或邮箱开通）"`
	VerifiedAt *time.Time `json:"verifiedAt,omitempty"`
}

// adminAccountEmailsResponse is the shared read/write payload: every mutation
// returns the full list so the console never has to reconcile a partial view
// (disable may auto-promote another row to primary).
type adminAccountEmailsResponse struct {
	Items        []AdminAccountEmailDTO `json:"items" doc:"全部邮箱身份（按主邮箱、创建时间排序）"`
	PrimaryEmail *string                `json:"primaryEmail" nullable:"true" doc:"主邮箱地址；无主邮箱时为 null"`
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type adminAccountEmailsListInput struct {
	ID string `path:"id" doc:"账号 id"`
}

type adminAccountEmailsListOutput struct {
	Body adminAccountEmailsResponse
}

type adminAccountEmailAddInput struct {
	ID   string `path:"id" doc:"账号 id"`
	Body struct {
		Email string `json:"email" minLength:"3" maxLength:"254" doc:"登录邮箱（trim/lower；大小写不敏感）"`
		// Primary is an explicit promotion request. When omitted the address
		// becomes primary only if the account has no active identity yet.
		Primary *bool `json:"primary,omitempty" doc:"是否设为主邮箱（缺省＝账号无 active 邮箱时自动设为主邮箱）"`
	}
}

type adminAccountEmailAddOutput struct {
	Status int
	Body   adminAccountEmailsResponse
}

type adminAccountEmailUpdateInput struct {
	ID      string `path:"id" doc:"账号 id"`
	EmailID string `path:"emailId" doc:"邮箱身份 id"`
	Body    *struct {
		IsPrimary *bool `json:"isPrimary,omitempty" doc:"true＝设为主邮箱（原子切换）；不支持 false（改设其它邮箱即取消原主邮箱）"`
		Active    *bool `json:"active,omitempty" doc:"false＝软停用；true＝重新启用"`
	}
}

type adminAccountEmailUpdateOutput struct {
	Body adminAccountEmailsResponse
}

// ---------------------------------------------------------------------------
// accountEmailNotForUserError refuses email identity management for ordinary
// users (kind=user): they have no mailbox features by product contract.
func accountEmailNotForUserError() *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "外部客户账号不支持工作邮箱与邮箱身份").
		WithHint("只有内部员工账号可以绑定工作邮箱与邮箱身份").
		WithDetails(apierr.Detail{Message: "realm=external 账号不支持邮箱登录/找回/绑定", Location: "path.id"})
}

// Handlers
// ---------------------------------------------------------------------------

func (a *api) adminListAccountEmails(ctx context.Context, in *adminAccountEmailsListInput) (*adminAccountEmailsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	payload, apiErr := a.accountEmailsPayload(ctx, account.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	return &adminAccountEmailsListOutput{Body: payload}, nil
}

func (a *api) adminAddAccountEmail(ctx context.Context, in *adminAccountEmailAddInput) (*adminAccountEmailAddOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if account.Realm == "external" {
		return nil, accountEmailNotForUserError()
	}
	address, apiErr := normalizeEmail(in.Body.Email)
	if apiErr != nil {
		return nil, apiErr
	}

	var out adminAccountEmailAddOutput
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		// Serialise every identity mutation for this account. The advisory lock
		// covers the empty-set case (two "first add" requests both seeing "no
		// primary"); FOR UPDATE then guards the rows that do exist.
		if err := q.LockAccountEmailMutations(ctx, account.ID); err != nil {
			return err
		}
		locked, err := q.LockAccountEmails(ctx, account.ID)
		if err != nil {
			return err
		}
		history, err := q.ListAccountEmailsByAddressAnyStatus(ctx, address)
		if err != nil {
			return err
		}
		if len(history) > 0 {
			// A row (active or disabled) binds the address to one account's
			// identity history. Active duplicates would also be caught by the
			// partial unique index; the precheck exists to name the case.
			own := false
			relevant := history[0]
			for _, row := range history {
				if row.AccountID == account.ID {
					own = true
				}
				// Prefer the active row: it is the one blocking new logins.
				if row.Status == "active" {
					relevant = row
				}
			}
			return accountEmailTakenError(own, address, relevant.Status)
		}
		mailOwners, err := q.CountActiveMailAddressesByAddress(ctx, address)
		if err != nil {
			return err
		}
		if mailOwners > 0 {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱已被工作邮箱或别名占用").
				WithHint("登录身份必须与邮箱归属一致；请先在邮箱管理中处理该地址").
				WithDetails(apierr.Detail{Message: "mail_addresses 中该地址仍 active", Location: "body.email"})
		}

		activeCount := countActiveAccountEmails(locked)
		primary := in.Body.Primary
		if primary == nil {
			when := activeCount == 0
			primary = &when
		}
		if *primary {
			// Clear first: inserting a primary while another exists would trip
			// account_emails_primary_active_uq. Same transaction, so a failed
			// insert restores the previous primary.
			if _, err := q.ClearAccountPrimaryEmails(ctx, account.ID); err != nil {
				return err
			}
		}
		insertedID, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
			AccountID:  account.ID,
			Address:    address,
			Source:     "manual",
			IsPrimary:  *primary,
			VerifiedAt: pgtype.Timestamptz{},
		})
		if err != nil {
			return err
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "account.email.add", account.ID, audit.SeverityInfo,
			map[string]any{
				"operatorId": snap.AccountID,
				"emailId":    insertedID,
				"address":    address,
				"source":     "manual",
				"primary":    *primary,
			})
	})
	if err != nil {
		return nil, a.writeAccountEmailFailure(err, "add account email")
	}

	payload, apiErr := a.accountEmailsPayload(ctx, account.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	out.Status = http.StatusCreated
	out.Body = payload
	return &out, nil
}

func (a *api) adminUpdateAccountEmail(ctx context.Context, in *adminAccountEmailUpdateInput) (*adminAccountEmailUpdateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if account.Realm == "external" {
		return nil, accountEmailNotForUserError()
	}
	emailID := strings.TrimSpace(in.EmailID)
	// Malformed and unknown email ids both map to 404 so ids cannot be probed.
	if !isValidUUID(emailID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邮箱身份不存在")
	}
	if in.Body == nil || (in.Body.Active == nil && in.Body.IsPrimary == nil) {
		return nil, apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请提供要修改的字段").
			WithHint("至少指定 active 或 isPrimary 之一")
	}
	if in.Body.IsPrimary != nil && !*in.Body.IsPrimary {
		return nil, apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "暂不支持取消主邮箱").
			WithHint("请把另一个邮箱设为主邮箱；每个账号应保留一个主邮箱")
	}

	var out adminAccountEmailUpdateOutput
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if err := q.LockAccountEmailMutations(ctx, account.ID); err != nil {
			return err
		}
		locked, err := q.LockAccountEmails(ctx, account.ID)
		if err != nil {
			return err
		}
		var target *sqlcgen.LockAccountEmailsRow
		for i := range locked {
			if locked[i].ID == emailID {
				target = &locked[i]
				break
			}
		}
		if target == nil {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邮箱身份不存在")
		}
		wasActive := target.Status == "active"
		activeCount := countActiveAccountEmails(locked)

		// Validate the full requested state before any write so a rejected
		// combination cannot half-apply.
		promoting := in.Body.IsPrimary != nil && *in.Body.IsPrimary
		willBeActive := wasActive
		if in.Body.Active != nil {
			willBeActive = *in.Body.Active
		}
		if promoting && !willBeActive {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "停用状态的邮箱不能设为主邮箱").
				WithHint("请先用 active=true 重新启用该邮箱")
		}
		if !willBeActive && wasActive && activeCount <= 1 {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能停用最后一个可用邮箱").
				WithHint("停用后账号将没有任何邮箱可用于登录/找回；请先添加或启用其它邮箱")
		}

		if in.Body.Active != nil && !*in.Body.Active && wasActive {
			changed, err := q.DisableAccountEmailIfNotLast(ctx, sqlcgen.DisableAccountEmailIfNotLastParams{
				ID:        target.ID,
				AccountID: account.ID,
			})
			if err != nil {
				return err
			}
			// The precheck above and the advisory lock make changed==0
			// unreachable, but never write an audit fact for a no-op.
			if changed == 0 {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能停用最后一个可用邮箱").
					WithHint("停用后账号将没有任何邮箱可用于登录/找回；请先添加或启用其它邮箱")
			}
			promoted := ""
			if target.IsPrimary {
				// Keep the "one primary while any active identity exists"
				// invariant: promote the oldest remaining active identity.
				if replacement := firstActiveAccountEmail(locked, target.ID); replacement != nil {
					if err := a.promoteAccountEmail(ctx, q, account.ID, replacement.ID, replacement.Address, snap.Account.Username); err != nil {
						return err
					}
					promoted = replacement.Address
				}
			}
			if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "account.email.disable", account.ID, audit.SeverityWarning,
				map[string]any{
					"operatorId":      snap.AccountID,
					"emailId":         target.ID,
					"address":         target.Address,
					"wasPrimary":      target.IsPrimary,
					"promotedPrimary": promoted,
					"remainingActive": activeCount - 1,
				}); err != nil {
				return err
			}
		}
		if in.Body.Active != nil && *in.Body.Active && !wasActive {
			changed, err := q.ActivateAccountEmail(ctx, sqlcgen.ActivateAccountEmailParams{
				ID:        target.ID,
				AccountID: account.ID,
			})
			if err != nil {
				return err
			}
			if changed > 0 {
				if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "account.email.enable", account.ID, audit.SeverityInfo,
					map[string]any{
						"operatorId": snap.AccountID,
						"emailId":    target.ID,
						"address":    target.Address,
					}); err != nil {
					return err
				}
			}
		}
		// Promotion runs after any activation above, so one condition covers
		// both active-to-active and disabled-to-active requests. `promoting`
		// implies willBeActive (rejected otherwise).
		if promoting && !target.IsPrimary {
			if err := a.promoteAccountEmail(ctx, q, account.ID, target.ID, target.Address, snap.Account.Username); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, a.writeAccountEmailFailure(err, "update account email")
	}

	payload, apiErr := a.accountEmailsPayload(ctx, account.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	out.Body = payload
	return &out, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// accountEmailsPayload renders the full identity list plus the primary address.
func (a *api) accountEmailsPayload(ctx context.Context, accountID string) (adminAccountEmailsResponse, *apierr.Error) {
	rows, err := a.queries.ListAccountEmailsAll(ctx, accountID)
	if err != nil {
		return adminAccountEmailsResponse{}, internalError(a.logger, "list account emails", err)
	}
	out := adminAccountEmailsResponse{Items: make([]AdminAccountEmailDTO, 0, len(rows))}
	for _, row := range rows {
		out.Items = append(out.Items, AdminAccountEmailDTO{
			ID:         row.ID,
			Address:    row.Address,
			Source:     row.Source,
			IsPrimary:  row.IsPrimary,
			Active:     row.Status == "active",
			Status:     row.Status,
			Verified:   row.VerifiedAt.Valid,
			VerifiedAt: timePtr(row.VerifiedAt),
		})
		if row.IsPrimary && row.Status == "active" {
			address := row.Address
			out.PrimaryEmail = &address
		}
	}
	return out, nil
}

// promoteAccountEmail makes id the account's only active primary. Callers hold
// LockAccountEmails for the account and pass the row snapshot, so no extra
// read is needed to label the audit fact.
func (a *api) promoteAccountEmail(ctx context.Context, q *sqlcgen.Queries, accountID, emailID, address, actorName string) error {
	if _, err := q.ClearAccountPrimaryEmails(ctx, accountID); err != nil {
		return err
	}
	if err := q.SetAccountEmailPrimary(ctx, sqlcgen.SetAccountEmailPrimaryParams{ID: emailID, AccountID: accountID}); err != nil {
		return err
	}
	return a.auditAccountEvent(ctx, q, actorName, "account.email.primary", accountID, audit.SeverityInfo,
		map[string]any{"emailId": emailID, "address": address})
}

// countActiveAccountEmails counts rows that still participate in login.
func countActiveAccountEmails(rows []sqlcgen.LockAccountEmailsRow) int {
	n := 0
	for _, row := range rows {
		if row.Status == "active" {
			n++
		}
	}
	return n
}

// firstActiveAccountEmail returns the oldest active identity other than
// excludeID, following LockAccountEmails' creation order.
func firstActiveAccountEmail(rows []sqlcgen.LockAccountEmailsRow, excludeID string) *sqlcgen.LockAccountEmailsRow {
	for i := range rows {
		if rows[i].ID != excludeID && rows[i].Status == "active" {
			return &rows[i]
		}
	}
	return nil
}

// accountEmailTakenError is the 409 for an address that already has an
// identity row. `status` names which case the console should explain.
func accountEmailTakenError(ownAccount bool, address, status string) *apierr.Error {
	switch {
	case ownAccount && status == "active":
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱已是本账号的登录身份").
			WithHint("同一个地址只能有一条 active 身份；若要改为主邮箱请使用设置主邮箱操作").
			WithDetails(apierr.Detail{Message: address + " 已存在于 account_emails", Location: "body.email"})
	case ownAccount:
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱是本账号已停用的身份").
			WithHint("请在邮箱身份列表中启用该记录，而不是重复添加").
			WithDetails(apierr.Detail{Message: address + " 在本账号有 disabled 行", Location: "body.email"})
	case status == "active":
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱已被其它账号用作登录身份").
			WithHint("active 登录邮箱在平台内全局唯一").
			WithDetails(apierr.Detail{Message: address + " 已被另一个账号的 active 身份占用", Location: "body.email"})
	default:
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱已被其它账号的身份历史占用").
			WithHint("地址一旦绑定身份（即使已停用）就不再对其他账号开放，避免登录身份串号").
			WithDetails(apierr.Detail{Message: address + " 存在于另一个账号的 account_emails 历史", Location: "body.email"})
	}
}

// writeAccountEmailFailure maps transaction errors onto the Hive error contract.
// Unique violations are the active-address / one-primary indexes; SQL details
// stay in the log.
func (a *api) writeAccountEmailFailure(err error, logMessage string) *apierr.Error {
	var handled *apierr.Error
	if errors.As(err, &handled) {
		return handled
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			switch pgErr.ConstraintName {
			case "account_emails_primary_active_uq":
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "该账号已有主邮箱，请先切换").
					WithHint("每个账号最多一个 active 主邮箱")
			default:
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "该邮箱已被占用，请更换").
					WithHint("active 登录邮箱在平台内全局唯一（含已停用账号的历史身份）")
			}
		case "23503":
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
		case "23514":
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱地址不符合存储约束").
				WithHint("地址须为小写、含域名点号的邮箱格式")
		}
	}
	return internalError(a.logger, logMessage, err)
}
