package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

func diveEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
	})
}

func diveToken(t *testing.T, env *testEnv, scopes ...string) string {
	t.Helper()
	quoted := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		quoted = append(quoted, fmt.Sprintf("%q", scope))
	}
	res := env.do(t, http.MethodPost, "/api/tokens",
		fmt.Sprintf(`{"name":"dive-test","scopes":[%s]}`, strings.Join(quoted, ",")), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create dive token status = %d, body %s", res.status, res.body)
	}
	return stringField(t, decode(t, res.body), "token")
}

func doBearer(t *testing.T, env *testEnv, method, path, body, token string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, env.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build bearer request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func TestDiveAuthAndScopes(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dv" + suffix
	password := "dive auth password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})

	// Anonymous requests are refused by the fail-closed session gate.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/dive/profiles", ""},
		{http.MethodPost, "/api/dive/profiles", `{"name":"x","config":{}}`},
		{http.MethodGet, "/api/dive/devices", ""},
		{http.MethodPost, "/api/dive/devices/register", `{"deviceId":"device-12345678","name":"d","platform":"macOS"}`},
	} {
		res := env.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous status = %d, want 401 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}

	loginOK(t, env, username, password)
	readToken := diveToken(t, env, "dive:read")
	writeToken := diveToken(t, env, "dive:write")

	// Read scope cannot create profiles or register devices.
	if res := doBearer(t, env, http.MethodPost, "/api/dive/profiles",
		`{"name":"ro","config":{"provider":"openai:gpt-6-luna"}}`, readToken); res.status != http.StatusForbidden {
		t.Fatalf("read token create profile status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		`{"deviceId":"device-ro-123456","name":"ro","platform":"macOS"}`, readToken); res.status != http.StatusForbidden {
		t.Fatalf("read token register status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Write scope still needs read for list; browser session covers both.
	if res := doBearer(t, env, http.MethodGet, "/api/dive/profiles", "", writeToken); res.status != http.StatusForbidden {
		t.Fatalf("write-only list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/dive/profiles", "", nil); res.status != http.StatusOK {
		t.Fatalf("browser list status = %d, want 200 (body %s)", res.status, res.body)
	}
}

func TestDiveProfileDeviceSyncLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dl" + suffix
	password := "dive lifecycle password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	writeToken := diveToken(t, env, "dive:read", "dive:write")

	deviceA := "mac-" + suffix + "-a"
	deviceB := "linux-" + suffix + "-b"

	// Register two devices for the same account.
	for _, id := range []string{deviceA, deviceB} {
		res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
			fmt.Sprintf(`{"deviceId":%q,"name":%q,"platform":"macOS","appVersion":"0.3.0"}`, id, id+".local"), writeToken)
		if res.status != http.StatusOK {
			t.Fatalf("register %s status = %d, body %s", id, res.status, res.body)
		}
	}

	// Create a shared profile with a secret API key.
	secretKey := "sk-dive-secret-" + suffix
	res := doBearer(t, env, http.MethodPost, "/api/dive/profiles", fmt.Sprintf(`{
		"name":"主配置 %s",
		"description":"shared profile",
		"config":{
			"provider":"openrouter:anthropic/claude-haiku-5.5",
			"decider":"openai:gpt-6-luna",
			"base_urls":{"openrouter":"https://openrouter.ai/api/v1"},
			"api_keys":{"openrouter":%q}
		}
	}`, suffix, secretKey), writeToken)
	if res.status != http.StatusCreated {
		t.Fatalf("create profile status = %d, body %s", res.status, res.body)
	}
	profile := objectField(t, decode(t, res.body), "profile")
	profileID := stringField(t, profile, "id")

	// List must mask the key; DB must not contain the plaintext.
	list := doBearer(t, env, http.MethodGet, "/api/dive/profiles", "", writeToken)
	if list.status != http.StatusOK {
		t.Fatalf("list profiles status = %d, body %s", list.status, list.body)
	}
	if strings.Contains(string(list.body), secretKey) {
		t.Fatalf("list profiles leaked plaintext API key: %s", list.body)
	}
	if !strings.Contains(string(list.body), "••••••••") {
		t.Errorf("list profiles missing mask: %s", list.body)
	}
	var sealedText string
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(encode(secrets_sealed,'escape'),'') FROM dive_profiles WHERE id=$1::text::uuid`, profileID,
	).Scan(&sealedText); err != nil {
		t.Fatalf("read sealed secrets: %v", err)
	}
	if sealedText == "" || strings.Contains(sealedText, secretKey) {
		t.Fatalf("secrets_sealed empty or contains plaintext (len=%d)", len(sealedText))
	}

	// Select the profile on device A; device A sync gets plaintext, device B does not have it active.
	sel := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken)
	if sel.status != http.StatusOK {
		t.Fatalf("select profile status = %d, body %s", sel.status, sel.body)
	}
	syncA := doBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", writeToken)
	if syncA.status != http.StatusOK {
		t.Fatalf("sync A status = %d, body %s", syncA.status, syncA.body)
	}
	if !strings.Contains(string(syncA.body), secretKey) {
		t.Fatalf("sync A missing plaintext active config: %s", syncA.body)
	}
	syncBody := decode(t, syncA.body)
	revA := int64(numberField(t, syncBody, "revision"))
	active := objectField(t, syncBody, "activeProfile")
	if stringField(t, active, "id") != profileID {
		t.Fatalf("active profile id = %s, want %s", stringField(t, active, "id"), profileID)
	}
	activeKeys := objectField(t, objectField(t, active, "config"), "api_keys")
	if activeKeys["openrouter"] != secretKey {
		t.Fatalf("active profile key = %v, want plaintext %s", activeKeys["openrouter"], secretKey)
	}
	profilesRaw, _ := syncBody["profiles"].([]any)
	if len(profilesRaw) == 0 {
		t.Fatalf("sync profiles missing: %s", syncA.body)
	}
	profilesKeys := objectField(t, objectField(t, profilesRaw[0].(map[string]any), "config"), "api_keys")
	if profilesKeys["openrouter"] != "••••••••" {
		t.Errorf("sync profiles key = %v, want mask", profilesKeys["openrouter"])
	}

	// Save (shared) from device A updates version and notifies device B.
	save := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/save-profile", fmt.Sprintf(`{
		"mode":"shared","profileId":%q,
		"config":{
			"provider":"deepseek:deepseek-flash",
			"decider":"local",
			"base_urls":{"deepseek":"https://api.deepseek.com"},
			"api_keys":{"deepseek":"sk-deepseek-%s"}
		}
	}`, profileID, suffix), writeToken)
	if save.status != http.StatusOK {
		t.Fatalf("save shared status = %d, body %s", save.status, save.body)
	}
	savedProfile := objectField(t, decode(t, save.body), "profile")
	if v := numberField(t, savedProfile, "version"); v != 2 {
		t.Errorf("saved version = %v, want 2", v)
	}
	// Omitted api_keys keep existing keys; new key added.
	syncB := doBearer(t, env, http.MethodGet, fmt.Sprintf("/api/dive/devices/%s/sync?revision=%d&wait=0", deviceB, revA), "", writeToken)
	if syncB.status != http.StatusOK {
		t.Fatalf("sync B status = %d, body %s", syncB.status, syncB.body)
	}
	if !strings.Contains(string(syncB.body), "deepseek:deepseek-flash") {
		t.Fatalf("sync B did not see shared update: %s", syncB.body)
	}

	// Select shared profile on B, then save-as-copy from A: B stays on shared.
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken); res.status != http.StatusOK {
		t.Fatalf("select B status = %d, body %s", res.status, res.body)
	}
	copyRes := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/save-profile", fmt.Sprintf(`{
		"mode":"copy","profileId":%q,"name":"%s 专属副本",
		"config":{"provider":"openai:gpt-6-luna","api_keys":{"openai":"sk-openai-%s"}}
	}`, profileID, suffix, suffix), writeToken)
	if copyRes.status != http.StatusOK {
		t.Fatalf("save copy status = %d, body %s", copyRes.status, copyRes.body)
	}
	copyBody := decode(t, copyRes.body)
	copied := objectField(t, copyBody, "profile")
	if stringField(t, copied, "scope") != "device" {
		t.Errorf("copy scope = %s, want device", stringField(t, copied, "scope"))
	}
	if stringField(t, copied, "deviceId") != deviceA {
		t.Errorf("copy deviceId = %s, want %s", stringField(t, copied, "deviceId"), deviceA)
	}
	copyID := stringField(t, copied, "id")

	// Device B cannot read/select A's device-private copy.
	if res := doBearer(t, env, http.MethodGet, "/api/dive/profiles/"+copyID, "", writeToken); res.status != http.StatusNotFound {
		t.Errorf("device B read A copy status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, copyID), writeToken); res.status != http.StatusNotFound {
		t.Errorf("device B select A copy status = %d, want 404 (body %s)", res.status, res.body)
	}
	// Device A sync still returns its private copy, B gets shared (version 2).
	syncA2 := decode(t, doBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", writeToken).body)
	if stringField(t, objectField(t, syncA2, "activeProfile"), "id") != copyID {
		t.Errorf("A active profile = %s, want copy %s", stringField(t, objectField(t, syncA2, "activeProfile"), "id"), copyID)
	}
	syncB2 := decode(t, doBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceB+"/sync?wait=0", "", writeToken).body)
	if stringField(t, objectField(t, syncB2, "activeProfile"), "id") != profileID {
		t.Errorf("B active profile unchanged = %s, want %s", stringField(t, objectField(t, syncB2, "activeProfile"), "id"), profileID)
	}
	if !strings.Contains(string(doBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceB+"/sync?wait=0", "", writeToken).body), "deepseek") {
		t.Errorf("B shared profile changed by copy")
	}

	// Other account cannot see any profile / cannot select on this account's device.
	otherEnv := diveEnv(t, pool)
	otherUser := "do" + suffix
	otherPass := "dive other password 123"
	seedAccount(t, pool, accountSeed{Username: otherUser, Password: otherPass})
	loginOK(t, otherEnv, otherUser, otherPass)
	otherToken := diveToken(t, otherEnv, "dive:read", "dive:write")
	if res := doBearer(t, otherEnv, http.MethodGet, "/api/dive/profiles/"+profileID, "", otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account get status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, otherEnv, http.MethodPost, "/api/dive/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account select status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, otherEnv, http.MethodPut, "/api/dive/profiles/"+profileID,
		`{"name":"hijack"}`, otherToken); res.status != http.StatusNotFound {
		t.Errorf("cross-account update status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Online presence: devices are online after sync, offline after explicit call.
	devices := doBearer(t, env, http.MethodGet, "/api/dive/devices", "", writeToken)
	if devices.status != http.StatusOK {
		t.Fatalf("list devices status = %d, body %s", devices.status, devices.body)
	}
	items, _ := decode(t, devices.body)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("device count = %d, want 2", len(items))
	}
	for _, raw := range items {
		d := raw.(map[string]any)
		if d["online"] != true {
			t.Errorf("device %s online = %v, want true", d["deviceId"], d["online"])
		}
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/offline", "", writeToken); res.status != http.StatusOK {
		t.Fatalf("offline status = %d, body %s", res.status, res.body)
	}
	devices2 := decode(t, doBearer(t, env, http.MethodGet, "/api/dive/devices", "", writeToken).body)
	for _, raw := range devices2["items"].([]any) {
		d := raw.(map[string]any)
		if d["deviceId"] == deviceA && d["online"] != false {
			t.Errorf("offline device %s online = %v, want false", deviceA, d["online"])
		}
	}
	_ = accountID
}

func TestDiveLongPollDeliversChange(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dp" + suffix
	password := "dive poll password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := diveToken(t, env, "dive:read", "dive:write")
	device := "poll-" + suffix
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"poll","platform":"macOS"}`, device), token); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	created := doBearer(t, env, http.MethodPost, "/api/dive/profiles",
		`{"name":"poll-profile","config":{"provider":"openai:gpt-6-luna"}}`, token)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", created.status, created.body)
	}
	profileID := stringField(t, objectField(t, decode(t, created.body), "profile"), "id")
	// Initial sync with revision -1 gets the current revision.
	initial := decode(t, doBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", token).body)
	rev := int64(numberField(t, initial, "revision"))

	// Start a long-poll that should wake when the profile changes.
	type result struct {
		status int
		body   []byte
		took   time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		req, _ := http.NewRequest(http.MethodGet,
			env.server.URL+fmt.Sprintf("/api/dive/devices/%s/sync?revision=%d&wait=5", device, rev), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			done <- result{status: 0, body: []byte(err.Error()), took: time.Since(start)}
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		done <- result{status: resp.StatusCode, body: data, took: time.Since(start)}
	}()
	// Give the long-poll time to subscribe, then update the profile.
	time.Sleep(250 * time.Millisecond)
	up := doBearer(t, env, http.MethodPut, "/api/dive/profiles/"+profileID,
		`{"config":{"provider":"deepseek:deepseek-flash"}}`, token)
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

	// Without changes, wait=1 returns changed=false after ~1s.
	cur := int64(numberField(t, decode(t, doBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", token).body), "revision"))
	start := time.Now()
	idle := doBearer(t, env, http.MethodGet, fmt.Sprintf("/api/dive/devices/%s/sync?revision=%d&wait=1", device, cur), "", token)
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
