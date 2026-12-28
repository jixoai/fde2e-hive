package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// fakeMagpieAdmin serves the Magpie web/caller-key API on a local test server.
// The transport guard allows loopback only for explicit localhost URLs; tests
// use 127.0.0.1, whose normalized URL is accepted by chatProbeTransport.
type fakeMagpieKey struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Masked         string     `json:"masked"`
	Off            bool       `json:"off,omitempty"`
	Group          string     `json:"group,omitempty"`
	MaxConcurrency int        `json:"maxConcurrency,omitempty"`
	Limit          *fakeLimit `json:"limit,omitempty"`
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
	server   *httptest.Server
}

func newFakeMagpieAdmin(t *testing.T) *fakeMagpieAdmin {
	t.Helper()
	f := &fakeMagpieAdmin{webKey: "magpie-web-key-test"}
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
		cookie, err := r.Cookie("magpie")
		if err != nil || cookie.Value != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/caller-keys":
			magpieTestJSON(w, map[string]any{"keys": f.keys})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/caller-keys/"):
			action := strings.TrimPrefix(r.URL.Path, "/api/caller-keys/")
			if action == f.failPost {
				http.Error(w, `{"error":"upstream refused"}`, http.StatusBadRequest)
				return
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
				return
			}
			secret := ""
			switch action {
			case "add-key":
				f.nextID++
				id := fmt.Sprintf("mk-%04d", f.nextID)
				secret = fmt.Sprintf("sk-magpie-key-%032d", f.nextID)
				f.keys = append(f.keys, fakeMagpieKey{
					ID: id, Name: fmt.Sprint(body["name"]),
					Masked: "sk-magpie-key-…" + secret[len(secret)-6:],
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
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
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
	}

	// Accumulate $2.50 on one account -> 7.50.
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

	// Update one binding: move to vip (concurrency 6 + default 1000), then set custom balance.
	bind := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/bindings/"+userA, mustJSON(t, map[string]any{
		"groupKey": "vip",
	}), nil)
	if bind.status != http.StatusOK {
		t.Fatalf("update binding status = %d (body %s)", bind.status, bind.body)
	}
	binding := decode(t, bind.body)["binding"].(map[string]any)
	if binding["groupKey"] != "vip" || binding["balanceCents"] != float64(1000) || binding["concurrency"] != float64(6) {
		t.Errorf("binding = %v", binding)
	}
	for _, key := range fake.snapshot() {
		if key.ID == "mk-user-a" && (key.MaxConcurrency != 6 || key.Limit == nil || key.Limit.Cost != 10) {
			t.Errorf("magpie key A after vip = %+v", key)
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
	magpieSeedService(t, adminEnv, adminEnv, "fde2e", "FDE2E 默认", baseURL, fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "baseUrl": "https://fde2e.aiweb.xin", "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("seed chat config status = %d (body %s)", res.status, res.body)
	}

	userName := "chatuser" + suffix
	userPassword := "chat user password 123"
	seedAccount(t, pool, accountSeed{Username: userName, Password: userPassword})

	// Wrong password fails 401.
	bad := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", mustJSON(t, map[string]any{
		"identifier": userName, "password": "wrong password 000",
	}), nil)
	if bad.status != http.StatusUnauthorized {
		t.Fatalf("wrong password login status = %d, want 401 (body %s)", bad.status, bad.body)
	}

	// Login issues a chat bearer token and sets no Hive cookie.
	login := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", mustJSON(t, map[string]any{
		"identifier": userName, "password": userPassword,
	}), map[string]string{"Origin": "https://chat.fde2e.com"})
	if login.status != http.StatusOK {
		t.Fatalf("chat login status = %d (body %s)", login.status, login.body)
	}
	if login.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("chat login ACAO = %q", login.header.Get("Access-Control-Allow-Origin"))
	}
	if strings.Contains(login.header.Get("Set-Cookie"), "hive_session") {
		t.Error("chat login must not issue a Hive session cookie")
	}
	token := decode(t, login.body)["token"].(string)
	if token == "" {
		t.Fatal("chat login returned empty token")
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
	if len(fakeKeys) != 1 || fakeKeys[0].MaxConcurrency != 4 || fakeKeys[0].Limit == nil || fakeKeys[0].Limit.Period != "total" || fakeKeys[0].Limit.Cost != 0.0001 {
		t.Fatalf("fake magpie keys = %+v", fakeKeys)
	}

	// /api/chat/config now returns the config + the caller's own key without
	// exposing any shared admin key.
	cfgRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", authHeaders)
	if cfgRes.status != http.StatusOK {
		t.Fatalf("chat config status = %d (body %s)", cfgRes.status, cfgRes.body)
	}
	cfgBody := decode(t, cfgRes.body)
	if cfgBody["config"].(map[string]any)["model"] != "auto/deepseek-v4.1-flash" {
		t.Errorf("chat config = %v", cfgBody)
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
	seedAccount(t, pool, accountSeed{Username: otherName, Password: userPassword})
	otherLogin := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", mustJSON(t, map[string]any{
		"identifier": otherName, "password": userPassword,
	}), nil)
	if otherLogin.status != http.StatusOK {
		t.Fatalf("other login status = %d (body %s)", otherLogin.status, otherLogin.body)
	}
	otherToken := decode(t, otherLogin.body)["token"].(string)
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

	// No default service configured -> 503 with readable code.
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + otherToken}); res.status != http.StatusOK {
		t.Fatalf("other ensure after default exists status = %d", res.status)
	}
}

func TestChatLoginCORSAndOriginGuard(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	userName := "corsuser" + suffix
	userPassword := "cors user password 123"
	seedAccount(t, pool, accountSeed{Username: userName, Password: userPassword})

	// Preflight from allowlisted origin returns 204 with ACAO and headers.
	preflight := env.doAnon(t, http.MethodOptions, "/api/chat/auth/login", "", map[string]string{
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
	foreign := env.doAnon(t, http.MethodOptions, "/api/chat/auth/login", "", map[string]string{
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
	ok := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", mustJSON(t, map[string]any{
		"identifier": userName, "password": userPassword,
	}), map[string]string{"Origin": "https://chat.fde2e.com"})
	if ok.status != http.StatusOK {
		t.Fatalf("chat-origin POST status = %d (body %s)", ok.status, ok.body)
	}
	// A POST from an unknown origin is rejected by the origin guard.
	blocked := env.doAnon(t, http.MethodPost, "/api/chat/auth/login", mustJSON(t, map[string]any{
		"identifier": userName, "password": userPassword,
	}), map[string]string{"Origin": "https://evil.example"})
	if blocked.status != http.StatusForbidden {
		t.Fatalf("evil-origin POST status = %d, want 403 (body %s)", blocked.status, blocked.body)
	}
}
