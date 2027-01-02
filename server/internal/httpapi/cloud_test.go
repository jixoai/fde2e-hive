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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/cloud"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// fakeUCloud is an httptest UCloud UAPI stub. It verifies every request is
// signed, records actions/params and lets tests script per-region failures and
// raw upstream Message text (which must never leak into responses).
type fakeUCloud struct {
	mu      sync.Mutex
	calls   []fakeUCloudCall
	regions []map[string]any
	// per-region ULightHost/UHost fixtures keyed by region.
	ulhosts map[string][]map[string]any
	uhosts  map[string][]map[string]any
	// failRegion maps a region to a RetCode + raw Message for Describe calls.
	failRegion map[string]fakeUCloudFailure
	// rawMessage is echoed in the upstream Message on a RetCode failure.
	rawMessage string
	// actionFailures forces a RetCode per lifecycle action name.
	actionFailures map[string]int
	server         *httptest.Server
}

type fakeUCloudCall struct {
	Action string
	Region string
	Form   map[string]string
}

type fakeUCloudFailure struct {
	RetCode int
	Code    int // HTTP status (0 => 200)
}

func newFakeUCloud(t *testing.T) *fakeUCloud {
	t.Helper()
	f := &fakeUCloud{
		regions: []map[string]any{
			{"Region": "hk", "RegionId": 1},
			{"Region": "cn-bj2", "RegionId": 2},
		},
		ulhosts: map[string][]map[string]any{
			"hk": {
				{
					"ULHostId": "ulhost-hk-01", "Name": "hk-01", "State": "Running", "Zone": "hk-02",
					"CPU": 2, "Memory": 4096, "CreateTime": 1700000000,
					"IPSet": []map[string]any{
						{"IP": "10.0.0.5", "Type": "Private"},
						{"IP": "203.0.113.9", "Type": "Bgp"},
					},
					"DiskSet": []map[string]any{{"DiskType": "CLOUD_RSSD", "Type": "Boot", "IsBoot": "True", "Size": 40}},
				},
				{
					"ULHostId": "ulhost-hk-02", "Name": "hk-02", "State": "Stopped", "Zone": "hk-02",
					"CPU": 2, "Memory": 2048, "CreateTime": 1700000100,
					"IPSet":   []map[string]any{{"IP": "10.0.0.6", "Type": "Private"}},
					"DiskSet": []map[string]any{{"DiskType": "CLOUD_RSSD", "Type": "Boot", "Size": 20}},
				},
			},
		},
		uhosts:     map[string][]map[string]any{},
		failRegion: map[string]fakeUCloudFailure{},
		rawMessage: "RAW-UPSTREAM-MESSAGE-NEVER-ECHOED",
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form := map[string]string{}
		for k := range r.PostForm {
			form[k] = r.PostForm.Get(k)
		}
		action := form["Action"]
		region := form["Region"]
		f.mu.Lock()
		f.calls = append(f.calls, fakeUCloudCall{Action: action, Region: region, Form: form})
		rawMessage := f.rawMessage
		fail, failedRegion := f.failRegion[region]
		ulhosts := f.ulhosts[region]
		uhosts := f.uhosts[region]
		regions := f.regions
		actionFailure, hasActionFailure := f.actionFailures[action]
		f.mu.Unlock()

		if form["PublicKey"] == "" || form["Signature"] == "" {
			t.Errorf("unsigned UCloud request: %v", form)
		}
		switch action {
		case "GetRegion":
			_ = json.NewEncoder(w).Encode(map[string]any{"RetCode": 0, "Action": "GetRegionResponse", "Regions": regions})
		case "DescribeULHostInstance", "DescribeUHostInstance":
			if failedRegion && fail.Code >= 400 {
				w.WriteHeader(fail.Code)
				_, _ = w.Write([]byte(`{"RetCode":` + fmt.Sprintf("%d", fail.RetCode) + `,"Message":"` + rawMessage + `"}`))
				return
			}
			if failedRegion {
				_ = json.NewEncoder(w).Encode(map[string]any{"RetCode": fail.RetCode, "Message": rawMessage})
				return
			}
			if action == "DescribeULHostInstance" {
				items := make([]map[string]any, 0, len(ulhosts))
				items = append(items, ulhosts...)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"RetCode": 0, "Action": "DescribeULHostInstanceResponse",
					"TotalCount": len(items), "ULHostInstanceSets": items,
				})
			} else {
				items := make([]map[string]any, 0, len(uhosts))
				items = append(items, uhosts...)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"RetCode": 0, "Action": "DescribeUHostInstanceResponse",
					"TotalCount": len(items), "UHostSet": items,
				})
			}
		case "StartULHostInstance", "StopULHostInstance", "RebootULHostInstance",
			"StartUHostInstance", "StopUHostInstance", "RebootUHostInstance":
			if hasActionFailure {
				_ = json.NewEncoder(w).Encode(map[string]any{"RetCode": actionFailure, "Message": rawMessage})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"RetCode": 0, "Action": action + "Response", "ULHostId": form["ULHostId"], "UHostId": form["UHostId"]})
		default:
			t.Errorf("unexpected UCloud action %q", action)
			_ = json.NewEncoder(w).Encode(map[string]any{"RetCode": 140, "Message": "unexpected"})
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeUCloud) snapshot() []fakeUCloudCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeUCloudCall(nil), f.calls...)
}

func (f *fakeUCloud) describeCalls() int {
	n := 0
	for _, c := range f.snapshot() {
		if c.Action == "DescribeULHostInstance" || c.Action == "DescribeUHostInstance" {
			n++
		}
	}
	return n
}

// cloudTestEnv wires an httpapi handler with a UCloud provider pointing at the
// stub. BaseURL is only honoured here because tests exercise the stub; the
// production wiring leaves it empty (fixed https://api.ucloud.cn).
func cloudTestEnv(t *testing.T, pool *pgxpool.Pool, fake *fakeUCloud, mutate func(*httpapi.Config)) *testEnv {
	t.Helper()
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		if fake != nil {
			cfg.UCloud = cloud.UCloudConfig{
				AccessKeyID:     "fake-ucloud-ak",
				AccessKeySecret: "fake-ucloud-sk",
				BaseURL:         fake.server.URL,
				Sleep:           func(context.Context, time.Duration) error { return nil },
				RetryBackoff:    time.Millisecond,
			}
		}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

func cloudSeed(t *testing.T, pool *pgxpool.Pool, prefix string, admin bool) (string, string) {
	t.Helper()
	suffix := randomSuffix(t)
	username := prefix + suffix
	password := "cloud test password 123"
	id := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	if admin {
		promoteToAdmin(t, pool, id)
	}
	return id, username
}

func cloudConfiguredEnv(t *testing.T, pool *pgxpool.Pool, fake *fakeUCloud) *testEnv {
	t.Helper()
	adminID, adminName := cloudSeed(t, pool, "cladm", true)
	env := cloudTestEnv(t, pool, fake, nil)
	loginOK(t, env, adminName, "cloud test password 123")
	_ = adminID
	return env
}

func TestCloudProvidersAndInstancesConfigured(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeUCloud(t)
	env := cloudConfiguredEnv(t, pool, fake)

	// ---------------------------------------------------------------------
	// providers: id/name/configured/regions.
	// ---------------------------------------------------------------------
	res := env.do(t, http.MethodGet, "/api/cloud/providers", "", nil)
	if res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("providers Cache-Control = %q, want no-store", res.header.Get("Cache-Control"))
	}
	body := assertStatus(t, res, http.StatusOK)
	providers := arrayField(t, body, "providers")
	if len(providers) != 1 {
		t.Fatalf("providers = %v, want 1", providers)
	}
	p := providers[0].(map[string]any)
	if p["id"] != "ucloud" || p["name"] != "UCloud" || p["configured"] != true {
		t.Errorf("provider = %v, want ucloud/UCloud/configured", p)
	}
	regions := arrayField(t, p, "regions")
	if len(regions) != 2 || regions[0] != "hk" || regions[1] != "cn-bj2" {
		t.Errorf("provider regions = %v, want [hk cn-bj2]", regions)
	}

	// ---------------------------------------------------------------------
	// instances: cross-region inventory, DTO shape, normalized state.
	// ---------------------------------------------------------------------
	listRes := env.do(t, http.MethodGet, "/api/cloud/instances?provider=ucloud", "", nil)
	if listRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("instances Cache-Control = %q, want no-store", listRes.header.Get("Cache-Control"))
	}
	list := assertStatus(t, listRes, http.StatusOK)
	if numberField(t, list, "scannedRegions") != 2 {
		t.Errorf("scannedRegions = %v, want 2", list["scannedRegions"])
	}
	errorsField := arrayField(t, list, "errors")
	if len(errorsField) != 0 {
		t.Errorf("errors = %v, want empty", errorsField)
	}
	items := arrayField(t, list, "items")
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0].(map[string]any)
	if first["id"] != "ulhost-hk-01" || first["name"] != "hk-01" || first["provider"] != "ucloud" ||
		first["kind"] != "ulighthost" || first["region"] != "hk" || first["zone"] != "hk-02" || first["state"] != "running" {
		t.Errorf("first item = %v", first)
	}
	privateIPs := arrayField(t, first, "privateIps")
	publicIPs := arrayField(t, first, "publicIps")
	if len(privateIPs) != 1 || privateIPs[0] != "10.0.0.5" || len(publicIPs) != 1 || publicIPs[0] != "203.0.113.9" {
		t.Errorf("ips = %v / %v", privateIPs, publicIPs)
	}
	specs := objectField(t, first, "specs")
	if numberField(t, specs, "cpu") != 2 || numberField(t, specs, "memoryGb") != 4 ||
		numberField(t, specs, "diskGb") != 40 || specs["diskType"] != "CLOUD_RSSD" {
		t.Errorf("specs = %v", specs)
	}
	if stringField(t, first, "createdAt") == "" {
		t.Errorf("createdAt missing: %v", first)
	}
	second := items[1].(map[string]any)
	if second["id"] != "ulhost-hk-02" || second["state"] != "stopped" {
		t.Errorf("second item = %v", second)
	}
	if pub, ok := second["publicIps"].([]any); !ok || len(pub) != 0 {
		t.Errorf("second publicIps = %v, want empty array", second["publicIps"])
	}

	// ---------------------------------------------------------------------
	// 60s in-memory cache: a second read does not rescan; refresh=1 bypasses.
	// ---------------------------------------------------------------------
	before := fake.describeCalls()
	assertStatus(t, env.do(t, http.MethodGet, "/api/cloud/instances", "", nil), http.StatusOK)
	if after := fake.describeCalls(); after != before {
		t.Errorf("cached read rescanned: before=%d after=%d", before, after)
	}
	refreshRes := env.do(t, http.MethodGet, "/api/cloud/instances?refresh=1", "", nil)
	assertStatus(t, refreshRes, http.StatusOK)
	if after := fake.describeCalls(); after <= before {
		t.Errorf("refresh=1 did not bypass cache: before=%d after=%d", before, after)
	}
	assertErrorCode(t, assertStatus(t, env.do(t, http.MethodGet, "/api/cloud/instances?refresh=maybe", "", nil), http.StatusBadRequest), "E_VALIDATION")
	assertErrorCode(t, assertStatus(t, env.do(t, http.MethodGet, "/api/cloud/instances?provider=aliyun", "", nil), http.StatusBadRequest), "E_VALIDATION")

	// No response leaks the upstream raw Message or credentials.
	for _, raw := range []string{string(listRes.body), string(res.body)} {
		if strings.Contains(raw, fake.rawMessage) || strings.Contains(raw, "fake-ucloud-sk") {
			t.Errorf("response leaked upstream text or secret: %s", raw)
		}
	}
}

func TestCloudInstancesPartialRegionFailure(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeUCloud(t)
	fake.failRegion["cn-bj2"] = fakeUCloudFailure{RetCode: 240}
	fake.uhosts["hk"] = []map[string]any{
		{
			"UHostId": "uhost-hk-9", "Name": "uhost-hk", "State": "Running", "Zone": "hk-02",
			"CPU": 4, "Memory": 8192, "IPSet": []map[string]any{{"IP": "10.0.9.9", "Type": "Private"}},
			"DiskSet": []map[string]any{{"DiskType": "CLOUD_SSD", "Type": "Boot", "Size": 60}},
		},
	}
	env := cloudConfiguredEnv(t, pool, fake)
	res := env.do(t, http.MethodGet, "/api/cloud/instances?refresh=1", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	if numberField(t, body, "scannedRegions") != 2 {
		t.Errorf("scannedRegions = %v, want 2", body["scannedRegions"])
	}
	items := arrayField(t, body, "items")
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3 (2 ulhost + 1 uhost from hk)", len(items))
	}
	kinds := map[string]int{}
	for _, raw := range items {
		item := raw.(map[string]any)
		kinds[stringField(t, item, "kind")]++
		if item["region"] != "hk" {
			t.Errorf("only hk items expected, got %v", item["region"])
		}
	}
	if kinds["ulighthost"] != 2 || kinds["uhost"] != 1 {
		t.Errorf("kinds = %v, want ulighthost:2 uhost:1", kinds)
	}
	errs := arrayField(t, body, "errors")
	if len(errs) != 1 {
		t.Fatalf("errors = %v, want 1", errs)
	}
	regionErr := errs[0].(map[string]any)
	if regionErr["region"] != "cn-bj2" || regionErr["code"] != "retcode_240" {
		t.Errorf("region error = %v, want cn-bj2/retcode_240", regionErr)
	}
	if strings.Contains(string(res.body), fake.rawMessage) {
		t.Errorf("response leaked upstream Message: %s", res.body)
	}
	if strings.Contains(string(res.body), "240:") {
		t.Errorf("errors[] code should be stable code not retcode_240 payload: %s", res.body)
	}
}

func TestCloudInstancesUnconfigured(t *testing.T) {
	pool := requireDatabase(t)
	adminID, adminName := cloudSeed(t, pool, "clunc", true)
	_ = adminID
	env := cloudTestEnv(t, pool, nil, nil)
	loginOK(t, env, adminName, "cloud test password 123")

	provRes := env.do(t, http.MethodGet, "/api/cloud/providers", "", nil)
	body := assertStatus(t, provRes, http.StatusOK)
	providers := arrayField(t, body, "providers")
	if len(providers) != 1 {
		t.Fatalf("providers = %v, want 1", providers)
	}
	p := providers[0].(map[string]any)
	if p["configured"] != false {
		t.Errorf("configured = %v, want false when keys are absent", p["configured"])
	}
	if regions, ok := p["regions"].([]any); !ok || len(regions) != 0 {
		t.Errorf("unconfigured regions = %v, want empty array", p["regions"])
	}

	instRes := env.do(t, http.MethodGet, "/api/cloud/instances", "", nil)
	if instRes.status != http.StatusServiceUnavailable {
		t.Fatalf("instances status = %d, want 503 (body %s)", instRes.status, instRes.body)
	}
	instBody := decode(t, instRes.body)
	assertErrorCode(t, instBody, "E_UNAVAILABLE")
	message := stringField(t, instBody, "message")
	hint := stringField(t, instBody, "hint")
	if !strings.Contains(message+hint, "UCLOUD_ACCESS_KEY_ID") {
		t.Errorf("unconfigured response lacks configuration guidance: %v", instBody)
	}
	if res := env.do(t, http.MethodPost, "/api/cloud/instances/uhost/x/actions", mustJSON(t, map[string]any{
		"provider": "ucloud", "region": "hk", "action": "start", "confirm": true,
	}), nil); res.status != http.StatusServiceUnavailable {
		t.Errorf("unconfigured action status = %d, want 503", res.status)
	}
}

func TestCloudQuickPathPermissions(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeUCloud(t)

	// Non-admin: 403 on every cloud endpoint.
	memberID, memberName := cloudSeed(t, pool, "clmem", false)
	memberEnv := cloudTestEnv(t, pool, fake, nil)
	loginOK(t, memberEnv, memberName, "cloud test password 123")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/cloud/providers", ""},
		{http.MethodGet, "/api/cloud/instances", ""},
		{http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, map[string]any{"provider": "ucloud", "region": "hk", "action": "start", "confirm": true})},
	} {
		res := memberEnv.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}
	// The member was not granted cloud:read; even admin-level capability tests
	// need the catalog entry (seeded by migration 0065).
	grantCapability(t, pool, memberID, "cloud:read", nil)

	// Machine token (admin PAT, self-service) is refused even though the
	// account is an admin: cloud operations are browser-only.
	adminID, adminName := cloudSeed(t, pool, "cladm2", true)
	adminEnv := cloudTestEnv(t, pool, fake, nil)
	loginOK(t, adminEnv, adminName, "cloud test password 123")
	pat := "hive_pat_cloud_" + randomSuffix(t)
	seedPAT(t, pool, adminID, pat, "{cloud:read,cloud:operate}")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/cloud/providers", ""},
		{http.MethodGet, "/api/cloud/instances", ""},
		{http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, map[string]any{"provider": "ucloud", "region": "hk", "action": "reboot", "confirm": true})},
	} {
		res := adminEnv.doToken(t, tc.method, tc.path, tc.body, pat)
		if res.status != http.StatusForbidden {
			t.Errorf("machine token %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}
	// CLI-issued admin token is also refused: interactive cloud ops stay
	// browser-only (hive-cli:ignore).
	cliPat := "hive_pat_cloudcli_" + randomSuffix(t)
	seedCLIPAT(t, pool, adminID, cliPat, "{cloud:read,cloud:operate}")
	if res := adminEnv.doToken(t, http.MethodGet, "/api/cloud/instances", "", cliPat); res.status != http.StatusForbidden {
		t.Errorf("CLI admin token status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Anonymous: 401.
	anon := cloudTestEnv(t, pool, fake, nil)
	for _, path := range []string{"/api/cloud/providers", "/api/cloud/instances"} {
		if res := anon.do(t, http.MethodGet, path, "", nil); res.status != http.StatusUnauthorized {
			t.Errorf("anonymous GET %s status = %d, want 401", path, res.status)
		}
	}
}

func TestCloudInstanceActionConfirmGateAndAudit(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeUCloud(t)
	env := cloudConfiguredEnv(t, pool, fake)

	// confirm missing/false => 400 and no upstream call.
	for _, body := range []map[string]any{
		{"provider": "ucloud", "region": "hk", "action": "stop"},
		{"provider": "ucloud", "region": "hk", "action": "stop", "confirm": false},
	} {
		res := env.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, body), nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusBadRequest), "E_VALIDATION")
	}
	if len(fake.snapshot()) != 0 {
		t.Errorf("confirm-less action reached upstream: %v", fake.snapshot())
	}

	// Invalid kind/action/provider/region => 400 (V1 has no destructive ops).
	invalid := []map[string]any{
		{"provider": "ucloud", "region": "hk", "action": "delete", "confirm": true},
		{"provider": "ucloud", "region": "hk", "action": "reinstall", "confirm": true},
		{"provider": "ucloud", "region": "hk", "action": "resize", "confirm": true},
		{"provider": "aliyun", "region": "hk", "action": "start", "confirm": true},
		{"provider": "ucloud", "region": "", "action": "start", "confirm": true},
	}
	for _, body := range invalid {
		res := env.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, body), nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusBadRequest), "E_VALIDATION")
	}
	for _, kind := range []string{"ephemeral", "uhost-extra"} {
		res := env.do(t, http.MethodPost, "/api/cloud/instances/"+kind+"/x/actions", mustJSON(t, map[string]any{
			"provider": "ucloud", "region": "hk", "action": "start", "confirm": true,
		}), nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusBadRequest), "E_VALIDATION")
	}
	if len(fake.snapshot()) != 0 {
		t.Errorf("invalid actions reached upstream: %v", fake.snapshot())
	}

	// Valid start with confirm:true → upstream StartULHostInstance + audit.
	startRes := env.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, map[string]any{
		"provider": "ucloud", "region": "hk", "action": "start", "confirm": true,
	}), nil)
	if startRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("action Cache-Control = %q, want no-store", startRes.header.Get("Cache-Control"))
	}
	startBody := assertStatus(t, startRes, http.StatusOK)
	if startBody["ok"] != true || startBody["action"] != "start" {
		t.Errorf("action response = %v, want {ok:true,action:start}", startBody)
	}
	calls := fake.snapshot()
	if len(calls) != 1 || calls[0].Action != "StartULHostInstance" || calls[0].Form["ULHostId"] != "ulhost-hk-01" || calls[0].Form["Region"] != "hk" {
		t.Fatalf("upstream calls = %+v", calls)
	}
	var metaRaw string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		WHERE event_type = 'cloud.instance.start' AND target_id = $1
		ORDER BY id DESC LIMIT 1`, "ulhost-hk-01").Scan(&metaRaw); err != nil {
		t.Fatalf("load start audit: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	if meta["provider"] != "ucloud" || meta["kind"] != "ulighthost" || meta["region"] != "hk" ||
		meta["instanceId"] != "ulhost-hk-01" || meta["action"] != "start" {
		t.Errorf("audit meta = %v", meta)
	}
	if strings.Contains(metaRaw, "fake-ucloud-sk") || strings.Contains(metaRaw, "203.0.113.9") {
		t.Errorf("audit meta leaked secret or public ip: %s", metaRaw)
	}

	// Stop / reboot wire the right UHost action names.
	for _, tc := range []struct {
		kind, action, wantUpstream, idParam string
	}{
		{"uhost", "stop", "StopUHostInstance", "UHostId"},
		{"uhost", "reboot", "RebootUHostInstance", "UHostId"},
		{"ulighthost", "reboot", "RebootULHostInstance", "ULHostId"},
	} {
		fake.mu.Lock()
		fake.calls = nil
		fake.mu.Unlock()
		res := env.do(t, http.MethodPost, "/api/cloud/instances/"+tc.kind+"/inst-1/actions", mustJSON(t, map[string]any{
			"provider": "ucloud", "region": "hk", "action": tc.action, "confirm": true,
		}), nil)
		assertStatus(t, res, http.StatusOK)
		calls := fake.snapshot()
		if len(calls) != 1 || calls[0].Action != tc.wantUpstream || calls[0].Form[tc.idParam] != "inst-1" {
			t.Errorf("%s/%s upstream = %+v, want %s with %s", tc.kind, tc.action, calls, tc.wantUpstream, tc.idParam)
		}
		var n int
		if err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM audit_events WHERE event_type = $1 AND target_id = 'inst-1'`,
			"cloud.instance."+tc.action).Scan(&n); err != nil {
			t.Fatalf("count audit: %v", err)
		}
		if n == 0 {
			t.Errorf("missing audit cloud.instance.%s", tc.action)
		}
	}

	// Upstream failure: 502 E_CLOUD_PROVIDER fixed text, no upstream Message,
	// failed audit row written.
	fake.mu.Lock()
	fake.actionFailures = map[string]int{"StopULHostInstance": 240}
	fake.calls = nil
	fake.mu.Unlock()
	failRes := env.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions", mustJSON(t, map[string]any{
		"provider": "ucloud", "region": "hk", "action": "stop", "confirm": true,
	}), nil)
	failBody := assertStatus(t, failRes, http.StatusBadGateway)
	assertErrorCode(t, failBody, "E_CLOUD_PROVIDER")
	if strings.Contains(string(failRes.body), fake.rawMessage) {
		t.Errorf("502 body leaked upstream Message: %s", failRes.body)
	}
	var failResult, failMeta string
	if err := pool.QueryRow(context.Background(), `
		SELECT result, meta::text FROM audit_events
		WHERE event_type = 'cloud.instance.stop' AND target_id = 'ulhost-hk-01'
		ORDER BY id DESC LIMIT 1`).Scan(&failResult, &failMeta); err != nil {
		t.Fatalf("load failed audit: %v", err)
	}
	var failMetaMap map[string]any
	if err := json.Unmarshal([]byte(failMeta), &failMetaMap); err != nil {
		t.Fatalf("decode failed audit meta: %v", err)
	}
	if failResult != "failed" || failMetaMap["reason"] != "retcode_240" {
		t.Errorf("failed audit result=%q meta=%v, want failed + reason retcode_240", failResult, failMetaMap)
	}
	if strings.Contains(failMeta, fake.rawMessage) {
		t.Errorf("failed audit leaked upstream Message: %s", failMeta)
	}
	// Action invalidates the 60s cache: the next list rescans.
	fake.mu.Lock()
	fake.actionFailures = nil
	fake.calls = nil
	fake.mu.Unlock()
	assertStatus(t, env.do(t, http.MethodGet, "/api/cloud/instances", "", nil), http.StatusOK)
	if fake.describeCalls() == 0 {
		t.Error("action did not invalidate inventory cache")
	}
}

// TestCloudCapabilityCatalog pins the migration-0065 catalog rows: cloud:read
// and cloud:operate exist under an internal group and cloud:operate is the
// write-risk action capability. The write-implies-read ordering itself is
// covered by the in-package moduleCapabilitySatisfied test.
func TestCloudCapabilityCatalog(t *testing.T) {
	pool := requireDatabase(t)
	var risk, realmScope string
	if err := pool.QueryRow(context.Background(),
		`SELECT risk, realm_scope FROM capability_definitions WHERE slug = 'cloud:operate'`).Scan(&risk, &realmScope); err != nil {
		t.Fatalf("load cloud:operate definition: %v", err)
	}
	if risk != "write" || realmScope != "internal" {
		t.Errorf("cloud:operate risk=%q realm_scope=%q, want write/internal", risk, realmScope)
	}
	var readRisk, readScope string
	if err := pool.QueryRow(context.Background(),
		`SELECT risk, realm_scope FROM capability_definitions WHERE slug = 'cloud:read'`).Scan(&readRisk, &readScope); err != nil {
		t.Fatalf("load cloud:read definition: %v", err)
	}
	if readRisk != "read" || readScope != "internal" {
		t.Errorf("cloud:read risk=%q realm_scope=%q, want read/internal", readRisk, readScope)
	}
	var groupName string
	if err := pool.QueryRow(context.Background(),
		`SELECT name FROM capability_groups WHERE key = 'cloud'`).Scan(&groupName); err != nil {
		t.Fatalf("load cloud group: %v", err)
	}
	if groupName != "云资源" {
		t.Errorf("cloud group name = %q, want 云资源", groupName)
	}
}

func TestCloudAuditAllowlistKeys(t *testing.T) {
	pool := requireDatabase(t)
	// Force a lifecycle audit then verify the read-side sanitizer keeps the
	// cloud keys and drops credential-looking keys.
	fake := newFakeUCloud(t)
	env := cloudConfiguredEnv(t, pool, fake)
	instanceID := "ulhost-allow-" + randomSuffix(t)
	res := env.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/"+instanceID+"/actions", mustJSON(t, map[string]any{
		"provider": "ucloud", "region": "hk", "action": "reboot", "confirm": true,
	}), nil)
	assertStatus(t, res, http.StatusOK)
	// Read via /api/audit?all=1&type=cloud.instance.reboot as admin.
	auditRes := env.do(t, http.MethodGet, "/api/audit?all=1&type=cloud.instance.reboot&pageSize=50", "", nil)
	auditBody := assertStatus(t, auditRes, http.StatusOK)
	items := arrayField(t, auditBody, "items")
	found := false
	for _, raw := range items {
		item := raw.(map[string]any)
		meta := objectField(t, item, "meta")
		if meta["instanceId"] == instanceID {
			found = true
			for _, key := range []string{"provider", "kind", "region", "instanceId", "action"} {
				if _, ok := meta[key]; !ok {
					t.Errorf("audit read meta missing %q: %v", key, meta)
				}
			}
			if _, leaked := meta["secret"]; leaked {
				t.Errorf("audit read meta leaked secret key: %v", meta)
			}
		}
	}
	if !found {
		t.Errorf("reboot audit row for %s not readable via /api/audit: %s", instanceID, auditRes.body)
	}
}

// TestCloudOperateImpliesReadInMe pins the /me capability derivation: an
// account granted only cloud:operate must also see cloud:read so the console's
// exact-match can("cloud:read") gate agrees with the backend ordering.
func TestCloudOperateImpliesReadInMe(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeUCloud(t)

	operID, operName := cloudSeed(t, pool, "cloper", false)
	grantCapability(t, pool, operID, "cloud:operate", nil)
	env := cloudTestEnv(t, pool, fake, nil)
	loginOK(t, env, operName, "cloud test password 123")
	me := assertStatus(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	slugs := map[string]bool{}
	for _, raw := range me["capabilities"].([]any) {
		slugs[raw.(map[string]any)["slug"].(string)] = true
	}
	if !slugs["cloud:operate"] || !slugs["cloud:read"] {
		t.Fatalf("/me for cloud:operate grant missing implied cloud:read: %v", slugs)
	}

	// cloud:read alone must NOT derive cloud:operate.
	readID, readName := cloudSeed(t, pool, "clread", false)
	grantCapability(t, pool, readID, "cloud:read", nil)
	readEnv := cloudTestEnv(t, pool, fake, nil)
	loginOK(t, readEnv, readName, "cloud test password 123")
	meRead := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	readSlugs := map[string]bool{}
	for _, raw := range meRead["capabilities"].([]any) {
		readSlugs[raw.(map[string]any)["slug"].(string)] = true
	}
	if !readSlugs["cloud:read"] || readSlugs["cloud:operate"] {
		t.Fatalf("/me for cloud:read grant must not derive cloud:operate: %v", readSlugs)
	}
	// A read-only member still gets 403 on actions.
	if res := readEnv.do(t, http.MethodPost, "/api/cloud/instances/ulighthost/ulhost-hk-01/actions",
		mustJSON(t, map[string]any{"provider": "ucloud", "region": "hk", "action": "start", "confirm": true}), nil); res.status != http.StatusForbidden {
		t.Errorf("cloud:read-only action status = %d, want 403 (body %s)", res.status, res.body)
	}
}
