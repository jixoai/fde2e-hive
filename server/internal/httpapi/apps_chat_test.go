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
	if res := put(map[string]any{"enabled": false, "magpieServiceId": serviceID, "model": "m", "models": []map[string]any{{"id": "ok"}, {"id": "bad model"}}}); res.status != http.StatusBadRequest {
		t.Errorf("invalid models status = %d, want 400", res.status)
	}
	if res := put(map[string]any{
		"enabled": false, "magpieServiceId": serviceID, "model": "m",
		"models": []map[string]any{{"id": "ok"}, {"id": "ok"}},
	}); res.status != http.StatusBadRequest {
		t.Errorf("duplicate model ids status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "magpieServiceId": serviceID, "model": "m", "systemPrompt": strings.Repeat("长", 8001)}); res.status != http.StatusBadRequest {
		t.Errorf("oversize systemPrompt status = %d, want 400", res.status)
	}

	// Save enabled config bound to the Magpie service with model selector off
	// and rich model metadata.
	saved := put(map[string]any{
		"enabled":           true,
		"magpieServiceId":   serviceID,
		"showModelSelector": false,
		"model":             "auto/deepseek-v4.1-flash",
		"models": []map[string]any{
			{"id": "auto/deepseek-v4.1-flash", "displayName": "DeepSeek V4.1 Flash", "thinkingEffort": "high", "maxContextTokens": 128000, "temperature": 0.2, "thinkingBudgetTokens": 4096},
			{"id": "other/model"},
		},
		"systemPrompt": "你是测试助手",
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
		t.Fatalf("saved models should hold 2 objects, got %v", savedBody["models"])
	}
	firstModel := savedBody["models"].([]any)[0].(map[string]any)
	if firstModel["id"] != "auto/deepseek-v4.1-flash" ||
		firstModel["displayName"] != "DeepSeek V4.1 Flash" ||
		firstModel["thinkingEffort"] != "high" ||
		firstModel["maxContextTokens"] != float64(128000) ||
		firstModel["temperature"] != float64(0.2) ||
		firstModel["thinkingBudgetTokens"] != float64(4096) {
		t.Errorf("saved model[0] = %v", firstModel)
	}
	secondModel := savedBody["models"].([]any)[1].(map[string]any)
	if secondModel["id"] != "other/model" || secondModel["displayName"] != "other/model" ||
		secondModel["thinkingEffort"] != nil || secondModel["maxContextTokens"] != nil ||
		secondModel["temperature"] != nil || secondModel["thinkingBudgetTokens"] != nil {
		t.Errorf("saved model[1] should fill displayName=id and null metadata: %v", secondModel)
	}
	if got, ok := secondModel["thinkingEffort"]; !ok || got != nil {
		t.Errorf("thinkingEffort key must always be present as null, got %v", secondModel)
	}
	if got, ok := secondModel["maxContextTokens"]; !ok || got != nil {
		t.Errorf("maxContextTokens key must always be present as null, got %v", secondModel)
	}
	if got, ok := secondModel["temperature"]; !ok || got != nil {
		t.Errorf("temperature key must always be present as null, got %v", secondModel)
	}
	if got, ok := secondModel["thinkingBudgetTokens"]; !ok || got != nil {
		t.Errorf("thinkingBudgetTokens key must always be present as null, got %v", secondModel)
	}
	if overrides, ok := savedBody["groupOverrides"].(map[string]any); !ok || len(overrides) != 0 {
		t.Errorf("saved groupOverrides should be empty object, got %v", savedBody["groupOverrides"])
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
		auditFields["showModelSelector"] != false ||
		auditFields["modelsCount"] != float64(2) {
		t.Errorf("audit meta = %v", auditFields)
	}
	if overrides, ok := auditFields["groupOverrides"].([]any); !ok || len(overrides) != 0 {
		t.Errorf("audit meta groupOverrides = %v, want []", auditFields["groupOverrides"])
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
		publicBody["systemPrompt"] != "你是测试助手" || publicBody["groupKey"] != "normal" {
		t.Errorf("public config body = %v", publicBody)
	}
	publicModels, ok := publicBody["models"].([]any)
	if !ok || len(publicModels) != 2 {
		t.Errorf("public config models = %v, want 2 objects", publicBody["models"])
	} else {
		publicFirst := publicModels[0].(map[string]any)
		if publicFirst["temperature"] != float64(0.2) || publicFirst["thinkingBudgetTokens"] != float64(4096) {
			t.Errorf("public config model[0] must carry temperature/thinkingBudgetTokens: %v", publicFirst)
		}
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

	// Preflight allowlisted origin: the public-config contract promises exactly
	// GET, OPTIONS (the generic /api/chat/ CORS middleware would answer POST).
	preflight := adminEnv.do(t, http.MethodOptions, "/api/chat/public-config", "", map[string]string{
		"Origin":                         "https://chat.fde2e.com",
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "accept",
	})
	if preflight.status != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", preflight.status)
	}
	if preflight.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("preflight ACAO = %q", preflight.header.Get("Access-Control-Allow-Origin"))
	}
	if methods := preflight.header.Get("Access-Control-Allow-Methods"); methods != "GET, OPTIONS" {
		t.Errorf("preflight allow methods = %q, want %q", methods, "GET, OPTIONS")
	}
	if headers := preflight.header.Get("Access-Control-Allow-Headers"); headers != "Accept, Content-Type" {
		t.Errorf("preflight allow headers = %q, want %q", headers, "Accept, Content-Type")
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
	// Enabled public config with an empty normal models list must serialize
	// "models": [] (an empty array, never null or omitted).
	legacyPublic := adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil)
	if legacyPublic.status != http.StatusOK {
		t.Fatalf("legacy public config status = %d (body %s)", legacyPublic.status, legacyPublic.body)
	}
	legacyPublicBody := decode(t, legacyPublic.body)
	legacyPublicModels, isArray := legacyPublicBody["models"].([]any)
	if !isArray || len(legacyPublicModels) != 0 {
		t.Errorf("public config empty normal models = %#v, want []", legacyPublicBody["models"])
	}
	if legacyPublicBody["model"] != "auto/deepseek-v4.1-flash" || legacyPublicBody["groupKey"] != "normal" {
		t.Errorf("public config with empty models = %v", legacyPublicBody)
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

// TestChatConfigLegacyModelListUpgrade verifies the single compatibility step
// kept for stored data: a legacy models array of plain id strings is upgraded
// to model config objects with displayName=id and null metadata on read, and
// missing showModelSelector/groupOverrides default correctly.
func TestChatConfigLegacyModelListUpgrade(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	adminEnv := chatEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, _ := chatSeedService(t, adminEnv, fake, "fde2e")

	if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at)
VALUES ('chat.app_config', $1::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, `{
  "enabled": true,
  "magpieServiceId": "`+serviceID+`",
  "model": "auto/deepseek-v4.1-flash",
  "models": ["auto/deepseek-v4.1-flash", "other/model"]
}`); err != nil {
		t.Fatalf("seed legacy chat config: %v", err)
	}
	legacy := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil)
	if legacy.status != http.StatusOK {
		t.Fatalf("legacy GET status = %d (body %s)", legacy.status, legacy.body)
	}
	legacyBody := decode(t, legacy.body)
	if legacyBody["showModelSelector"] != true {
		t.Errorf("legacy config showModelSelector = %v, want true", legacyBody["showModelSelector"])
	}
	if overrides, ok := legacyBody["groupOverrides"].(map[string]any); !ok || len(overrides) != 0 {
		t.Errorf("legacy config groupOverrides = %v, want {}", legacyBody["groupOverrides"])
	}
	models, ok := legacyBody["models"].([]any)
	if !ok || len(models) != 2 {
		t.Fatalf("legacy models = %v, want 2 upgraded objects", legacyBody["models"])
	}
	upgraded := models[0].(map[string]any)
	if upgraded["id"] != "auto/deepseek-v4.1-flash" || upgraded["displayName"] != "auto/deepseek-v4.1-flash" ||
		upgraded["thinkingEffort"] != nil || upgraded["maxContextTokens"] != nil ||
		upgraded["temperature"] != nil || upgraded["thinkingBudgetTokens"] != nil {
		t.Errorf("upgraded model[0] = %v", upgraded)
	}

	// Public config also reflects the upgraded list (normal group).
	public := decode(t, adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil).body)
	publicModels, _ := public["models"].([]any)
	if public["groupKey"] != "normal" || len(publicModels) != 2 {
		t.Errorf("public config after legacy upgrade = %v", public)
	}

	// A legacy id string longer than the 64-rune displayName bound is a corrupt
	// stored document, not an upgradeable list.
	longID := strings.Repeat("a", 70)
	if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at)
VALUES ('chat.app_config', $1::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, `{
  "enabled": true,
  "magpieServiceId": "`+serviceID+`",
  "model": "auto/deepseek-v4.1-flash",
  "models": ["`+longID+`"]
}`); err != nil {
		t.Fatalf("seed legacy long id config: %v", err)
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil); res.status != http.StatusInternalServerError {
		t.Errorf("legacy id beyond displayName bound status = %d, want 500 (body %s)", res.status, res.body)
	}

	// Corrupt stored temperature / thinkingBudgetTokens are rejected as corrupt
	// documents rather than silently forwarded to clients.
	for name, modelsJSON := range map[string]string{
		"temperature out of range": `[{"id":"m/a","temperature":1.5}]`,
		"thinkingBudget too small": `[{"id":"m/a","thinkingBudgetTokens":512}]`,
		"thinkingBudget too large": `[{"id":"m/a","thinkingBudgetTokens":1000001}]`,
	} {
		if _, err := pool.Exec(context.Background(), `
INSERT INTO settings (key, value, updated_at)
VALUES ('chat.app_config', $1::jsonb, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, `{
  "enabled": true,
  "magpieServiceId": "`+serviceID+`",
  "model": "m/a",
  "models": `+modelsJSON+`
}`); err != nil {
			t.Fatalf("seed corrupt config (%s): %v", name, err)
		}
		if res := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil); res.status != http.StatusInternalServerError {
			t.Errorf("corrupt %s status = %d, want 500 (body %s)", name, res.status, res.body)
		}
	}
}

// TestChatConfigGroupInheritance covers the normal <- vip <- svip resolution
// chain through PUT -> GET -> public config and /api/chat/config per user group.
func TestChatConfigGroupInheritance(t *testing.T) {
	pool := requireDatabase(t)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	suffix := randomSuffix(t)
	env := magpieEnv(t, pool)
	adminEnv := chatEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	serviceID, serviceBaseURL := chatSeedService(t, adminEnv, fake, "fde2e")

	put := func(body map[string]any) httpResult {
		return adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, body), nil)
	}

	modelsOf := func(object map[string]any) []map[string]any {
		raw, _ := object["models"].([]any)
		out := make([]map[string]any, 0, len(raw))
		for _, item := range raw {
			out = append(out, item.(map[string]any))
		}
		return out
	}
	idsOf := func(items []map[string]any) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item["id"].(string))
		}
		return out
	}
	groupOverride := func(object map[string]any, key string) map[string]any {
		overrides, _ := object["groupOverrides"].(map[string]any)
		value, _ := overrides[key].(map[string]any)
		return value
	}

	// --- validation: models / groupOverrides field-located 400s -------------
	validBase := map[string]any{
		"enabled":         true,
		"magpieServiceId": serviceID,
		"model":           "m/a",
		"models": []map[string]any{
			{"id": "m/a", "displayName": "Model A", "thinkingEffort": "low", "maxContextTokens": 1000},
			{"id": "m/b", "displayName": "Model B", "thinkingEffort": "medium"},
		},
	}
	withBase := func(patch map[string]any) map[string]any {
		body := map[string]any{}
		for k, v := range validBase {
			body[k] = v
		}
		for k, v := range patch {
			body[k] = v
		}
		return body
	}
	expectValidation := func(name string, body map[string]any, location string) {
		t.Helper()
		res := put(body)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (body %s)", name, res.status, res.body)
			return
		}
		if !strings.Contains(string(res.body), `"code":"E_VALIDATION"`) {
			t.Errorf("%s code = %s, want E_VALIDATION", name, res.body)
		}
		if location != "" && !strings.Contains(string(res.body), `"location":"`+location+`"`) {
			t.Errorf("%s location = %s, want %s", name, res.body, location)
		}
	}

	// top-level model must be one of the non-empty models list
	expectValidation("top model outside models", withBase(map[string]any{"model": "m/missing"}), "body.model")
	// invalid model ids / metadata
	expectValidation("invalid model id", withBase(map[string]any{"models": []map[string]any{{"id": "bad model!"}}}), "body.models[0].id")
	expectValidation("duplicate model ids", withBase(map[string]any{"model": "m/a", "models": []map[string]any{{"id": "m/a"}, {"id": "m/a"}}}), "body.models[1].id")
	expectValidation("empty displayName", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "displayName": "   "}}}), "body.models[0].displayName")
	expectValidation("displayName too long", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "displayName": strings.Repeat("名", 65)}}}), "body.models[0].displayName")
	expectValidation("displayName control char", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "displayName": "a\u0007b"}}}), "body.models[0].displayName")
	// Default displayName (= id) must obey the same 64-char bound: an 80-char
	// valid id without displayName cannot bypass it.
	longID := "m/" + strings.Repeat("a", 70)
	expectValidation("default displayName (id) too long", withBase(map[string]any{"model": longID, "models": []map[string]any{{"id": longID}}}), "body.models[0].displayName")
	expectValidation("thinkingEffort out of range", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingEffort": "ultra"}}}), "body.models[0].thinkingEffort")
	expectValidation("maxContextTokens negative", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "maxContextTokens": -1}}}), "body.models[0].maxContextTokens")
	expectValidation("maxContextTokens too large", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "maxContextTokens": 10000001}}}), "body.models[0].maxContextTokens")
	expectValidation("temperature negative", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "temperature": -0.1}}}), "body.models[0].temperature")
	expectValidation("temperature above one", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "temperature": 1.1}}}), "body.models[0].temperature")
	expectValidation("thinkingBudgetTokens below minimum", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingBudgetTokens": 512}}}), "body.models[0].thinkingBudgetTokens")
	expectValidation("thinkingBudgetTokens above maximum", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingBudgetTokens": 1000001}}}), "body.models[0].thinkingBudgetTokens")
	expectValidation("override temperature invalid", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "append", "models": []map[string]any{{"id": "v/a", "temperature": 2}}}}}), "body.groupOverrides.vip.models[0].temperature")
	expectValidation("override thinkingBudgetTokens invalid", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "append", "models": []map[string]any{{"id": "v/a", "thinkingBudgetTokens": 1023}}}}}), "body.groupOverrides.vip.models[0].thinkingBudgetTokens")
	// P2-1: 非法类型（小数/字符串/布尔）同样 400 E_VALIDATION 且带字段 location（不返回 422）
	expectValidation("thinkingBudgetTokens non-integer float", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingBudgetTokens": 1024.5}}}), "body.models[0].thinkingBudgetTokens")
	expectValidation("thinkingBudgetTokens string", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingBudgetTokens": "1024"}}}), "body.models[0].thinkingBudgetTokens")
	expectValidation("thinkingBudgetTokens bool", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "thinkingBudgetTokens": true}}}), "body.models[0].thinkingBudgetTokens")
	expectValidation("temperature string", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "temperature": "0.5"}}}), "body.models[0].temperature")
	expectValidation("temperature bool", withBase(map[string]any{"models": []map[string]any{{"id": "m/a", "temperature": true}}}), "body.models[0].temperature")
	expectValidation("override thinkingBudgetTokens float", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "append", "models": []map[string]any{{"id": "v/a", "thinkingBudgetTokens": 1024.5}}}}}), "body.groupOverrides.vip.models[0].thinkingBudgetTokens")
	// groupOverrides
	expectValidation("unknown group key", withBase(map[string]any{"groupOverrides": map[string]any{"gold": map[string]any{"mode": "inherit"}}}), "body.groupOverrides.gold")
	expectValidation("invalid mode", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "merge"}}}), "body.groupOverrides.vip.mode")
	expectValidation("overwrite empty models", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "overwrite", "models": []map[string]any{}}}}), "body.groupOverrides.vip.models")
	expectValidation("invalid override model", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "append", "model": "m/missing"}}}), "body.groupOverrides.vip.model")
	expectValidation("invalid override model id", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "append", "models": []map[string]any{{"id": "bad model!"}}}}}), "body.groupOverrides.vip.models[0].id")
	expectValidation("override displayName control", withBase(map[string]any{"groupOverrides": map[string]any{"svip": map[string]any{"mode": "overwrite", "models": []map[string]any{{"id": "s/a", "displayName": "a\nb"}}}}}), "body.groupOverrides.svip.models[0].displayName")
	// overwrite inherits current default model unless it is inside the overwritten list
	expectValidation("overwrite inherits invalid model", withBase(map[string]any{"groupOverrides": map[string]any{"vip": map[string]any{"mode": "overwrite", "models": []map[string]any{{"id": "v/a"}}}}}), "body.groupOverrides.vip.model")
	// append inherits current default model too: when no group model is given,
	// the inherited default must still be inside the merged list once append
	// makes that list non-empty (base model is outside the appended models).
	expectValidation("append inherits model outside merged list", withBase(map[string]any{
		"model":  "auto/deepseek-v4.1-flash",
		"models": []map[string]any{},
		"groupOverrides": map[string]any{
			"vip": map[string]any{"mode": "append", "models": []map[string]any{{"id": "v/x"}}},
		},
	}), "body.groupOverrides.vip.model")
	// append over 200 models is rejected on the merged result.
	manyModels := make([]map[string]any, 0, 200)
	for i := 0; i < 200; i++ {
		manyModels = append(manyModels, map[string]any{"id": fmt.Sprintf("m/%d", i)})
	}
	expectValidation("append exceeds 200 models", withBase(map[string]any{
		"model":  "m/0",
		"models": manyModels,
		"groupOverrides": map[string]any{
			"vip": map[string]any{
				"mode":   "append",
				"models": []map[string]any{{"id": "extra/1"}, {"id": "extra/2"}},
			},
		},
	}), "body.groupOverrides.vip.models")
	// svip overwrite without an explicit model inherits vip's resolved default
	// model, which must then exist in svip's own overwrite list.
	expectValidation("svip overwrite inherits vip model", withBase(map[string]any{"groupOverrides": map[string]any{
		"vip":  map[string]any{"mode": "overwrite", "model": "v/a", "models": []map[string]any{{"id": "v/a"}}},
		"svip": map[string]any{"mode": "overwrite", "models": []map[string]any{{"id": "s/x"}}},
	}}), "body.groupOverrides.svip.model")

	// --- maxContextTokens 0 is stored as null --------------------------------
	zeroMax := put(withBase(map[string]any{
		"models": []map[string]any{
			{"id": "m/a", "displayName": "Model A", "thinkingEffort": "low", "maxContextTokens": 0, "thinkingBudgetTokens": 0},
		},
	}))
	if zeroMax.status != http.StatusOK {
		t.Fatalf("zero maxContextTokens status = %d (body %s)", zeroMax.status, zeroMax.body)
	}
	zeroSaved := decode(t, zeroMax.body)
	if m := modelsOf(zeroSaved)[0]; m["maxContextTokens"] != nil || m["thinkingBudgetTokens"] != nil || m["temperature"] != nil {
		t.Errorf("maxContextTokens/thinkingBudgetTokens 0 should be stored as null, got %v", m)
	}
	// temperature 0 is an explicit valid value and must round-trip as 0.
	zeroTemp := put(withBase(map[string]any{
		"models": []map[string]any{
			{"id": "m/a", "displayName": "Model A", "temperature": 0},
		},
	}))
	if zeroTemp.status != http.StatusOK {
		t.Fatalf("zero temperature status = %d (body %s)", zeroTemp.status, zeroTemp.body)
	}
	if m := modelsOf(decode(t, zeroTemp.body))[0]; m["temperature"] != float64(0) {
		t.Errorf("temperature 0 should round-trip as 0, got %v", m["temperature"])
	}

	// --- full chain: normal base, vip append upsert, svip inherit vip --------
	full := put(withBase(map[string]any{
		"showModelSelector": true,
		"systemPrompt":      "分组提示",
		"groupOverrides": map[string]any{
			"vip": map[string]any{
				"mode":  "append",
				"model": "vip/extra",
				"models": []map[string]any{
					// replace m/b wholesale with richer metadata
					{"id": "m/b", "displayName": "Model B VIP", "thinkingEffort": "max", "maxContextTokens": 9999, "temperature": 0.7, "thinkingBudgetTokens": 8192},
					// new id appended at the end
					{"id": "vip/extra", "displayName": "VIP Extra", "thinkingEffort": "high"},
				},
			},
			"svip": map[string]any{"mode": "inherit"},
		},
	}))
	if full.status != http.StatusOK {
		t.Fatalf("save group overrides status = %d (body %s)", full.status, full.body)
	}
	fullBody := decode(t, full.body)
	vipOverride := groupOverride(fullBody, "vip")
	if vipOverride["mode"] != "append" || vipOverride["model"] != "vip/extra" {
		t.Errorf("vip override = %v", vipOverride)
	}
	svipOverride := groupOverride(fullBody, "svip")
	if svipOverride["mode"] != "inherit" || svipOverride["model"] != nil {
		t.Errorf("svip override = %v", svipOverride)
	}
	if svipModels, ok := svipOverride["models"].([]any); !ok || len(svipModels) != 0 {
		t.Errorf("svip inherit models = %v, want []", svipOverride["models"])
	}

	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'app.chat.config.update' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read audit event: %v", err)
	}
	var auditFields map[string]any
	if err := json.Unmarshal([]byte(auditMeta), &auditFields); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	if keys, ok := auditFields["groupOverrides"].([]any); !ok || len(keys) != 2 || keys[0] != "svip" || keys[1] != "vip" {
		t.Errorf("audit groupOverrides = %v, want [svip vip]", auditFields["groupOverrides"])
	}
	if auditFields["modelsCount"] != float64(2) {
		t.Errorf("audit modelsCount = %v, want 2", auditFields["modelsCount"])
	}

	// Public config is the normal group: base models + groupKey normal.
	public := decode(t, adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil).body)
	if public["groupKey"] != "normal" || public["model"] != "m/a" {
		t.Errorf("public config = %v", public)
	}
	if ids := idsOf(modelsOf(public)); strings.Join(ids, ",") != "m/a,m/b" {
		t.Errorf("public normal ids = %v", ids)
	}

	// Logged-in users: no binding -> normal; vip binding -> append result;
	// svip binding -> inherits vip's resolved result (chain).
	userPassword := "chat group password 123"
	loginToken := func(name string) string {
		t.Helper()
		accountID := seedAccount(t, pool, accountSeed{Username: name, Password: userPassword})
		return chatLoginForAccount(t, env, accountID)
	}
	normalToken := loginToken("chatnorm" + suffix)
	normalRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", map[string]string{"Authorization": "Bearer " + normalToken})
	if normalRes.status != http.StatusOK {
		t.Fatalf("normal runtime config status = %d (body %s)", normalRes.status, normalRes.body)
	}
	normalBody := decode(t, normalRes.body)
	normalCfg := normalBody["config"].(map[string]any)
	if normalCfg["groupKey"] != "normal" || normalCfg["model"] != "m/a" ||
		normalCfg["baseUrl"] != serviceBaseURL || normalCfg["systemPrompt"] != "分组提示" {
		t.Errorf("normal runtime config = %v", normalCfg)
	}
	normalKey := normalBody["key"].(map[string]any)
	if normalKey["groupKey"] != "normal" {
		t.Errorf("unbound key groupKey = %v, want normal", normalKey["groupKey"])
	}
	if ids := idsOf(modelsOf(normalCfg)); strings.Join(ids, ",") != "m/a,m/b" {
		t.Errorf("normal runtime model ids = %v", ids)
	}

	vipToken := loginToken("chatvip" + suffix)
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + vipToken}); res.status != http.StatusOK {
		t.Fatalf("vip ensure status = %d (body %s)", res.status, res.body)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys k SET group_key = 'vip' FROM accounts a WHERE a.id = k.account_id AND a.username = $1`,
		"chatvip"+suffix); err != nil {
		t.Fatalf("set vip group: %v", err)
	}
	vipRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", map[string]string{"Authorization": "Bearer " + vipToken})
	if vipRes.status != http.StatusOK {
		t.Fatalf("vip runtime config status = %d (body %s)", vipRes.status, vipRes.body)
	}
	vipBody := decode(t, vipRes.body)
	vipCfg := vipBody["config"].(map[string]any)
	if vipCfg["groupKey"] != "vip" || vipCfg["model"] != "vip/extra" {
		t.Errorf("vip runtime config = %v", vipCfg)
	}
	vipModels := modelsOf(vipCfg)
	if ids := idsOf(vipModels); strings.Join(ids, ",") != "m/a,m/b,vip/extra" {
		t.Errorf("vip runtime model ids = %v, want m/a,m/b,vip/extra (upsert keeps position, appends new)", ids)
	}
	if vipModels[1]["displayName"] != "Model B VIP" || vipModels[1]["thinkingEffort"] != "max" || vipModels[1]["maxContextTokens"] != float64(9999) ||
		vipModels[1]["temperature"] != float64(0.7) || vipModels[1]["thinkingBudgetTokens"] != float64(8192) {
		t.Errorf("vip replaced m/b entry = %v", vipModels[1])
	}
	if vipBody["key"].(map[string]any)["groupKey"] != "vip" {
		t.Errorf("vip key groupKey = %v", vipBody["key"])
	}

	svipToken := loginToken("chatsvip" + suffix)
	if res := env.doAnon(t, http.MethodPost, "/api/chat/key/ensure", `{}`, map[string]string{"Authorization": "Bearer " + svipToken}); res.status != http.StatusOK {
		t.Fatalf("svip ensure status = %d (body %s)", res.status, res.body)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE magpie_user_keys k SET group_key = 'svip' FROM accounts a WHERE a.id = k.account_id AND a.username = $1`,
		"chatsvip"+suffix); err != nil {
		t.Fatalf("set svip group: %v", err)
	}
	svipRes := env.doAnon(t, http.MethodGet, "/api/chat/config", "", map[string]string{"Authorization": "Bearer " + svipToken})
	if svipRes.status != http.StatusOK {
		t.Fatalf("svip runtime config status = %d (body %s)", svipRes.status, svipRes.body)
	}
	svipBody := decode(t, svipRes.body)
	svipCfg := svipBody["config"].(map[string]any)
	if svipCfg["groupKey"] != "svip" || svipCfg["model"] != "vip/extra" {
		t.Errorf("svip runtime config (inherit vip) = %v", svipCfg)
	}
	if ids := idsOf(modelsOf(svipCfg)); strings.Join(ids, ",") != "m/a,m/b,vip/extra" {
		t.Errorf("svip runtime model ids = %v, want vip chain result", ids)
	}

	// --- vip overwrite then svip append: svip is based on vip's result --------
	overwrite := put(withBase(map[string]any{
		"groupOverrides": map[string]any{
			"vip": map[string]any{
				"mode":   "overwrite",
				"model":  "v/only",
				"models": []map[string]any{{"id": "v/only", "displayName": "VIP Only"}},
			},
			"svip": map[string]any{
				"mode": "append",
				"models": []map[string]any{
					{"id": "s/plus", "displayName": "SVIP Plus", "thinkingEffort": "xhigh", "maxContextTokens": 4096, "temperature": 0.5, "thinkingBudgetTokens": 2048},
				},
			},
		},
	}))
	if overwrite.status != http.StatusOK {
		t.Fatalf("save overwrite chain status = %d (body %s)", overwrite.status, overwrite.body)
	}
	vipAfter := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/config", "", map[string]string{"Authorization": "Bearer " + vipToken}).body)
	vipAfterCfg := vipAfter["config"].(map[string]any)
	if vipAfterCfg["model"] != "v/only" || strings.Join(idsOf(modelsOf(vipAfterCfg)), ",") != "v/only" {
		t.Errorf("vip overwrite result = %v", vipAfterCfg)
	}
	svipAfter := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/config", "", map[string]string{"Authorization": "Bearer " + svipToken}).body)
	svipAfterCfg := svipAfter["config"].(map[string]any)
	if svipAfterCfg["model"] != "v/only" || strings.Join(idsOf(modelsOf(svipAfterCfg)), ",") != "v/only,s/plus" {
		t.Errorf("svip append over vip overwrite = %v", svipAfterCfg)
	}
	if models := modelsOf(svipAfterCfg); models[1]["thinkingEffort"] != "xhigh" || models[1]["maxContextTokens"] != float64(4096) ||
		models[1]["temperature"] != float64(0.5) || models[1]["thinkingBudgetTokens"] != float64(2048) {
		t.Errorf("svip appended entry = %v", models[1])
	}

	// normal public config is unaffected by group overrides (no vip models).
	publicAgain := decode(t, adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil).body)
	if ids := idsOf(modelsOf(publicAgain)); strings.Join(ids, ",") != "m/a,m/b" {
		t.Errorf("public normal models after overrides = %v", ids)
	}

	// inherit ignores any model/models payload, even malformed values.
	inheritIgnore := put(withBase(map[string]any{
		"groupOverrides": map[string]any{
			"vip": map[string]any{
				"mode":   "inherit",
				"model":  "bad model!",
				"models": []map[string]any{{"id": "bad model!"}},
			},
		},
	}))
	if inheritIgnore.status != http.StatusOK {
		t.Fatalf("inherit with ignored payload status = %d (body %s)", inheritIgnore.status, inheritIgnore.body)
	}
	inheritSaved := groupOverride(decode(t, inheritIgnore.body), "vip")
	if inheritSaved["mode"] != "inherit" || inheritSaved["model"] != nil {
		t.Errorf("inherit override = %v, want mode inherit and model nil", inheritSaved)
	}
	if models := inheritSaved["models"].([]any); len(models) != 0 {
		t.Errorf("inherit override models = %v, want empty", models)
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
