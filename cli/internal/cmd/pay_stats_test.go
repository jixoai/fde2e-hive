package cmd

import (
	"net/http"
	"testing"
)

const payOrderStatsFixture = `{
  "summary": {"created": 3, "confirmed": 1, "unpaid": 1, "disputed": 1},
  "series": [
    {"day": "2026-12-20", "created": 2, "confirmed": 1, "unpaid": 1, "disputed": 0},
    {"day": "2026-12-22", "created": 1, "confirmed": 0, "unpaid": 0, "disputed": 1}
  ]
}`

func TestPayStatsDailyTableAndQuery(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, payOrderStatsFixture
	})
	code, stdout, stderr := runCLI(t, app, "",
		"pay", "stats", "--bucket", "day",
		"--from", "2026-12-20T00:00:00Z", "--to", "2026-12-27T00:00:00Z")
	if code != 0 {
		t.Fatalf("pay stats exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodGet || call.Path != "/api/pay/stats/orders" {
		t.Fatalf("call = %s %s, want GET /api/pay/stats/orders", call.Method, call.Path)
	}
	wantQuery := map[string]string{
		"bucket": "day",
		"from":   "2026-12-20T00:00:00Z",
		"to":     "2026-12-27T00:00:00Z",
	}
	for key, want := range wantQuery {
		if got := call.Query.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	mustContain(t, stdout, "CREATED", "pay stats summary header")
	mustContain(t, stdout, "CONFIRMED", "pay stats summary header")
	mustContain(t, stdout, "UNPAID", "pay stats summary header")
	mustContain(t, stdout, "DISPUTED", "pay stats summary header")
	mustContain(t, stdout, "DAY", "pay stats series header")
	mustContain(t, stdout, "2026-12-20", "pay stats series row")
	mustContain(t, stdout, "2026-12-22", "pay stats series row")
}

func TestPayStatsJSONKeepsSeries(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, payOrderStatsFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "-o", "json",
		"pay", "stats", "--bucket", "day")
	if code != 0 {
		t.Fatalf("pay stats json exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, `"series"`, "pay stats json series")
	mustContain(t, stdout, `"summary"`, "pay stats json summary")
	mustContain(t, stdout, `"2026-12-20"`, "pay stats json day")
}

func TestPayStatsTableOmitsSeriesTableWithoutSeries(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"summary":{"created":0,"confirmed":0,"unpaid":0,"disputed":0}}`
	})
	code, stdout, stderr := runCLI(t, app, "", "pay", "stats")
	if code != 0 {
		t.Fatalf("pay stats exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "CREATED", "pay stats summary header")
	mustNotContain(t, stdout, "DAY", "no series table without series")
}

const pointsStatsFixture = `{
  "accountsTotal": 2,
  "accountsBound": 2,
  "totalPointsCents": 380,
  "transferredInCents": 120,
  "transferredOutCents": 120,
  "transactionsTotal": 1,
  "series": [
    {"day": "2026-12-20", "count": 1, "inflowCents": 120, "outflowCents": 0}
  ],
  "rangeSummary": {"count": 1, "inflowCents": 120, "outflowCents": 0}
}`

func TestPointsStatsDailyTableAndQuery(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, pointsStatsFixture
	})
	code, stdout, stderr := runCLI(t, app, "",
		"points", "stats", "--bucket", "day",
		"--from", "2026-12-20T00:00:00Z", "--to", "2026-12-27T00:00:00Z")
	if code != 0 {
		t.Fatalf("points stats exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodGet || call.Path != "/api/apps/points/stats" {
		t.Fatalf("call = %s %s, want GET /api/apps/points/stats", call.Method, call.Path)
	}
	for key, want := range map[string]string{
		"bucket": "day",
		"from":   "2026-12-20T00:00:00Z",
		"to":     "2026-12-27T00:00:00Z",
	} {
		if got := call.Query.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	mustContain(t, stdout, "ACCOUNTS-TOTAL", "points stats metric row")
	for _, removed := range []string{"PENDING-INTENTS", "ORDERS-PAID", "ORDERS-DELIVERED"} {
		mustNotContain(t, stdout, removed, "removed zero-storage trade metric must not be printed")
	}
	mustContain(t, stdout, "DAY", "points stats series header")
	mustContain(t, stdout, "COUNT", "points stats series header")
	mustContain(t, stdout, "INFLOW-CENTS", "points stats series header")
	mustContain(t, stdout, "OUTFLOW-CENTS", "points stats series header")
	mustContain(t, stdout, "2026-12-20", "points stats series row")
}

func TestPointsStatsWithoutSeriesKeepsLegacyTable(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"accountsTotal":2,"accountsBound":2,"totalPointsCents":380,"transferredInCents":120,"transferredOutCents":120,"transactionsTotal":1}`
	})
	code, stdout, stderr := runCLI(t, app, "", "points", "stats")
	if code != 0 {
		t.Fatalf("points stats exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "ACCOUNTS-TOTAL", "points stats metric row")
	mustNotContain(t, stdout, "DAY", "no series table without bucket=day")
}
