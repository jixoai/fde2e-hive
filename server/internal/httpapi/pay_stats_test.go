package httpapi_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// payStatsSeedOrders creates n orders in the domain store for one app and
// returns their IDs. Each order gets a distinct merchant order number.
func payStatsSeedOrders(t *testing.T, store *pay.Store, appID string, actor pay.Actor, prefix string, n int) []string {
	t.Helper()
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		created, _, err := store.CreateOrder(context.Background(), pay.OrderCreateInput{
			AppRowID: appID, MerchantOrderNo: prefix + "-" + randomSuffix(t),
			RequestedCents: int64(1000 + i),
		}, actor)
		if err != nil {
			t.Fatalf("CreateOrder %s #%d: %v", prefix, i, err)
		}
		ids = append(ids, created.Order.ID)
	}
	return ids
}

// payStatsSetOrderDay rewrites an order's created_at to noon UTC on the given
// UTC date (YYYY-MM-DD).
func payStatsSetOrderDay(t *testing.T, pool *pgxpool.Pool, orderID, day string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE pay_orders SET created_at = ($2::date + time '12:00:00') AT TIME ZONE 'UTC' WHERE id = $1::uuid`,
		orderID, day); err != nil {
		t.Fatalf("set order %s created_at to %s: %v", orderID, day, err)
	}
}

// payStatsSetPaymentStatus sets payment_status directly (test fixture).
func payStatsSetPaymentStatus(t *testing.T, pool *pgxpool.Pool, orderID, status string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE pay_orders SET payment_status = $2 WHERE id = $1::uuid`, orderID, status); err != nil {
		t.Fatalf("set order %s payment_status=%s: %v", orderID, status, err)
	}
}

// TestPayOrderStats verifies GET /api/pay/stats/orders: daily bucketing,
// bucket sums == summary, created == confirmed+unpaid+disputed, empty-day
// omission, window bounds, validation 400s and visibility scoping.
func TestPayOrderStats(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := paySeedAccount(t, pool, "pst", true)
	adminEnv := payEnv(t, pool)
	loginOK(t, adminEnv, adminName, "pay test password 123")

	channelID := payCreateChannelViaAPI(t, adminEnv, "统计渠道")
	appCreated := payCreateAppViaAPI(t, adminEnv, "统计应用")
	appID := stringField(t, objectField(t, appCreated, "app"), "id")
	bindRes := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/channels",
		mustJSON(t, map[string]any{"bindings": []map[string]any{{"channelId": channelID}}}), nil)
	assertStatus(t, bindRes, http.StatusOK)

	store, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.AllowLocalhostCallbacks = true
	actor := pay.Actor{AccountID: &adminID, Name: adminName}

	// Two orders on 2026-12-20, one on 2026-12-22, one outside the window
	// (2026-12-27, excluded by the half-open [from, to) window).
	dayA := payStatsSeedOrders(t, store, appID, actor, "STA", 2)
	dayB := payStatsSeedOrders(t, store, appID, actor, "STB", 1)
	outside := payStatsSeedOrders(t, store, appID, actor, "STO", 1)
	payStatsSetOrderDay(t, pool, dayA[0], "2026-12-20")
	payStatsSetOrderDay(t, pool, dayA[1], "2026-12-20")
	payStatsSetOrderDay(t, pool, dayB[0], "2026-12-22")
	payStatsSetOrderDay(t, pool, outside[0], "2026-12-27")

	// Statuses: dayA = 1 CONFIRMED + 1 UNPAID; dayB = 1 DISPUTED.
	// Outside order is CONFIRMED (matches summary filter if window were wrong).
	payStatsSetPaymentStatus(t, pool, dayA[0], "CONFIRMED")
	payStatsSetPaymentStatus(t, pool, dayA[1], "UNPAID")
	payStatsSetPaymentStatus(t, pool, dayB[0], "DISPUTED")
	payStatsSetPaymentStatus(t, pool, outside[0], "CONFIRMED")

	// Empty day 2026-12-21 sits between the two bucket days and must be omitted.
	from := "2026-12-20T00:00:00Z"
	to := "2026-12-24T00:00:00Z"
	statsPath := "/api/pay/stats/orders?bucket=day&from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(to)

	res := adminEnv.do(t, http.MethodGet, statsPath, "", nil)
	body := assertStatus(t, res, http.StatusOK)
	summary := objectField(t, body, "summary")
	if got := numberField(t, summary, "created"); got != 3 {
		t.Errorf("summary.created = %v, want 3 (window orders only)", got)
	}
	confirmed := int(numberField(t, summary, "confirmed"))
	unpaid := int(numberField(t, summary, "unpaid"))
	disputed := int(numberField(t, summary, "disputed"))
	if confirmed != 1 || unpaid != 1 || disputed != 1 {
		t.Errorf("summary status counts = confirmed %d / unpaid %d / disputed %d, want 1/1/1", confirmed, unpaid, disputed)
	}
	if confirmed+unpaid+disputed != 3 {
		t.Errorf("summary created != confirmed+unpaid+disputed: %d != %d", 3, confirmed+unpaid+disputed)
	}

	seriesRaw, ok := body["series"].([]any)
	if !ok {
		t.Fatalf("bucket=day must return series array, got %T in %s", body["series"], res.body)
	}
	if len(seriesRaw) != 2 {
		t.Fatalf("series buckets = %d, want 2 (empty day omitted): %s", len(seriesRaw), res.body)
	}
	first := seriesRaw[0].(map[string]any)
	second := seriesRaw[1].(map[string]any)
	if first["day"] != "2026-12-20" || second["day"] != "2026-12-22" {
		t.Fatalf("series days = %v, %v; want 2026-12-20, 2026-12-22 ascending", first["day"], second["day"])
	}
	if numberField(t, first, "created") != 2 || numberField(t, first, "confirmed") != 1 ||
		numberField(t, first, "unpaid") != 1 || numberField(t, first, "disputed") != 0 {
		t.Errorf("day 2026-12-20 bucket = %v", first)
	}
	if numberField(t, second, "created") != 1 || numberField(t, second, "confirmed") != 0 ||
		numberField(t, second, "unpaid") != 0 || numberField(t, second, "disputed") != 1 {
		t.Errorf("day 2026-12-22 bucket = %v", second)
	}
	// Sum of buckets equals summary for every field.
	var sumCreated, sumConfirmed, sumUnpaid, sumDisputed int
	for _, raw := range seriesRaw {
		b := raw.(map[string]any)
		sumCreated += int(numberField(t, b, "created"))
		sumConfirmed += int(numberField(t, b, "confirmed"))
		sumUnpaid += int(numberField(t, b, "unpaid"))
		sumDisputed += int(numberField(t, b, "disputed"))
	}
	if sumCreated != int(numberField(t, summary, "created")) ||
		sumConfirmed != int(numberField(t, summary, "confirmed")) ||
		sumUnpaid != int(numberField(t, summary, "unpaid")) ||
		sumDisputed != int(numberField(t, summary, "disputed")) {
		t.Errorf("bucket sums (%d/%d/%d/%d) != summary (%v/%v/%v/%v)",
			sumCreated, sumConfirmed, sumUnpaid, sumDisputed,
			summary["created"], summary["confirmed"], summary["unpaid"], summary["disputed"])
	}

	// bucket omitted: no series key, summary still correct.
	noBucketRes := adminEnv.do(t,
		http.MethodGet,
		"/api/pay/stats/orders?from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to),
		"", nil)
	noBucket := assertStatus(t, noBucketRes, http.StatusOK)
	if _, hasSeries := noBucket["series"]; hasSeries {
		t.Errorf("series must be omitted when bucket is absent: %s", noBucketRes.body)
	}
	if numberField(t, objectField(t, noBucket, "summary"), "created") != 3 {
		t.Errorf("no-bucket summary created = %v, want 3", objectField(t, noBucket, "summary")["created"])
	}

	// Empty window: series is [] (not null/omitted).
	emptyRes := adminEnv.do(t,
		http.MethodGet,
		"/api/pay/stats/orders?bucket=day&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z",
		"", nil)
	emptyBody := assertStatus(t, emptyRes, http.StatusOK)
	emptySeries, ok := emptyBody["series"].([]any)
	if !ok || len(emptySeries) != 0 {
		t.Errorf("empty window series = %#v, want []", emptyBody["series"])
	}
	if numberField(t, objectField(t, emptyBody, "summary"), "created") != 0 {
		t.Errorf("empty window summary.created = %v, want 0", objectField(t, emptyBody, "summary")["created"])
	}

	// Validation: bucket=week -> 400; from>to -> 400; bad RFC3339 -> 400.
	if r := adminEnv.do(t, http.MethodGet, "/api/pay/stats/orders?bucket=week", "", nil); r.status != http.StatusBadRequest {
		t.Errorf("bucket=week status = %d, want 400 (body %s)", r.status, r.body)
	}
	if r := adminEnv.do(t, http.MethodGet, "/api/pay/stats/orders?from=2026-12-24T00:00:00Z&to=2026-12-20T00:00:00Z", "", nil); r.status != http.StatusBadRequest {
		t.Errorf("from>to status = %d, want 400 (body %s)", r.status, r.body)
	}
	if r := adminEnv.do(t, http.MethodGet, "/api/pay/stats/orders?from=not-a-time", "", nil); r.status != http.StatusBadRequest {
		t.Errorf("bad from status = %d, want 400 (body %s)", r.status, r.body)
	}

	// Authorization: anonymous -> 401; account with no pay capability -> 403.
	anonEnv := payEnv(t, pool)
	if r := anonEnv.do(t, http.MethodGet, "/api/pay/stats/orders?bucket=day", "", nil); r.status != http.StatusUnauthorized {
		t.Errorf("anonymous status = %d, want 401 (body %s)", r.status, r.body)
	}
	plainID, plainName := paySeedAccount(t, pool, "psn", false)
	_ = plainID
	plainEnv := payEnv(t, pool)
	loginOK(t, plainEnv, plainName, "pay test password 123")
	if r := plainEnv.do(t, http.MethodGet, "/api/pay/stats/orders?bucket=day", "", nil); r.status != http.StatusForbidden {
		t.Errorf("no-capability status = %d, want 403 (body %s)", r.status, r.body)
	}

	// Visibility: a non-admin with global pay:read sees only their own/assigned
	// apps; with none, the admin's orders are not counted (zero summary, []).
	otherID, otherName := paySeedAccount(t, pool, "pso", false)
	grantCapability(t, pool, otherID, "pay:read", nil)
	otherEnv := payEnv(t, pool)
	loginOK(t, otherEnv, otherName, "pay test password 123")
	scopedRes := otherEnv.do(t, http.MethodGet, statsPath, "", nil)
	scopedBody := assertStatus(t, scopedRes, http.StatusOK)
	if numberField(t, objectField(t, scopedBody, "summary"), "created") != 0 {
		t.Errorf("non-admin summary = %v, want 0 (cannot see admin's app orders)", objectField(t, scopedBody, "summary"))
	}
	if scopedSeries, ok := scopedBody["series"].([]any); !ok || len(scopedSeries) != 0 {
		t.Errorf("non-admin series = %#v, want []", scopedBody["series"])
	}

	// Assign the app read role to the other account: now the same window
	// counts the app's orders (visibility follows assignments).
	assignRes := adminEnv.do(t, http.MethodPut, "/api/pay/apps/"+appID+"/assignments",
		mustJSON(t, map[string]any{"assignments": []map[string]any{{"accountId": otherID, "role": "read"}}}), nil)
	assertStatus(t, assignRes, http.StatusOK)
	assignedRes := otherEnv.do(t, http.MethodGet, statsPath, "", nil)
	assignedBody := assertStatus(t, assignedRes, http.StatusOK)
	if numberField(t, objectField(t, assignedBody, "summary"), "created") != 3 {
		t.Errorf("assigned reader summary.created = %v, want 3", objectField(t, assignedBody, "summary")["created"])
	}
	if assignedSeries, ok := assignedBody["series"].([]any); !ok || len(assignedSeries) != 2 {
		t.Errorf("assigned reader series = %#v, want 2 buckets", assignedBody["series"])
	}
}
