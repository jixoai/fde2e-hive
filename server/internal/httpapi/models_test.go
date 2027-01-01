package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func modelsEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
	})
}

func modelsToken(t *testing.T, env *testEnv, scopes ...string) string {
	t.Helper()
	quoted := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		quoted = append(quoted, fmt.Sprintf("%q", scope))
	}
	res := env.do(t, http.MethodPost, "/api/tokens",
		fmt.Sprintf(`{"name":"models-test","scopes":[%s]}`, strings.Join(quoted, ",")), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create models token status = %d, body %s", res.status, res.body)
	}
	return stringField(t, decode(t, res.body), "token")
}

// modelsDoDevice sends a machine token plus the plaintext device secret.
func modelsDoDevice(t *testing.T, env *testEnv, method, path, body, token, secret string) httpResult {
	t.Helper()
	headers := map[string]string{}
	if secret != "" {
		headers["X-Model-Device-Secret"] = secret
	}
	return doBearerHeaders(t, env, method, path, body, token, headers)
}

func modelsDocBody(name, secretKey, providerID, baseURL, modelID string) string {
	return fmt.Sprintf(`{
		"name":%q,
		"description":"shared model doc",
		"config":{
			"schemaVersion":2,
			"providers":[{
				"id":%q,
				"name":%q,
				"access":{"type":"api-key","ref":"secret:A6API_KEY"},
				"wire":{
					"text":{"type":"openai-chat-completions","baseUrl":%q},
					"image":{"type":"openai-images","baseUrl":%q},
					"video":{"type":"openai-videos","baseUrl":%q,"job":"async"}
				}
			}],
			"models":[
				{"id":%q,"providerId":%q,"kind":"text","capabilities":{"input":["text","image"],"contextWindow":1000000}},
				{"id":"gpt-image-2","providerId":%q,"kind":"image","capabilities":{"input":["text"],"outputFormats":["png"]}},
				{"id":"MiniMax-H3-Max","providerId":%q,"kind":"video","capabilities":{"input":["text"],"durationsSeconds":{"minSeconds":5,"maxSeconds":10}}}
			],
			"routes":{"text":%q,"vision":%q,"image":%q,"video":%q},
			"credentials":{"A6API_KEY":%q}
		}
	}`, name, providerID, providerID, baseURL, baseURL, baseURL,
		modelID, providerID, providerID, providerID,
		providerID+"/"+modelID, providerID+"/"+modelID, providerID+"/gpt-image-2", providerID+"/MiniMax-H3-Max", secretKey)
}

func TestModelsAuthAndScopes(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "md" + suffix
	password := "models auth password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/models/profiles", ""},
		{http.MethodPost, "/api/models/profiles", `{"name":"x","config":{}}`},
		{http.MethodGet, "/api/models/devices", ""},
		{http.MethodPost, "/api/models/devices/register", `{"deviceId":"device-12345678","name":"d","platform":"macOS"}`},
	} {
		res := env.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous status = %d, want 401 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}

	loginOK(t, env, username, password)
	readToken := modelsToken(t, env, "models:read")
	writeToken := modelsToken(t, env, "models:write")

	if res := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		modelsDocBody("ro", "sk-x", "a6api", "https://api.a6api.com/v1", "deepseek-v4.1-flash"), readToken); res.status != http.StatusForbidden {
		t.Fatalf("read token create profile status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":"device-ro-123456","name":"ro","platform":"macOS","secretHash":%q}`, sha256HexOf("ro-secret")), readToken); res.status != http.StatusForbidden {
		t.Fatalf("read token register status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodGet, "/api/models/profiles", "", writeToken); res.status != http.StatusForbidden {
		t.Fatalf("write-only list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/models/profiles", "", nil); res.status != http.StatusOK {
		t.Fatalf("browser list status = %d, want 200 (body %s)", res.status, res.body)
	}
}

func TestModelsProfileDeviceSyncLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "ml" + suffix
	password := "models lifecycle password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	writeToken := modelsToken(t, env, "models:read", "models:write")

	deviceA := "mac-" + suffix + "-a"
	deviceB := "linux-" + suffix + "-b"
	secretA := "device-secret-a-" + suffix
	secretB := "device-secret-b-" + suffix
	for _, dev := range []struct{ id, secret string }{{deviceA, secretA}, {deviceB, secretB}} {
		res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
			fmt.Sprintf(`{"deviceId":%q,"name":%q,"platform":"macOS","appVersion":"0.1.0","secretHash":%q}`,
				dev.id, dev.id+".local", sha256HexOf(dev.secret)), writeToken)
		if res.status != http.StatusOK {
			t.Fatalf("register %s status = %d, body %s", dev.id, res.status, res.body)
		}
	}

	secretKey := "sk-models-secret-" + suffix
	res := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		modelsDocBody("主模型 "+suffix, secretKey, "a6api", "https://api.a6api.com/v1", "deepseek-v4.1-flash"), writeToken)
	if res.status != http.StatusCreated {
		t.Fatalf("create profile status = %d, body %s", res.status, res.body)
	}
	if strings.Contains(string(res.body), secretKey) {
		t.Fatalf("create profile leaked plaintext credential: %s", res.body)
	}
	if !strings.Contains(string(res.body), "••••••••") {
		t.Errorf("create profile response missing credentials mask: %s", res.body)
	}
	profile := objectField(t, decode(t, res.body), "profile")
	profileID := stringField(t, profile, "id")

	list := doBearer(t, env, http.MethodGet, "/api/models/profiles", "", writeToken)
	if list.status != http.StatusOK {
		t.Fatalf("list profiles status = %d, body %s", list.status, list.body)
	}
	if strings.Contains(string(list.body), secretKey) {
		t.Fatalf("list profiles leaked plaintext credential: %s", list.body)
	}
	if !strings.Contains(string(list.body), "••••••••") {
		t.Errorf("list profiles missing mask: %s", list.body)
	}
	var sealedText string
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(encode(secrets_sealed,'escape'),'') FROM model_profiles WHERE id=$1::text::uuid`, profileID,
	).Scan(&sealedText); err != nil {
		t.Fatalf("read sealed secrets: %v", err)
	}
	if sealedText == "" || strings.Contains(sealedText, secretKey) {
		t.Fatalf("secrets_sealed empty or contains plaintext (len=%d)", len(sealedText))
	}

	// Audit rows must not contain credentials or config.
	var auditMeta string
	if err := pool.QueryRow(context.Background(), `
SELECT COALESCE(string_agg(meta::text, ' '), '') FROM audit_events
WHERE target_id = $1 OR meta::text LIKE '%' || $1 || '%'`, profileID).Scan(&auditMeta); err != nil {
		t.Fatalf("read audit rows: %v", err)
	}
	if strings.Contains(auditMeta, secretKey) || strings.Contains(auditMeta, "https://api.a6api.com") {
		t.Errorf("audit rows leaked config/credential: %s", auditMeta)
	}

	// Select on A; A sync gets plaintext activeProfile, B still has none active.
	sel := modelsDoDevice(t, env, http.MethodPost, "/api/models/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken, secretA)
	if sel.status != http.StatusOK {
		t.Fatalf("select profile status = %d, body %s", sel.status, sel.body)
	}
	syncA := modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+deviceA+"/sync?wait=0", "", writeToken, secretA)
	if syncA.status != http.StatusOK {
		t.Fatalf("sync A status = %d, body %s", syncA.status, syncA.body)
	}
	if !strings.Contains(string(syncA.body), secretKey) {
		t.Fatalf("sync A missing plaintext active credentials: %s", syncA.body)
	}
	syncBody := decode(t, syncA.body)
	revA := int64(numberField(t, syncBody, "revision"))
	active := objectField(t, syncBody, "activeProfile")
	if stringField(t, active, "id") != profileID {
		t.Fatalf("active profile id = %s, want %s", stringField(t, active, "id"), profileID)
	}
	activeCreds := objectField(t, objectField(t, active, "config"), "credentials")
	if activeCreds["A6API_KEY"] != secretKey {
		t.Fatalf("active credential = %v, want plaintext %s", activeCreds["A6API_KEY"], secretKey)
	}
	profilesRaw, _ := syncBody["profiles"].([]any)
	if len(profilesRaw) == 0 {
		t.Fatalf("sync profiles missing: %s", syncA.body)
	}
	profilesCreds := objectField(t, objectField(t, profilesRaw[0].(map[string]any), "config"), "credentials")
	if profilesCreds["A6API_KEY"] != "••••••••" {
		t.Errorf("sync profiles credential = %v, want mask", profilesCreds["A6API_KEY"])
	}
	// Active config is a valid Keel-normalized model doc.
	routes := objectField(t, objectField(t, active, "config"), "routes")
	if stringField(t, routes, "text") != "a6api/deepseek-v4.1-flash" || stringField(t, routes, "vision") != "a6api/deepseek-v4.1-flash" {
		t.Errorf("active routes = %v", routes)
	}

	// Update (omitted credentials keeps key; masked keeps; new key overwrites).
	upd := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+profileID, fmt.Sprintf(`{
		"config":{
			"schemaVersion":2,
			"providers":[{"id":"a6api","access":{"type":"api-key","ref":"secret:A6API_KEY"},
			  "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v2"}}}],
			"models":[{"id":"deepseek-v4.1-flash","providerId":"a6api","kind":"text","capabilities":{"input":["text","image"]}}],
			"routes":{"text":"a6api/deepseek-v4.1-flash","vision":"a6api/deepseek-v4.1-flash"}
		}
	}`), writeToken)
	if upd.status != http.StatusOK {
		t.Fatalf("update keeping credentials status = %d, body %s", upd.status, upd.body)
	}
	updProfile := objectField(t, decode(t, upd.body), "profile")
	if v := numberField(t, updProfile, "version"); v != 2 {
		t.Errorf("updated version = %v, want 2", v)
	}
	if strings.Contains(string(upd.body), secretKey) {
		t.Fatalf("update leaked plaintext credential: %s", upd.body)
	}
	// Device B now sees updated shared doc and can get secret via sync after selecting.
	selB := modelsDoDevice(t, env, http.MethodPost, "/api/models/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken, secretB)
	if selB.status != http.StatusOK {
		t.Fatalf("select B status = %d, body %s", selB.status, selB.body)
	}
	syncB := modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+deviceB+"/sync?wait=0", "", writeToken, secretB)
	if syncB.status != http.StatusOK {
		t.Fatalf("sync B status = %d, body %s", syncB.status, syncB.body)
	}
	if !strings.Contains(string(syncB.body), "https://api.a6api.com/v2") || !strings.Contains(string(syncB.body), secretKey) {
		t.Fatalf("sync B missing updated shared config or kept credential: %s", syncB.body)
	}

	// Copy to device A: device-private; B keeps shared.
	copyRes := modelsDoDevice(t, env, http.MethodPost, "/api/models/profiles/"+profileID+"/copy",
		fmt.Sprintf(`{"deviceId":%q,"name":"A 私有 %s"}`, deviceA, suffix), writeToken, secretA)
	if copyRes.status != http.StatusCreated {
		t.Fatalf("copy status = %d, body %s", copyRes.status, copyRes.body)
	}
	copied := objectField(t, decode(t, copyRes.body), "profile")
	if stringField(t, copied, "scope") != "device" || stringField(t, copied, "deviceId") != deviceA {
		t.Errorf("copy scope/device = %s/%s", stringField(t, copied, "scope"), stringField(t, copied, "deviceId"))
	}
	copyID := stringField(t, copied, "id")
	if res := doBearer(t, env, http.MethodGet, "/api/models/profiles/"+copyID, "", writeToken); res.status != http.StatusNotFound {
		t.Errorf("device B read A copy (no deviceId) status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := modelsDoDevice(t, env, http.MethodPost, "/api/models/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, copyID), writeToken, secretB); res.status != http.StatusNotFound {
		t.Errorf("device B select A copy status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Other account isolation.
	otherEnv := modelsEnv(t, pool)
	otherUser := "mo" + suffix
	otherPass := "models other password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: otherPass})
	loginOK(t, otherEnv, otherUser, otherPass)
	otherToken := modelsToken(t, otherEnv, "models:read", "models:write")
	if res := doBearer(t, otherEnv, http.MethodGet, "/api/models/profiles/"+profileID, "", otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account get status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, otherEnv, http.MethodPut, "/api/models/profiles/"+profileID, `{"name":"hijack"}`, otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account update status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, otherEnv, http.MethodPost, "/api/models/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account select status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Online presence.
	devices := doBearer(t, env, http.MethodGet, "/api/models/devices", "", writeToken)
	if devices.status != http.StatusOK {
		t.Fatalf("list devices status = %d, body %s", devices.status, devices.body)
	}
	if got := len(arrayField(t, decode(t, devices.body), "items")); got != 2 {
		t.Fatalf("device count = %d, want 2", got)
	}
	if res := modelsDoDevice(t, env, http.MethodPost, "/api/models/devices/"+deviceA+"/offline", "", writeToken, secretA); res.status != http.StatusOK {
		t.Fatalf("offline status = %d, body %s", res.status, res.body)
	}
	devices2 := decode(t, doBearer(t, env, http.MethodGet, "/api/models/devices", "", writeToken).body)
	for _, raw := range devices2["items"].([]any) {
		d := raw.(map[string]any)
		if d["deviceId"] == deviceA && d["online"] != false {
			t.Errorf("offline device %s online = %v, want false", deviceA, d["online"])
		}
	}

	// Delete copy -> device active profile cleared.
	if res := modelsDoDevice(t, env, http.MethodDelete, "/api/models/profiles/"+copyID+"?deviceId="+deviceA, "", writeToken, secretA); res.status != http.StatusOK {
		t.Fatalf("delete copy status = %d, body %s", res.status, res.body)
	}
	syncA2 := decode(t, modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+deviceA+"/sync?wait=0", "", writeToken, secretA).body)
	if syncA2["activeProfile"] != nil {
		t.Errorf("A active profile after copy delete = %v, want null", syncA2["activeProfile"])
	}
	_ = revA
}

func TestModelsLongPollDeliversChange(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "mp" + suffix
	password := "models poll password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := modelsToken(t, env, "models:read", "models:write")
	device := "poll-" + suffix
	secret := "poll-secret-" + suffix
	if res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"poll","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), token); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	created := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		`{"name":"poll-profile","config":{"schemaVersion":2,"providers":[],"models":[],"routes":{"text":"deepseek:deepseek-v4.1-flash"}}}`, token)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", created.status, created.body)
	}
	profileID := stringField(t, objectField(t, decode(t, created.body), "profile"), "id")
	initial := decode(t, modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+device+"/sync?wait=0", "", token, secret).body)
	rev := int64(numberField(t, initial, "revision"))

	type result struct {
		status int
		body   []byte
		took   time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		req, _ := http.NewRequest(http.MethodGet,
			env.server.URL+fmt.Sprintf("/api/models/devices/%s/sync?revision=%d&wait=5", device, rev), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Model-Device-Secret", secret)
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			done <- result{status: 0, body: []byte(err.Error()), took: time.Since(start)}
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		done <- result{status: resp.StatusCode, body: data, took: time.Since(start)}
	}()
	time.Sleep(250 * time.Millisecond)
	up := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+profileID,
		`{"config":{"schemaVersion":2,"providers":[],"models":[],"routes":{"text":"openai:gpt-5"}}}`, token)
	if up.status != http.StatusOK {
		t.Fatalf("update status = %d, body %s", up.status, up.body)
	}
	select {
	case res := <-done:
		if res.status != http.StatusOK {
			t.Fatalf("long-poll status = %d, body %s", res.status, res.body)
		}
		if res.took > 4*time.Second {
			t.Errorf("long-poll took %v, expected wake soon after update", res.took)
		}
		var body map[string]any
		if err := json.Unmarshal(res.body, &body); err != nil {
			t.Fatalf("decode poll body: %v", err)
		}
		if body["changed"] != true {
			t.Errorf("poll changed = %v, want true", body["changed"])
		}
		if int64(numberField(t, body, "revision")) <= rev {
			t.Errorf("poll revision = %v, want > %d", body["revision"], rev)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("long-poll did not return in time")
	}

	cur := int64(numberField(t, decode(t, modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+device+"/sync?wait=0", "", token, secret).body), "revision"))
	start := time.Now()
	idle := modelsDoDevice(t, env, http.MethodGet, fmt.Sprintf("/api/models/devices/%s/sync?revision=%d&wait=1", device, cur), "", token, secret)
	if idle.status != http.StatusOK {
		t.Fatalf("idle long-poll status = %d, body %s", idle.status, idle.body)
	}
	if time.Since(start) < 900*time.Millisecond {
		t.Errorf("idle long-poll returned too early: %v", time.Since(start))
	}
	if decode(t, idle.body)["changed"] != false {
		t.Errorf("idle long-poll changed = %v, want false", decode(t, idle.body)["changed"])
	}
}

func TestModelsDeviceSecretIsolation(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "mi" + suffix
	password := "models isolation password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	rwToken := modelsToken(t, env, "models:read", "models:write")

	deviceA := "iso-" + suffix + "-a"
	deviceB := "iso-" + suffix + "-b"
	secretA := "secret-a-" + suffix
	secretB := "secret-b-" + suffix
	for _, dev := range []struct{ id, secret string }{{deviceA, secretA}, {deviceB, secretB}} {
		res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
			fmt.Sprintf(`{"deviceId":%q,"name":%q,"platform":"macOS","secretHash":%q}`,
				dev.id, dev.id+".local", sha256HexOf(dev.secret)), rwToken)
		if res.status != http.StatusOK {
			t.Fatalf("register %s status = %d, body %s", dev.id, res.status, res.body)
		}
	}
	secretKey := "sk-private-" + suffix
	sharedRes := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		modelsDocBody("shared-"+suffix, secretKey, "a6api", "https://api.a6api.com/v1", "deepseek-v4.1-flash"), rwToken)
	if sharedRes.status != http.StatusCreated {
		t.Fatalf("create shared profile status = %d, body %s", sharedRes.status, sharedRes.body)
	}
	sharedID := stringField(t, objectField(t, decode(t, sharedRes.body), "profile"), "id")
	copyRes := modelsDoDevice(t, env, http.MethodPost, "/api/models/profiles/"+sharedID+"/copy",
		fmt.Sprintf(`{"deviceId":%q,"name":"A 私有"}`, deviceA), rwToken, secretA)
	if copyRes.status != http.StatusCreated {
		t.Fatalf("device A copy status = %d, body %s", copyRes.status, copyRes.body)
	}
	copyID := stringField(t, objectField(t, decode(t, copyRes.body), "profile"), "id")
	if res := modelsDoDevice(t, env, http.MethodPost, "/api/models/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, sharedID), rwToken, secretA); res.status != http.StatusOK {
		t.Fatalf("device A select status = %d, body %s", res.status, res.body)
	}

	// Machine list without deviceId only returns shared profiles.
	noDeviceList := doBearer(t, env, http.MethodGet, "/api/models/profiles", "", rwToken)
	if noDeviceList.status != http.StatusOK {
		t.Fatalf("machine list without deviceId status = %d, body %s", noDeviceList.status, noDeviceList.body)
	}
	if !strings.Contains(string(noDeviceList.body), sharedID) {
		t.Errorf("machine list without deviceId missing shared profile: %s", noDeviceList.body)
	}
	if strings.Contains(string(noDeviceList.body), copyID) {
		t.Errorf("machine list without deviceId leaked device-private profile: %s", noDeviceList.body)
	}

	cases := []struct{ name, method, path, body string }{
		{"list", http.MethodGet, "/api/models/profiles?deviceId=" + deviceA, ""},
		{"get", http.MethodGet, "/api/models/profiles/" + copyID + "?deviceId=" + deviceA, ""},
		{"update", http.MethodPut, "/api/models/profiles/" + copyID + "?deviceId=" + deviceA, `{"name":"hijack"}`},
		{"delete", http.MethodDelete, "/api/models/profiles/" + copyID + "?deviceId=" + deviceA, ""},
		{"select", http.MethodPost, "/api/models/devices/" + deviceA + "/active-profile",
			fmt.Sprintf(`{"profileId":%q}`, sharedID)},
		{"sync", http.MethodGet, "/api/models/devices/" + deviceA + "/sync?wait=0", ""},
		{"heartbeat", http.MethodPost, "/api/models/devices/" + deviceA + "/heartbeat", ""},
		{"offline", http.MethodPost, "/api/models/devices/" + deviceA + "/offline", ""},
		{"copy", http.MethodPost, "/api/models/profiles/" + sharedID + "/copy",
			fmt.Sprintf(`{"deviceId":%q,"name":"hijack"}`, deviceA)},
	}
	for _, cred := range []struct{ name, secret string }{
		{"no-secret", ""},
		{"other-device-secret", secretB},
		{"wrong-secret", "wrong-" + suffix},
	} {
		for _, tc := range cases {
			res := modelsDoDevice(t, env, tc.method, tc.path, tc.body, rwToken, cred.secret)
			if res.status != http.StatusNotFound {
				t.Errorf("%s with %s status = %d, want 404 (body %s)", tc.name, cred.name, res.status, res.body)
			}
		}
	}
	// Device A with its own secret works.
	if res := modelsDoDevice(t, env, http.MethodGet, "/api/models/devices/"+deviceA+"/sync?wait=0", "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A own sync status = %d, want 200 (body %s)", res.status, res.body)
	}
	// Browser owner without secret works.
	if res := env.do(t, http.MethodGet, "/api/models/profiles?deviceId="+deviceA, "", nil); res.status != http.StatusOK {
		t.Errorf("browser list device A status = %d, want 200 (body %s)", res.status, res.body)
	}
	// Registration with a different secretHash for an existing deviceId is 404.
	if res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"hijack","platform":"macOS","secretHash":%q}`, deviceA, sha256HexOf("attacker")), rwToken); res.status != http.StatusNotFound {
		t.Errorf("re-register hijack status = %d, want 404 (body %s)", res.status, res.body)
	}
	// Devices list never leaks secret_hash.
	devices := doBearer(t, env, http.MethodGet, "/api/models/devices", "", rwToken)
	if strings.Contains(string(devices.body), sha256HexOf(secretA)) || strings.Contains(string(devices.body), "secret") {
		t.Errorf("devices list leaked secret material: %s", devices.body)
	}
}

func TestModelsCredentialLifecycleAndWriteOnlyGuard(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "mc" + suffix
	password := "models cred password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := modelsToken(t, env, "models:read", "models:write")

	create := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		modelsDocBody("creds", "sk-one-"+suffix, "a6api", "https://api.a6api.com/v1", "deepseek-v4.1-flash"), token)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	id := stringField(t, objectField(t, decode(t, create.body), "profile"), "id")

	// Mask keeps existing key: update config omitting credentials.
	keep := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+id, fmt.Sprintf(`{
		"config":{
			"schemaVersion":2,
			"providers":[{"id":"a6api","access":{"type":"api-key","ref":"secret:A6API_KEY"},
			  "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v1"}}}],
			"models":[{"id":"deepseek-v4.1-flash","providerId":"a6api","kind":"text","capabilities":{"input":["text","image"]}}],
			"routes":{"text":"a6api/deepseek-v4.1-flash","vision":"a6api/deepseek-v4.1-flash"}
		}
	}`), token)
	if keep.status != http.StatusOK {
		t.Fatalf("keep update status = %d, body %s", keep.status, keep.body)
	}
	// Delete a credential while provider still references it -> 400 validation.
	delMissing := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+id, `{
		"config":{
			"schemaVersion":2,
			"providers":[{"id":"a6api","access":{"type":"api-key","ref":"secret:A6API_KEY"},
			  "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v1"}}}],
			"models":[],
			"credentials":{"A6API_KEY":null}
		}
	}`, token)
	if delMissing.status != http.StatusBadRequest {
		t.Fatalf("delete referenced credential status = %d, want 400 (body %s)", delMissing.status, delMissing.body)
	}
	// Overwrite key via mask-free new value; sync shows new value.
	overwrite := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+id, fmt.Sprintf(`{
		"config":{
			"schemaVersion":2,
			"providers":[{"id":"a6api","access":{"type":"api-key","ref":"secret:A6API_KEY"},
			  "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v1"}}}],
			"models":[],
			"credentials":{"A6API_KEY":"sk-two-%s"}
		}
	}`, suffix), token)
	if overwrite.status != http.StatusOK {
		t.Fatalf("overwrite status = %d, body %s", overwrite.status, overwrite.body)
	}
	if strings.Contains(string(overwrite.body), "sk-two-") {
		t.Fatalf("overwrite leaked credential: %s", overwrite.body)
	}
	// Clear all credentials when no provider references them.
	clear := doBearer(t, env, http.MethodPut, "/api/models/profiles/"+id, `{
		"config":{"schemaVersion":2,"providers":[],"models":[],"credentials":null}
	}`, token)
	if clear.status != http.StatusOK {
		t.Fatalf("clear status = %d, body %s", clear.status, clear.body)
	}
	if strings.Contains(string(clear.body), "credentials") {
		t.Errorf("cleared credentials still present in response: %s", clear.body)
	}
	// Invalid model document is rejected with 400.
	bad := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		`{"name":"bad","config":{"schemaVersion":1,"providers":[],"models":[]}}`, token)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("bad doc status = %d, want 400 (body %s)", bad.status, bad.body)
	}
}

func TestModelsWebSocketRevisionNotify(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	username := "mw" + suffix
	password := "models ws password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := modelsToken(t, env, "models:read", "models:write")
	device := "ws-" + suffix
	secret := "ws-secret-" + suffix
	if res := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"ws","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), token); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/models/ws?deviceId=" + device

	dial := func(deviceSecret, bearer string) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		header := http.Header{"X-Model-Device-Secret": []string{deviceSecret}}
		if bearer != "" {
			header.Set("Authorization", "Bearer "+bearer)
		}
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	}
	// No token and no cookie -> 401.
	if _, resp, err := dial(secret, ""); err == nil {
		t.Fatal("ws without auth accepted")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ws no-auth status = %v, want 401", resp)
	}
	// Wrong secret -> 404.
	if _, resp, err := dial("wrong-secret", token); err == nil {
		t.Fatal("ws with wrong secret accepted")
	} else if resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("ws wrong-secret status = %v, want 404", resp)
	}
	// Read-only token without models:write can still subscribe.
	readToken := modelsToken(t, env, "models:read")
	conn, _, err := dial(secret, readToken)
	if err != nil {
		t.Fatalf("ws dial with read token: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })

	readMsg := func() map[string]any {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, data, readErr := conn.Read(ctx)
		if readErr != nil {
			t.Fatalf("read ws: %v", readErr)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("decode ws message: %v", err)
		}
		return out
	}
	first := readMsg()
	if first["type"] != "revision" {
		t.Fatalf("first ws message = %v, want revision", first)
	}
	initialRev := int64(numberField(t, first, "revision"))

	// Trigger a revision bump through a profile create.
	created := doBearer(t, env, http.MethodPost, "/api/models/profiles",
		`{"name":"ws-profile","config":{"schemaVersion":2,"providers":[],"models":[]}}`, token)
	if created.status != http.StatusCreated {
		t.Fatalf("create profile status = %d, body %s", created.status, created.body)
	}
	next := readMsg()
	if next["type"] != "revision" {
		t.Fatalf("next ws message = %v, want revision", next)
	}
	if int64(numberField(t, next, "revision")) <= initialRev {
		t.Fatalf("ws revision = %v, want > %d", next["revision"], initialRev)
	}
	if _, hasConfig := next["config"]; hasConfig {
		t.Fatalf("ws message must not carry config: %v", next)
	}
}

// A-axis P1-9 regression: /api/models/ws enforces capability, app state and
// cookie audience just like the REST models surface (it bypasses middleware).
func TestModelsWebSocketEnforcesGateCapabilityAndAudience(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)

	// 1. Internal account lacking models:read capability -> 403 even with a
	// models:read PAT scope (capability is checked before data access).
	noCapName := "mwnc" + suffix
	noCapPass := "models ws no capability 123"
	noCapID := seedAccount(t, pool, accountSeed{Username: noCapName, Password: noCapPass})
	noCapToken := "hive_pat_models_ws_" + suffix
	seedPAT(t, pool, noCapID, noCapToken, "{models:read}")
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/models/ws?deviceId=ws-neg-device-" + suffix
	dial := func(header http.Header) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	}
	if _, resp, err := dial(http.Header{
		"Authorization":         []string{"Bearer " + noCapToken},
		"X-Model-Device-Secret": []string{"neg-device-secret"},
	}); err == nil {
		t.Fatal("ws without models:read capability accepted")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws without capability status = %v, want 403", resp)
	}

	// 2. External account with models:read capability is refused because the
	// models app is internal_only (status x realm matrix).
	extName := "mwext" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: "models ws external 123", Realm: "external"})
	grantCapability(t, pool, extID, "models:read", nil)
	extToken := "hive_pat_models_ext_" + suffix
	seedPAT(t, pool, extID, extToken, "{models:read}")
	if _, resp, err := dial(http.Header{
		"Authorization":         []string{"Bearer " + extToken},
		"X-Model-Device-Secret": []string{"neg-device-secret"},
	}); err == nil {
		t.Fatal("ws external onto internal_only models app accepted")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws external status = %v, want 403", resp)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'app.access.denied' AND result = 'failed' AND meta->>'appKey' = 'models'`, extID); n == 0 {
		t.Error("models ws external denial wrote no app.access.denied failed audit")
	}

	// 3. A hive-audience admin browser cookie is not an accounts session and is
	// refused on the standalone WS with the same audience boundary.
	adminName := "mwadm" + suffix
	adminPass := "models ws admin 123"
	seedAdminAccount(t, pool, adminName, adminPass)
	loginOK(t, env, adminName, adminPass)
	cookie := sessionCookie(t, env, adminName, adminPass)
	if _, resp, err := dial(http.Header{
		"Cookie":                []string{session.CookieName + "=" + cookie},
		"X-Model-Device-Secret": []string{"neg-device-secret"},
	}); err == nil {
		t.Fatal("ws with hive-audience cookie accepted")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws hive audience status = %v, want 403", resp)
	} else {
		// ensure the refusal is the audience gate, not a missing capability/app
	}
}

// /api/models/ws is mounted outside mustChangeGate; its standalone gate must
// share the same exemption predicate: a must_change AI employee's
// attachment-issued Bearer token passes (like HTTP and like the same token's
// token-login cookie session), while a self-service PAT of the same account
// stays 403 E_PASSWORD_CHANGE_REQUIRED.
func TestModelsWebSocketMustChangeExemptsAttachmentBearer(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	password := "models ws mustchange 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = true WHERE id = $1::uuid`, agentID); err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}
	for _, slug := range []string{"models:read", "models:write"} {
		grantCapability(t, pool, agentID, slug, nil)
	}
	mentorID := seedAccount(t, pool, accountSeed{Username: "mntws" + suffix, Password: password})
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("attachment create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	issue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"models:read", "models:write"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue attachment token status = %d, body %s", issue.status, issue.body)
	}
	attachmentBearer := stringField(t, decode(t, issue.body), "token")

	device := "ws-mc-" + suffix
	secret := "ws-mc-secret-" + suffix
	register := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"ws-mc","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), attachmentBearer)
	if register.status != http.StatusOK {
		t.Fatalf("mustChange attachment bearer register status = %d, body %s", register.status, register.body)
	}

	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/models/ws?deviceId=" + device
	dial := func(header http.Header) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	}

	// 1. Attachment Bearer (must_change AI employee) passes the WS gate.
	conn, _, err := dial(http.Header{
		"Authorization":         []string{"Bearer " + attachmentBearer},
		"X-Model-Device-Secret": []string{secret},
	})
	if err != nil {
		t.Fatalf("ws dial with mustChange attachment bearer: %v", err)
	}
	readCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, data, readErr := conn.Read(readCtx)
	cancel()
	_ = conn.CloseNow()
	if readErr != nil {
		t.Fatalf("read ws first message with attachment bearer: %v", readErr)
	}
	var first map[string]any
	if err := json.Unmarshal(data, &first); err != nil || first["type"] != "revision" {
		t.Fatalf("ws first message with attachment bearer = %s, want revision", data)
	}

	// 2. A self-service PAT of the SAME must_change AI employee stays gated.
	selfPAT := "hive_ws_self_mc_" + suffix
	seedPAT(t, pool, agentID, selfPAT, "{models:read}")
	if _, resp, err := dial(http.Header{
		"Authorization":         []string{"Bearer " + selfPAT},
		"X-Model-Device-Secret": []string{secret},
	}); err == nil {
		t.Fatal("ws with mustChange self-service PAT accepted")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws mustChange self-service PAT status = %v, want 403", resp)
	}

	// 3. URL-token identity built from the same attachment token passes via
	// X-Hive-Token ONLY on the accounts host (browser identity audience
	// boundary, same as cookie sessions).
	accountsDial := func(header http.Header) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header, Host: "account.fde2e.com"})
	}
	// Hive host URL token is refused 403 (wrong session audience + audit).
	if _, resp, err := dial(http.Header{
		"X-Hive-Token":          []string{attachmentBearer},
		"X-Model-Device-Secret": []string{secret},
	}); err == nil {
		t.Fatal("ws with URL token on hive host accepted")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws hive-host URL token status = %v, want 403", resp)
	}
	conn, _, err = accountsDial(http.Header{
		"X-Hive-Token":          []string{attachmentBearer},
		"X-Model-Device-Secret": []string{secret},
	})
	if err != nil {
		t.Fatalf("ws dial with url token: %v", err)
	}
	readCtx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	_, data, readErr = conn.Read(readCtx2)
	cancel2()
	_ = conn.CloseNow()
	if readErr != nil {
		t.Fatalf("read ws first message with url token: %v", readErr)
	}
	if err := json.Unmarshal(data, &first); err != nil || first["type"] != "revision" {
		t.Fatalf("ws first message with url token = %s, want revision", data)
	}
	// 4. An invalid X-Hive-Token fails closed even when the valid attachment
	// Bearer header is also present (URL token wins and does not fall through).
	badConn, resp, badErr := dial(http.Header{
		"X-Hive-Token":          []string{"hive_invalid_ws_token"},
		"Authorization":         []string{"Bearer " + attachmentBearer},
		"X-Model-Device-Secret": []string{secret},
	})
	if badErr == nil {
		_ = badConn.CloseNow()
		t.Fatal("ws with invalid X-Hive-Token accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ws invalid X-Hive-Token status = %v, want 401", resp)
	}
}

// TestModelsWebSocketRechecksCredential pins the WS periodic credential
// recheck (P3-11): an accepted socket closes once its credential (URL token or
// cookie session) is revoked/deleted; valid credentials keep the socket open.
func TestModelsWebSocketRechecksCredential(t *testing.T) {
	pool := requireDatabase(t)
	env := modelsEnv(t, pool)
	suffix := randomSuffix(t)
	password := "models ws recheck 123"
	_, _, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	for _, slug := range []string{"models:read", "models:write"} {
		grantCapability(t, pool, agentID, slug, nil)
	}
	mentorID := seedAccount(t, pool, accountSeed{Username: "mntr" + suffix, Password: password})
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, "adt"+suffix, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("attachment create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	issue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"models:read", "models:write"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue token status = %d, body %s", issue.status, issue.body)
	}
	issueBody := decode(t, issue.body)
	plain := stringField(t, issueBody, "token")
	tokenID := stringField(t, objectField(t, objectField(t, issueBody, "attachment"), "token"), "id")

	device := "ws-rc-" + suffix
	secret := "ws-rc-secret-" + suffix
	register := doBearer(t, env, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"ws-rc","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), plain)
	if register.status != http.StatusOK {
		t.Fatalf("register device status = %d, body %s", register.status, register.body)
	}

	prev := httpapi.SetModelsWSRecheckInterval(80 * time.Millisecond)
	t.Cleanup(func() { httpapi.SetModelsWSRecheckInterval(prev) })

	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/models/ws?deviceId=" + device
	dial := func() (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			Host: "account.fde2e.com",
			HTTPHeader: http.Header{
				"X-Hive-Token":          []string{plain},
				"X-Model-Device-Secret": []string{secret},
			},
		})
	}
	conn, _, err := dial()
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.CloseNow()
	readCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, data, readErr := conn.Read(readCtx)
	cancel()
	if readErr != nil {
		t.Fatalf("read first message: %v", readErr)
	}
	var first map[string]any
	if err := json.Unmarshal(data, &first); err != nil || first["type"] != "revision" {
		t.Fatalf("first message = %s, want revision", data)
	}
	// Multiple recheck ticks while the token is valid: socket stays open.
	time.Sleep(350 * time.Millisecond)
	quietCtx, quietCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, _, quietErr := conn.Read(quietCtx)
	quietCancel()
	if quietErr == nil {
		t.Fatal("unexpected message while idle")
	}
	if !errors.Is(quietErr, context.DeadlineExceeded) {
		t.Fatalf("socket closed while credential still valid: %v", quietErr)
	}

	// Revoke the token: the next recheck closes the socket (read error).
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET revoked_at = now() WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	closedCtx, closedCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closedCancel()
	if _, _, err := conn.Read(closedCtx); err == nil {
		t.Fatal("ws socket stayed open after token revoked")
	}
}
