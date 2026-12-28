package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

const chatTestSecretKey = "sk-chat-test-secret-0123456789"

func chatEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
	})
}

func resetChatConfig(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM settings WHERE key = 'chat.app_config'`); err != nil {
			t.Errorf("reset chat config: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func chatAdminLogin(t *testing.T, pool *pgxpool.Pool, env *testEnv, suffix string) (string, string) {
	t.Helper()
	password := "chat admin password 123"
	adminName := "chatadm" + suffix
	seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE username = $1`, adminName); err != nil {
		t.Fatalf("promote chat admin: %v", err)
	}
	loginOK(t, env, adminName, password)
	return adminName, password
}

// chatSeedService creates an enabled Magpie service through the admin API (the
// fake Magpie server provides the Web Key login) and returns its id plus base
// URL.
func chatSeedService(t *testing.T, adminEnv *testEnv, fake *fakeMagpieAdmin, slug string) (string, string) {
	t.Helper()
	baseURL := "http://127.0.0.1:" + strings.Split(fake.server.URL, ":")[2]
	id := magpieSeedService(t, adminEnv, adminEnv, slug, "默认实例 "+slug, baseURL, fake.webKey)
	return id, baseURL
}

func TestChatConfigAdminAndPublic(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	env := chatEnv(t, pool)
	suffix := randomSuffix(t)

	// Anonymous: admin endpoints require a session.
	if res := env.do(t, http.MethodGet, "/api/apps/chat/config", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous GET config status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPut, "/api/apps/chat/config", `{}`, nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous PUT config status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Non-admin: forbidden.
	userPassword := "chat user password 123"
	userName := "chatusr" + suffix
	seedAccount(t, pool, accountSeed{Username: userName, Password: userPassword})
	loginOK(t, env, userName, userPassword)
	if res := env.do(t, http.MethodGet, "/api/apps/chat/config", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin GET config status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/apps/chat/test", `{"apiKey":"x"}`, nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin test status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Admin login (fresh env so the cookie jar carries only the admin session).
	adminEnv := chatEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, serviceBaseURL := chatSeedService(t, adminEnv, fake, "fde2e")

	// Defaults before any save: no bound service id; resolved default service is
	// exposed as read-only derived baseUrl; showModelSelector defaults to true.
	got := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil)
	if got.status != http.StatusOK {
		t.Fatalf("admin GET defaults status = %d (body %s)", got.status, got.body)
	}
	defaults := decode(t, got.body)
	if defaults["enabled"] != false ||
		defaults["model"] != "auto/deepseek-v4.1-flash" ||
		defaults["showModelSelector"] != true ||
		defaults["magpieServiceId"] != serviceID ||
		defaults["baseUrl"] != serviceBaseURL {
		t.Errorf("default chat config = %v", defaults)
	}
	if _, has := defaults["apiKey"]; has {
		t.Errorf("chat config must not expose apiKey: %v", defaults)
	}
	if _, has := defaults["apiKeyConfigured"]; has {
		t.Errorf("chat config must not carry apiKeyConfigured: %v", defaults)
	}

	put := func(body map[string]any) httpResult {
		return adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, body), nil)
	}

	// PUT no longer accepts a custom baseUrl.
	if res := put(map[string]any{
		"enabled": false, "baseUrl": "https://gateway.example.com", "magpieServiceId": serviceID, "model": "m",
	}); res.status < 400 || res.status >= 500 {
		t.Errorf("custom baseUrl PUT status = %d, want 4xx", res.status)
	}
	// Missing, malformed and unknown magpieServiceId are 400 validation errors.
	if res := put(map[string]any{"enabled": false, "model": "m"}); res.status != http.StatusBadRequest {
		t.Errorf("missing magpieServiceId status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": "not-a-uuid", "model": "m"}); res.status != http.StatusBadRequest {
		t.Errorf("malformed magpieServiceId status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": "11111111-2222-3333-4444-555555555555", "model": "m"}); res.status != http.StatusBadRequest {
		t.Errorf("unknown magpieServiceId status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": serviceID, "model": "bad model!"}); res.status != http.StatusBadRequest {
		t.Errorf("invalid model status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": serviceID, "model": "m", "models": []string{"ok", "bad model"}}); res.status != http.StatusBadRequest {
		t.Errorf("invalid models status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": serviceID, "model": "m", "systemPrompt": strings.Repeat("长", 8001)}); res.status != http.StatusBadRequest {
		t.Errorf("oversize systemPrompt status = %d, want 400", res.status)
	}

	// Save enabled config bound to the Magpie service with model selector off.
	saved := put(map[string]any{
		"enabled":           true,
		"magpieServiceId":   serviceID,
		"showModelSelector": false,
		"model":             "auto/deepseek-v4.1-flash",
		"models":            []string{"auto/deepseek-v4.1-flash", "auto/deepseek-v4.1-flash", "other/model"},
		"systemPrompt":      "你是测试助手",
	})
	if saved.status != http.StatusOK {
		t.Fatalf("save chat config status = %d (body %s)", saved.status, saved.body)
	}
	savedBody := decode(t, saved.body)
	if savedBody["enabled"] != true || savedBody["baseUrl"] != serviceBaseURL ||
		savedBody["magpieServiceId"] != serviceID || savedBody["magpieServiceName"] == "" ||
		savedBody["showModelSelector"] != false || savedBody["updatedBy"] == "" {
		t.Errorf("saved config response = %v", savedBody)
	}
	if models, ok := savedBody["models"].([]any); !ok || len(models) != 2 {
		t.Errorf("saved models should be deduped to 2, got %v", savedBody["models"])
	}

	// At rest: no plaintext API key fields; stores magpieServiceId and
	// showModelSelector, never a raw baseUrl field.
	var stored string
	if err := pool.QueryRow(context.Background(),
		`SELECT value::text FROM settings WHERE key = 'chat.app_config'`).Scan(&stored); err != nil {
		t.Fatalf("read stored chat config: %v", err)
	}
	if strings.Contains(stored, "apiKey") {
		t.Fatal("stored settings value must not contain any API key field")
	}
	var storedFields map[string]any
	if err := json.Unmarshal([]byte(stored), &storedFields); err != nil {
		t.Fatalf("decode stored settings: %v", err)
	}
	if storedFields["magpieServiceId"] != serviceID || storedFields["showModelSelector"] != false {
		t.Errorf("stored config fields = %v", storedFields)
	}
	if _, has := storedFields["baseUrl"]; has {
		t.Errorf("stored config must not persist baseUrl: %v", storedFields)
	}

	// Audit meta records magpieServiceId/derived baseUrl/showModelSelector and
	// no key material.
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'app.chat.config.update' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read audit event: %v", err)
	}
	var auditFields map[string]any
	if err := json.Unmarshal([]byte(auditMeta), &auditFields); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	if auditFields["model"] != "auto/deepseek-v4.1-flash" ||
		auditFields["magpieServiceId"] != serviceID ||
		auditFields["baseUrl"] != serviceBaseURL ||
		auditFields["showModelSelector"] != false {
		t.Errorf("audit meta = %v", auditFields)
	}
	if strings.Contains(auditMeta, "apiKey") {
		t.Errorf("audit meta must not contain key fields: %s", auditMeta)
	}

	// Public config: allowed origin gets CORS, derived baseUrl and the selector
	// switch, but NEVER any API key.
	public := adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", map[string]string{
		"Origin": "https://chat.fde2e.com",
	})
	if public.status != http.StatusOK {
		t.Fatalf("public config status = %d (body %s)", public.status, public.body)
	}
	if gotOrigin := public.header.Get("Access-Control-Allow-Origin"); gotOrigin != "https://chat.fde2e.com" {
		t.Errorf("public config ACAO = %q, want https://chat.fde2e.com", gotOrigin)
	}
	if cache := public.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("public config Cache-Control = %q, want no-store", cache)
	}
	publicBody := decode(t, public.body)
	if publicBody["enabled"] != true || publicBody["model"] != "auto/deepseek-v4.1-flash" ||
		publicBody["baseUrl"] != serviceBaseURL || publicBody["showModelSelector"] != false ||
		publicBody["systemPrompt"] != "你是测试助手" {
		t.Errorf("public config body = %v", publicBody)
	}
	if _, has := publicBody["apiKey"]; has {
		t.Errorf("public config must not include apiKey: %v", publicBody)
	}

	// Disallowed origin: no CORS allow header.
	foreign := adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", map[string]string{
		"Origin": "https://evil.example",
	})
	if foreign.status != http.StatusOK {
		t.Fatalf("foreign public config status = %d", foreign.status)
	}
	if gotOrigin := foreign.header.Get("Access-Control-Allow-Origin"); gotOrigin != "" {
		t.Errorf("foreign origin ACAO = %q, want empty", gotOrigin)
	}

	// Preflight allowlisted origin.
	preflight := adminEnv.do(t, http.MethodOptions, "/api/chat/public-config", "", map[string]string{
		"Origin":                         "https://chat.fde2e.com",
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "accept",
	})
	if preflight.status != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", preflight.status)
	}
	if preflight.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" ||
		!strings.Contains(preflight.header.Get("Access-Control-Allow-Methods"), "GET") {
		t.Errorf("preflight headers = %v", preflight.header)
	}

	// Legacy stored JSON without showModelSelector still defaults to true, and
	// its stale baseUrl field is ignored in favor of the Magpie service.
	if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at)
VALUES ('chat.app_config', $1::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, `{
  "enabled": true,
  "baseUrl": "https://legacy.example.com",
  "model": "auto/deepseek-v4.1-flash",
  "models": []
}`); err != nil {
		t.Fatalf("seed legacy chat config: %v", err)
	}
	legacy := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil)
	if legacy.status != http.StatusOK {
		t.Fatalf("legacy GET status = %d (body %s)", legacy.status, legacy.body)
	}
	legacyBody := decode(t, legacy.body)
	if legacyBody["showModelSelector"] != true || legacyBody["baseUrl"] != serviceBaseURL {
		t.Errorf("legacy config = %v, want showModelSelector true and service-derived baseUrl", legacyBody)
	}

	// Disabling hides runtime config and public config returns only enabled:false.
	disabled := put(map[string]any{
		"enabled":         false,
		"magpieServiceId": serviceID,
		"model":           "auto/deepseek-v4.1-flash",
	})
	if disabled.status != http.StatusOK {
		t.Fatalf("disable status = %d (body %s)", disabled.status, disabled.body)
	}
	public = adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil)
	if public.status != http.StatusOK {
		t.Fatalf("disabled public config status = %d", public.status)
	}
	if decode(t, public.body)["enabled"] != false {
		t.Errorf("disabled public config body = %v", public.body)
	}
}

func TestChatConfigRejectsUnusableServiceAndFallsBack(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	adminEnv := chatEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, _ := chatSeedService(t, adminEnv, fake, "fde2e")
	otherBaseURL := "https://other-gateway.example.com"
	otherID := magpieSeedService(t, adminEnv, adminEnv, "other", "备用实例", otherBaseURL, fake.webKey)

	// Bind chat to the non-default service, then confirm both GET and public
	// config derive baseUrl from the configured service.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": otherID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("bind other service status = %d (body %s)", res.status, res.body)
	}
	got := decode(t, adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil).body)
	if got["magpieServiceId"] != otherID || got["baseUrl"] != otherBaseURL {
		t.Errorf("configured service not reflected: %v", got)
	}

	// Disabling or deleting a service bound to chat is refused with 409.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+otherID, `{"enabled":false}`, nil); res.status != http.StatusConflict {
		t.Errorf("disable chat-bound service status = %d, want 409 (body %s)", res.status, res.body)
	}
	if res := adminEnv.do(t, http.MethodDelete, "/api/apps/magpie/services/"+otherID, "", nil); res.status != http.StatusConflict {
		t.Errorf("delete chat-bound service status = %d, want 409 (body %s)", res.status, res.body)
	}
	// The default service is not bound in chat config, so disabling it is still
	// allowed at the service level.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+serviceID, `{"enabled":false}`, nil); res.status != http.StatusOK {
		t.Errorf("disable unbound default service status = %d (body %s)", res.status, res.body)
	}

	// When the bound service is deleted after chat was switched away, chat falls
	// back to the default enabled service.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": otherID, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusOK {
		t.Fatalf("re-bind other service status = %d (body %s)", res.status, res.body)
	}
	otherID2 := magpieSeedService(t, adminEnv, adminEnv, "other2", "备用实例 2", "https://other2-gateway.example.com", fake.webKey)
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/magpie/services/"+otherID2, `{"enabled":false}`, nil); res.status != http.StatusOK {
		t.Fatalf("disable unbound other2 status = %d (body %s)", res.status, res.body)
	}
	// A disabled service cannot be saved as the chat binding.
	if res := adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true, "magpieServiceId": otherID2, "model": "auto/deepseek-v4.1-flash",
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("save disabled service status = %d, want 400 (body %s)", res.status, res.body)
	}

	// No usable default either: an enabled chat runtime with a dangling binding
	// fails closed (public-config enabled:false) and admin GET reports no baseUrl.
	// Simulate a dangling binding (configured service row no longer exists) via a
	// direct DB edit since the delete API refuses bound services above.
	if _, err := pool.Exec(context.Background(),
		`UPDATE settings SET value = jsonb_set(value, '{magpieServiceId}', '"11111111-2222-3333-4444-555555555555"') WHERE key = 'chat.app_config'`); err != nil {
		t.Fatalf("rewrite dangling binding: %v", err)
	}
	// The default service is disabled above; a dangling binding has no enabled fallback.
	danglingPublic := adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil)
	if danglingPublic.status != http.StatusOK || decode(t, danglingPublic.body)["enabled"] != false {
		t.Errorf("dangling binding public config = %d %s", danglingPublic.status, danglingPublic.body)
	}
	danglingGet := decode(t, adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil).body)
	if danglingGet["baseUrl"] != "" || danglingGet["magpieServiceId"] != "11111111-2222-3333-4444-555555555555" {
		t.Errorf("dangling binding admin config = %v", danglingGet)
	}
}

func TestChatConfigProbeGateway(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	env := chatEnv(t, pool)
	suffix := randomSuffix(t)
	chatAdminLogin(t, pool, env, suffix)

	var lastAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		lastAuth = r.Header.Get("Authorization")
		if r.Header.Get("x-api-key") != chatTestSecretKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad key"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":[{"id":"auto/deepseek-v4.1-flash","display_name":"DeepSeek V4.1 Flash"},{"id":"openai/gpt-5"}]}`)
	}))
	defer upstream.Close()
	upstreamBase := "http://127.0.0.1:" + strings.Split(upstream.URL, ":")[2]

	// A Magpie service pointing at the fake gateway: chat probes the service's
	// derived baseUrl, not a caller-supplied URL.
	fake := newFakeMagpieAdmin(t)
	serviceID := magpieSeedService(t, env, env, "probe", "探针实例", upstreamBase, fake.webKey)

	// Custom baseUrl is no longer accepted on the test endpoint.
	if res := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"baseUrl": upstreamBase, "apiKey": chatTestSecretKey,
	}), nil); res.status < 400 || res.status >= 500 {
		t.Errorf("legacy baseUrl probe status = %d, want 4xx (body %s)", res.status, res.body)
	}
	// No key supplied → 400.
	if res := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"magpieServiceId": serviceID,
	}), nil); res.status != http.StatusBadRequest {
		t.Fatalf("probe without key status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Explicit service id + temporary key probes that service's /v1/models.
	res := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"magpieServiceId": serviceID,
		"apiKey":          chatTestSecretKey,
	}), nil)
	if res.status != http.StatusOK {
		t.Fatalf("probe status = %d (body %s)", res.status, res.body)
	}
	if lastAuth != "Bearer "+chatTestSecretKey {
		t.Errorf("probe Authorization = %q", lastAuth)
	}
	body := decode(t, res.body)
	if body["ok"] != true || body["count"] != float64(2) {
		t.Errorf("probe response = %v", body)
	}
	models, _ := body["models"].([]any)
	if len(models) != 2 {
		t.Fatalf("probe models = %v", body["models"])
	}
	first, _ := models[0].(map[string]any)
	if first["id"] != "auto/deepseek-v4.1-flash" || first["displayName"] != "DeepSeek V4.1 Flash" {
		t.Errorf("probe model[0] = %v", first)
	}
	second, _ := models[1].(map[string]any)
	if second["displayName"] != "openai/gpt-5" {
		t.Errorf("missing display name should fall back to id, got %v", second)
	}

	// Wrong key maps to a readable 502 upstream error.
	bad := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"magpieServiceId": serviceID,
		"apiKey":          "sk-wrong-key-000",
	}), nil)
	if bad.status != http.StatusBadGateway || !strings.Contains(string(bad.body), "E_APP_UNAVAILABLE") {
		t.Errorf("bad key probe = %d %s", bad.status, bad.body)
	}

	// Saved service is used when the request omits magpieServiceId.
	saved := env.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled":         true,
		"magpieServiceId": serviceID,
		"model":           "auto/deepseek-v4.1-flash",
	}), nil)
	if saved.status != http.StatusOK {
		t.Fatalf("save probe config status = %d (body %s)", saved.status, saved.body)
	}
	storedProbe := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"apiKey": chatTestSecretKey,
	}), nil)
	if storedProbe.status != http.StatusOK {
		t.Fatalf("stored probe status = %d (body %s)", storedProbe.status, storedProbe.body)
	}
	if decode(t, storedProbe.body)["count"] != float64(2) {
		t.Errorf("stored probe body = %s", storedProbe.body)
	}
	_ = db.Migrate
}
