package httpapi

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/apps"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type appSkillCardDTO struct {
	Name          string              `json:"name" doc:"技能名（类别树，完整不截断）"`
	Version       string              `json:"version" doc:"当前版本（上游没有版本历史）"`
	Description   string              `json:"description" doc:"简介"`
	DeliveryClass string              `json:"deliveryClass" doc:"t1-push|t2-contextual"`
	Tags          map[string][]string `json:"tags" doc:"domains/app_ids/intents"`
	License       string              `json:"license" doc:"许可标识"`
	Lineage       map[string]any      `json:"lineage" doc:"出身履历（origin_peer/distilled_from/chain）"`
	ContentHash   string              `json:"contentHash" doc:"内容指纹（v2: 或 sha256: 前缀）"`
	Exec          map[string]any      `json:"exec" doc:"可执行物与扫描状态"`
	State         string              `json:"state" doc:"published|draft|scanned|deprecated"`
	UpdatedAt     string              `json:"updatedAt" doc:"更新时间"`

	CreatedAt    string         `json:"createdAt,omitempty" doc:"创建时间（治理面）"`
	RevokedAt    *string        `json:"revokedAt,omitempty" doc:"撤回时间（治理面）"`
	RevokeReason *string        `json:"revokeReason,omitempty" doc:"撤回原因（治理面）"`
	ScanFindings []any          `json:"scanFindings,omitempty" doc:"扫描发现（治理面）"`
	Files        []string       `json:"files,omitempty" doc:"文件清单（治理面）"`
	Metadata     map[string]any `json:"metadata,omitempty" doc:"扩展元数据（治理面）"`
}

type appSkillContentDTO struct {
	Name        string `json:"name" doc:"技能名"`
	Version     string `json:"version" doc:"版本"`
	Content     string `json:"content" doc:"SKILL.md 原文"`
	ContentHash string `json:"contentHash" doc:"内容指纹"`
}

type appSkillFileDTO struct {
	Path string `json:"path" doc:"相对路径"`
	Type string `json:"type" doc:"file|directory"`
	Size int    `json:"size" doc:"字节数（目录为 0）"`
}

type appSkillsCatalogResponse struct {
	Items    []appSkillCardDTO `json:"items" doc:"本页技能"`
	Total    int               `json:"total" doc:"上游总数（仅 published 且未撤回）"`
	Page     int               `json:"page" doc:"页码"`
	PageSize int               `json:"pageSize" doc:"每页条数"`
}

type appSkillFilesResponse struct {
	Entries []appSkillFileDTO `json:"entries" doc:"文件树"`
}

type appSkillsFeedbackDTO struct {
	ID        int64   `json:"id" doc:"反馈 id"`
	Status    string  `json:"status" doc:"new|done"`
	Kind      *string `json:"kind,omitempty" doc:"反馈类型"`
	Message   string  `json:"message" doc:"反馈正文"`
	Contact   *string `json:"contact,omitempty" doc:"联系方式"`
	SkillName *string `json:"skillName,omitempty" doc:"关联技能"`
	CreatedAt string  `json:"createdAt" doc:"提交时间"`
}

type appSkillsMissDTO struct {
	Domain string `json:"domain" doc:"缺口域名"`
	Count  int64  `json:"count" doc:"缺口次数"`
	LastAt string `json:"lastAt" doc:"最近一次时间"`
}

type appSkillsInboxResponse struct {
	PendingPublish []appSkillCardDTO      `json:"pendingPublish" doc:"待发布（scanned）"`
	Feedback       []appSkillsFeedbackDTO `json:"feedback" doc:"新反馈"`
	Miss           []appSkillsMissDTO     `json:"miss" doc:"缺口榜"`
	Degraded       []string               `json:"degraded" doc:"读取失败的聚合块（pendingPublish|feedback|miss）"`
}

type appSkillsActivityDTO struct {
	ID          int64          `json:"id" doc:"事件 id"`
	TS          string         `json:"ts" doc:"发生时间"`
	Type        string         `json:"type" doc:"事件类型"`
	SkillID     *string        `json:"skillId,omitempty" doc:"技能名（事件有则返回）"`
	Domain      *string        `json:"domain,omitempty" doc:"域名（缺口类事件）"`
	ContentHash *string        `json:"contentHash,omitempty" doc:"内容指纹"`
	Source      *string        `json:"source,omitempty" doc:"webui|mcp|sync"`
	Count       *int           `json:"count,omitempty" doc:"计数"`
	Detail      map[string]any `json:"detail" doc:"原始细节（不含密钥）"`
	Actor       string         `json:"actor" doc:"操作者（上游无 actor，恒为 system）"`
}

type appSkillsActivityResponse struct {
	Items    []appSkillsActivityDTO `json:"items" doc:"本页事件"`
	Total    int                    `json:"total" doc:"上游总数（按类型/时间过滤后）"`
	Page     int                    `json:"page" doc:"页码"`
	PageSize int                    `json:"pageSize" doc:"每页条数"`
	Filtered bool                   `json:"filtered" doc:"是否在 BFF 侧按技能过滤（上游无该过滤参数）"`
}

type appSkillsNodeDTO struct {
	OK             bool   `json:"ok" doc:"节点是否可用"`
	Service        string `json:"service" doc:"节点服务名"`
	OriginPeer     string `json:"originPeer" doc:"出身节点"`
	PublicKey      string `json:"publicKey" doc:"Ed25519 公钥（公开）"`
	KeyFingerprint string `json:"keyFingerprint" doc:"公钥指纹"`
	Algorithm      string `json:"algorithm" doc:"签名算法"`
	TS             string `json:"ts" doc:"节点时间"`
}

type appSkillsPeerDTO struct {
	PeerKey          string  `json:"peerKey" doc:"对等节点键"`
	PolicyConfigured bool    `json:"policyConfigured" doc:"是否已配置共享策略"`
	LastSeenAt       *string `json:"lastSeenAt,omitempty" doc:"最近出现时间"`
}

type appSkillsNetworkResponse struct {
	Node          appSkillsNodeDTO   `json:"node" doc:"节点身份"`
	Peers         []appSkillsPeerDTO `json:"peers" doc:"对等节点（只读）"`
	NodeDegraded  bool               `json:"nodeDegraded" doc:"节点身份读取是否降级"`
	PeersDegraded bool               `json:"peersDegraded" doc:"peers 读取是否降级"`
}

type appSkillsCatalogOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillsCatalogResponse
}
type appSkillDetailOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillCardDTO
}
type appSkillContentOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillContentDTO
}
type appSkillFilesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillFilesResponse
}
type appSkillsInboxOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillsInboxResponse
}
type appSkillsActivityOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillsActivityResponse
}
type appSkillsNetworkOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSkillsNetworkResponse
}

// ---------------------------------------------------------------------------
// inputs
// ---------------------------------------------------------------------------

type appSkillsCatalogInput struct {
	Q        string `query:"q" doc:"名称/描述搜索"`
	Tag      string `query:"tag" doc:"标签精确过滤（上游 tags_json LIKE）"`
	Page     int    `query:"page" default:"1" minimum:"1" doc:"页码"`
	PageSize int    `query:"page_size" default:"20" minimum:"1" maximum:"100" doc:"每页条数"`
}

type appSkillInput struct {
	Name string `path:"name" doc:"技能名（类别树，允许包含 /）"`
}

type appSkillsActivityInput struct {
	Type     string `query:"type" doc:"事件类型"`
	Since    string `query:"since" doc:"起始时间（RFC3339）"`
	Skill    string `query:"skill" doc:"按技能名过滤（BFF 侧过滤）"`
	Page     int    `query:"page" default:"1" minimum:"1" doc:"页码"`
	PageSize int    `query:"page_size" default:"20" minimum:"1" maximum:"100" doc:"每页条数"`
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerSkillsOperations(humaAPI huma.API, s *appsAPI) {
	tags := []string{"apps", "skills"}

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-catalog", Method: http.MethodGet,
		Path:    "/api/apps/skills/catalog",
		Summary: "技能库目录",
		Description: "经 Hive BFF 读取 Skills 公开目录（仅 published 且未撤回）。" +
			"tag 映射到上游 domain 过滤（tags_json LIKE）。",
		Tags: tags, Errors: []int{401, 403, 500, 503},
	}, s.skillsCatalog)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-detail", Method: http.MethodGet,
		Path:    "/api/apps/skills/skills/{name}",
		Summary: "技能详情",
		Description: "技能名是类别树（a/b/c）；客户端可发送原始斜杠或 %2F 编码，BFF 归一后转发。" +
			"草稿/未发布/已撤回在上游即 404。",
		Tags: tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.skillsDetail)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-content", Method: http.MethodGet,
		Path:    "/api/apps/skills/skills/{name}/content",
		Summary: "技能正文（SKILL.md）",
		Tags:    tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.skillsContent)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-files", Method: http.MethodGet,
		Path:    "/api/apps/skills/skills/{name}/files",
		Summary: "技能文件树",
		Description: "使用服务端 SKILLS_BFF_USER/PASS（Basic）读取；缺少凭据返回 503，" +
			"上游 401/403 映射为 E_APP_UPSTREAM_DENIED。",
		Tags: tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.skillsFiles)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-download", Method: http.MethodGet,
		Path:        "/api/apps/skills/skills/{name}/download",
		Summary:     "下载技能包（tar.gz 流式）",
		Description: "流式转发上游 tar.gz，不落盘；审计 skills.download 只记 name 与 size。",
		Tags:        tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.skillsDownload)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-inbox", Method: http.MethodGet,
		Path:    "/api/apps/skills/inbox",
		Summary: "治理收件箱（只读）",
		Description: "聚合待发布（scanned）、反馈、缺口三块；单块失败按块降级。" +
			"需要管理员且具备 skills:manage。",
		Tags: tags, Errors: []int{401, 403, 500, 503},
	}, s.skillsInbox)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-activity", Method: http.MethodGet,
		Path:    "/api/apps/skills/activity",
		Summary: "技能使用记录（只读账本）",
		Description: "上游账本无 actor，actor 恒为 system；skill 过滤在 BFF 侧执行并标记 filtered。" +
			"需要管理员且具备 skills:manage。",
		Tags: tags, Errors: []int{401, 403, 500, 503},
	}, s.skillsActivity)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-skills-network", Method: http.MethodGet,
		Path:    "/api/apps/skills/network",
		Summary: "节点身份与对等网络（只读）",
		Description: "节点信息来自公开 /api/node-info，peers 来自治理面；不返回任何私钥。" +
			"需要管理员且具备 skills:manage。",
		Tags: tags, Errors: []int{401, 403, 500, 503},
	}, s.skillsNetwork)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (s *appsAPI) skillsPublicReady() error {
	if state := s.cfg.SkillsPublicState(); !state.Ready {
		return withNoStore(notConfigured(state))
	}
	return nil
}

func (s *appsAPI) skillsFilesReady() error {
	if state := s.cfg.SkillsFilesState(); !state.Ready {
		return withNoStore(notConfigured(state))
	}
	return nil
}

func (s *appsAPI) skillsAdminReady() error {
	if state := s.cfg.SkillsAdminState(); !state.Ready {
		return withNoStore(notConfigured(state))
	}
	return nil
}

// requireSkillsManage enforces the task contract for governance reads:
// administrator AND skills:manage. Both gates are evaluated server-side.
func (s *appsAPI) requireSkillsManage(ctx context.Context) (session.Snapshot, error) {
	snap, apiErr := s.requireCapability(ctx, capSkillsManage)
	if apiErr != nil {
		return snap, withNoStore(apiErr)
	}
	if !isAdmin(snap) {
		return snap, withNoStore(apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
			WithHint("技能库治理面仅管理员可读"))
	}
	return snap, nil
}

func (s *appsAPI) skillsCatalog(ctx context.Context, in *appSkillsCatalogInput) (*appSkillsCatalogOutput, error) {
	if _, apiErr := s.requireCapability(ctx, capSkillsRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := s.skillsPublicReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capSkillsRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	page := in.Page
	if page < 1 {
		page = 1
	}
	pageSize := in.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	result, upstreamErr := s.skills.Catalog(ctx, strings.TrimSpace(in.Q), strings.TrimSpace(in.Tag), page, pageSize)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills catalog", upstreamErr)
	}
	items := make([]appSkillCardDTO, 0, len(result.Items))
	for _, card := range result.Items {
		items = append(items, skillCardDTO(card))
	}
	return &appSkillsCatalogOutput{CacheControl: "private, max-age=3", Body: appSkillsCatalogResponse{
		Items: items, Total: result.Total, Page: result.Page, PageSize: result.PageSize,
	}}, nil
}

func (s *appsAPI) skillsDetail(ctx context.Context, in *appSkillInput) (*appSkillDetailOutput, error) {
	if apiErr := s.skillsPublicReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capSkillsRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := validateSkillPathParam(in.Name); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	card, upstreamErr := s.skills.Skill(ctx, in.Name)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills detail", upstreamErr)
	}
	return &appSkillDetailOutput{CacheControl: "no-store", Body: skillCardDTO(card)}, nil
}

func (s *appsAPI) skillsContent(ctx context.Context, in *appSkillInput) (*appSkillContentOutput, error) {
	if apiErr := s.skillsPublicReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capSkillsRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := validateSkillPathParam(in.Name); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	content, upstreamErr := s.skills.Content(ctx, in.Name)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills content", upstreamErr)
	}
	return &appSkillContentOutput{CacheControl: "no-store", Body: appSkillContentDTO{
		Name: content.Name, Version: content.Version, Content: content.Content, ContentHash: content.ContentHash,
	}}, nil
}

func (s *appsAPI) skillsFiles(ctx context.Context, in *appSkillInput) (*appSkillFilesOutput, error) {
	if apiErr := s.skillsFilesReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capSkillsRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := validateSkillPathParam(in.Name); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	files, upstreamErr := s.skills.Files(ctx, in.Name)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills files", upstreamErr)
	}
	entries := make([]appSkillFileDTO, 0, len(files))
	for _, file := range files {
		entries = append(entries, appSkillFileDTO{Path: file.Path, Type: file.Type, Size: file.Size})
	}
	return &appSkillFilesOutput{CacheControl: "no-store", Body: appSkillFilesResponse{Entries: entries}}, nil
}

func (s *appsAPI) skillsDownload(ctx context.Context, in *appSkillInput) (*huma.StreamResponse, error) {
	if apiErr := s.skillsFilesReady(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := s.requireCapability(ctx, capSkillsRead)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := validateSkillPathParam(in.Name); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	resp, upstreamErr := s.skills.OpenDownload(ctx, in.Name)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills download", upstreamErr)
	}
	name := in.Name
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/gzip"
	}
	disposition := sanitizeContentDisposition(resp.Header.Get("Content-Disposition"), name)

	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		// Headers must be set before the first write: chiContext.SetStatus
		// calls WriteHeader immediately, so setting them afterwards is a no-op.
		hctx.SetHeader("Content-Type", contentType)
		hctx.SetHeader("Content-Disposition", disposition)
		hctx.SetHeader("Cache-Control", "no-store")
		writer := hctx.BodyWriter()
		written, copyErr := io.Copy(writer, resp.Body)
		closeErr := resp.Body.Close()
		if copyErr != nil && s.api.logger != nil {
			s.api.logger.Warn("skills download stream interrupted", "skill", name, "bytes", written, "error", copyErr)
		}
		if closeErr != nil && s.api.logger != nil {
			s.api.logger.Warn("skills download close failed", "skill", name, "error", closeErr)
		}
		// Audit after the stream: size is only known once it completes. Use a
		// detached context so a client disconnect does not skip the fact.
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		meta := requestMetaFrom(ctx)
		if err := db.WithTx(auditCtx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
			return audit.Insert(ctx, q, audit.Event{
				AccountID:  &snap.AccountID,
				ActorName:  snap.Account.Username,
				EventType:  "skills.download",
				TargetKind: "skill",
				TargetID:   &name,
				Summary:    "下载技能包",
				Severity:   audit.SeverityInfo,
				IP:         meta.IP,
				UserAgent:  meta.UserAgent,
				Meta:       map[string]any{"name": name, "size": written},
			})
		}); err != nil && s.api.logger != nil {
			s.api.logger.Error("audit skills download failed", "skill", name, "error", err)
		}
	}}, nil
}

func (s *appsAPI) skillsInbox(ctx context.Context, _ *struct{}) (*appSkillsInboxOutput, error) {
	if apiErr := s.skillsAdminReady(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := s.requireSkillsManage(ctx)
	if apiErr != nil {
		return nil, apiErr
	}

	out := appSkillsInboxResponse{
		PendingPublish: []appSkillCardDTO{},
		Feedback:       []appSkillsFeedbackDTO{},
		Miss:           []appSkillsMissDTO{},
		Degraded:       []string{},
	}
	var firstErr *apps.Error
	denied := false

	if cards, upstreamErr := s.skills.AdminSkills(ctx, "scanned"); upstreamErr != nil {
		out.Degraded = append(out.Degraded, "pendingPublish")
		firstErr = firstOrNil(firstErr, upstreamErr)
		denied = denied || upstreamErr.Kind == apps.KindDenied
	} else {
		for _, card := range cards {
			out.PendingPublish = append(out.PendingPublish, skillCardDTO(card))
		}
	}
	if feedback, upstreamErr := s.skills.AdminFeedback(ctx); upstreamErr != nil {
		out.Degraded = append(out.Degraded, "feedback")
		firstErr = firstOrNil(firstErr, upstreamErr)
		denied = denied || upstreamErr.Kind == apps.KindDenied
	} else {
		for _, item := range feedback {
			out.Feedback = append(out.Feedback, appSkillsFeedbackDTO{
				ID: item.ID, Status: item.Status, Kind: item.Kind, Message: item.Message,
				Contact: item.Contact, SkillName: item.SkillName, CreatedAt: item.CreatedAt,
			})
		}
	}
	if miss, upstreamErr := s.skills.AdminMiss(ctx, 7, 20); upstreamErr != nil {
		out.Degraded = append(out.Degraded, "miss")
		firstErr = firstOrNil(firstErr, upstreamErr)
		denied = denied || upstreamErr.Kind == apps.KindDenied
	} else {
		for _, item := range miss {
			out.Miss = append(out.Miss, appSkillsMissDTO{Domain: item.Domain, Count: item.Count, LastAt: item.LastAt})
		}
	}

	if len(out.Degraded) == 3 {
		if denied {
			return nil, withNoStore(apierr.New(http.StatusForbidden, apierr.CodeAppUpstreamDenied, "应用拒绝了本次访问").
				WithHint("Skills 管理凭据缺少治理读能力").
				WithAction("请联系管理员为 Hive 配置治理凭据"))
		}
		return nil, s.mapUpstreamError(ctx, "skills inbox", firstErr)
	}

	meta := requestMetaFrom(ctx)
	if err := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "skills.inbox.view",
			TargetKind: "app",
			TargetID:   strPtr("skills"),
			Summary:    "查看技能库治理收件箱",
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"pendingPublish": len(out.PendingPublish),
				"feedback":       len(out.Feedback),
				"miss":           len(out.Miss),
				"degraded":       out.Degraded,
			},
		})
	}); err != nil {
		return nil, withNoStore(apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "收件箱已读取，但审计写入失败"))
	}
	return &appSkillsInboxOutput{CacheControl: "no-store", Body: out}, nil
}

func (s *appsAPI) skillsActivity(ctx context.Context, in *appSkillsActivityInput) (*appSkillsActivityOutput, error) {
	if apiErr := s.skillsAdminReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireSkillsManage(ctx); apiErr != nil {
		return nil, apiErr
	}
	if len(in.Since) > 64 {
		return nil, withNoStore(validationError("since 过长", "query.since"))
	}
	page := in.Page
	if page < 1 {
		page = 1
	}
	pageSize := in.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	events, total, upstreamErr := s.skills.AdminLedger(ctx, strings.TrimSpace(in.Type), strings.TrimSpace(in.Since), page, pageSize)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills activity", upstreamErr)
	}
	skillFilter := strings.TrimSpace(in.Skill)
	items := make([]appSkillsActivityDTO, 0, len(events))
	for _, event := range events {
		if skillFilter != "" && (event.SkillID == nil || *event.SkillID != skillFilter) {
			continue
		}
		items = append(items, appSkillsActivityDTO{
			ID: event.ID, TS: event.TS, Type: event.EventType,
			SkillID: event.SkillID, Domain: event.Domain, ContentHash: event.ContentHash,
			Source: event.Source, Count: event.Count, Detail: event.Detail,
			Actor: "system",
		})
	}
	return &appSkillsActivityOutput{CacheControl: "no-store", Body: appSkillsActivityResponse{
		Items: items, Total: total, Page: page, PageSize: pageSize, Filtered: skillFilter != "",
	}}, nil
}

func (s *appsAPI) skillsNetwork(ctx context.Context, _ *struct{}) (*appSkillsNetworkOutput, error) {
	if apiErr := s.skillsAdminReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireSkillsManage(ctx); apiErr != nil {
		return nil, apiErr
	}
	out := appSkillsNetworkResponse{Peers: []appSkillsPeerDTO{}}

	node, nodeErr := s.skills.NodeInfo(ctx)
	if nodeErr != nil {
		out.NodeDegraded = true
	} else {
		out.Node = appSkillsNodeDTO{
			OK: node.OK, Service: node.Service, OriginPeer: node.OriginPeer,
			PublicKey: node.PublicKey, KeyFingerprint: node.KeyFingerprint,
			Algorithm: node.Algorithm, TS: node.TS,
		}
	}
	peers, peersErr := s.skills.AdminPeers(ctx)
	if peersErr != nil {
		out.PeersDegraded = true
	} else {
		for _, peer := range peers {
			out.Peers = append(out.Peers, appSkillsPeerDTO{
				PeerKey: peer.PeerKey, PolicyConfigured: peer.PolicyConfigured, LastSeenAt: peer.LastSeenAt,
			})
		}
	}
	if nodeErr != nil && peersErr != nil {
		return nil, s.mapUpstreamError(ctx, "skills network", nodeErr)
	}
	return &appSkillsNetworkOutput{CacheControl: "no-store", Body: out}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func validateSkillPathParam(name string) *apierr.Error {
	if err := apps.ValidateSkillName(name); err != nil {
		return validationError(err.Error(), "path.name")
	}
	return nil
}

func skillCardDTO(card apps.SkillCard) appSkillCardDTO {
	tags := card.Tags
	if tags == nil {
		tags = map[string][]string{}
	}
	lineage := card.Lineage
	if lineage == nil {
		lineage = map[string]any{}
	}
	exec := card.Exec
	if exec == nil {
		exec = map[string]any{}
	}
	return appSkillCardDTO{
		Name: card.Name, Version: card.Version, Description: card.Description,
		DeliveryClass: card.DeliveryClass, Tags: tags, License: card.License,
		Lineage: lineage, ContentHash: card.ContentHash, Exec: exec,
		State: card.State, UpdatedAt: card.UpdatedAt,
		CreatedAt: card.CreatedAt, RevokedAt: card.RevokedAt, RevokeReason: card.RevokeReason,
		ScanFindings: card.ScanFindings, Files: card.Files, Metadata: card.Metadata,
	}
}

func firstOrNil(current, candidate *apps.Error) *apps.Error {
	if current != nil {
		return current
	}
	return candidate
}

func strPtr(value string) *string { return &value }

// sanitizeContentDisposition keeps the upstream filename when it is a simple
// attachment value and otherwise synthesizes one from the skill name.
func sanitizeContentDisposition(raw, name string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(raw), "attachment;") && len(raw) < 256 && !strings.ContainsAny(raw, "\r\n") {
		return raw
	}
	filename := strings.ReplaceAll(name, "/", "_") + ".tar.gz"
	return "attachment; filename=" + strconv.Quote(filename)
}
