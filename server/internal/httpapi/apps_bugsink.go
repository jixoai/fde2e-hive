package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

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

type appProjectDTO struct {
	ID                 int    `json:"id" doc:"Bugsink 项目 id"`
	Slug               string `json:"slug" doc:"项目 slug"`
	Name               string `json:"name" doc:"项目名"`
	Visibility         string `json:"visibility" doc:"项目可见性"`
	DigestedEventCount int    `json:"digestedEventCount" doc:"归并后事件数"`
	StoredEventCount   int    `json:"storedEventCount" doc:"实际落库事件数（可能存在驱逐）"`
}

type appIssueDTO struct {
	ID                        string   `json:"id" doc:"Bugsink 内部 UUID"`
	FriendlyID                string   `json:"friendlyId" doc:"人类可读 issue 标识（路由主键）"`
	ProjectID                 int      `json:"projectId" doc:"项目 id"`
	DigestOrder               int      `json:"digestOrder" doc:"摘要序"`
	Type                      string   `json:"type" doc:"异常类型（calculated_type）"`
	Value                     string   `json:"value" doc:"异常值（calculated_value）"`
	Transaction               string   `json:"transaction" doc:"事务/culprit"`
	DigestedEventCount        int      `json:"digestedEventCount" doc:"发生次数"`
	StoredEventCount          int      `json:"storedEventCount" doc:"仍可点开的事件数"`
	FirstSeen                 string   `json:"firstSeen" doc:"首次出现时间"`
	LastSeen                  string   `json:"lastSeen" doc:"最近出现时间"`
	IsResolved                bool     `json:"isResolved" doc:"是否已解决"`
	IsResolvedUnconditionally bool     `json:"isResolvedUnconditionally" doc:"是否无条件解决"`
	IsResolvedByNextRelease   bool     `json:"isResolvedByNextRelease" doc:"是否由下一个 release 解决"`
	IsMuted                   bool     `json:"isMuted" doc:"是否已静默"`
	UnmuteAfter               *string  `json:"unmuteAfter,omitempty" doc:"定时解除静默时间"`
	FixedAt                   []string `json:"fixedAt" doc:"标记修复的 release 列表"`
	EventsAt                  []string `json:"eventsAt" doc:"出现过的 release 列表（空串表示未标注版本）"`
}

type appTagDTO struct {
	Key   string `json:"key" doc:"标签键"`
	Value string `json:"value" doc:"标签值"`
	Count int    `json:"count" doc:"事件数"`
}

type appIssueDetailDTO struct {
	Issue              appIssueDTO `json:"issue" doc:"归一化 issue"`
	StacktraceMD       string      `json:"stacktraceMd" doc:"最近事件的服务端渲染堆栈（Markdown）"`
	Tags               []appTagDTO `json:"tags" doc:"issue 标签聚合"`
	TagsDegraded       bool        `json:"tagsDegraded" doc:"标签读取是否降级"`
	StacktraceDegraded bool        `json:"stacktraceDegraded" doc:"堆栈读取是否降级"`
}

type appEventSummaryDTO struct {
	ID          string `json:"id" doc:"Bugsink 事件 UUID"`
	EventID     string `json:"eventId" doc:"SDK 事件 id"`
	IssueID     string `json:"issueId" doc:"所属 issue UUID"`
	ProjectID   int    `json:"projectId" doc:"项目 id"`
	Grouping    int    `json:"grouping" doc:"分组序"`
	Timestamp   string `json:"timestamp" doc:"事件时间"`
	IngestedAt  string `json:"ingestedAt" doc:"摄入时间"`
	DigestedAt  string `json:"digestedAt" doc:"摘要时间"`
	DigestOrder int    `json:"digestOrder" doc:"摘要序"`
}

type appEventDetailDTO struct {
	appEventSummaryDTO
	StacktraceMD string         `json:"stacktraceMd" doc:"服务端渲染堆栈（Markdown）"`
	Data         map[string]any `json:"data" doc:"Sentry 事件数据（敏感字段已脱敏）"`
}

type appHistoryDTO struct {
	ID              int            `json:"id" doc:"时间线 id"`
	Kind            string         `json:"kind" doc:"时间线类型"`
	Timestamp       string         `json:"timestamp" doc:"发生时间"`
	Comment         string         `json:"comment" doc:"评论正文（仅 manual_annotation）"`
	UserDisplayName *string        `json:"userDisplayName,omitempty" doc:"上游操作者（service token 写入时为 null）"`
	TriggeringEvent *string        `json:"triggeringEvent,omitempty" doc:"触发事件 id"`
	Metadata        map[string]any `json:"metadata" doc:"原始元数据"`
}

type appProjectsResponse struct {
	Items []appProjectDTO `json:"items" doc:"项目列表"`
}

type appIssuesResponse struct {
	Items      []appIssueDTO `json:"items" doc:"issue 列表（本页）"`
	NextCursor string        `json:"nextCursor" doc:"下一页游标（空串表示没有更多）"`
	HasMore    bool          `json:"hasMore" doc:"是否还有更多（上游没有 total）"`
}

type appEventsResponse struct {
	Items      []appEventSummaryDTO `json:"items" doc:"事件列表（本页）"`
	NextCursor string               `json:"nextCursor" doc:"下一页游标"`
	HasMore    bool                 `json:"hasMore" doc:"是否还有更多"`
}

type appHistoryResponse struct {
	Items      []appHistoryDTO `json:"items" doc:"时间线（本页）"`
	NextCursor string          `json:"nextCursor" doc:"下一页游标"`
	HasMore    bool            `json:"hasMore" doc:"是否还有更多"`
}

type appSetupResponse struct {
	Slug string `json:"slug" doc:"项目 slug"`
	DSN  string `json:"dsn" doc:"项目 DSN（仅管理员可见）"`
}

type appCommentResponse struct {
	OK         bool   `json:"ok" doc:"是否已提交"`
	FriendlyID string `json:"friendlyId" doc:"issue 人类可读标识"`
}

type appActionResponse struct {
	OK         bool   `json:"ok" doc:"是否已执行"`
	FriendlyID string `json:"friendlyId" doc:"issue 人类可读标识"`
	Action     string `json:"action" doc:"已执行的动作"`
}

type appBatchItemInput struct {
	IssueID string `json:"issueId" minLength:"1" doc:"issue UUID 或 friendly id"`
	Action  string `json:"action" minLength:"1" doc:"resolve|resolve-next|resolve-latest|mute|mute-for|mute-until|unmute"`
}

type appBatchItemResult struct {
	Index      int    `json:"index" doc:"请求下标"`
	IssueID    string `json:"issueId" doc:"请求中的 issue 标识"`
	FriendlyID string `json:"friendlyId,omitempty" doc:"解析后的 friendly id"`
	Action     string `json:"action" doc:"动作"`
	OK         bool   `json:"ok" doc:"是否成功"`
	ErrorCode  string `json:"errorCode,omitempty" doc:"失败时的 Hive 错误码"`
	Message    string `json:"message,omitempty" doc:"失败原因（人话）"`
}

type appBatchResponse struct {
	Items       []appBatchItemResult `json:"items" doc:"逐条结果"`
	OKCount     int                  `json:"okCount" doc:"成功条数"`
	FailedCount int                  `json:"failedCount" doc:"失败条数"`
}

// Outputs carry the cache header explicitly; huma maps header-tagged fields.
type appProjectsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appProjectsResponse
}
type appIssuesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appIssuesResponse
}
type appIssueDetailOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appIssueDetailDTO
}
type appEventsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appEventsResponse
}
type appEventDetailOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appEventDetailDTO
}
type appHistoryOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appHistoryResponse
}
type appSetupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appSetupResponse
}
type appCommentOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appCommentResponse
}
type appActionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appActionResponse
}
type appBatchOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         appBatchResponse
}

// ---------------------------------------------------------------------------
// inputs
// ---------------------------------------------------------------------------

type appProjectsInput struct{}

type appIssuesInput struct {
	Project  string `query:"project" doc:"项目 id 或 slug"`
	Status   string `query:"status" doc:"open|unresolved|resolved|muted|all"`
	Q        string `query:"q" doc:"标题/标签搜索（上游语法）"`
	Sort     string `query:"sort" doc:"last_seen|most_events|digest_order"`
	Order    string `query:"order" doc:"asc|desc"`
	Cursor   string `query:"cursor" doc:"上游游标"`
	PageSize int    `query:"pageSize" default:"20" minimum:"1" maximum:"100" doc:"每页条数"`
}

type appIssueInput struct {
	IssueID string `path:"issueID" doc:"issue UUID 或 friendly id"`
}

type appIssueEventsInput struct {
	IssueID  string `path:"issueID" doc:"issue UUID 或 friendly id"`
	Cursor   string `query:"cursor" doc:"上游游标"`
	PageSize int    `query:"pageSize" default:"20" minimum:"1" maximum:"100" doc:"每页条数"`
}

type appEventInput struct {
	EventID string `path:"eventID" doc:"Bugsink 事件 UUID"`
}

type appIssueHistoryInput struct {
	IssueID  string `path:"issueID" doc:"issue UUID 或 friendly id"`
	Cursor   string `query:"cursor" doc:"上游游标"`
	PageSize int    `query:"pageSize" default:"20" minimum:"1" maximum:"100" doc:"每页条数"`
}

type appSetupInput struct {
	Project string `path:"project" doc:"项目 id 或 slug"`
}

type appCommentInput struct {
	IssueID string `path:"issueID" doc:"issue UUID 或 friendly id"`
	Body    struct {
		Comment string `json:"comment" minLength:"1" maxLength:"4000" doc:"评论正文（BFF 会加 [Hive/<user>] 前缀）"`
	}
}

type appActionInput struct {
	IssueID string `path:"issueID" doc:"issue UUID 或 friendly id"`
	Action  string `path:"action" doc:"resolve|resolve-next|resolve-latest|mute|mute-for|mute-until|unmute"`
	Body    *struct {
		PeriodName        string `json:"periodName,omitempty" doc:"mute-for/mute-until 的周期单位"`
		PeriodNameSnake   string `json:"period_name,omitempty" doc:"periodName 的 snake_case 别名"`
		NrOfPeriods       int    `json:"nrOfPeriods,omitempty" doc:"周期数"`
		NrOfPeriodsSnake  int    `json:"nr_of_periods,omitempty" doc:"nrOfPeriods 的 snake_case 别名"`
		GteThreshold      int    `json:"gteThreshold,omitempty" doc:"mute-until 的解除阈值"`
		GteThresholdSnake int    `json:"gte_threshold,omitempty" doc:"gteThreshold 的 snake_case 别名"`
	}
}

type appBatchInput struct {
	Body struct {
		Items []appBatchItemInput `json:"items" doc:"最多 50 条；部分失败不回滚"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerBugsinkOperations(humaAPI huma.API, s *appsAPI) {
	tags := []string{"apps", "bugtracker"}

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-projects", Method: http.MethodGet,
		Path:    "/api/apps/bugsink/projects",
		Summary: "错误追踪项目列表",
		Description: "经 Hive BFF 读取 Bugsink 项目（id/slug/名称/可见性/事件计数）。" +
			"DSN 不在列表返回，只在管理员接入向导接口出现。",
		Tags: tags, Errors: []int{401, 403, 500, 503},
	}, s.bugsinkProjects)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issues", Method: http.MethodGet,
		Path:    "/api/apps/bugsink/issues",
		Summary: "错误 issue 列表",
		Description: "按项目/状态/搜索/排序读取 issue；cursor 透传上游，pageSize 由 BFF 截断。" +
			"上游没有 total，响应用 hasMore 表示是否还有更多。",
		Tags: tags, Errors: []int{400, 401, 403, 500, 503},
	}, s.bugsinkIssues)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-get", Method: http.MethodGet,
		Path:    "/api/apps/bugsink/issues/{issueID}",
		Summary: "错误 issue 详情",
		Description: "支持 friendly id（OMNI-WEB-8）或上游 UUID；返回归一化 issue、最近事件堆栈与标签。" +
			"标签/堆栈读取失败按块降级（degraded 布尔）。",
		Tags: tags, Errors: []int{401, 403, 404, 500, 503},
	}, s.bugsinkIssueGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-events", Method: http.MethodGet,
		Path:    "/api/apps/bugsink/issues/{issueID}/events",
		Summary: "issue 的事件列表",
		Tags:    tags, Errors: []int{401, 403, 404, 500, 503},
	}, s.bugsinkIssueEvents)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-event-get", Method: http.MethodGet,
		Path:        "/api/apps/bugsink/events/{eventID}",
		Summary:     "事件详情",
		Description: "返回事件 data 与 stacktrace_md；remote_addr/授权头/URL 查询串等敏感字段已脱敏。",
		Tags:        tags, Errors: []int{401, 403, 404, 500, 503},
	}, s.bugsinkEventGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-history", Method: http.MethodGet,
		Path:        "/api/apps/bugsink/issues/{issueID}/history",
		Summary:     "issue 时间线（状态变更与评论）",
		Description: "上游 service token 写入的 user 恒为 null；操作者以 Hive 审计为准。",
		Tags:        tags, Errors: []int{401, 403, 404, 500, 503},
	}, s.bugsinkIssueHistory)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-setup", Method: http.MethodGet,
		Path:        "/api/apps/bugsink/setup/{project}",
		Summary:     "项目接入信息（DSN）",
		Description: "仅管理员且具备 bugtracker:manage 可见；只返回 slug 与 DSN，DSN 不写日志/审计。",
		Tags:        tags, Errors: []int{401, 403, 404, 500, 503},
	}, s.bugsinkSetup)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-comment", Method: http.MethodPost,
		Path:    "/api/apps/bugsink/issues/{issueID}/comments",
		Summary: "发表 issue 评论",
		Description: "正文加 [Hive/<username>] 前缀后写入 Bugsink；Hive 审计只记长度与 sha256，不记正文。" +
			"需要 bugtracker:triage。",
		Tags: tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.bugsinkIssueComment)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-action", Method: http.MethodPost,
		Path:    "/api/apps/bugsink/issues/{issueID}/actions/{action}",
		Summary: "单条 issue 处置",
		Description: "resolve / resolve-next / resolve-latest / mute / mute-for / mute-until / unmute。" +
			"动作非幂等，BFF 不自动重试；需要 bugtracker:triage，并写 Hive 审计。",
		Tags: tags, Errors: []int{400, 401, 403, 404, 500, 503},
	}, s.bugsinkIssueAction)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-bugsink-issue-batch", Method: http.MethodPost,
		Path:        "/api/apps/bugsink/issues/batch",
		Summary:     "批量 issue 处置",
		Description: "最多 50 条，逐条执行并返回逐条结果；部分失败不回滚。需要 bugtracker:triage，写一条批量审计。",
		Tags:        tags, Errors: []int{400, 401, 403, 500, 503},
	}, s.bugsinkIssueBatch)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (s *appsAPI) bugsinkReady() error {
	if state := s.cfg.BugsinkState(); !state.Ready {
		return withNoStore(notConfigured(state))
	}
	return nil
}

func (s *appsAPI) bugsinkProjects(ctx context.Context, _ *appProjectsInput) (*appProjectsOutput, error) {
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	projects, upstreamErr := s.bugsink.ListProjects(ctx)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "list projects", upstreamErr)
	}
	items := make([]appProjectDTO, 0, len(projects))
	for _, project := range projects {
		items = append(items, projectDTO(project))
	}
	return &appProjectsOutput{CacheControl: "private, max-age=3", Body: appProjectsResponse{Items: items}}, nil
}

func (s *appsAPI) bugsinkIssues(ctx context.Context, in *appIssuesInput) (*appIssuesOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	query, apiErr := s.bugsinkIssueQuery(ctx, in)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	pageSize := clampPageSize(in.PageSize)
	page, upstreamErr := s.bugsink.ListIssues(ctx, query, pageSize+1)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "list issues", upstreamErr)
	}
	hasMore := len(page.Results) > pageSize
	if hasMore {
		page.Results = page.Results[:pageSize]
	}
	items := make([]appIssueDTO, 0, len(page.Results))
	for _, issue := range page.Results {
		items = append(items, issueDTO(issue))
	}
	next := apps.CursorFromNext(derefString(page.Next))
	if next != "" {
		hasMore = true
	}
	return &appIssuesOutput{CacheControl: "private, max-age=3", Body: appIssuesResponse{
		Items: items, NextCursor: next, HasMore: hasMore,
	}}, nil
}

func (s *appsAPI) bugsinkIssueGet(ctx context.Context, in *appIssueInput) (*appIssueDetailOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	issue, upstreamErr := s.bugsink.FindIssue(ctx, in.IssueID, 0, "all")
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "get issue", upstreamErr)
	}
	out := appIssueDetailDTO{
		Issue:        issueDTO(issue),
		Tags:         []appTagDTO{},
		StacktraceMD: "",
	}
	if tags, tagsErr := s.bugsink.ListTags(ctx, issue.ID); tagsErr == nil {
		for _, tag := range tags {
			out.Tags = append(out.Tags, appTagDTO{Key: tag.Key, Value: tag.Value, Count: tag.Count})
		}
	} else {
		out.TagsDegraded = true
	}
	events, eventsErr := s.bugsink.ListEvents(ctx, issue.ID, "", 1)
	if eventsErr == nil && len(events.Results) > 0 {
		if event, eventErr := s.bugsink.GetEvent(ctx, events.Results[0].ID); eventErr == nil {
			out.StacktraceMD = event.StacktraceMD
		} else {
			out.StacktraceDegraded = true
		}
	} else {
		out.StacktraceDegraded = true
	}
	return &appIssueDetailOutput{CacheControl: "no-store", Body: out}, nil
}

func (s *appsAPI) bugsinkIssueEvents(ctx context.Context, in *appIssueEventsInput) (*appEventsOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	issue, upstreamErr := s.bugsink.FindIssue(ctx, in.IssueID, 0, "all")
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "resolve issue", upstreamErr)
	}
	pageSize := clampPageSize(in.PageSize)
	page, upstreamErr := s.bugsink.ListEvents(ctx, issue.ID, in.Cursor, pageSize)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "list issue events", upstreamErr)
	}
	items := make([]appEventSummaryDTO, 0, len(page.Results))
	for _, event := range page.Results {
		items = append(items, eventSummaryDTO(event))
	}
	next := apps.CursorFromNext(derefString(page.Next))
	return &appEventsOutput{CacheControl: "no-store", Body: appEventsResponse{
		Items: items, NextCursor: next, HasMore: next != "",
	}}, nil
}

func (s *appsAPI) bugsinkEventGet(ctx context.Context, in *appEventInput) (*appEventDetailOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	event, upstreamErr := s.bugsink.GetEvent(ctx, in.EventID)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "get event", upstreamErr)
	}
	return &appEventDetailOutput{CacheControl: "no-store", Body: appEventDetailDTO{
		appEventSummaryDTO: eventSummaryDTO(apps.EventListItem{
			ID: event.ID, EventID: event.EventID, Issue: event.Issue, Project: event.Project,
			Grouping: event.Grouping, Timestamp: event.Timestamp, IngestedAt: event.IngestedAt,
			DigestedAt: event.DigestedAt, DigestOrder: event.DigestOrder,
		}),
		StacktraceMD: event.StacktraceMD,
		Data:         redactEventData(event.Data),
	}}, nil
}

func (s *appsAPI) bugsinkIssueHistory(ctx context.Context, in *appIssueHistoryInput) (*appHistoryOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := s.requireCapability(ctx, capBugtrackerRead); apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	issue, upstreamErr := s.bugsink.FindIssue(ctx, in.IssueID, 0, "all")
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "resolve issue", upstreamErr)
	}
	pageSize := clampPageSize(in.PageSize)
	page, upstreamErr := s.bugsink.ListHistory(ctx, issue.ID, in.Cursor, pageSize)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "list issue history", upstreamErr)
	}
	items := make([]appHistoryDTO, 0, len(page.Results))
	for _, point := range page.Results {
		items = append(items, appHistoryDTO{
			ID: point.ID, Kind: point.Kind, Timestamp: point.Timestamp, Comment: point.Comment,
			UserDisplayName: point.UserDisplayName, TriggeringEvent: point.TriggeringEvent,
			Metadata: point.Metadata,
		})
	}
	next := apps.CursorFromNext(derefString(page.Next))
	return &appHistoryOutput{CacheControl: "no-store", Body: appHistoryResponse{
		Items: items, NextCursor: next, HasMore: next != "",
	}}, nil
}

func (s *appsAPI) bugsinkSetup(ctx context.Context, in *appSetupInput) (*appSetupOutput, error) {
	snap, apiErr := s.requireCapability(ctx, capBugtrackerManage)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	if !isAdmin(snap) {
		return nil, withNoStore(apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
			WithHint("应用接入信息仅管理员可查看"))
	}
	project, upstreamErr := s.bugsink.FindProject(ctx, in.Project)
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "project setup", upstreamErr)
	}
	// Never log or audit the DSN; it is only this response body.
	return &appSetupOutput{CacheControl: "no-store", Body: appSetupResponse{Slug: project.Slug, DSN: project.DSN}}, nil
}

func (s *appsAPI) bugsinkIssueComment(ctx context.Context, in *appCommentInput) (*appCommentOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := s.requireCapability(ctx, capBugtrackerTriage)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	text := strings.TrimSpace(in.Body.Comment)
	if text == "" {
		return nil, withNoStore(validationError("评论不能为空", "body.comment"))
	}
	prefix := "[Hive/" + snap.Account.Username + "] "
	if utf8.RuneCountInString(prefix+text) > 4000 {
		return nil, withNoStore(validationError("评论最长 4000 字（含 Hive 前缀）", "body.comment"))
	}
	issue, upstreamErr := s.bugsink.FindIssue(ctx, in.IssueID, 0, "all")
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "resolve issue", upstreamErr)
	}
	if _, upstreamErr := s.bugsink.CreateComment(ctx, issue.ID, prefix+text); upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "create comment", upstreamErr)
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "bugtracker.issue.comment",
			TargetKind: "bugtracker_issue",
			TargetID:   &issue.FriendlyID,
			Summary:    "评论错误追踪 issue",
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"friendlyId": issue.FriendlyID,
				"upstreamId": issue.ID,
				"action":     "comment",
				"length":     utf8.RuneCountInString(text),
				"sha256":     sha256Hex(text),
			},
		})
	})
	if err != nil {
		// The upstream write already happened; be explicit instead of silently
		// pretending the audit exists.
		return nil, withNoStore(apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "评论已提交，但审计写入失败").
			WithHint("请联系管理员核查审计日志"))
	}
	return &appCommentOutput{CacheControl: "no-store", Body: appCommentResponse{OK: true, FriendlyID: issue.FriendlyID}}, nil
}

var allowedBugtrackerActions = map[string]string{
	"resolve":        "bugtracker.issue.resolve",
	"resolve-next":   "bugtracker.issue.resolve",
	"resolve-latest": "bugtracker.issue.resolve",
	"mute":           "bugtracker.issue.mute",
	"mute-for":       "bugtracker.issue.mute",
	"mute-until":     "bugtracker.issue.mute",
	"unmute":         "bugtracker.issue.mute",
}

func (s *appsAPI) bugsinkIssueAction(ctx context.Context, in *appActionInput) (*appActionOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := s.requireCapability(ctx, capBugtrackerTriage)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	auditType, ok := allowedBugtrackerActions[in.Action]
	if !ok {
		return nil, withNoStore(validationError("不支持的处置动作", "path.action"))
	}
	issue, upstreamErr := s.bugsink.FindIssue(ctx, in.IssueID, 0, "all")
	if upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "resolve issue", upstreamErr)
	}
	body, apiErr := actionBody(in)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if upstreamErr := s.bugsink.IssueAction(ctx, issue.ID, in.Action, body); upstreamErr != nil {
		return nil, s.mapUpstreamError(ctx, "issue action "+in.Action, upstreamErr)
	}
	if err := s.auditIssueAction(ctx, snap, auditType, issue, in.Action); err != nil {
		return nil, withNoStore(apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "处置已执行，但审计写入失败").
			WithHint("请联系管理员核查审计日志"))
	}
	return &appActionOutput{CacheControl: "no-store", Body: appActionResponse{
		OK: true, FriendlyID: issue.FriendlyID, Action: in.Action,
	}}, nil
}

func (s *appsAPI) bugsinkIssueBatch(ctx context.Context, in *appBatchInput) (*appBatchOutput, error) {
	if apiErr := s.bugsinkReady(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := s.requireCapability(ctx, capBugtrackerTriage)
	if apiErr != nil {
		return nil, withNoStore(apiErr)
	}
	if len(in.Body.Items) == 0 || len(in.Body.Items) > 50 {
		return nil, withNoStore(validationError("批量处置需要 1-50 条", "body.items"))
	}

	results := make([]appBatchItemResult, 0, len(in.Body.Items))
	okCount, failedCount := 0, 0
	resolved := make(map[string]apps.Issue, len(in.Body.Items))
	auditItems := make([]map[string]any, 0, len(in.Body.Items))

	for index, item := range in.Body.Items {
		result := appBatchItemResult{Index: index, IssueID: item.IssueID, Action: item.Action}
		auditItem := map[string]any{"id": item.IssueID, "action": item.Action}

		if _, ok := allowedBugtrackerActions[item.Action]; !ok {
			result.ErrorCode = string(apierr.CodeValidation)
			result.Message = "不支持的处置动作"
			failedCount++
			auditItem["ok"] = false
			results = append(results, result)
			auditItems = append(auditItems, auditItem)
			continue
		}

		issue, seen := resolved[item.IssueID]
		if !seen {
			var upstreamErr *apps.Error
			issue, upstreamErr = s.bugsink.FindIssue(ctx, item.IssueID, 0, "all")
			if upstreamErr != nil {
				result.ErrorCode = string(appErrorCode(upstreamErr))
				result.Message = appErrorMessage(upstreamErr)
				failedCount++
				auditItem["ok"] = false
				results = append(results, result)
				auditItems = append(auditItems, auditItem)
				continue
			}
			resolved[item.IssueID] = issue
		}
		result.FriendlyID = issue.FriendlyID
		auditItem["friendlyId"] = issue.FriendlyID
		auditItem["upstreamId"] = issue.ID

		if upstreamErr := s.bugsink.IssueAction(ctx, issue.ID, item.Action, nil); upstreamErr != nil {
			result.ErrorCode = string(appErrorCode(upstreamErr))
			result.Message = appErrorMessage(upstreamErr)
			failedCount++
			auditItem["ok"] = false
		} else {
			result.OK = true
			okCount++
			auditItem["ok"] = true
		}
		results = append(results, result)
		auditItems = append(auditItems, auditItem)
	}

	meta := requestMetaFrom(ctx)
	severity := audit.SeverityInfo
	if failedCount > 0 {
		severity = audit.SeverityWarning
	}
	err := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "bugtracker.issue.batch",
			TargetKind: "bugtracker_issue",
			Summary:    "批量处置错误追踪 issue",
			Severity:   severity,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"count":  len(in.Body.Items),
				"ok":     okCount,
				"failed": failedCount,
				"items":  auditItems,
			},
		})
	})
	if err != nil {
		return nil, withNoStore(apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "批量处置已执行，但审计写入失败").
			WithHint("请联系管理员核查审计日志"))
	}
	return &appBatchOutput{CacheControl: "no-store", Body: appBatchResponse{
		Items: results, OKCount: okCount, FailedCount: failedCount,
	}}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func (s *appsAPI) bugsinkIssueQuery(ctx context.Context, in *appIssuesInput) (apps.IssueQuery, error) {
	query := apps.IssueQuery{Q: strings.TrimSpace(in.Q), Cursor: strings.TrimSpace(in.Cursor)}
	if len(query.Q) > 200 {
		return query, validationError("搜索词最长 200 字", "query.q")
	}
	if len(query.Cursor) > 1024 {
		return query, validationError("游标过长", "query.cursor")
	}
	switch in.Status {
	case "", "all", "open", "unresolved", "resolved", "muted":
		query.State = in.Status
	default:
		return query, validationError("status 只支持 open|unresolved|resolved|muted|all", "query.status")
	}
	switch in.Sort {
	case "":
	case "last_seen", "lastSeen":
		query.Sort = "last_seen"
	case "most_events", "events", "digested_event_count":
		query.Sort = "digested_event_count"
	case "digest_order":
		query.Sort = "digest_order"
	default:
		return query, validationError("sort 只支持 last_seen|most_events|digest_order", "query.sort")
	}
	switch in.Order {
	case "":
	case "asc", "desc":
		query.Order = in.Order
	default:
		return query, validationError("order 只支持 asc|desc", "query.order")
	}
	if project := strings.TrimSpace(in.Project); project != "" {
		if id, err := strconv.Atoi(project); err == nil && id > 0 {
			query.Project = id
		} else {
			resolved, upstreamErr := s.bugsink.FindProject(ctx, project)
			if upstreamErr != nil {
				return query, s.mapUpstreamError(ctx, "resolve project", upstreamErr)
			}
			query.Project = resolved.ID
		}
	}
	return query, nil
}

func actionBody(in *appActionInput) (any, *apierr.Error) {
	switch in.Action {
	case "mute-for", "mute-until":
		if in.Body == nil {
			return nil, validationError("需要 periodName 与 1-100 的 nrOfPeriods", "body")
		}
		period := firstNonEmptyString(in.Body.PeriodName, in.Body.PeriodNameSnake)
		nr := in.Body.NrOfPeriods
		if nr == 0 {
			nr = in.Body.NrOfPeriodsSnake
		}
		if period == "" || nr <= 0 || nr > 100 {
			return nil, validationError("需要 periodName 与 1-100 的 nrOfPeriods", "body")
		}
		body := map[string]any{"period_name": period, "nr_of_periods": nr}
		if in.Action == "mute-until" {
			threshold := in.Body.GteThreshold
			if threshold == 0 {
				threshold = in.Body.GteThresholdSnake
			}
			if threshold <= 0 {
				return nil, validationError("mute-until 需要正的 gteThreshold（音量条件）", "body.gteThreshold")
			}
			body["gte_threshold"] = threshold
		}
		return body, nil
	default:
		return nil, nil
	}
}

func (s *appsAPI) auditIssueAction(ctx context.Context, snap session.Snapshot, eventType string, issue apps.Issue, action string) error {
	meta := requestMetaFrom(ctx)
	return db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  eventType,
			TargetKind: "bugtracker_issue",
			TargetID:   &issue.FriendlyID,
			Summary:    "处置错误追踪 issue",
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"friendlyId": issue.FriendlyID,
				"upstreamId": issue.ID,
				"action":     action,
			},
		})
	})
}

func projectDTO(project apps.Project) appProjectDTO {
	return appProjectDTO{
		ID: project.ID, Slug: project.Slug, Name: project.Name, Visibility: project.Visibility,
		DigestedEventCount: project.DigestedEventCount, StoredEventCount: project.StoredEventCount,
	}
}

func issueDTO(issue apps.Issue) appIssueDTO {
	return appIssueDTO{
		ID: issue.ID, FriendlyID: issue.FriendlyID, ProjectID: issue.Project, DigestOrder: issue.DigestOrder,
		Type: issue.CalculatedType, Value: issue.CalculatedValue, Transaction: issue.Transaction,
		DigestedEventCount: issue.DigestedEventCount, StoredEventCount: issue.StoredEventCount,
		FirstSeen: issue.FirstSeen, LastSeen: issue.LastSeen,
		IsResolved: issue.IsResolved, IsResolvedUnconditionally: issue.IsResolvedUnconditionally,
		IsResolvedByNextRelease: issue.IsResolvedByNextRelease, IsMuted: issue.IsMuted,
		UnmuteAfter: issue.UnmuteAfter,
		FixedAt:     emptyIfNil(issue.FixedAt), EventsAt: emptyIfNil(issue.EventsAt),
	}
}

func eventSummaryDTO(event apps.EventListItem) appEventSummaryDTO {
	return appEventSummaryDTO{
		ID: event.ID, EventID: event.EventID, IssueID: event.Issue, ProjectID: event.Project,
		Grouping: event.Grouping, Timestamp: event.Timestamp, IngestedAt: event.IngestedAt,
		DigestedAt: event.DigestedAt, DigestOrder: event.DigestOrder,
	}
}

func clampPageSize(value int) int {
	if value < 1 {
		return 20
	}
	if value > 100 {
		return 100
	}
	return value
}

func emptyIfNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// appErrorCode/message translate an upstream failure for a single batch item
// without failing the whole request.
func appErrorCode(upstreamErr *apps.Error) apierr.Code {
	switch upstreamErr.Kind {
	case apps.KindDenied:
		return apierr.CodeAppUpstreamDenied
	case apps.KindRateLimited:
		return apierr.CodeRateLimited
	case apps.KindNotFound:
		return apierr.CodeNotFound
	case apps.KindBadRequest:
		return apierr.CodeValidation
	default:
		return apierr.CodeAppUnavailable
	}
}

func appErrorMessage(upstreamErr *apps.Error) string {
	switch upstreamErr.Kind {
	case apps.KindDenied:
		return "应用拒绝了该操作（能力不足）"
	case apps.KindRateLimited:
		return "应用限流，请稍后重试"
	case apps.KindNotFound:
		return "issue 不存在或已不可见"
	case apps.KindBadRequest:
		return "应用拒绝了该操作"
	default:
		return "应用暂时不可用"
	}
}

// redactEventData removes credential-shaped and PII-shaped values from the raw
// Sentry document before it crosses the BFF boundary. The upstream itself is
// trusted with the full document; Hive's browser clients are not.
func redactEventData(data map[string]any) map[string]any {
	if data == nil {
		return map[string]any{}
	}
	return redactValue(data, 0).(map[string]any)
}

func redactValue(value any, depth int) any {
	if depth > 8 {
		return nil
	}
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			switch strings.ToLower(key) {
			case "remote_addr", "authorization", "cookie", "set-cookie", "x-api-key":
				out[key] = "[redacted]"
			case "url":
				if raw, ok := item.(string); ok {
					out[key] = stripURLQuery(raw)
					continue
				}
				out[key] = redactValue(item, depth+1)
			default:
				out[key] = redactValue(item, depth+1)
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = redactValue(item, depth+1)
		}
		return out
	default:
		return value
	}
}

func stripURLQuery(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.User = nil
	return parsed.String()
}
