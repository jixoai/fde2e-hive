// Hive PAY（交易）控制面 API：应用、渠道、绑定/分配、订单、流水与对账、通知、系统任务。
//
// 权限模型（admin 直通）：
//   - 全局能力：pay:read（进入模块/列表）、pay:operate（写操作基础）、
//     pay:secrets（查看/轮换密钥明文）、pay:reconcile（人工认款/撤销）、
//     pay:admin（全局视图/系统任务/停用恢复渠道）；蕴含 pay:admin⇒pay:operate⇒pay:read，
//     pay:reconcile 需与 pay:operate 同持（或 admin）。
//   - 应用级分配：pay_app_assignments.role（read/operate/manage）；
//     owner 视作 manage。非 admin 的「入口能力」＝全局对应能力 或 分配派生的
//     pay.app:<appid>:<role>（/me 同步派生）；之后再过资源级角色检查。
//   - 路由自身的全局能力门对浏览器会话同样生效：pay:operate 路由需全局 pay:operate
//     或任一 operate+ 分配（只读 owner 的 myRole 投影为 read）；pay:read 路由需全局 pay:read
//     或任一分配；pay:secrets / pay:reconcile / pay:admin 为全局显式门（处理函数内判定并审计）。
//   - 密钥明文查看仅浏览器会话（机器凭据即使带 pay:secrets 也 403）；人工对账要求 pay:reconcile；
//     pay:admin 的自助 PAT 拒绝（仅浏览器管理员会话或 CLI 授权令牌）。
//   - 越权：非 owner 且无分配 → 404（不泄露存在性）；有分配但角色不足 → 403 并记失败审计。
package httpapi

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("pay", registerPay) }

// Capability and token-scope identifiers. They are the single spelling shared
// with migration 0040, security.go's whitelist and auth.go's /me derivation.
const (
	capPayRead      = "pay:read"
	capPayOperate   = "pay:operate"
	capPaySecrets   = "pay:secrets"
	capPayReconcile = "pay:reconcile"
	capPayAdmin     = "pay:admin"

	payScopeRead      = "pay:read"
	payScopeOperate   = "pay:operate"
	payScopeSecrets   = "pay:secrets"
	payScopeReconcile = "pay:reconcile"
	payScopeAdmin     = "pay:admin"
)

// payStore aliases the domain store type so server.go stays readable.
type payStore = pay.Store

// payAppRoles are the assignment roles (manage > operate > read).
var payAppRoleRank = map[string]int{pay.RoleRead: 1, pay.RoleOperate: 2, pay.RoleManage: 3}

// ---------------------------------------------------------------------------
// access control
// ---------------------------------------------------------------------------

type payAccess struct {
	snap  session.Snapshot
	admin bool
	held  map[string]bool
	// assignments caches app role resolution per app row id.
	assignments map[string]int // appID → rank (0 unknown)
}

func (acc payAccess) hasGlobal(slug string) bool {
	if acc.admin {
		return true
	}
	switch slug {
	case capPayRead:
		// pay:admin ⇒ pay:operate ⇒ pay:read; pay:reconcile is only effective
		// together with pay:operate (or pay:admin), so a paired reconcile reaches
		// this branch through the operate terms rather than on its own.
		return acc.held[capPayRead] || acc.held[capPayOperate] || acc.held[capPayAdmin]
	case capPayOperate:
		return acc.held[capPayOperate] || acc.held[capPayAdmin]
	case capPayReconcile:
		// pay:reconcile is explicit AND must be held together with pay:operate
		// (or pay:admin); pay:operate alone never grants reconciliation.
		return acc.held[capPayReconcile] && (acc.held[capPayOperate] || acc.held[capPayAdmin])
	case capPaySecrets:
		// pay:secrets is explicit, never implied.
		return acc.held[capPaySecrets]
	case capPayAdmin:
		return acc.held[capPayAdmin]
	}
	return acc.held[slug]
}

// canEnter reports whether the caller may enter the PAY module at all (any
// global pay capability or any app assignment). This is the "入口能力" gate.
func (acc payAccess) canEnter() bool {
	if acc.admin {
		return true
	}
	for _, slug := range []string{capPayRead, capPayOperate, capPaySecrets, capPayReconcile, capPayAdmin} {
		if acc.hasGlobal(slug) {
			return true
		}
	}
	return len(acc.assignments) > 0
}

func payForbidden(message, hint string) *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, message).
		WithHint(hint).WithAction("请联系管理员为你的账号开通交易能力或分配应用")
}

func payNotFound(what string) *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, what+"不存在")
}

// payAccessFor resolves the caller: session + token scope + effective
// capabilities + assignment summary. scope is the global pay:* scope a machine
// token must carry (browser sessions always pass requireScope because their
// authority is the capability model; requirePayEntry then enforces the route's
// global capability or a matching assignment scope).
func (a *api) payAccessFor(ctx context.Context, scope string) (payAccess, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return payAccess{}, apiErr
	}
	return a.payAccessForSnapshot(ctx, snap, scope)
}

// payAccessForSnapshot resolves the pay access for an explicit snapshot (the
// request snapshot, or a freshly re-read one for long-lived SSE streams).
func (a *api) payAccessForSnapshot(ctx context.Context, snap session.Snapshot, scope string) (payAccess, *apierr.Error) {
	if scope != "" && !snap.HasScope(scope) {
		return payAccess{}, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此令牌没有该操作的权限").
			WithHint("令牌作用域为 " + strings.Join(snap.TokenScopes, ", ")).
			WithAction("请新建包含 " + scope + " 的令牌")
	}
	acc := payAccess{snap: snap, admin: isAdmin(snap), assignments: map[string]int{}}
	if !acc.admin {
		held, capErr := a.effectiveCapabilities(ctx, snap)
		if capErr != nil {
			return payAccess{}, capErr
		}
		acc.held = held
		assignments, aerr := a.payAssignmentsFor(ctx, snap.AccountID)
		if aerr != nil {
			return payAccess{}, aerr
		}
		for _, item := range assignments {
			acc.assignments[item.AppID] = payAppRoleRank[item.Role]
		}
	}
	return acc, nil
}

func (a *api) payAssignmentsFor(ctx context.Context, accountID string) ([]pay.AccountAssignment, *apierr.Error) {
	if a.pay == nil {
		return nil, nil
	}
	items, err := a.pay.ListAccountAssignments(ctx, accountID)
	if err != nil {
		return nil, payMapError(a, "list account assignments", err)
	}
	return items, nil
}

// payActorFrom builds the domain audit identity from the request.
func payActorFrom(ctx context.Context, snap session.Snapshot) pay.Actor {
	meta := requestMetaFrom(ctx)
	id := snap.AccountID
	return pay.Actor{AccountID: &id, Name: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
}

// payMapError maps a pay domain error to the Hive apierr contract. Unknown
// errors become an internal error (logged, sanitized).
func payMapError(a *api, op string, err error) *apierr.Error {
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	var pe *pay.Error
	if errors.As(err, &pe) {
		return payErrorFromDomain(pe)
	}
	return internalError(a.logger, "pay: "+op, err)
}

// payErrorFromDomain converts a *pay.Error into the Hive contract, preserving
// the domain code and Retry-After for 429/503 responses.
func payErrorFromDomain(pe *pay.Error) *apierr.Error {
	status := pe.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	code := payAPIErrorCode(pe.Code)
	msg := strings.TrimSpace(pe.Message)
	if msg == "" {
		msg = http.StatusText(status)
	}
	e := apierr.New(status, code, msg)
	if pe.RetryAfter > 0 {
		e = e.WithDetailsObject(payRetryDetails{RetryAfterSeconds: pe.RetryAfterSeconds()})
	}
	return e
}

// payRetryDetails is the structured retry hint attached to pay apierr bodies
// (JSON `details.retryAfterSeconds`).
type payRetryDetails struct {
	RetryAfterSeconds int `json:"retryAfterSeconds"`
}

// payAPIErrorCode maps a domain code to the published apierr.Code.
func payAPIErrorCode(code string) apierr.Code {
	switch code {
	case pay.CodeNotConfigured:
		return apierr.CodePayNotConfigured
	case pay.CodeInvalid:
		return apierr.CodePayInvalid
	case pay.CodeNotFound:
		return apierr.CodePayNotFound
	case pay.CodeForbidden:
		return apierr.CodeForbidden
	case pay.CodeSecretForbidden:
		return apierr.CodePaySecretForbidden
	case pay.CodeIdempotencyConflict:
		return apierr.CodePayIdempotencyConflict
	case pay.CodeMerchantOrderNoConflict:
		return apierr.CodePayMerchantOrderConflict
	case pay.CodeChannelUnavailable:
		return apierr.CodePayChannelUnavailable
	case pay.CodeChannelKindUnimplemented:
		return apierr.CodePayChannelKindUnimplemented
	case pay.CodeSlotsExhausted:
		return apierr.CodePaySlotsExhausted
	case pay.CodeSitePaused:
		return apierr.CodePaySitePaused
	case pay.CodeWebhookDisabled:
		return apierr.CodePayWebhookDisabled
	case pay.CodeWebhookTargetInvalid:
		return apierr.CodePayWebhookTargetInvalid
	case pay.CodeReconcileConflict:
		return apierr.CodePayReconcileConflict
	case pay.CodeEventRevoked:
		return apierr.CodePayEventRevoked
	case pay.CodeDeliveryAlreadySucceeded:
		return apierr.CodePayDeliveryAlreadySucceeded
	case pay.CodeRateLimited:
		return apierr.CodePayRateLimited
	case pay.CodeConflict:
		return apierr.CodePayConflict
	case pay.CodeInternal:
		return apierr.CodePayInternal
	default:
		return apierr.CodePayInternal
	}
}

// withPayRetryAfter wraps a domain 429/503 error with the Retry-After huma
// header so clients and nginx retry intelligently.
func withPayRetryAfter(err error) error {
	var pe *pay.Error
	if errors.As(err, &pe) && pe.RetryAfter > 0 {
		return huma.ErrorWithHeaders(err, http.Header{"Retry-After": {strconv.Itoa(pe.RetryAfterSeconds())}})
	}
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		if details, ok := apiErr.Details.(payRetryDetails); ok && details.RetryAfterSeconds > 0 {
			return huma.ErrorWithHeaders(err, http.Header{"Retry-After": {strconv.Itoa(details.RetryAfterSeconds)}})
		}
	}
	return err
}

// ---------------------------------------------------------------------------
// resource-level checks
// ---------------------------------------------------------------------------

// scopeAllowed reports whether the caller may exercise the route's scope for
// browser sessions. The module entry gate (canEnter: any pay capability or
// assignment) is NOT enough: a route requiring pay:operate needs global
// pay:operate or an operate+ app assignment, and a route requiring pay:read
// needs global pay:read or any assignment (assignments derive pay.app:*).
// pay:secrets / pay:reconcile / pay:admin are global-only.
func (acc payAccess) scopeAllowed(scope string) bool {
	if acc.admin || acc.hasGlobal(scope) {
		return true
	}
	switch scope {
	case capPayRead:
		return len(acc.assignments) > 0
	case capPayOperate:
		for _, rank := range acc.assignments {
			if rank >= payAppRoleRank[pay.RoleOperate] {
				return true
			}
		}
		return false
	default:
		// pay:secrets / pay:reconcile / pay:admin are enforced (and audited)
		// inside the handlers that own those disclosures; they stay explicit.
		return true
	}
}

// requirePayEntry enforces the entry gate for non-admin callers: any global
// pay capability or assignment, plus the route's own scope (global capability
// or a matching app assignment). Returns the session + access.
func (a *api) requirePayEntry(ctx context.Context, scope string) (payAccess, *apierr.Error) {
	acc, apiErr := a.payAccessFor(ctx, scope)
	if apiErr != nil {
		return acc, apiErr
	}
	// 主仓 #27 应用状态×realm 门：internal 直通；external 按 applications.key='pay'
	// 的 public_on/beta/public_off 状态判定（停用后控制面同样不可用）。
	if gateErr := a.enforceAppGate(ctx, acc.snap, "pay"); gateErr != nil {
		return acc, gateErr
	}
	if !acc.admin && !acc.canEnter() {
		return acc, payForbidden("没有交易服务的访问权限", "账号未被授予任何 pay:* 能力，也没有被分配到交易应用")
	}
	if scope == capPayAdmin && acc.snap.Machine() && acc.snap.TokenIssuedVia != session.IssuedViaCLI {
		return acc, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "交易管理操作不支持自助 API 令牌").
			WithHint("自服务 API 令牌只能访问个人资源").
			WithAction("请使用浏览器会话，或经 `hive auth login` 授权的 CLI 令牌")
	}
	if scope != "" && !acc.scopeAllowed(scope) {
		return acc, payForbidden("此操作需要交易能力："+scope, "当前账号缺少 "+scope)
	}
	return acc, nil
}

// requirePayGlobal enforces a global capability (admin bypasses). Used by
// global lists (with pay:admin) and create/delete operations.
func (a *api) requirePayGlobal(ctx context.Context, scope, capability string) (payAccess, *apierr.Error) {
	acc, apiErr := a.requirePayEntry(ctx, scope)
	if apiErr != nil {
		return acc, apiErr
	}
	if !acc.hasGlobal(capability) {
		return acc, payForbidden("此操作需要交易能力："+capability, "当前账号缺少 "+capability)
	}
	return acc, nil
}

// requirePayAppRole resolves the caller's effective role on one app (owner =
// manage; assignment role). A caller with no relationship to the app gets 404
// (no existence oracle) unless they hold pay:admin / a global read-or-higher
// capability that grants global visibility? Per design, global capabilities
// still honor ownership: only pay:admin sees every app; global pay:read does
// NOT turn a non-owner into a reader of someone else's app. So:
//   - admin / pay:admin: full access (rank 3)
//   - owner / assignment: rank from role
//   - otherwise: 404
//
// When the caller HAS a relationship but rank < required: 403 (audited for writes).
func (a *api) requirePayAppRole(ctx context.Context, acc payAccess, appID string, requiredRole string) (int, *apierr.Error) {
	if acc.admin || acc.hasGlobal(capPayAdmin) {
		return payAppRoleRank[pay.RoleManage], nil
	}
	required := payAppRoleRank[requiredRole]
	if required == 0 {
		required = payAppRoleRank[pay.RoleRead]
	}
	if a.pay == nil {
		return 0, payNotFound("应用")
	}
	role, found, err := a.pay.AppRole(ctx, appID, acc.snap.AccountID)
	if err != nil {
		return 0, payMapError(a, "resolve app role", err)
	}
	if !found {
		return 0, payNotFound("应用")
	}
	rank := payAppRoleRank[role]
	if rank < required {
		if requiredRole != pay.RoleRead {
			a.recordPayFailureAudit(ctx, acc.snap, "pay.app.forbidden", "交易操作越权拒绝", "pay_app", appID, map[string]any{
				"appId": appID, "requiredRole": requiredRole, "actualRole": role, "reason": "insufficient_role",
			})
		}
		return 0, payForbidden("当前账号对该应用的角色不足（需要 "+requiredRole+"）", "当前角色为 "+role)
	}
	return rank, nil
}

func (a *api) requirePayChannelRole(ctx context.Context, acc payAccess, channelID string, requiredRole string) (pay.Channel, *apierr.Error) {
	if a.pay == nil {
		return pay.Channel{}, payNotFound("渠道")
	}
	ch, err := a.pay.GetChannel(ctx, channelID)
	if err != nil {
		if pay.IsCode(err, pay.CodeNotFound) {
			return pay.Channel{}, payNotFound("渠道")
		}
		return pay.Channel{}, payMapError(a, "get channel", err)
	}
	if acc.admin || acc.hasGlobal(capPayAdmin) {
		return ch, nil
	}
	if ch.OwnerAccountID == acc.snap.AccountID {
		return ch, nil
	}
	// Read-only access is also granted to accounts with an operate/manage role
	// on an app owned by the channel's owner: the channel list already exposes
	// those owner channels for binding, so the detail page must resolve too.
	// Mutations remain owner-only (global pay:operate + owner).
	if payAppRoleRank[requiredRole] <= payAppRoleRank[pay.RoleRead] && a.payAssignedToOwner(ctx, acc, ch.OwnerAccountID) {
		return ch, nil
	}
	return pay.Channel{}, payNotFound("渠道")
}

// payAssignedToOwner reports whether the caller holds an operate+ assignment
// on any app owned by ownerAccountID.
func (a *api) payAssignedToOwner(ctx context.Context, acc payAccess, ownerAccountID string) bool {
	if a.pay == nil || acc.admin || acc.hasGlobal(capPayAdmin) {
		return false
	}
	assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
	if aerr != nil {
		return false
	}
	for _, item := range assignments {
		if payAppRoleRank[item.Role] < payAppRoleRank[pay.RoleOperate] {
			continue
		}
		app, err := a.pay.GetApp(ctx, item.AppID)
		if err == nil && app.OwnerAccountID == ownerAccountID {
			return true
		}
	}
	return false
}

// payConfigured reports whether the PAY control-plane surface is configured.
// The pay routes stay registered on an unconfigured Hive (relying on the store
// built from the pool); when the store is nil they answer 503 pay_not_configured.
func payUnconfigured() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodePayNotConfigured, "交易服务尚未配置").
		WithHint("数据库未初始化 PAY 模型").WithAction("请先执行数据库迁移后重试")
}

// recordPayFailureAudit writes a failure audit row in its own transaction
// (best effort) so a rejected write still leaves a fact, without secret values.
func (a *api) recordPayFailureAudit(ctx context.Context, snap session.Snapshot, eventType, summary, targetKind, targetID string, meta map[string]any) {
	if a.pay == nil || a.queries == nil {
		return
	}
	meta2 := map[string]any{}
	for k, v := range meta {
		meta2[k] = v
	}
	meta2["failed"] = true
	accountID := snap.AccountID
	var target *string
	if targetID != "" {
		target = &targetID
	}
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &accountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		Summary:    summary,
		TargetKind: targetKind,
		TargetID:   target,
		Severity:   audit.SeverityWarning,
		IP:         requestMetaFrom(ctx).IP,
		UserAgent:  requestMetaFrom(ctx).UserAgent,
		Meta:       meta2,
	})
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerPay(humaAPI huma.API, a *api) {
	// App operations.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-apps-list", Method: http.MethodGet, Path: "/api/pay/apps",
		Summary: "列出交易应用", Description: "admin 或 pay:admin 可见全部；其他账号仅见 owner 或分配的应用。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payAppsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-apps-create", Method: http.MethodPost, Path: "/api/pay/apps",
		Summary: "创建交易应用", Description: "需要 pay:operate 或 pay:admin；写入 pay.app.created 审计；响应返回密钥明文（之后可在详情页按 pay:secrets 按需查看）。",
		Tags: []string{"pay"}, DefaultStatus: http.StatusCreated, Middlewares: noStore, Errors: []int{400, 401, 403, 422, 409, 500, 503},
	}, a.payAppCreate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-apps-get", Method: http.MethodGet, Path: "/api/pay/apps/{id}",
		Summary: "读取交易应用详情", Description: "owner/分配角色 read+，或 admin/pay:admin。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppGet)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-apps-update", Method: http.MethodPut, Path: "/api/pay/apps/{id}",
		Summary: "更新交易应用", Description: "需要该项 manage 角色（owner 视作 manage）；写入 pay.app.updated 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 422, 409, 500, 503},
	}, a.payAppUpdate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-apps-delete", Method: http.MethodDelete, Path: "/api/pay/apps/{id}",
		Summary: "停用交易应用", Description: "需要该项 manage 角色；软停用并写入 pay.app.deleted 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppDelete)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-secret-view", Method: http.MethodPost, Path: "/api/pay/apps/{id}/secrets/{kind}/view",
		Summary: "查看交易应用密钥明文（短时）", Description: "永远额外要求 pay:secrets；响应 Cache-Control: no-store；审计不含值；60 秒后前端清除。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppSecretView)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-secret-rotate", Method: http.MethodPost, Path: "/api/pay/apps/{id}/secrets/{kind}/rotate",
		Summary: "轮换交易应用密钥", Description: "需要该项 manage 角色 + pay:secrets；api 旧值立即失效，webhook 旧 key 宽限 24h。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppSecretRotate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-channels-list", Method: http.MethodGet, Path: "/api/pay/apps/{id}/channels",
		Summary: "列出应用渠道绑定", Description: "需要该项 read+ 角色。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppChannelsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-channels-put", Method: http.MethodPut, Path: "/api/pay/apps/{id}/channels",
		Summary: "替换应用渠道绑定", Description: "需要该项 manage 角色；提交完整绑定数组，未列出的绑定会被移除。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 422, 500, 503},
	}, a.payAppChannelsPut)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-assignments-list", Method: http.MethodGet, Path: "/api/pay/apps/{id}/assignments",
		Summary: "列出应用分配", Description: "需要该项 manage 角色。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payAppAssignmentsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-app-assignments-put", Method: http.MethodPut, Path: "/api/pay/apps/{id}/assignments",
		Summary: "替换应用分配", Description: "需要该项 manage 角色；提交完整分配数组，未列出的分配会被撤销。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 422, 500, 503},
	}, a.payAppAssignmentsPut)

	// Channel operations.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-list", Method: http.MethodGet, Path: "/api/pay/channels",
		Summary: "列出交易渠道", Description: "admin/pay:admin 见全部；其他账号见 owner 渠道及被分配 operate+ 应用的归属者渠道。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payChannelsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-create", Method: http.MethodPost, Path: "/api/pay/channels",
		Summary: "创建交易渠道", Description: "需要 pay:operate 或 pay:admin；alipay_merchant 首期返回 422 未实现。",
		Tags: []string{"pay"}, DefaultStatus: http.StatusCreated, Middlewares: noStore, Errors: []int{400, 401, 403, 422, 409, 500, 503},
	}, a.payChannelCreate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-get", Method: http.MethodGet, Path: "/api/pay/channels/{id}",
		Summary: "读取交易渠道详情", Description: "需要该渠道 owner、admin/pay:admin，或对归属者应用有 operate+ 分配（只读）；修改仅 owner 且需全局 pay:operate。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payChannelGet)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-update", Method: http.MethodPut, Path: "/api/pay/channels/{id}",
		Summary: "更新交易渠道", Description: "需要该渠道 owner 且全局 pay:operate，或 admin/pay:admin；写入 pay.channel.updated 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 422, 500, 503},
	}, a.payChannelUpdate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-delete", Method: http.MethodDelete, Path: "/api/pay/channels/{id}",
		Summary: "停用交易渠道", Description: "需要该渠道 owner 且全局 pay:operate，或 admin/pay:admin；软停用。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payChannelDelete)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-channels-check", Method: http.MethodPost, Path: "/api/pay/channels/{id}/check",
		Summary: "测试交易渠道连通性", Description: "需要该渠道 owner 且全局 pay:operate，或 admin/pay:admin；写 pay.channel.checked 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payChannelCheck)

	// Order operations.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-list", Method: http.MethodGet, Path: "/api/pay/orders",
		Summary: "列出交易订单", Description: "admin/pay:admin 见全部；其他账号限 owner/分配应用范围；支持 app/channel/status/limit/offset。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payOrdersList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-export", Method: http.MethodGet, Path: "/api/pay/orders/export",
		Summary: "导出交易订单 CSV", Description: "需要该项 read+ 角色；UTF-8 BOM，含来源/金额三栏。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payOrdersExport)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-get", Method: http.MethodGet, Path: "/api/pay/orders/{id}",
		Summary: "读取交易订单详情", Description: "需要订单所属应用的 read+ 角色。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payOrderGet)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-close", Method: http.MethodPost, Path: "/api/pay/orders/{id}/close",
		Summary: "关闭交易订单", Description: "需要订单所属应用的 operate+ 角色；CONFIRMED/DISPUTED 不可关单（409）。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 409, 500, 503},
	}, a.payOrderClose)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-reconcile", Method: http.MethodPost, Path: "/api/pay/orders/{id}/reconcile",
		Summary: "人工认款", Description: "需要 pay:reconcile 与该项 operate+ 角色；operationId 幂等，expectedVersion 乐观锁。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.payOrderReconcile)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-reverse", Method: http.MethodPost, Path: "/api/pay/orders/{id}/reverse",
		Summary: "撤销收款确认", Description: "需要 pay:reconcile 与该项 operate+ 角色；订单变为 DISPUTED 并生成新事件。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 409, 500, 503},
	}, a.payOrderReverse)

	// Ledger entries / events / reconciliation.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-entries-list", Method: http.MethodGet, Path: "/api/pay/entries",
		Summary: "列出渠道流水", Description: "admin/pay:admin 见全部；其他账号见 owner 渠道及被分配 operate+ 应用的归属者渠道流水。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payEntriesList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-events-list", Method: http.MethodGet, Path: "/api/pay/events",
		Summary: "列出交易事件", Description: "admin/pay:admin 见全部；其他账号限 owner/分配应用范围。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payEventsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-reconciliation-candidates", Method: http.MethodGet, Path: "/api/pay/reconciliation/candidates",
		Summary: "列出待人工认款的候选/冲突流水", Description: "需要 pay:reconcile；返回 state∈(candidate, unassigned, conflict) 的流水。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payReconciliationCandidates)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-reconciliation-exceptions", Method: http.MethodGet, Path: "/api/pay/reconciliation/exceptions",
		Summary: "列出对账异常流水", Description: "需要 pay:reconcile；返回 state=conflict 的流水。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payReconciliationExceptions)

	// Notifications.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-notifications-list", Method: http.MethodGet, Path: "/api/pay/notifications",
		Summary: "列出通知投递", Description: "admin/pay:admin 见全部；其他账号限 owner/分配应用；支持 app/event/status 筛选。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payNotificationsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-notifications-retry", Method: http.MethodPost, Path: "/api/pay/notifications/{id}/retry",
		Summary: "重试通知投递", Description: "需要该项 operate+ 角色；已撤销事件不可重试（409）。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 409, 500, 503},
	}, a.payNotificationRetry)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-notifications-resend", Method: http.MethodPost, Path: "/api/pay/notifications/{id}/resend",
		Summary: "补发通知", Description: "需要该项 operate+ 角色；仅未撤销事件，每事件每小时 ≤3 次。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 409, 429, 500, 503},
	}, a.payNotificationResend)

	// System.
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-system-status", Method: http.MethodGet, Path: "/api/pay/system/status",
		Summary: "交易系统状态", Description: "需要该项 read+ 角色；返回健康与汇总（应用/渠道/订单/通知计数）。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.paySystemStatus)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-jobs-create", Method: http.MethodPost, Path: "/api/pay/jobs",
		Summary: "请求手动查账任务", Description: "需要 pay:admin；kind=scan_channel，channelId 必填。",
		Tags: []string{"pay"}, DefaultStatus: http.StatusCreated, Middlewares: noStore, Errors: []int{400, 401, 403, 422, 500, 503},
	}, a.payJobCreate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-jobs-get", Method: http.MethodGet, Path: "/api/pay/jobs/{id}",
		Summary: "读取手动任务", Description: "需要 pay:admin。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payJobGet)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-audit-list", Method: http.MethodGet, Path: "/api/pay/audit",
		Summary: "交易审计事件", Description: "需要 pay:admin；过滤 pay.* 事件（复用既有审计视图口径）。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payAuditList)
	// hive-cli:ignore: SSE 是浏览器实时通道，CLI 无长期连接交互；交易数据变化改用 list/get 命令
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-events-stream", Method: http.MethodGet, Path: "/api/pay/events/stream",
		Summary: "交易变更事件流（SSE）", Description: "需要交易入口能力（pay:read 或应用分配）。pay_* 表变化后经 PG NOTIFY 推送 change 事件；前端据此失效交易查询缓存。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 500, 503},
	}, a.payEventsStream)
}

// ---------------------------------------------------------------------------
// helpers for DTO conservation
// ---------------------------------------------------------------------------

func payClock() time.Time { return time.Now().UTC() }

func payContextTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 15*time.Second)
}

func payParseLimit(raw string, def, max int) int {
	v := strings.TrimSpace(raw)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func payParseOffset(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func payUUIDPattern(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, c := range value {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// payCSVSafe neutralizes spreadsheet formulas before encoding. A cell whose
// first non-whitespace/non-control rune is = + - @ would be evaluated by
// Excel/Sheets; a leading apostrophe keeps it literal (same rule as
// internal/contact/csv.go csvSafe).
func payCSVSafe(raw string) string {
	trimmed := strings.TrimLeftFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	if trimmed == "" {
		return raw
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return "'" + raw
	}
	return raw
}

func payWriteCSV(rows [][]string) ([]byte, error) {
	var builder strings.Builder
	_, _ = builder.WriteString("\ufeff")
	w := csv.NewWriter(&builder)
	for _, row := range rows {
		safe := make([]string, len(row))
		for i, cell := range row {
			safe[i] = payCSVSafe(cell)
		}
		if err := w.Write(safe); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return []byte(builder.String()), nil
}
