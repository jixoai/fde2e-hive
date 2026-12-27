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

func TestChatConfigAdminAndPublic(t *testing.T) {
	pool := requireDatabase(t)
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

	got := adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil)
	if got.status != http.StatusOK {
		t.Fatalf("admin GET defaults status = %d (body %s)", got.status, got.body)
	}
	defaults := decode(t, got.body)
	if defaults["enabled"] != false || defaults["apiKeyConfigured"] != false ||
		defaults["baseUrl"] != "https://fde2e.aiweb.xin" || defaults["model"] != "auto/deepseek-v4.1-flash" {
		t.Errorf("default chat config = %v", defaults)
	}

	put := func(body map[string]any) httpResult {
		return adminEnv.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, body), nil)
	}

	// Validation failures.
	if res := put(map[string]any{"enabled": false, "baseUrl": "http://gateway.example.com", "model": "m"}); res.status != http.StatusBadRequest {
		t.Errorf("non-loopback http baseUrl status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": true, "baseUrl": "https://fde2e.aiweb.xin", "model": "m"}); res.status != http.StatusBadRequest {
		t.Errorf("enable without apiKey status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "baseUrl": "https://fde2e.aiweb.xin", "model": "bad model!"}); res.status != http.StatusBadRequest {
		t.Errorf("invalid model status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "baseUrl": "https://fde2e.aiweb.xin", "model": "m", "models": []string{"ok", "bad model"}}); res.status != http.StatusBadRequest {
		t.Errorf("invalid models status = %d, want 400", res.status)
	}
	if res := put(map[string]any{"enabled": false, "baseUrl": "https://fde2e.aiweb.xin", "model": "m", "systemPrompt": strings.Repeat("长", 8001)}); res.status != http.StatusBadRequest {
		t.Errorf("oversize systemPrompt status = %d, want 400", res.status)
	}

	// Save enabled config with a key.
	saved := put(map[string]any{
		"enabled":      true,
		"baseUrl":      "https://fde2e.aiweb.xin/",
		"apiKey":       chatTestSecretKey,
		"model":        "auto/deepseek-v4.1-flash",
		"models":       []string{"auto/deepseek-v4.1-flash", "auto/deepseek-v4.1-flash", "other/model"},
		"systemPrompt": "你是测试助手",
	})
	if saved.status != http.StatusOK {
		t.Fatalf("save chat config status = %d (body %s)", saved.status, saved.body)
	}
	if strings.Contains(string(saved.body), chatTestSecretKey) {
		t.Fatal("PUT response leaked the plaintext API key")
	}
	savedBody := decode(t, saved.body)
	if savedBody["apiKeyConfigured"] != true || savedBody["apiKeyMask"] != "••••••••" ||
		savedBody["baseUrl"] != "https://fde2e.aiweb.xin" || savedBody["updatedBy"] == "" {
		t.Errorf("saved config response = %v", savedBody)
	}
	if models, ok := savedBody["models"].([]any); !ok || len(models) != 2 {
		t.Errorf("saved models should be deduped to 2, got %v", savedBody["models"])
	}

	// GET stays masked and never leaks the key.
	got = adminEnv.do(t, http.MethodGet, "/api/apps/chat/config", "", nil)
	if strings.Contains(string(got.body), chatTestSecretKey) {
		t.Fatal("GET config leaked the plaintext API key")
	}
	if decode(t, got.body)["apiKeyMask"] != "••••••••" {
		t.Errorf("GET config mask = %v", decode(t, got.body)["apiKeyMask"])
	}

	// At rest: sealed, not plaintext.
	var stored string
	if err := pool.QueryRow(context.Background(),
		`SELECT value::text FROM settings WHERE key = 'chat.app_config'`).Scan(&stored); err != nil {
		t.Fatalf("read stored chat config: %v", err)
	}
	if strings.Contains(stored, chatTestSecretKey) {
		t.Fatal("stored settings value contains the plaintext API key")
	}
	if !strings.Contains(stored, "apiKeySealed") {
		t.Fatalf("stored settings value missing apiKeySealed: %s", stored)
	}

	// Audit meta is redacted.
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'app.chat.config.update' ORDER BY id DESC LIMIT 1`).Scan(&auditMeta); err != nil {
		t.Fatalf("read audit event: %v", err)
	}
	if strings.Contains(auditMeta, chatTestSecretKey) {
		t.Fatal("audit meta contains the plaintext API key")
	}
	var auditFields map[string]any
	if err := json.Unmarshal([]byte(auditMeta), &auditFields); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	if auditFields["apiKeyChanged"] != true || auditFields["model"] != "auto/deepseek-v4.1-flash" {
		t.Errorf("audit meta = %v", auditFields)
	}

	// Public config: allowed origin gets CORS + plaintext key for the browser.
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
	if publicBody["enabled"] != true || publicBody["apiKey"] != chatTestSecretKey ||
		publicBody["model"] != "auto/deepseek-v4.1-flash" || publicBody["systemPrompt"] != "你是测试助手" {
		t.Errorf("public config body = %v", publicBody)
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

	// Clearing the key disables public delivery.
	cleared := put(map[string]any{
		"enabled":     false,
		"baseUrl":     "https://fde2e.aiweb.xin",
		"clearApiKey": true,
		"model":       "auto/deepseek-v4.1-flash",
	})
	if cleared.status != http.StatusOK {
		t.Fatalf("clear key status = %d (body %s)", cleared.status, cleared.body)
	}
	if decode(t, cleared.body)["apiKeyConfigured"] != false {
		t.Errorf("cleared config still reports configured key: %s", cleared.body)
	}
	public = adminEnv.do(t, http.MethodGet, "/api/chat/public-config", "", nil)
	if public.status != http.StatusOK {
		t.Fatalf("disabled public config status = %d", public.status)
	}
	disabledBody := decode(t, public.body)
	if disabledBody["enabled"] != false || strings.Contains(string(public.body), chatTestSecretKey) {
		t.Errorf("disabled public config body = %v", disabledBody)
	}

	// Enabling with clearApiKey in the same request is rejected.
	if res := put(map[string]any{
		"enabled":     true,
		"baseUrl":     "https://fde2e.aiweb.xin",
		"apiKey":      "sk-new-key-123456",
		"clearApiKey": true,
		"model":       "auto/deepseek-v4.1-flash",
	}); res.status != http.StatusBadRequest {
		t.Errorf("apiKey+clearApiKey status = %d, want 400", res.status)
	}
}

func TestChatConfigProbeGateway(t *testing.T) {
	pool := requireDatabase(t)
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

	// No key anywhere → 400.
	if res := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"baseUrl": upstream.URL,
	}), nil); res.status != http.StatusBadRequest {
		t.Fatalf("probe without key status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Explicit key against the fake gateway.
	res := env.do(t, http.MethodPost, "/api/apps/chat/test", mustJSON(t, map[string]any{
		"baseUrl": upstream.URL,
		"apiKey":  chatTestSecretKey,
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
		"baseUrl": upstream.URL,
		"apiKey":  "sk-wrong-key-000",
	}), nil)
	if bad.status != http.StatusBadGateway || !strings.Contains(string(bad.body), "E_APP_UNAVAILABLE") {
		t.Errorf("bad key probe = %d %s", bad.status, bad.body)
	}

	// Save the config, then probe using the stored key/baseUrl (empty body).
	saved := env.do(t, http.MethodPut, "/api/apps/chat/config", mustJSON(t, map[string]any{
		"enabled": true,
		"baseUrl": upstream.URL,
		"apiKey":  chatTestSecretKey,
		"model":   "auto/deepseek-v4.1-flash",
	}), nil)
	if saved.status != http.StatusOK {
		t.Fatalf("save probe config status = %d (body %s)", saved.status, saved.body)
	}
	storedProbe := env.do(t, http.MethodPost, "/api/apps/chat/test", `{}`, nil)
	if storedProbe.status != http.StatusOK {
		t.Fatalf("stored probe status = %d (body %s)", storedProbe.status, storedProbe.body)
	}
	if decode(t, storedProbe.body)["count"] != float64(2) {
		t.Errorf("stored probe body = %s", storedProbe.body)
	}
}
