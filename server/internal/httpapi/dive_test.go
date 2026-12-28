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
	"unicode/utf8"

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
	return doBearerHeaders(t, env, method, path, body, token, nil)
}

// doDeviceBearer sends a machine token plus the plaintext device secret the
// server hashes and compares against dive_devices.secret_hash.
func doDeviceBearer(t *testing.T, env *testEnv, method, path, body, token, secret string) httpResult {
	t.Helper()
	headers := map[string]string{}
	if secret != "" {
		headers["X-Dive-Device-Secret"] = secret
	}
	return doBearerHeaders(t, env, method, path, body, token, headers)
}

func doBearerHeaders(t *testing.T, env *testEnv, method, path, body, token string, headers map[string]string) httpResult {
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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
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
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})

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
		fmt.Sprintf(`{"deviceId":"device-ro-123456","name":"ro","platform":"macOS","secretHash":%q}`, sha256HexOf("ro-secret")), readToken); res.status != http.StatusForbidden {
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
	accountID := seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	writeToken := diveToken(t, env, "dive:read", "dive:write")

	deviceA := "mac-" + suffix + "-a"
	deviceB := "linux-" + suffix + "-b"
	secretA := "device-secret-a-" + suffix
	secretB := "device-secret-b-" + suffix

	// Register two devices for the same account, each with its own secret hash.
	for _, dev := range []struct{ id, secret string }{{deviceA, secretA}, {deviceB, secretB}} {
		res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
			fmt.Sprintf(`{"deviceId":%q,"name":%q,"platform":"macOS","appVersion":"0.3.0","secretHash":%q}`,
				dev.id, dev.id+".local", sha256HexOf(dev.secret)), writeToken)
		if res.status != http.StatusOK {
			t.Fatalf("register %s status = %d, body %s", dev.id, res.status, res.body)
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
	if strings.Contains(string(res.body), secretKey) {
		t.Fatalf("create profile leaked plaintext key: %s", res.body)
	}
	if !strings.Contains(string(res.body), "••••••••") {
		t.Errorf("create profile response missing api_keys mask: %s", res.body)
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
	sel := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken, secretA)
	if sel.status != http.StatusOK {
		t.Fatalf("select profile status = %d, body %s", sel.status, sel.body)
	}
	syncA := doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", writeToken, secretA)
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
	save := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/save-profile", fmt.Sprintf(`{
		"mode":"shared","profileId":%q,
		"config":{
			"provider":"deepseek:deepseek-flash",
			"decider":"local",
			"base_urls":{"deepseek":"https://api.deepseek.com"},
			"api_keys":{"deepseek":"sk-deepseek-%s"}
		}
	}`, profileID, suffix), writeToken, secretA)
	if save.status != http.StatusOK {
		t.Fatalf("save shared status = %d, body %s", save.status, save.body)
	}
	savedProfile := objectField(t, decode(t, save.body), "profile")
	if v := numberField(t, savedProfile, "version"); v != 2 {
		t.Errorf("saved version = %v, want 2", v)
	}
	// Omitted api_keys keep existing keys; new key added.
	syncB := doDeviceBearer(t, env, http.MethodGet, fmt.Sprintf("/api/dive/devices/%s/sync?revision=%d&wait=0", deviceB, revA), "", writeToken, secretB)
	if syncB.status != http.StatusOK {
		t.Fatalf("sync B status = %d, body %s", syncB.status, syncB.body)
	}
	if !strings.Contains(string(syncB.body), "deepseek:deepseek-flash") {
		t.Fatalf("sync B did not see shared update: %s", syncB.body)
	}

	// Select shared profile on B, then save-as-copy from A: B stays on shared.
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken, secretB); res.status != http.StatusOK {
		t.Fatalf("select B status = %d, body %s", res.status, res.body)
	}
	copyRes := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/save-profile", fmt.Sprintf(`{
		"mode":"copy","profileId":%q,"name":"%s 专属副本",
		"config":{"provider":"openai:gpt-6-luna","api_keys":{"openai":"sk-openai-%s"}}
	}`, profileID, suffix, suffix), writeToken, secretA)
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
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceB+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, copyID), writeToken, secretB); res.status != http.StatusNotFound {
		t.Errorf("device B select A copy status = %d, want 404 (body %s)", res.status, res.body)
	}
	// Device A sync still returns its private copy, B gets shared (version 2).
	syncA2 := decode(t, doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", writeToken, secretA).body)
	if stringField(t, objectField(t, syncA2, "activeProfile"), "id") != copyID {
		t.Errorf("A active profile = %s, want copy %s", stringField(t, objectField(t, syncA2, "activeProfile"), "id"), copyID)
	}
	syncB2 := decode(t, doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceB+"/sync?wait=0", "", writeToken, secretB).body)
	if stringField(t, objectField(t, syncB2, "activeProfile"), "id") != profileID {
		t.Errorf("B active profile unchanged = %s, want %s", stringField(t, objectField(t, syncB2, "activeProfile"), "id"), profileID)
	}
	if !strings.Contains(string(doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceB+"/sync?wait=0", "", writeToken, secretB).body), "deepseek") {
		t.Errorf("B shared profile changed by copy")
	}

	// Other account cannot see any profile / cannot select on this account's device.
	otherEnv := diveEnv(t, pool)
	otherUser := "do" + suffix
	otherPass := "dive other password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: otherPass})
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
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/offline", "", writeToken, secretA); res.status != http.StatusOK {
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
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := diveToken(t, env, "dive:read", "dive:write")
	device := "poll-" + suffix
	secret := "poll-secret-" + suffix
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"poll","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), token); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	created := doBearer(t, env, http.MethodPost, "/api/dive/profiles",
		`{"name":"poll-profile","config":{"provider":"openai:gpt-6-luna"}}`, token)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", created.status, created.body)
	}
	profileID := stringField(t, objectField(t, decode(t, created.body), "profile"), "id")
	// Initial sync with revision -1 gets the current revision.
	initial := decode(t, doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", token, secret).body)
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
		req.Header.Set("X-Dive-Device-Secret", secret)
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
	cur := int64(numberField(t, decode(t, doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", token, secret).body), "revision"))
	start := time.Now()
	idle := doDeviceBearer(t, env, http.MethodGet, fmt.Sprintf("/api/dive/devices/%s/sync?revision=%d&wait=1", device, cur), "", token, secret)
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

// TestDiveDeviceSecretIsolation covers P0-1: same-account machine tokens are
// bound to a specific device secret. Device B's token claiming device A (no
// header, B's own secret, wrong secret) gets a uniform 404 on every
// device-scoped route; A with its own secret and the browser owner still work;
// legacy devices without a stored secret cannot be hijacked.
func TestDiveDeviceSecretIsolation(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "ds" + suffix
	password := "dive isolation password 123"
	accountID := seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	rwToken := diveToken(t, env, "dive:read", "dive:write")

	deviceA := "iso-" + suffix + "-a"
	deviceB := "iso-" + suffix + "-b"
	secretA := "secret-a-" + suffix
	secretB := "secret-b-" + suffix
	for _, dev := range []struct{ id, secret string }{{deviceA, secretA}, {deviceB, secretB}} {
		res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
			fmt.Sprintf(`{"deviceId":%q,"name":%q,"platform":"macOS","appVersion":"0.3.0","secretHash":%q}`,
				dev.id, dev.id+".local", sha256HexOf(dev.secret)), rwToken)
		if res.status != http.StatusOK {
			t.Fatalf("register %s status = %d, body %s", dev.id, res.status, res.body)
		}
	}

	sharedRes := doBearer(t, env, http.MethodPost, "/api/dive/profiles",
		fmt.Sprintf(`{"name":"shared-%s","config":{"provider":"openai:gpt-6-luna"}}`, suffix), rwToken)
	if sharedRes.status != http.StatusCreated {
		t.Fatalf("create shared profile status = %d, body %s", sharedRes.status, sharedRes.body)
	}
	sharedID := stringField(t, objectField(t, decode(t, sharedRes.body), "profile"), "id")

	// Device A creates its device-private copy with its own secret.
	copyRes := doDeviceBearer(t, env, http.MethodPost, "/api/dive/profiles/"+sharedID+"/copy",
		fmt.Sprintf(`{"deviceId":%q,"name":"A 私有"}`, deviceA), rwToken, secretA)
	if copyRes.status != http.StatusCreated {
		t.Fatalf("device A copy status = %d, body %s", copyRes.status, copyRes.body)
	}
	copyID := stringField(t, objectField(t, decode(t, copyRes.body), "profile"), "id")

	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, sharedID), rwToken, secretA); res.status != http.StatusOK {
		t.Fatalf("device A select status = %d, body %s", res.status, res.body)
	}

	// Machine list without deviceId only returns account-shared profiles.
	noDeviceList := doBearer(t, env, http.MethodGet, "/api/dive/profiles", "", rwToken)
	if noDeviceList.status != http.StatusOK {
		t.Fatalf("machine list without deviceId status = %d, body %s", noDeviceList.status, noDeviceList.body)
	}
	if !strings.Contains(string(noDeviceList.body), sharedID) {
		t.Errorf("machine list without deviceId missing shared profile: %s", noDeviceList.body)
	}
	if strings.Contains(string(noDeviceList.body), copyID) {
		t.Errorf("machine list without deviceId leaked device-private profile: %s", noDeviceList.body)
	}

	// Device B's token impersonates device A with every deviceId-bearing route.
	cases := []struct {
		name, method, path, body string
	}{
		{"list", http.MethodGet, "/api/dive/profiles?deviceId=" + deviceA, ""},
		{"get", http.MethodGet, "/api/dive/profiles/" + copyID + "?deviceId=" + deviceA, ""},
		{"update", http.MethodPut, "/api/dive/profiles/" + copyID + "?deviceId=" + deviceA, `{"name":"hijack"}`},
		{"delete", http.MethodDelete, "/api/dive/profiles/" + copyID + "?deviceId=" + deviceA, ""},
		{"select", http.MethodPost, "/api/dive/devices/" + deviceA + "/active-profile",
			fmt.Sprintf(`{"profileId":%q}`, sharedID)},
		{"sync", http.MethodGet, "/api/dive/devices/" + deviceA + "/sync?wait=0", ""},
		{"heartbeat", http.MethodPost, "/api/dive/devices/" + deviceA + "/heartbeat", ""},
		{"offline", http.MethodPost, "/api/dive/devices/" + deviceA + "/offline", ""},
		{"save", http.MethodPost, "/api/dive/devices/" + deviceA + "/save-profile",
			fmt.Sprintf(`{"mode":"shared","profileId":%q,"config":{"provider":"evil"}}`, sharedID)},
		{"copy", http.MethodPost, "/api/dive/profiles/" + sharedID + "/copy",
			fmt.Sprintf(`{"deviceId":%q,"name":"hijack"}`, deviceA)},
	}
	for _, cred := range []struct{ name, secret string }{
		{"no-secret", ""},
		{"other-device-secret", secretB},
		{"wrong-secret", "wrong-" + suffix},
	} {
		for _, tc := range cases {
			res := doDeviceBearer(t, env, tc.method, tc.path, tc.body, rwToken, cred.secret)
			if res.status != http.StatusNotFound {
				t.Errorf("%s with %s: status = %d, want 404 (body %s)", tc.name, cred.name, res.status, res.body)
			}
		}
	}

	// A's own secret works on every scoped route.
	listA := doDeviceBearer(t, env, http.MethodGet, "/api/dive/profiles?deviceId="+deviceA, "", rwToken, secretA)
	if listA.status != http.StatusOK || !strings.Contains(string(listA.body), copyID) {
		t.Fatalf("device A list status = %d, body %s", listA.status, listA.body)
	}
	if res := doDeviceBearer(t, env, http.MethodGet, "/api/dive/profiles/"+copyID+"?deviceId="+deviceA, "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A get status = %d, body %s", res.status, res.body)
	}
	updA := doDeviceBearer(t, env, http.MethodPut, "/api/dive/profiles/"+copyID+"?deviceId="+deviceA,
		`{"name":"A 私有 v2"}`, rwToken, secretA)
	if updA.status != http.StatusOK {
		t.Errorf("device A update status = %d, body %s", updA.status, updA.body)
	}
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, sharedID), rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A select status = %d, body %s", res.status, res.body)
	}
	if res := doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A sync status = %d, body %s", res.status, res.body)
	}
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/heartbeat", "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A heartbeat status = %d, body %s", res.status, res.body)
	}
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/offline", "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A offline status = %d, body %s", res.status, res.body)
	}
	saveA := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+deviceA+"/save-profile",
		fmt.Sprintf(`{"mode":"shared","profileId":%q,"config":{"provider":"deepseek:deepseek-flash"}}`, sharedID), rwToken, secretA)
	if saveA.status != http.StatusOK {
		t.Errorf("device A save status = %d, body %s", saveA.status, saveA.body)
	}

	// Browser owner session keeps full authority without any device secret.
	if res := env.do(t, http.MethodGet, "/api/dive/profiles", "", nil); res.status != http.StatusOK ||
		!strings.Contains(string(res.body), copyID) || !strings.Contains(string(res.body), sharedID) {
		t.Errorf("browser list status = %d, body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/dive/profiles/"+copyID, "", nil); res.status != http.StatusOK {
		t.Errorf("browser get copy status = %d, body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/dive/devices/"+deviceA+"/sync?wait=0", "", nil); res.status != http.StatusOK {
		t.Errorf("browser sync status = %d, body %s", res.status, res.body)
	}

	// Device A can delete its own private profile with the secret.
	if res := doDeviceBearer(t, env, http.MethodDelete, "/api/dive/profiles/"+copyID+"?deviceId="+deviceA, "", rwToken, secretA); res.status != http.StatusOK {
		t.Errorf("device A delete status = %d, body %s", res.status, res.body)
	}

	// Re-registration: wrong secretHash is 404; matching secretHash updates metadata.
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"hijack","platform":"Linux","secretHash":%q}`, deviceA, sha256HexOf("other-"+suffix)), rwToken); res.status != http.StatusNotFound {
		t.Errorf("re-register wrong secretHash status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"x","platform":"macOS","secretHash":"short"}`, deviceA), rwToken); res.status != http.StatusBadRequest {
		t.Errorf("re-register invalid secretHash status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"x","platform":"macOS"}`, deviceA), rwToken); res.status != http.StatusUnprocessableEntity {
		t.Errorf("re-register missing secretHash status = %d, want 422 (body %s)", res.status, res.body)
	}
	reReg := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"A renamed","platform":"Linux","appVersion":"9.9.9","secretHash":%q}`,
			deviceA, sha256HexOf(secretA)), rwToken)
	if reReg.status != http.StatusOK {
		t.Fatalf("re-register matching status = %d, body %s", reReg.status, reReg.body)
	}
	reDev := objectField(t, decode(t, reReg.body), "device")
	if stringField(t, reDev, "name") != "A renamed" || stringField(t, reDev, "platform") != "Linux" ||
		stringField(t, reDev, "appVersion") != "9.9.9" {
		t.Errorf("re-register did not update metadata: %v", reDev)
	}

	// Legacy device rows (secret_hash NULL from before 0024) cannot be used or claimed.
	legacy := "legacy-" + suffix
	if _, err := pool.Exec(context.Background(), `
INSERT INTO dive_devices (account_id, device_id, name, platform)
VALUES ($1::text::uuid, $2, 'legacy', 'macOS')`, accountID, legacy); err != nil {
		t.Fatalf("insert legacy device: %v", err)
	}
	for _, tc := range []struct{ name, method, path, body string }{
		{"sync", http.MethodGet, "/api/dive/devices/" + legacy + "/sync?wait=0", ""},
		{"heartbeat", http.MethodPost, "/api/dive/devices/" + legacy + "/heartbeat", ""},
		{"select", http.MethodPost, "/api/dive/devices/" + legacy + "/active-profile",
			fmt.Sprintf(`{"profileId":%q}`, sharedID)},
		{"offline", http.MethodPost, "/api/dive/devices/" + legacy + "/offline", ""},
	} {
		if res := doDeviceBearer(t, env, tc.method, tc.path, tc.body, rwToken, secretB); res.status != http.StatusNotFound {
			t.Errorf("legacy %s status = %d, want 404 (body %s)", tc.name, res.status, res.body)
		}
	}
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"claim","platform":"Linux","secretHash":%q}`, legacy, sha256HexOf(secretB)), rwToken); res.status != http.StatusNotFound {
		t.Errorf("claim legacy device register status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Device list exposes metadata only, never the secret hash.
	devList := doBearer(t, env, http.MethodGet, "/api/dive/devices", "", rwToken)
	if devList.status != http.StatusOK {
		t.Fatalf("list devices status = %d, body %s", devList.status, devList.body)
	}
	if strings.Contains(string(devList.body), sha256HexOf(secretA)) || strings.Contains(string(devList.body), sha256HexOf(secretB)) {
		t.Errorf("device list leaked secret hash: %s", devList.body)
	}
}

// TestDiveWriteOnlySaveProfileMasksSecrets covers P1-1: a dive:write-only
// token calling save-profile gets a masked activeProfile (no plaintext keys);
// read+write tokens and browser sessions keep plaintext activeProfile.
func TestDiveWriteOnlySaveProfileMasksSecrets(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dw" + suffix
	password := "dive writeonly password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	writeToken := diveToken(t, env, "dive:write")
	rwToken := diveToken(t, env, "dive:read", "dive:write")

	device := "wo-" + suffix
	secret := "wo-secret-" + suffix
	if res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"wo","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), writeToken); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	initialKey := "sk-initial-" + suffix
	created := doBearer(t, env, http.MethodPost, "/api/dive/profiles", fmt.Sprintf(`{
		"name":"wo-profile",
		"config":{"provider":"openai:gpt-6-luna","api_keys":{"openrouter":%q}}
	}`, initialKey), writeToken)
	if created.status != http.StatusCreated {
		t.Fatalf("create profile status = %d, body %s", created.status, created.body)
	}
	if strings.Contains(string(created.body), initialKey) {
		t.Fatalf("create profile leaked plaintext key: %s", created.body)
	}
	profileID := stringField(t, objectField(t, decode(t, created.body), "profile"), "id")
	if res := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+device+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), writeToken, secret); res.status != http.StatusOK {
		t.Fatalf("select profile status = %d, body %s", res.status, res.body)
	}

	maskKeys := func(t *testing.T, body []byte, want ...string) {
		t.Helper()
		snapshot := objectField(t, decode(t, body), "snapshot")
		active := objectField(t, snapshot, "activeProfile")
		keys := objectField(t, objectField(t, active, "config"), "api_keys")
		for _, vendor := range want {
			if keys[vendor] != "••••••••" {
				t.Errorf("snapshot.activeProfile api_keys[%s] = %v, want mask (body %s)", vendor, keys[vendor], body)
			}
		}
	}

	// Write-only shared save: new secret must not come back in plaintext.
	writeKey := "sk-writeonly-" + suffix
	sharedSave := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+device+"/save-profile", fmt.Sprintf(`{
		"mode":"shared","profileId":%q,
		"config":{"provider":"deepseek:deepseek-flash","api_keys":{"deepseek":%q}}
	}`, profileID, writeKey), writeToken, secret)
	if sharedSave.status != http.StatusOK {
		t.Fatalf("write-only save shared status = %d, body %s", sharedSave.status, sharedSave.body)
	}
	if strings.Contains(string(sharedSave.body), writeKey) || strings.Contains(string(sharedSave.body), initialKey) {
		t.Errorf("write-only save shared leaked plaintext key: %s", sharedSave.body)
	}
	maskKeys(t, sharedSave.body, "openrouter", "deepseek")

	// Write-only copy save: snapshot.activeProfile is masked as well.
	copyKey := "sk-writecopy-" + suffix
	copySave := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+device+"/save-profile", fmt.Sprintf(`{
		"mode":"copy","profileId":%q,"name":"wo-copy",
		"config":{"provider":"openai:gpt-6-luna","api_keys":{"openrouter":%q}}
	}`, profileID, copyKey), writeToken, secret)
	if copySave.status != http.StatusOK {
		t.Fatalf("write-only save copy status = %d, body %s", copySave.status, copySave.body)
	}
	if strings.Contains(string(copySave.body), copyKey) {
		t.Errorf("write-only save copy leaked plaintext key: %s", copySave.body)
	}
	maskKeys(t, copySave.body, "openrouter", "deepseek")

	activeKey := func(body []byte, vendor string) any {
		snapshot := objectField(t, decode(t, body), "snapshot")
		active := objectField(t, snapshot, "activeProfile")
		keys := objectField(t, objectField(t, active, "config"), "api_keys")
		return keys[vendor]
	}

	// read+write token gets plaintext activeProfile.
	rwKey := "sk-rw-" + suffix
	rwSave := doDeviceBearer(t, env, http.MethodPost, "/api/dive/devices/"+device+"/save-profile", fmt.Sprintf(`{
		"mode":"shared","profileId":%q,
		"config":{"provider":"rw","api_keys":{"openrouter":%q}}
	}`, profileID, rwKey), rwToken, secret)
	if rwSave.status != http.StatusOK {
		t.Fatalf("rw save status = %d, body %s", rwSave.status, rwSave.body)
	}
	if got := activeKey(rwSave.body, "openrouter"); got != rwKey {
		t.Errorf("rw save snapshot.activeProfile key = %v, want plaintext %s", got, rwKey)
	}

	// Browser owner session gets plaintext activeProfile without a secret header.
	browserKey := "sk-browser-" + suffix
	browserSave := env.do(t, http.MethodPost, "/api/dive/devices/"+device+"/save-profile", fmt.Sprintf(`{
		"mode":"shared","profileId":%q,
		"config":{"provider":"browser","api_keys":{"openrouter":%q}}
	}`, profileID, browserKey), nil)
	if browserSave.status != http.StatusOK {
		t.Fatalf("browser save status = %d, body %s", browserSave.status, browserSave.body)
	}
	if got := activeKey(browserSave.body, "openrouter"); got != browserKey {
		t.Errorf("browser save snapshot.activeProfile key = %v, want plaintext %s", got, browserKey)
	}
}

// TestDiveRegisterDeviceMultibyteTruncation ensures platform/appVersion are
// truncated by rune count, not byte offset: multibyte values stay valid UTF-8
// so Postgres accepts them (no 500) and store the first N runes.
func TestDiveRegisterDeviceMultibyteTruncation(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dm" + suffix
	password := "dive multibyte password 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	token := diveToken(t, env, "dive:read", "dive:write")

	device := "mb-" + suffix
	secret := "mb-secret-" + suffix
	platform := strings.Repeat("平台", 20)   // 40 runes
	appVersion := strings.Repeat("版本", 40) // 80 runes
	wantPlatform := strings.Repeat("平台", 16)
	wantVersion := strings.Repeat("版本", 32)
	res := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"中文设备","platform":%q,"appVersion":%q,"secretHash":%q}`,
			device, platform, appVersion, sha256HexOf(secret)), token)
	if res.status != http.StatusOK {
		t.Fatalf("register multibyte status = %d, want 200, body %s", res.status, res.body)
	}
	dev := objectField(t, decode(t, res.body), "device")
	gotPlatform := stringField(t, dev, "platform")
	gotVersion := stringField(t, dev, "appVersion")
	if !utf8.ValidString(gotPlatform) || !utf8.ValidString(gotVersion) {
		t.Fatalf("truncated device fields are not valid UTF-8: platform=%q appVersion=%q", gotPlatform, gotVersion)
	}
	if gotPlatform != wantPlatform {
		t.Errorf("platform = %q (%d runes), want %q (%d runes)", gotPlatform, utf8.RuneCountInString(gotPlatform), wantPlatform, utf8.RuneCountInString(wantPlatform))
	}
	if gotVersion != wantVersion {
		t.Errorf("appVersion = %q (%d runes), want %q (%d runes)", gotVersion, utf8.RuneCountInString(gotVersion), wantVersion, utf8.RuneCountInString(wantVersion))
	}
	listed := doBearer(t, env, http.MethodGet, "/api/dive/devices", "", token)
	if listed.status != http.StatusOK || !strings.Contains(string(listed.body), wantPlatform) || !strings.Contains(string(listed.body), wantVersion) {
		t.Errorf("device list missing persisted truncated values: status=%d body=%s", listed.status, listed.body)
	}

	// Within the rune limit, multibyte values are preserved unchanged.
	device2 := "mb2-" + suffix
	shortPlatform := "鸿蒙/Linux"
	shortVersion := "测试版 0.3.0"
	res2 := doBearer(t, env, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"中文设备2","platform":%q,"appVersion":%q,"secretHash":%q}`,
			device2, shortPlatform, shortVersion, sha256HexOf(secret)), token)
	if res2.status != http.StatusOK {
		t.Fatalf("register short multibyte status = %d, want 200, body %s", res2.status, res2.body)
	}
	dev2 := objectField(t, decode(t, res2.body), "device")
	if stringField(t, dev2, "platform") != shortPlatform || stringField(t, dev2, "appVersion") != shortVersion {
		t.Errorf("short multibyte metadata altered: platform=%q appVersion=%q",
			stringField(t, dev2, "platform"), stringField(t, dev2, "appVersion"))
	}
}

// TestDiveAPIKeysLifecycle covers P2-1 semantics: omitted keeps, null clears
// all, vendor null/empty deletes that vendor, mask keeps, new value overrides.
func TestDiveAPIKeysLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	env := diveEnv(t, pool)
	suffix := randomSuffix(t)
	username := "dk" + suffix
	password := "dive keys lifecycle pass 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	rwToken := diveToken(t, env, "dive:read", "dive:write")

	device := "keys-" + suffix
	secret := "keys-secret-" + suffix
	if res := env.do(t, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"keys","platform":"macOS","secretHash":%q}`, device, sha256HexOf(secret)), nil); res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	created := env.do(t, http.MethodPost, "/api/dive/profiles", `{
		"name":"keys-profile",
		"config":{"provider":"p0","api_keys":{"openrouter":"k1","openai":"k2"}}
	}`, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", created.status, created.body)
	}
	profileID := stringField(t, objectField(t, decode(t, created.body), "profile"), "id")
	if res := env.do(t, http.MethodPost, "/api/dive/devices/"+device+"/active-profile",
		fmt.Sprintf(`{"profileId":%q}`, profileID), nil); res.status != http.StatusOK {
		t.Fatalf("select status = %d, body %s", res.status, res.body)
	}

	syncKeys := func(t *testing.T) map[string]any {
		t.Helper()
		res := doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", rwToken, secret)
		if res.status != http.StatusOK {
			t.Fatalf("sync status = %d, body %s", res.status, res.body)
		}
		active := objectField(t, decode(t, res.body), "activeProfile")
		cfg := objectField(t, active, "config")
		raw, ok := cfg["api_keys"]
		if !ok || raw == nil {
			return map[string]any{}
		}
		obj, _ := raw.(map[string]any)
		return obj
	}
	putConfig := func(t *testing.T, configJSON string) {
		t.Helper()
		res := env.do(t, http.MethodPut, "/api/dive/profiles/"+profileID, `{"config":`+configJSON+`}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("put config status = %d, body %s", res.status, res.body)
		}
	}
	expectKeys := func(t *testing.T, want map[string]string) {
		t.Helper()
		got := syncKeys(t)
		if len(got) != len(want) {
			t.Fatalf("api_keys = %v, want %v", got, want)
		}
		for vendor, value := range want {
			if got[vendor] != value {
				t.Errorf("api_keys[%s] = %v, want %s (all %v)", vendor, got[vendor], value, got)
			}
		}
	}

	expectKeys(t, map[string]string{"openrouter": "k1", "openai": "k2"})

	// Omitted api_keys keeps all existing secrets.
	putConfig(t, `{"provider":"p1"}`)
	expectKeys(t, map[string]string{"openrouter": "k1", "openai": "k2"})

	// Mask keeps the stored vendor key; new vendor overrides/adds.
	putConfig(t, `{"provider":"p2","api_keys":{"openrouter":"••••••••","deepseek":"k3"}}`)
	expectKeys(t, map[string]string{"openrouter": "k1", "openai": "k2", "deepseek": "k3"})

	// Any value starting with the mask rune ("•") keeps the stored vendor key
	// (Dive materialize's startswith("•") contract); it must not be written as
	// a new key. List/sync profile metadata still return masks only.
	putConfig(t, `{"provider":"p2b","api_keys":{"openai":"••••abcd"}}`)
	expectKeys(t, map[string]string{"openrouter": "k1", "openai": "k2", "deepseek": "k3"})
	listed := env.do(t, http.MethodGet, "/api/dive/profiles", "", nil)
	if listed.status != http.StatusOK {
		t.Fatalf("list status = %d, body %s", listed.status, listed.body)
	}
	if !strings.Contains(string(listed.body), "••••••••") {
		t.Errorf("list missing mask: %s", listed.body)
	}
	for _, leaked := range []string{"k1", "k2", "k3", "••••abcd"} {
		if strings.Contains(string(listed.body), leaked) {
			t.Errorf("list leaked %q: %s", leaked, listed.body)
		}
	}
	syncRes := doDeviceBearer(t, env, http.MethodGet, "/api/dive/devices/"+device+"/sync?wait=0", "", rwToken, secret)
	if syncRes.status != http.StatusOK {
		t.Fatalf("sync status = %d, body %s", syncRes.status, syncRes.body)
	}
	profilesRaw, _ := decode(t, syncRes.body)["profiles"].([]any)
	if len(profilesRaw) != 1 {
		t.Fatalf("sync profiles = %v, want 1 profile", profilesRaw)
	}
	syncProfile := profilesRaw[0].(map[string]any)
	syncKeysObj := objectField(t, objectField(t, syncProfile, "config"), "api_keys")
	for _, vendor := range []string{"openrouter", "openai", "deepseek"} {
		if syncKeysObj[vendor] != "••••••••" {
			t.Errorf("sync profiles api_keys[%s] = %v, want mask", vendor, syncKeysObj[vendor])
		}
	}

	// Vendor null deletes only that vendor.
	putConfig(t, `{"provider":"p3","api_keys":{"openai":null}}`)
	expectKeys(t, map[string]string{"openrouter": "k1", "deepseek": "k3"})

	// Vendor empty string deletes only that vendor.
	putConfig(t, `{"provider":"p4","api_keys":{"deepseek":""}}`)
	expectKeys(t, map[string]string{"openrouter": "k1"})

	// New value overrides the stored key.
	putConfig(t, `{"provider":"p5","api_keys":{"openrouter":"k4"}}`)
	expectKeys(t, map[string]string{"openrouter": "k4"})

	// Top-level api_keys:null clears every secret.
	putConfig(t, `{"provider":"p6","api_keys":null}`)
	expectKeys(t, map[string]string{})
	var sealedLen int
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(octet_length(secrets_sealed), 0) FROM dive_profiles WHERE id = $1::text::uuid`, profileID,
	).Scan(&sealedLen); err != nil {
		t.Fatalf("read secrets_sealed length: %v", err)
	}
	if sealedLen != 0 {
		t.Errorf("secrets_sealed length after null = %d, want 0", sealedLen)
	}
}
