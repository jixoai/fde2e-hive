// Read-only audit feed (GET /api/audit). Normal accounts see their own facts;
// admins may widen to the whole site with all=1. The read path never writes an
// audit fact (no self-amplification) and filters `meta` through a read-side
// allowlist so a mis-written credential can never be echoed back.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

const (
	auditDefaultPageSize = 20
	auditMaxPageSize     = 100
	auditMaxPage         = 100_000
)

type auditListInput struct {
	// Query parameters are strings so absent (default) and malformed/zero
	// values (400) stay distinguishable; huma rejects pointer query params.
	Page     string `query:"page" doc:"页码（1-100000）"`
	PageSize string `query:"pageSize" doc:"每页条数（1-100）"`
	Type     string `query:"type" doc:"事件类型前缀（小写字母/数字/点/下划线/连字符）"`
	Since    string `query:"since" doc:"起始时间（ISO 8601，含）"`
	Until    string `query:"until" doc:"结束时间（ISO 8601，含）"`
	All      string `query:"all" doc:"1/true＝全站（仅管理员）"`
}

type auditActorDTO struct {
	ID       string  `json:"id" doc:"操作者账号 id"`
	Username *string `json:"username" doc:"操作者用户名（账号删除后为 null）"`
}

// auditEventDTO is the console contract (apps/web/src/lib/api.ts `AuditEvent`).
// `meta` is already sanitized by the read-side allowlist.
type auditEventDTO struct {
	ID        string         `json:"id" doc:"事件 id（字符串，避免 JS 精度丢失）"`
	Type      string         `json:"type" doc:"原始事件类型"`
	Actor     *auditActorDTO `json:"actor" doc:"操作者（系统事件为 null）"`
	IP        *string        `json:"ip" doc:"来源 IP（无记录为 null）"`
	Result    string         `json:"result" enum:"ok,failed" doc:"结果：成功/失败"`
	Meta      map[string]any `json:"meta" doc:"脱敏后的结构化事实"`
	CreatedAt time.Time      `json:"createdAt" doc:"发生时间"`
}

type auditListResponse struct {
	Total int64           `json:"total" doc:"符合条件的总条数"`
	Items []auditEventDTO `json:"items" doc:"事件列表（时间倒序）"`
}

type auditListOutput struct {
	CacheControl string `header:"Cache-Control" doc:"审计读面禁止缓存"`
	Body         auditListResponse
}

// auditWhereSQL is shared by the count and the page query so `total` matches
// the filtered set exactly.
const auditWhereSQL = `
WHERE ($1::text IS NULL OR e.account_id = $1::text::uuid)
  AND ($2::text IS NULL OR starts_with(e.event_type, $2::text))
  AND ($3::timestamptz IS NULL OR e.created_at >= $3::timestamptz)
  AND ($4::timestamptz IS NULL OR e.created_at <= $4::timestamptz)`

// TODO(sqlc): CountAuditEventsRead — the sqlc read query is cursor-based and
// cannot produce the offset-page `total` the console requires.
const auditCountSQL = `SELECT count(*)::bigint FROM audit_events e` + auditWhereSQL

// TODO(sqlc): ListAuditEventsReadPage — offset pagination over the same filters.
const auditListSQL = `
SELECT
  e.id,
  (COALESCE(e.account_id::text, ''))::text AS account_id,
  e.event_type,
  e.meta,
  COALESCE(e.ip::text, '')::text AS ip,
  e.created_at,
  COALESCE(a.username, '')::text AS username,
  e.result
FROM audit_events e
LEFT JOIN accounts a ON a.id = e.account_id` + auditWhereSQL + `
ORDER BY e.created_at DESC, e.id DESC
LIMIT $5::int OFFSET $6::int`

func registerSecurityAudit(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-audit-list",
		Method:      http.MethodGet,
		Path:        "/api/audit",
		Summary:     "审计事件读面",
		Description: "登录态默认读本人事件；管理员 all=1 读全站。type 为前缀过滤，since/until 为 ISO 时间范围（含端点）。只读且 meta 读取侧白名单脱敏。",
		Tags:        []string{"security", "audit"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listAuditEvents)
}

func (a *api) listAuditEvents(ctx context.Context, in *auditListInput) (*auditListOutput, error) {
	all, allErr := parseAllFlag(in.All)
	if allErr != nil {
		return nil, allErr
	}
	accountID, _, scopeErr := resolveScope(ctx, all)
	if scopeErr != nil {
		return nil, scopeErr
	}
	if scopeErr := requireScope(ctx, "audit:read"); scopeErr != nil {
		return nil, scopeErr
	}
	if snap, ok := SessionFromContext(ctx); ok && snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "audit:read"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}

	page, pageErr := parseAuditInteger(in.Page, 1, 1, auditMaxPage, "page")
	if pageErr != nil {
		return nil, pageErr
	}
	pageSize, sizeErr := parseAuditInteger(in.PageSize, auditDefaultPageSize, 1, auditMaxPageSize, "pageSize")
	if sizeErr != nil {
		return nil, sizeErr
	}

	typePrefix := strings.TrimSpace(in.Type)
	var typeFilter *string
	if typePrefix != "" {
		if !auditTypePrefixPattern.MatchString(typePrefix) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：type 须为事件类型前缀（小写字母、数字、点、下划线或连字符）").
				WithDetails(apierr.Detail{Message: "示例：login / token / cli", Location: "query.type"})
		}
		typeFilter = &typePrefix
	}

	since, sinceOK := parseTimestampValue(in.Since)
	if in.Since != "" && !sinceOK {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：since 须为 ISO 8601 时间").
			WithDetails(apierr.Detail{Message: "示例：2026-01-01T00:00:00Z", Location: "query.since"})
	}
	until, untilOK := parseTimestampValue(in.Until)
	if in.Until != "" && !untilOK {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：until 须为 ISO 8601 时间").
			WithDetails(apierr.Detail{Message: "示例：2026-12-31T23:59:59Z", Location: "query.until"})
	}
	if !since.IsZero() && !until.IsZero() && since.After(until) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：since 不能晚于 until")
	}

	var accountFilter *string
	if !all {
		accountFilter = &accountID
	}
	var sinceFilter, untilFilter *time.Time
	if !since.IsZero() {
		sinceFilter = &since
	}
	if !until.IsZero() {
		untilFilter = &until
	}

	var total int64
	if countErr := a.pool.QueryRow(ctx, auditCountSQL, accountFilter, typeFilter, sinceFilter, untilFilter).Scan(&total); countErr != nil {
		return nil, internalError(a.logger, "count audit events", countErr)
	}

	offset := (page - 1) * pageSize
	rows, queryErr := a.pool.Query(ctx, auditListSQL, accountFilter, typeFilter, sinceFilter, untilFilter, pageSize, offset)
	if queryErr != nil {
		return nil, internalError(a.logger, "list audit events", queryErr)
	}
	defer rows.Close()

	items := make([]auditEventDTO, 0)
	for rows.Next() {
		var (
			id        int64
			accountID string
			eventType string
			meta      json.RawMessage
			ip        string
			createdAt pgtype.Timestamptz
			username  string
			result    string
		)
		if scanErr := rows.Scan(&id, &accountID, &eventType, &meta, &ip, &createdAt, &username, &result); scanErr != nil {
			return nil, internalError(a.logger, "scan audit event", scanErr)
		}
		if result == "" {
			result = "ok"
		}
		item := auditEventDTO{
			ID:        formatInt64(id),
			Type:      eventType,
			IP:        stringPtrOrNil(ip),
			Result:    result,
			Meta:      sanitizeAuditMeta(meta),
			CreatedAt: createdAt.Time,
		}
		if accountID != "" {
			item.Actor = &auditActorDTO{ID: accountID, Username: stringPtrOrNil(username)}
		}
		items = append(items, item)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate audit events", rowsErr)
	}

	return &auditListOutput{
		CacheControl: "no-store",
		Body:         auditListResponse{Total: total, Items: items},
	}, nil
}

// parseAuditInteger mirrors the Node parser: absent/empty means the fallback,
// anything else must be a positive integer inside [min, max] (400 otherwise).
func parseAuditInteger(raw string, fallback, min, max int, label string) (int, *apierr.Error) {
	if raw == "" {
		return fallback, nil
	}
	digitsOnly := true
	for _, r := range raw {
		if r < '0' || r > '9' {
			digitsOnly = false
			break
		}
	}
	value, err := strconv.Atoi(raw)
	if !digitsOnly || err != nil || value < min || value > max {
		return 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败："+label+" 须在 "+strconv.Itoa(min)+"-"+strconv.Itoa(max)+" 之间").
			WithDetails(apierr.Detail{Message: label + " 越界", Location: "query." + label})
	}
	return value, nil
}

// parseAllFlag accepts the same spellings as the Node console contract.
func parseAllFlag(raw string) (bool, *apierr.Error) {
	switch strings.TrimSpace(raw) {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：all 取值须为 1/0（或 true/false）").
			WithDetails(apierr.Detail{Message: "all=1 仅管理员可用", Location: "query.all"})
	}
}

// parseTimestampValue accepts the ISO shapes the console and CLI send. A
// date-only or zone-less value is interpreted as UTC. Invalid/empty input
// returns ok=false; callers distinguish "absent" from "invalid" themselves.
func parseTimestampValue(raw string) (time.Time, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

// auditMetaReadAllowlist is the second line of defence: even if a write path
// mistakenly stores credential material, the read path drops every key not
// listed here. Keep this equal to the Node allowlist (new fact keys must be
// registered deliberately).
var auditMetaReadAllowlist = map[string]bool{
	"reason": true, "scope": true, "method": true, "path": true,
	"requiredRole": true, "source": true, "failed": true, "auto": true,
	"count": true, "via": true, "availableAt": true,
	"tokenId": true, "tokenIds": true, "revokedApiTokens": true, "name": true,
	"scopes": true, "expiresAt": true,
	"clientId": true, "redirectUri": true, "revokedOidcTokens": true, "deviceName": true, "redirectHost": true,
	"decision": true,
	"username": true, "parentAccountId": true, "operatorId": true,
	"generated": true, "initialPasswordExpiresAt": true, "revokedSessions": true,
	"capability": true, "inviteId": true, "maxUses": true, "grants": true,
	"domainId": true, "fqdn": true, "ownerId": true, "serviceSlug": true,
	"targetKind": true, "target": true, "channelId": true, "slug": true,
	"sub": true, "subdomain": true, "ttlSeconds": true, "dailyUsed": true,
	"dailyLimit": true, "concurrentUsed": true, "concurrentLimit": true,
	"limit": true, "windowMs": true,
	"registrationMode": true, "initialPasswordTtlHours": true,
	"address": true, "ownerType": true, "mailboxId": true, "quotaBytes": true,
	// Webmail send facts.
	"emailId": true, "submissionId": true, "rcptTo": true, "attachmentCount": true,
	"sent": true, "result": true, "smtpReply": true,
	// Webmail machine-credential write facts. `credential`/`issuedVia` are not
	// secret material (token kind + issuance source), so the console can show
	// which credential shape performed the write.
	"credential": true, "issuedVia": true,
	// Model manager profile/device facts (no config, no credentials).
	"profileId": true, "sourceProfileId": true, "deviceId": true, "version": true, "profileVersion": true, "platform": true,
	// Account domains (hive-account-domains): realm/actor_kind, templates, app
	// state, org/member/seat/invite, customer/lead conversion, SSO.
	"realm": true, "actorKind": true, "actor_kind": true,
	"templateId": true, "templateName": true, "mode": true,
	"addedSlugs": true, "removedSlugs": true, "skippedSlugs": true, "totalSlugs": true,
	"slugs": true, "appKey": true, "fromState": true, "toState": true, "stopReport": true,
	"orgId": true, "memberCount": true, "ownerAccountId": true, "fromAccountId": true, "toAccountId": true,
	"fromRole": true, "role": true, "seatLimit": true, "invitationId": true, "requestId": true,
	"requestCount": true, "created": true, "createdVia": true,
	"redirectTo": true, "audience": true, "realmScope": true, "stage": true,
	"requesterAccountId": true, "createdByAdmin": true, "grantedCapabilities": true,
	"revokedAppAuthorizations": true, "deletedMembers": true, "deletedInvitations": true,
	"revokedOidcAccessTokens": true, "revokedOidcRefreshTokens": true, "subjectType": true, "subjectId": true,
	"revokedChatSessions": true, "deletedMemberTokens": true, "affectedAccounts": true,
	// Org invitation redemption + member token access revocation facts.
	"idempotent": true, "revokedTokenAccess": true,
	// Account domain target identifiers and non-secret facts actually written
	// by the hive-account-domains slices: account/member/access targets, the
	// affected member username, requester email count-free identifiers,
	// app-auth ids and token-api member/app gate facts. Credential material
	// (password/initialPassword/plaintext/secretToken) stays out deliberately.
	"accountId": true, "accountIds": true, "targetAccountId": true,
	"memberAccountId": true, "memberUsername": true, "accessId": true,
	"requesterEmail": true, "authorizationId": true, "oldRole": true,
	"maxDevices": true, "appVersion": true, "revokedMemberTokens": true,
	"revokedCount": true, "added": true, "removed": true, "skipped": true,
	"unchanged": true, "targetId": true, "targetType": true, "codeIds": true,
	"templateVersion": true, "scene": true,
	// Chat 积分充值事实（无凭据）：充值/支付订单 id、积分包、积分与金额。
	"rechargeOrderId": true, "payOrderId": true, "packId": true, "packsCount": true,
	"creditsCents": true, "priceCents": true, "balanceAfterCents": true, "keyId": true,
	"enabled": true, "payAppId": true,
	// 零存储积分转账事实（无凭据）：意图 id、类型、金额与备注长度。
	"intentId": true, "kind": true, "amountCents": true, "newFromCents": true, "newToCents": true, "memoLen": true,
	// 账号属性事实（无值）：属性 key 与 value 字节数（绝不记录 value/hash）。
	"attributeKey": true, "valueBytes": true, "deleted": true,
	// 商品货架事实（无凭据）：商品/分类/名称/排序/池计数。
	"productId": true, "productName": true, "category": true, "productCategory": true,
	"thumbnailUrl": true, "sortOrder": true, "qrPoolCount": true, "qrPoolAvailable": true,
	"payableCents": true, "requestedAmountCents": true, "status": true,
	// PAY 订单/应用事实（无凭据，读侧审计不再丢字）：订单/应用/商户单号/关闭原因。
	"appId": true, "orderId": true, "merchantOrderNo": true, "closeReason": true,
	// 账号头像上传事实（无凭据）：源图格式、源图尺寸与 256 档字节数。
	"sourceFormat": true, "width": true, "height": true, "bytes": true,
	// AI 员工挂靠与 URL 令牌登录事实（绝无令牌明文/哈希/前缀以外内容）：
	// attachmentId/agentAccountId/mentorAccountId 与 host/audience。
	"attachmentId": true, "agentAccountId": true, "mentorAccountId": true, "host": true,
	"tokenPrefix": true, "tokenStatus": true, "attachmentStatus": true,
	// tokenLogin marks a URL-token identity logout fact (non-secret boolean).
	"tokenLogin": true,

	// 应用中心登记事实（无凭据）：应用 key、图标哈希、尺寸与发布路径。
	"iconSha256": true, "masterSha256": true, "publishPath": true,
	"pixelWidth": true, "pixelHeight": true, "iconMasterSha256": true, "healed": true,

	// 测试夹具事实（无凭据）：run id、名称、账号/令牌/挂靠/邮箱计数、自动清理
	// 标志与 TTL、状态机状态与失败原因；绝不含密码或令牌明文/哈希。
	"runId": true, "fixtureRunId": true, "accountsDeleted": true,
	"mailboxesDeleted": true, "auditRowsRemoved": true, "attachments": true,
	"mailboxes": true, "tokens": true, "autoCleanup": true, "ttlMinutes": true,
	"accounts": true, "state": true, "error": true, "revoked": true,
	// 云资源（UCloud）生命周期事实（无凭据、无公网 IP）：provider/kind/region/
	// instanceId/action 与失败原因稳定码。
	"provider": true, "region": true, "instanceId": true, "action": true,
}

func sanitizeAuditMeta(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil || document == nil {
		return map[string]any{}
	}
	return filterAuditMeta(document, 0)
}

func filterAuditMeta(document map[string]any, depth int) map[string]any {
	if depth >= 8 {
		return map[string]any{}
	}
	out := make(map[string]any, len(document))
	for key, value := range document {
		if !auditMetaReadAllowlist[key] {
			continue
		}
		out[key] = filterAuditMetaValue(value, depth+1)
	}
	return out
}

func filterAuditMetaValue(value any, depth int) any {
	if value == nil || depth >= 8 {
		return nil
	}
	switch typed := value.(type) {
	case map[string]any:
		return filterAuditMeta(typed, depth)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = filterAuditMetaValue(item, depth+1)
		}
		return out
	default:
		return value
	}
}
