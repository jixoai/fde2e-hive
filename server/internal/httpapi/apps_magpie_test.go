package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// fakeMagpieAdmin serves the Magpie web/caller-key API on a local test server.
// The transport guard allows loopback only for explicit localhost URLs; tests
// use 127.0.0.1, whose normalized URL is accepted by chatProbeTransport.
type fakeMagpieKey struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Masked         string           `json:"masked"`
	Off            bool             `json:"off,omitempty"`
	Group          string           `json:"group,omitempty"`
	MaxConcurrency int              `json:"maxConcurrency,omitempty"`
	Quotas         bool             `json:"quotas"`
	Limit          *fakeLimit       `json:"limit,omitempty"`
	Used           *fakeMagpieUsed  `json:"used,omitempty"`
	Spend          *fakeMagpieSpend `json:"spend,omitempty"`
}

type fakeMagpieUsed struct {
	Period    string  `json:"period"`
	Cost      float64 `json:"cost"`
	CostLimit float64 `json:"costLimit"`
	CostLeft  float64 `json:"costLeft"`
}

type fakeMagpieSpend struct {
	Today fakeMagpieSpendWindow `json:"today"`
	Month fakeMagpieSpendWindow `json:"month"`
	Total fakeMagpieSpendWindow `json:"total"`
}

type fakeMagpieSpendWindow struct {
	Calls  int     `json:"calls"`
	Tokens int64   `json:"tokens"`
	Cost   float64 `json:"cost"`
}

type fakeLimit struct {
	Period string  `json:"period"`
	Cost   float64 `json:"cost"`
}

type fakeMagpieAdmin struct {
	mu       sync.Mutex
	keys     []fakeMagpieKey
	nextID   int
	webKey   string
	failPost string
	// failPostKey, when set, restricts failPost to one key id (single-key
	// failure isolation tests); empty fails every call to failPost.
	failPostKey   string
	quotasCalls   []string
	quotasCallsAt map[string]bool
	// actionLog appends each POST action as "<action>:<key>" for rollback-order
	// assertions.
	actionLog []string
	// callerKeysGate, when non-nil, blocks GET /api/caller-keys AFTER copying
	// the key list (so the response is a pre-gate snapshot) until closed.
	callerKeysGate chan struct{}
	callerKeysOnce sync.Once
	callerKeysOpen chan struct{}
	// Gateway self endpoint (/v1/magpie/me) state used by the on-demand points
	// refresh tests: meSecrets maps a caller key secret to its key id; meCalls
	// counts gateway /me requests; meLimits overrides the limits[] payload;
	// meStatus != 0 makes /me fail with that HTTP status.
	meSecrets map[string]string
	meCalls   int
	meLimits  []map[string]any
	meStatus  int
	server    *httptest.Server
}

func newFakeMagpieAdmin(t *testing.T) *fakeMagpieAdmin {
	t.Helper()
	f := &fakeMagpieAdmin{webKey: "magpie-web-key-test", quotasCallsAt: map[string]bool{}, meSecrets: map[string]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/magpie/me" {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.meCalls++
			if f.meStatus != 0 {
				http.Error(w, `{"error":"upstream refused"}`, f.meStatus)
				return
			}
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			token := strings.TrimPrefix(auth, "Bearer ")
			keyID, ok := f.meSecrets[strings.TrimSpace(token)]
			if !ok || strings.TrimSpace(token) == "" {
				http.Error(w, `{"error":"invalid api key"}`, http.StatusUnauthorized)
				return
			}
			if f.meLimits != nil {
				magpieTestJSON(w, map[string]any{"name": "fake-magpie", "limits": f.meLimits})
				return
			}
			limits := make([]map[string]any, 0, 1)
			for _, key := range f.keys {
				if key.ID != keyID || key.Used == nil {
					continue
				}
				limits = append(limits, map[string]any{
					"period": key.Used.Period, "cost": key.Used.Cost,
					"costLimit": key.Used.CostLimit, "costLeft": key.Used.CostLeft,
				})
			}
			magpieTestJSON(w, map[string]any{"name": "fake-magpie", "limits": limits})
			return
		}
		if r.URL.Path == "/" {
			if r.URL.Query().Get("k") == f.webKey {
				http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		cookie, err := r.Cookie("magpie")
		if err != nil || cookie.Value != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/caller-keys":
			// callerKeysGate blocks only the FIRST GET (usually the background
			// sync's snapshot) after this handler copied the key list, so the
			// response reflects pre-gate state while concurrent write-path
			// requests proceed unblocked.
			keys := append([]fakeMagpieKey(nil), f.keys...)
			gate := f.callerKeysGate
			open := f.callerKeysOpen
			f.callerKeysGate = nil
			f.mu.Unlock()
			if gate != nil {
				if open != nil {
					f.callerKeysOnce.Do(func() { close(open) })
				}
				<-gate
			}
			f.mu.Lock()
			magpieTestJSON(w, map[string]any{"keys": keys})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/caller-keys/"):
			action := strings.TrimPrefix(r.URL.Path, "/api/caller-keys/")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
				return
			}
			if action == f.failPost && (f.failPostKey == "" || fmt.Sprint(body["key"]) == f.failPostKey) {
				http.Error(w, `{"error":"upstream refused"}`, http.StatusBadRequest)
				return
			}
			entry := action + ":" + fmt.Sprint(body["key"])
			if action == "limit-key" {
				if lim, ok := body["limit"].(map[string]any); ok {
					if cost, ok := lim["cost"].(float64); ok {
						entry += fmt.Sprintf(":%.4f", cost)
					}
				}
			}
			f.actionLog = append(f.actionLog, entry)
			secret := ""
			switch action {
			case "add-key":
				f.nextID++
				id := fmt.Sprintf("mk-%04d", f.nextID)
				secret = fmt.Sprintf("sk-magpie-key-%032d", f.nextID)
				f.keys = append(f.keys, fakeMagpieKey{
					ID: id, Name: fmt.Sprint(body["name"]),
					Masked: "sk-magpie-key-…" + secret[len(secret)-6:],
					Quotas: false,
				})
			case "copy-key":
				secret = "sk-magpie-key-copied-secret-0000"
			case "concurrency-key":
				for i := range f.keys {
					if f.keys[i].ID == body["key"] {
						f.keys[i].MaxConcurrency = int(body["maxConcurrency"].(float64))
					}
				}
			case "limit-key":
				limRaw, hasLimit := body["limit"]
				for i := range f.keys {
					if f.keys[i].ID != body["key"] {
						continue
					}
					if !hasLimit || limRaw == nil {
						f.keys[i].Limit = nil
						continue
					}
					lim := limRaw.(map[string]any)
					cost, _ := lim["cost"].(float64)
					if cost <= 0 {
						f.keys[i].Limit = nil
						continue
					}
					f.keys[i].Limit = &fakeLimit{Period: fmt.Sprint(lim["period"]), Cost: cost}
					// Magpie keeps the window Since when period=total changes the
					// cap, so used.cost stays and costLimit/costLeft follow the cap.
					if f.keys[i].Used != nil {
						f.keys[i].Used.CostLimit = cost
						left := cost - f.keys[i].Used.Cost
						if left < 0 {
							left = 0
						}
						f.keys[i].Used.CostLeft = left
					}
				}
			case "remove-key":
				out := f.keys[:0]
				for _, k := range f.keys {
					if k.ID != body["key"] {
						out = append(out, k)
					}
				}
				f.keys = out
			case "group-key":
				for i := range f.keys {
					if f.keys[i].ID == body["key"] {
						f.keys[i].Group = fmt.Sprint(body["group"])
					}
				}
			case "off-key":
				for i := range f.keys {
					if f.keys[i].ID == body["key"] {
						f.keys[i].Off = true
					}
				}
			case "on-key":
				for i := range f.keys {
					if f.keys[i].ID == body["key"] {
						f.keys[i].Off = false
					}
				}
			case "quotas-key":
				enabled, _ := body["quotas"].(bool)
				keyID := fmt.Sprint(body["key"])
				f.quotasCalls = append(f.quotasCalls, keyID)
				f.quotasCallsAt[keyID] = enabled
				for i := range f.keys {
					if f.keys[i].ID == keyID {
						f.keys[i].Quotas = enabled
					}
				}
			default:
				http.Error(w, `{"error":"unknown action"}`, http.StatusBadRequest)
				return
			}
			magpieTestJSON(w, map[string]any{"keys": f.keys, "secret": secret})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func magpieTestJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeMagpieAdmin) snapshot() []fakeMagpieKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeMagpieKey, len(f.keys))
	copy(out, f.keys)
	return out
}

func magpieEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	provider := testChatOIDCProvider(t, pool)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = provider
	})
}

func resetMagpieTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		for _, table := range []string{"chat_sessions", "magpie_user_keys", "magpie_services"} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
				t.Errorf("reset %s: %v", table, err)
			}
		}
		if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key = 'chat.app_config'`); err != nil {
			t.Errorf("reset chat config: %v", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE magpie_groups SET default_balance_cents = CASE key WHEN 'vip' THEN 1000 WHEN 'svip' THEN 10000 ELSE 0 END, concurrency = CASE key WHEN 'vip' THEN 6 WHEN 'svip' THEN 10 ELSE 4 END`); err != nil {
			t.Errorf("reset magpie groups: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func magpieSeedService(t *testing.T, env *testEnv, adminEnv *testEnv, slug, name, baseURL, webKey string) string {
	t.Helper()
	res := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/services", mustJSON(t, map[string]any{
		"slug": slug, "name": name, "baseUrl": baseURL, "webKey": webKey,
	}), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create service status = %d (body %s)", res.status, res.body)
	}
	service := decode(t, res.body)["service"].(map[string]any)
	return service["id"].(string)
}

func TestMagpieServiceManagement(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	adminName, _ := chatAdminLogin(t, pool, adminEnv, suffix)

	// Anonymous/non-admin rejected.
	if res := env.do(t, http.MethodGet, "/api/apps/magpie/services", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous list status = %d, want 401", res.status)
	}
	userName := "muser" + suffix
	userPassword := "magpie user password 123"
	seedAccount(t, pool, accountSeed{Username: userName, Password: userPassword})
	loginOK(t, env, userName, userPassword)
	if res := env.do(t, http.MethodGet, "/api/apps/magpie/services", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin list status = %d, want 403", res.status)
	}

	fake := newFakeMagpieAdmin(t)
	// First service becomes default even if the create request sends isDefault:false.
	first := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/services", mustJSON(t, map[string]any{
		"slug": "first", "name": "首个实例", "baseUrl": "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2],
		"webKey": fake.webKey, "isDefault": false,
	}), nil)
	if first.status != http.StatusCreated {
		t.Fatalf("create first service status = %d (body %s)", first.status, first.body)
	}
	firstService := decode(t, first.body)["service"].(map[string]any)
	if firstService["isDefault"] != true {
		t.Errorf("first service isDefault = %v, want true", firstService["isDefault"])
	}
	firstID := firstService["id"].(string)
	// Delete the first service so the rest of the test sees only the seeded fde2e service.
	if res := adminEnv.do(t, http.MethodDelete, "/api/apps/magpie/services/"+firstID, "", nil); res.status != http.StatusOK {
		t.Fatalf("delete first service status = %d (body %s)", res.status, res.body)
	}
	id := magpieSeedService(t, env, adminEnv, "fde2e", "FDE2E 默认", "http://127.0.0.1:"+strings.Split(fake.server.URL, ":")[2], fake.webKey)

	// List hides web key, exposes mask.
	list := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/services", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list services status = %d (body %s)", list.status, list.body)
	}
	if strings.Contains(string(list.body), fake.webKey) {
		t.Fatal("list services leaked web key")
	}
	listBody := decode(t, list.body)
	items := listBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("services = %v", items)
	}
	svc := items[0].(map[string]any)
	if svc["id"] != id || svc["webKeyConfigured"] != true || svc["webKeyMask"] != "••••••••" || svc["isDefault"] != true {
		t.Errorf("service DTO = %v", svc)
	}

	// At rest: sealed, not plaintext.
	var stored string
	if err := pool.QueryRow(context.Background(), `SELECT encode(web_key_sealed,'escape') FROM magpie_services WHERE id = $1::uuid`, id).Scan(&stored); err != nil {
		t.Fatalf("read sealed web key: %v", err)
	}
	if strings.Contains(stored, fake.webKey) {
		t.Fatal("stored web key is plaintext")
	}
	var auditMeta string
	if err := pool.QueryRow(context.Background(), `SELECT meta::text FROM audit_events WHERE event_type = 'magpie.service.create' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read create audit: %v", err)
	}
	if strings.Contains(auditMeta, fake.webKey) {
		t.Fatal("audit meta contains plaintext web key")
	}

	// Test connectivity uses stored key and reports key count.
	testRes := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/services/"+id+"/test", `{}`, nil)
	if testRes.status != http.StatusOK {
		t.Fatalf("service test status = %d (body %s)", testRes.status, testRes.body)
	}
	if decode(t, testRes.body)["ok"] != true {
		t.Errorf("service test body = %s", testRes.body)
	}

	// Update requires at least one field; clears web key only when disabled.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, `{}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("empty update status = %d, want 400", res.status)
	}
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, `{"clearWebKey":true}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("clear key while enabled status = %d, want 400", res.status)
	}
	updated := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, mustJSON(t, map[string]any{
		"name": "FDE2E 生产", "enabled": true,
	}), nil)
	if updated.status != http.StatusOK {
		t.Fatalf("update service status = %d (body %s)", updated.status, updated.body)
	}
	// Disabling and clearing the stored key must satisfy web_key_sealed NOT NULL.
	cleared := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, `{"enabled":false,"clearWebKey":true}`, nil)
	if cleared.status != http.StatusOK {
		t.Fatalf("clear key while disabled status = %d (body %s)", cleared.status, cleared.body)
	}
	clearedService := decode(t, cleared.body)["service"].(map[string]any)
	if clearedService["webKeyConfigured"] != false || clearedService["enabled"] != false {
		t.Errorf("cleared service = %v", clearedService)
	}
	// Enabling again without a key is refused, then restore the key for later checks.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, `{"enabled":true}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("re-enable without key status = %d, want 400", res.status)
	}
	restored := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+id, mustJSON(t, map[string]any{
		"enabled": true, "webKey": fake.webKey,
	}), nil)
	if restored.status != http.StatusOK {
		t.Fatalf("restore web key status = %d (body %s)", restored.status, restored.body)
	}
	if decode(t, updated.body)["service"].(map[string]any)["name"] != "FDE2E 生产" {
		t.Errorf("updated service = %s", updated.body)
	}

	// Delete blocked while bound keys exist (seed one binding directly).
	accountID := seedAccount(t, pool, accountSeed{Username: "mbind" + suffix, Password: "binding password 123"})
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
VALUES ($1::uuid, $2::uuid, 'mk-bound', 'bound', 'sk-magpie-key-…bound', '\x01', 'normal', 0)`, accountID, id); err != nil {
		t.Fatalf("seed binding: %v", err)
	}
	if res := adminEnv.do(t, http.MethodDelete, "/api/apps/magpie/services/"+id, "", nil); res.status != http.StatusConflict {
		t.Errorf("delete bound service status = %d, want 409", res.status)
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM magpie_user_keys`); err != nil {
		t.Fatalf("clear bindings: %v", err)
	}
	if res := adminEnv.do(t, http.MethodDelete, "/api/apps/magpie/services/"+id, "", nil); res.status != http.StatusOK {
		t.Fatalf("delete service status = %d (body %s)", res.status, res.body)
	}
	_ = adminName
}

func TestMagpieGroupsConcurrencyAndBalanceGrant(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	magpieSeedService(t, adminEnv, adminEnv, "fde2e", "FDE2E", baseURL, fake.webKey)

	// Seed two bound users, each with a Magpie key.
	userA := seedAccount(t, pool, accountSeed{Username: "granta" + suffix, Password: "user a password 123"})
	userB := seedAccount(t, pool, accountSeed{Username: "grantb" + suffix, Password: "user b password 123"})
	seedBoundKey := func(accountID, keyID, group string, balance int) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, $2, $2, 'sk-magpie-key-…' || right($2, 4), '\x01', $3, $4 FROM magpie_services s LIMIT 1`,
			accountID, keyID, group, balance); err != nil {
			t.Fatalf("seed bound key %s: %v", keyID, err)
		}
		fake.mu.Lock()
		fake.keys = append(fake.keys, fakeMagpieKey{ID: keyID, Name: keyID, Masked: "sk-magpie-key-…" + keyID[len(keyID)-4:]})
		fake.mu.Unlock()
	}
	seedBoundKey(userA, "mk-user-a", "normal", 0)
	seedBoundKey(userB, "mk-user-b", "normal", 0)

	// Default groups exist with the requested defaults.
	groups := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/groups", "", nil)
	if groups.status != http.StatusOK {
		t.Fatalf("groups status = %d (body %s)", groups.status, groups.body)
	}
	groupItems := decode(t, groups.body)["items"].([]any)
	wantDefaults := map[string][2]float64{"normal": {0, 4}, "vip": {1000, 6}, "svip": {10000, 10}}
	for _, raw := range groupItems {
		item := raw.(map[string]any)
		key := item["key"].(string)
		want, ok := wantDefaults[key]
		if !ok {
			continue
		}
		if item["defaultBalanceCents"] != want[0] || item["concurrency"] != want[1] {
			t.Errorf("group %s defaults = %v", key, item)
		}
	}

	// Update normal group concurrency to 8 -> batch concurrency-key on both keys.
	upd := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/groups/normal", mustJSON(t, map[string]any{
		"concurrency": 8,
	}), nil)
	if upd.status != http.StatusOK {
		t.Fatalf("update normal group status = %d (body %s)", upd.status, upd.body)
	}
	updBody := decode(t, upd.body)
	apply := updBody["apply"].(map[string]any)
	if apply["total"] != float64(2) || apply["succeeded"] != float64(2) {
		t.Errorf("concurrency apply = %v", apply)
	}
	for _, key := range fake.snapshot() {
		if key.MaxConcurrency != 8 {
			t.Errorf("magpie key %s maxConcurrency = %d, want 8", key.ID, key.MaxConcurrency)
		}
	}

	// Grant $5 (500 cents) to the normal group -> both keys get total cost 5.00.
	grant := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"groupKey": "normal", "amountCents": 500, "mode": "set",
	}), nil)
	if grant.status != http.StatusOK {
		t.Fatalf("grant status = %d (body %s)", grant.status, grant.body)
	}
	grantBody := decode(t, grant.body)
	if grantBody["succeeded"] != float64(2) || grantBody["total"] != float64(2) {
		t.Errorf("grant body = %v", grantBody)
	}
	for _, key := range fake.snapshot() {
		if key.Limit == nil || key.Limit.Period != "total" || key.Limit.Cost != 5.0 {
			t.Errorf("magpie key %s limit = %+v, want total 5.00", key.ID, key.Limit)
		}
		if key.Off {
			t.Errorf("magpie key %s should be enabled (on-key) after positive grant", key.ID)
		}
	}

	// Setting the grant back to $0 turns both keys off (zero-balance gate).
	zeroSet := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"groupKey": "normal", "amountCents": 0, "mode": "set",
	}), nil)
	if zeroSet.status != http.StatusOK {
		t.Fatalf("zero set grant status = %d (body %s)", zeroSet.status, zeroSet.body)
	}
	for _, key := range fake.snapshot() {
		if !key.Off {
			t.Errorf("magpie key %s should be off after $0 set grant", key.ID)
		}
	}
	// Re-grant $5 to continue the rest of the test from a funded state.
	if res := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"groupKey": "normal", "amountCents": 500, "mode": "set",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("re-grant status = %d (body %s)", res.status, res.body)
	}

	// Accumulate $2.50 on one account -> 7.50 (still on-key).
	add := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userA}, "amountCents": 250, "mode": "add",
	}), nil)
	if add.status != http.StatusOK {
		t.Fatalf("add grant status = %d (body %s)", add.status, add.body)
	}
	var balanceA int
	if err := pool.QueryRow(context.Background(), `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, userA).Scan(&balanceA); err != nil {
		t.Fatalf("read balance A: %v", err)
	}
	if balanceA != 750 {
		t.Errorf("balance A = %d, want 750", balanceA)
	}

	// Update one binding: move to vip (concurrency 6) keeps the existing
	// wallet balance (group default applies only to the first binding), then
	// set a custom balance explicitly.
	bind := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userA, mustJSON(t, map[string]any{
		"groupKey": "vip",
	}), nil)
	if bind.status != http.StatusOK {
		t.Fatalf("update binding status = %d (body %s)", bind.status, bind.body)
	}
	binding := decode(t, bind.body)["binding"].(map[string]any)
	if binding["groupKey"] != "vip" || binding["balanceCents"] != float64(750) || binding["concurrency"] != float64(6) {
		t.Errorf("binding = %v, want group vip with balance preserved at 750", binding)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-a" && (key.MaxConcurrency != 6 || key.Limit == nil || key.Limit.Cost != 7.5 || key.Off) {
			t.Errorf("magpie key A after vip = %+v, want concurrency 6 and limit 7.50 (balance 750 preserved)", key)
		}
	}
	// Setting a binding back to $0 disables the key; restoring positive balance
	// enables it again.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userA, mustJSON(t, map[string]any{
		"balanceCents": 0,
	}), nil); res.status != http.StatusOK {
		t.Fatalf("binding zero balance status = %d (body %s)", res.status, res.body)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-a" && !key.Off {
			t.Errorf("magpie key A should be off after $0 balance binding update = %+v", key)
		}
	}
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userA, mustJSON(t, map[string]any{
		"balanceCents": 1000,
	}), nil); res.status != http.StatusOK {
		t.Fatalf("binding positive balance status = %d (body %s)", res.status, res.body)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-a" && key.Off {
			t.Errorf("magpie key A should be on after positive balance binding update = %+v", key)
		}
	}

	// Gateway failure while updating a binding must restore the concurrency the
	// key had before the request (Magpie and Hive stay consistent).
	fake.mu.Lock()
	fake.failPost = "limit-key"
	fake.mu.Unlock()
	failBind := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userB, mustJSON(t, map[string]any{
		"groupKey": "vip",
	}), nil)
	if failBind.status != http.StatusBadGateway {
		t.Fatalf("binding update with failing limit status = %d (body %s)", failBind.status, failBind.body)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-b" && key.MaxConcurrency != 8 {
			t.Errorf("rollback key B concurrency = %d, want 8", key.MaxConcurrency)
		}
	}
	// Recover: a later grant to userB must still see balance 0 and set cap $1.
	fake.mu.Lock()
	fake.failPost = ""
	fake.mu.Unlock()
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userB, mustJSON(t, map[string]any{
		"groupKey": "vip", "balanceCents": 100,
	}), nil); res.status != http.StatusOK {
		t.Fatalf("binding update after recovery status = %d (body %s)", res.status, res.body)
	}
	// Failure switching a key off (off-key) rolls back concurrency, cost limit
	// and leaves the key in its previous on state.
	fake.mu.Lock()
	fake.failPost = "off-key"
	fake.mu.Unlock()
	offFail := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userB, mustJSON(t, map[string]any{
		"balanceCents": 0,
	}), nil)
	if offFail.status != http.StatusBadGateway {
		t.Fatalf("binding update with failing off-key status = %d (body %s)", offFail.status, offFail.body)
	}
	fake.mu.Lock()
	fake.failPost = ""
	fake.mu.Unlock()
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-b" {
			if key.MaxConcurrency != 6 || key.Limit == nil || key.Limit.Cost != 1 || key.Off {
				t.Errorf("key B after off-key failure rollback = %+v, want concurrency 6, cost 1, on", key)
			}
		}
	}

	// Reject group+accountIds together and unknown group.
	if res := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"groupKey": "normal", "accountIds": []string{userA}, "amountCents": 1,
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("both targets status = %d, want 400", res.status)
	}
	if res := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"groupKey": "missing", "amountCents": 1,
	}), nil); res.status != http.StatusNotFound {
		t.Errorf("unknown group grant status = %d, want 404", res.status)
	}

	// Bindings list hides secrets and reports balance/group.
	bindings := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/bindings", "", nil)
	if bindings.status != http.StatusOK {
		t.Fatalf("bindings status = %d (body %s)", bindings.status, bindings.body)
	}
	if strings.Contains(string(bindings.body), `"secret"`) || strings.Contains(string(bindings.body), `"apiKey"`) {
		t.Fatal("bindings list leaked key material")
	}
	bindItems := decode(t, bindings.body)["items"].([]any)
	if len(bindItems) != 2 {
		t.Errorf("bindings count = %d, want 2", len(bindItems))
	}

	// Accounts list annotates bound state.
	accounts := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/accounts", "", nil)
	if accounts.status != http.StatusOK {
		t.Fatalf("accounts status = %d (body %s)", accounts.status, accounts.body)
	}
	boundFound := 0
	for _, raw := range decode(t, accounts.body)["items"].([]any) {
		item := raw.(map[string]any)
		if item["bound"] == true {
			boundFound++
		}
	}
	if boundFound < 2 {
		t.Errorf("bound accounts = %d, want >= 2", boundFound)
	}
}

func TestChatLoginAndPerUserKeyBinding(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "fde2e", "FDE2E 默认", baseURL, fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "showModelSelector": true, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status = %d (body %s)", res.status, res.body)
	}

	userName := "chatuser" + suffix
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "chat user password 123"})

	// The old password login endpoint is gone: chat authenticates through OIDC
	// (chat-web public client) and exchanges the access token.
	removed := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", `{"identifier":"x","password":"y"}`, nil)
	if removed.status != http.StatusNotFound && removed.status != http.StatusMethodNotAllowed {
		t.Fatalf("removed /api/chat/auth/login status = %d, want 404 (body %s)", removed.status, removed.body)
	}
	// An invalid OIDC access token is a uniform 401.
	bad := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{"Authorization": "Bearer not-a-token"})
	if bad.status != http.StatusUnauthorized {
		t.Fatalf("bad oidc exchange status = %d, want 401 (body %s)", bad.status, bad.body)
	}

	// OIDC exchange issues a chat bearer token and sets no Hive cookie.
	oidcAccess := mintChatOIDCAccessToken(t, pool, env.oidc, userID, nil)
	login := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{
		"Authorization": "Bearer " + oidcAccess, "Origin": "https://chat.fde2e.com",
	})
	if login.status != http.StatusOK {
		t.Fatalf("chat oidc exchange status = %d (body %s)", login.status, login.body)
	}
	if login.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("chat exchange ACAO = %q", login.header.Get("Access-Control-Allow-Origin"))
	}
	if strings.Contains(login.header.Get("Set-Cookie"), "hive_session") {
		t.Error("chat exchange must not issue a Hive session cookie")
	}
	token := decode(t, login.body)["token"].(string)
	if token == "" {
		t.Fatal("chat exchange returned empty token")
	}
	authHeaders := map[string]string{"Authorization": "Bearer " + token, "Origin": "https://chat.fde2e.com"}

	// The chat token must NOT work against the Hive console API.
	if res := env.doAnon(t, http.MethodGet, "/api/auth/me", "", authHeaders); res.status != http.StatusUnauthorized {
		t.Errorf("chat token reached /api/auth/me status = %d (body %s)", res.status, res.body)
	}

	// /api/chat/auth/me returns the account.
	me := env.doAnon(t, http.MethodGet, "/api/chat/auth/me", "", authHeaders)
	if me.status != http.StatusOK || decode(t, me.body)["account"].(map[string]any)["username"] != userName {
		t.Fatalf("chat me status = %d body = %s", me.status, me.body)
	}

	// Key ensure creates one Magpie key, applies normal defaults ($0 cap -> 0.0001, concurrency 4).
	ensure := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, authHeaders)
	if ensure.status != http.StatusOK {
		t.Fatalf("key ensure status = %d (body %s)", ensure.status, ensure.body)
	}
	ensureBody := decode(t, ensure.body)
	apiKey := ensureBody["apiKey"].(string)
	if !strings.HasPrefix(apiKey, "sk-magpie-key-") || ensureBody["bound"] != true || ensureBody["groupKey"] != "normal" {
		t.Fatalf("ensure body = %v", ensureBody)
	}
	if ensureBody["created"] != true {
		t.Errorf("ensure body = %v", ensureBody)
	}
	if ensureBody["baseUrl"] != baseURL {
		t.Errorf("ensure baseUrl = %v", ensureBody["baseUrl"])
	}

	// Idempotent second call returns the same key, created=false.
	again := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, authHeaders)
	if again.status != http.StatusOK {
		t.Fatalf("second key ensure status = %d (body %s)", again.status, again.body)
	}
	againBody := decode(t, again.body)
	if againBody["apiKey"] != apiKey || againBody["created"] != false {
		t.Errorf("second ensure = %v", againBody)
	}
	fakeKeys := fake.snapshot()
	if len(fakeKeys) != 1 || fakeKeys[0].MaxConcurrency != 4 || fakeKeys[0].Limit == nil ||
		fakeKeys[0].Limit.Period != "total" || fakeKeys[0].Limit.Cost != 0.0001 || !fakeKeys[0].Off || !fakeKeys[0].Quotas {
		t.Fatalf("fake magpie keys = %+v", fakeKeys)
	}
	fake.mu.Lock()
	quotaCalls := append([]string(nil), fake.quotasCalls...)
	fake.mu.Unlock()
	if len(quotaCalls) == 0 || quotaCalls[0] != fakeKeys[0].ID {
		t.Errorf("quotas-key calls = %v, want one with key %s", quotaCalls, fakeKeys[0].ID)
	}
	// The binding persists the quotas flag and initial cache (used 0, balance
	// = group default 0); remaining_cents no longer exists.
	var dbQuotas bool
	var dbUsed, dbBalance int
	var dbSynced *time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT quotas_enabled, used_cents, balance_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`,
		userID).Scan(&dbQuotas, &dbUsed, &dbBalance, &dbSynced); err != nil {
		t.Fatalf("read binding cache: %v", err)
	}
	if !dbQuotas || dbUsed != 0 || dbBalance != 0 || dbSynced != nil {
		t.Errorf("binding cache after create = quotas:%v used:%d balance:%d synced:%v, want true/0/0/nil", dbQuotas, dbUsed, dbBalance, dbSynced)
	}

	// /api/chat/config now returns the config + the caller's own key without
	// exposing any shared admin key.
	cfgRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", authHeaders)
	if cfgRes.status != http.StatusOK {
		t.Fatalf("chat config status = %d (body %s)", cfgRes.status, cfgRes.body)
	}
	cfgBody := decode(t, cfgRes.body)
	cfgRuntime := cfgBody["config"].(map[string]any)
	if cfgRuntime["model"] != "auto/deepseek-v4.1-flash" ||
		cfgRuntime["baseUrl"] != baseURL ||
		cfgRuntime["showModelSelector"] != true {
		t.Errorf("chat config runtime = %v", cfgRuntime)
	}
	keyObj := cfgBody["key"].(map[string]any)
	if keyObj["apiKey"] != nil || keyObj["bound"] != true || keyObj["magpieKeyMasked"] == "" {
		t.Errorf("chat config key = %v", keyObj)
	}

	// DB stores the key sealed, audit does not contain plaintext.
	var stored string
	if err := pool.QueryRow(context.Background(), `SELECT encode(magpie_key_secret_sealed, 'escape') FROM magpie_user_keys`).Scan(&stored); err != nil {
		t.Fatalf("read sealed user key: %v", err)
	}
	if strings.Contains(stored, apiKey) {
		t.Fatal("user key stored in plaintext")
	}
	var auditMeta string
	if err := pool.QueryRow(context.Background(), `SELECT meta::text FROM audit_events WHERE event_type = 'magpie.binding.create' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read binding audit: %v", err)
	}
	if strings.Contains(auditMeta, apiKey) {
		t.Fatal("binding audit contains plaintext key")
	}

	// A second user logging in gets their own distinct key.
	otherName := "chatuser2" + suffix
	otherID := seedExternalChatAccount(t, pool, accountSeed{Username: otherName, Password: "chat user password 123"})
	otherToken := chatLoginForAccount(t, env, otherID)
	otherEnsure := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + otherToken})
	if otherEnsure.status != http.StatusOK {
		t.Fatalf("other ensure status = %d (body %s)", otherEnsure.status, otherEnsure.body)
	}
	if decode(t, otherEnsure.body)["apiKey"] == apiKey {
		t.Fatal("two users received the same Magpie key")
	}

	// Logout revokes the token.
	logout := env.doAnon(t, http.MethodPost, "/api/chat/auth/logout", `{}`, authHeaders)
	if logout.status != http.StatusOK {
		t.Fatalf("logout status = %d (body %s)", logout.status, logout.body)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/auth/me", "", authHeaders); res.status != http.StatusUnauthorized {
		t.Errorf("token after logout status = %d, want 401", res.status)
	}

	// With the seeded default service still enabled, a second ensure is
	// idempotent and returns the same bound key (no new key minted).
	otherKeysBefore := len(fake.snapshot())
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + otherToken}); res.status != http.StatusOK {
		t.Fatalf("other ensure after default exists status = %d (body %s)", res.status, res.body)
	}
	if after := len(fake.snapshot()); after != otherKeysBefore {
		t.Errorf("idempotent ensure minted a new key: %d -> %d", otherKeysBefore, after)
	}
	// Without any enabled service, a still-unbound user gets the readable 503
	// E_APP_NOT_CONFIGURED and no Magpie key is created on either side.
	thirdName := "chatuser3" + suffix
	thirdID := seedExternalChatAccount(t, pool, accountSeed{Username: thirdName, Password: "chat user password 123"})
	thirdToken := chatLoginForAccount(t, env, thirdID)
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_services SET enabled = false`); err != nil {
		t.Fatalf("disable all magpie services: %v", err)
	}
	keysBefore := len(fake.snapshot())
	noService := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + thirdToken})
	if noService.status != http.StatusServiceUnavailable || !strings.Contains(string(noService.body), `"code":"E_APP_NOT_CONFIGURED"`) {
		t.Fatalf("ensure without usable service status = %d (body %s)", noService.status, noService.body)
	}
	if keysAfter := len(fake.snapshot()); keysAfter != keysBefore {
		t.Errorf("ensure without service created a Magpie key (%d -> %d)", keysBefore, keysAfter)
	}
	if bound := countRows(t, pool, `SELECT count(*) FROM magpie_user_keys WHERE account_id = $1::uuid`, thirdID); bound != 0 {
		t.Errorf("ensure without service persisted a binding (%d rows)", bound)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_services SET enabled = true`); err != nil {
		t.Fatalf("re-enable magpie services: %v", err)
	}

	// A failure applying initial limits must remove the just-created Magpie key
	// so retries do not leave orphan gateway keys behind.
	brokenName := "chatbroken" + suffix
	brokenID := seedExternalChatAccount(t, pool, accountSeed{Username: brokenName, Password: "chat user password 123"})
	brokenToken := chatLoginForAccount(t, env, brokenID)
	beforeKeys := len(fake.snapshot())
	fake.mu.Lock()
	fake.failPost = "concurrency-key"
	fake.mu.Unlock()
	failed := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + brokenToken})
	if failed.status != http.StatusBadGateway {
		t.Fatalf("ensure with failing concurrency status = %d (body %s)", failed.status, failed.body)
	}
	fake.mu.Lock()
	fake.failPost = ""
	fake.mu.Unlock()
	if afterKeys := len(fake.snapshot()); afterKeys != beforeKeys {
		t.Errorf("orphan magpie keys after failed bind = %d, want %d", afterKeys, beforeKeys)
	}
	if bound := countRows(t, pool, `SELECT count(*) FROM magpie_user_keys WHERE account_id = $1::uuid`, func() string {
		var id string
		_ = pool.QueryRow(context.Background(), `SELECT id::text FROM accounts WHERE username = $1`, brokenName).Scan(&id)
		return id
	}()); bound != 0 {
		t.Errorf("failed bind persisted a Hive binding (%d rows)", bound)
	}

	// A failure turning a zero-balance key off must also remove the orphan key.
	fake.mu.Lock()
	fake.failPost = "off-key"
	fake.mu.Unlock()
	beforeOffKeys := len(fake.snapshot())
	offFailed := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + brokenToken})
	if offFailed.status != http.StatusBadGateway {
		t.Fatalf("ensure with failing off-key status = %d (body %s)", offFailed.status, offFailed.body)
	}
	fake.mu.Lock()
	fake.failPost = ""
	fake.mu.Unlock()
	if afterOffKeys := len(fake.snapshot()); afterOffKeys != beforeOffKeys {
		t.Errorf("orphan magpie keys after failed off-key = %d, want %d", afterOffKeys, beforeOffKeys)
	}

	// A failure enabling quotas-key must also remove the orphan key and not
	// persist a binding.
	fake.mu.Lock()
	fake.failPost = "quotas-key"
	fake.mu.Unlock()
	beforeQuotaKeys := len(fake.snapshot())
	quotaFailed := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + brokenToken})
	if quotaFailed.status != http.StatusBadGateway {
		t.Fatalf("ensure with failing quotas-key status = %d (body %s)", quotaFailed.status, quotaFailed.body)
	}
	fake.mu.Lock()
	fake.failPost = ""
	fake.mu.Unlock()
	if afterQuotaKeys := len(fake.snapshot()); afterQuotaKeys != beforeQuotaKeys {
		t.Errorf("orphan magpie keys after failed quotas-key = %d, want %d", afterQuotaKeys, beforeQuotaKeys)
	}
	if bound := countRows(t, pool, `SELECT count(*) FROM magpie_user_keys WHERE account_id = $1::uuid`, brokenID); bound != 0 {
		t.Errorf("failed quotas bind persisted a Hive binding (%d rows)", bound)
	}
}

// chat config bound to a specific Magpie service also directs first-use key
// binding to that service; a positive default group balance leaves the new key
// on-key, while $0 turns it off.
// TestChatEnsureWithoutUsableServiceIs503 proves first-use key binding fails
// closed with a readable 503 E_APP_NOT_CONFIGURED when no Magpie service is
// enabled, and public-config degrades to enabled:false instead of a 5xx.
func TestChatEnsureWithoutUsableServiceIs503(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	userID := seedExternalChatAccount(t, pool, accountSeed{
		Username: "chatuser" + suffix,
		Password: "chat user password 123",
	})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}

	res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("ensure with no service status = %d, want 503 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_APP_NOT_CONFIGURED" {
		t.Fatalf("ensure with no service code = %v, want E_APP_NOT_CONFIGURED", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM magpie_user_keys WHERE account_id = $1::uuid`, userID); n != 0 {
		t.Fatalf("binding rows after 503 = %d, want 0", n)
	}
	// Runtime config stays 200 with enabled=false (readable degraded state).
	cfg := env.doAnon(t, http.MethodGet, "/api/chat/config", "", headers)
	if cfg.status != http.StatusOK || decode(t, cfg.body)["config"].(map[string]any)["enabled"] != false {
		t.Fatalf("runtime config with no service = %d %s, want 200 enabled:false", cfg.status, cfg.body)
	}
	// Public config with no usable service returns only {enabled:false}.
	pub := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/public-config", "", nil).body)
	if pub["enabled"] != false || pub["baseUrl"] != nil || pub["models"] != nil {
		t.Fatalf("public config with no service = %v, want only enabled:false", pub)
	}
}

// TestChatEnsurePropagatesCorruptConfigError proves the degraded-binding path
// only applies to a missing/disabled gateway service: an unreadable/corrupt
// chat config document is an internal error and must not be swallowed as a 200
// with the stored binding.
func TestChatEnsurePropagatesCorruptConfigError(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, _ := chatSeedService(t, adminEnv, fake, "cfgcorrupt")
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "cfgcorrupt" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("initial ensure status=%d body=%s", res.status, res.body)
	}
	if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at) VALUES ('chat.app_config', '"not-an-object"'::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`); err != nil {
		t.Fatalf("corrupt chat config: %v", err)
	}
	ensure := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if ensure.status != http.StatusInternalServerError {
		t.Fatalf("ensure with corrupt config status = %d, want 500 (body %s)", ensure.status, ensure.body)
	}
	cfg := env.doAnon(t, http.MethodGet, "/api/chat/config", "", headers)
	if cfg.status != http.StatusInternalServerError {
		t.Fatalf("runtime config with corrupt config status = %d, want 500 (body %s)", cfg.status, cfg.body)
	}
}

// TestChatRuntimeConfigCorruptGroupOverrideFailsClosed proves a corrupt stored
// group override is not silently replaced by the normal group's model list.
func TestChatRuntimeConfigCorruptGroupOverrideFailsClosed(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, _ := chatSeedService(t, adminEnv, fake, "grpcorrupt")
	seedBad := func(value string) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at) VALUES ('chat.app_config', $1::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, value); err != nil {
			t.Fatalf("seed bad chat config: %v", err)
		}
	}
	seedBad(string(mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "model": "m1",
		"models":         []map[string]any{{"id": "m1", "displayName": "M1"}},
		"groupOverrides": map[string]any{"vip": map[string]any{"mode": "bogus", "model": "m1", "models": []map[string]any{{"id": "v2", "displayName": "V2"}}}},
	})))
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "grpcorrupt" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("ensure status=%d body=%s", res.status, res.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_user_keys SET group_key = 'vip' WHERE account_id = $1::uuid`, userID); err != nil {
		t.Fatalf("move binding to vip: %v", err)
	}
	cfg := env.doAnon(t, http.MethodGet, "/api/chat/config", "", headers)
	if cfg.status != http.StatusInternalServerError {
		t.Fatalf("corrupt vip override config status = %d, want 500 (body %s)", cfg.status, cfg.body)
	}
}

func TestChatEnsureUsesConfiguredService(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	defaultFake := newFakeMagpieAdmin(t)
	defaultBaseURL := "http://127.0.0.1:" + strings.Split(defaultFake.server.URL, ":")[2]
	magpieSeedService(t, adminEnv, adminEnv, "fde2e", "默认实例", defaultBaseURL, defaultFake.webKey)

	otherFake := newFakeMagpieAdmin(t)
	otherBaseURL := "http://127.0.0.1:" + strings.Split(otherFake.server.URL, ":")[2]
	otherID := magpieSeedService(t, adminEnv, adminEnv, "backup", "备用实例", otherBaseURL, otherFake.webKey)

	// Bind chat runtime config to the non-default service.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": otherID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status = %d (body %s)", res.status, res.body)
	}

	userName := "cfguser" + suffix
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}

	ensure := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if ensure.status != http.StatusOK {
		t.Fatalf("ensure status = %d (body %s)", ensure.status, ensure.body)
	}
	ensureBody := decode(t, ensure.body)
	if ensureBody["baseUrl"] != otherBaseURL {
		t.Errorf("ensure baseUrl = %v, want configured service %s", ensureBody["baseUrl"], otherBaseURL)
	}
	if keys := otherFake.snapshot(); len(keys) != 1 || !keys[0].Off {
		t.Errorf("configured service keys = %+v, want one off key (normal group $0)", keys)
	}
	if keys := defaultFake.snapshot(); len(keys) != 0 {
		t.Errorf("default service should not receive the key: %+v", keys)
	}

	// With a positive default group balance, a newly bound user's key stays on.
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_groups SET default_balance_cents = 500 WHERE key = 'normal'`); err != nil {
		t.Fatalf("raise normal default balance: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			`UPDATE magpie_groups SET default_balance_cents = 0 WHERE key = 'normal'`)
	})
	secondName := "cfgfunder" + suffix
	secondID := seedExternalChatAccount(t, pool, accountSeed{Username: secondName, Password: "chat user password 123"})
	secondToken := chatLoginForAccount(t, env, secondID)
	secondEnsure := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + secondToken})
	if secondEnsure.status != http.StatusOK {
		t.Fatalf("second ensure status = %d (body %s)", secondEnsure.status, secondEnsure.body)
	}
	for _, key := range otherFake.snapshot() {
		if !strings.HasSuffix(key.Name, secondName) {
			continue
		}
		if key.Off || key.Limit == nil || key.Limit.Cost != 5 {
			t.Errorf("funded key = %+v, want on with $5.00 cap", key)
		}
	}
}

// TestChatEnsureRebindsKeyAfterServiceChange covers the P1 consistency rule:
// after the admin rebinds chat config from Magpie service A to service B, a
// user whose key was created on A must never keep using A while runtime config
// advertises B. /api/chat/key/ensure migrates the binding onto B (new key with
// the binding's group concurrency/balance/off state), removes the old gateway
// key best-effort, audits the rebind, and later calls reuse the new key.
func TestChatEnsureRebindsKeyAfterServiceChange(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	oldFake := newFakeMagpieAdmin(t)
	oldBaseURL := "http://127.0.0.1:" + strings.Split(oldFake.server.URL, ":")[2]
	oldID := magpieSeedService(t, adminEnv, adminEnv, "old", "旧实例", oldBaseURL, oldFake.webKey)

	newFake := newFakeMagpieAdmin(t)
	newBaseURL := "http://127.0.0.1:" + strings.Split(newFake.server.URL, ":")[2]
	newID := magpieSeedService(t, adminEnv, adminEnv, "new", "新实例", newBaseURL, newFake.webKey)

	putConfig := func(serviceID string) {
		t.Helper()
		if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
			"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
		}), nil); res.status != http.StatusOK {
			t.Fatalf("save chat config bound to %s status = %d (body %s)", serviceID, res.status, res.body)
		}
	}
	putConfig(oldID)

	userName := "rebind" + suffix
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}

	first := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if first.status != http.StatusOK {
		t.Fatalf("initial ensure status = %d (body %s)", first.status, first.body)
	}
	firstBody := decode(t, first.body)
	oldKey := firstBody["apiKey"].(string)
	if firstBody["baseUrl"] != oldBaseURL || firstBody["created"] != true {
		t.Fatalf("initial ensure body = %v", firstBody)
	}
	// Fund the binding so the migrated key must keep a positive cap and stay on.
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys SET balance_cents = 500 WHERE account_id = $1::uuid`, userID); err != nil {
		t.Fatalf("fund binding: %v", err)
	}
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userID, `{"balanceCents":500}`, nil); res.status != http.StatusOK {
		t.Fatalf("sync binding balance status = %d (body %s)", res.status, res.body)
	}

	// Manually turn the old key off on the gateway (operator action) to prove
	// the rebind inherits the real Off flag, not only the balance derivation.
	{
		oldFake.mu.Lock()
		for i := range oldFake.keys {
			oldFake.keys[i].Off = true
		}
		oldFake.mu.Unlock()
	}

	// Rebind chat config to the new service.
	putConfig(newID)

	// Before the first ensure after the rebind, /api/chat/config must already
	// name the effective service for BOTH config.baseUrl and key.baseUrl so a
	// client never sends the old service's key to the new address (P1-A).
	preEnsureCfg := env.doAnon(t, http.MethodGet, "/api/chat/config", "", headers)
	if preEnsureCfg.status != http.StatusOK {
		t.Fatalf("chat config before rebind ensure status = %d (body %s)", preEnsureCfg.status, preEnsureCfg.body)
	}
	preBody := decode(t, preEnsureCfg.body)
	preRuntime := preBody["config"].(map[string]any)
	preKey := preBody["key"].(map[string]any)
	if preRuntime["baseUrl"] != newBaseURL || preKey["baseUrl"] != newBaseURL {
		t.Errorf("pre-ensure config.baseUrl=%v key.baseUrl=%v, want both effective %s",
			preRuntime["baseUrl"], preKey["baseUrl"], newBaseURL)
	}
	if preKey["bound"] != true {
		t.Errorf("pre-ensure key.bound = %v, want true (binding itself is not migrated until ensure)", preKey["bound"])
	}

	migrated := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if migrated.status != http.StatusOK {
		t.Fatalf("rebind ensure status = %d (body %s)", migrated.status, migrated.body)
	}
	migratedBody := decode(t, migrated.body)
	newKey := migratedBody["apiKey"].(string)
	if migratedBody["baseUrl"] != newBaseURL || migratedBody["created"] != true {
		t.Errorf("rebind ensure body = %v, want new baseUrl %s and created true", migratedBody, newBaseURL)
	}
	// Each fake server numbers keys from 1, so secret strings alone cannot
	// distinguish the services here; the key id and service binding prove the
	// migration moved the user onto the new service's key.
	if keys := oldFake.snapshot(); len(keys) != 0 {
		t.Errorf("old service still holds keys after rebind: %+v", keys)
	}
	newKeys := newFake.snapshot()
	if len(newKeys) != 1 {
		t.Fatalf("new service keys after rebind = %+v, want 1", newKeys)
	}
	if !newKeys[0].Off || newKeys[0].MaxConcurrency != 4 || newKeys[0].Limit == nil ||
		newKeys[0].Limit.Period != "total" || newKeys[0].Limit.Cost != 5 || !newKeys[0].Quotas {
		t.Errorf("migrated key = %+v, want off (inherited from old key) with $5 cap, concurrency 4 and quotas enabled", newKeys[0])
	}
	newFake.mu.Lock()
	rebindQuotaCalls := append([]string(nil), newFake.quotasCalls...)
	newFake.mu.Unlock()
	if len(rebindQuotaCalls) == 0 || rebindQuotaCalls[0] != newKeys[0].ID {
		t.Errorf("rebind quotas-key calls = %v, want one with key %s", rebindQuotaCalls, newKeys[0].ID)
	}
	var rebindQuotas bool
	var rebindUsed, rebindBalance int
	var rebindSynced *time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT quotas_enabled, used_cents, balance_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`,
		userID).Scan(&rebindQuotas, &rebindUsed, &rebindBalance, &rebindSynced); err != nil {
		t.Fatalf("read rebound binding cache: %v", err)
	}
	if !rebindQuotas || rebindUsed != 0 || rebindBalance != 500 || rebindSynced != nil {
		t.Errorf("rebound binding cache = quotas:%v used:%d balance:%d synced:%v, want true/0/500/nil", rebindQuotas, rebindUsed, rebindBalance, rebindSynced)
	}

	// Second call is idempotent and stays on the new service.
	again := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if again.status != http.StatusOK {
		t.Fatalf("second ensure after rebind status = %d (body %s)", again.status, again.body)
	}
	againBody := decode(t, again.body)
	if againBody["apiKey"] != newKey || againBody["created"] != false {
		t.Errorf("second ensure after rebind = %v, want same key and created false", againBody)
	}

	// /api/chat/config agrees with key.baseUrl on the new service.
	cfgRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", headers)
	if cfgRes.status != http.StatusOK {
		t.Fatalf("chat config after rebind status = %d (body %s)", cfgRes.status, cfgRes.body)
	}
	cfgBody := decode(t, cfgRes.body)
	cfgRuntime := cfgBody["config"].(map[string]any)
	keyObj := cfgBody["key"].(map[string]any)
	if cfgRuntime["baseUrl"] != newBaseURL || keyObj["baseUrl"] != newBaseURL {
		t.Errorf("config.baseUrl=%v key.baseUrl=%v, want both %s", cfgRuntime["baseUrl"], keyObj["baseUrl"], newBaseURL)
	}

	// DB row points at the new service/key and the old plaintext is gone.
	var storedService, storedKeyID string
	var sealed string
	if err := pool.QueryRow(context.Background(),
		`SELECT service_id::text, magpie_key_id, encode(magpie_key_secret_sealed, 'escape') FROM magpie_user_keys WHERE account_id = $1::uuid`,
		userID).Scan(&storedService, &storedKeyID, &sealed); err != nil {
		t.Fatalf("read migrated binding: %v", err)
	}
	if storedService != newID || storedKeyID != newKeys[0].ID {
		t.Errorf("stored binding service=%s key=%s, want %s/%s", storedService, storedKeyID, newID, newKeys[0].ID)
	}
	if strings.Contains(sealed, newKey) || strings.Contains(sealed, oldKey) {
		t.Fatal("migrated key stored in plaintext")
	}
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'magpie.binding.rebind' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read rebind audit: %v", err)
	}
	var auditFields map[string]any
	if err := json.Unmarshal([]byte(auditMeta), &auditFields); err != nil {
		t.Fatalf("decode rebind audit: %v", err)
	}
	if auditFields["fromServiceId"] != oldID || auditFields["toServiceId"] != newID ||
		auditFields["balanceCents"] != float64(500) || auditFields["keyOff"] != true {
		t.Errorf("rebind audit meta = %v (keyOff should mirror the old key's real Off)", auditFields)
	}
	if strings.Contains(auditMeta, newKey) || strings.Contains(auditMeta, oldKey) {
		t.Fatal("rebind audit contains plaintext key")
	}
}

func TestChatLoginCORSAndOriginGuard(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	userName := "corsuser" + suffix
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "cors user password 123"})
	oidcAccess := mintChatOIDCAccessToken(t, pool, env.oidc, userID, nil)

	// Preflight from allowlisted origin returns 204 with ACAO and headers.
	preflight := env.doAnon(t, http.MethodOptions, "/api/chat/auth/oidc/exchange", "", map[string]string{
		"Origin":                         "https://chat.fde2e.com",
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "content-type, authorization",
	})
	if preflight.status != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", preflight.status)
	}
	if preflight.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("preflight ACAO = %q", preflight.header.Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(preflight.header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("preflight allow headers = %q", preflight.header.Get("Access-Control-Allow-Headers"))
	}
	// Disallowed origin gets no ACAO.
	foreign := env.doAnon(t, http.MethodOptions, "/api/chat/auth/oidc/exchange", "", map[string]string{
		"Origin":                        "https://evil.example",
		"Access-Control-Request-Method": "POST",
	})
	if foreign.status != http.StatusNoContent {
		t.Fatalf("foreign preflight status = %d, want 204", foreign.status)
	}
	if foreign.header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("foreign preflight ACAO = %q", foreign.header.Get("Access-Control-Allow-Origin"))
	}
	// A POST from the allowlisted chat origin passes the CSRF origin guard.
	ok := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{
		"Authorization": "Bearer " + oidcAccess, "Origin": "https://chat.fde2e.com",
	})
	if ok.status != http.StatusOK {
		t.Fatalf("chat-origin POST status = %d (body %s)", ok.status, ok.body)
	}
	// A POST from an unknown origin is rejected by the origin guard.
	blocked := env.doAnon(t, http.MethodPost, "/api/chat/auth/oidc/exchange", `{}`, map[string]string{
		"Authorization": "Bearer " + oidcAccess, "Origin": "https://evil.example",
	})
	if blocked.status != http.StatusForbidden {
		t.Fatalf("evil-origin POST status = %d, want 403 (body %s)", blocked.status, blocked.body)
	}
}

func TestMagpieBalanceGrantRollsBackGatewayOnTxFailure(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	magpieSeedService(t, adminEnv, adminEnv, "fde2e", "FDE2E", baseURL, fake.webKey)

	user := seedAccount(t, pool, accountSeed{Username: "rollback" + suffix, Password: "rollback password 123"})
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, 'mk-rollback', 'mk-rollback', 'sk-magpie-key-…abcd', '\x01', 'normal', 500 FROM magpie_services s LIMIT 1`,
		user); err != nil {
		t.Fatalf("seed binding: %v", err)
	}
	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{ID: "mk-rollback", Name: "mk-rollback", Masked: "sk-magpie-key-…abcd"})
	fake.mu.Unlock()

	fn := "test_fail_magpie_grant_" + suffix
	trigger := "test_fail_magpie_grant_" + suffix
	if _, err := pool.Exec(context.Background(), fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $fn$
		BEGIN
		  IF NEW.event_type = 'magpie.balance.grant' THEN RAISE EXCEPTION 'injected grant audit failure'; END IF;
		  RETURN NEW;
		END $fn$;
		CREATE TRIGGER %s BEFORE INSERT ON audit_events
		FOR EACH ROW EXECUTE FUNCTION %s();`, fn, trigger, fn)); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON audit_events; DROP FUNCTION IF EXISTS %s();`, trigger, fn))
	})

	res := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{user}, "amountCents": 0, "mode": "set",
	}), nil)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("grant with failing audit status = %d (body %s)", res.status, res.body)
	}
	var balance int
	if err := pool.QueryRow(context.Background(), `SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, user).Scan(&balance); err != nil {
		t.Fatalf("read balance: %v", err)
	}
	if balance != 500 {
		t.Errorf("balance after rollback = %d, want 500", balance)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-rollback" {
			// Setting $0 turns the key off before the DB tx fails; rollback must
			// restore both the $5.00 cap and the previous on state.
			if key.Limit == nil || key.Limit.Cost != 5 {
				t.Errorf("gateway cap after rollback = %+v, want restored $5.00", key.Limit)
			}
			if key.Off {
				t.Errorf("gateway key after rollback = %+v, want on state restored", key)
			}
		}
	}
}

// rawDo is a goroutine-safe request helper: it never calls testing methods.
func rawDo(e *testEnv, method, path, body string, headers map[string]string) (httpResult, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		return httpResult{}, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return httpResult{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return httpResult{}, err
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// holdMagpieBindingLock acquires the per-account binding advisory lock in its
// own transaction, returning a release func. It proves the bind/grant/ensure
// write paths truly serialize on the same key.
func holdMagpieBindingLock(t *testing.T, pool *pgxpool.Pool, accountID string) func() {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock transaction: %v", err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "magpie-binding:"+accountID); err != nil {
		t.Fatalf("acquire binding lock: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		_ = tx.Rollback(ctx)
	}
	t.Cleanup(release)
	return release
}

// TestChatEnsureResolvesServiceUnderLock proves P1-1: the effective Magpie
// service is re-resolved INSIDE the per-account binding lock, so a rebind that
// lands while an ensure request is waiting for the lock can never make that
// request migrate back onto the stale service.
func TestChatEnsureResolvesServiceUnderLock(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	oldFake := newFakeMagpieAdmin(t)
	oldBaseURL := "http://127.0.0.1:" + strings.Split(oldFake.server.URL, ":")[2]
	oldID := magpieSeedService(t, adminEnv, adminEnv, "raceold", "旧实例", oldBaseURL, oldFake.webKey)
	newFake := newFakeMagpieAdmin(t)
	newBaseURL := "http://127.0.0.1:" + strings.Split(newFake.server.URL, ":")[2]
	newID := magpieSeedService(t, adminEnv, adminEnv, "racenew", "新实例", newBaseURL, newFake.webKey)

	putConfig := func(serviceID string) {
		t.Helper()
		if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
			"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
		}), nil); res.status != http.StatusOK {
			t.Fatalf("save chat config bound to %s status = %d (body %s)", serviceID, res.status, res.body)
		}
	}
	putConfig(oldID)

	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "racerebind" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("initial ensure status = %d (body %s)", res.status, res.body)
	}

	// Hold the per-account lock; the ensure request below blocks acquiring it.
	release := holdMagpieBindingLock(t, pool, userID)
	type done struct {
		res httpResult
		err error
	}
	ch := make(chan done, 1)
	go func() {
		res, err := rawDo(env, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
		ch <- done{res, err}
	}()
	// Give the request time to reach the lock wait (it must NOT finish early).
	select {
	case got := <-ch:
		t.Fatalf("ensure completed while the binding lock was held: status=%d body=%s err=%v", got.res.status, got.res.body, got.err)
	case <-time.After(250 * time.Millisecond):
	}

	// Rebind chat config to the new service while the ensure request is waiting.
	putConfig(newID)
	release()

	got := <-ch
	if got.err != nil {
		t.Fatalf("ensure after lock release: %v", got.err)
	}
	if got.res.status != http.StatusOK {
		t.Fatalf("ensure after lock release status=%d body=%s", got.res.status, got.res.body)
	}
	body := decode(t, got.res.body)
	if body["baseUrl"] != newBaseURL || body["created"] != true {
		t.Fatalf("ensure after concurrent rebind = %v, want new service %s and created true", body, newBaseURL)
	}
	if keys := oldFake.snapshot(); len(keys) != 0 {
		t.Errorf("old service still holds keys after rebind: %+v", keys)
	}
	newKeys := newFake.snapshot()
	if len(newKeys) != 1 {
		t.Fatalf("new service keys=%+v, want 1", newKeys)
	}
	var storedService string
	if err := pool.QueryRow(context.Background(),
		`SELECT service_id::text FROM magpie_user_keys WHERE account_id = $1::uuid`, userID).Scan(&storedService); err != nil {
		t.Fatalf("read stored service: %v", err)
	}
	if storedService != newID {
		t.Errorf("stored service=%s want %s (migrated back to stale service?)", storedService, newID)
	}
}

// TestMagpieAdminWritesShareBindingLock proves P1-2: updateMagpieBinding and
// grantMagpieBalances serialize with /api/chat/key/ensure and rebind on the
// per-account binding lock, and re-read the binding under the lock.
func TestMagpieAdminWritesShareBindingLock(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fakeA := newFakeMagpieAdmin(t)
	baseA := "http://127.0.0.1:" + strings.Split(fakeA.server.URL, ":")[2]
	serviceA := magpieSeedService(t, adminEnv, adminEnv, "locka", "A 实例", baseA, fakeA.webKey)
	fakeB := newFakeMagpieAdmin(t)
	baseB := "http://127.0.0.1:" + strings.Split(fakeB.server.URL, ":")[2]
	serviceB := magpieSeedService(t, adminEnv, adminEnv, "lockb", "B 实例", baseB, fakeB.webKey)
	_ = serviceA
	_ = serviceB

	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceA, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "lockadmin" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("initial ensure status=%d body=%s", res.status, res.body)
	}

	// --- PUT /api/apps/magpie/bindings/{accountId} waits for the lock ---
	release := holdMagpieBindingLock(t, pool, userID)
	putCh := make(chan struct {
		res httpResult
		err error
	}, 1)
	go func() {
		res, err := rawDo(adminEnv, http.MethodPut, "/api/apps/magpie/bindings/"+userID, `{"balanceCents":250}`, nil)
		putCh <- struct {
			res httpResult
			err error
		}{res, err}
	}()
	select {
	case got := <-putCh:
		t.Fatalf("binding update completed while lock held: status=%d body=%s err=%v", got.res.status, got.res.body, got.err)
	case <-time.After(250 * time.Millisecond):
	}
	release()
	gotPut := <-putCh
	if gotPut.err != nil || gotPut.res.status != http.StatusOK {
		t.Fatalf("binding update after lock release: err=%v status=%d body=%s", gotPut.err, gotPut.res.status, gotPut.res.body)
	}

	// --- grant waits for the lock and applies to the post-rebind key ---
	// Simulate a rebind that lands while the grant request is blocked: point
	// the stored binding at service B with a gateway key on B's fake, while
	// service A still has the old key.
	release = holdMagpieBindingLock(t, pool, userID)
	grantCh := make(chan struct {
		res httpResult
		err error
	}, 1)
	go func() {
		res, err := rawDo(adminEnv, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
			"accountIds": []string{userID}, "amountCents": 700, "mode": "set",
		}), nil)
		grantCh <- struct {
			res httpResult
			err error
		}{res, err}
	}()
	select {
	case got := <-grantCh:
		t.Fatalf("grant completed while lock held: status=%d body=%s err=%v", got.res.status, got.res.body, got.err)
	case <-time.After(250 * time.Millisecond):
	}
	// Rebind the stored row to service B and create the B gateway key while the
	// grant holds no lock yet (it is waiting).
	fakeB.mu.Lock()
	fakeB.nextID++
	bKeyID := fmt.Sprintf("mk-%04d", fakeB.nextID)
	fakeB.keys = append(fakeB.keys, fakeMagpieKey{ID: bKeyID, Name: "hive-lockadmin", Masked: "sk-magpie-key-…000001"})
	fakeB.mu.Unlock()
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys SET service_id = $1::uuid, magpie_key_id = $2 WHERE account_id = $3::uuid`,
		serviceB, bKeyID, userID); err != nil {
		t.Fatalf("simulate rebind row: %v", err)
	}
	release()
	gotGrant := <-grantCh
	if gotGrant.err != nil || gotGrant.res.status != http.StatusOK {
		t.Fatalf("grant after lock release: err=%v status=%d body=%s", gotGrant.err, gotGrant.res.status, gotGrant.res.body)
	}
	// The cap must have landed on B's key (re-read under lock), not the old A key.
	var newKey *fakeMagpieKey
	for _, k := range fakeB.snapshot() {
		if k.ID == bKeyID {
			kk := k
			newKey = &kk
		}
	}
	if newKey == nil || newKey.Limit == nil || newKey.Limit.Cost != 7 || newKey.Off {
		t.Fatalf("new-service key after grant = %+v, want $7.00 cap and on", newKey)
	}
	for _, k := range fakeA.snapshot() {
		if k.Limit != nil && k.Limit.Cost == 7 {
			t.Fatalf("grant modified the stale old-service key: %+v", k)
		}
	}
	var storedBalance int
	if err := pool.QueryRow(context.Background(),
		`SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, userID).Scan(&storedBalance); err != nil {
		t.Fatalf("read stored balance: %v", err)
	}
	if storedBalance != 700 {
		t.Errorf("stored balance = %d, want 700", storedBalance)
	}
}

// TestChatEnsureDoesNotSelfDeadlockPoolWithSmallMaxConns proves P1: ensure's
// lock-internal service resolution uses the transaction handle (qtx), never a
// second pool connection. With MaxConns=4 (the production DB_POOL_MAX), more
// concurrent ensures than connections must still complete.
func TestChatEnsureDoesNotSelfDeadlockPoolWithSmallMaxConns(t *testing.T) {
	url := testDatabaseURL()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	smallPool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-httpapi-pool-test"})
	if err != nil {
		t.Skipf("small-pool test skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(smallPool.Close)

	resetMagpieTables(t, smallPool)
	resetChatConfig(t, smallPool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, smallPool)
	adminEnv := magpieEnv(t, smallPool)
	chatAdminLogin(t, smallPool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "smallpool", "小连接池", baseURL, fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}

	// One shared contributor account plus 5 concurrent first-use ensures on the
	// same user: all hit the same binding lock and the tx-bound queries.
	userID := seedExternalChatAccount(t, smallPool, accountSeed{Username: "pooluser" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}

	const workers = 5
	results := make([]int, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			res, err := rawDo(env, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = res.status
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("concurrent ensure deadlocked with MaxConns=4 (pool self-starvation)")
	}
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("worker %d error: %v", i, errs[i])
		}
		if results[i] != http.StatusOK {
			t.Fatalf("worker %d status=%d, want 200", i, results[i])
		}
	}
	if keys := fake.snapshot(); len(keys) != 1 {
		t.Errorf("gateway keys after concurrent first-use ensure = %d, want 1", len(keys))
	}
}

// TestMagpieGroupConcurrencyPushUsesBindingLock proves P1: pushing a group's
// new concurrency serializes on the per-account binding lock and re-reads the
// binding under the lock, so a concurrent rebind cannot leave the new key stale.
func TestMagpieGroupConcurrencyPushUsesBindingLock(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fakeA := newFakeMagpieAdmin(t)
	baseA := "http://127.0.0.1:" + strings.Split(fakeA.server.URL, ":")[2]
	serviceA := magpieSeedService(t, adminEnv, adminEnv, "grpa", "A 实例", baseA, fakeA.webKey)
	fakeB := newFakeMagpieAdmin(t)
	baseB := "http://127.0.0.1:" + strings.Split(fakeB.server.URL, ":")[2]
	serviceB := magpieSeedService(t, adminEnv, adminEnv, "grpb", "B 实例", baseB, fakeB.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceA, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "grpmember" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("initial ensure status=%d body=%s", res.status, res.body)
	}
	// Move the stored binding to service B with a B gateway key, as a rebind would.
	fakeB.mu.Lock()
	fakeB.nextID++
	bKeyID := fmt.Sprintf("mk-%04d", fakeB.nextID)
	fakeB.keys = append(fakeB.keys, fakeMagpieKey{ID: bKeyID, Name: "hive-grpmember", Masked: "sk-magpie-key-…000001"})
	fakeB.mu.Unlock()
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys SET service_id = $1::uuid, magpie_key_id = $2 WHERE account_id = $3::uuid`,
		serviceB, bKeyID, userID); err != nil {
		t.Fatalf("simulate rebind row: %v", err)
	}

	// Hold the binding lock and request the group concurrency push; it must
	// block until the lock is released.
	release := holdMagpieBindingLock(t, pool, userID)
	type pushResult struct {
		res httpResult
		err error
	}
	pushCh := make(chan pushResult, 1)
	go func() {
		res, err := rawDo(adminEnv, http.MethodPut, "/api/apps/magpie/groups/normal", `{"concurrency":9}`, nil)
		pushCh <- pushResult{res, err}
	}()
	select {
	case got := <-pushCh:
		t.Fatalf("group concurrency push completed while binding lock held: status=%d body=%s err=%v", got.res.status, got.res.body, got.err)
	case <-time.After(250 * time.Millisecond):
	}
	release()
	got := <-pushCh
	if got.err != nil || got.res.status != http.StatusOK {
		t.Fatalf("group concurrency push after release: err=%v status=%d body=%s", got.err, got.res.status, got.res.body)
	}
	// B's current key must have received concurrency 9; A's old key must be untouched.
	var newKey *fakeMagpieKey
	for _, k := range fakeB.snapshot() {
		if k.ID == bKeyID {
			kk := k
			newKey = &kk
		}
	}
	if newKey == nil || newKey.MaxConcurrency != 9 {
		t.Fatalf("new-service key after push = %+v, want concurrency 9", newKey)
	}
	for _, k := range fakeA.snapshot() {
		if k.MaxConcurrency == 9 {
			t.Fatalf("group push modified the stale old-service key: %+v", k)
		}
	}
}

// TestMagpieGroupConcurrencyPushSkipsStaleAndMovedBinding proves a group PUT
// that loses the race (its persisted concurrency was overwritten, or the
// member left the group while it waited for the binding lock) never writes a
// stale concurrency onto the member's gateway key.
func TestMagpieGroupConcurrencyPushSkipsStaleAndMovedBinding(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "stale", "Stale 实例", baseURL, fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "staleuser" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers); res.status != http.StatusOK {
		t.Fatalf("ensure status=%d body=%s", res.status, res.body)
	}
	keys := fake.snapshot()
	if len(keys) != 1 {
		t.Fatalf("gateway keys after ensure = %d, want 1", len(keys))
	}
	keyID := keys[0].ID
	keyConcurrency := func() int {
		for _, k := range fake.snapshot() {
			if k.ID == keyID {
				return k.MaxConcurrency
			}
		}
		t.Fatalf("gateway key %s missing", keyID)
		return 0
	}
	initial := keyConcurrency()

	type pushResult struct {
		res httpResult
		err error
	}
	startPush := func(body string) (chan pushResult, func()) {
		release := holdMagpieBindingLock(t, pool, userID)
		ch := make(chan pushResult, 1)
		go func() {
			res, err := rawDo(adminEnv, http.MethodPut, "/api/apps/magpie/groups/normal", body, nil)
			ch <- pushResult{res, err}
		}()
		select {
		case got := <-ch:
			release()
			t.Fatalf("group push completed while binding lock held: %+v", got)
		case <-time.After(250 * time.Millisecond):
		}
		return ch, release
	}

	// 1) Stale concurrency: the blocked PUT commits DB=3 then waits; meanwhile
	// a newer writer sets DB=5. After release the older PUT must not push 3.
	pushCh, release := startPush(`{"concurrency":3}`)
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_groups SET concurrency = 5 WHERE key = 'normal'`); err != nil {
		release()
		t.Fatalf("simulate concurrent group update: %v", err)
	}
	release()
	got := <-pushCh
	if got.err != nil || got.res.status != http.StatusOK {
		t.Fatalf("stale push: err=%v status=%d body=%s", got.err, got.res.status, got.res.body)
	}
	if c := keyConcurrency(); c != initial {
		t.Fatalf("stale group concurrency pushed to gateway: key=%d want unchanged %d", c, initial)
	}

	// 2) Membership moved: the blocked PUT commits DB=8 then waits; meanwhile
	// the binding moves to vip. After release it must not push 8 to that key.
	pushCh, release = startPush(`{"concurrency":8}`)
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_user_keys SET group_key = 'vip' WHERE account_id = $1::uuid`, userID); err != nil {
		release()
		t.Fatalf("simulate membership move: %v", err)
	}
	release()
	got = <-pushCh
	if got.err != nil || got.res.status != http.StatusOK {
		t.Fatalf("moved-binding push: err=%v status=%d body=%s", got.err, got.res.status, got.res.body)
	}
	if c := keyConcurrency(); c != initial {
		t.Fatalf("group concurrency pushed to moved binding: key=%d want unchanged %d", c, initial)
	}
}

// TestMagpieBindingUpdateNormalizesUppercaseAccountID proves P2: an uppercase
// UUID path parameter shares the same lock key and reloads the canonical row.
func TestMagpieBindingUpdateNormalizesUppercaseAccountID(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	serviceID := magpieSeedService(t, adminEnv, adminEnv, "upper", "大写测试", baseURL, fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status=%d body=%s", res.status, res.body)
	}
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: "upperuser" + suffix, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + token}); res.status != http.StatusOK {
		t.Fatalf("initial ensure status=%d body=%s", res.status, res.body)
	}
	res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+strings.ToUpper(userID), `{"balanceCents":321}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("uppercase binding update status=%d body=%s", res.status, res.body)
	}
	body := decode(t, res.body)
	binding, _ := body["binding"].(map[string]any)
	if binding == nil || binding["accountId"] != userID || binding["balanceCents"] != float64(321) {
		t.Errorf("uppercase binding update body = %v, want canonical accountId and balance 321", body)
	}
}

// TestMagpieBindingCacheRefreshesOnWrite pins H1b: grant and updateMagpieBinding
// refresh used/remaining/usage_synced_at immediately from the Magpie write
// response (no polling wait), and when Magpie omits `used` the remaining is
// derived from the new cap without bumping usage_synced_at.
func TestMagpieBindingCacheRefreshesOnWrite(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	magpieSeedService(t, adminEnv, adminEnv, "cache", "缓存实例", baseURL, fake.webKey)
	userID := seedAccount(t, pool, accountSeed{Username: "cacheu" + suffix, Password: "cache user password 123"})
	keyID := "mk-cache-" + suffix
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, $2, $2, 'sk-magpie-key-…cache', '\x01', 'normal', 500 FROM magpie_services s LIMIT 1`,
		userID, keyID); err != nil {
		t.Fatalf("seed cache binding: %v", err)
	}
	// Remote key has an explicit total limit with used cost; Magpie echoes it on
	// limit-key/off-key so the grant response refreshes the cache.
	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…cache", Off: false,
		Limit: &fakeLimit{Period: "total", Cost: 5},
		Used:  &fakeMagpieUsed{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77},
	})
	fake.mu.Unlock()

	// Add-grant $2: the fresh probe reads the gateway costLeft = 5.00-1.23 =
	// 3.77 (377 cents), so the new wallet balance is 377+200 = 577 and the
	// derived limit becomes 577+123 = 7.00.
	grant := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 200, "mode": "add",
	}), nil)
	if grant.status != http.StatusOK {
		t.Fatalf("grant status = %d (body %s)", grant.status, grant.body)
	}
	if key, ok := tradeFakeKey(t, fake, keyID); !ok || key.Limit == nil || key.Limit.Cost != 7.0 || key.Off {
		t.Fatalf("gateway key after add-grant = %+v, want total 7.00 on (balance 5.77 + used 1.23)", key)
	}
	var balance, used int
	var syncedAt *time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT balance_cents, used_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&balance, &used, &syncedAt); err != nil {
		t.Fatalf("read cache after grant: %v", err)
	}
	if balance != 577 || used != 123 || syncedAt == nil {
		t.Fatalf("cache after add-grant = balance:%d used:%d synced:%v, want 577/123/non-null", balance, used, syncedAt)
	}

	// Binding update set-balance $10: the probe reads fresh costLeft 7.00-1.23
	// = 5.77 (577c) and used 123 -> new limit 1000+123 = 11.23, and the update
	// response exposes the fresh cache fields.
	upd := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userID, `{"balanceCents":1000}`, nil)
	if upd.status != http.StatusOK {
		t.Fatalf("update binding status = %d (body %s)", upd.status, upd.body)
	}
	if key, ok := tradeFakeKey(t, fake, keyID); !ok || key.Limit == nil || key.Limit.Cost != 11.23 || key.Off {
		t.Errorf("gateway key after update = %+v, want total 11.23 on (balance 10.00 + used 1.23)", key)
	}
	binding := decode(t, upd.body)["binding"].(map[string]any)
	if binding["balanceCents"] != float64(1000) || binding["usedCents"] != float64(123) || binding["usageSyncedAt"] == nil {
		t.Errorf("updated binding DTO = %v, want balance 1000 used 123 with usageSyncedAt", binding)
	}
	if _, has := binding["remainingCents"]; has {
		t.Errorf("updated binding DTO must not contain remainingCents: %v", binding)
	}
	// The bindings list and accounts list expose the same wallet cache fields
	// and never remainingCents.
	list := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/bindings", "", nil)
	for _, raw := range decode(t, list.body)["items"].([]any) {
		item := raw.(map[string]any)
		if item["accountId"] != userID {
			continue
		}
		if item["balanceCents"] != float64(1000) || item["usedCents"] != float64(123) || item["quotasEnabled"] != false || item["usageSyncedAt"] == nil {
			t.Errorf("binding list item = %v", item)
		}
		if _, has := item["remainingCents"]; has {
			t.Errorf("binding list item must not contain remainingCents: %v", item)
		}
	}
	accounts := adminEnv.do(t, http.MethodGet, "/api/apps/magpie/accounts", "", nil)
	foundAccount := false
	for _, raw := range decode(t, accounts.body)["items"].([]any) {
		item := raw.(map[string]any)
		if item["id"] != userID {
			continue
		}
		foundAccount = true
		if item["balanceCents"] != float64(1000) || item["usedCents"] != float64(123) || item["usageSyncedAt"] == nil {
			t.Errorf("account option = %v", item)
		}
		if _, has := item["remainingCents"]; has {
			t.Errorf("account option must not contain remainingCents: %v", item)
		}
	}
	if !foundAccount {
		t.Error("account option missing")
	}

	// Now simulate a Magpie response that omits `used` (unlimited-looking key):
	// clear the remote used, report spend.total.cost=0.50 (different from the
	// cached used 123 so the fallback assertion is non-vacuous), and grant $1
	// more; the probe has no costLeft/limit, so balance stays 1100 while
	// used_cents becomes 50 (spend.total.cost fallback) and usage_synced_at
	// stays stale.
	if err := pool.QueryRow(context.Background(),
		`SELECT usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&syncedAt); err != nil || syncedAt == nil {
		t.Fatalf("read synced_at after update binding: %v %v", syncedAt, err)
	}
	prevSynced := *syncedAt
	fake.mu.Lock()
	fake.keys[0].Used = nil
	fake.keys[0].Spend = &fakeMagpieSpend{Total: fakeMagpieSpendWindow{Cost: 0.5}}
	fake.mu.Unlock()
	grant2 := adminEnv.do(t, http.MethodPost, "/api/apps/magpie/balances/grant", mustJSON(t, map[string]any{
		"accountIds": []string{userID}, "amountCents": 100, "mode": "add",
	}), nil)
	if grant2.status != http.StatusOK {
		t.Fatalf("grant2 status = %d (body %s)", grant2.status, grant2.body)
	}
	var balance2, used2 int
	var syncedAt2 time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT balance_cents, used_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&balance2, &used2, &syncedAt2); err != nil {
		t.Fatalf("read cache after grant2: %v", err)
	}
	if balance2 != 1100 || used2 != 50 {
		t.Errorf("cache after no-used grant = balance:%d used:%d, want 1100/50 (fallback balance + spend.total.cost)", balance2, used2)
	}
	if !syncedAt2.Equal(prevSynced) {
		t.Errorf("usage_synced_at moved on no-used response: %v -> %v (must stay stale)", prevSynced, syncedAt2)
	}
}

// TestChatRebindQuotasFailureKeepsOldBinding proves a quotas-key failure
// during a service migration (chatRebindUserKey) returns 502, removes the
// just-created key from the new service (no orphan), and leaves the original
// binding + old-service key untouched so the user keeps working until a retry
// succeeds.
func TestChatRebindQuotasFailureKeepsOldBinding(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)

	oldFake := newFakeMagpieAdmin(t)
	oldBaseURL := "http://127.0.0.1:" + strings.Split(oldFake.server.URL, ":")[2]
	oldID := magpieSeedService(t, adminEnv, adminEnv, "old", "旧实例", oldBaseURL, oldFake.webKey)
	newFake := newFakeMagpieAdmin(t)
	newBaseURL := "http://127.0.0.1:" + strings.Split(newFake.server.URL, ":")[2]
	newID := magpieSeedService(t, adminEnv, adminEnv, "new", "新实例", newBaseURL, newFake.webKey)

	putConfig := func(serviceID string) {
		t.Helper()
		if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
			"enabled": true, "magpieServiceId": serviceID, "model": "auto/deepseek-v4.1-flash",
		}), nil); res.status != http.StatusOK {
			t.Fatalf("save chat config bound to %s status = %d (body %s)", serviceID, res.status, res.body)
		}
	}
	putConfig(oldID)

	userName := "rebindq" + suffix
	userID := seedExternalChatAccount(t, pool, accountSeed{Username: userName, Password: "chat user password 123"})
	token := chatLoginForAccount(t, env, userID)
	headers := map[string]string{"Authorization": "Bearer " + token}

	first := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if first.status != http.StatusOK {
		t.Fatalf("initial ensure status = %d (body %s)", first.status, first.body)
	}
	oldKeyID := "mk-0001"
	oldKeys := oldFake.snapshot()
	if len(oldKeys) != 1 || oldKeys[0].ID != oldKeyID {
		t.Fatalf("old service keys after initial bind = %+v, want one %s", oldKeys, oldKeyID)
	}

	// Rebind chat config to the new service, then make quotas-key fail so the
	// migration stops after creating the new key.
	putConfig(newID)
	newFake.mu.Lock()
	newFake.failPost = "quotas-key"
	newFake.mu.Unlock()
	t.Cleanup(func() {
		newFake.mu.Lock()
		newFake.failPost = ""
		newFake.mu.Unlock()
	})

	failed := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if failed.status != http.StatusBadGateway {
		t.Fatalf("rebind ensure with failing quotas-key status = %d, want 502 (body %s)", failed.status, failed.body)
	}
	if keys := newFake.snapshot(); len(keys) != 0 {
		t.Errorf("orphan keys left on new service after failed rebind = %+v, want none", keys)
	}
	if keys := oldFake.snapshot(); len(keys) != 1 || keys[0].ID != oldKeyID {
		t.Errorf("old service keys after failed rebind = %+v, want intact %s", keys, oldKeyID)
	}
	// The binding row still points at the old service/key with its cache intact.
	var serviceID, keyID string
	var quotas bool
	if err := pool.QueryRow(context.Background(),
		`SELECT service_id::text, magpie_key_id, quotas_enabled FROM magpie_user_keys WHERE account_id = $1::uuid`, userID,
	).Scan(&serviceID, &keyID, &quotas); err != nil {
		t.Fatalf("read binding after failed rebind: %v", err)
	}
	if serviceID != oldID || keyID != oldKeyID || !quotas {
		t.Errorf("binding after failed rebind = service:%s key:%s quotas:%v, want old service %s / key %s / true", serviceID, keyID, quotas, oldID, oldKeyID)
	}

	// Clearing the failure lets the retry migrate onto the new service.
	newFake.mu.Lock()
	newFake.failPost = ""
	newFake.mu.Unlock()
	retry := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, headers)
	if retry.status != http.StatusOK {
		t.Fatalf("retry ensure after failed rebind status = %d (body %s)", retry.status, retry.body)
	}
	retryBody := decode(t, retry.body)
	if retryBody["baseUrl"] != newBaseURL || retryBody["created"] != true {
		t.Errorf("retry ensure body = %v, want baseUrl %s created true", retryBody, newBaseURL)
	}
}
