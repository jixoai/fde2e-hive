// AI employee attachment (agent_attachments) + attachment tokens.
//
// An attachment delegates control of an AI employee account (owner of the API
// token) to another internal account (the mentor, human or agent):
//   - admin surface:   GET/POST/DELETE /api/admin/agent-attachments*, token ops
//   - mentor surface:  GET /api/agent-attachments + token ops + revoke
//
// The attachment relation is the ONLY authority the mentor has over the AI
// employee. Mutations require a browser session (token-login sessions are
// refused so a token cannot extend itself). Attachment tokens are real
// api_tokens rows owned by the AI employee (issued_via=attachment,
// attachment_id set), never listed or revoked through /api/tokens and never
// admitted to requireAdminConsole. All writes audit without token plaintext or
// hash.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("agent-attachments", registerAgentAttachments) }

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type agentAttachmentTokenDTO struct {
	ID          string     `json:"id" doc:"令牌 id"`
	Prefix      string     `json:"prefix" doc:"可辨识前缀（非凭据）"`
	Scopes      []string   `json:"scopes" doc:"令牌作用域（白名单子集）"`
	Status      string     `json:"status" enum:"active,revoked,expired" doc:"令牌状态"`
	StatusLabel string     `json:"statusLabel" doc:"令牌状态人话"`
	CreatedAt   time.Time  `json:"createdAt" doc:"创建时间"`
	ExpiresAt   *time.Time `json:"expiresAt" nullable:"true" doc:"过期时间（null＝不过期）"`
	LastUsedAt  *time.Time `json:"lastUsedAt" nullable:"true" doc:"最近使用时间"`
	RevokedAt   *time.Time `json:"revokedAt" nullable:"true" doc:"吊销时间"`
}

type agentAttachmentDTO struct {
	ID                   string                   `json:"id" doc:"挂靠 id"`
	AgentAccountID       string                   `json:"agentAccountId" doc:"被挂靠 AI 员工账号 id"`
	AgentUsername        string                   `json:"agentUsername" doc:"被挂靠 AI 员工用户名"`
	AgentDisplayName     string                   `json:"agentDisplayName" doc:"被挂靠 AI 员工显示名"`
	MentorAccountID      string                   `json:"mentorAccountId" doc:"受托方账号 id"`
	MentorUsername       string                   `json:"mentorUsername" doc:"受托方用户名"`
	MentorDisplayName    string                   `json:"mentorDisplayName" doc:"受托方显示名"`
	MentorActorKind      string                   `json:"mentorActorKind" enum:"human,agent" doc:"受托方主体类型"`
	MentorActorKindLabel string                   `json:"mentorActorKindLabel" doc:"受托方主体类型人话"`
	ExpiresAt            *time.Time               `json:"expiresAt" nullable:"true" doc:"挂靠到期时间（null＝不过期）"`
	RevokedAt            *time.Time               `json:"revokedAt" nullable:"true" doc:"撤销时间"`
	CreatedAt            time.Time                `json:"createdAt" doc:"挂靠创建时间"`
	Status               string                   `json:"status" enum:"active,revoked,expired" doc:"挂靠状态"`
	StatusLabel          string                   `json:"statusLabel" doc:"挂靠状态人话"`
	Token                *agentAttachmentTokenDTO `json:"token,omitempty" doc:"挂靠令牌元数据（未生成时不出现；永不含明文/哈希）"`
}

func attachmentStatusLabel(status string) string {
	switch status {
	case "active":
		return "已挂靠"
	case "revoked":
		return "已撤销"
	case "expired":
		return "已过期"
	default:
		return status
	}
}

func attachmentTokenStatusLabel(status string) string {
	switch status {
	case "active":
		return "有效"
	case "revoked":
		return "已吊销"
	case "expired":
		return "已过期"
	default:
		return status
	}
}

func agentAttachmentDTOFromRow(row sqlcgen.ListAgentAttachmentsRow) agentAttachmentDTO {
	dto := agentAttachmentDTO{
		ID:                   row.ID,
		AgentAccountID:       row.AgentAccountID,
		AgentUsername:        row.AgentUsername,
		AgentDisplayName:     row.AgentDisplayName,
		MentorAccountID:      row.MentorAccountID,
		MentorUsername:       row.MentorUsername,
		MentorDisplayName:    row.MentorDisplayName,
		MentorActorKind:      row.MentorActorKind,
		MentorActorKindLabel: humanize.ActorKindLabel(row.MentorActorKind),
		ExpiresAt:            timePtr(row.ExpiresAt),
		RevokedAt:            timePtr(row.RevokedAt),
		CreatedAt:            row.CreatedAt.Time,
		Status:               row.DerivedStatus,
		StatusLabel:          attachmentStatusLabel(row.DerivedStatus),
	}
	if row.TokenID != "" {
		status := row.TokenStatus
		dto.Token = &agentAttachmentTokenDTO{
			ID:          row.TokenID,
			Prefix:      row.TokenPrefix,
			Scopes:      nonNilStrings(row.TokenScopes),
			Status:      status,
			StatusLabel: attachmentTokenStatusLabel(status),
			CreatedAt:   row.TokenCreatedAt.Time,
			ExpiresAt:   timePtr(row.TokenExpiresAt),
			LastUsedAt:  timePtr(row.TokenLastUsedAt),
			RevokedAt:   timePtr(row.TokenRevokedAt),
		}
	}
	return dto
}

func agentAttachmentDTOFromAccountRows(att sqlcgen.CreateAgentAttachmentRow, agent, mentor sqlcgen.GetAccountByIDRow, expiresAt *time.Time) agentAttachmentDTO {
	var expiry *time.Time
	if expiresAt != nil {
		v := expiresAt.UTC()
		expiry = &v
	}
	return agentAttachmentDTO{
		ID:                   att.ID,
		AgentAccountID:       agent.ID,
		AgentUsername:        agent.Username,
		AgentDisplayName:     agent.DisplayName,
		MentorAccountID:      mentor.ID,
		MentorUsername:       mentor.Username,
		MentorDisplayName:    mentor.DisplayName,
		MentorActorKind:      mentor.ActorKind,
		MentorActorKindLabel: humanize.ActorKindLabel(mentor.ActorKind),
		ExpiresAt:            expiry,
		CreatedAt:            att.CreatedAt.Time,
		Status:               "active",
		StatusLabel:          attachmentStatusLabel("active"),
	}
}

func attachmentTokenDTOFromRow(row sqlcgen.CreateAttachmentTokenRow) agentAttachmentTokenDTO {
	status := "active"
	now := time.Now()
	if row.RevokedAt.Valid {
		status = "revoked"
	} else if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(now) {
		status = "expired"
	}
	return agentAttachmentTokenDTO{
		ID:          row.ID,
		Prefix:      row.Prefix,
		Scopes:      nonNilStrings(row.Scopes),
		Status:      status,
		StatusLabel: attachmentTokenStatusLabel(status),
		CreatedAt:   row.CreatedAt.Time,
		ExpiresAt:   timePtr(row.ExpiresAt),
		LastUsedAt:  timePtr(row.LastUsedAt),
		RevokedAt:   timePtr(row.RevokedAt),
	}
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type adminAgentAttachmentsListInput struct {
	Page            int    `query:"page" default:"1" doc:"页码"`
	PageSize        int    `query:"pageSize" default:"20" doc:"每页条数"`
	AgentAccountID  string `query:"agentAccountId" doc:"按被挂靠 AI 员工过滤"`
	MentorAccountID string `query:"mentorAccountId" doc:"按受托方过滤"`
}

type agentAttachmentsListResponse struct {
	Total    int                  `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"pageSize"`
	Items    []agentAttachmentDTO `json:"items"`
}

type agentAttachmentsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentAttachmentsListResponse
}

type selfAgentAttachmentsListInput struct {
	Page     int `query:"page" default:"1" doc:"页码"`
	PageSize int `query:"pageSize" default:"20" doc:"每页条数"`
}

type agentAttachmentCreateInput struct {
	Body struct {
		AgentAccountID  string     `json:"agentAccountId" doc:"被挂靠 AI 员工账号 id"`
		MentorAccountID string     `json:"mentorAccountId" doc:"受托方账号 id（internal human 或 agent）"`
		ExpiresAt       *time.Time `json:"expiresAt,omitempty" doc:"可选到期时间（RFC3339；过去时间拒绝）"`
	}
}

type agentAttachmentOutput struct {
	Status       int    `status:"201"`
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Attachment agentAttachmentDTO `json:"attachment"`
	}
}

type agentAttachmentIDInput struct {
	ID string `path:"id" doc:"挂靠 id"`
}

type agentAttachmentRevokeResponse struct {
	OK      bool `json:"ok"`
	Revoked bool `json:"revoked" doc:"true＝本次撤销生效；false＝此前已撤销"`
}

type agentAttachmentRevokeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentAttachmentRevokeResponse
}

type agentAttachmentTokenIssueInput struct {
	ID   string `path:"id" doc:"挂靠 id"`
	Body struct {
		Scopes        []string `json:"scopes,omitempty" doc:"作用域白名单子集（缺省＝AI 员工当前能力内全部可用 scope）"`
		ExpiresInDays *int     `json:"expiresInDays,omitempty" doc:"有效天数（1-90，默认 30；不晚于挂靠到期）"`
	}
}

type agentAttachmentTokenIssueResponse struct {
	Token      string             `json:"token" doc:"一次性明文令牌（仅此一次回显，请立即保存或生成快速登录链接）"`
	Attachment agentAttachmentDTO `json:"attachment" doc:"更新后的挂靠与令牌元数据"`
}

type agentAttachmentTokenIssueOutput struct {
	Status       int    `status:"201"`
	CacheControl string `header:"Cache-Control"`
	Body         agentAttachmentTokenIssueResponse
}

type agentAttachmentTokenRotateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentAttachmentTokenIssueResponse
}

type agentAttachmentTokenRevokeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentAttachmentRevokeResponse
}

// ---------------------------------------------------------------------------
// Registration
// ---------------------------------------------------------------------------

func registerAgentAttachments(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachments-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/agent-attachments",
		Summary:     "列出 AI 员工挂靠关系与令牌元数据",
		Description: "管理员挂靠管理面：返回挂靠关系（按 agent/mentor 过滤、分页）及最近一枚挂靠令牌元数据（前缀/作用域/到期/最近使用，不含明文或哈希）。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.adminListAgentAttachments)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachment-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/agent-attachments",
		Summary:     "创建 AI 员工挂靠关系",
		Description: "仅 internal human admin：agentAccountId 必须为 internal active actor_kind=agent 账号，mentorAccountId 必须为 internal active 账号（human 或 agent），非同一账号且同一对无 active 关系（重复 409）。与 agent.attachment.create 审计同事务。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 422, 500, 503},
	}, a.adminCreateAgentAttachment)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachment-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/admin/agent-attachments/{id}",
		Summary:     "撤销 AI 员工挂靠（并吊销关联令牌）",
		Description: "admin 或该关系受托方（浏览器会话）：事务内吊销该挂靠的全部未吊销令牌并置 revoked_at，写 agent.attachment.revoke 审计；对未授权目标统一 404。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminRevokeAgentAttachment)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachment-token-issue",
		Method:      http.MethodPost,
		Path:        "/api/admin/agent-attachments/{id}/token",
		Summary:     "为挂靠签发 AI 员工访问令牌（一次性明文）",
		Description: "admin 或该关系受托方（浏览器会话）：为 AI 员工创建 issued_via=attachment、attachment_id 指向挂靠的 api_tokens；作用域须为白名单子集且不超出 AI 员工当前有效能力（越界 400 E_VALIDATION）；同一挂靠已有有效令牌返回 409（请轮换）。明文仅本响应出现一次，写 agent.attachment.token.issue 审计。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.adminIssueAttachmentToken)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachment-token-rotate",
		Method:      http.MethodPost,
		Path:        "/api/admin/agent-attachments/{id}/token/rotate",
		Summary:     "轮换挂靠访问令牌（旧令牌立即失效）",
		Description: "admin 或该关系受托方（浏览器会话）：同事务吊销旧挂靠令牌并签发新令牌（一次性明文）；旧令牌及其令牌会话立即 401；写 agent.attachment.token.rotate 审计。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.adminRotateAttachmentToken)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-agent-attachment-token-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/admin/agent-attachments/{id}/token",
		Summary:     "吊销挂靠访问令牌",
		Description: "admin 或该关系受托方（浏览器会话）：吊销该挂靠的未吊销令牌，令牌会话立即失效；写 agent.attachment.token.revoke 审计。",
		Tags:        []string{"admin", "agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminRevokeAttachmentToken)

	// hive-cli:ignore: 受托人自助挂靠列表只读本人挂靠关系（数据由服务端按 mentor 过滤），CLI 应使用管理员挂靠命令或 bearer 令牌直接调用产品 API
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-attachments-self-list",
		Method:      http.MethodGet,
		Path:        "/api/agent-attachments",
		Summary:     "列出我受托的 AI 员工挂靠（受托人自助）",
		Description: "返回当前账号作为受托方的有效（未撤销且未过期）挂靠关系及其令牌元数据（只含前缀/作用域/到期/最近使用，不含明文）；双受众（accounts 或 hive），浏览器会话或带 tokens:read 的令牌会话均可；令牌会话按令牌 scopes 封顶。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.selfListAgentAttachments)

	// hive-cli:ignore: 受托人自助签发挂靠令牌依赖浏览器会话并一次性回显明文令牌，CLI 机器凭据不得代持或打印 AI 员工明文令牌
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-attachments-self-token-issue",
		Method:      http.MethodPost,
		Path:        "/api/agent-attachments/{id}/token",
		Summary:     "为挂靠的 AI 员工签发访问令牌（受托人自助）",
		Description: "仅受托方浏览器会话（令牌会话与机器凭据 403，防令牌续命）：为直接挂靠的有效 AI 员工签发 issued_via=attachment 的令牌（一次性明文）；作用域须为白名单子集且不超出 AI 员工当前能力；已有有效令牌 409；未挂靠目标统一 404。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.selfIssueAttachmentToken)

	// hive-cli:ignore: 受托人自助轮换挂靠令牌依赖浏览器会话并一次性回显明文令牌，CLI 机器凭据不得代持或打印 AI 员工明文令牌
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-attachments-self-token-rotate",
		Method:      http.MethodPost,
		Path:        "/api/agent-attachments/{id}/token/rotate",
		Summary:     "轮换挂靠访问令牌（受托人自助）",
		Description: "仅受托方浏览器会话（令牌会话与机器凭据 403）：同事务吊销旧令牌并签发新令牌（一次性明文）；旧令牌及其令牌会话立即 401；未挂靠目标统一 404。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.selfRotateAttachmentToken)

	// hive-cli:ignore: 受托人自助吊销挂靠令牌依赖受托方浏览器会话（防令牌会话自我续命/撤销他人控制），CLI 应使用管理员挂靠命令
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-attachments-self-token-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/agent-attachments/{id}/token",
		Summary:     "吊销挂靠访问令牌（受托人自助）",
		Description: "仅受托方浏览器会话（令牌会话与机器凭据 403）：吊销该挂靠的未吊销令牌；令牌会话立即失效；未挂靠目标统一 404。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.selfRevokeAttachmentToken)

	// hive-cli:ignore: 受托人自助放弃挂靠依赖受托方浏览器会话（撤销挂靠会吊销令牌并终止其会话），CLI 应使用管理员挂靠命令
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-attachments-self-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/agent-attachments/{id}",
		Summary:     "放弃挂靠（受托人自助撤销）",
		Description: "仅受托方浏览器会话（令牌会话与机器凭据 403）：撤销该关系并吊销关联令牌，写 agent.attachment.revoke 审计；未挂靠目标统一 404。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.selfRevokeAgentAttachment)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// isAgentAttachmentAdminPath reports whether path belongs to the admin agent
// attachment surface (admin-or-mentor for token ops; admin only for list/create).
func isAgentAttachmentAdminPath(path string) bool {
	return path == "/api/admin/agent-attachments" || strings.HasPrefix(path, "/api/admin/agent-attachments/")
}

// attachmentAdminBypass allows browser sessions of internal accounts through the
// /api/admin/* audience/role gate (hive audience only) so the handler can
// enforce admin-or-mentor per operation. Scoped credentials (machine tokens /
// token-login sessions) keep the ordinary admin console rules.
func attachmentAdminBypass(snap session.Snapshot) bool {
	if snap.Scoped() {
		return false
	}
	return snap.Account.Realm == "internal"
}

// scopeRequiredCapability maps a token scope to the AI employee capability that
// must be currently held for an attachment token to declare it. "" means the
// scope is not tied to a module capability.
func scopeRequiredCapability(scope string) string {
	switch scope {
	case "account:read":
		return ""
	case mailScopeRead, mailScopeWrite, mailScopeSend, mailScopeAdmin:
		return "mail.basic"
	case "turn:read":
		return capWebrtcRead
	default:
		// dive:* models:* tokenapi:* audit:read sms:* domains:* pay:* tunnels:*
		// tokens:* share the capability slug vocabulary with the scope name.
		return scope
	}
}

func (a *api) attachmentCapabilities(ctx context.Context, accountID string) (map[string]bool, *apierr.Error) {
	rows, err := a.queries.ListEffectiveCapabilities(ctx, accountID)
	if err != nil {
		return nil, internalError(a.logger, "list AI employee capabilities", err)
	}
	held := make(map[string]bool, len(rows))
	for _, row := range rows {
		held[row.Slug] = true
	}
	return held, nil
}

// resolveAttachmentScopes validates requested scopes against the whitelist and
// the AI employee's CURRENT capabilities (capability intersection ceiling).
// attachmentScopeForbidden reports whether a scope must never be granted to an
// attachment token regardless of the AI employee's own capabilities: token
// management scopes (tokens:read/tokens:write) are excluded so an attachment
// token can never enumerate or mint credentials (and a token-login session
// built from it inherits the same ceiling).
func attachmentScopeForbidden(scope string) bool {
	return scope == "tokens:read" || scope == "tokens:write"
}

// resolveAttachmentScopes validates requested scopes against the whitelist and
// the AI employee's CURRENT capabilities (capability intersection ceiling).
// tokens:read/tokens:write are always excluded from attachment tokens.
func (a *api) resolveAttachmentScopes(ctx context.Context, agentID string, requested []string) ([]string, *apierr.Error) {
	held, capErr := a.attachmentCapabilities(ctx, agentID)
	if capErr != nil {
		return nil, capErr
	}
	if len(requested) == 0 {
		out := make([]string, 0, len(tokenScopeOrder))
		for _, scope := range tokenScopeOrder {
			if attachmentScopeForbidden(scope) {
				continue
			}
			req := scopeRequiredCapability(scope)
			if req == "" || moduleCapabilitySatisfied(held, req) {
				out = append(out, scope)
			}
		}
		if len(out) == 0 {
			out = []string{"account:read"}
		}
		return out, nil
	}
	picked, scopeErr := pickTokenScopes(requested)
	if scopeErr != nil {
		return nil, scopeErr
	}
	for _, scope := range picked {
		if attachmentScopeForbidden(scope) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：挂靠令牌不能声明 scope "+scope).
				WithDetails(apierr.Detail{Message: "tokens:read / tokens:write 不允许授予挂靠令牌", Location: "body.scopes"})
		}
		req := scopeRequiredCapability(scope)
		if req == "" || moduleCapabilitySatisfied(held, req) {
			continue
		}
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：AI 员工缺少对应能力，不能声明 scope "+scope).
			WithDetails(apierr.Detail{Message: "该 scope 需要 AI 员工当前持有 " + req + " 能力", Location: "body.scopes"})
	}
	return picked, nil
}

// auditAttachmentFailure writes a failed attachment audit fact (best effort,
// outside any rolled-back transaction).
func (a *api) auditAttachmentFailure(ctx context.Context, snap session.Snapshot, eventType, reason string, meta map[string]any) {
	if a.queries == nil {
		return
	}
	fields := map[string]any{"reason": reason}
	for k, v := range meta {
		fields[k] = v
	}
	reqMeta := requestMetaFrom(ctx)
	accountID := snap.AccountID
	actor := snap.Account.Username
	if actor == "" {
		actor = accountID
	}
	ev := audit.Event{
		ActorName: actor, EventType: eventType, Summary: audit.Summary(eventType, reason),
		Severity: audit.SeverityWarning, IP: reqMeta.IP, UserAgent: reqMeta.UserAgent,
		Result: audit.ResultFailed, Meta: fields,
	}
	if accountID != "" {
		ev.AccountID = &accountID
	}
	_ = audit.Insert(ctx, a.queries, ev)
}

func attachmentNotFound() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "挂靠关系不存在或已失效").
		WithHint("可能已被撤销、已过期，或不属于当前受托方")
}

func attachmentBrowserOnly() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "挂靠管理仅支持浏览器登录会话").
		WithHint("令牌登录会话与 API 令牌不能管理挂靠（防止续命或越权）")
}

func attachmentAdminOnly() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
		WithHint("仅内部管理员可管理 AI 员工挂靠")
}

func (a *api) attachmentIsAdmin(snap session.Snapshot) bool {
	return isInternalAdminSnapshot(snap)
}

// attachmentMutationPrincipal validates a mutation caller. allowBrowserMentor
// lets a non-admin mentor proceed (handler checks mentor_account_id). Admin CLI
// tokens (issued_via=cli) keep requireAdminConsole semantics; token-login
// sessions and non-cli machine tokens are refused.
func (a *api) attachmentMutationPrincipal(ctx context.Context, snap session.Snapshot, allowBrowserMentor bool) *apierr.Error {
	if snap.TokenSession() {
		return attachmentBrowserOnly()
	}
	if snap.Machine() {
		if snap.TokenIssuedVia != session.IssuedViaCLI || !a.attachmentIsAdmin(snap) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "挂靠管理不支持该 API 令牌").
				WithHint("仅管理员 CLI 令牌或浏览器会话可以管理挂靠")
		}
		return nil
	}
	if snap.Account.Realm != "internal" {
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放")
	}
	if allowBrowserMentor || a.attachmentIsAdmin(snap) {
		return nil
	}
	return attachmentAdminOnly()
}

// findAttachmentForCaller loads and authorizes one attachment row FOR UPDATE
// inside the caller's tx. admin=true allows any internal admin (handler must
// have verified admin-ness); otherwise only the mentor_account_id matches.
// Unauthorized and missing targets both return the uniform 404.
func (a *api) findAttachmentForCaller(ctx context.Context, q *sqlcgen.Queries, id, callerAccountID string, isAdmin bool) (sqlcgen.GetAgentAttachmentForUpdateRow, *apierr.Error) {
	var row sqlcgen.GetAgentAttachmentForUpdateRow
	if !uuidPattern.MatchString(id) {
		return row, attachmentNotFound()
	}
	loaded, err := q.GetAgentAttachmentForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, attachmentNotFound()
	}
	if err != nil {
		return row, internalError(a.logger, "load agent attachment", err)
	}
	if !isAdmin && loaded.MentorAccountID != callerAccountID {
		return row, attachmentNotFound()
	}
	return loaded, nil
}

func attachmentActive(row sqlcgen.GetAgentAttachmentForUpdateRow, now time.Time) bool {
	if row.RevokedAt.Valid {
		return false
	}
	if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(now) {
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Admin handlers
// ---------------------------------------------------------------------------

func (a *api) adminListAgentAttachments(ctx context.Context, in *adminAgentAttachmentsListInput) (*agentAttachmentsListOutput, error) {
	adminSnap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isInternalAdminSnapshot(adminSnap) {
		return nil, attachmentAdminOnly()
	}
	return a.listAgentAttachments(ctx, in.Page, in.PageSize, in.AgentAccountID, in.MentorAccountID, false)
}

func (a *api) listAgentAttachments(ctx context.Context, page, pageSize int, agentID, mentorID string, activeOnly bool) (*agentAttachmentsListOutput, error) {
	if agentID != "" && !uuidPattern.MatchString(agentID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：agentAccountId 不合法").
			WithDetails(apierr.Detail{Message: "agentAccountId 须为 UUID", Location: "query.agentAccountId"})
	}
	if mentorID != "" && !uuidPattern.MatchString(mentorID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：mentorAccountId 不合法").
			WithDetails(apierr.Detail{Message: "mentorAccountId 须为 UUID", Location: "query.mentorAccountId"})
	}
	p, size, _ := normalizePage(page, pageSize)
	var agentFilter, mentorFilter *string
	if agentID != "" {
		agentFilter = &agentID
	}
	if mentorID != "" {
		mentorFilter = &mentorID
	}
	rows, err := a.queries.ListAgentAttachments(ctx, sqlcgen.ListAgentAttachmentsParams{
		AgentAccountID:  agentFilter,
		MentorAccountID: mentorFilter,
		ActiveOnly:      activeOnly,
		PageSize:        int32(size),
		Page:            int32(p),
	})
	if err != nil {
		return nil, internalError(a.logger, "list agent attachments", err)
	}
	total, err := a.queries.CountAgentAttachments(ctx, sqlcgen.CountAgentAttachmentsParams{
		AgentAccountID:  agentFilter,
		MentorAccountID: mentorFilter,
		ActiveOnly:      activeOnly,
	})
	if err != nil {
		return nil, internalError(a.logger, "count agent attachments", err)
	}
	items := make([]agentAttachmentDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, agentAttachmentDTOFromRow(row))
	}
	return &agentAttachmentsListOutput{
		CacheControl: "no-store",
		Body:         agentAttachmentsListResponse{Total: int(total), Page: p, PageSize: size, Items: items},
	}, nil
}

func (a *api) adminCreateAgentAttachment(ctx context.Context, in *agentAttachmentCreateInput) (*agentAttachmentOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, false); err != nil {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "not_admin", map[string]any{})
		return nil, err
	}
	if !isInternalAdminSnapshot(snap) {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "not_admin", map[string]any{})
		return nil, attachmentAdminOnly()
	}
	agentID := strings.TrimSpace(in.Body.AgentAccountID)
	mentorID := strings.TrimSpace(in.Body.MentorAccountID)
	meta := map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}
	if !uuidPattern.MatchString(agentID) || !uuidPattern.MatchString(mentorID) {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "malformed", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：账号 id 不合法").
			WithDetails(apierr.Detail{Message: "agentAccountId 与 mentorAccountId 须为 UUID", Location: "body"})
	}
	if agentID == mentorID {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "self_attachment", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "不能把 AI 员工挂靠给它自己").
			WithDetails(apierr.Detail{Message: "agentAccountId 与 mentorAccountId 不能相同", Location: "body.mentorAccountId"})
	}
	var expiresAt *time.Time
	if in.Body.ExpiresAt != nil {
		t := in.Body.ExpiresAt.UTC()
		if !t.After(time.Now()) {
			a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "invalid_expiry", meta)
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "到期时间必须在将来").
				WithDetails(apierr.Detail{Message: "expiresAt 须晚于当前时间", Location: "body.expiresAt"})
		}
		expiresAt = &t
		meta["expiresAt"] = t
	}

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin agent attachment create", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	agent, loadAgentErr := qtx.GetAccountByID(ctx, agentID)
	if errors.Is(loadAgentErr, pgx.ErrNoRows) {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "agent_not_found", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "被挂靠账号不存在或不是可挂靠的 AI 员工").
			WithDetails(apierr.Detail{Message: "agentAccountId 必须对应 internal active 的 AI 员工账号", Location: "body.agentAccountId"})
	}
	if loadAgentErr != nil {
		return nil, internalError(a.logger, "load agent account", loadAgentErr)
	}
	if agent.Realm != "internal" || agent.ActorKind != "agent" || agent.Status != "active" {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "invalid_agent", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "被挂靠账号必须是启用中的内部 AI 员工").
			WithDetails(apierr.Detail{Message: "agentAccountId 必须为 internal、actor_kind=agent、status=active", Location: "body.agentAccountId"})
	}
	mentor, loadMentorErr := qtx.GetAccountByID(ctx, mentorID)
	if errors.Is(loadMentorErr, pgx.ErrNoRows) {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "mentor_not_found", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "受托方账号不存在或不可作为受托方").
			WithDetails(apierr.Detail{Message: "mentorAccountId 必须对应 internal active 账号", Location: "body.mentorAccountId"})
	}
	if loadMentorErr != nil {
		return nil, internalError(a.logger, "load mentor account", loadMentorErr)
	}
	if mentor.Realm != "internal" || mentor.Status != "active" {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "invalid_mentor", meta)
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "受托方必须是启用中的内部账号（human 或 AI 员工）").
			WithDetails(apierr.Detail{Message: "mentorAccountId 必须为 internal、status=active", Location: "body.mentorAccountId"})
	}

	var expiresParam pgtype.Timestamptz
	if expiresAt != nil {
		expiresParam = pgtype.Timestamptz{Time: *expiresAt, Valid: true}
	}
	createdBy := snap.AccountID
	created, createErr := qtx.CreateAgentAttachment(ctx, sqlcgen.CreateAgentAttachmentParams{
		AgentAccountID:  agentID,
		MentorAccountID: mentorID,
		ExpiresAt:       expiresParam,
		CreatedBy:       &createdBy,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			a.auditAttachmentFailure(ctx, snap, "agent.attachment.create", "duplicate", meta)
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该 AI 员工已挂靠给此受托方").
				WithHint("同一对 AI 员工与受托方只能有一条有效挂靠")
		}
		return nil, internalError(a.logger, "create agent attachment", createErr)
	}
	auditMeta := map[string]any{
		"attachmentId":    created.ID,
		"agentAccountId":  agentID,
		"mentorAccountId": mentorID,
	}
	if expiresAt != nil {
		auditMeta["expiresAt"] = *expiresAt
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "agent.attachment.create",
		Summary:    audit.Summary("agent.attachment.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         requestMetaFrom(ctx).IP,
		UserAgent:  requestMetaFrom(ctx).UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &created.ID,
		Meta:       auditMeta,
	}); auditErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "挂靠创建失败，请稍后重试").
			WithHint("本次挂靠未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit agent attachment create", commitErr)
	}
	out := &agentAttachmentOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Attachment = agentAttachmentDTOFromAccountRows(created, agent, mentor, expiresAt)
	return out, nil
}

func (a *api) adminRevokeAgentAttachment(ctx context.Context, in *agentAttachmentIDInput) (*agentAttachmentRevokeOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	return a.revokeAgentAttachment(ctx, snap, in.ID, true)
}

// revokeAgentAttachment is shared by admin and mentor surfaces.
func (a *api) revokeAgentAttachment(ctx context.Context, snap session.Snapshot, id string, allowAdmin bool) (*agentAttachmentRevokeOutput, error) {
	isAdmin := allowAdmin && a.attachmentIsAdmin(snap)
	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin agent attachment revoke", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	row, apiErr := a.findAttachmentForCaller(ctx, qtx, id, snap.AccountID, isAdmin)
	if apiErr != nil {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.revoke", "not_authorized_or_missing", map[string]any{"attachmentId": id})
		return nil, apiErr
	}
	if row.RevokedAt.Valid {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "commit agent attachment revoke no-op", commitErr)
		}
		return &agentAttachmentRevokeOutput{CacheControl: "no-store", Body: agentAttachmentRevokeResponse{OK: true, Revoked: false}}, nil
	}
	revokedTokens, revokeTokensErr := qtx.RevokeAttachmentTokens(ctx, row.ID)
	if revokeTokensErr != nil {
		return nil, internalError(a.logger, "revoke attachment tokens", revokeTokensErr)
	}
	revokedBy := snap.AccountID
	if _, revokeErr := qtx.RevokeAgentAttachment(ctx, sqlcgen.RevokeAgentAttachmentParams{ID: row.ID, RevokedBy: &revokedBy}); revokeErr != nil {
		return nil, internalError(a.logger, "revoke agent attachment", revokeErr)
	}
	tokenIDs := make([]string, 0, len(revokedTokens))
	for _, tok := range revokedTokens {
		tokenIDs = append(tokenIDs, tok.ID)
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "agent.attachment.revoke",
		Summary:    audit.Summary("agent.attachment.revoke", ""),
		Severity:   audit.SeverityInfo,
		IP:         requestMetaFrom(ctx).IP,
		UserAgent:  requestMetaFrom(ctx).UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &row.ID,
		Meta: map[string]any{
			"attachmentId":    row.ID,
			"agentAccountId":  row.AgentAccountID,
			"mentorAccountId": row.MentorAccountID,
			"tokenIds":        tokenIDs,
			"revoked":         true,
		},
	}); auditErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "撤销挂靠失败，请稍后重试").
			WithHint("本次撤销未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit agent attachment revoke", commitErr)
	}
	return &agentAttachmentRevokeOutput{CacheControl: "no-store", Body: agentAttachmentRevokeResponse{OK: true, Revoked: true}}, nil
}

// issueAttachmentToken is the shared token-issue implementation.
func (a *api) issueAttachmentToken(ctx context.Context, snap session.Snapshot, id string, requestedScopes []string, expiresInDays *int, allowAdmin, rotate bool) (*agentAttachmentTokenIssueResponse, *apierr.Error) {
	isAdmin := allowAdmin && a.attachmentIsAdmin(snap)
	failureEvent := "agent.attachment.token.issue"
	if rotate {
		failureEvent = "agent.attachment.token.rotate"
	}
	fail := func(reason string, meta map[string]any, err *apierr.Error) (*agentAttachmentTokenIssueResponse, *apierr.Error) {
		if meta == nil {
			meta = map[string]any{}
		}
		meta["attachmentId"] = id
		a.auditAttachmentFailure(ctx, snap, failureEvent, reason, meta)
		return nil, err
	}

	days := defaultTokenExpiresDays
	if expiresInDays != nil {
		days = *expiresInDays
		if days < minTokenExpiresDays || days > maxTokenExpiresDays {
			return fail("invalid_expiry_days", nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：过期天数须在 1–90 天").
				WithDetails(apierr.Detail{Message: "有效期 1-90 天", Location: "body.expiresInDays"}))
		}
	}

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin attachment token issue", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	row, apiErr := a.findAttachmentForCaller(ctx, qtx, id, snap.AccountID, isAdmin)
	if apiErr != nil {
		// Not authorized or missing: uniform 404, audited without leaking other
		// account details.
		a.auditAttachmentFailure(ctx, snap, failureEvent, "not_authorized_or_missing", map[string]any{"attachmentId": id})
		return nil, apiErr
	}
	now := time.Now()
	if !attachmentActive(row, now) {
		return fail("attachment_inactive", map[string]any{
			"agentAccountId": row.AgentAccountID, "mentorAccountId": row.MentorAccountID,
		}, attachmentNotFound())
	}
	agent, loadAgentErr := qtx.GetAccountByID(ctx, row.AgentAccountID)
	if errors.Is(loadAgentErr, pgx.ErrNoRows) {
		return fail("agent_missing", map[string]any{"agentAccountId": row.AgentAccountID}, attachmentNotFound())
	}
	if loadAgentErr != nil {
		return nil, internalError(a.logger, "load attachment agent account", loadAgentErr)
	}
	if agent.Realm != "internal" || agent.ActorKind != "agent" || agent.Status != "active" {
		return fail("agent_inactive", map[string]any{"agentAccountId": row.AgentAccountID}, attachmentNotFound())
	}

	scopes, scopeErr := a.resolveAttachmentScopes(ctx, row.AgentAccountID, requestedScopes)
	if scopeErr != nil {
		return fail("scope_validation", map[string]any{"agentAccountId": row.AgentAccountID}, scopeErr)
	}

	expiresAt := now.Add(time.Duration(days) * 24 * time.Hour)
	if row.ExpiresAt.Valid && row.ExpiresAt.Time.Before(expiresAt) {
		expiresAt = row.ExpiresAt.Time
	}
	if !expiresAt.After(now) {
		return fail("attachment_inactive", map[string]any{"agentAccountId": row.AgentAccountID}, attachmentNotFound())
	}

	if !rotate {
		activeCount, countErr := qtx.CountActiveAttachmentTokens(ctx, row.ID)
		if countErr != nil {
			return nil, internalError(a.logger, "count attachment tokens", countErr)
		}
		if activeCount > 0 {
			return fail("already_has_token", map[string]any{
				"agentAccountId": row.AgentAccountID, "mentorAccountId": row.MentorAccountID,
			}, apierr.New(http.StatusConflict, apierr.CodeConflict, "该挂靠已有有效访问令牌").
				WithHint("请使用轮换生成新令牌（旧令牌立即失效）"))
		}
		// Expired-but-unrevoked tokens are not active (CountActiveAttachmentTokens
		// excludes them), but the partial unique index on api_tokens(attachment_id)
		// still treats them as live rows. Revoke them before minting the fresh
		// token so a naturally expired token never blocks re-issue.
		if _, revokeErr := qtx.RevokeAttachmentTokens(ctx, row.ID); revokeErr != nil {
			return nil, internalError(a.logger, "revoke expired attachment tokens", revokeErr)
		}
	}

	var revokedTokenIDs []string
	if rotate {
		revoked, revokeErr := qtx.RevokeAttachmentTokens(ctx, row.ID)
		if revokeErr != nil {
			return nil, internalError(a.logger, "revoke old attachment tokens", revokeErr)
		}
		revokedTokenIDs = make([]string, 0, len(revoked))
		for _, tok := range revoked {
			revokedTokenIDs = append(revokedTokenIDs, tok.ID)
		}
	}

	plaintext, randErr := newOpaqueToken(tokenRandomBytes)
	if randErr != nil {
		return nil, internalError(a.logger, "generate attachment token", randErr)
	}
	plaintext = tokenPlaintextPrefix + plaintext
	if len(plaintext) < tokenPrefixLength {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "令牌生成失败，请稍后重试")
	}
	prefix := plaintext[:tokenPrefixLength]
	name := attachmentTokenName(agent.Username)
	created, createErr := qtx.CreateAttachmentToken(ctx, sqlcgen.CreateAttachmentTokenParams{
		AccountID:    row.AgentAccountID,
		Name:         name,
		Prefix:       prefix,
		TokenHash:    hashSecret(plaintext),
		Scopes:       scopes,
		ExpiresAt:    pgtype.Timestamptz{Time: expiresAt, Valid: true},
		AttachmentID: row.ID,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			return fail("already_has_token", map[string]any{"agentAccountId": row.AgentAccountID},
				apierr.New(http.StatusConflict, apierr.CodeConflict, "该挂靠已有有效访问令牌").
					WithHint("请使用轮换生成新令牌"))
		}
		return nil, internalError(a.logger, "create attachment token", createErr)
	}

	eventType := "agent.attachment.token.issue"
	if rotate {
		eventType = "agent.attachment.token.rotate"
	}
	auditMeta := map[string]any{
		"attachmentId":    row.ID,
		"agentAccountId":  row.AgentAccountID,
		"mentorAccountId": row.MentorAccountID,
		"tokenId":         created.ID,
		"tokenPrefix":     created.Prefix,
		"scopes":          scopes,
		"expiresAt":       expiresAt,
	}
	if rotate {
		auditMeta["tokenIds"] = revokedTokenIDs
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         requestMetaFrom(ctx).IP,
		UserAgent:  requestMetaFrom(ctx).UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &row.ID,
		Meta:       auditMeta,
	}); auditErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "令牌签发失败，请稍后重试").
			WithHint("本次操作未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit attachment token issue", commitErr)
	}

	mentor, _ := a.queries.GetAccountByID(ctx, row.MentorAccountID)
	dto := agentAttachmentDTO{
		ID:                   row.ID,
		AgentAccountID:       row.AgentAccountID,
		AgentUsername:        agent.Username,
		AgentDisplayName:     agent.DisplayName,
		MentorAccountID:      row.MentorAccountID,
		MentorUsername:       mentor.Username,
		MentorDisplayName:    mentor.DisplayName,
		MentorActorKind:      mentor.ActorKind,
		MentorActorKindLabel: humanize.ActorKindLabel(mentor.ActorKind),
		ExpiresAt:            timePtr(row.ExpiresAt),
		CreatedAt:            now,
		Status:               "active",
		StatusLabel:          attachmentStatusLabel("active"),
		Token:                ptr(attachmentTokenDTOFromRow(created)),
	}
	return &agentAttachmentTokenIssueResponse{Token: plaintext, Attachment: dto}, nil
}

func ptr[T any](v T) *T { return &v }

// attachmentTokenName builds the stored token name (never contains secrets).
func attachmentTokenName(agentUsername string) string {
	name := "挂靠令牌 · " + agentUsername
	if utf8.RuneCountInString(name) > tokenNameMaxLength {
		runes := []rune(name)
		name = string(runes[:tokenNameMaxLength])
	}
	return name
}

func (a *api) adminIssueAttachmentToken(ctx context.Context, in *agentAttachmentTokenIssueInput) (*agentAttachmentTokenIssueOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	resp, issueErr := a.issueAttachmentToken(ctx, snap, in.ID, in.Body.Scopes, in.Body.ExpiresInDays, true, false)
	if issueErr != nil {
		return nil, issueErr
	}
	return &agentAttachmentTokenIssueOutput{Status: http.StatusCreated, CacheControl: "no-store", Body: *resp}, nil
}

func (a *api) adminRotateAttachmentToken(ctx context.Context, in *agentAttachmentTokenIssueInput) (*agentAttachmentTokenRotateOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	resp, issueErr := a.issueAttachmentToken(ctx, snap, in.ID, in.Body.Scopes, in.Body.ExpiresInDays, true, true)
	if issueErr != nil {
		return nil, issueErr
	}
	return &agentAttachmentTokenRotateOutput{CacheControl: "no-store", Body: *resp}, nil
}

func (a *api) adminRevokeAttachmentToken(ctx context.Context, in *agentAttachmentIDInput) (*agentAttachmentTokenRevokeOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	return a.revokeAttachmentToken(ctx, snap, in.ID, true)
}

func (a *api) revokeAttachmentToken(ctx context.Context, snap session.Snapshot, id string, allowAdmin bool) (*agentAttachmentTokenRevokeOutput, error) {
	isAdmin := allowAdmin && a.attachmentIsAdmin(snap)
	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin attachment token revoke", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	row, apiErr := a.findAttachmentForCaller(ctx, qtx, id, snap.AccountID, isAdmin)
	if apiErr != nil {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.token.revoke", "not_authorized_or_missing", map[string]any{"attachmentId": id})
		return nil, apiErr
	}
	if !attachmentActive(row, time.Now()) {
		a.auditAttachmentFailure(ctx, snap, "agent.attachment.token.revoke", "attachment_inactive", map[string]any{"attachmentId": id})
		return nil, attachmentNotFound()
	}
	revokedTokens, revokeErr := qtx.RevokeAttachmentTokens(ctx, row.ID)
	if revokeErr != nil {
		return nil, internalError(a.logger, "revoke attachment tokens", revokeErr)
	}
	revoked := len(revokedTokens) > 0
	tokenIDs := make([]string, 0, len(revokedTokens))
	for _, tok := range revokedTokens {
		tokenIDs = append(tokenIDs, tok.ID)
	}
	if revoked {
		if auditErr := audit.Insert(ctx, qtx, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "agent.attachment.token.revoke",
			Summary:    audit.Summary("agent.attachment.token.revoke", ""),
			Severity:   audit.SeverityInfo,
			IP:         requestMetaFrom(ctx).IP,
			UserAgent:  requestMetaFrom(ctx).UserAgent,
			TargetKind: "agent_attachment",
			TargetID:   &row.ID,
			Meta: map[string]any{
				"attachmentId":    row.ID,
				"agentAccountId":  row.AgentAccountID,
				"mentorAccountId": row.MentorAccountID,
				"tokenIds":        tokenIDs,
				"revoked":         true,
			},
		}); auditErr != nil {
			return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "撤销令牌失败，请稍后重试").
				WithHint("本次撤销未能写入审计，已回滚")
		}
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit attachment token revoke", commitErr)
	}
	return &agentAttachmentTokenRevokeOutput{CacheControl: "no-store", Body: agentAttachmentRevokeResponse{OK: true, Revoked: revoked}}, nil
}

// ---------------------------------------------------------------------------
// Mentor self-service handlers
// ---------------------------------------------------------------------------

func (a *api) selfListAgentAttachments(ctx context.Context, in *selfAgentAttachmentsListInput) (*agentAttachmentsListOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "agent.attachments"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}
	// Token-login / machine credentials stay scope-capped: attachment management
	// relies on the token-management scope vocabulary.
	if snap.Scoped() {
		if scopeErr := requireScope(ctx, "tokens:read"); scopeErr != nil {
			return nil, scopeErr
		}
	}
	return a.listAgentAttachments(ctx, in.Page, in.PageSize, "", snap.AccountID, true)
}

func (a *api) selfIssueAttachmentToken(ctx context.Context, in *agentAttachmentTokenIssueInput) (*agentAttachmentTokenIssueOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	// allowBrowserMentor=true: any internal browser session reaches the handler;
	// findAttachmentForCaller (allowAdmin=false) restricts it to the mentor.
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	resp, issueErr := a.issueAttachmentToken(ctx, snap, in.ID, in.Body.Scopes, in.Body.ExpiresInDays, false, false)
	if issueErr != nil {
		return nil, issueErr
	}
	return &agentAttachmentTokenIssueOutput{Status: http.StatusCreated, CacheControl: "no-store", Body: *resp}, nil
}

func (a *api) selfRotateAttachmentToken(ctx context.Context, in *agentAttachmentTokenIssueInput) (*agentAttachmentTokenRotateOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	resp, issueErr := a.issueAttachmentToken(ctx, snap, in.ID, in.Body.Scopes, in.Body.ExpiresInDays, false, true)
	if issueErr != nil {
		return nil, issueErr
	}
	return &agentAttachmentTokenRotateOutput{CacheControl: "no-store", Body: *resp}, nil
}

func (a *api) selfRevokeAttachmentToken(ctx context.Context, in *agentAttachmentIDInput) (*agentAttachmentTokenRevokeOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	return a.revokeAttachmentToken(ctx, snap, in.ID, false)
}

func (a *api) selfRevokeAgentAttachment(ctx context.Context, in *agentAttachmentIDInput) (*agentAttachmentRevokeOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.attachmentMutationPrincipal(ctx, snap, true); err != nil {
		return nil, err
	}
	return a.revokeAgentAttachment(ctx, snap, in.ID, false)
}
