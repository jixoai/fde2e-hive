package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const tokenAPITemplateBody = `{
  "listen": "127.0.0.1:18899",
  "apiKey": "{{apiKey}}",
  "injectHeaders": {
    "Authorization": "Bearer {{apiKey}}",
    "x-api-key": "{{apiKey}}"
  },
  "routes": [
    {"id": "magpie", "kind": "direct", "server": "magpie.aiweb.xin:28444", "serverName": "magpie.aiweb.xin"}
  ]
}`

func tokenAPIEnv(t *testing.T, pool *pgxpool.Pool, mutate func(*httpapi.Config)) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	cfg := func(c *httpapi.Config) {
		c.AuthSecret = testAuthSecret
		if mutate != nil {
			mutate(c)
		}
	}
	return newTestEnv(t, pool, cfg)
}

func fakeMagpieServer(t *testing.T, apiKeyMasked string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.URL.Query().Get("k") == "web-key" {
				http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			if cookie, err := r.Cookie("magpie"); err == nil && cookie.Value == "ok" {
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case "/api/caller-keys":
			http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
			writeTestJSON(w, map[string]any{
				"keys": []map[string]any{
					{"id": "key-aaa", "name": "aaa", "masked": apiKeyMasked},
					{"id": "key-bbb", "name": "bbb", "masked": "sk-magpie-key-…bbbbbb"},
				},
			})
		case "/api/usage/requests":
			caller := r.URL.Query().Get("callerKey")
			writeTestJSON(w, map[string]any{
				"callerKeys": []map[string]any{
					{"callerKeyId": "key-aaa", "callerKeyName": "aaa", "calls": 2},
					{"callerKeyId": "key-bbb", "callerKeyName": "bbb", "calls": 99},
				},
				"period": r.URL.Query().Get("period"),
				"total":  2,
				"rows": []map[string]any{
					{
						"route_id": 1, "callerKeyId": caller,
						"req": "deepseek", "req_name": "DeepSeek (requested)",
						"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
						"model_name": "DeepSeek-V4.1-Flash (SG)", "wire": "deepseek-v4.1-flash-eco-1214",
						"in": 10, "out": 5, "ms": 1200, "ttft_ms": 220, "status": 200,
					},
				},
				"by": map[string]any{
					"callerKey": []map[string]any{
						{"id": "key-aaa", "calls": 2},
						{"id": "key-bbb", "calls": 99},
					},
					"model": []map[string]any{{"id": "deepseek-v4.1-flash-eco-1214", "name": "DeepSeek-V4.1-Flash (SG)", "calls": 2, "ttft_ms": 400}},
				},
				"series": []map[string]any{{"label": "today", "calls": 2}},
			})
		case "/v1/magpie/usage/requests":
			if r.Header.Get("Authorization") != "Bearer sk-magpie-key-aaa-aaaaaa" {
				w.WriteHeader(http.StatusUnauthorized)
				writeTestJSON(w, map[string]any{"error": map[string]any{"message": "invalid api key"}})
				return
			}
			writeTestJSON(w, map[string]any{
				"callerKeys": []map[string]any{
					{"id": "key-aaa", "callerKeyId": "key-aaa", "callerKeyName": "aaa", "calls": 1},
				},
				"period": r.URL.Query().Get("period"),
				"total":  1,
				"rows": []map[string]any{
					{
						"route_id": 1, "callerKeyId": "key-aaa", "callerKeyName": "aaa",
						"req": "deepseek", "req_name": "DeepSeek (requested)",
						"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
						"model_name": "DeepSeek-V4.1-Flash (SG)", "wire": "deepseek-v4.1-flash-eco-1214",
						"in": 10, "out": 5, "ms": 1200, "ttft_ms": 220, "status": 200,
					},
				},
				"by": map[string]any{
					"callerKey": []map[string]any{{"id": "key-aaa", "calls": 2}},
					"model":     []map[string]any{{"id": "deepseek-v4.1-flash-eco-1214", "name": "DeepSeek (requested)", "calls": 2, "ttft_ms": 400}},
				},
			})
		case "/v1/magpie/me":
			if r.Header.Get("Authorization") != "Bearer sk-magpie-key-aaa-aaaaaa" {
				w.WriteHeader(http.StatusUnauthorized)
				writeTestJSON(w, map[string]any{"error": map[string]any{"message": "invalid api key"}})
				return
			}
			writeTestJSON(w, map[string]any{
				"name":    "token-api-test",
				"version": "v0.1.6972",
				"models": []map[string]any{
					{"id": "auto/deepseek-v4.1-flash", "label": "DeepSeek V4.1 Flash · routing group"},
					{"id": "group/free", "label": "free · routing group"},
				},
				"limits": []map[string]any{
					{"period": "total", "calls": 0, "tokens": 0, "cost": 0, "costLimit": 300, "tokensLeft": 0, "costLeft": 300},
				},
				"usage": map[string]any{
					"today": map[string]any{"calls": 0, "errors": 0, "input": 0, "output": 0, "cost": 0},
				},
				"tiers":     map[string]any{},
				"topModels": []any{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeTestJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

// assertTokenAPIUsageRequestedModel checks that WS and REST usage responses
// expose only the requested model even when Magpie's fixture carries actual
// served model ids and display names.
func assertTokenAPIUsageRequestedModel(t *testing.T, usage map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(usage)
	if err != nil {
		t.Fatalf("marshal usage: %v", err)
	}
	for _, leaked := range []string{"deepseek-v4.1-flash-eco-1214", "DeepSeek-V4.1-Flash (SG)", `"served"`, `"wire"`} {
		if strings.Contains(string(encoded), leaked) {
			t.Fatalf("usage response leaked actual model %q: %s", leaked, encoded)
		}
	}
	rows := usage["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("usage rows = %v, want 1", rows)
	}
	row := rows[0].(map[string]any)
	if row["model"] != "deepseek" || row["model_name"] != "DeepSeek (requested)" {
		t.Fatalf("usage row model = %v model_name = %v, want requested model", row["model"], row["model_name"])
	}
	if row["ms"] != float64(1200) || row["ttft_ms"] != float64(220) {
		t.Fatalf("usage row timing fields lost: %v", row)
	}
	by := usage["by"].(map[string]any)
	byModel := by["model"].([]any)
	if len(byModel) != 1 {
		t.Fatalf("usage by.model = %v, want 1", byModel)
	}
	entry := byModel[0].(map[string]any)
	if entry["id"] != "deepseek" || entry["name"] != "DeepSeek (requested)" || entry["calls"] != float64(2) || entry["ttft_ms"] != float64(400) {
		t.Fatalf("usage by.model entry = %v, want requested model aggregate", entry)
	}
}

func tokenAPICreateTemplate(t *testing.T, env *testEnv, name string) map[string]any {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"`+name+`","description":"模板","body":`+mustJSONString(tokenAPITemplateBody)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create template status = %d, body %s", res.status, res.body)
	}
	return objectField(t, decode(t, res.body), "template")
}

func mustJSONString(raw string) string {
	data, _ := json.Marshal(raw)
	return string(data)
}

func tokenAPICreateCode(t *testing.T, env *testEnv, name string, maxDevices int) (map[string]any, string) {
	t.Helper()
	body := `{"name":"` + name + `"}`
	if maxDevices > 0 {
		body = `{"name":"` + name + `","maxDevices":` + itoa(maxDevices) + `}`
	}
	res := env.do(t, http.MethodPost, "/api/token-api/codes", body, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create code status = %d, body %s", res.status, res.body)
	}
	payload := decode(t, res.body)
	code := objectField(t, payload, "code")
	plaintext, _ := payload["plaintext"].(string)
	if !regexp.MustCompile(`^TK(-[A-Z0-9]{4}){4}$`).MatchString(plaintext) {
		t.Fatalf("plaintext code = %q, want TK-...", plaintext)
	}
	return code, plaintext
}

func itoa(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func tokenAPIApply(t *testing.T, env *testEnv, templateID string, items []map[string]any) httpResult {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"items": items})
	return env.do(t, http.MethodPost, "/api/token-api/templates/"+templateID+"/apply", string(raw), nil)
}

func tokenAPIToken(t *testing.T, env *testEnv, scopes ...string) string {
	t.Helper()
	quoted := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		quoted = append(quoted, `"`+scope+`"`)
	}
	res := env.do(t, http.MethodPost, "/api/tokens",
		`{"name":"tokenapi-test","scopes":[`+strings.Join(quoted, ",")+`]}`, nil)
	if res.status == http.StatusCreated {
		tok, _ := decode(t, res.body)["token"].(string)
		return tok
	}
	// External organization owners can no longer self-create PATs (tokens:*
	// is an internal-only capability surface). Issue the scoped token directly
	// for the currently logged-in account, mirroring a CLI/admin-issued token.
	if res.status != http.StatusForbidden {
		t.Fatalf("create token status = %d, body %s", res.status, res.body)
	}
	accountID := loggedInAccountID(t, env)
	tok := "hive_test_" + randomSuffix(t) + randomSuffix(t)
	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::text::uuid, 'tokenapi-test', $2, $3, $4::text[])`,
		accountID, tok[:12], sha256HexOf(tok), scopes); err != nil {
		t.Fatalf("seed scoped token: %v", err)
	}
	return tok
}

// loggedInAccountID resolves the account bound to the current browser session.
func loggedInAccountID(t *testing.T, env *testEnv) string {
	t.Helper()
	cookies := env.client.Jar.Cookies(serverURL(t, env))
	for _, c := range cookies {
		if c.Name != session.CookieName {
			continue
		}
		var accountID string
		if err := env.pool.QueryRow(context.Background(),
			`SELECT account_id::text FROM sessions WHERE token_hash = $1`,
			session.HashToken(c.Value)).Scan(&accountID); err == nil {
			return accountID
		}
	}
	t.Fatal("no logged-in session account found")
	return ""
}

func TestTokenAPITemplatesCodesAndScopes(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "ta" + suffix
	password := "token api password 123"
	accountID := seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})

	// Anonymous access is refused by the fail-closed session gate.
	if res := env.do(t, http.MethodGet, "/api/token-api/codes", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous codes list status = %d, want 401", res.status)
	}
	loginOK(t, env, username, password)

	// Template creation detects {{apiKey}} and defaults secret=true.
	tpl := tokenAPICreateTemplate(t, env, "Magpie 模板")
	tplID := stringField(t, tpl, "id")
	params := arrayField(t, tpl, "params")
	if len(params) != 1 {
		t.Fatalf("template params = %v, want 1 detected field", params)
	}
	param := params[0].(map[string]any)
	if param["key"] != "apiKey" || param["secret"] != true {
		t.Fatalf("detected param = %v, want apiKey secret=true", param)
	}

	// Template validation rejects non-JSON / missing routes / unknown params.
	bad := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"bad","body":"not json"}`, nil)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("bad template body status = %d, want 400 (body %s)", bad.status, bad.body)
	}
	bad = env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"bad","body":"{\"routes\":[{\"id\":\"r\",\"server\":\"x:1\"}]}","params":[{"key":"ghost"}]}`, nil)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("unknown param metadata status = %d, want 400 (body %s)", bad.status, bad.body)
	}
	// Security/robustness validation: loopback-only listen, safe headers, unique route ids.
	for _, unsafeBody := range []string{
		`{"listen":"0.0.0.0:18899","routes":[{"id":"r","server":"magpie.aiweb.xin:28444"}]}`,
		`{"listen":"127.0.0.1:18899","injectHeaders":{"Host":"x"},"routes":[{"id":"r","server":"magpie.aiweb.xin:28444"}]}`,
		`{"listen":"127.0.0.1:18899","injectHeaders":{"x-test":"bad\nvalue"},"routes":[{"id":"r","server":"magpie.aiweb.xin:28444"}]}`,
		`{"listen":"127.0.0.1:18899","routes":[{"id":"r","server":"a:1"},{"id":"r","server":"b:2"}]}`,
	} {
		res := env.do(t, http.MethodPost, "/api/token-api/templates",
			`{"name":"bad2","body":`+mustJSONString(unsafeBody)+`}`, nil)
		if res.status != http.StatusBadRequest {
			t.Fatalf("unsafe template %s status = %d, want 400 (body %s)", unsafeBody, res.status, res.body)
		}
	}

	// Update bumps version.
	updateBody := `{"description":"新描述","body":` + mustJSONString(strings.Replace(tokenAPITemplateBody, "28444", "28443", 1)) + `}`
	upd := env.do(t, http.MethodPut, "/api/token-api/templates/"+tplID, updateBody, nil)
	if upd.status != http.StatusOK {
		t.Fatalf("update template status = %d, body %s", upd.status, upd.body)
	}
	updatedTpl := objectField(t, decode(t, upd.body), "template")
	if numberField(t, updatedTpl, "version") != 2 {
		t.Fatalf("template version = %v, want 2", updatedTpl["version"])
	}

	// Code creation: default seats 3, plaintext returned once, hash+sealed at rest.
	code, plaintext := tokenAPICreateCode(t, env, "客户 A", 0)
	codeID := stringField(t, code, "id")
	if numberField(t, code, "maxDevices") != 3 {
		t.Fatalf("default maxDevices = %v, want 3", code["maxDevices"])
	}
	if code["status"] != "active" {
		t.Fatalf("code status = %v, want active", code["status"])
	}
	if masked := stringField(t, code, "codeMasked"); strings.Contains(masked, plaintext) {
		t.Fatalf("codeMasked %q contains full plaintext", masked)
	}
	var storedHash string
	var sealed []byte
	if err := pool.QueryRow(context.Background(),
		`SELECT code_hash, code_sealed FROM token_api_codes WHERE id = $1::uuid`, codeID).Scan(&storedHash, &sealed); err != nil {
		t.Fatalf("load stored code: %v", err)
	}
	if storedHash == plaintext || storedHash != sha256HexOf(strings.ToUpper(plaintext)) {
		t.Fatalf("code_hash = %q, want sha256(upper(plaintext))", storedHash)
	}
	if strings.Contains(string(sealed), plaintext) {
		t.Fatal("code_sealed contains plaintext")
	}
	// Reveal returns the same plaintext and writes an audit row.
	rev := env.do(t, http.MethodPost, "/api/token-api/codes/"+codeID+"/reveal", "", nil)
	if rev.status != http.StatusOK || stringField(t, decode(t, rev.body), "plaintext") != plaintext {
		t.Fatalf("reveal status = %d body %s", rev.status, rev.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.code.reveal'`, accountID); n != 1 {
		t.Fatalf("reveal audit rows = %d, want 1", n)
	}

	// Batch apply: missing param rejects everything without writing.
	code2, _ := tokenAPICreateCode(t, env, "客户 B", 0)
	code2ID := stringField(t, code2, "id")
	missing := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
		{"codeId": code2ID, "params": map[string]string{}},
	})
	if missing.status != http.StatusBadRequest {
		t.Fatalf("missing param apply status = %d, want 400 (body %s)", missing.status, missing.body)
	}
	getAfter := env.do(t, http.MethodGet, "/api/token-api/codes/"+codeID, "", nil)
	if got := objectField(t, decode(t, getAfter.body), "code"); got["template"] != nil {
		t.Fatalf("failed batch apply wrote template binding: %v", got["template"])
	}
	// Unknown param also rejected.
	unknown := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "k", "extra": "x"}},
	})
	if unknown.status != http.StatusBadRequest {
		t.Fatalf("unknown param apply status = %d, want 400 (body %s)", unknown.status, unknown.body)
	}
	// Successful batch apply with different per-code keys.
	ok := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
		{"codeId": code2ID, "params": map[string]string{"apiKey": "sk-magpie-key-bbb-bbbbbb"}},
	})
	if ok.status != http.StatusOK {
		t.Fatalf("apply status = %d, body %s", ok.status, ok.body)
	}
	applied := decode(t, ok.body)
	if numberField(t, applied, "count") != 2 {
		t.Fatalf("apply count = %v, want 2", applied["count"])
	}
	detail := objectField(t, decode(t, env.do(t, http.MethodGet, "/api/token-api/codes/"+codeID, "", nil).body), "code")
	tplRef, _ := detail["template"].(map[string]any)
	if tplRef == nil || tplRef["id"] != tplID {
		t.Fatalf("code template = %v, want %s", detail["template"], tplID)
	}
	paramsMap := detail["params"].(map[string]any)
	if paramsMap["apiKey"] != "••••••••" {
		t.Fatalf("params.apiKey = %v, want mask", paramsMap["apiKey"])
	}
	var sealedParams []byte
	if err := pool.QueryRow(context.Background(),
		`SELECT secrets_sealed FROM token_api_codes WHERE id = $1::uuid`, codeID).Scan(&sealedParams); err != nil {
		t.Fatalf("load sealed params: %v", err)
	}
	if strings.Contains(string(sealedParams), "sk-magpie-key-aaa-aaaaaa") {
		t.Fatal("secrets_sealed contains plaintext apiKey")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_templates WHERE id = $1::uuid AND version = 2`, tplID); n != 1 {
		t.Fatalf("template version persisted wrong")
	}
	// Template in use cannot be deleted.
	del := env.do(t, http.MethodDelete, "/api/token-api/templates/"+tplID, "", nil)
	if del.status != http.StatusConflict {
		t.Fatalf("delete in-use template status = %d, want 409 (body %s)", del.status, del.body)
	}
	// Detach clears the binding.
	det := env.do(t, http.MethodDelete, "/api/token-api/codes/"+codeID+"/template", "", nil)
	if det.status != http.StatusOK {
		t.Fatalf("detach template status = %d, body %s", det.status, det.body)
	}
	afterDetach := objectField(t, decode(t, det.body), "code")
	if afterDetach["template"] != nil {
		t.Fatalf("detached template = %v, want null", afterDetach["template"])
	}

	// Scope enforcement: read-only PAT cannot write; write-only cannot read.
	readToken := tokenAPIToken(t, env, "tokenapi:read")
	writeToken := tokenAPIToken(t, env, "tokenapi:write")
	revealToken := tokenAPIToken(t, env, "tokenapi:reveal")
	if res := doBearer(t, env, http.MethodGet, "/api/token-api/codes", "", readToken); res.status != http.StatusOK {
		t.Fatalf("read PAT list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/token-api/codes", `{"name":"x"}`, readToken); res.status != http.StatusForbidden {
		t.Fatalf("read PAT create status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodGet, "/api/token-api/codes", "", writeToken); res.status != http.StatusForbidden {
		t.Fatalf("write PAT list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/token-api/codes", `{"name":"pat"}`, writeToken); res.status != http.StatusCreated {
		t.Fatalf("write PAT create status = %d, want 201 (body %s)", res.status, res.body)
	}

	// Reveal requires tokenapi:reveal on machine credentials: read-only and
	// write-only PATs are refused (403); a reveal PAT succeeds at any time.
	revealPath := "/api/token-api/codes/" + codeID + "/reveal"
	if res := doBearer(t, env, http.MethodPost, revealPath, "", readToken); res.status != http.StatusForbidden {
		t.Fatalf("read PAT reveal status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, revealPath, "", writeToken); res.status != http.StatusForbidden {
		t.Fatalf("write PAT reveal status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, revealPath, "", revealToken); res.status != http.StatusOK || stringField(t, decode(t, res.body), "plaintext") != plaintext {
		t.Fatalf("reveal PAT status = %d, want 200 with plaintext (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.code.reveal'`, accountID); n != 2 {
		t.Fatalf("reveal audit rows = %d, want 2 (browser + reveal PAT)", n)
	}

	// Cross-account isolation: another account sees nothing.
	other := tokenAPIEnv(t, pool, nil)
	otherUser := "tb" + suffix
	otherPass := "token api other 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: otherPass})
	loginOK(t, other, otherUser, otherPass)
	if res := other.do(t, http.MethodGet, "/api/token-api/codes/"+code2ID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-account get status = %d, want 404", res.status)
	}
	if res := other.do(t, http.MethodPut, "/api/token-api/templates/"+tplID, `{"name":"x"}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-account template update status = %d, want 404", res.status)
	}
	list := other.do(t, http.MethodGet, "/api/token-api/codes", "", nil)
	if strings.Contains(string(list.body), codeID) || strings.Contains(string(list.body), code2ID) {
		t.Fatalf("other account list leaked codes: %s", list.body)
	}

	// Admin all=1 sees both accounts; non-admin all=1 is refused.
	adminUser := "tadm" + suffix
	adminPass := "token api admin 123"
	adminID := seedAccountWithDefaults(t, pool, accountSeed{Username: adminUser, Password: adminPass})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	adminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, adminEnv, adminUser, adminPass)
	if res := other.do(t, http.MethodGet, "/api/token-api/codes?all=1", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin all=1 status = %d, want 403", res.status)
	}
	allRes := adminEnv.do(t, http.MethodGet, "/api/token-api/codes?all=1", "", nil)
	if allRes.status != http.StatusOK || !strings.Contains(string(allRes.body), codeID) {
		t.Fatalf("admin all=1 status = %d body %s", allRes.status, allRes.body)
	}
}

func wsTestURL(env *testEnv) string {
	return "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/token-api/ws"
}

func wsDial(t *testing.T, env *testEnv) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsTestURL(env), nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func wsSend(t *testing.T, conn *websocket.Conn, payload any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal ws payload: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("write ws: %v", err)
	}
}

func wsRead(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read ws: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode ws message %s: %v", data, err)
	}
	return out
}

func wsReadType(t *testing.T, conn *websocket.Conn, want string) map[string]any {
	t.Helper()
	for i := 0; i < 8; i++ {
		msg := wsRead(t, conn)
		if msg["type"] == want {
			return msg
		}
	}
	t.Fatalf("did not receive ws message type %q", want)
	return nil
}

func wsHello(t *testing.T, conn *websocket.Conn, code, deviceID, secret, name, platform string) {
	t.Helper()
	wsSend(t, conn, map[string]any{
		"type": "hello", "code": code, "deviceId": deviceID, "deviceSecret": secret,
		"name": name, "platform": platform, "appVersion": "0.1.0",
	})
}

func TestTokenAPIWebSocketLifecycleAndUsage(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		c.Magpie = magpie.New(magpieSrv.URL, "web-key")
	})
	suffix := randomSuffix(t)
	username := "tw" + suffix
	password := "token api ws password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	tpl := tokenAPICreateTemplate(t, env, "WS 模板")
	tplID := stringField(t, tpl, "id")
	code, plaintext := tokenAPICreateCode(t, env, "WS 授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("apply template status = %d, body %s", res.status, res.body)
	}

	// Device A connects and receives welcome with resolved config + seats.
	connA := wsDial(t, env)
	wsHello(t, connA, plaintext, "device-aaaa-0001", "secret-aaaa-0001", "MacBook Pro", "macOS")
	welcome := wsReadType(t, connA, "welcome")
	data := welcome["data"].(map[string]any)
	cfg := data["config"].(map[string]any)
	if cfg["apiKey"] != "sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("welcome config apiKey = %v", cfg["apiKey"])
	}
	headers := cfg["injectHeaders"].(map[string]any)
	if headers["Authorization"] != "Bearer sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("welcome injectHeaders = %v", headers)
	}
	seats := data["seats"].(map[string]any)
	if numberField(t, seats, "maxDevices") != 3 || numberField(t, seats, "used") != 1 {
		t.Fatalf("seats = %v, want 3/1", seats)
	}
	devices := seats["devices"].([]any)
	if len(devices) != 1 || devices[0].(map[string]any)["self"] != true {
		t.Fatalf("seats devices = %v, want one self device", devices)
	}
	if tplRef, ok := data["template"].(map[string]any); !ok || tplRef["id"] != tplID {
		t.Fatalf("welcome template = %v, want %s", data["template"], tplID)
	}

	// Device B connects; A sees the seats broadcast, B sees both devices.
	connB := wsDial(t, env)
	wsHello(t, connB, plaintext, "device-bbbb-0002", "secret-bbbb-0002", "Linux Box", "Linux")
	welcomeB := wsReadType(t, connB, "welcome")
	seatsB := welcomeB["data"].(map[string]any)["seats"].(map[string]any)
	if numberField(t, seatsB, "used") != 2 {
		t.Fatalf("B seats used = %v, want 2", seatsB["used"])
	}
	seatsEvent := wsReadType(t, connA, "seats")
	dataA := seatsEvent["data"].(map[string]any)
	if numberField(t, dataA, "used") != 2 {
		t.Fatalf("A seats event used = %v, want 2", dataA["used"])
	}
	// A appears in B's seats with self=false, online=true.
	foundA := false
	for _, raw := range seatsB["devices"].([]any) {
		d := raw.(map[string]any)
		if d["deviceId"] == "device-aaaa-0001" {
			foundA = true
			if d["self"] == true || d["online"] != true {
				t.Fatalf("B view of A = %v, want self=false online=true", d)
			}
		}
	}
	if !foundA {
		t.Fatal("B seats missing device A")
	}

	// REST detail reports online count.
	detail := objectField(t, decode(t, env.do(t, http.MethodGet, "/api/token-api/codes/"+codeID, "", nil).body), "code")
	if numberField(t, detail, "deviceCount") != 2 || numberField(t, detail, "onlineCount") != 2 {
		t.Fatalf("detail counts = %v/%v, want 2/2", detail["deviceCount"], detail["onlineCount"])
	}

	// Wrong device secret is rejected without leaking whether the device exists.
	connBad := wsDial(t, env)
	wsHello(t, connBad, plaintext, "device-aaaa-0001", "wrong-secret-xxxx", "Fake", "macOS")
	badMsg := wsReadType(t, connBad, "error")
	if badMsg["error"].(map[string]any)["code"] != "invalid_device_secret" {
		t.Fatalf("bad secret error = %v", badMsg)
	}

	// Device limit: lower maxDevices to 2, then a third device is refused.
	patch := env.do(t, http.MethodPatch, "/api/token-api/codes/"+codeID, `{"maxDevices":2}`, nil)
	if patch.status != http.StatusOK {
		t.Fatalf("patch maxDevices status = %d body %s", patch.status, patch.body)
	}
	connC := wsDial(t, env)
	wsHello(t, connC, plaintext, "device-cccc-0003", "secret-cccc-0003", "Third", "Windows")
	limitMsg := wsReadType(t, connC, "error")
	if limitMsg["error"].(map[string]any)["code"] != "device_limit" {
		t.Fatalf("third device error = %v, want device_limit", limitMsg)
	}
	// Lowering maxDevices below bound devices is refused.
	if res := env.do(t, http.MethodPatch, "/api/token-api/codes/"+codeID, `{"maxDevices":1}`, nil); res.status != http.StatusConflict {
		t.Fatalf("patch below bound status = %d, want 409 (body %s)", res.status, res.body)
	}

	// Ping/pong.
	wsSend(t, connA, map[string]any{"type": "ping"})
	wsReadType(t, connA, "pong")

	// Usage query over WS returns Magpie shape scoped to the API key.
	wsSend(t, connA, map[string]any{
		"type": "usage.query", "id": "u1",
		"params": map[string]any{"period": "24h", "limit": 10},
	})
	usageMsg := wsReadType(t, connA, "usage.result")
	if usageMsg["id"] != "u1" {
		t.Fatalf("usage result id = %v, want u1", usageMsg["id"])
	}
	usageData := usageMsg["data"].(map[string]any)
	if usageData["period"] != "last:24h" {
		t.Fatalf("usage period = %v, want last:24h (24h maps to Magpie's canonical id)", usageData["period"])
	}
	usageKeys := usageData["callerKeys"].([]any)
	if len(usageKeys) != 1 || usageKeys[0].(map[string]any)["callerKeyId"] != "key-aaa" {
		t.Fatalf("usage callerKeys = %v, want only key-aaa", usageKeys)
	}
	if _, ok := usageData["rows"]; !ok {
		t.Fatal("usage response missing rows")
	}
	assertTokenAPIUsageRequestedModel(t, usageData)

	// REST usage endpoint works with the API key and rejects unknown keys.
	usageRes := env.do(t, http.MethodPost, "/api/token-api/magpie/usage",
		`{"apiKey":"sk-magpie-key-aaa-aaaaaa","period":"7d"}`, nil)
	if usageRes.status != http.StatusOK {
		t.Fatalf("magpie usage status = %d body %s", usageRes.status, usageRes.body)
	}
	usageREST := decode(t, usageRes.body)
	if usageREST["period"] != "7d" {
		t.Fatalf("REST usage period = %v, want 7d", usageREST["period"])
	}
	assertTokenAPIUsageRequestedModel(t, usageREST)
	unknownUsage := env.do(t, http.MethodPost, "/api/token-api/magpie/usage",
		`{"apiKey":"sk-magpie-key-unknown-zzzzzz"}`, nil)
	if unknownUsage.status != http.StatusNotFound {
		t.Fatalf("unknown apiKey usage status = %d, want 404 (body %s)", unknownUsage.status, unknownUsage.body)
	}

	// Service query over WS proxies /v1/magpie/me verbatim for the code's key.
	wsSend(t, connA, map[string]any{"type": "service.query", "id": "s1"})
	serviceMsg := wsReadType(t, connA, "service.result")
	if serviceMsg["id"] != "s1" {
		t.Fatalf("service result id = %v, want s1", serviceMsg["id"])
	}
	serviceData := serviceMsg["data"].(map[string]any)
	if serviceData["name"] != "token-api-test" {
		t.Fatalf("service data = %v", serviceData)
	}
	if len(serviceData["models"].([]any)) != 2 {
		t.Fatalf("service models = %v, want 2", serviceData["models"])
	}
	if len(serviceData["limits"].([]any)) != 1 {
		t.Fatalf("service limits = %v, want 1", serviceData["limits"])
	}
	// REST service endpoint returns the same structure for an owned key.
	meRes := env.do(t, http.MethodPost, "/api/token-api/magpie/me",
		`{"apiKey":"sk-magpie-key-aaa-aaaaaa"}`, nil)
	if meRes.status != http.StatusOK {
		t.Fatalf("magpie me status = %d body %s", meRes.status, meRes.body)
	}
	if decode(t, meRes.body)["version"] != "v0.1.6972" {
		t.Fatalf("REST me version = %v", decode(t, meRes.body)["version"])
	}
	badKeyMe := env.do(t, http.MethodPost, "/api/token-api/magpie/me",
		`{"apiKey":"sk-magpie-key-unknown-zzzzzz"}`, nil)
	if badKeyMe.status != http.StatusNotFound {
		t.Fatalf("unknown apiKey me status = %d, want 404 (body %s)", badKeyMe.status, badKeyMe.body)
	}

	// Template update pushes a new config to online devices.
	updatedBody := strings.Replace(tokenAPITemplateBody, "28444", "28443", 1)
	upd := env.do(t, http.MethodPut, "/api/token-api/templates/"+tplID,
		`{"body":`+mustJSONString(updatedBody)+`}`, nil)
	if upd.status != http.StatusOK {
		t.Fatalf("update template status = %d body %s", upd.status, upd.body)
	}
	cfgEvent := wsReadType(t, connA, "config")
	cfgData := cfgEvent["data"].(map[string]any)
	routes := cfgData["config"].(map[string]any)["routes"].([]any)
	if routes[0].(map[string]any)["server"] != "magpie.aiweb.xin:28443" {
		t.Fatalf("pushed config routes = %v", routes)
	}

	// Re-applying with a new key pushes config too.
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("re-apply status = %d body %s", res.status, res.body)
	}
	_ = wsReadType(t, connA, "config")

	// Unbinding device B notifies it and broadcasts seats to A.
	unbind := env.do(t, http.MethodDelete, "/api/token-api/codes/"+codeID+"/devices/device-bbbb-0002", "", nil)
	if unbind.status != http.StatusOK {
		t.Fatalf("unbind status = %d body %s", unbind.status, unbind.body)
	}
	unbound := wsReadType(t, connB, "unbound")
	if unbound["type"] != "unbound" {
		t.Fatalf("B unbound message = %v", unbound)
	}
	seatsAfterUnbind := wsReadType(t, connA, "seats")
	if numberField(t, seatsAfterUnbind["data"].(map[string]any), "used") != 1 {
		t.Fatalf("seats after unbind = %v, want used=1", seatsAfterUnbind)
	}

	// Revoke disconnects A; reconnect reports code_revoked; restore allows it again.
	rev := env.do(t, http.MethodPost, "/api/token-api/codes/"+codeID+"/revoke", "", nil)
	if rev.status != http.StatusOK {
		t.Fatalf("revoke status = %d body %s", rev.status, rev.body)
	}
	revokedMsg := wsReadType(t, connA, "revoked")
	if revokedMsg["type"] != "revoked" {
		t.Fatalf("revoked message = %v", revokedMsg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, _, readErr := connA.Read(ctx)
	cancel()
	if readErr == nil {
		t.Fatal("connection A stayed open after revoke")
	}
	if code := websocket.CloseStatus(readErr); code != 4001 {
		t.Fatalf("close status after revoke = %v, want 4001", code)
	}
	connAgain := wsDial(t, env)
	wsHello(t, connAgain, plaintext, "device-aaaa-0001", "secret-aaaa-0001", "MacBook Pro", "macOS")
	revoked := wsReadType(t, connAgain, "error")
	if revoked["error"].(map[string]any)["code"] != "code_revoked" {
		t.Fatalf("reconnect revoked error = %v", revoked)
	}
	if res := env.do(t, http.MethodPost, "/api/token-api/codes/"+codeID+"/restore", "", nil); res.status != http.StatusOK {
		t.Fatalf("restore status = %d body %s", res.status, res.body)
	}
	connRestored := wsDial(t, env)
	wsHello(t, connRestored, plaintext, "device-aaaa-0001", "secret-aaaa-0001", "MacBook Pro", "macOS")
	_ = wsReadType(t, connRestored, "welcome")

	// Invalid code gets a readable error, not a silent close.
	connInvalid := wsDial(t, env)
	wsHello(t, connInvalid, "TK-AAAA-BBBB-CCCC-DDDD", "device-invalid-0004", "secret-invalid-0004", "X", "macOS")
	invalid := wsReadType(t, connInvalid, "error")
	if invalid["error"].(map[string]any)["code"] != "invalid_code" {
		t.Fatalf("invalid code error = %v", invalid)
	}
}

// usage.subscribe starts a server-driven push loop: the first result answers
// the subscribe id without push=true, then subsequent ticks arrive as push=true
// usage.result messages. usage.unsubscribe stops them.
func TestTokenAPIUsageSubscriptionPush(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		c.Magpie = magpie.New(magpieSrv.URL, "web-key")
		c.TokenAPIUsagePushInterval = 40 * time.Millisecond
	})
	suffix := randomSuffix(t)
	username := "ts" + suffix
	password := "token api push password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	tpl := tokenAPICreateTemplate(t, env, "推送模板")
	tplID := stringField(t, tpl, "id")
	code, plaintext := tokenAPICreateCode(t, env, "推送授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("apply template status = %d body %s", res.status, res.body)
	}
	conn := wsDial(t, env)
	wsHello(t, conn, plaintext, "device-push-0001", "secret-push-0001", "Push Mac", "macOS")
	_ = wsReadType(t, conn, "welcome")

	wsSend(t, conn, map[string]any{
		"type": "usage.subscribe", "id": "sub-1",
		"params": map[string]any{"period": "last:24h", "offset": 0, "limit": 100},
	})
	first := wsReadType(t, conn, "usage.result")
	if first["id"] != "sub-1" {
		t.Fatalf("first usage result id = %v, want sub-1", first["id"])
	}
	if _, pushed := first["push"]; pushed {
		t.Fatalf("first result must not be marked push: %v", first)
	}
	second := wsReadType(t, conn, "usage.result")
	if second["id"] != "sub-1" || second["push"] != true {
		t.Fatalf("second result = %v, want push=true for sub-1", second)
	}
	data := second["data"].(map[string]any)
	if data["period"] != "last:24h" {
		t.Fatalf("pushed period = %v, want last:24h", data["period"])
	}

	// Unknown parameters are rejected instead of forwarded/dropped silently.
	wsSend(t, conn, map[string]any{
		"type": "usage.query", "id": "bad-1",
		"params": map[string]any{"period": "7d", "callerKey": "key-b"},
	})
	errMsg := wsReadType(t, conn, "usage.error")
	if errMsg["id"] != "bad-1" || errMsg["error"].(map[string]any)["code"] != "invalid_request" {
		t.Fatalf("unknown param error = %v", errMsg)
	}

	// Unsubscribe stops push results. Drain anything already queued for sub-1,
	// then send a fresh query and make sure only that answer follows.
	wsSend(t, conn, map[string]any{"type": "usage.unsubscribe"})
	time.Sleep(120 * time.Millisecond)
	wsSend(t, conn, map[string]any{
		"type": "usage.query", "id": "q-after",
		"params": map[string]any{"period": "7d"},
	})
	after := wsReadType(t, conn, "usage.result")
	if after["id"] != "q-after" {
		t.Fatalf("query after unsubscribe id = %v, want q-after", after["id"])
	}
	// No further push should arrive. Read from a goroutine with a short wait so
	// the read context cannot close the socket if the assertion succeeds.
	next := make(chan map[string]any, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, payload, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg map[string]any
		if json.Unmarshal(payload, &msg) == nil {
			next <- msg
		}
	}()
	select {
	case msg := <-next:
		if msg["type"] == "usage.result" {
			t.Fatalf("received usage.result after unsubscribe: %v", msg)
		}
	case <-time.After(180 * time.Millisecond):
	}
}

func TestTokenAPIUsageNotConfigured(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		c.Magpie = magpie.New("http://127.0.0.1:1", "")
	})
	suffix := randomSuffix(t)
	username := "tm" + suffix
	password := "token api magpie 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	res := env.do(t, http.MethodPost, "/api/token-api/magpie/usage", `{"apiKey":"sk-x"}`, nil)
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured magpie status = %d, want 503 (body %s)", res.status, res.body)
	}
	if decode(t, res.body)["code"] != "E_APP_NOT_CONFIGURED" {
		t.Fatalf("code = %v, want E_APP_NOT_CONFIGURED", decode(t, res.body)["code"])
	}
}

// Banning the account must close live Token API WebSockets and refuse new
// hello frames with account_banned.
func TestTokenAPIAccountBanClosesWebSockets(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "tb" + suffix
	password := "token api ban password 123"
	accountID := seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	tpl := tokenAPICreateTemplate(t, env, "封禁模板")
	tplID := stringField(t, tpl, "id")
	code, plaintext := tokenAPICreateCode(t, env, "封禁授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("apply template status = %d body %s", res.status, res.body)
	}

	conn := wsDial(t, env)
	wsHello(t, conn, plaintext, "device-ban-0001", "secret-ban-0001", "Ban Mac", "macOS")
	_ = wsReadType(t, conn, "welcome")

	adminUsername := "ab" + suffix
	adminPassword := "admin ban password 123"
	seedAdminAccount(t, pool, adminUsername, adminPassword)
	// Use the same server (and therefore the same in-process WebSocket hub) as
	// the user's connection; logging in as admin replaces the session cookie.
	loginOK(t, env, adminUsername, adminPassword)
	ban := env.do(t, http.MethodPost, "/api/admin/accounts/"+accountID+"/ban", `{"reason":"token api ban test"}`, nil)
	if ban.status != http.StatusOK {
		t.Fatalf("ban status = %d body %s", ban.status, ban.body)
	}

	msg := wsReadType(t, conn, "error")
	if msg["error"].(map[string]any)["code"] != "account_banned" {
		t.Fatalf("ban ws error = %v, want account_banned", msg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, _, readErr := conn.Read(ctx)
	cancel()
	if readErr == nil {
		t.Fatal("banned account websocket stayed open")
	}

	conn2 := wsDial(t, env)
	wsHello(t, conn2, plaintext, "device-ban-0001", "secret-ban-0001", "Ban Mac", "macOS")
	rejected := wsReadType(t, conn2, "error")
	if rejected["error"].(map[string]any)["code"] != "account_banned" {
		t.Fatalf("banned reconnect error = %v, want account_banned", rejected)
	}
}

// Updating a template so it needs a parameter that a bound code does not have
// must be rejected instead of pushing a null config to its online devices.
func TestTokenAPIUpdateTemplateRejectsMissingBoundParams(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "tu" + suffix
	password := "token api update password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	tpl := tokenAPICreateTemplate(t, env, "更新模板")
	tplID := stringField(t, tpl, "id")
	code, _ := tokenAPICreateCode(t, env, "更新授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": codeID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("apply template status = %d body %s", res.status, res.body)
	}

	bodyWithExtra := strings.Replace(tokenAPITemplateBody, `"apiKey": "{{apiKey}}",`, `"apiKey": "{{apiKey}}", "region": "{{region}}",`, 1)
	upd := env.do(t, http.MethodPut, "/api/token-api/templates/"+tplID,
		`{"body":`+mustJSONString(bodyWithExtra)+`}`, nil)
	if upd.status != http.StatusConflict {
		t.Fatalf("update with new param status = %d, want 409 (body %s)", upd.status, upd.body)
	}
	if decode(t, upd.body)["code"] != "E_VALIDATION" {
		t.Fatalf("update error code = %v, want E_VALIDATION", decode(t, upd.body)["code"])
	}

	// The template version and bound config remain intact after the rejection.
	current := objectField(t, decode(t, env.do(t, http.MethodGet, "/api/token-api/templates/"+tplID, "", nil).body), "template")
	if numberField(t, current, "version") != 1 {
		t.Fatalf("template version changed despite rejection: %v", current["version"])
	}
}

func TestTokenAPITemplateAcceptsServiceDirectRoute(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "sd" + suffix
	password := "token api service direct 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	body := `{"listen":"127.0.0.1:18899","apiKey":"sk-test","routes":[{"id":"fde2e-ip-direct","server":"154.81.12.236:28444","serverName":"fde2e.aiweb.xin","kind":"direct","enabled":true},{"id":"fde2e-service-direct","server":"fde2e.aiweb.xin:443","serverName":"fde2e.aiweb.xin","kind":"service","enabled":true}]}`
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"FDE2E 双线路模板","body":`+mustJSONString(body)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("service route template status = %d body %s", res.status, res.body)
	}
	legacy := `{"listen":"127.0.0.1:18899","apiKey":"sk-test","routes":[{"id":"ip-direct","server":"154.81.12.236:28444","serverName":"magpie.aiweb.xin","kind":"direct","enabled":true},{"id":"service-direct","server":"magpie.aiweb.xin:443","serverName":"magpie.aiweb.xin","kind":"service","enabled":true}]}`
	legacyRes := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"Magpie 旧线路","body":`+mustJSONString(legacy)+`}`, nil)
	if legacyRes.status != http.StatusCreated {
		t.Fatalf("legacy magpie route template status = %d body %s", legacyRes.status, legacyRes.body)
	}
	bad := `{"routes":[{"id":"x","server":"magpie.aiweb.xin:443","kind":"edge"}]}`
	if res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"坏线路","body":`+mustJSONString(bad)+`}`, nil); res.status != http.StatusBadRequest {
		t.Fatalf("unknown kind status = %d body %s, want 400", res.status, res.body)
	}
}

// A split template sends only its client section to devices while the server
// section drives per-code Magpie queries (url + webKey + apiKey).
func TestTokenAPISplitTemplateClientServerIsolationAndUsage(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	magpieOther := fakeMagpieServer(t, "sk-magpie-key-…bbbbbb")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		// Global client deliberately points at the OTHER Magpie instance; the
		// split template's server.url/webKey must win for bound codes.
		c.Magpie = magpie.New(magpieOther.URL, "web-key")
	})
	suffix := randomSuffix(t)
	username := "sp" + suffix
	password := "token api split password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	body := `{
		"client": {
			"listen": "127.0.0.1:18899",
			"apiKey": "{{apiKey}}",
			"injectHeaders": {"X-API-Key": "{{apiKey}}"},
			"routes": [{"id": "ip-direct", "server": "154.81.12.236:28444", "serverName": "fde2e.aiweb.xin", "kind": "direct", "enabled": true}]
		},
		"server": {"url": "` + magpieSrv.URL + `", "webKey": "{{MAGPIE_WEB_KEY}}", "apiKey": "{{apiKey}}"}
	}`
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"拆分模板","body":`+mustJSONString(body)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create split template status = %d body %s", res.status, res.body)
	}
	tpl := objectField(t, decode(t, res.body), "template")
	params := arrayField(t, tpl, "params")
	keys := map[string]bool{}
	for _, raw := range params {
		keys[raw.(map[string]any)["key"].(string)] = true
	}
	if !keys["apiKey"] || !keys["MAGPIE_WEB_KEY"] {
		t.Fatalf("split template params = %v, want apiKey and MAGPIE_WEB_KEY", params)
	}
	tplID := stringField(t, tpl, "id")
	code, plaintext := tokenAPICreateCode(t, env, "拆分授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{{
		"codeId": codeID,
		"params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa", "MAGPIE_WEB_KEY": "web-key"},
	}}); res.status != http.StatusOK {
		t.Fatalf("apply split template status = %d body %s", res.status, res.body)
	}

	conn := wsDial(t, env)
	wsHello(t, conn, plaintext, "split-device-0001", "split-secret-0001", "Split Mac", "macOS")
	welcome := wsReadType(t, conn, "welcome")
	cfg := welcome["data"].(map[string]any)["config"].(map[string]any)
	if cfg["apiKey"] != "sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("welcome client apiKey = %v", cfg["apiKey"])
	}
	if _, leaked := cfg["server"]; leaked {
		t.Fatalf("welcome config leaked server section: %v", cfg)
	}
	if _, leaked := cfg["webKey"]; leaked {
		t.Fatalf("welcome config leaked webKey: %v", cfg)
	}
	rawWelcome, _ := json.Marshal(welcome)
	if strings.Contains(string(rawWelcome), "web-key") || strings.Contains(string(rawWelcome), magpieSrv.URL) {
		t.Fatalf("welcome payload leaked server secrets: %s", rawWelcome)
	}

	// WS usage uses the template's server.url/webKey, not the global client.
	wsSend(t, conn, map[string]any{"type": "usage.query", "id": "su1", "params": map[string]any{"period": "24h"}})
	usage := wsReadType(t, conn, "usage.result")
	if usage["id"] != "su1" {
		t.Fatalf("split usage result = %v", usage)
	}
	if _, ok := usage["data"].(map[string]any)["rows"]; !ok {
		t.Fatal("split usage response missing rows")
	}
	// REST usage also resolves the template-bound Magpie for this key.
	rest := env.do(t, http.MethodPost, "/api/token-api/magpie/usage",
		`{"apiKey":"sk-magpie-key-aaa-aaaaaa","period":"7d"}`, nil)
	if rest.status != http.StatusOK {
		t.Fatalf("split REST usage status = %d body %s", rest.status, rest.body)
	}
}

func TestTokenAPITemplateSplitValidation(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "sv" + suffix
	password := "token api split validation 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	badBodies := []string{
		`{"client":{"routes":[{"id":"r","server":"fde2e.aiweb.xin:443"}]},"server":{"webKey":"{{MAGPIE_WEB_KEY}}"}}`,
		`{"client":{"routes":[{"id":"r","server":"fde2e.aiweb.xin:443"}]},"server":{"url":"ftp://fde2e.aiweb.xin","webKey":"{{MAGPIE_WEB_KEY}}"}}`,
		`{"client":{"routes":[{"id":"r","server":"fde2e.aiweb.xin:443"}]},"server":{"url":"https://fde2e.aiweb.xin/path","webKey":"{{MAGPIE_WEB_KEY}}"}}`,
		`{"client":{"routes":[]},"server":{"url":"https://fde2e.aiweb.xin","webKey":"{{MAGPIE_WEB_KEY}}"}}`,
	}
	for _, body := range badBodies {
		res := env.do(t, http.MethodPost, "/api/token-api/templates",
			`{"name":"bad split","body":`+mustJSONString(body)+`}`, nil)
		if res.status != http.StatusBadRequest {
			t.Fatalf("bad split body %s status = %d, want 400 (body %s)", body, res.status, res.body)
		}
	}
	good := `{"client":{"listen":"127.0.0.1:18899","apiKey":"{{apiKey}}","routes":[{"id":"r","server":"fde2e.aiweb.xin:443"}]},"server":{"url":"https://fde2e.aiweb.xin","webKey":"{{MAGPIE_WEB_KEY}}"}}`
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"good split","body":`+mustJSONString(good)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("good split status = %d body %s", res.status, res.body)
	}
}

// A split template whose server section has url + apiKey but no webKey still
// serves usage through the Magpie gateway endpoint, not the web login.
func TestTokenAPISplitTemplateWithoutWebKeyUsesGatewayUsage(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		c.Magpie = magpie.New("http://127.0.0.1:1", "")
	})
	suffix := randomSuffix(t)
	username := "gw" + suffix
	password := "token api gateway usage 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	body := `{
		"client": {
			"listen": "127.0.0.1:18899",
			"apiKey": "{{apiKey}}",
			"injectHeaders": {"X-API-Key": "{{apiKey}}"},
			"routes": [{"id": "r", "server": "fde2e.aiweb.xin:443", "serverName": "fde2e.aiweb.xin", "kind": "service"}]
		},
		"server": {"url": "` + magpieSrv.URL + `", "apiKey": "{{apiKey}}"}
	}`
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"网关模板","body":`+mustJSONString(body)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create gateway template status = %d body %s", res.status, res.body)
	}
	tpl := objectField(t, decode(t, res.body), "template")
	params := arrayField(t, tpl, "params")
	keys := map[string]bool{}
	for _, raw := range params {
		keys[raw.(map[string]any)["key"].(string)] = true
	}
	if !keys["apiKey"] || keys["MAGPIE_WEB_KEY"] {
		t.Fatalf("gateway template params = %v, want only apiKey", params)
	}
	tplID := stringField(t, tpl, "id")
	code, plaintext := tokenAPICreateCode(t, env, "网关授权码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{{
		"codeId": codeID,
		"params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"},
	}}); res.status != http.StatusOK {
		t.Fatalf("apply gateway template status = %d body %s", res.status, res.body)
	}
	conn := wsDial(t, env)
	wsHello(t, conn, plaintext, "gw-device-0001", "gw-secret-0001", "GW Mac", "macOS")
	_ = wsReadType(t, conn, "welcome")
	wsSend(t, conn, map[string]any{"type": "usage.query", "id": "gw1", "params": map[string]any{"period": "7d"}})
	usage := wsReadType(t, conn, "usage.result")
	data := usage["data"].(map[string]any)
	if data["period"] != "7d" {
		t.Fatalf("gateway usage period = %v", data["period"])
	}
	assertTokenAPIUsageRequestedModel(t, data)
	rest := env.do(t, http.MethodPost, "/api/token-api/magpie/usage",
		`{"apiKey":"sk-magpie-key-aaa-aaaaaa","period":"30d"}`, nil)
	if rest.status != http.StatusOK {
		t.Fatalf("gateway REST usage status = %d body %s", rest.status, rest.body)
	}
}

// A legacy flat template whose routes point at a non-hosted Magpie origin
// infers that origin for gateway usage without requiring a server section.
func TestTokenAPILegacyFlatTemplateInfersGatewayOrigin(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		// Global client points at another Magpie instance; an fde2e-style flat
		// template must still use its own origin's gateway endpoint.
		c.Magpie = magpie.New("http://127.0.0.1:1", "web-key")
	})
	suffix := randomSuffix(t)
	username := "lg" + suffix
	password := "token api legacy gateway 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	authority := strings.TrimPrefix(magpieSrv.URL, "http://")
	legacy := `{"listen":"127.0.0.1:18899","apiKey":"{{apiKey}}","injectHeaders":{"X-API-Key":"{{apiKey}}"},"routes":[{"id":"direct","server":"` + authority + `","kind":"direct"}]}`
	res := env.do(t, http.MethodPost, "/api/token-api/templates",
		`{"name":"旧版网关模板","body":`+mustJSONString(legacy)+`}`, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create legacy template status = %d body %s", res.status, res.body)
	}
	tplID := stringField(t, objectField(t, decode(t, res.body), "template"), "id")
	code, _ := tokenAPICreateCode(t, env, "旧版网关码", 3)
	codeID := stringField(t, code, "id")
	if res := tokenAPIApply(t, env, tplID, []map[string]any{{
		"codeId": codeID,
		"params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"},
	}}); res.status != http.StatusOK {
		t.Fatalf("apply legacy template status = %d body %s", res.status, res.body)
	}
	rest := env.do(t, http.MethodPost, "/api/token-api/magpie/usage",
		`{"apiKey":"sk-magpie-key-aaa-aaaaaa","period":"7d"}`, nil)
	if rest.status != http.StatusOK {
		t.Fatalf("legacy inferred gateway status = %d (body %s)", rest.status, rest.body)
	}
	if decode(t, rest.body)["period"] != "7d" {
		t.Fatalf("legacy gateway period = %v", decode(t, rest.body)["period"])
	}
}
