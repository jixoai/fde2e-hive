package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const pointsGatewayTestAuthSecret = "points-gateway-test-auth-secret-0123456789"

// pointsGatewayFakeMagpie is a minimal Magpie web API fake recording every
// POST action in order so rollback sequencing can be asserted.
type pointsGatewayFakeMagpie struct {
	mu      sync.Mutex
	actions []string
	keys    map[string]float64
	offs    map[string]bool
	webKey  string
	server  *httptest.Server
}

func newPointsGatewayFakeMagpie(t *testing.T) *pointsGatewayFakeMagpie {
	t.Helper()
	f := &pointsGatewayFakeMagpie{webKey: "magpie-web-key-test", keys: map[string]float64{}, offs: map[string]bool{}}
	type wireKey struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Masked string `json:"masked"`
		Off    bool   `json:"off"`
		Quotas bool   `json:"quotas"`
		Limit  *struct {
			Period string  `json:"period"`
			Cost   float64 `json:"cost"`
		} `json:"limit,omitempty"`
		Used *struct {
			Period    string  `json:"period"`
			Cost      float64 `json:"cost"`
			CostLimit float64 `json:"costLimit"`
			CostLeft  float64 `json:"costLeft"`
		} `json:"used,omitempty"`
	}
	keysJSON := func() []wireKey {
		out := make([]wireKey, 0, len(f.keys))
		for id, cost := range f.keys {
			k := wireKey{ID: id, Name: id, Masked: "sk-…" + id, Off: f.offs[id], Quotas: true}
			if cost > 0 {
				k.Limit = &struct {
					Period string  `json:"period"`
					Cost   float64 `json:"cost"`
				}{Period: "total", Cost: cost}
			}
			out = append(out, k)
		}
		return out
	}
	writeJSON := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			if r.URL.Query().Get("k") == f.webKey {
				http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if c, err := r.Cookie("magpie"); err != nil || c.Value != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/caller-keys":
			writeJSON(w, map[string]any{"keys": keysJSON()})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/caller-keys/"):
			action := strings.TrimPrefix(r.URL.Path, "/api/caller-keys/")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			keyID := fmt.Sprint(body["key"])
			entry := action + ":" + keyID
			switch action {
			case "limit-key":
				if lim, ok := body["limit"].(map[string]any); ok {
					if cost, ok := lim["cost"].(float64); ok {
						entry += fmt.Sprintf(":%.4f", cost)
						f.keys[keyID] = cost
					}
				}
			case "off-key":
				f.offs[keyID] = true
			case "on-key":
				f.offs[keyID] = false
			}
			f.actions = append(f.actions, entry)
			writeJSON(w, map[string]any{"keys": keysJSON()})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *pointsGatewayFakeMagpie) snapshotActions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func requirePointsGatewayTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-points-gateway-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("points gateway tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// TestPointsConfirmCachePersistFailureRollsBackGateway is the settlement
// regression: when the usage-cache persist fails mid-settlement, the
// already-applied gateway cap/off must be rolled back for the account and the
// response must be an internal error (E_INTERNAL/5xx), with the intent left
// pending and balances unchanged.
func TestPointsConfirmCachePersistFailureRollsBackGateway(t *testing.T) {
	pool := requirePointsGatewayTestDB(t)
	ctx := context.Background()
	fake := newPointsGatewayFakeMagpie(t)
	sealKey, err := endpointcrypto.DeriveKey(pointsGatewayTestAuthSecret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	serviceID := randomUUIDv4()
	fromID := randomUUIDv4()
	toID := randomUUIDv4()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, table := range []string{"points_ledger", "magpie_user_keys", "magpie_services"} {
			_, _ = pool.Exec(cleanupCtx, "DELETE FROM "+table)
		}
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, []string{fromID, toID})
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM settings WHERE key = 'chat.app_config'`)
	})
	for _, table := range []string{"points_ledger", "magpie_user_keys", "magpie_services"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatalf("clean %s: %v", table, err)
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key = 'chat.app_config'`); err != nil {
		t.Fatalf("clean chat config: %v", err)
	}
	webKeySealed, encErr := endpointcrypto.Encrypt(sealKey, []byte(fake.webKey), magpieServiceWebKeyAAD(serviceID))
	if encErr != nil {
		t.Fatalf("seal web key: %v", encErr)
	}
	suffix := fmt.Sprintf("%x", rand4(t))
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, execErr := pool.Exec(ctx, query, args...); execErr != nil {
			t.Fatalf("exec %q: %v", query, execErr)
		}
	}
	mustExec(`INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, fromID, "gwfrom"+suffix)
	mustExec(`INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, toID, "gwto"+suffix)
	mustExec(`INSERT INTO magpie_services (id, slug, name, base_url, web_key_sealed, enabled, is_default, created_by)
VALUES ($1::uuid, 'pointsgw', '积分网关', $2, $3, true, true, $4::uuid)`, serviceID, fake.server.URL, webKeySealed, fromID)

	fromKeyID := "mk-from-" + suffix
	toKeyID := "mk-to-" + suffix
	secretSealed, sealErr := endpointcrypto.Encrypt(sealKey, []byte("sk-test-secret"), magpieUserKeyAAD(fromID, serviceID))
	if sealErr != nil {
		t.Fatalf("seal user key: %v", sealErr)
	}
	mustExec(`INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-…from', $4, 'normal', 500)`, fromID, serviceID, fromKeyID, secretSealed)
	mustExec(`INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-…to', $4, 'normal', 0)`, toID, serviceID, toKeyID, secretSealed)
	fake.mu.Lock()
	fake.keys[fromKeyID] = 5
	fake.offs[fromKeyID] = false
	fake.keys[toKeyID] = 0.0001
	fake.offs[toKeyID] = true
	fake.mu.Unlock()

	// Build the api with a cache-persist hook that fails for the sender.
	var persistFailed atomic.Int64
	var failAccountID atomic.Value
	failAccountID.Store(fromID)
	a := &api{
		cfg:            Config{AuthSecret: pointsGatewayTestAuthSecret},
		pool:           pool,
		queries:        sqlcgen.New(pool),
		sessions:       session.NewManager(pool, session.Config{TTL: time.Hour}),
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		passwordVerify: make(chan struct{}, 1),
		commHub:        newCommHub(),
		pointsIntents:  newPointsIntentStore(),
		persistMagpieUsageCacheFn: func(_ context.Context, _ *sqlcgen.Queries, accountID, _ string, _ int, _ bool) error {
			if accountID == failAccountID.Load().(string) {
				persistFailed.Add(1)
				return errors.New("injected cache persist failure")
			}
			return nil
		},
	}
	snap := session.Snapshot{
		AccountID: fromID,
		Account: session.Account{
			ID: fromID, Username: "gwfrom" + suffix, DisplayName: "gwfrom" + suffix,
			Realm: "internal", ActorKind: "human", Role: "user", Status: "active",
		},
	}
	callCtx := withSession(ctx, snap)
	ip := "203.0.113.50"
	callCtx = withRequestMeta(callCtx, requestMeta{IP: &ip})

	// Create the pending transfer directly in the in-memory store.
	intentID := randomUUIDv4()
	intent := &pointsIntent{
		ID: intentID, Kind: "transfer", Status: "pending",
		FromAccountID: fromID, FromUsername: "gwfrom" + suffix, FromDisplayName: "gwfrom" + suffix,
		ToAccountID: toID, ToUsername: "gwto" + suffix, ToDisplayName: "gwto" + suffix,
		AmountCents: 120, Memo: "", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(10 * time.Minute),
		idempotencyKey: "gw-" + suffix,
	}
	if _, pending, code := a.pointsIntents.create(intent); code != "" || pending != nil {
		t.Fatalf("seed intent failed: code=%q pending=%v", code, pending)
	}
	in := &chatPointsTransferConfirmInput{ID: intentID}
	out, confirmErr := a.chatPointsTransferConfirm(callCtx, in)
	if confirmErr == nil || out != nil {
		t.Fatalf("confirm with cache failure = (%v, %v), want error", out, confirmErr)
	}
	var apiErr *apierr.Error
	if !errors.As(confirmErr, &apiErr) {
		t.Fatalf("confirm error = %v (%T), want *apierr.Error", confirmErr, confirmErr)
	}
	if apiErr.Status() != http.StatusInternalServerError || apiErr.Code != apierr.CodeInternal {
		t.Errorf("confirm error = %d %s, want 500 E_INTERNAL", apiErr.Status(), apiErr.Code)
	}
	if persistFailed.Load() == 0 {
		t.Fatalf("cache persist hook was never invoked (err=%v actions=%v)", confirmErr, fake.snapshotActions())
	}
	actions := fake.snapshotActions()
	if len(actions) != 4 {
		t.Errorf("gateway actions = %v, want 4 (from limit/on + rollback limit/on)", actions)
	}
	if len(actions) >= 2 && (actions[len(actions)-2] != "limit-key:"+fromKeyID+":5.0000" || actions[len(actions)-1] != "on-key:"+fromKeyID) {
		t.Errorf("rollback tail = %v, want limit-key:%s:5.0000 then on-key:%s", actions[len(actions)-2:], fromKeyID, fromKeyID)
	}
	fake.mu.Lock()
	restoredCap, fromOff := fake.keys[fromKeyID], fake.offs[fromKeyID]
	fake.mu.Unlock()
	if restoredCap != 5 || fromOff {
		t.Errorf("gateway after rollback = cap %.4f off %v, want 5.00/on", restoredCap, fromOff)
	}

	// Intent remains pending, balances unchanged, no ledger rows.
	if got, ok := a.pointsIntents.get(intentID); !ok || got.Status != "pending" {
		t.Errorf("intent status after failed settlement = %v, want pending", got)
	}
	if bal := readPointsBalance(t, pool, fromID); bal != 500 {
		t.Errorf("from balance after failed settlement = %d, want 500", bal)
	}
	if bal := readPointsBalance(t, pool, toID); bal != 0 {
		t.Errorf("to balance after failed settlement = %d, want 0", bal)
	}
	var ledgerRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM points_ledger`).Scan(&ledgerRows); err != nil {
		t.Fatalf("count ledger: %v", err)
	}
	if ledgerRows != 0 {
		t.Errorf("points_ledger rows after failed settlement = %d, want 0", ledgerRows)
	}

	// Second case: cache write fails for the RECIPIENT; sender's applied change
	// must also be rolled back.
	fake.mu.Lock()
	fake.actions = nil
	fake.keys[fromKeyID] = 5
	fake.offs[fromKeyID] = false
	fake.keys[toKeyID] = 0.0001
	fake.offs[toKeyID] = true
	fake.mu.Unlock()
	failAccountID.Store(toID)
	persistFailed.Store(0)
	out2, err2 := a.chatPointsTransferConfirm(callCtx, in)
	if err2 == nil || out2 != nil {
		t.Fatalf("confirm with recipient cache failure = (%v, %v), want error", out2, err2)
	}
	if persistFailed.Load() != 1 {
		t.Errorf("recipient cache persist hook calls = %d, want 1", persistFailed.Load())
	}
	actions2 := fake.snapshotActions()
	wantActions2 := []string{
		"limit-key:" + fromKeyID + ":3.8000",
		"on-key:" + fromKeyID,
		"limit-key:" + toKeyID + ":1.2000",
		"on-key:" + toKeyID,
		"limit-key:" + fromKeyID + ":5.0000",
		"on-key:" + fromKeyID,
		"limit-key:" + toKeyID + ":0.0001",
		"off-key:" + toKeyID,
	}
	if strings.Join(actions2, ",") != strings.Join(wantActions2, ",") {
		t.Errorf("second-case gateway actions =\n  %v\nwant\n  %v", actions2, wantActions2)
	}
	if got, ok := a.pointsIntents.get(intentID); !ok || got.Status != "pending" {
		t.Errorf("intent status after recipient failure = %v, want pending", got)
	}
}

func readPointsBalance(t *testing.T, pool *pgxpool.Pool, accountID string) int {
	t.Helper()
	var bal int
	if err := pool.QueryRow(context.Background(), `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID).Scan(&bal); err != nil {
		t.Fatalf("read balance: %v", err)
	}
	return bal
}

func rand4(t *testing.T) []byte {
	t.Helper()
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return buf
}

// TestStaleRefreshCannotRaiseBalance proves the refresh/sync guard: a cache
// write whose DB snapshot predates a concurrent write path (balance change
// stamping updated_at) matches zero rows and can neither lower nor raise the
// fresher wallet balance. This keeps concurrent refresh rounds from writing a
// stale (higher) costLeft back over a newer balance.
func TestStaleRefreshCannotRaiseBalance(t *testing.T) {
	pool := requirePointsGatewayTestDB(t)
	ctx := context.Background()
	accountID := randomUUIDv4()
	serviceID := randomUUIDv4()
	suffix := fmt.Sprintf("%x", rand4(t))
	keyID := "mk-stale-" + suffix
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM magpie_services WHERE id = $1::uuid`, serviceID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::uuid`, accountID)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, accountID, "stale"+suffix); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO magpie_services (id, slug, name, base_url, web_key_sealed, enabled, is_default, created_by)
VALUES ($1::uuid, $2, 'stale-refresh', 'http://127.0.0.1:1', '\x01', true, true, $3::uuid)`, serviceID, "stale-"+suffix, accountID); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents, used_cents)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-stale', '\x01', 'normal', 500, 0)`, accountID, serviceID, keyID); err != nil {
		t.Fatalf("insert binding: %v", err)
	}
	q := sqlcgen.New(pool)
	a := &api{pool: pool, queries: q, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	// Snapshot BEFORE the concurrent write path (same contract as sync/refresh).
	snapshotAt, err := q.GetMagpieClockTime(ctx)
	if err != nil {
		t.Fatalf("read clock: %v", err)
	}
	// A write path lowers the balance to 100 and stamps a newer updated_at.
	if _, err := q.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{BalanceCents: 100, AccountID: accountID}); err != nil {
		t.Fatalf("update balance: %v", err)
	}
	// A stale refresh (older snapshot, higher costLeft 300) must be skipped.
	staleBalance := 300
	if err := a.persistMagpieUsageCache(ctx, q, accountID, keyID, 50, &staleBalance, true, snapshotAt.Time); err != nil {
		t.Fatalf("persist stale refresh: %v", err)
	}
	var balance, used int
	if err := pool.QueryRow(ctx, `SELECT balance_cents, used_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID).Scan(&balance, &used); err != nil {
		t.Fatalf("read wallet: %v", err)
	}
	if balance != 100 || used != 0 {
		t.Errorf("stale refresh wrote balance:%d used:%d, want untouched 100/0", balance, used)
	}
}

// TestStaleFreshSyncCannotOverwriteNewerCache proves the second freshness
// guard: two fresh writers (background sync and POST /api/chat/points/refresh
// in another process) never bump updated_at, so freshness must also be tracked
// on usage_synced_at — the writer whose DB snapshot is older must match 0 rows
// even though the newer write left updated_at untouched.
func TestStaleFreshSyncCannotOverwriteNewerCache(t *testing.T) {
	pool := requirePointsGatewayTestDB(t)
	ctx := context.Background()
	accountID := randomUUIDv4()
	serviceID := randomUUIDv4()
	suffix := fmt.Sprintf("%x", rand4(t))
	keyID := "mk-fresh-race-" + suffix
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM magpie_services WHERE id = $1::uuid`, serviceID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::uuid`, accountID)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, accountID, "fresh"+suffix); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO magpie_services (id, slug, name, base_url, web_key_sealed, enabled, is_default, created_by)
VALUES ($1::uuid, $2, 'fresh-race', 'http://127.0.0.1:1', '\x01', true, true, $3::uuid)`, serviceID, "fresh-"+suffix, accountID); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents, used_cents)
VALUES ($1::uuid, $2::uuid, $3, $3, 'sk-fresh', '\x01', 'normal', 500, 0)`, accountID, serviceID, keyID); err != nil {
		t.Fatalf("insert binding: %v", err)
	}
	q := sqlcgen.New(pool)
	a := &api{pool: pool, queries: q, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	// Two snapshots in the order the writers sampled the database clock.
	older, err := q.GetMagpieClockTime(ctx)
	if err != nil {
		t.Fatalf("read clock: %v", err)
	}
	newer, err := q.GetMagpieClockTime(ctx)
	if err != nil {
		t.Fatalf("read clock: %v", err)
	}

	// The writer with the newer snapshot lands first and wins.
	newerBalance, staleBalance := 200, 900
	if err := a.persistMagpieUsageCache(ctx, q, accountID, keyID, 40, &newerBalance, true, newer.Time); err != nil {
		t.Fatalf("persist newer fresh sync: %v", err)
	}
	// The older snapshot arrives late; nothing bumped updated_at in between.
	if err := a.persistMagpieUsageCache(ctx, q, accountID, keyID, 10, &staleBalance, true, older.Time); err != nil {
		t.Fatalf("persist stale fresh sync: %v", err)
	}

	var balance, used int
	var syncedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT balance_cents, used_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID).Scan(&balance, &used, &syncedAt); err != nil {
		t.Fatalf("read wallet: %v", err)
	}
	if balance != newerBalance || used != 40 {
		t.Errorf("stale fresh sync wrote balance:%d used:%d, want the newer 200/40", balance, used)
	}
	if !syncedAt.Equal(newer.Time) {
		t.Errorf("usage_synced_at = %v, want the winning snapshot %v", syncedAt, newer.Time)
	}
}
