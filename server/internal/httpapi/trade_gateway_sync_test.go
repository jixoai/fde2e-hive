package httpapi

import (
	"context"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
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

const tradeGatewayTestAuthSecret = "trade-gateway-test-auth-secret-0123456789"

// tradeGatewayFakeMagpie is a minimal Magpie web API fake recording every
// POST action in order so rollback sequencing can be asserted.
type tradeGatewayFakeMagpie struct {
	mu      sync.Mutex
	actions []string
	keys    map[string]float64
	offs    map[string]bool
	webKey  string
	server  *httptest.Server
}

func newTradeGatewayFakeMagpie(t *testing.T) *tradeGatewayFakeMagpie {
	t.Helper()
	f := &tradeGatewayFakeMagpie{webKey: "magpie-web-key-test", keys: map[string]float64{}, offs: map[string]bool{}}
	type wireKey struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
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
			k := wireKey{ID: id, Name: id, Off: f.offs[id], Quotas: true}
			if cost > 0 {
				k.Limit = &struct {
					Period string  `json:"period"`
					Cost   float64 `json:"cost"`
				}{Period: "total", Cost: cost}
				used := 1.23
				left := cost - used
				if left < 0 {
					left = 0
				}
				k.Used = &struct {
					Period    string  `json:"period"`
					Cost      float64 `json:"cost"`
					CostLimit float64 `json:"costLimit"`
					CostLeft  float64 `json:"costLeft"`
				}{Period: "total", Cost: used, CostLimit: cost, CostLeft: left}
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

func (f *tradeGatewayFakeMagpie) snapshotActions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func (f *tradeGatewayFakeMagpie) baseURL() string {
	return f.server.URL
}

// requireTradeGatewayTestDB opens and migrates TEST_DATABASE_URL (or the
// default local dev DB, skipping when unreachable without an explicit URL).
func requireTradeGatewayTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-trade-gateway-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("trade gateway tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func tradeGatewayTestSuffix(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return fmt.Sprintf("%x", buf)
}

// tradeGatewayTestPQKey generates a post-quantum ML-KEM-768 + ML-DSA-65 test
// key pair (v2 E2EE contract) and returns its base64url public keys and signer.
func tradeGatewayTestPQKey(t *testing.T) (pubEnc, pubSign string, signPriv *mldsa.PrivateKey) {
	t.Helper()
	encSeed := make([]byte, mlkem.SeedSize)
	if _, err := rand.Read(encSeed); err != nil {
		t.Fatalf("gen kem seed: %v", err)
	}
	dk, err := mlkem.NewDecapsulationKey768(encSeed)
	if err != nil {
		t.Fatalf("gen kem key: %v", err)
	}
	sigSeed := make([]byte, mldsa.PrivateKeySize)
	if _, err := rand.Read(sigSeed); err != nil {
		t.Fatalf("gen sign seed: %v", err)
	}
	signPriv, err = mldsa.NewPrivateKey(mldsa.MLDSA65(), sigSeed)
	if err != nil {
		t.Fatalf("gen sign key: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(dk.EncapsulationKey().Bytes()),
		base64.RawURLEncoding.EncodeToString(signPriv.PublicKey().Bytes()), signPriv
}

// TestTradeConfirmCachePersistFailureRollsBackGateway is the P1-2 regression:
// when the usage-cache persist fails mid-settlement, the already-applied
// gateway cap/off must be rolled back for the account and the response must
// be an internal error (E_INTERNAL/5xx), not a Magpie 502, with the intent
// left pending and balances unchanged.
func TestTradeConfirmCachePersistFailureRollsBackGateway(t *testing.T) {
	pool := requireTradeGatewayTestDB(t)
	ctx := context.Background()
	suffix := tradeGatewayTestSuffix(t)
	fake := newTradeGatewayFakeMagpie(t)
	sealKey, err := endpointcrypto.DeriveKey(tradeGatewayTestAuthSecret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	// Clean slate for this test's id-scoped rows (ids are random per run so
	// concurrent/previous runs cannot collide).
	serviceID := randomUUIDv4()
	fromID := randomUUIDv4()
	toID := randomUUIDv4()
	intentID := randomUUIDv4()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, table := range []string{"event_log", "event_subscriptions", "trade_orders", "trade_products",
			"points_ledger", "trade_intents", "trade_account_keys", "magpie_user_keys", "magpie_services"} {
			_, _ = pool.Exec(cleanupCtx, "DELETE FROM "+table)
		}
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, []string{fromID, toID})
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM settings WHERE key = 'chat.app_config'`)
	})
	for _, table := range []string{"event_log", "event_subscriptions", "trade_orders", "trade_products",
		"points_ledger", "trade_intents", "trade_account_keys", "magpie_user_keys", "magpie_services"} {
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
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, execErr := pool.Exec(ctx, query, args...); execErr != nil {
			t.Fatalf("exec %q: %v", query, execErr)
		}
	}
	// Two internal human accounts (chatRequireSession only gates external realms).
	mustExec(`INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, fromID, "gwfrom"+suffix)
	mustExec(`INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status, created_via)
VALUES ($1::uuid, $2, $2, 'internal', 'human', 'user', 'active', 'internal')`, toID, "gwto"+suffix)
	mustExec(`INSERT INTO magpie_services (id, slug, name, base_url, web_key_sealed, enabled, is_default, created_by)
VALUES ($1::uuid, 'tradegw', '贸易网关', $2, $3, true, true, $4::uuid)`, serviceID, fake.baseURL(), webKeySealed, fromID)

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

	// Register a trade signing key for the sender and seed a pending transfer
	// of 120 cents.
	pubEnc, pubSign, signPriv := tradeGatewayTestPQKey(t)
	mustExec(`INSERT INTO trade_account_keys (account_id, public_key_enc, public_key_sign, key_fingerprint)
VALUES ($1::uuid, $2, $3, 'fp-trade-gateway-test')`, fromID, pubEnc, pubSign)

	nonce := "nonce-trade-gateway-test"
	mustExec(`INSERT INTO trade_intents (id, kind, status, from_account_id, to_account_id, amount_cents, memo, confirm_nonce, expires_at)
VALUES ($1::uuid, 'transfer', 'pending', $2::uuid, $3::uuid, 120, '', $4, now() + interval '10 minutes')`, intentID, fromID, toID, nonce)

	canonical := tradeConfirmCanonical(intentID, "transfer", fromID, toID, 120, nonce)
	sig, err := signPriv.SignDeterministic([]byte(canonical), nil)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	signature := base64.RawURLEncoding.EncodeToString(sig)

	// Build the api with a cache-persist hook that fails for failAccountID.
	var persistFailed atomic.Int64
	var failAccountID atomic.Value
	failAccountID.Store(fromID)
	a := &api{
		cfg:            Config{AuthSecret: tradeGatewayTestAuthSecret},
		pool:           pool,
		queries:        sqlcgen.New(pool),
		sessions:       session.NewManager(pool, session.Config{TTL: time.Hour}),
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		passwordVerify: make(chan struct{}, 1),
		persistMagpieUsageCacheFn: func(_ context.Context, _ *sqlcgen.Queries, accountID, _ string, _ int, _ *int, _ bool) error {
			if accountID == failAccountID.Load().(string) {
				persistFailed.Add(1)
				return errors.New("injected cache persist failure")
			}
			return nil
		},
	}
	a.tokenAPIHub = newTokenAPIHub()
	a.tradeEvents = newTradeEventHub()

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

	in := &chatTradeIntentConfirmInput{ID: intentID}
	in.Body.Signature = signature

	out, confirmErr := a.chatTradeIntentConfirm(callCtx, in)
	if confirmErr == nil || out != nil {
		t.Fatalf("confirm with cache failure = (%v, %v), want error", out, confirmErr)
	}
	var apiErr *apierr.Error
	if !errors.As(confirmErr, &apiErr) {
		t.Fatalf("confirm error = %v (%T), want *apierr.Error", confirmErr, confirmErr)
	}
	if apiErr.Status() < 500 || apiErr.Status() != http.StatusInternalServerError {
		t.Errorf("confirm error status = %d code %s, want 500 E_INTERNAL (not Magpie 502)", apiErr.Status(), apiErr.Code)
	}
	if apiErr.Code != apierr.CodeInternal {
		t.Errorf("confirm error code = %s, want %s (cache/DB failure must not map to Magpie upstream error)", apiErr.Code, apierr.CodeInternal)
	}
	if persistFailed.Load() == 0 {
		t.Fatalf("cache persist hook was never invoked (err=%v actions=%v)", confirmErr, fake.snapshotActions())
	}

	// Gateway rollback: from-account cap restored to 5.00 and on; recipient's
	// applied cap restored to its prior off state / minimal cap; net changes
	// from the failed settlement are undone.
	actions := fake.snapshotActions()
	if len(actions) == 0 {
		t.Fatal("no gateway actions recorded")
	}
	// The from-account had set cap 3.80 + on (off=false), then rollback must
	// restore cap 5.00 and on. To-account was never applied because the first
	// (from) account failed before reaching it.
	if len(actions) != 4 {
		t.Errorf("gateway actions = %v, want 4 (from limit/on + rollback limit/on)", actions)
	}
	if actions[len(actions)-2] != "limit-key:"+fromKeyID+":5.0000" || actions[len(actions)-1] != "on-key:"+fromKeyID {
		t.Errorf("rollback tail = %v, want limit-key:%s:5.0000 then on-key:%s", actions[len(actions)-2:], fromKeyID, fromKeyID)
	}
	fake.mu.Lock()
	restoredCap, fromOff := fake.keys[fromKeyID], fake.offs[fromKeyID]
	fake.mu.Unlock()
	if restoredCap != 5 || fromOff {
		t.Errorf("gateway after rollback = cap %.4f off %v, want 5.00/on", restoredCap, fromOff)
	}

	// DB unchanged: intent still pending, balances unchanged, no ledger rows.
	var status string
	var fromBalance, toBalance int
	if err := pool.QueryRow(ctx, `SELECT status FROM trade_intents WHERE id = $1::uuid`, intentID).Scan(&status); err != nil {
		t.Fatalf("read intent: %v", err)
	}
	if status != "pending" {
		t.Errorf("intent status after failed settlement = %s, want pending", status)
	}
	if err := pool.QueryRow(ctx, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, fromID).Scan(&fromBalance); err != nil {
		t.Fatalf("read from balance: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, toID).Scan(&toBalance); err != nil {
		t.Fatalf("read to balance: %v", err)
	}
	if fromBalance != 500 || toBalance != 0 {
		t.Errorf("balances after failed settlement = from:%d to:%d, want 500/0", fromBalance, toBalance)
	}
	if n := countTradeGatewayRows(t, pool, `SELECT count(*) FROM points_ledger WHERE ref_id = $1`, intentID); n != 0 {
		t.Errorf("points_ledger rows after failed settlement = %d, want 0", n)
	}

	// Second case: the cache write fails for the RECIPIENT, so the sender's
	// change was already applied and recorded in gateway.applied. Rollback must
	// restore the sender's cap/off too, and the recipient's applied change as
	// well (cap back to the minimal positive cap, off again).
	fake.mu.Lock()
	fake.actions = nil
	fake.keys[fromKeyID] = 5
	fake.offs[fromKeyID] = false
	fake.keys[toKeyID] = 0.0001
	fake.offs[toKeyID] = true
	fake.mu.Unlock()
	failAccountID.Store(toID)
	persistFailed.Store(0)
	out2, err2 := a.chatTradeIntentConfirm(callCtx, in)
	if err2 == nil || out2 != nil {
		t.Fatalf("confirm with recipient cache failure = (%v, %v), want error", out2, err2)
	}
	var apiErr2 *apierr.Error
	if !errors.As(err2, &apiErr2) || apiErr2.Status() != http.StatusInternalServerError || apiErr2.Code != apierr.CodeInternal {
		t.Errorf("recipient cache failure error = %v, want 500 E_INTERNAL", err2)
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
	fake.mu.Lock()
	restoredFrom, fromOff2 := fake.keys[fromKeyID], fake.offs[fromKeyID]
	restoredTo, toOff2 := fake.keys[toKeyID], fake.offs[toKeyID]
	fake.mu.Unlock()
	if restoredFrom != 5 || fromOff2 || restoredTo != 0.0001 || !toOff2 {
		t.Errorf("gateway after recipient failure rollback = from %.4f/%v to %.4f/%v, want 5.00/on 0.0001/off", restoredFrom, fromOff2, restoredTo, toOff2)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM trade_intents WHERE id = $1::uuid`, intentID).Scan(&status); err != nil {
		t.Fatalf("read intent after second case: %v", err)
	}
	if status != "pending" {
		t.Errorf("intent status after recipient failure = %s, want pending", status)
	}
	// Cache writes rolled back with the transaction (from account's cache was
	// refreshed inside the failed tx, so it must still be the seeded zeros).
	var usedFrom int
	var syncedFrom *time.Time
	if err := pool.QueryRow(ctx, `SELECT used_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, fromID).Scan(&usedFrom, &syncedFrom); err != nil {
		t.Fatalf("read from cache: %v", err)
	}
	if usedFrom != 0 || syncedFrom != nil {
		t.Errorf("from cache after failed tx = used:%d synced:%v, want 0/nil", usedFrom, syncedFrom)
	}
}

func countTradeGatewayRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query: %v", err)
	}
	return n
}
