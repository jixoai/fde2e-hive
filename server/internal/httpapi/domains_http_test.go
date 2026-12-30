package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// fakeAliyunDNS is a tiny AliDNS RPC stub (POST form-signed).
type fakeAliyunDNS struct {
	mu            sync.Mutex
	actions       []string
	calls         []map[string]string
	rejectCode    string
	rejectMessage string
	domains       []map[string]any
	records       []map[string]any
	server        *httptest.Server
}

func newFakeAliyunDNS(t *testing.T) *fakeAliyunDNS {
	t.Helper()
	f := &fakeAliyunDNS{
		domains: []map[string]any{
			{"DomainName": "alpha.example.com", "DomainId": "dom-1"},
			{"DomainName": "beta.example.com", "DomainId": "dom-2"},
		},
		records: []map[string]any{
			{"RecordId": "rec-1", "DomainName": "alpha.example.com", "RR": "www", "Type": "A", "Value": "1.2.3.4", "TTL": 600, "Priority": 0, "Line": "default", "Status": "ENABLE"},
		},
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("AliDNS stub got method %q, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		q := r.PostForm
		f.mu.Lock()
		defer f.mu.Unlock()
		if q.Get("AccessKeyId") == "" || q.Get("Signature") == "" {
			_, _ = w.Write([]byte(`{"Code":"isp.RAM_PERMISSION_DENY","Message":"missing sig"}`))
			return
		}
		action := q.Get("Action")
		f.actions = append(f.actions, action)
		params := map[string]string{}
		for k := range q {
			params[k] = q.Get(k)
		}
		f.calls = append(f.calls, params)
		if f.rejectCode != "" {
			msg := f.rejectMessage
			if msg == "" {
				msg = "RAW-UPSTREAM-DNS-MESSAGE"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": f.rejectCode, "Message": msg, "RequestId": "r-rej",
			})
			return
		}
		switch action {
		case "DescribeDomains":
			kw := strings.ToLower(q.Get("KeyWord"))
			list := make([]map[string]any, 0, len(f.domains))
			for _, d := range f.domains {
				if kw != "" && !strings.Contains(strings.ToLower(d["DomainName"].(string)), kw) {
					continue
				}
				list = append(list, d)
			}
			pageNum, _ := strconv.Atoi(q.Get("PageNumber"))
			if pageNum < 1 {
				pageNum = 1
			}
			pageSize, _ := strconv.Atoi(q.Get("PageSize"))
			if pageSize < 1 {
				pageSize = 20
			}
			start := (pageNum - 1) * pageSize
			if start > len(list) {
				start = len(list)
			}
			end := start + pageSize
			if end > len(list) {
				end = len(list)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalCount": len(list), "Domains": map[string]any{"Domain": list[start:end]},
			})
		case "DescribeDomainRecords":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalCount": len(f.records), "DomainRecords": map[string]any{"Record": f.records},
			})
		case "AddDomainRecord":
			_ = json.NewEncoder(w).Encode(map[string]any{"RecordId": "rec-new"})
		case "DescribeDomainRecordInfo":
			found := map[string]any(nil)
			for _, rec := range f.records {
				if rec["RecordId"] == q.Get("RecordId") {
					found = rec
					break
				}
			}
			if found == nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"Code": "DomainRecordNotBelongToUser", "Message": "RAW-UPSTREAM-DNS-MESSAGE"})
				return
			}
			_ = json.NewEncoder(w).Encode(found)
		case "UpdateDomainRecord":
			// Mutate the stored record so omitted-field updates see the latest
			// values via DescribeDomainRecordInfo, matching real AliDNS.
			for _, rec := range f.records {
				if rec["RecordId"] == q.Get("RecordId") {
					rec["RR"] = q.Get("RR")
					rec["Type"] = q.Get("Type")
					rec["Value"] = q.Get("Value")
					if ttl, err := strconv.Atoi(q.Get("TTL")); err == nil && ttl > 0 {
						rec["TTL"] = ttl
					}
					if pri, err := strconv.Atoi(q.Get("Priority")); err == nil && pri >= 0 {
						rec["Priority"] = pri
					}
					if line := q.Get("Line"); line != "" {
						rec["Line"] = line
					}
					break
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"RecordId": q.Get("RecordId"), "RequestId": "req-upd"})
		case "DeleteDomainRecord":
			_ = json.NewEncoder(w).Encode(map[string]any{"RequestId": "req-del"})
		default:
			t.Errorf("unexpected AliDNS action %q", action)
			http.Error(w, "bad", 400)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func domainsEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = true
	})
}

func domainsCreateRamAccount(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	res := assertStatus(t, env.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": name, "accessKeyId": "AKID-DNS-1234567890", "accessKeySecret": "SECRET-DNS-XYZ",
	}), nil), http.StatusCreated)
	return stringField(t, objectField(t, res, "account"), "id")
}

// TestDomainChannelsAndLiveRecords covers the domain module: permission gates
// (scope + capability + admin bypass), channel CRUD validations and SSRF
// guard, the AliDNS DescribeDomains probe, live domain/record operations
// (default channel selection, defaults, fixed error text), and RAM account
// delete protection from domain bindings.
func TestDomainChannelsAndLiveRecords(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeAliyunDNS(t)
	domainsEnv(t, pool)

	_, adminName := smsSeed(t, pool, "dm", true)
	adminEnv := domainsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	// ---------------------------------------------------------------------
	// permission gates
	// ---------------------------------------------------------------------
	memberID, memberName := smsSeed(t, pool, "dm2", false)
	memberEnv := newTestEnv(t, pool, nil)
	loginOK(t, memberEnv, memberName, "sms test password 123")
	anon := newTestEnv(t, pool, nil)
	if res := anon.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous list status = %d, want 401", res.status)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/domains/ram-accounts", ""},
		{http.MethodGet, "/api/domains/channels", ""},
		{http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{"name": "x", "ramAccountId": "00000000-0000-4000-8000-000000000000"})},
		{http.MethodGet, "/api/domains", ""},
		{http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{"rr": "www", "type": "A", "value": "1.2.3.4"})},
	} {
		res := memberEnv.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusForbidden {
			t.Errorf("member without capability %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}
	// grant domains:read only: read passes, write still 403.
	grantCapability(t, pool, memberID, "domains:read", nil)
	if res := memberEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("domains:read list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := memberEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "越权-" + suffix, "ramAccountId": "00000000-0000-4000-8000-000000000000",
	}), nil); res.status != http.StatusForbidden {
		t.Errorf("domains:read create status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Machine token must carry the matching scope.
	tok := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "no-domains-" + suffix, "scopes": []string{"account:read"}}), nil), http.StatusCreated)
	secret := stringField(t, tok, "token")
	if res := doBearer(t, adminEnv, http.MethodGet, "/api/domains/channels", "", secret); res.status != http.StatusForbidden {
		t.Errorf("token without domains:read status = %d, want 403 (body %s)", res.status, res.body)
	}
	readTok := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "domains-read-" + suffix, "scopes": []string{"domains:read"}}), nil), http.StatusCreated)
	readSecret := stringField(t, readTok, "token")
	if res := doBearer(t, adminEnv, http.MethodGet, "/api/domains/channels", "", readSecret); res.status != http.StatusOK {
		t.Errorf("domains:read token list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, adminEnv, http.MethodPost, "/api/domains/channels",
		mustJSON(t, map[string]any{"name": "tok-" + suffix, "ramAccountId": "00000000-0000-4000-8000-000000000000"}), readSecret); res.status != http.StatusForbidden {
		t.Errorf("domains:read token create status = %d, want 403 (body %s)", res.status, res.body)
	}
	// domains:write implies domains:read through /me and the module gate.
	writerID, writerName := smsSeed(t, pool, "dmw", false)
	grantCapability(t, pool, writerID, "domains:write", nil)
	writerEnv := newTestEnv(t, pool, nil)
	loginOK(t, writerEnv, writerName, "sms test password 123")
	if res := writerEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("domains:write list status = %d, want 200 (body %s)", res.status, res.body)
	}
	me := assertStatus(t, writerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	meSlugs := map[string]bool{}
	for _, raw := range me["capabilities"].([]any) {
		meSlugs[raw.(map[string]any)["slug"].(string)] = true
	}
	if !meSlugs["domains:write"] || !meSlugs["domains:read"] {
		t.Errorf("/me for domains:write missing implied domains:read: %v", meSlugs)
	}
	// domains:release implies write and read for /me (backend allows both; the
	// console's exact-match can() needs the derived write entry too).
	releaseID, releaseName := smsSeed(t, pool, "dmr", false)
	grantCapability(t, pool, releaseID, "domains:release", nil)
	releaseEnv := newTestEnv(t, pool, nil)
	loginOK(t, releaseEnv, releaseName, "sms test password 123")
	if res := releaseEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil); res.status != http.StatusOK {
		t.Errorf("domains:release list status = %d, want 200 (body %s)", res.status, res.body)
	}
	releaseMe := assertStatus(t, releaseEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	releaseSlugs := map[string]bool{}
	for _, raw := range releaseMe["capabilities"].([]any) {
		releaseSlugs[raw.(map[string]any)["slug"].(string)] = true
	}
	if !releaseSlugs["domains:release"] || !releaseSlugs["domains:write"] || !releaseSlugs["domains:read"] {
		t.Errorf("/me for domains:release missing implied write/read: %v", releaseSlugs)
	}

	// ---------------------------------------------------------------------
	// ram account options: bindable accounts, no secrets, no region/endpoint
	// ---------------------------------------------------------------------
	ramAccountID := domainsCreateRamAccount(t, adminEnv, "域名账户-"+suffix)
	optRes := adminEnv.do(t, http.MethodGet, "/api/domains/ram-accounts", "", nil)
	if optRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("ram-accounts list Cache-Control = %q, want no-store", optRes.header.Get("Cache-Control"))
	}
	options := arrayField(t, assertStatus(t, optRes, http.StatusOK), "items")
	found := false
	for _, raw := range options {
		opt := raw.(map[string]any)
		if opt["id"] == ramAccountID {
			found = true
			if opt["name"] != "域名账户-"+suffix || opt["status"] != "active" ||
				opt["accessKeyIdMask"] != "AKID••••7890" || opt["description"] != "" {
				t.Errorf("domain ram option = %v", opt)
			}
			for _, forbidden := range []string{"region", "endpoint", "accessKeyId", "accessKeySecret", "secretsConfigured"} {
				if _, present := opt[forbidden]; present {
					t.Errorf("domain ram option leaked %q: %v", forbidden, opt)
				}
			}
		}
	}
	if !found {
		t.Errorf("created RAM account missing from domain options")
	}
	if strings.Contains(string(optRes.body), "AKID-DNS-1234567890") || strings.Contains(string(optRes.body), "SECRET-DNS-XYZ") {
		t.Errorf("options leaked credentials: %s", optRes.body)
	}

	// ---------------------------------------------------------------------
	// channel create: validation, defaults, SSRF guard, audit
	// ---------------------------------------------------------------------
	badBodies := []map[string]any{
		{"name": "", "ramAccountId": ramAccountID},
		{"name": "x", "ramAccountId": ""},
		{"name": "x", "ramAccountId": "00000000-0000-4000-8000-000000000000"},
		{"name": "x", "ramAccountId": ramAccountID, "provider": "cloudflare"},
		{"name": "x", "ramAccountId": ramAccountID, "priority": 10001},
	}
	for i, body := range badBodies {
		res := adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, body), nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("bad channel body #%d status = %d, want 400 (body %s)", i, res.status, res.body)
		}
	}
	prodEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = false
	})
	loginOK(t, prodEnv, adminName, "sms test password 123")
	for _, endpoint := range []string{
		"http://127.0.0.1:15499", "https://127.0.0.1/x", "http://localhost:8080",
		"https://10.0.0.5/x", "https://169.254.169.254/latest",
		"https://attacker.example.com/", "https://alidns.aliyuncs.com.evil.example/",
		"https://dysmsapi.aliyuncs.com/", "https://aliyuncs.com/",
	} {
		res := prodEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
			"name": "ssrf-" + suffix, "ramAccountId": ramAccountID, "endpoint": endpoint,
		}), nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("domain endpoint %q status = %d, want 400 (body %s)", endpoint, res.status, res.body)
		}
	}
	// Aliyun official AliDNS hosts pass validation.
	for _, endpoint := range []string{"https://alidns.aliyuncs.com/", "https://alidns.ap-southeast-1.aliyuncs.com/"} {
		res := prodEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
			"name":         "aliyun-ep-" + strings.ReplaceAll(strings.ReplaceAll(endpoint, "/", "-"), ".", "-") + suffix,
			"ramAccountId": ramAccountID, "endpoint": endpoint, "status": "disabled",
		}), nil)
		if res.status != http.StatusCreated {
			t.Errorf("domain aliyun endpoint %q status = %d, want 201 (body %s)", endpoint, res.status, res.body)
			continue
		}
		ch := objectField(t, assertStatus(t, res, http.StatusCreated), "channel")
		assertStatus(t, prodEnv.do(t, http.MethodDelete, "/api/domains/channels/"+stringField(t, ch, "id"), "", nil), http.StatusOK)
	}
	// Disabled RAM account cannot bind a new channel.
	disabledRam := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "停用域名账户-" + suffix, "accessKeyId": "AKID-OFF-1234567890",
		"accessKeySecret": "SECRET-OFF-XYZ", "status": "disabled",
	}), nil), http.StatusCreated)
	disabledRamID := stringField(t, objectField(t, disabledRam, "account"), "id")
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "停用绑定-" + suffix, "ramAccountId": disabledRamID,
	}), nil), http.StatusBadRequest), "E_VALIDATION")

	createdRes := adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "主域名通道-" + suffix, "ramAccountId": ramAccountID, "endpoint": fake.server.URL, "priority": 9000,
	}), nil)
	if createdRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("create Cache-Control = %q, want no-store", createdRes.header.Get("Cache-Control"))
	}
	channel := objectField(t, assertStatus(t, createdRes, http.StatusCreated), "channel")
	channelID := stringField(t, channel, "id")
	if channel["provider"] != "aliyun" || channel["status"] != "active" ||
		channel["priority"] != float64(9000) ||
		channel["ramAccountId"] != ramAccountID || channel["ramAccountName"] != "域名账户-"+suffix ||
		channel["ramAccountStatus"] != "active" || channel["accessKeyIdMask"] != "AKID••••7890" ||
		channel["secretsConfigured"] != true || channel["endpoint"] != strings.TrimRight(fake.server.URL, "/") {
		t.Errorf("created channel = %v", channel)
	}
	if strings.Contains(string(createdRes.body), "AKID-DNS-1234567890") || strings.Contains(string(createdRes.body), "SECRET-DNS-XYZ") {
		t.Errorf("channel leaked credentials: %s", createdRes.body)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.channel.create' AND target_id = $1`, channelID); n != 1 {
		t.Errorf("channel create audits = %d, want 1", n)
	}

	// default endpoint when empty
	defaultCh := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "默认端点通道-" + suffix, "ramAccountId": ramAccountID, "status": "disabled",
	}), nil), http.StatusCreated), "channel")
	if defaultCh["endpoint"] != "https://alidns.aliyuncs.com/" || defaultCh["status"] != "disabled" || defaultCh["priority"] != float64(100) {
		t.Errorf("default channel = %v", defaultCh)
	}
	defaultChannelID := stringField(t, defaultCh, "id")

	// duplicate name conflicts
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "主域名通道-" + suffix, "ramAccountId": ramAccountID,
	}), nil), http.StatusConflict), "E_CONFLICT")

	// list / get
	channelItems := arrayField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil), http.StatusOK), "items")
	if len(channelItems) < 2 {
		t.Errorf("channel list = %v", channelItems)
	}
	got := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains/channels/"+channelID, "", nil), http.StatusOK), "channel")
	if got["id"] != channelID {
		t.Errorf("channel get = %v", got)
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/domains/channels/00000000-0000-4000-8000-000000000000", "", nil); res.status != http.StatusNotFound {
		t.Errorf("missing channel status = %d, want 404", res.status)
	}

	// update: partial, empty endpoint keeps, SSRF guard, rebind validation
	upd := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, mustJSON(t, map[string]any{
		"name": "主域名通道改-" + suffix, "endpoint": "",
	}), nil), http.StatusOK), "channel")
	if upd["name"] != "主域名通道改-"+suffix || upd["endpoint"] != strings.TrimRight(fake.server.URL, "/") {
		t.Errorf("updated channel = %v", upd)
	}
	badUpd := prodEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, mustJSON(t, map[string]any{
		"endpoint": "http://127.0.0.1:15499",
	}), nil)
	assertErrorCode(t, assertStatus(t, badUpd, http.StatusBadRequest), "E_VALIDATION")
	badPriorityUpd := adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, mustJSON(t, map[string]any{
		"priority": 10001,
	}), nil)
	assertErrorCode(t, assertStatus(t, badPriorityUpd, http.StatusBadRequest), "E_VALIDATION")
	badNameUpd := adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, mustJSON(t, map[string]any{
		"name": strings.Repeat("n", 65),
	}), nil)
	assertErrorCode(t, assertStatus(t, badNameUpd, http.StatusBadRequest), "E_VALIDATION")
	badRebind := adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+defaultChannelID, mustJSON(t, map[string]any{
		"ramAccountId": disabledRamID,
	}), nil)
	assertErrorCode(t, assertStatus(t, badRebind, http.StatusBadRequest), "E_VALIDATION")
	if res := adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, `{}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("empty channel update status = %d, want 400", res.status)
	}
	if res := adminEnv.do(t, http.MethodPut, "/api/domains/channels/"+channelID, mustJSON(t, map[string]any{
		"endpoint": "",
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("empty-only channel update status = %d, want 400 (body %s)", res.status, res.body)
	}
	draftStatus := adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": "draft状态-" + suffix, "ramAccountId": ramAccountID, "status": "draft",
	}), nil)
	if draftStatus.status != http.StatusBadRequest && draftStatus.status != http.StatusUnprocessableEntity {
		t.Errorf("invalid domain status = %d, want 400/422 (body %s)", draftStatus.status, draftStatus.body)
	}
	// Defense in depth: a legacy row written before the host allowlist (direct
	// DB insert with an arbitrary public endpoint) must not be dialed with the
	// bound RAM credentials — call-time check returns 409.
	if _, err := pool.Exec(context.Background(), `
INSERT INTO domain_channels (name, provider, ram_account_id, endpoint, status, priority)
VALUES ($1, 'aliyun', $2::uuid, 'https://attacker.example.com/', 'active', 9999)`, "legacy-domain-"+suffix, ramAccountID); err != nil {
		t.Fatalf("insert legacy domain channel: %v", err)
	}
	legacyList := adminEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	assertErrorCode(t, assertStatus(t, legacyList, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(legacyList.body), "endpoint 不在允许范围") {
		t.Errorf("legacy endpoint body = %s", legacyList.body)
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM domain_channels WHERE name = $1`, "legacy-domain-"+suffix); err != nil {
		t.Fatalf("cleanup legacy domain channel: %v", err)
	}

	// channel test: DescribeDomains probe persists lastCheckedAt/ok and audits
	testRes := adminEnv.do(t, http.MethodPost, "/api/domains/channels/"+channelID+"/test", "", nil)
	if testRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("channel test Cache-Control = %q, want no-store", testRes.header.Get("Cache-Control"))
	}
	testBody := assertStatus(t, testRes, http.StatusOK)
	if testBody["ok"] != true || testBody["provider"] != "aliyun-dns" {
		t.Errorf("channel test body = %v", testBody)
	}
	checked := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains/channels/"+channelID, "", nil), http.StatusOK), "channel")
	if checked["lastCheckOk"] != true || checked["lastCheckedAt"] == nil {
		t.Errorf("channel after test = %v", checked)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.channel.test' AND target_id = $1`, channelID); n != 1 {
		t.Errorf("channel test audits = %d, want 1", n)
	}

	// ---------------------------------------------------------------------
	// domains list: live DescribeDomains with channel default selection
	// ---------------------------------------------------------------------
	domainsRes := adminEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	if domainsRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("domains list Cache-Control = %q, want no-store", domainsRes.header.Get("Cache-Control"))
	}
	domainsBody := assertStatus(t, domainsRes, http.StatusOK)
	if domainsBody["total"] != float64(2) || domainsBody["page"] != float64(1) || domainsBody["pageSize"] != float64(20) {
		t.Errorf("domains list meta = %v", domainsBody)
	}
	items := arrayField(t, domainsBody, "items")
	if len(items) != 2 {
		t.Fatalf("domains items = %v", items)
	}
	first := items[0].(map[string]any)
	if first["domainName"] != "alpha.example.com" || first["domainId"] != "dom-1" ||
		first["channelId"] != channelID || first["channelName"] != "主域名通道改-"+suffix {
		t.Errorf("domain item = %v", first)
	}
	// keyword filter forwarded
	kw := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains?keyword=beta&page=1&pageSize=1", "", nil), http.StatusOK)
	if kw["total"] != float64(1) || len(arrayField(t, kw, "items")) != 1 || kw["pageSize"] != float64(1) {
		t.Errorf("keyword list = %v", kw)
	}
	fake.mu.Lock()
	lastListCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if lastListCall["KeyWord"] != "beta" || lastListCall["PageSize"] != "1" || lastListCall["Version"] != "2015-01-09" {
		t.Errorf("DescribeDomains params = %v", lastListCall)
	}
	// disabled explicit channel → 409
	offList := adminEnv.do(t, http.MethodGet, "/api/domains?channelId="+defaultChannelID, "", nil)
	assertErrorCode(t, assertStatus(t, offList, http.StatusConflict), "E_CONFLICT")
	// bogus channelId → 400
	badChannel := adminEnv.do(t, http.MethodGet, "/api/domains?channelId=bogus", "", nil)
	assertErrorCode(t, assertStatus(t, badChannel, http.StatusBadRequest), "E_VALIDATION")

	// ---------------------------------------------------------------------
	// records: list/create/update/delete live against AliDNS
	// ---------------------------------------------------------------------
	recList := assertStatus(t, adminEnv.do(t, http.MethodGet,
		"/api/domains/alpha.example.com/records?rrKeyword=w&typeKeyword=A&valueKeyword=1.2&page=1&pageSize=10", "", nil), http.StatusOK)
	if recList["total"] != float64(1) || len(arrayField(t, recList, "items")) != 1 {
		t.Errorf("records list = %v", recList)
	}
	recItem := arrayField(t, recList, "items")[0].(map[string]any)
	if recItem["recordId"] != "rec-1" || recItem["rr"] != "www" || recItem["type"] != "A" ||
		recItem["value"] != "1.2.3.4" || recItem["ttl"] != float64(600) || recItem["line"] != "default" {
		t.Errorf("record item = %v", recItem)
	}
	fake.mu.Lock()
	recCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if recCall["DomainName"] != "alpha.example.com" || recCall["RRKeyWord"] != "w" ||
		recCall["TypeKeyWord"] != "A" || recCall["ValueKeyWord"] != "1.2" {
		t.Errorf("DescribeDomainRecords params = %v", recCall)
	}

	// create: required fields validated
	for i, body := range []map[string]any{
		{"rr": "", "type": "A", "value": "1.2.3.4"},
		{"rr": "www", "type": "", "value": "1.2.3.4"},
		{"rr": "www", "type": "A", "value": ""},
		{"rr": "www", "type": "A", "value": "1.2.3.4", "ttl": 0},
		{"rr": "www", "type": "A", "value": "1.2.3.4", "ttl": 599},
		{"rr": "www", "type": "A", "value": "1.2.3.4", "ttl": 86401},
		{"rr": "www", "type": "A", "value": "1.2.3.4", "ttl": 100000},
	} {
		res := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, body), nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("bad record create #%d status = %d, want 400 (body %s)", i, res.status, res.body)
		}
		assertErrorCode(t, decode(t, res.body), "E_VALIDATION")
	}
	// create: valid TTL boundaries (600 and 86400) succeed.
	for _, ttl := range []int{600, 86400} {
		boundaryRes := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{
			"rr": "edge", "type": "A", "value": "5.6.7.8", "ttl": ttl,
		}), nil)
		boundaryRec := objectField(t, assertStatus(t, boundaryRes, http.StatusCreated), "record")
		if boundaryRec["ttl"] != float64(ttl) {
			t.Errorf("create ttl=%d record = %v", ttl, boundaryRec)
		}
	}
	createRecRes := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{
		"rr": "api", "type": "A", "value": "5.6.7.8",
	}), nil)
	if createRecRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("record create Cache-Control = %q, want no-store", createRecRes.header.Get("Cache-Control"))
	}
	createdRec := objectField(t, assertStatus(t, createRecRes, http.StatusCreated), "record")
	if createdRec["recordId"] != "rec-new" || createdRec["rr"] != "api" || createdRec["type"] != "A" ||
		createdRec["value"] != "5.6.7.8" || createdRec["ttl"] != float64(600) ||
		createdRec["line"] != "default" || createdRec["priority"] != float64(0) ||
		createdRec["domainName"] != "alpha.example.com" {
		t.Errorf("created record = %v", createdRec)
	}
	fake.mu.Lock()
	addCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if addCall["DomainName"] != "alpha.example.com" || addCall["RR"] != "api" ||
		addCall["TTL"] != "600" || addCall["Line"] != "default" {
		t.Errorf("AddDomainRecord params = %v", addCall)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.record.create' AND target_id = 'rec-new' AND meta->>'rr' = 'api'`); n != 1 {
		t.Errorf("record create audits = %d, want 1", n)
	}
	var createAudit string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'domain.record.create' AND target_id = 'rec-new' AND meta->>'rr' = 'api'`).Scan(&createAudit); err != nil {
		t.Fatalf("load record audit meta: %v", err)
	}
	if !strings.Contains(createAudit, "alpha.example.com") || strings.Contains(createAudit, "SECRET-DNS") {
		t.Errorf("record audit meta = %s", createAudit)
	}

	// update: explicit values
	updRecRes := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, map[string]any{
		"rr": "www", "type": "A", "value": "9.9.9.9", "ttl": 900, "line": "telecom",
	}), nil)
	updRec := objectField(t, assertStatus(t, updRecRes, http.StatusOK), "record")
	if updRec["recordId"] != "rec-1" || updRec["value"] != "9.9.9.9" || updRec["ttl"] != float64(900) || updRec["line"] != "telecom" {
		t.Errorf("updated record = %v", updRec)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.record.update' AND target_id = 'rec-1'`); n != 1 {
		t.Errorf("record update audits = %d, want 1", n)
	}
	var updateAudit string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'domain.record.update' AND target_id = 'rec-1'`).Scan(&updateAudit); err != nil {
		t.Fatalf("load record update audit meta: %v", err)
	}
	for _, want := range []string{`"domainName": "alpha.example.com"`, `"rr": "www"`, `"type": "A"`} {
		if !strings.Contains(updateAudit, want) {
			t.Errorf("record update audit meta = %s, missing %s", updateAudit, want)
		}
	}
	if strings.Contains(updateAudit, "SECRET-DNS") {
		t.Errorf("record update audit leaked secret: %s", updateAudit)
	}
	// update: omitted ttl/priority/line keep the existing record values (rec-1 is
	// now TTL 900 / line telecom; body only sends rr/type/value).
	omitRecRes := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, map[string]any{
		"rr": "www", "type": "A", "value": "10.10.10.10",
	}), nil)
	omitRec := objectField(t, assertStatus(t, omitRecRes, http.StatusOK), "record")
	if omitRec["ttl"] != float64(900) || omitRec["line"] != "telecom" || omitRec["priority"] != float64(0) || omitRec["value"] != "10.10.10.10" {
		t.Errorf("omitted fields update did not keep existing values: %v", omitRec)
	}
	fake.mu.Lock()
	omitCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if omitCall["Action"] != "UpdateDomainRecord" || omitCall["TTL"] != "900" || omitCall["Line"] != "telecom" {
		t.Errorf("UpdateDomainRecord omitted fields forwarded = %v", omitCall)
	}
	// update: explicit TTL boundaries (600 and 86400) succeed.
	for _, ttl := range []int{600, 86400} {
		boundaryUpd := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, map[string]any{
			"rr": "www", "type": "A", "value": "10.10.10.10", "ttl": ttl,
		}), nil)
		boundaryRec := objectField(t, assertStatus(t, boundaryUpd, http.StatusOK), "record")
		if boundaryRec["ttl"] != float64(ttl) {
			t.Errorf("update ttl=%d record = %v", ttl, boundaryRec)
		}
	}
	// update: explicit ttl out of range → 400 E_VALIDATION.
	for _, body := range []map[string]any{
		{"rr": "www", "type": "A", "value": "9.9.9.9", "ttl": 599},
		{"rr": "www", "type": "A", "value": "9.9.9.9", "ttl": 86401},
	} {
		badTTL := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, body), nil)
		badBody := assertStatus(t, badTTL, http.StatusBadRequest)
		assertErrorCode(t, badBody, "E_VALIDATION")
		if !strings.Contains(string(badTTL.body), "ttl 须在 600–86400 秒") {
			t.Errorf("bad update ttl body = %s", badTTL.body)
		}
	}
	badRecUpd := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, map[string]any{
		"rr": "", "type": "A", "value": "9.9.9.9",
	}), nil)
	assertErrorCode(t, assertStatus(t, badRecUpd, http.StatusBadRequest), "E_VALIDATION")
	// update: omitted ttl on a legacy record below the current range keeps the
	// original value (not rewritten to default or rejected here; upstream owns
	// the final decision and any rejection maps to fixed text).
	fake.mu.Lock()
	fake.records = append(fake.records, map[string]any{
		"RecordId": "rec-legacy", "DomainName": "alpha.example.com", "RR": "old", "Type": "A",
		"Value": "11.11.11.11", "TTL": 300, "Priority": 0, "Line": "default", "Status": "ENABLE",
	})
	fake.mu.Unlock()
	legacyUpd := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-legacy", mustJSON(t, map[string]any{
		"rr": "old", "type": "A", "value": "12.12.12.12",
	}), nil)
	legacyRec := objectField(t, assertStatus(t, legacyUpd, http.StatusOK), "record")
	if legacyRec["ttl"] != float64(300) {
		t.Errorf("legacy omitted ttl record = %v, want ttl 300 kept", legacyRec)
	}
	fake.mu.Lock()
	legacyCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if legacyCall["Action"] != "UpdateDomainRecord" || legacyCall["TTL"] != "300" {
		t.Errorf("legacy omitted ttl forwarded = %v, want TTL=300", legacyCall)
	}
	badLine := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{
		"rr": "api", "type": "A", "value": "5.6.7.8", "line": strings.Repeat("l", 65),
	}), nil)
	assertErrorCode(t, assertStatus(t, badLine, http.StatusBadRequest), "E_VALIDATION")
	badDomainKeyword := adminEnv.do(t, http.MethodGet, "/api/domains?keyword="+strings.Repeat("k", 129), "", nil)
	assertErrorCode(t, assertStatus(t, badDomainKeyword, http.StatusBadRequest), "E_VALIDATION")
	badRecKeyword := adminEnv.do(t, http.MethodGet, "/api/domains/alpha.example.com/records?rrKeyword="+strings.Repeat("k", 129), "", nil)
	assertErrorCode(t, assertStatus(t, badRecKeyword, http.StatusBadRequest), "E_VALIDATION")

	// delete
	delRes := adminEnv.do(t, http.MethodDelete, "/api/domains/records/rec-1", "", nil)
	if assertStatus(t, delRes, http.StatusOK)["ok"] != true {
		t.Errorf("record delete body = %v", delRes)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.record.delete' AND target_id = 'rec-1'`); n != 1 {
		t.Errorf("record delete audits = %d, want 1", n)
	}
	var deleteAudit string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'domain.record.delete' AND target_id = 'rec-1'`).Scan(&deleteAudit); err != nil {
		t.Fatalf("load record delete audit meta: %v", err)
	}
	for _, want := range []string{`"domainName": "alpha.example.com"`, `"rr": "www"`, `"type": "A"`} {
		if !strings.Contains(deleteAudit, want) {
			t.Errorf("record delete audit meta = %s, missing %s", deleteAudit, want)
		}
	}
	if strings.Contains(deleteAudit, "SECRET-DNS") {
		t.Errorf("record delete audit leaked secret: %s", deleteAudit)
	}

	// ---------------------------------------------------------------------
	// upstream errors: fixed text 502 E_ALIYUN_PROVIDER, no upstream Message
	// ---------------------------------------------------------------------
	fake.mu.Lock()
	fake.rejectCode = "InvalidDomainName.NoExist"
	fake.mu.Unlock()
	failList := adminEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	assertErrorCode(t, assertStatus(t, failList, http.StatusBadGateway), "E_ALIYUN_PROVIDER")
	if strings.Contains(string(failList.body), "RAW-UPSTREAM-DNS-MESSAGE") || strings.Contains(string(failList.body), "SECRET-DNS") || strings.Contains(string(failList.body), "InvalidDomainName.NoExist") {
		t.Errorf("failed domain call leaked upstream text/code or secret: %s", failList.body)
	}
	// channel test failure also maps to E_ALIYUN_PROVIDER and persists lastCheckOk=false
	failTest := adminEnv.do(t, http.MethodPost, "/api/domains/channels/"+channelID+"/test", "", nil)
	assertErrorCode(t, assertStatus(t, failTest, http.StatusBadGateway), "E_ALIYUN_PROVIDER")
	if strings.Contains(string(failTest.body), "RAW-UPSTREAM-DNS-MESSAGE") {
		t.Errorf("failed channel test leaked upstream message: %s", failTest.body)
	}
	failedCh := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains/channels/"+channelID, "", nil), http.StatusOK), "channel")
	if failedCh["lastCheckOk"] != false || failedCh["lastCheckedAt"] == nil {
		t.Errorf("channel after failed test = %v", failedCh)
	}
	fake.mu.Lock()
	fake.rejectCode = ""
	fake.mu.Unlock()

	// upstream QuotaExceeded.TTL (real AliDNS AddDomainRecord rejection for
	// TTL < 600) maps to fixed TTL text and never echoes the upstream Message.
	fake.mu.Lock()
	fake.rejectCode = "QuotaExceeded.TTL"
	fake.rejectMessage = "RAW-UPSTREAM-TTL-MSG"
	fake.mu.Unlock()
	ttlReject := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{
		"rr": "api", "type": "A", "value": "5.6.7.8", "ttl": 600,
	}), nil)
	assertErrorCode(t, assertStatus(t, ttlReject, http.StatusBadGateway), "E_ALIYUN_PROVIDER")
	if !strings.Contains(string(ttlReject.body), "TTL 取值不合法（600–86400 秒）") {
		t.Errorf("QuotaExceeded.TTL body = %s", ttlReject.body)
	}
	if strings.Contains(string(ttlReject.body), "RAW-UPSTREAM-TTL-MSG") ||
		strings.Contains(string(ttlReject.body), "QuotaExceeded.TTL") {
		t.Errorf("QuotaExceeded.TTL leaked upstream text/code: %s", ttlReject.body)
	}
	fake.mu.Lock()
	fake.rejectCode = ""
	fake.rejectMessage = ""
	fake.mu.Unlock()

	// ---------------------------------------------------------------------
	// disabled RAM account / no active channel contracts
	// ---------------------------------------------------------------------
	// Disable the RAM account bound to the active channel: domain ops → 409.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+ramAccountID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil), http.StatusOK)
	disabledList := adminEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	disabledBody := assertStatus(t, disabledList, http.StatusConflict)
	assertErrorCode(t, disabledBody, "E_CONFLICT")
	if !strings.Contains(string(disabledList.body), "绑定的阿里云 RAM 账户已停用") {
		t.Errorf("disabled account body = %s", disabledList.body)
	}
	if res := adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+ramAccountID, "", nil); res.status != http.StatusConflict {
		t.Errorf("RAM delete with domain binding status = %d, want 409 (body %s)", res.status, res.body)
	}
	// RAM usedBy aggregates sms + domain bindings.
	acct := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+ramAccountID, "", nil), http.StatusOK)["account"].(map[string]any)
	if acct["usageCount"] != float64(2) {
		t.Errorf("usageCount = %v, want 2", acct["usageCount"])
	}
	usedBy := arrayField(t, acct, "usedBy")
	foundDomainUsage := false
	for _, raw := range usedBy {
		entry := raw.(map[string]any)
		if entry["service"] == "domain" && entry["resource"] == "channel" && entry["count"] == float64(2) {
			foundDomainUsage = true
		}
	}
	if !foundDomainUsage {
		t.Errorf("usedBy missing domain entry: %v", usedBy)
	}
	// Delete all active domain channels → "没有可用的域名通道" 409.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+ramAccountID,
		mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/domains/channels/"+channelID, "", nil), http.StatusOK)
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'domain.channel.delete' AND target_id = $1`, channelID); n != 1 {
		t.Errorf("channel delete audits = %d, want 1", n)
	}
	noChannel := adminEnv.do(t, http.MethodGet, "/api/domains", "", nil)
	noChannelBody := assertStatus(t, noChannel, http.StatusConflict)
	assertErrorCode(t, noChannelBody, "E_CONFLICT")
	if !strings.Contains(string(noChannel.body), "没有可用的域名通道") {
		t.Errorf("no channel body = %s", noChannel.body)
	}
	// Invalid explicit ttl is rejected locally before channel resolution / any
	// upstream call: 400 even with no active channel (not 409) and no RPC.
	fake.mu.Lock()
	callsBeforeBadTTL := len(fake.calls)
	fake.mu.Unlock()
	for _, body := range []map[string]any{
		{"rr": "api", "type": "A", "value": "5.6.7.8", "ttl": 599},
		{"rr": "api", "type": "A", "value": "5.6.7.8", "ttl": 86401},
	} {
		badCreate := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, body), nil)
		badCreateBody := assertStatus(t, badCreate, http.StatusBadRequest)
		assertErrorCode(t, badCreateBody, "E_VALIDATION")
		if !strings.Contains(string(badCreate.body), "ttl 须在 600–86400 秒") {
			t.Errorf("no-channel bad create ttl body = %s", badCreate.body)
		}
		badUpdate := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, body), nil)
		badUpdateBody := assertStatus(t, badUpdate, http.StatusBadRequest)
		assertErrorCode(t, badUpdateBody, "E_VALIDATION")
		if !strings.Contains(string(badUpdate.body), "ttl 须在 600–86400 秒") {
			t.Errorf("no-channel bad update ttl body = %s", badUpdate.body)
		}
	}
	// Disabled explicit channel: invalid ttl is still 400 (not 409) and no RPC.
	for _, body := range []map[string]any{
		{"rr": "api", "type": "A", "value": "5.6.7.8", "ttl": 599, "channelId": defaultChannelID},
	} {
		badCreate := adminEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, body), nil)
		assertErrorCode(t, assertStatus(t, badCreate, http.StatusBadRequest), "E_VALIDATION")
		badUpdate := adminEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, body), nil)
		assertErrorCode(t, assertStatus(t, badUpdate, http.StatusBadRequest), "E_VALIDATION")
	}
	fake.mu.Lock()
	callsAfterBadTTL := len(fake.calls)
	fake.mu.Unlock()
	if callsAfterBadTTL != callsBeforeBadTTL {
		t.Errorf("invalid ttl reached upstream: calls %d -> %d", callsBeforeBadTTL, callsAfterBadTTL)
	}
	// Only a disabled channel remains → same no-active-channel 409 for default.
	_ = defaultChannelID

	// Cleanup: remove channels bound to this test's RAM accounts so they can be deleted.
	remaining := arrayField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil), http.StatusOK), "items")
	for _, raw := range remaining {
		item := raw.(map[string]any)
		ramID := stringField(t, item, "ramAccountId")
		if ramID != ramAccountID && ramID != disabledRamID {
			continue
		}
		id := stringField(t, item, "id")
		assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/domains/channels/"+id, "", nil), http.StatusOK)
	}
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+ramAccountID, "", nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+disabledRamID, "", nil), http.StatusOK)
	// User directly bound domain channel to disabled account (via DB) is not
	// possible through API; SMTP-style 503 missing credential path is covered
	// by channel config unit behavior mirrored from SMS.
	_ = fake
}
