package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
)

// overviewResponse is the workbench's one-screen payload: identity, resource
// counters, renderable metrics and the five most recent human-readable audit
// facts. Raw values live in `technical` sub-objects.
type overviewResponse struct {
	Account        AccountDTO        `json:"account"`
	Summary        overviewSummary   `json:"summary"`
	Metrics        []overviewMetric  `json:"metrics"`
	RecentActivity []activityDTO     `json:"recentActivity"`
	Technical      overviewTechnical `json:"technical"`
}

type overviewSummary struct {
	ProxyTunnelsActive  int64 `json:"proxyTunnelsActive"`
	ClientTunnelsActive int64 `json:"clientTunnelsActive"`
	TokensActive        int64 `json:"tokensActive"`
	CapabilitiesCount   int64 `json:"capabilitiesCount"`
}

type overviewMetric struct {
	Key         string `json:"key" enum:"proxy-tunnels,client-tunnels,tokens,capabilities" doc:"指标标识"`
	Label       string `json:"label" doc:"指标中文名"`
	Description string `json:"description" doc:"口径说明"`
	Value       int64  `json:"value" doc:"当前值"`
	Unit        string `json:"unit" doc:"单位"`
	Href        string `json:"href" doc:"管理该资源的页面路径"`
}

type activityDTO struct {
	ID            string            `json:"id" doc:"审计事件 id（字符串，避免 JS 精度丢失）"`
	Type          string            `json:"type" doc:"原始事件类型"`
	TypeLabel     string            `json:"typeLabel" doc:"事件类型人话"`
	Summary       string            `json:"summary" doc:"后端生成的人话摘要"`
	ActorName     string            `json:"actorName" doc:"操作者用户名快照"`
	Severity      string            `json:"severity" enum:"info,warning,error,critical" doc:"原始严重级"`
	SeverityLabel string            `json:"severityLabel" doc:"严重级人话"`
	OccurredAt    time.Time         `json:"occurredAt" doc:"发生时间"`
	RelativeTime  string            `json:"relativeTime" doc:"相对时间（服务端计算，列表可直接渲染）"`
	Technical     activityTechnical `json:"technical" doc:"原始值（技术详情）"`
}

type activityTechnical struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Severity   string  `json:"severity" enum:"info,warning,error,critical"`
	TargetKind string  `json:"targetKind,omitempty"`
	TargetID   *string `json:"targetId,omitempty"`
	IP         *string `json:"ip,omitempty"`
}

type overviewTechnical struct {
	Counts      overviewSummary `json:"counts" doc:"原始计数（与 summary 同值，供技术详情复用）"`
	GeneratedAt time.Time       `json:"generatedAt" doc:"本次聚合时间"`
}

type overviewOutput struct {
	Body overviewResponse
}

func registerOverview(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "overview-get",
		Method:      http.MethodGet,
		Path:        "/api/overview",
		Summary:     "工作台一屏聚合",
		Description: "一次返回账号摘要、HTTP 隧道/客户端隧道与令牌计数、有效能力数与最近 5 条人话审计摘要；首登强改密账号返回 403。",
		Tags:        []string{"overview"},
		Errors:      []int{401, 403, 500, 503},
	}, a.overview)
}

func (a *api) overview(ctx context.Context, _ *struct{}) (*overviewOutput, error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录")
	}

	// One read-only transaction gives the three queries the same snapshot.
	tx, err := a.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, internalError(a.logger, "begin overview transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	counts, err := qtx.GetAccountResourceCounts(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "overview resource counts", err)
	}

	capabilities, err := qtx.ListEffectiveCapabilities(ctx, sqlcgen.ListEffectiveCapabilitiesParams{
		AccountID:       snap.AccountID,
		ParentAccountID: nullableString(snap.Account.ParentAccountID),
	})
	if err != nil {
		return nil, internalError(a.logger, "overview capabilities", err)
	}

	events, err := qtx.ListAuditEvents(ctx, sqlcgen.ListAuditEventsParams{
		AccountID: &snap.AccountID,
		PageSize:  5,
	})
	if err != nil {
		return nil, internalError(a.logger, "overview recent activity", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit overview transaction", err)
	}

	now := time.Now()
	summary := overviewSummary{
		ProxyTunnelsActive:  counts.ProxyTunnelsActive,
		ClientTunnelsActive: counts.ClientTunnelsActive,
		TokensActive:        counts.TokensActive,
		CapabilitiesCount:   int64(len(capabilities)),
	}

	activity := make([]activityDTO, 0, len(events))
	for _, row := range events {
		summaryText := row.Summary
		if summaryText == "" {
			summaryText = humanize.EventTypeLabel(row.EventType)
		}
		occurredAt := row.CreatedAt.Time
		activity = append(activity, activityDTO{
			ID:            strconv.FormatInt(row.ID, 10),
			Type:          row.EventType,
			TypeLabel:     humanize.EventTypeLabel(row.EventType),
			Summary:       summaryText,
			ActorName:     row.ActorName,
			Severity:      row.Severity,
			SeverityLabel: humanize.SeverityLabel(row.Severity),
			OccurredAt:    occurredAt,
			RelativeTime:  humanize.RelativeTime(occurredAt, now),
			Technical: activityTechnical{
				ID:         strconv.FormatInt(row.ID, 10),
				Type:       row.EventType,
				Severity:   row.Severity,
				TargetKind: row.TargetKind,
				TargetID:   row.TargetID,
			},
		})
	}

	return &overviewOutput{Body: overviewResponse{
		Account:        accountDTO(snap.Account),
		Summary:        summary,
		Metrics:        overviewMetrics(summary),
		RecentActivity: activity,
		Technical: overviewTechnical{
			Counts:      summary,
			GeneratedAt: now,
		},
	}}, nil
}

func overviewMetrics(s overviewSummary) []overviewMetric {
	return []overviewMetric{
		{
			Key:         "proxy-tunnels",
			Label:       "HTTP 隧道（代理）",
			Description: "已生效、正在对外提供访问的 HTTP 隧道（代理形态，无客户端）",
			Value:       s.ProxyTunnelsActive,
			Unit:        "个",
			Href:        "/tunnels?mode=proxy",
		},
		{
			Key:         "client-tunnels",
			Label:       "客户端隧道",
			Description: "已生效且未到期的客户端隧道（FRPC）",
			Value:       s.ClientTunnelsActive,
			Unit:        "条",
			Href:        "/tunnels?mode=tunnel",
		},
		{
			Key:         "tokens",
			Label:       "访问令牌",
			Description: "未吊销、未过期的 API 令牌",
			Value:       s.TokensActive,
			Unit:        "把",
			Href:        "/tokens",
		},
		{
			Key:         "capabilities",
			Label:       "可用能力",
			Description: "当前账号有效能力数（含继承）",
			Value:       s.CapabilitiesCount,
			Unit:        "项",
			Href:        "/account",
		},
	}
}
