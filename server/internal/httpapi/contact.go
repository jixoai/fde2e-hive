package httpapi

// Contact-hub HTTP surface (change 2026-12-17-contact-hub).
//
// Public: POST /api/contact (anonymous, 20 requests/hour/IP).
// Admin:  GET/PATCH /api/admin/contact/*, guarded by the contact:read /
//         contact:write / contact:manage capabilities (admin bypasses).
//
// Responses carry no-store: leads contain personal contact data.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/time/rate"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/contact"
	"github.com/jixoai/fde2e-hive/server/internal/contact/export"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("contact", registerContact) }

// Contact capability slugs (migration 0024, group `contact`).
const (
	contactScopeRead   = "contact:read"
	contactScopeWrite  = "contact:write"
	contactScopeManage = "contact:manage"
)

// contactSubmitPerHour is the anonymous form budget; contactSubmitBurst allows
// one burst of 20 (still 20/hour sustained).
const (
	contactSubmitPerHour = 20
	contactSubmitBurst   = 20
)

// ---------------------------------------------------------------------------
// DTOs (contract shared with apps/web)
// ---------------------------------------------------------------------------

type contactSubmissionDTO struct {
	ID          string         `json:"id" doc:"线索 id"`
	Source      string         `json:"source" enum:"form,email" doc:"来源：表单/邮件"`
	Company     string         `json:"company" doc:"公司或昵称"`
	Industry    string         `json:"industry" doc:"行业；个人线索为「个人联系」"`
	ContactName string         `json:"contactName" doc:"联系人"`
	Contact     string         `json:"contact" doc:"联系方式（电话/微信/邮箱）"`
	Payload     map[string]any `json:"payload" doc:"原始表单对象（openA/openB/depts/painPoints/profile*）"`
	Status      string         `json:"status" enum:"new,reached,won,archived" doc:"流转状态"`
	CreatedAt   time.Time      `json:"createdAt" doc:"提交时间"`
}

type contactSubscriptionDTO struct {
	ID            string    `json:"id" doc:"订阅 id"`
	Email         string    `json:"email" doc:"订阅邮箱（小写）"`
	Active        bool      `json:"active" doc:"是否接收通知"`
	CreatedAt     time.Time `json:"createdAt" doc:"创建时间"`
	CreatedByName string    `json:"createdByName,omitempty" doc:"创建者用户名；系统/历史数据为空"`
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type contactSubmitInput struct {
	Body contact.SubmitInput
}

type contactSubmitOutput struct {
	Status int
	Body   struct {
		OK bool   `json:"ok" doc:"是否受理"`
		ID string `json:"id" doc:"线索 id"`
	}
}

type adminContactSubmissionsInput struct {
	Status   string `query:"status" doc:"状态过滤：new|reached|won|archived"`
	Type     string `query:"type" doc:"类型过滤：personal|company"`
	Q        string `query:"q" doc:"公司/联系人/联系方式/摘要搜索"`
	Page     int    `query:"page" default:"1"`
	PageSize int    `query:"pageSize" default:"20"`
}

type adminContactSubmissionsOutput struct {
	Body struct {
		Items    []contactSubmissionDTO `json:"items" doc:"线索列表"`
		Total    int                    `json:"total" doc:"匹配总数"`
		Page     int                    `json:"page" doc:"页码"`
		PageSize int                    `json:"pageSize" doc:"每页数量"`
	}
}

type adminContactSubmissionInput struct {
	ID   string `path:"id" doc:"线索 id"`
	Body struct {
		Status string `json:"status" enum:"new,reached,won,archived" doc:"目标状态"`
	}
}

type adminContactOKOutput struct {
	Body struct {
		OK bool `json:"ok" doc:"是否成功"`
	}
}

type adminContactExportInput struct {
	Format string `query:"format" doc:"导出格式：csv | xlsx | html | pdf | png（缺省 csv）"`
	Status string `query:"status" doc:"状态过滤"`
	Type   string `query:"type" doc:"类型过滤：personal|company"`
	Q      string `query:"q" doc:"搜索"`
	IDs    string `query:"ids" doc:"可选：逗号分隔的线索 id；仅导出这些记录（最多 100 个）"`
}

type adminContactSubscriptionsOutput struct {
	Body struct {
		Items []contactSubscriptionDTO `json:"items" doc:"订阅邮箱列表"`
	}
}

type adminContactSubscriptionAddInput struct {
	Body struct {
		Email string `json:"email" doc:"订阅邮箱地址"`
	}
}

type adminContactSubscriptionAddOutput struct {
	Status int
	Body   contactSubscriptionDTO
}

type adminContactSubscriptionInput struct {
	ID string `path:"id" doc:"订阅 id"`
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerContact(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "contact-submit",
		Method:        http.MethodPost,
		Path:          "/api/contact",
		Summary:       "提交联系表单（匿名）",
		Description:   "官网 contact-us 表单入口；每 IP 每小时 20 次。个人线索（industry=个人联系 或 openB 含 page=contact-personal）必须填写公司/联系方式/留言。通知异步发送，失败不回滚线索。",
		Tags:          []string{"contact"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:        []int{400, 422, 429, 500, 503},
	}, a.contactSubmit)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-submissions-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/contact/submissions",
		Summary:     "联系线索列表",
		Description: "需要 contact:read（admin 直通）。payload 为原始 JSON 对象；个人/企业按 industry 与 openB 派生。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.adminContactSubmissions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-submission-update",
		Method:      http.MethodPatch,
		Path:        "/api/admin/contact/submissions/{id}",
		Summary:     "更新线索状态",
		Description: "需要 contact:write（admin 直通）；写 contact.submission.update 审计。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminContactUpdateSubmission)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-export",
		Method:      http.MethodGet,
		Path:        "/api/admin/contact/export",
		Summary:     "导出联系线索（csv / xlsx / html / pdf / png）",
		Description: "需要 contact:read。format 缺省 csv：18 列契约、UTF-8 BOM、公式与 CR/LF 中和；xlsx/html/pdf/png 共享 solid-glass 展示模型（pdf 为 A4 矢量可检索文本，png 为 Pad 标准 1536px 长图）。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.adminContactExport)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-events",
		Method:      http.MethodGet,
		Path:        "/api/admin/contact/events",
		Summary:     "联系线索变更事件流（SSE）",
		Description: "需要 contact:read（admin 直通）。线索提交/状态流转/订阅变更后推送 change 事件；前端据此失效联系线索查询。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{401, 403, 503},
	}, a.adminContactEvents)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-subscriptions-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/contact/subscriptions",
		Summary:     "联系订阅邮箱列表",
		Description: "需要 contact:read（admin 直通）。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{401, 403, 500, 503},
	}, a.adminContactSubscriptions)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "admin-contact-subscription-add",
		Method:        http.MethodPost,
		Path:          "/api/admin/contact/subscriptions",
		Summary:       "新增/恢复订阅邮箱",
		Description:   "需要 contact:manage（admin 直通）；地址小写归一，重复添加即重新激活。写 contact.subscription.add 审计。",
		Tags:          []string{"admin", "contact"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.adminContactAddSubscription)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-contact-subscription-remove",
		Method:      http.MethodDelete,
		Path:        "/api/admin/contact/subscriptions/{id}",
		Summary:     "停用订阅邮箱",
		Description: "需要 contact:manage（admin 直通）；软停用并写 contact.subscription.remove 审计。",
		Tags:        []string{"admin", "contact"},
		Middlewares: []func(huma.Context, func(huma.Context)){noStoreMiddleware},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminContactRemoveSubscription)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) contactSubmit(ctx context.Context, in *contactSubmitInput) (*contactSubmitOutput, error) {
	// Rate limit first: an anonymous caller cannot consume validation work.
	meta := requestMetaFrom(ctx)
	ip := "unknown"
	if meta.IP != nil && *meta.IP != "" {
		ip = *meta.IP
	}
	if allowed, wait := a.contactSubmitLimiter.allow(ip); !allowed {
		seconds := int(wait.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		limitErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "提交过于频繁").
			WithHint("每个 IP 每小时最多提交 20 次，请于 " + wait.String() + " 后重试").
			WithAction("请稍后再试")
		return nil, huma.ErrorWithHeaders(limitErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
	}
	// Validate before consulting the service so a disabled hub still returns a
	// readable 422 for malformed input (and never touches the database).
	normalized, vErr := contact.Normalize(in.Body)
	if vErr != nil {
		return nil, contactValidationError(vErr)
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	id, err := a.contact.SubmitNormalized(ctx, normalized)
	if err != nil {
		switch {
		case errors.Is(err, contact.ErrSubmitRateLimited):
			limitErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "全站提交量已达上限").
				WithHint("为防止通知轰炸，联系表单每小时最多受理 30 条；请稍后再试").
				WithAction("请稍后再试")
			return nil, huma.ErrorWithHeaders(limitErr, http.Header{"Retry-After": {"600"}})
		case errors.Is(err, contact.ErrSubmitBacklog):
			backlogErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "通知队列繁忙").
				WithHint("联系表单暂存队列已满，通常几分钟内恢复；请稍后再试").
				WithAction("请稍后再试")
			return nil, huma.ErrorWithHeaders(backlogErr, http.Header{"Retry-After": {"300"}})
		}
		return nil, contactAPIError(a, "submit contact form", err)
	}
	var out contactSubmitOutput
	out.Status = http.StatusCreated
	out.Body.OK = true
	out.Body.ID = id
	return &out, nil
}

func (a *api) adminContactSubmissions(ctx context.Context, in *adminContactSubmissionsInput) (*adminContactSubmissionsOutput, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	filter := contact.ListFilter{Status: in.Status, Type: in.Type, Q: in.Q, Page: page, PageSize: pageSize}
	items, total, err := a.contact.List(ctx, filter)
	if err != nil {
		return nil, contactAPIError(a, "list contact submissions", err)
	}
	var out adminContactSubmissionsOutput
	out.Body.Items = make([]contactSubmissionDTO, 0, len(items))
	for _, item := range items {
		out.Body.Items = append(out.Body.Items, toContactSubmissionDTO(item))
	}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return &out, nil
}

func (a *api) adminContactUpdateSubmission(ctx context.Context, in *adminContactSubmissionInput) (*adminContactOKOutput, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := a.requireCapability(ctx, contactScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "线索不存在")
	}
	if err := a.contact.PatchStatus(ctx, in.ID, in.Body.Status, a.contactActor(ctx, snap)); err != nil {
		return nil, contactAPIError(a, "update contact submission", err)
	}
	return &adminContactOKOutput{Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) adminContactExport(ctx context.Context, in *adminContactExportInput) (*huma.StreamResponse, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	format, formatErr := export.ParseFormat(in.Format)
	if formatErr != nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "导出格式不支持").
			WithHint("format 必须是 csv、xlsx、html、pdf 或 png").
			WithDetails(apierr.Detail{Message: "format 必须是 csv/xlsx/html/pdf/png", Location: "query.format"})
	}
	ids, idErr := parseContactExportIDs(in.IDs)
	if idErr != nil {
		return nil, idErr
	}
	result, err := a.contact.ExportDocument(ctx, contact.ListFilter{
		Status: in.Status, Type: in.Type, Q: in.Q, IDs: ids,
	}, format)
	if err != nil {
		switch {
		case errors.Is(err, export.ErrTooManyLeads):
			limit := export.MaxLeadsFor(format)
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "线索数量过多，当前格式无法一次导出").
				WithHint(fmt.Sprintf("当前格式单次最多 %d 条；请缩小筛选或改用 CSV/XLSX", limit)).
				WithDetails(apierr.Detail{Message: fmt.Sprintf("单次最多 %d 条", limit), Location: "query.format"})
		case errors.Is(err, export.ErrTooManyForPNG):
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "PNG 图片尺寸超出上限").
				WithHint("请缩小筛选后重试，或改用 PDF/HTML").
				WithDetails(apierr.Detail{Message: "PNG 尺寸超出上限", Location: "query.format"})
		default:
			return nil, contactAPIError(a, "export contact submissions", err)
		}
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", result.ContentType)
		hctx.SetHeader("Content-Disposition", `attachment; filename="`+result.Filename+`"`)
		hctx.SetHeader("Cache-Control", "no-store")
		_, _ = hctx.BodyWriter().Write(result.Bytes)
	}}, nil
}

func (a *api) adminContactSubscriptions(ctx context.Context, _ *struct{}) (*adminContactSubscriptionsOutput, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	items, err := a.contact.ListSubscriptions(ctx)
	if err != nil {
		return nil, contactAPIError(a, "list contact subscriptions", err)
	}
	var out adminContactSubscriptionsOutput
	out.Body.Items = make([]contactSubscriptionDTO, 0, len(items))
	for _, item := range items {
		out.Body.Items = append(out.Body.Items, toContactSubscriptionDTO(item))
	}
	return &out, nil
}

func (a *api) adminContactAddSubscription(ctx context.Context, in *adminContactSubscriptionAddInput) (*adminContactSubscriptionAddOutput, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := a.requireCapability(ctx, contactScopeManage)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	item, err := a.contact.AddSubscription(ctx, in.Body.Email, &snap.AccountID, a.contactActor(ctx, snap))
	if err != nil {
		return nil, contactAPIError(a, "add contact subscription", err)
	}
	var out adminContactSubscriptionAddOutput
	out.Status = http.StatusCreated
	out.Body = toContactSubscriptionDTO(item)
	return &out, nil
}

func (a *api) adminContactRemoveSubscription(ctx context.Context, in *adminContactSubscriptionInput) (*adminContactOKOutput, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := a.requireCapability(ctx, contactScopeManage)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "订阅不存在")
	}
	if err := a.contact.DisableSubscription(ctx, in.ID, a.contactActor(ctx, snap)); err != nil {
		return nil, contactAPIError(a, "disable contact subscription", err)
	}
	return &adminContactOKOutput{Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) adminContactEvents(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
	if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if a.contact == nil || !a.contact.Enabled() {
		return nil, contactUnavailable()
	}
	snap, _ := SessionFromContext(ctx)
	events, unsubscribe := a.contact.Subscribe()
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer unsubscribe()
		hctx.SetHeader("Content-Type", "text/event-stream; charset=utf-8")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		writer := hctx.BodyWriter()
		if _, err := io.WriteString(writer, "retry: 3000\n\n"); err != nil {
			return
		}
		if err := writeSSE(writer, "ready", map[string]bool{"ok": true}); err != nil {
			return
		}
		flushWriter(writer)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		sessionCheck := time.NewTicker(30 * time.Second)
		defer sessionCheck.Stop()
		for {
			select {
			case <-hctx.Context().Done():
				return
			case <-events:
				if err := writeSSE(writer, "change", map[string]bool{"ok": true}); err != nil {
					return
				}
				flushWriter(writer)
			case <-ticker.C:
				if _, err := io.WriteString(writer, ": ping\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			case <-sessionCheck.C:
				if snap.TokenHash == "" {
					return
				}
				fresh, lookupErr := a.sessions.LookupByHash(hctx.Context(), snap.TokenHash)
				if lookupErr != nil || fresh.AccountID != snap.AccountID || fresh.Account.Banned() {
					return
				}
				// A live stream must not outlive a capability revocation.
				if _, apiErr := a.requireCapability(ctx, contactScopeRead); apiErr != nil {
					return
				}
			}
		}
	}}, nil
}

// ---------------------------------------------------------------------------
// capability gate
// ---------------------------------------------------------------------------

// requireCapability resolves the caller and enforces one capability slug:
// admins pass, everyone else is checked against ListEffectiveCapabilities
// (own unexpired grants + parent account inheritance). Fail-closed: a query
// error is a 5xx, never an allow.
func (a *api) requireCapability(ctx context.Context, slug string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	// contact:* is internal-only: external accounts (even with org inheritance)
	// are never allowed.
	if slug == contactScopeRead || slug == contactScopeWrite || slug == contactScopeManage {
		if snap.Account.Realm != "internal" {
			a.auditFailedGate(ctx, snap, "contact.device", "realm_external", map[string]any{"capability": slug})
			return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "没有该模块的访问权限").
				WithHint("外部账号不可访问内部资源")
		}
	}
	if isInternalAdminSnapshot(snap) {
		return snap, nil
	}
	rows, err := a.queries.ListEffectiveCapabilities(ctx, snap.AccountID)
	if err != nil {
		return snap, internalError(a.logger, "list effective capabilities for "+slug, err)
	}
	if !capabilityGranted(rows, slug) {
		a.auditFailedGate(ctx, snap, "capability.denied", "missing_capability", map[string]any{"capability": slug})
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "没有该模块的访问权限").
			WithHint("账号缺少 " + slug + " 能力").
			WithAction("请联系管理员开通")
	}
	return snap, nil
}

// auditFailedGate records a failed (403) access audit when a capability/realm
// gate rejects a request.
func (a *api) auditFailedGate(ctx context.Context, snap session.Snapshot, eventType, reason string, extra map[string]any) {
	if a.pool == nil || a.queries == nil {
		return
	}
	meta := requestMetaFrom(ctx)
	fields := map[string]any{"reason": reason, "username": snap.Account.Username, "realm": snap.Account.Realm, "actorKind": snap.Account.ActorKind}
	for k, v := range extra {
		fields[k] = v
	}
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: eventType,
		Summary: "访问被拒绝：" + reason, Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed, Meta: fields,
	})
}

// capabilityGranted is the pure part of the gate (unit-tested without a DB).
func capabilityGranted(rows []sqlcgen.ListEffectiveCapabilitiesRow, slug string) bool {
	for _, row := range rows {
		if row.Slug == slug {
			return true
		}
	}
	return false
}

// contactActor renders the audit identity for a contact write.
func (a *api) contactActor(ctx context.Context, snap session.Snapshot) mail.Actor {
	meta := requestMetaFrom(ctx)
	return contact.ActorFromSession(snap.AccountID, snap.Account.Username, meta.IP, meta.UserAgent)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func toContactSubmissionDTO(item contact.Submission) contactSubmissionDTO {
	payload := map[string]any{}
	if len(item.Payload) > 0 {
		_ = json.Unmarshal(item.Payload, &payload)
	}
	return contactSubmissionDTO{
		ID:          item.ID,
		Source:      item.Source,
		Company:     item.Company,
		Industry:    item.Industry,
		ContactName: item.ContactName,
		Contact:     item.Contact,
		Payload:     payload,
		Status:      item.Status,
		CreatedAt:   item.CreatedAt,
	}
}

func toContactSubscriptionDTO(item contact.Subscription) contactSubscriptionDTO {
	return contactSubscriptionDTO{
		ID:            item.ID,
		Email:         item.Email,
		Active:        item.Active,
		CreatedAt:     item.CreatedAt,
		CreatedByName: item.CreatedByName,
	}
}

func contactValidationError(vErr *contact.ValidationError) *apierr.Error {
	code := apierr.CodeValidation
	if vErr.Personal {
		code = apierr.CodeContactIncompletePersonal
	}
	details := make([]apierr.Detail, 0, len(vErr.Details))
	for _, detail := range vErr.Details {
		details = append(details, apierr.Detail{Message: detail.Message, Location: detail.Location})
	}
	return apierr.New(http.StatusUnprocessableEntity, code, vErr.Message).WithDetails(details...)
}

func contactUnavailable() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "联系表单服务未启用").
		WithHint("CONTACT_ENABLED 未开启或邮件服务未配置").
		WithAction("请联系管理员")
}

func parseContactExportIDs(raw string) ([]string, *apierr.Error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 100 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "一次最多导出 100 条选中线索")
	}
	seen := make(map[string]struct{}, len(parts))
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if !uuidPattern.MatchString(id) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "导出 id 不合法").
				WithDetails(apierr.Detail{Message: "ids 必须是逗号分隔的 UUID", Location: "query.ids"})
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func contactAPIError(a *api, action string, err error) *apierr.Error {
	var vErr *contact.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &vErr):
		return contactValidationError(vErr)
	case errors.Is(err, contact.ErrDisabled):
		return contactUnavailable()
	case errors.Is(err, contact.ErrNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "记录不存在")
	case errors.Is(err, contact.ErrInvalidStatus), errors.Is(err, contact.ErrInvalidFilter):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数不合法").
			WithDetails(apierr.Detail{Message: "状态必须是 new/reached/won/archived，类型必须是 personal/company"})
	case errors.Is(err, contact.ErrInvalidEmail):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱地址不合法").
			WithDetails(apierr.Detail{Message: "请输入形如 name@example.com 的地址", Location: "body.email"})
	case errors.Is(err, contact.ErrTooManySubscribers):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "订阅邮箱已达上限").
			WithHint("最多 100 个活跃订阅邮箱，请先停用不再接收的地址")
	default:
		if a.logger != nil {
			a.logger.Error("contact: "+action+" failed", "error", err)
		}
		return databaseError(err)
	}
}

// newContactSubmitLimiter builds the anonymous form budget: 20 requests per
// hour per IP with a burst of 20.
func newContactSubmitLimiter() *oidcRateLimiter {
	return &oidcRateLimiter{
		buckets: make(map[string]*rateBucket),
		limit:   rate.Every(time.Hour / contactSubmitPerHour),
		burst:   contactSubmitBurst,
		now:     time.Now,
	}
}
