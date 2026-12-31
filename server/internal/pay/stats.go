package pay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// OrderStatsSummary is the order count summary for a window.
type OrderStatsSummary struct {
	Created   int `json:"created"`
	Confirmed int `json:"confirmed"`
	Unpaid    int `json:"unpaid"`
	Disputed  int `json:"disputed"`
}

// OrderDayBucket is one UTC day of the order series. Empty days are omitted
// (no fabricated zeros) and buckets are ordered by day ascending.
type OrderDayBucket struct {
	Day       string `json:"day"`
	Created   int    `json:"created"`
	Confirmed int    `json:"confirmed"`
	Unpaid    int    `json:"unpaid"`
	Disputed  int    `json:"disputed"`
}

func orderStatsWhereArgs(appIDs []string, from, to *time.Time) (string, []any) {
	where := []string{}
	args := []any{}
	if appIDs != nil {
		args = append(args, appIDs)
		where = append(where, fmt.Sprintf("app_id = ANY($%d::uuid[])", len(args)))
	}
	if from != nil {
		args = append(args, *from)
		where = append(where, fmt.Sprintf("created_at >= $%d", len(args)))
	}
	if to != nil {
		args = append(args, *to)
		where = append(where, fmt.Sprintf("created_at < $%d", len(args)))
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

func orderStatsSummaryQuery(ctx context.Context, q pgx.Tx, appIDs []string, from, to *time.Time) (OrderStatsSummary, error) {
	clause, args := orderStatsWhereArgs(appIDs, from, to)
	var summary OrderStatsSummary
	err := q.QueryRow(ctx, `
SELECT count(*)::int,
       count(*) FILTER (WHERE payment_status = 'CONFIRMED')::int,
       count(*) FILTER (WHERE payment_status = 'UNPAID')::int,
       count(*) FILTER (WHERE payment_status = 'DISPUTED')::int
FROM pay_orders`+clause, args...).Scan(&summary.Created, &summary.Confirmed, &summary.Unpaid, &summary.Disputed)
	if err != nil {
		return OrderStatsSummary{}, fmt.Errorf("pay: order stats summary: %w", err)
	}
	return summary, nil
}

func orderStatsSeriesQuery(ctx context.Context, q pgx.Tx, appIDs []string, from, to *time.Time) ([]OrderDayBucket, error) {
	clause, args := orderStatsWhereArgs(appIDs, from, to)
	rows, err := q.Query(ctx, `
SELECT to_char(date_trunc('day', created_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS day,
       count(*)::int,
       count(*) FILTER (WHERE payment_status = 'CONFIRMED')::int,
       count(*) FILTER (WHERE payment_status = 'UNPAID')::int,
       count(*) FILTER (WHERE payment_status = 'DISPUTED')::int
FROM pay_orders`+clause+`
GROUP BY 1
ORDER BY 1 ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("pay: order stats series: %w", err)
	}
	defer rows.Close()
	series := make([]OrderDayBucket, 0)
	for rows.Next() {
		var b OrderDayBucket
		if err := rows.Scan(&b.Day, &b.Created, &b.Confirmed, &b.Unpaid, &b.Disputed); err != nil {
			return nil, fmt.Errorf("pay: order stats series scan: %w", err)
		}
		series = append(series, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pay: order stats series rows: %w", err)
	}
	return series, nil
}

// OrderStatsWithSeries returns the order count summary and (when withSeries is
// true) the per-UTC-day series from a single repeatable-read read-only
// transaction, so the series buckets always sum to the returned summary even
// while concurrent orders are created. appIDs nil means all apps; an empty
// non-nil slice means no visible apps (zero summary, empty series). The series
// is non-nil when requested (empty slice when the window has no orders).
func (s *Store) OrderStatsWithSeries(ctx context.Context, appIDs []string, from, to *time.Time, withSeries bool) (OrderStatsSummary, []OrderDayBucket, error) {
	if appIDs != nil && len(appIDs) == 0 {
		return OrderStatsSummary{}, []OrderDayBucket{}, nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return OrderStatsSummary{}, nil, fmt.Errorf("pay: order stats snapshot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	summary, err := orderStatsSummaryQuery(ctx, tx, appIDs, from, to)
	if err != nil {
		return OrderStatsSummary{}, nil, err
	}
	var series []OrderDayBucket
	if withSeries {
		series, err = orderStatsSeriesQuery(ctx, tx, appIDs, from, to)
		if err != nil {
			return OrderStatsSummary{}, nil, err
		}
		if series == nil {
			series = []OrderDayBucket{}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderStatsSummary{}, nil, fmt.Errorf("pay: order stats snapshot commit: %w", err)
	}
	return summary, series, nil
}
