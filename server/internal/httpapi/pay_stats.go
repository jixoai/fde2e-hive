// PAY（交易）订单统计：按天时序汇总。
//
//	GET /api/pay/stats/orders?bucket=day&from=&to=
//
// 可见范围与订单列表一致（admin/pay:admin 全量，否则仅本人拥有或被分配应用）。
// 需要 pay:read（或任一分配，入口门同订单列表）。
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

func init() { registerAPISlice("pay-stats", registerPayStats) }

func registerPayStats(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-orders-stats",
		Method:      http.MethodGet,
		Path:        "/api/pay/stats/orders",
		Summary:     "交易订单统计（按天时序）",
		Description: "返回订单窗口汇总 summary；bucket=day 才返回按 UTC 日分桶的 series，空桶省略、升序、各桶求和等于同窗口 summary（同一 repeatable-read 快照）。from/to 为 RFC3339（to 不含）。可见范围与订单列表一致（admin/pay:admin 全量，否则仅本人拥有或被分配应用的订单），需 pay:read。",
		Tags:        []string{"pay"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.payOrderStats)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type payOrderStatsInput struct {
	From   string `query:"from" doc:"开始时间（RFC3339，含）"`
	Bucket string `query:"bucket" doc:"时间桶粒度（仅支持 day）；day 时返回按 UTC 日分桶序列 series"`
	To     string `query:"to" doc:"结束时间（RFC3339，不含）"`
}

type payOrderStatsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Summary pay.OrderStatsSummary `json:"summary" doc:"订单窗口汇总"`
		Series  *[]pay.OrderDayBucket `json:"series,omitempty" doc:"bucket=day 时返回的按 UTC 日分桶序列（空桶省略，升序；求和等于 summary；无数据时为空数组）"`
	}
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func payStatsValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func (a *api) payOrderStats(ctx context.Context, in *payOrderStatsInput) (*payOrderStatsOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	var from, to *time.Time
	if raw := strings.TrimSpace(in.From); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, payStatsValidationError("from 必须是 RFC3339 时间", "query.from")
		}
		from = &t
	}
	if raw := strings.TrimSpace(in.To); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, payStatsValidationError("to 必须是 RFC3339 时间", "query.to")
		}
		to = &t
	}
	if from != nil && to != nil && from.After(*to) {
		return nil, payStatsValidationError("from 不能晚于 to", "query.to")
	}
	bucket := strings.TrimSpace(in.Bucket)
	if bucket != "" && bucket != "day" {
		return nil, payStatsValidationError("bucket 只支持 day", "query.bucket")
	}
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	var appIDs []string
	if !globalView {
		owned, err := a.pay.ListApps(actx, &acc.snap.AccountID)
		if err != nil {
			return nil, payMapError(a, "list owned apps", err)
		}
		seen := map[string]bool{}
		appIDs = make([]string, 0, len(owned))
		for _, app := range owned {
			if seen[app.ID] {
				continue
			}
			seen[app.ID] = true
			appIDs = append(appIDs, app.ID)
		}
		assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
		if aerr != nil {
			return nil, aerr
		}
		for _, item := range assignments {
			if seen[item.AppID] {
				continue
			}
			seen[item.AppID] = true
			appIDs = append(appIDs, item.AppID)
		}
	}
	summary, series, err := a.pay.OrderStatsWithSeries(actx, appIDs, from, to, bucket == "day")
	if err != nil {
		return nil, payMapError(a, "order stats", err)
	}
	out := &payOrderStatsOutput{CacheControl: "no-store"}
	out.Body.Summary = summary
	if bucket == "day" {
		// OrderStatsWithSeries returns a non-nil slice when withSeries=true.
		out.Body.Series = &series
	}
	return out, nil
}
