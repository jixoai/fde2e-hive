package sms

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

const usageSeriesTestDB = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func usageSeriesPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		url = usageSeriesTestDB
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-sms-series-test"})
	if err != nil {
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// TestUsageSeriesPartitionsMessagesByFirstDay pins the series contract:
// every message belongs to exactly one UTC-day bucket (its earliest event in
// the window), classified by its latest outcome in the window; bucket sums
// equal the Usage summary for the same window; empty days are omitted.
func TestUsageSeriesPartitionsMessagesByFirstDay(t *testing.T) {
	pool := usageSeriesPool(t)
	ctx := context.Background()
	store := NewStore(pool)

	var groupID string
	rawID, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	suffix := strings.ToLower(rawID)[:8]
	if err := pool.QueryRow(ctx, `
INSERT INTO sms_groups (slug, name) VALUES ($1, $2) RETURNING id::text`, "series"+suffix, "系列组").Scan(&groupID); err != nil {
		t.Fatalf("create group: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sms_groups WHERE id = $1::uuid`, groupID)
	})
	var otherGroupID string
	if err := pool.QueryRow(ctx, `
INSERT INTO sms_groups (slug, name) VALUES ($1, $2) RETURNING id::text`, "other"+suffix, "另一组").Scan(&otherGroupID); err != nil {
		t.Fatalf("create other group: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sms_groups WHERE id = $1::uuid`, otherGroupID)
	})

	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 0, 5, 0, 0, time.UTC)
	day3 := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)

	insertMsg := func(group string, created time.Time, toHash byte) string {
		var id string
		if err := pool.QueryRow(ctx, `
INSERT INTO sms_messages (group_id, provider, to_masked, to_hash, status, created_at, updated_at)
VALUES ($1::uuid, 'aliyun', '138****0000', $2, 'sent', $3, $3) RETURNING id::text`,
			group, strings.Repeat(string(toHash), 64), created).Scan(&id); err != nil {
			t.Fatalf("insert message: %v", err)
		}
		return id
	}
	insertEvent := func(group, messageID, outcome string, segments int, created time.Time) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
INSERT INTO sms_usage_events (group_id, message_id, provider, segments, outcome, created_at)
VALUES ($1::uuid, $2::uuid, 'aliyun', $3, $4, $5)`, group, messageID, segments, outcome, created); err != nil {
			t.Fatalf("insert usage event: %v", err)
		}
	}

	// m1: sent + delivered on day1 (same-day lifecycle, 2 segments).
	m1 := insertMsg(groupID, day1, 'a')
	insertEvent(groupID, m1, StatusSent, 2, day1)
	insertEvent(groupID, m1, StatusDelivered, 2, day1.Add(5*time.Second))
	// m2: failed on day1.
	m2 := insertMsg(groupID, day1, 'b')
	insertEvent(groupID, m2, StatusFailed, 1, day1.Add(time.Minute))
	// m3: cross-day — sent day1 23:55, delivered day2 00:05. Must count in day1
	// (first event) and classify as delivered (latest outcome), and be
	// identical in the summary.
	m3 := insertMsg(groupID, day2, 'c')
	insertEvent(groupID, m3, StatusSent, 1, day2.Add(-10*time.Minute))
	insertEvent(groupID, m3, StatusDelivered, 1, day2)
	// m4: failed day2, then delivery_failed day2 later → latest outcome wins in
	// the same bucket.
	m4 := insertMsg(groupID, day2, 'd')
	insertEvent(groupID, m4, StatusFailed, 1, day2.Add(time.Hour))
	insertEvent(groupID, m4, StatusDeliveryFailed, 3, day2.Add(2*time.Hour))
	// m5: day3 no events in window (outside from/to) — must not appear.
	m5 := insertMsg(groupID, day3, 'e')
	insertEvent(groupID, m5, StatusSent, 1, day3)
	// other group message must never leak into groupID series.
	mo := insertMsg(otherGroupID, day1, 'f')
	insertEvent(otherGroupID, mo, StatusDelivered, 4, day1)

	from := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	summary, _, err := store.Usage(ctx, []string{groupID}, &from, &to)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	series, err := store.UsageSeries(ctx, []string{groupID}, &from, &to)
	if err != nil {
		t.Fatalf("UsageSeries: %v", err)
	}
	// Days: day1 = m1 (delivered, 2 seg) + m2 (failed, 1 seg) + m3 (delivered, 1 seg);
	// day2 = m4 (delivery_failed, 3 seg). day3 is outside [from,to) so omitted.
	if len(series) != 2 {
		t.Fatalf("series = %+v, want 2 buckets (day1 + day2; day3 out of window; empty days omitted)", series)
	}
	if series[0].Day != "2026-12-20" || series[1].Day != "2026-12-21" {
		t.Fatalf("series days = %s, %s; want 2026-12-20, 2026-12-21 ascending", series[0].Day, series[1].Day)
	}
	want0 := UsageDayBucket{Day: "2026-12-20", Total: 3, Delivered: 2, Failed: 1, Segments: 4}
	want1 := UsageDayBucket{Day: "2026-12-21", Total: 1, DeliveryFailed: 1, Segments: 3}
	if series[0] != want0 || series[1] != want1 {
		t.Fatalf("series = %+v, want %+v, %+v", series, want0, want1)
	}
	var sum UsageDayBucket
	for _, b := range series {
		sum.Total += b.Total
		sum.Sent += b.Sent
		sum.Delivered += b.Delivered
		sum.Failed += b.Failed
		sum.DeliveryFailed += b.DeliveryFailed
		sum.Segments += b.Segments
	}
	if sum.Total != summary.Total || sum.Sent != summary.Sent || sum.Delivered != summary.Delivered ||
		sum.Failed != summary.Failed || sum.DeliveryFailed != summary.DeliveryFailed || sum.Segments != summary.Segments {
		t.Fatalf("series sum %+v != summary %+v", sum, summary)
	}
	if summary.Total != 4 || summary.Delivered != 2 || summary.Failed != 1 || summary.DeliveryFailed != 1 || summary.Segments != 7 {
		t.Fatalf("summary = %+v, want total=4 delivered=2 failed=1 deliveryFailed=1 segments=7", summary)
	}

	// Empty group set → empty series, no error.
	empty, err := store.UsageSeries(ctx, []string{}, &from, &to)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty groupIDs series = %+v, %v; want empty nil", empty, err)
	}

	// UsageWithSeries reads summary and series from ONE repeatable-read snapshot:
	// a concurrent committed append injected between the two queries must not
	// make the bucket sum diverge from the summary.
	var concurrentID string
	usageSeriesBetweenQueriesHook = func() {
		concurrentID = insertMsg(groupID, day2.Add(3*time.Hour), '9')
		insertEvent(groupID, concurrentID, StatusDelivered, 5, day2.Add(3*time.Hour))
	}
	t.Cleanup(func() { usageSeriesBetweenQueriesHook = nil })
	snapSummary, _, snapSeries, err := store.UsageWithSeries(ctx, []string{groupID}, &from, &to, true)
	usageSeriesBetweenQueriesHook = nil
	if err != nil {
		t.Fatalf("UsageWithSeries: %v", err)
	}
	if concurrentID == "" {
		t.Fatal("hook did not run")
	}
	if len(snapSeries) != 2 {
		t.Fatalf("snapshot series = %+v, want 2 buckets (concurrent append must be invisible)", snapSeries)
	}
	var snapSum UsageDayBucket
	for _, b := range snapSeries {
		snapSum.Total += b.Total
		snapSum.Sent += b.Sent
		snapSum.Delivered += b.Delivered
		snapSum.Failed += b.Failed
		snapSum.DeliveryFailed += b.DeliveryFailed
		snapSum.Segments += b.Segments
	}
	if snapSum.Total != snapSummary.Total || snapSum.Segments != snapSummary.Segments ||
		snapSum.Delivered != snapSummary.Delivered || snapSum.Failed != snapSummary.Failed ||
		snapSum.DeliveryFailed != snapSummary.DeliveryFailed {
		t.Fatalf("snapshot series sum %+v != summary %+v (summary/series are not one snapshot)", snapSum, snapSummary)
	}
	if snapSummary.Total != 4 {
		t.Fatalf("snapshot summary total = %d, want 4 (concurrent append must be invisible)", snapSummary.Total)
	}
	// Without withSeries the series stays nil and no snapshot error occurs.
	noSeriesSummary, _, noSeries, err := store.UsageWithSeries(ctx, []string{groupID}, &from, &to, false)
	if err != nil || noSeries != nil || noSeriesSummary.Total != 5 {
		t.Fatalf("UsageWithSeries(withSeries=false) = summary %+v series %v err %v; want total=5 (now includes concurrent write) and nil series", noSeriesSummary, noSeries, err)
	}
}
