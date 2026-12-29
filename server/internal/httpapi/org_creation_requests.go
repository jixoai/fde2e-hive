// Organization creation request flow (change hive-account-domains delta,
// Owner 2026-12-29): accounts users submit a request, Hive admins approve or
// reject; org creation is no longer self-service.
package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type orgCreationRequestDTO struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Note         *string    `json:"note"`
	Status       string     `json:"status" enum:"pending,approved,rejected,withdrawn"`
	RejectReason *string    `json:"rejectReason"`
	OrgID        *string    `json:"orgId"`
	ReviewedBy   *string    `json:"reviewedBy,omitempty"`
	ReviewedAt   *time.Time `json:"reviewedAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
}

type adminOrgCreationRequestDTO struct {
	ID                 string     `json:"id"`
	RequesterAccountID string     `json:"requesterAccountId"`
	RequesterName      string     `json:"requesterName"`
	RequesterUsername  string     `json:"requesterUsername"`
	RequesterEmail     *string    `json:"requesterEmail"`
	Name               string     `json:"name"`
	Note               *string    `json:"note"`
	Status             string     `json:"status" enum:"pending,approved,rejected,withdrawn"`
	RejectReason       *string    `json:"rejectReason"`
	ReviewedBy         *string    `json:"reviewedBy"`
	ReviewedByUsername *string    `json:"reviewedByUsername,omitempty"`
	ReviewedAt         *time.Time `json:"reviewedAt"`
	OrgID              *string    `json:"orgId"`
	CreatedAt          time.Time  `json:"createdAt"`
}

type myOrgCreationRequestsOutput struct {
	Body struct {
		Items []orgCreationRequestDTO `json:"items"`
	}
}

type orgCreationRequestOutput struct {
	Body struct {
		Request orgCreationRequestDTO `json:"request"`
	}
}

type orgCreationRequestCreateInput struct {
	Body struct {
		Name string  `json:"name" minLength:"1" maxLength:"80"`
		Note *string `json:"note,omitempty" maxLength:"500"`
	}
}

type orgCreationRequestIDInput struct {
	ID string `path:"id"`
}

type adminOrgCreationRequestsListInput struct {
	Status   string `query:"status" doc:"过滤状态：pending|approved|rejected|withdrawn"`
	Search   string `query:"search" maxLength:"64" doc:"按组织名/申请人 displayName/username/备注模糊搜索"`
	Limit    int    `query:"limit" default:"20"`
	Cursor   string `query:"cursor" doc:"上一页返回的 nextCursor（id）"`
	Page     int    `query:"page" default:"1"`
	PageSize int    `query:"pageSize" default:"20"`
}

type adminOrgCreationRequestsOutput struct {
	Body struct {
		Total      int64                        `json:"total"`
		Page       int                          `json:"page"`
		PageSize   int                          `json:"pageSize"`
		NextCursor string                       `json:"nextCursor,omitempty"`
		Items      []adminOrgCreationRequestDTO `json:"items"`
	}
}

type adminOrgCreationApproveInput struct {
	ID   string `path:"id"`
	Body struct {
		SeatLimit *int `json:"seatLimit,omitempty" doc:"席位上限（1-100，缺省 5）"`
	}
}

type adminOrgCreationRejectInput struct {
	ID   string `path:"id"`
	Body struct {
		Reason string `json:"reason" minLength:"1" maxLength:"500"`
	}
}

type adminOrgCreateInput struct {
	Body struct {
		Name           string  `json:"name" minLength:"1" maxLength:"64"`
		OwnerAccountID string  `json:"ownerAccountId" doc:"owner external human active 账号 id"`
		SeatLimit      *int    `json:"seatLimit,omitempty" doc:"席位上限（1-100，缺省 5）"`
		Slug           *string `json:"slug,omitempty"`
	}
}

func init() { registerAPISlice("org-creation-requests", registerOrgCreationRequests) }

func registerOrgCreationRequests(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-creation-requests-list", Method: http.MethodGet, Path: "/api/me/org-creation-requests",
		Summary: "我的组织创建申请列表",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 500, 503},
	}, a.myOrgCreationRequestsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-creation-request-create", Method: http.MethodPost, Path: "/api/me/org-creation-requests",
		Summary: "提交组织创建申请（待管理员审核）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 409, 500, 503},
	}, a.myOrgCreationRequestCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-creation-request-withdraw", Method: http.MethodPost, Path: "/api/me/org-creation-requests/{id}/withdraw",
		Summary: "撤回组织创建申请（仅本人 pending）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgCreationRequestWithdraw)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-creation-requests-list", Method: http.MethodGet, Path: "/api/admin/org-creation-requests",
		Summary: "组织创建申请列表（管理员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 500, 503},
	}, a.adminOrgCreationRequestsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-creation-request-approve", Method: http.MethodPost, Path: "/api/admin/org-creation-requests/{id}/approve",
		Summary: "批准组织创建申请（管理员；同事务建 org + owner 成员）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgCreationRequestApprove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-creation-request-reject", Method: http.MethodPost, Path: "/api/admin/org-creation-requests/{id}/reject",
		Summary: "拒绝组织创建申请（管理员；reason 必填）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgCreationRequestReject)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-org-create", Method: http.MethodPost, Path: "/api/admin/orgs",
		Summary: "管理员直接创建组织（视为已审核）",
		Tags:    []string{"admin", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminOrgCreate)
}

func orgCreationRequestFromRow(row sqlcgen.ListOrgCreationRequestsByRequesterRow) orgCreationRequestDTO {
	var updated *time.Time
	if row.UpdatedAt.Valid {
		t := row.UpdatedAt.Time
		updated = &t
	}
	return orgCreationRequestDTO{
		ID: row.ID, Name: row.Name, Note: row.Note, Status: row.Status,
		RejectReason: row.RejectReason, OrgID: nullableString(row.OrgID),
		ReviewedBy: nullableString(row.ReviewedBy), ReviewedAt: timePtr(row.ReviewedAt),
		CreatedAt: row.CreatedAt.Time, UpdatedAt: updated,
	}
}

func (a *api) myOrgCreationRequestsList(ctx context.Context, _ *struct{}) (*myOrgCreationRequestsOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListOrgCreationRequestsByRequester(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list org creation requests", err)
	}
	out := &myOrgCreationRequestsOutput{}
	out.Body.Items = make([]orgCreationRequestDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, orgCreationRequestFromRow(row))
	}
	return out, nil
}

func (a *api) myOrgCreationRequestCreate(ctx context.Context, in *orgCreationRequestCreateInput) (*orgCreationRequestOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "组织名称须为 1-80 个字符")
	}
	var note *string
	if in.Body.Note != nil {
		t := strings.TrimSpace(*in.Body.Note)
		if utf8.RuneCountInString(t) > 500 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "备注最长 500 字符")
		}
		if t != "" {
			note = &t
		}
	}
	meta := requestMetaFrom(ctx)
	var row sqlcgen.InsertOrgCreationRequestRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		var insErr error
		row, insErr = q.InsertOrgCreationRequest(ctx, sqlcgen.InsertOrgCreationRequestParams{
			RequesterAccountID: snap.AccountID, Name: name, Note: note,
		})
		if insErr != nil {
			return insErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.creation.request.create",
			Summary: audit.Summary("org.creation.request.create", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_creation_request", TargetID: &row.ID,
			Meta: map[string]any{"requestId": row.ID, "name": name, "requesterAccountId": snap.AccountID},
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "你已有一条待审核的组织创建申请").
				WithHint("请等待管理员审核或先撤回原申请")
		}
		return nil, a.writeAccountFailure(err, "create org creation request")
	}
	out := &orgCreationRequestOutput{}
	var updated *time.Time
	if row.UpdatedAt.Valid {
		t := row.UpdatedAt.Time
		updated = &t
	}
	out.Body.Request = orgCreationRequestDTO{
		ID: row.ID, Name: row.Name, Note: row.Note, Status: row.Status,
		RejectReason: row.RejectReason, OrgID: nullableString(row.OrgID),
		ReviewedBy: nullableString(row.ReviewedBy), ReviewedAt: timePtr(row.ReviewedAt),
		CreatedAt: row.CreatedAt.Time, UpdatedAt: updated,
	}
	return out, nil
}

func (a *api) myOrgCreationRequestWithdraw(ctx context.Context, in *orgCreationRequestIDInput) (*orgCreationRequestOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
	}
	meta := requestMetaFrom(ctx)
	var requestID string
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := q.WithdrawOrgCreationRequest(ctx, sqlcgen.WithdrawOrgCreationRequestParams{ID: in.ID, AccountID: snap.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			existing, getErr := q.GetOrgCreationRequest(ctx, in.ID)
			if getErr != nil || existing.RequesterAccountID != snap.AccountID {
				return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
			}
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "只有待审核的申请可以撤回")
		}
		if err != nil {
			return err
		}
		requestID = row.ID
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.creation.request.withdraw",
			Summary: audit.Summary("org.creation.request.withdraw", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_creation_request", TargetID: &row.ID,
			Meta: map[string]any{"requestId": row.ID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "withdraw org creation request")
	}
	existing, err := a.queries.GetOrgCreationRequest(ctx, requestID)
	if err != nil {
		return nil, internalError(a.logger, "reload org creation request", err)
	}
	out := &orgCreationRequestOutput{}
	var updated *time.Time
	if existing.UpdatedAt.Valid {
		t := existing.UpdatedAt.Time
		updated = &t
	}
	out.Body.Request = orgCreationRequestDTO{
		ID: existing.ID, Name: existing.Name, Note: existing.Note, Status: existing.Status,
		RejectReason: existing.RejectReason, OrgID: nullableString(existing.OrgID),
		ReviewedBy: nullableString(existing.ReviewedBy), ReviewedAt: timePtr(existing.ReviewedAt),
		CreatedAt: existing.CreatedAt.Time, UpdatedAt: updated,
	}
	return out, nil
}

func (a *api) adminOrgCreationRequestsList(ctx context.Context, in *adminOrgCreationRequestsListInput) (*adminOrgCreationRequestsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	status := strings.TrimSpace(in.Status)
	if status != "" && status != "pending" && status != "approved" && status != "rejected" && status != "withdrawn" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "status 只能是 pending/approved/rejected/withdrawn")
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	if in.Limit > 0 && in.Limit <= maxPageSize {
		pageSize = in.Limit
	}
	offset := (page - 1) * pageSize
	var statusPtr *string
	if status != "" {
		statusPtr = &status
	}
	search := optionalSearch(in.Search)
	total, err := a.queries.CountOrgCreationRequestsAdmin(ctx, sqlcgen.CountOrgCreationRequestsAdminParams{
		Status: statusPtr, Search: search,
	})
	if err != nil {
		return nil, internalError(a.logger, "count org creation requests", err)
	}
	rows, err := a.queries.ListOrgCreationRequestsAdmin(ctx, sqlcgen.ListOrgCreationRequestsAdminParams{
		Status: statusPtr, Search: search, Limit: int32(pageSize), Offset: int32(offset),
	})
	if err != nil {
		return nil, internalError(a.logger, "list org creation requests", err)
	}
	out := &adminOrgCreationRequestsOutput{}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	out.Body.Items = make([]adminOrgCreationRequestDTO, 0, len(rows))
	for _, row := range rows {
		reqName := row.RequesterDisplayName
		if reqName == "" {
			reqName = row.RequesterUsername
		}
		item := adminOrgCreationRequestDTO{
			ID: row.ID, RequesterAccountID: row.RequesterAccountID, RequesterName: reqName,
			RequesterUsername: row.RequesterUsername, RequesterEmail: nullableString(row.RequesterEmail),
			Name: row.Name, Note: row.Note, Status: row.Status, RejectReason: row.RejectReason,
			ReviewedBy: nullableString(row.ReviewedBy), ReviewedByUsername: nullableString(row.ReviewedByUsername),
			ReviewedAt: timePtr(row.ReviewedAt), OrgID: nullableString(row.OrgID),
			CreatedAt: row.CreatedAt.Time,
		}
		out.Body.Items = append(out.Body.Items, item)
	}
	if len(rows) == pageSize && int64(page*pageSize) < total {
		out.Body.NextCursor = rows[len(rows)-1].ID
	}
	return out, nil
}

// generateUniqueOrgSlug derives a live-unique slug from an org name.
func (a *api) generateUniqueOrgSlug(ctx context.Context, q *sqlcgen.Queries, name string) (string, error) {
	base := orgSlugPattern
	_ = base
	slugify := func(raw string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(raw) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				b.WriteRune(r)
			}
		}
		s := strings.Trim(b.String(), "-")
		if len(s) > 56 {
			s = strings.Trim(s[:56], "-")
		}
		if s == "" {
			// Pure non-ASCII name (e.g. Chinese): use a short random suffix
			// instead of a degenerate "org-" slug.
			return "org-" + randomSlugSuffix()
		}
		if len(s) < 2 {
			s = "org-" + s
		}
		return s
	}
	baseSlug := slugify(name)
	for suffix := 0; suffix < 100; suffix++ {
		candidate := baseSlug
		if suffix > 0 {
			candidate = baseSlug + "-" + itoa(suffix+1)
		}
		if len(candidate) > 63 {
			candidate = candidate[:63]
		}
		var exists bool
		if err := a.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orgs WHERE slug = $1 AND status <> 'dissolved')`, candidate).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			// Also verify inside tx handle (pool read is best-effort; unique index is final guard).
			return candidate, nil
		}
	}
	return baseSlug + "-" + randomSlugSuffix(), nil
}

func randomSlugSuffix() string {
	buf := make([]byte, 3)
	if _, err := randReadBytes(buf); err != nil {
		return "org"
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	out := make([]byte, len(buf))
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out)
}

func (a *api) adminOrgCreationRequestApprove(ctx context.Context, in *adminOrgCreationApproveInput) (*orgSummaryOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
	}
	seatLimit := defaultSeatLimit
	if in.Body.SeatLimit != nil {
		if *in.Body.SeatLimit < 1 || *in.Body.SeatLimit > 100 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "seatLimit 须在 1-100 之间")
		}
		seatLimit = *in.Body.SeatLimit
	}
	meta := requestMetaFrom(ctx)
	var createdOrgID string
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		req, err := q.GetOrgCreationRequest(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
		}
		if err != nil {
			return err
		}
		if req.Status != "pending" {
			_ = a.writeOrgRequestFailedAudit(ctx, snap, meta, "org.creation.request.approve", req.ID, "not_pending", map[string]any{"status": req.Status})
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "只有待审核的申请可以批准")
		}
		owner, ownerErr := q.GetAccountByID(ctx, req.RequesterAccountID)
		if ownerErr != nil {
			return ownerErr
		}
		if owner.Realm != "external" || owner.ActorKind != "human" {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "申请人必须是 external human 账号")
		}
		if owner.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "申请人账号不是 active 状态，无法建立组织")
		}
		slug, slugErr := a.generateUniqueOrgSlug(ctx, q, req.Name)
		if slugErr != nil {
			return slugErr
		}
		seat := int32(seatLimit)
		org, createErr := q.CreateOrg(ctx, sqlcgen.CreateOrgParams{
			Name: req.Name, Slug: &slug, OwnerAccountID: owner.ID,
			SeatLimit: &seat, CreatedBy: &snap.AccountID,
		})
		if createErr != nil {
			return createErr
		}
		if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{
			OrgID: org.ID, AccountID: owner.ID, Role: "owner",
		}); err != nil {
			return err
		}
		if _, err := q.ApproveOrgCreationRequest(ctx, sqlcgen.ApproveOrgCreationRequestParams{
			OrgID: org.ID, ReviewedBy: snap.AccountID, ID: req.ID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "申请已被处理")
			}
			return err
		}
		createdOrgID = org.ID
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.creation.request.approve",
			Summary: audit.Summary("org.creation.request.approve", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_creation_request", TargetID: &req.ID,
			Meta: map[string]any{"requestId": req.ID, "orgId": org.ID, "requesterAccountId": owner.ID, "name": req.Name, "seatLimit": seatLimit},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "组织冲突，请重试")
		}
		return nil, a.writeAccountFailure(err, "approve org creation request")
	}
	org, err := a.queries.GetOrgByID(ctx, createdOrgID)
	if err != nil {
		return nil, internalError(a.logger, "reload created org", err)
	}
	return &orgSummaryOutput{Body: orgSummaryDTO{
		ID: org.ID, Name: org.Name, Slug: org.Slug, Role: "owner", Status: org.Status,
		SeatLimit: seatLimitPtr(org.SeatLimit), SeatsUsed: 1,
	}}, nil
}

func (a *api) adminOrgCreationRequestReject(ctx context.Context, in *adminOrgCreationRejectInput) (*orgCreationRequestOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
	}
	reason := strings.TrimSpace(in.Body.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "拒绝原因必填且不超过 500 字符").
			WithDetails(apierr.Detail{Message: "reason 必填", Location: "body.reason"})
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		req, err := q.GetOrgCreationRequest(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "申请不存在")
		}
		if err != nil {
			return err
		}
		if req.Status != "pending" {
			_ = a.writeOrgRequestFailedAudit(ctx, snap, meta, "org.creation.request.reject", req.ID, "not_pending", map[string]any{"status": req.Status})
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "只有待审核的申请可以拒绝")
		}
		if _, err := q.RejectOrgCreationRequest(ctx, sqlcgen.RejectOrgCreationRequestParams{
			Reason: reason, ReviewedBy: snap.AccountID, ID: req.ID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "申请已被处理")
			}
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.creation.request.reject",
			Summary: audit.Summary("org.creation.request.reject", reason), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_creation_request", TargetID: &req.ID,
			Meta: map[string]any{"requestId": req.ID, "reason": reason, "requesterAccountId": req.RequesterAccountID, "name": req.Name},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "reject org creation request")
	}
	existing, err := a.queries.GetOrgCreationRequest(ctx, in.ID)
	if err != nil {
		return nil, internalError(a.logger, "reload rejected request", err)
	}
	out := &orgCreationRequestOutput{}
	out.Body.Request = orgCreationRequestDTO{
		ID: existing.ID, Name: existing.Name, Note: existing.Note, Status: existing.Status,
		RejectReason: existing.RejectReason, OrgID: nullableString(existing.OrgID),
		ReviewedBy: nullableString(existing.ReviewedBy), ReviewedAt: timePtr(existing.ReviewedAt),
		CreatedAt: existing.CreatedAt.Time,
	}
	return out, nil
}

// writeOrgRequestFailedAudit commits a failed management audit in its own
// transaction (the handler's main transaction rolls back on the error).
func (a *api) writeOrgRequestFailedAudit(ctx context.Context, snap session.Snapshot, meta requestMeta, eventType, requestID, reason string, extra map[string]any) error {
	fields := map[string]any{"requestId": requestID, "reason": reason}
	for k, v := range extra {
		fields[k] = v
	}
	return db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: eventType,
			Summary: audit.Summary(eventType, reason), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_creation_request", TargetID: &requestID,
			Result: audit.ResultFailed, Meta: fields,
		})
	})
}

// adminOrgCreate is the direct admin creation path (pre-approved): owner must
// be an active external human; seat_limit defaults 5.
func (a *api) adminOrgCreate(ctx context.Context, in *adminOrgCreateInput) (*orgSummaryOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "组织名称须为 1-64 个字符")
	}
	seatLimit := defaultSeatLimit
	if in.Body.SeatLimit != nil {
		if *in.Body.SeatLimit < 1 || *in.Body.SeatLimit > 100 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "seatLimit 须在 1-100 之间")
		}
		seatLimit = *in.Body.SeatLimit
	}
	ownerID := strings.TrimSpace(in.Body.OwnerAccountID)
	if !isAccountID(ownerID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "ownerAccountId 不合法")
	}
	owner, lookupErr := a.accountByID(ctx, a.queries, ownerID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if owner.Realm != "external" || owner.ActorKind != "human" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "owner 必须是 external human 账号")
	}
	if owner.Status != "active" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "owner 账号必须为 active")
	}
	var slugPtr *string
	if in.Body.Slug != nil && strings.TrimSpace(*in.Body.Slug) != "" {
		slug := strings.ToLower(strings.TrimSpace(*in.Body.Slug))
		if !orgSlugPattern.MatchString(slug) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "slug 格式不合法")
		}
		slugPtr = &slug
	}
	meta := requestMetaFrom(ctx)
	var created sqlcgen.CreateOrgRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		slug := slugPtr
		if slug == nil {
			generated, slugErr := a.generateUniqueOrgSlug(ctx, q, name)
			if slugErr != nil {
				return slugErr
			}
			slug = &generated
		}
		seat := int32(seatLimit)
		var err error
		created, err = q.CreateOrg(ctx, sqlcgen.CreateOrgParams{
			Name: name, Slug: slug, OwnerAccountID: owner.ID, SeatLimit: &seat, CreatedBy: &snap.AccountID,
		})
		if err != nil {
			return err
		}
		if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{OrgID: created.ID, AccountID: owner.ID, Role: "owner"}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.create",
			Summary: audit.Summary("org.create", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &created.ID,
			Meta: map[string]any{"orgId": created.ID, "name": name, "ownerAccountId": owner.ID, "seatLimit": seatLimit, "createdByAdmin": true, "operatorId": snap.AccountID},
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
		return nil, a.writeAccountFailure(err, "admin create org")
	}
	return &orgSummaryOutput{Body: orgSummaryDTO{
		ID: created.ID, Name: created.Name, Slug: created.Slug, Role: "owner", Status: "active",
		SeatLimit: seatLimitPtr(created.SeatLimit), SeatsUsed: 1,
	}}, nil
}

// helpers for crypto random bytes (avoiding extra imports in orgs_admin).
func randReadBytes(buf []byte) (int, error) {
	return rand.Read(buf)
}
