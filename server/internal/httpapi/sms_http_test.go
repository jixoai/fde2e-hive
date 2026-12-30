package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// fakeAliyunSMS is a tiny Dysmsapi RPC stub. It verifies the request carries an
// AccessKeyId + Signature and lets tests force a rejection code.
type fakeAliyunSMS struct {
	mu         sync.Mutex
	sendCalls  []map[string]string
	rejectCode string
	delivered  bool
	sendStatus int // when >0, overrides QueryStatus SendStatus (e.g. 1 in-flight)
	// Provider application actions (Create/Update SmsSign/Template, Get
	// SmsSign/Template): every call's Action + params is recorded in appCalls.
	appCalls       []map[string]string
	signStatus     string // GetSmsSign SignStatus (numeric string: 0/1/2/10; "" → "0")
	templateStatus string // GetSmsTemplate TemplateStatus (string: 0/1/2/10; "" → "0")
	templateCode   string // CreateSmsTemplate TemplateCode ("" → "SMS_NEW")
	// Raw upstream audit/error text that must never leak into responses,
	// database rows or audits.
	rawRejectInfo   string
	rawErrorMessage string
	// QuerySmsSignList / QuerySmsTemplateList fixtures returned page by page
	// using the request's PageIndex/PageSize (TotalCount = len(fixture)).
	signListItems     []map[string]any
	templateListItems []map[string]any
	listCalls         []map[string]string
	server            *httptest.Server
}

func newFakeAliyunSMS(t *testing.T) *fakeAliyunSMS {
	t.Helper()
	f := &fakeAliyunSMS{delivered: true}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		q := r.PostForm
		f.mu.Lock()
		defer f.mu.Unlock()
		if q.Get("AccessKeyId") == "" || q.Get("Signature") == "" {
			_, _ = w.Write([]byte(`{"Code":"isp.RAM_PERMISSION_DENY","Message":"missing sig","RequestId":"r0"}`))
			return
		}
		switch q.Get("Action") {
		case "SendSms":
			params := map[string]string{}
			for k := range q {
				params[k] = q.Get(k)
			}
			f.sendCalls = append(f.sendCalls, params)
			if f.rejectCode != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": f.rejectCode, "Message": "rejected", "RequestId": "r-rej",
				})
				return
			}
			_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","BizId":"biz-77","RequestId":"req-77"}`))
		case "QuerySendDetails":
			status := 1
			if f.delivered {
				status = 3
			}
			if f.sendStatus > 0 {
				status = f.sendStatus
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "RequestId": "r-q",
				"SmsSendDetailDTOs": map[string]any{"SmsSendDetailDTO": []map[string]any{
					{"PhoneNum": q.Get("PhoneNumber"), "SendStatus": status, "ErrCode": "DELIVERED", "OutId": q.Get("OutId")},
				}},
			})
		case "QuerySmsSignList":
			params := map[string]string{}
			for k := range q {
				params[k] = q.Get(k)
			}
			f.listCalls = append(f.listCalls, params)
			if f.rejectCode != "" {
				f.writeListReject(w)
				return
			}
			rows := smsListPage(f.signListItems, q.Get("PageIndex"), q.Get("PageSize"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "RequestId": "r-ls",
				"TotalCount": len(f.signListItems), "CurrentPage": atoiOr(params["PageIndex"], 1), "PageSize": atoiOr(params["PageSize"], 10),
				"SmsSignList": rows,
			})
		case "QuerySmsTemplateList":
			params := map[string]string{}
			for k := range q {
				params[k] = q.Get(k)
			}
			f.listCalls = append(f.listCalls, params)
			if f.rejectCode != "" {
				f.writeListReject(w)
				return
			}
			rows := smsListPage(f.templateListItems, q.Get("PageIndex"), q.Get("PageSize"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "RequestId": "r-lt",
				"TotalCount": len(f.templateListItems), "CurrentPage": atoiOr(params["PageIndex"], 1), "PageSize": atoiOr(params["PageSize"], 10),
				"SmsTemplateList": rows,
			})
		case "GetCallerIdentity":
			_, _ = w.Write([]byte(`{"AccountId":"1234567890","UserId":"u-1","Arn":"acs:ram::1234567890:user/hive","IdentityType":"RAMUser","PrincipalId":"p-1","RequestId":"req-sts"}`))
		case "CreateSmsSign", "UpdateSmsSign", "GetSmsSign", "CreateSmsTemplate", "UpdateSmsTemplate", "GetSmsTemplate":
			params := map[string]string{}
			for k := range q {
				params[k] = q.Get(k)
			}
			f.appCalls = append(f.appCalls, params)
			if f.rejectCode != "" {
				rejectInfo := f.rawRejectInfo
				if rejectInfo == "" {
					rejectInfo = "RAW-REJECT-SECRET"
				}
				rawMessage := f.rawErrorMessage
				if rawMessage == "" {
					rawMessage = "RAW-UPSTREAM-SECRET"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": f.rejectCode, "Message": rawMessage, "RequestId": "r-app-rej",
					"AuditInfo": map[string]any{"RejectInfo": rejectInfo, "AuditDate": "2026-01-02"},
				})
				return
			}
			switch q.Get("Action") {
			case "CreateSmsSign", "UpdateSmsSign":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": "OK", "Message": "OK", "SignName": q.Get("SignName"), "RequestId": "r-cs",
				})
			case "GetSmsSign":
				status := f.signStatus
				if status == "" {
					status = "0"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": "OK", "SignName": q.Get("SignName"), "SignStatus": json.RawMessage(status),
					"AuditInfo": map[string]any{"RejectInfo": "RAW-REJECT-SECRET", "AuditDate": "2026-01-02"},
					"RequestId": "r-gs",
				})
			case "CreateSmsTemplate":
				code := f.templateCode
				if code == "" {
					code = "SMS_NEW"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": "OK", "Message": "OK", "TemplateCode": code, "RequestId": "r-ct",
				})
			case "UpdateSmsTemplate":
				// UpdateSmsTemplate may echo only RequestId; with templateCode
				// empty the handler must keep the stored code instead.
				resp := map[string]any{"Code": "OK", "Message": "OK", "RequestId": "r-ut"}
				if f.templateCode != "" {
					resp["TemplateCode"] = f.templateCode
				}
				_ = json.NewEncoder(w).Encode(resp)
			case "GetSmsTemplate":
				status := f.templateStatus
				if status == "" {
					status = "0"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Code": "OK", "TemplateCode": q.Get("TemplateCode"), "TemplateName": "验证码",
					"TemplateStatus": status, "RelatedSignName": "Hive",
					"AuditInfo": map[string]any{"RejectInfo": "RAW-REJECT-SECRET", "AuditDate": "2026-01-02"},
					"RequestId": "r-gt",
				})
			}
		default:
			t.Errorf("unexpected action %q", q.Get("Action"))
			http.Error(w, "bad", 400)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func atoiOr(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n <= 0 {
		return fallback
	}
	return n
}

// smsListPage slices fixture rows for the requested 1-based page.
func smsListPage(items []map[string]any, pageRaw, sizeRaw string) []map[string]any {
	page := atoiOr(pageRaw, 1)
	size := atoiOr(sizeRaw, 10)
	start := (page - 1) * size
	if start >= len(items) {
		return []map[string]any{}
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	out := make([]map[string]any, 0, end-start)
	for _, row := range items[start:end] {
		out = append(out, row)
	}
	return out
}

// smsApproveSignatureRow flips a local signature to approved directly in the
// database. Local manual approval endpoints no longer exist (review belongs to
// Aliyun); tests that only need an approved prerequisite use this.
func smsApproveSignatureRow(t *testing.T, pool *pgxpool.Pool, sigID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE sms_signatures SET status = 'approved' WHERE id = $1::uuid`, sigID); err != nil {
		t.Fatalf("approve signature row: %v", err)
	}
}

// smsApproveTemplateRow seeds an approved local template with provider refs
// directly in the database (same rationale as smsApproveSignatureRow).
func smsApproveTemplateRow(t *testing.T, pool *pgxpool.Pool, tplID, templateCode, signName string) {
	t.Helper()
	refs, err := json.Marshal(map[string]any{"aliyun": map[string]string{
		"templateCode": templateCode, "signName": signName,
	}})
	if err != nil {
		t.Fatalf("marshal refs: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE sms_templates SET status = 'approved', provider_refs = $2::jsonb WHERE id = $1::uuid`,
		tplID, string(refs)); err != nil {
		t.Fatalf("approve template row: %v", err)
	}
}

// writeListReject answers a list RPC with the configured provider error code
// plus raw upstream text that must never leak into responses or audits.
func (f *fakeAliyunSMS) writeListReject(w http.ResponseWriter) {
	rejectInfo := f.rawRejectInfo
	if rejectInfo == "" {
		rejectInfo = "RAW-REJECT-SECRET"
	}
	rawMessage := f.rawErrorMessage
	if rawMessage == "" {
		rawMessage = "RAW-UPSTREAM-SECRET"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Code": f.rejectCode, "Message": rawMessage, "RequestId": "r-list-rej",
		"AuditInfo": map[string]any{"RejectInfo": rejectInfo, "AuditDate": "2026-01-02"},
	})
}

// fakeAliyunSTS is a minimal STS GetCallerIdentity stub for RAM account tests.
type fakeAliyunSTS struct {
	mu     sync.Mutex
	reject bool
	server *httptest.Server
}

func newFakeAliyunSTS(t *testing.T) *fakeAliyunSTS {
	t.Helper()
	f := &fakeAliyunSTS{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.Method != http.MethodPost || r.PostForm.Get("Action") != "GetCallerIdentity" ||
			r.PostForm.Get("Version") != "2015-04-01" || r.PostForm.Get("Signature") == "" {
			_, _ = w.Write([]byte(`{"Code":"InvalidParameter","Message":"bad sts request"}`))
			return
		}
		if r.PostForm.Get("RegionId") != "" {
			t.Errorf("STS request must not carry RegionId: %s", r.PostForm.Get("RegionId"))
		}
		f.mu.Lock()
		reject := f.reject
		f.mu.Unlock()
		if reject {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"isp.RAM_PERMISSION_DENY","Message":"RAW-UPSTREAM-SECRET-DETAIL","RequestId":"r-x"}`))
			return
		}
		_, _ = w.Write([]byte(`{"AccountId":"1234567890","UserId":"u-1","Arn":"acs:ram::1234567890:user/hive","IdentityType":"RAMUser","PrincipalId":"p-1","RequestId":"req-sts"}`))
	}))
	t.Cleanup(f.server.Close)
	return f
}

func smsEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	sts := newFakeAliyunSTS(t)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = true // tests hit an httptest provider on 127.0.0.1
		cfg.AliyunSTSEndpoint = sts.server.URL
	})
}

// smsCreateRamAccount creates an Aliyun RAM account via the admin API and
// returns its id. Tests bind SMS channels to it instead of passing AK/SK.
func smsCreateRamAccount(t *testing.T, env *testEnv, name, accessKeyID, accessKeySecret string) string {
	t.Helper()
	body := map[string]any{
		"name":            name,
		"accessKeyId":     accessKeyID,
		"accessKeySecret": accessKeySecret,
	}
	res := assertStatus(t, env.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, body), nil), http.StatusCreated)
	return stringField(t, objectField(t, res, "account"), "id")
}

func smsSeed(t *testing.T, pool *pgxpool.Pool, name string, admin bool) (string, string) {
	t.Helper()
	suffix := randomSuffix(t)
	username := name + suffix
	password := "sms test password 123"
	id := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	if admin {
		promoteToAdmin(t, pool, id)
	}
	return id, username
}

func TestSMSGroupAuthorizationAndMeDerivation(t *testing.T) {
	pool := requireDatabase(t)
	smsEnv(t, pool)
	suffix := randomSuffix(t)

	adminID, adminName := smsSeed(t, pool, "sa", true)
	_ = adminID
	_ = adminName
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")

	// Admin creates a group.
	create := adminEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "grp" + suffix, "name": "运营组"}), nil)
	group := objectField(t, assertStatus(t, create, http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	// No parallel role/member system: the old member routes are gone (404).
	for _, path := range []string{
		"/api/sms/groups/" + groupID + "/members",
		"/api/sms/groups/" + groupID + "/members/" + adminID,
	} {
		if res := adminEnv.do(t, http.MethodGet, path, "", nil); res.status != http.StatusNotFound {
			t.Errorf("removed member route %s status = %d, want 404", path, res.status)
		}
	}

	// A regular account without any sms capability has no access.
	plainID, plainName := smsSeed(t, pool, "sm", false)
	_ = plainID
	plainEnv := newTestEnv(t, pool, nil)
	loginOK(t, plainEnv, plainName, "sms test password 123")
	if res := plainEnv.do(t, http.MethodGet, "/api/sms/groups", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-capability list status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Direct get also denied.
	if res := plainEnv.do(t, http.MethodGet, "/api/sms/groups/"+groupID, "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-capability get status = %d, want 403", res.status)
	}

	// sms:read granted globally: /me carries it directly (source=manual), sees
	// every group, flags reflect capability gates, cannot create groups.
	readerID, readerName := smsSeed(t, pool, "sr", false)
	grantCapability(t, pool, readerID, "sms:read", nil)
	readerEnv := newTestEnv(t, pool, nil)
	loginOK(t, readerEnv, readerName, "sms test password 123")
	me := readerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil)
	meBody := decode(t, me.body)
	foundRead := false
	for _, raw := range meBody["capabilities"].([]any) {
		entry := raw.(map[string]any)
		if entry["slug"] == "sms:read" {
			foundRead = true
		}
		if entry["slug"] == "sms:send" || entry["slug"] == "sms:write" {
			t.Errorf("sms:read derived %v unexpectedly", entry["slug"])
		}
	}
	if !foundRead {
		t.Fatalf("sms:read /me missing sms:read: %s", me.body)
	}
	list := assertStatus(t, readerEnv.do(t, http.MethodGet, "/api/sms/groups", "", nil), http.StatusOK)
	items := arrayField(t, list, "items")
	var item map[string]any
	for _, raw := range items {
		g := raw.(map[string]any)
		if g["id"] == groupID {
			item = g
		}
	}
	if item == nil {
		t.Fatalf("reader groups missing %s: %v", groupID, items)
	}
	if item["canSend"] != false || item["canWrite"] != false || item["canManage"] != false {
		t.Errorf("sms:read flags = %v", item)
	}
	if _, hasRole := item["myRole"]; hasRole {
		t.Errorf("group DTO still exposes myRole: %v", item)
	}
	if _, hasMemberCount := item["memberCount"]; hasMemberCount {
		t.Errorf("group DTO still exposes memberCount: %v", item)
	}
	if res := readerEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "x" + suffix, "name": "x"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("sms:read create group status = %d, want 403", res.status)
	}

	// sms:admin granted globally: flags show send/write/manage and group rename
	// succeeds; group delete stays admin-only (sms:admin is not global admin).
	managerID, managerName := smsSeed(t, pool, "smg", false)
	grantCapability(t, pool, managerID, "sms:admin", nil)
	managerEnv := newTestEnv(t, pool, nil)
	loginOK(t, managerEnv, managerName, "sms test password 123")
	list = assertStatus(t, managerEnv.do(t, http.MethodGet, "/api/sms/groups", "", nil), http.StatusOK)
	var managerItem map[string]any
	for _, raw := range arrayField(t, list, "items") {
		g := raw.(map[string]any)
		if g["id"] == groupID {
			managerItem = g
		}
	}
	if managerItem == nil || managerItem["canSend"] != true || managerItem["canWrite"] != true || managerItem["canManage"] != true {
		t.Errorf("sms:admin flags = %v", managerItem)
	}
	upd := managerEnv.do(t, http.MethodPatch, "/api/sms/groups/"+groupID,
		mustJSON(t, map[string]any{"name": "运营组-改"}), nil)
	assertStatus(t, upd, http.StatusOK)
	// sms:admin grant can delete the group (spec: sms:admin 创建/删除分组).
	assertStatus(t, managerEnv.do(t, http.MethodDelete, "/api/sms/groups/"+groupID, "", nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM sms_groups WHERE id = $1::uuid`, groupID); n != 0 {
		t.Errorf("group rows after sms:admin delete = %d, want 0", n)
	}
}

func TestSMSChannelTemplateSendAndIdempotency(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeAliyunSMS(t)
	smsEnv(t, pool)

	adminID, adminName := smsSeed(t, pool, "sc", true)
	_ = adminID
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	group := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups",
			mustJSON(t, map[string]any{"slug": "snd" + suffix, "name": "发送组"}), nil),
		http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	// RAM account: credentials are sealed at rest on aliyun_ram_accounts and
	// never returned in plaintext; the channel binds that account.
	ramRes := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name":            "阿里云账户-" + suffix,
		"accessKeyId":     "AKID-TEST-1234567890",
		"accessKeySecret": "SECRET-VALUE-XYZ",
	}), nil)
	ramBody := assertStatus(t, ramRes, http.StatusCreated)
	ramAccount := objectField(t, ramBody, "account")
	ramAccountID := stringField(t, ramAccount, "id")
	if ramAccount["secretsConfigured"] != true || ramAccount["accessKeyIdMask"] != "AKID••••7890" {
		t.Errorf("ram account = %v", ramAccount)
	}
	if strings.Contains(string(ramRes.body), "SECRET-VALUE-XYZ") || strings.Contains(string(ramRes.body), "AKID-TEST-1234567890") {
		t.Errorf("ram account response leaked plaintext AccessKey: %s", ramRes.body)
	}
	var storedAK, storedSK, auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT encode(access_key_id_sealed, 'escape'), encode(access_key_secret_sealed, 'escape')
		   FROM aliyun_ram_accounts WHERE id = $1::uuid`, ramAccountID).Scan(&storedAK, &storedSK); err != nil {
		t.Fatalf("load sealed ram account: %v", err)
	}
	if storedAK == "" || storedSK == "" {
		t.Fatal("ram account sealed columns are empty")
	}
	if strings.Contains(storedAK+storedSK, "SECRET-VALUE-XYZ") || strings.Contains(storedAK+storedSK, "AKID-TEST") {
		t.Errorf("sealed ram account columns contain plaintext: %q %q", storedAK, storedSK)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'aliyun.ram.account.create' AND target_id = $1`, ramAccountID).Scan(&auditMeta); err != nil {
		t.Fatalf("load ram audit meta: %v", err)
	}
	if strings.Contains(auditMeta, "SECRET-VALUE-XYZ") || strings.Contains(auditMeta, "AKID-TEST") {
		t.Errorf("audit leaked ram account secrets: %s", auditMeta)
	}

	// Channel binds the RAM account; no per-channel secrets.
	chRes := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
		"name": "阿里云", "provider": "aliyun", "status": "active", "priority": 100,
		"ramAccountId": ramAccountID, "endpoint": fake.server.URL,
	}), nil)
	chBody := assertStatus(t, chRes, http.StatusCreated)
	channel := objectField(t, chBody, "channel")
	channelID := stringField(t, channel, "id")
	if channel["secretsConfigured"] != true {
		t.Errorf("channel secretsConfigured = %v", channel["secretsConfigured"])
	}
	if channel["ramAccountId"] != ramAccountID || channel["ramAccountStatus"] != "active" || channel["accessKeyIdMask"] != "AKID••••7890" {
		t.Errorf("channel binding fields = %v", channel)
	}
	if strings.Contains(string(chRes.body), "SECRET-VALUE-XYZ") || strings.Contains(string(chRes.body), "AKID-TEST-1234567890") {
		t.Errorf("channel response leaked plaintext AccessKey: %s", chRes.body)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'sms.channel.create' AND target_id = $1`, channelID).Scan(&auditMeta); err != nil {
		t.Fatalf("load channel audit meta: %v", err)
	}
	if strings.Contains(auditMeta, "SECRET-VALUE-XYZ") || strings.Contains(auditMeta, "AKID-TEST") {
		t.Errorf("audit leaked channel secrets: %s", auditMeta)
	}

	// Channel connectivity test hits the fake provider read-only probe.
	testRes := adminEnv.do(t, http.MethodPost, "/api/sms/channels/"+channelID+"/test", "", nil)
	testBody := assertStatus(t, testRes, http.StatusOK)
	if testBody["ok"] != true || testBody["provider"] != "aliyun" {
		t.Errorf("channel test body = %v", testBody)
	}

	// Channel update: own region/endpoint partial semantics — empty strings keep
	// stored values, oversized region and non-public endpoints are 400.
	defaultCh := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
			"name": "默认区-更新", "provider": "aliyun", "status": "draft", "ramAccountId": ramAccountID,
		}), nil), http.StatusCreated), "channel")
	if defaultCh["region"] != "cn-hangzhou" || defaultCh["endpoint"] != "https://dysmsapi.aliyuncs.com/" {
		t.Errorf("default channel region/endpoint = %v / %v", defaultCh["region"], defaultCh["endpoint"])
	}
	defaultChID := stringField(t, defaultCh, "id")
	// Explicit empty-only patch: nothing actually changes, so it is rejected
	// instead of writing a no-op row + misleading audit.
	emptyOnlyUpd := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+defaultChID,
		mustJSON(t, map[string]any{"region": "", "endpoint": ""}), nil)
	assertErrorCode(t, assertStatus(t, emptyOnlyUpd, http.StatusBadRequest), "E_VALIDATION")
	// Empty region/endpoint alongside another provided field keeps stored values.
	keptUpd := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+defaultChID,
		mustJSON(t, map[string]any{"name": "默认区-更新改", "region": "", "endpoint": ""}), nil), http.StatusOK), "channel")
	if keptUpd["region"] != "cn-hangzhou" || keptUpd["endpoint"] != "https://dysmsapi.aliyuncs.com/" || keptUpd["name"] != "默认区-更新改" {
		t.Errorf("empty region/endpoint update did not keep values: %v", keptUpd)
	}
	changedUpd := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+defaultChID,
		mustJSON(t, map[string]any{"region": "cn-shanghai", "endpoint": fake.server.URL}), nil), http.StatusOK), "channel")
	if changedUpd["region"] != "cn-shanghai" || changedUpd["endpoint"] != strings.TrimRight(fake.server.URL, "/") {
		t.Errorf("region/endpoint update = %v", changedUpd)
	}
	badRegionUpd := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+defaultChID,
		mustJSON(t, map[string]any{"region": strings.Repeat("r", 65)}), nil)
	assertErrorCode(t, assertStatus(t, badRegionUpd, http.StatusBadRequest), "E_VALIDATION")
	badEndpointUpd := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+defaultChID,
		mustJSON(t, map[string]any{"endpoint": "http://10.0.0.5/x"}), nil)
	assertErrorCode(t, assertStatus(t, badEndpointUpd, http.StatusBadRequest), "E_VALIDATION")
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/sms/channels/"+defaultChID, "", nil), http.StatusOK)

	// List routes resolve their group path parameter (regression: templates list
	// once declared {id} while the input read path:"groupId").
	for _, listPath := range []string{
		"/api/sms/groups/" + groupID + "/templates",
		"/api/sms/groups/" + groupID + "/channels",
		"/api/sms/groups/" + groupID + "/signatures",
	} {
		if res := adminEnv.do(t, http.MethodGet, listPath, "", nil); res.status != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200 (body %s)", listPath, res.status, res.body)
		}
	}

	// Signature: must be approved to send.
	sig := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/signatures",
			mustJSON(t, map[string]any{"name": "Hive"}), nil),
		http.StatusCreated), "signature")
	sigID := stringField(t, sig, "id")
	smsApproveSignatureRow(t, pool, sigID)
	// Local manual review endpoints no longer exist: signature status cannot be
	// patched locally, and template approve is gone.
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+sigID,
		mustJSON(t, map[string]any{"status": "approved"}), nil), http.StatusUnprocessableEntity), "E_VALIDATION")
	if res := adminEnv.do(t, http.MethodPost, "/api/sms/templates/00000000-0000-4000-8000-000000000000/approve",
		mustJSON(t, map[string]any{}), nil); res.status != http.StatusNotFound {
		t.Errorf("removed template approve route status = %d, want 404", res.status)
	}

	// Template: invalid dialect rejected, valid created as draft and cannot send yet.
	bad := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/templates",
		mustJSON(t, map[string]any{"name": "bad", "category": "otp", "content": "您的{{a}}{{b}}有误"}), nil)
	assertErrorCode(t, assertStatus(t, bad, http.StatusBadRequest), "E_VALIDATION")

	tplBody := assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/templates",
			mustJSON(t, map[string]any{
				"name": "验证码", "category": "otp", "content": "【Hive】您的验证码是{{code}}，5分钟内有效。",
			}), nil),
		http.StatusCreated)
	tpl := objectField(t, tplBody, "template")
	tplID := stringField(t, tpl, "id")
	if tpl["status"] != "draft" || numberField(t, tpl, "version") != 1 {
		t.Errorf("new template = %v", tpl)
	}
	draftSend := adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "13800138000", "params": map[string]string{"code": "123456"},
	}), nil)
	assertErrorCode(t, assertStatus(t, draftSend, http.StatusConflict), "E_CONFLICT")

	// Approved provider template (review belongs to Aliyun; seeded directly);
	// send succeeds once and is idempotent per requestId.
	smsApproveTemplateRow(t, pool, tplID, "SMS_123456", "Hive")

	sendBody := map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "+86 138-0013-8000",
		"params": map[string]string{"code": "654321"}, "requestId": "req-" + suffix,
	}
	send1 := adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, sendBody), nil)
	send1Body := assertStatus(t, send1, http.StatusOK)
	msg1 := objectField(t, send1Body, "message")
	if send1Body["duplicate"] != false {
		t.Errorf("first send duplicate = %v", send1Body["duplicate"])
	}
	if msg1["status"] != "sent" || msg1["toMasked"] != "138****8000" {
		t.Errorf("message = %v", msg1)
	}
	if strings.Contains(string(send1.body), "13800138000") {
		t.Errorf("send response leaked raw phone: %s", send1.body)
	}
	fake.mu.Lock()
	callsAfterFirst := len(fake.sendCalls)
	fake.mu.Unlock()
	if callsAfterFirst != 1 {
		t.Fatalf("provider send calls = %d, want 1", callsAfterFirst)
	}
	if fake.sendCalls[0]["TemplateParam"] != `{"code":"654321"}` || fake.sendCalls[0]["SignName"] != "Hive" {
		t.Errorf("provider params = %v", fake.sendCalls[0])
	}

	replay := adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, sendBody), nil)
	replayBody := assertStatus(t, replay, http.StatusOK)
	if replayBody["duplicate"] != true {
		t.Errorf("replay duplicate = %v, want true", replayBody["duplicate"])
	}
	if stringField(t, objectField(t, replayBody, "message"), "id") != stringField(t, msg1, "id") {
		t.Errorf("replay returned a different message")
	}
	fake.mu.Lock()
	callsAfterReplay := len(fake.sendCalls)
	fake.mu.Unlock()
	if callsAfterReplay != 1 {
		t.Errorf("idempotent replay called provider again: %d", callsAfterReplay)
	}

	// Message detail masks phone/body and includes attempts.
	msgID := stringField(t, msg1, "id")
	detail := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/messages/"+msgID, "", nil), http.StatusOK)
	detailMsg := objectField(t, detail, "message")
	if detailMsg["toMasked"] != "138****8000" {
		t.Errorf("detail toMasked = %v", detailMsg["toMasked"])
	}
	if strings.Contains(stringField(t, detailMsg, "bodyMasked"), "654321") {
		t.Errorf("bodyMasked leaked template parameter: %v", detailMsg["bodyMasked"])
	}
	if len(arrayField(t, detailMsg, "attempts")) != 1 {
		t.Errorf("attempts = %v", detailMsg["attempts"])
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM sms_messages WHERE id = $1::uuid AND encode(to_sealed,'escape') LIKE '%13800138000%'`, msgID); n != 0 {
		t.Errorf("to_sealed contains plaintext phone")
	}

	// Status sync records delivered + appends usage.
	sync := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/messages/"+msgID+"/sync", "", nil), http.StatusOK)
	syncMsg := objectField(t, sync, "message")
	if syncMsg["status"] != "delivered" || sync["changed"] != true {
		t.Errorf("sync = %v", sync)
	}
	fresh := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/messages/"+msgID, "", nil), http.StatusOK), "message")
	if fresh["status"] != "delivered" {
		t.Errorf("synced status = %v, want delivered", fresh["status"])
	}
	if fresh["errorCode"] != nil || fresh["errorMessage"] != nil {
		t.Errorf("delivered message polluted with error fields: code=%v msg=%v", fresh["errorCode"], fresh["errorMessage"])
	}
	// A stale in-flight sync must not downgrade delivered back to sent or add
	// a duplicate usage event (monotonic, one event per message).
	fake.mu.Lock()
	fake.sendStatus = 1
	fake.mu.Unlock()
	stale := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/messages/"+msgID+"/sync", "", nil), http.StatusOK)
	if stale["changed"] != false {
		t.Errorf("stale sync changed delivered message: %v", stale)
	}
	fake.mu.Lock()
	fake.sendStatus = 0
	fake.mu.Unlock()
	if n := countRows(t, pool, `SELECT count(*) FROM sms_usage_events WHERE message_id = $1::uuid`, msgID); n != 2 {
		// send event + delivered event = 2; the stale sync adds nothing.
		t.Errorf("usage events for message = %d, want 2", n)
	}

	// Usage summary has no price fields.
	usage := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/usage?groupId="+groupID, "", nil), http.StatusOK)
	usageText := mustJSON(t, usage)
	for _, forbidden := range []string{"price", "amount", "cost", "cents"} {
		if strings.Contains(strings.ToLower(usageText), forbidden) {
			t.Errorf("usage response contains %q: %s", forbidden, usageText)
		}
	}
	summary := objectField(t, usage, "summary")
	if numberField(t, summary, "total") != 1 || numberField(t, summary, "delivered") != 1 || numberField(t, summary, "segments") != 1 {
		t.Errorf("usage summary = %v, want total=1 delivered=1 segments=1 (one message, one lifecycle)", summary)
	}

	// Idempotent replay resolves before prerequisite checks: edit the template
	// (which resets it to draft) and replay the same requestId → existing message.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/templates/"+tplID,
		mustJSON(t, map[string]any{"content": "【Hive】您的验证码是{{code}}，10分钟内有效。"}), nil), http.StatusOK)
	replayAfterEdit := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, sendBody), nil), http.StatusOK)
	if replayAfterEdit["duplicate"] != true || stringField(t, objectField(t, replayAfterEdit, "message"), "id") != msgID {
		t.Errorf("replay after template edit = %v", replayAfterEdit)
	}
	// Restore approved state so later cases still send successfully.
	smsApproveTemplateRow(t, pool, tplID, "SMS_123456", "Hive")

	// Provider rejection surfaces as 502 E_SMS_PROVIDER and records a failed row.
	fake.mu.Lock()
	fake.rejectCode = "isv.SMS_TEMPLATE_ILLEGAL"
	fake.mu.Unlock()
	failRes := adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "13900139000",
		"params": map[string]string{"code": "111111"},
	}), nil)
	assertErrorCode(t, assertStatus(t, failRes, http.StatusBadGateway), "E_SMS_PROVIDER")
	if n := countRows(t, pool,
		`SELECT count(*) FROM sms_messages WHERE group_id = $1::uuid AND status = 'failed' AND error_code = 'isv.SMS_TEMPLATE_ILLEGAL'`, groupID); n != 1 {
		t.Errorf("failed message rows = %d, want 1", n)
	}

	// sms:read-only account cannot send (no sms:send).
	readerID, readerName := smsSeed(t, pool, "sv", false)
	grantCapability(t, pool, readerID, "sms:read", nil)
	readerEnv := newTestEnv(t, pool, nil)
	loginOK(t, readerEnv, readerName, "sms test password 123")
	forbiddenSend := readerEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "13700137000", "params": map[string]string{"code": "222222"},
	}), nil)
	assertErrorCode(t, assertStatus(t, forbiddenSend, http.StatusForbidden), "E_FORBIDDEN")
}

func TestSMSGlobalWriteAndCrossGroupIsolation(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeAliyunSMS(t)
	smsEnv(t, pool)

	_, adminName := smsSeed(t, pool, "gw", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	g1 := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "g1" + suffix, "name": "组一"}), nil), http.StatusCreated), "group")
	g2 := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "g2" + suffix, "name": "组二"}), nil), http.StatusCreated), "group")
	g1ID, g2ID := stringField(t, g1, "id"), stringField(t, g2, "id")

	// Capabilities are global: there is no per-group membership/role ladder.
	// An sms:read account sees both groups; sms:admin can manage channels on any
	// group (no cross-group isolation by role).
	capUserID, capUserName := smsSeed(t, pool, "gwm", false)
	grantCapability(t, pool, capUserID, "sms:read", nil)
	capEnv := newTestEnv(t, pool, nil)
	loginOK(t, capEnv, capUserName, "sms test password 123")
	list := assertStatus(t, capEnv.do(t, http.MethodGet, "/api/sms/groups", "", nil), http.StatusOK)
	seen := map[string]bool{}
	for _, raw := range arrayField(t, list, "items") {
		seen[stringField(t, raw.(map[string]any), "id")] = true
	}
	if !seen[g1ID] || !seen[g2ID] {
		t.Errorf("sms:read groups missing g1/g2: %v", seen)
	}
	if res := capEnv.do(t, http.MethodPost, "/api/sms/groups/"+g2ID+"/templates",
		mustJSON(t, map[string]any{"name": "越权", "category": "notification", "content": "您好{{name}}。"}), nil); res.status != http.StatusForbidden {
		t.Errorf("sms:read create template status = %d, want 403", res.status)
	}

	// Global sms:write can create templates and signatures on any group
	// (matching the OpenAPI/CLI/permission promise), but cannot send.
	writerID, writerName := smsSeed(t, pool, "gww", false)
	grantCapability(t, pool, writerID, "sms:write", nil)
	writerEnv := newTestEnv(t, pool, nil)
	loginOK(t, writerEnv, writerName, "sms test password 123")
	tpl := objectField(t, assertStatus(t, writerEnv.do(t, http.MethodPost, "/api/sms/groups/"+g1ID+"/templates",
		mustJSON(t, map[string]any{"name": "全局写", "category": "notification", "content": "您好{{name}}，已发货。"}), nil),
		http.StatusCreated), "template")
	tplID := stringField(t, tpl, "id")
	sig := objectField(t, assertStatus(t, writerEnv.do(t, http.MethodPost, "/api/sms/groups/"+g1ID+"/signatures",
		mustJSON(t, map[string]any{"name": "全局写签名"}), nil), http.StatusCreated), "signature")
	if stringField(t, sig, "id") == "" {
		t.Errorf("signature id empty")
	}
	// /me for stored sms:write derives the implied sms:read/sms:send entries so
	// console can("sms:read") gates agree with the backend ordering.
	me := assertStatus(t, writerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	gotSlugs := map[string]bool{}
	for _, raw := range me["capabilities"].([]any) {
		gotSlugs[raw.(map[string]any)["slug"].(string)] = true
	}
	for _, slug := range []string{"sms:read", "sms:write"} {
		if !gotSlugs[slug] {
			t.Errorf("/me for sms:write grant missing implied %s: %v", slug, gotSlugs)
		}
	}
	// sms:write ("编辑短信模板") does NOT imply sending (send needs sms:send);
	// the /me implication must not publish sms:send either.
	if gotSlugs["sms:send"] {
		t.Errorf("sms:write must not derive sms:send: %v", gotSlugs)
	}
	if res := writerEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": g1ID, "templateId": tplID, "to": "13800138000",
	}), nil); res.status != http.StatusForbidden {
		t.Errorf("sms:write-only send status = %d, want 403 (body %s)", res.status, res.body)
	}
	// sms:admin implies write/send/read for /me.
	adminGrantID, adminGrantName := smsSeed(t, pool, "gwa", false)
	grantCapability(t, pool, adminGrantID, "sms:admin", nil)
	adminGrantEnv := newTestEnv(t, pool, nil)
	loginOK(t, adminGrantEnv, adminGrantName, "sms test password 123")
	meAdmin := assertStatus(t, adminGrantEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	adminSlugs := map[string]bool{}
	for _, raw := range meAdmin["capabilities"].([]any) {
		adminSlugs[raw.(map[string]any)["slug"].(string)] = true
	}
	for _, slug := range []string{"sms:read", "sms:send", "sms:write", "sms:admin"} {
		if !adminSlugs[slug] {
			t.Errorf("/me for sms:admin grant missing implied %s: %v", slug, adminSlugs)
		}
	}

	// Channel endpoint guard: loopback/private IPs and non-Aliyun public hosts
	// are rejected at write time when loopback is not allowed; an Aliyun host
	// (or loopback only in development) is fine.
	prodEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = false
	})
	loginOK(t, prodEnv, adminName, "sms test password 123")
	// Endpoint validation lives on the channel (channels own region/endpoint
	// and bind a generic RAM account). A non-Aliyun public host is rejected
	// because the bound RAM account's AccessKeyId and signed payload travel to
	// this host (a group manager must not redirect them to an arbitrary host).
	ssrfAccountID := smsCreateRamAccount(t, adminEnv, "ssrf账户-"+suffix, "AKID-SSRF-123456", "SECRET-SSRF-XYZ")
	for _, endpoint := range []string{
		"http://127.0.0.1:15499", "https://127.0.0.1/x", "http://localhost:8080",
		"https://10.0.0.5/x", "https://169.254.169.254/latest",
		"https://attacker.example.com/", "https://dysmsapi.aliyuncs.com.evil.example/",
		"https://alidns.aliyuncs.com/", "https://aliyuncs.com/",
	} {
		res := prodEnv.do(t, http.MethodPost, "/api/sms/groups/"+g1ID+"/channels", mustJSON(t, map[string]any{
			"name":         "ssrf-" + strings.ReplaceAll(strings.ReplaceAll(endpoint, "/", "-"), ":", "-"),
			"ramAccountId": ssrfAccountID, "endpoint": endpoint,
		}), nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("endpoint %q status = %d, want 400 (body %s)", endpoint, res.status, res.body)
		}
	}
	// Aliyun official https endpoints pass validation (international endpoint included).
	for _, endpoint := range []string{"https://dysmsapi.aliyuncs.com/", "https://dysmsapi.ap-southeast-1.aliyuncs.com/"} {
		res := prodEnv.do(t, http.MethodPost, "/api/sms/groups/"+g1ID+"/channels", mustJSON(t, map[string]any{
			"name":         "aliyun-ep-" + strings.ReplaceAll(strings.ReplaceAll(endpoint, "/", "-"), ".", "-") + suffix,
			"ramAccountId": ssrfAccountID, "endpoint": endpoint, "status": "draft",
		}), nil)
		if res.status != http.StatusCreated {
			t.Errorf("aliyun endpoint %q status = %d, want 201 (body %s)", endpoint, res.status, res.body)
			continue
		}
		ch := objectField(t, assertStatus(t, res, http.StatusCreated), "channel")
		assertStatus(t, prodEnv.do(t, http.MethodDelete, "/api/sms/channels/"+stringField(t, ch, "id"), "", nil), http.StatusOK)
	}
	// Channel create/update region validation.
	badRegion := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+g1ID+"/channels", mustJSON(t, map[string]any{
		"name": "过长区域-" + suffix, "ramAccountId": ssrfAccountID, "region": strings.Repeat("r", 65),
	}), nil)
	assertErrorCode(t, assertStatus(t, badRegion, http.StatusBadRequest), "E_VALIDATION")
	// Redirects from a provider are not followed: a 302 pointing at another
	// host must surface as a provider error, and the redirect target is never hit.
	redirectHits := 0
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectHits++
		_, _ = w.Write([]byte(`{"Code":"OK"}`))
	}))
	defer redirectTarget.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", redirectTarget.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirector.Close()
	redirectRamID := smsCreateRamAccount(t, adminEnv, "重定向账户-"+suffix,
		"AKID-REDIRECT-123456", "SECRET-REDIRECT-XYZ")
	redirectChannel := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+g1ID+"/channels", mustJSON(t, map[string]any{
			"name": "重定向通道", "provider": "aliyun", "status": "active",
			"ramAccountId": redirectRamID, "endpoint": redirector.URL,
		}), nil), http.StatusCreated), "channel")
	redirectTest := adminEnv.do(t, http.MethodPost, "/api/sms/channels/"+stringField(t, redirectChannel, "id")+"/test", "", nil)
	assertErrorCode(t, assertStatus(t, redirectTest, http.StatusBadGateway), "E_SMS_PROVIDER")
	if redirectHits != 0 {
		t.Errorf("provider redirect was followed: target hits = %d", redirectHits)
	}
	// Defense in depth: a legacy row written before the host allowlist (direct
	// DB insert with an arbitrary public endpoint) must not be dialed with the
	// bound RAM credentials — call-time check returns 409.
	var legacySMSID string
	if err := pool.QueryRow(context.Background(), `
INSERT INTO sms_channels (group_id, name, provider, region, endpoint, ram_account_id, config, status, priority)
VALUES ($1::uuid, $2, 'aliyun', 'cn-hangzhou', 'https://attacker.example.com/', $3::uuid, '{}'::jsonb, 'active', 9999)
RETURNING id::text`, g1ID, "legacy-sms-"+suffix, ssrfAccountID).Scan(&legacySMSID); err != nil {
		t.Fatalf("insert legacy sms channel: %v", err)
	}
	legacySmsTest := adminEnv.do(t, http.MethodPost, "/api/sms/channels/"+legacySMSID+"/test", "", nil)
	assertErrorCode(t, assertStatus(t, legacySmsTest, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(legacySmsTest.body), "endpoint 不在允许范围") {
		t.Errorf("legacy sms endpoint body = %s", legacySmsTest.body)
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM sms_channels WHERE id = $1::uuid`, legacySMSID); err != nil {
		t.Fatalf("cleanup legacy sms channel: %v", err)
	}
	_ = fake
}

func TestSMSTemplateEditResetsDraftAndDeletesCascade(t *testing.T) {
	pool := requireDatabase(t)
	smsEnv(t, pool)
	_, adminName := smsSeed(t, pool, "se", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	group := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups",
			mustJSON(t, map[string]any{"slug": "edt" + suffix, "name": "编辑组"}), nil),
		http.StatusCreated), "group")
	groupID := stringField(t, group, "id")
	tpl := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/templates",
			mustJSON(t, map[string]any{
				"name": "通知", "category": "notification", "content": "您好{{name}}，订单已发货。",
			}), nil),
		http.StatusCreated), "template")
	tplID := stringField(t, tpl, "id")
	smsApproveTemplateRow(t, pool, tplID, "SMS_9", "Hive")
	updated := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPut, "/api/sms/templates/"+tplID,
			mustJSON(t, map[string]any{"content": "您好{{name}}，订单已签收。"}), nil),
		http.StatusOK), "template")
	if updated["status"] != "draft" || numberField(t, updated, "version") != 2 {
		t.Errorf("edited template = status %v version %v, want draft/2", updated["status"], updated["version"])
	}
	// Template remains under the group; deleting group cascades and audits.
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/sms/groups/"+groupID, "", nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM sms_templates WHERE group_id = $1::uuid`, groupID); n != 0 {
		t.Errorf("templates after group delete = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'sms.group.delete' AND target_id = $1`, groupID); n != 1 {
		t.Errorf("group delete audits = %d, want 1", n)
	}
}

func TestSMSUnauthenticatedAndTokenScope(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeAliyunSMS(t)
	smsEnv(t, pool)
	anon := newTestEnv(t, pool, nil)
	if res := anon.do(t, http.MethodGet, "/api/sms/groups", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous groups status = %d, want 401", res.status)
	}

	_, adminName := smsSeed(t, pool, "st", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)
	group := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups",
			mustJSON(t, map[string]any{"slug": "tok" + suffix, "name": "令牌组"}), nil),
		http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	// Create a personal token with only sms:read and use it on the admin account.
	tok := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "sms-read", "scopes": []string{"sms:read"}}), nil), http.StatusCreated)
	secret := stringField(t, tok, "token")
	if res := doBearer(t, adminEnv, http.MethodGet, "/api/sms/groups", "", secret); res.status != http.StatusOK {
		t.Fatalf("sms:read token list status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res := doBearer(t, adminEnv, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "no" + suffix, "name": "nope"}), secret); res.status != http.StatusForbidden {
		t.Fatalf("sms:read token create group status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Status sync calls the upstream provider and mutates message/usage state, so
	// a sms:read token must be refused (needs sms:send + operator/manager role).
	tokenRamID := smsCreateRamAccount(t, adminEnv, "令牌账户-"+suffix,
		"AKID-TOKEN-1234567890", "SECRET-TOKEN-XYZ")
	channel := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
			"name": "读取令牌通道", "provider": "aliyun", "status": "active",
			"ramAccountId": tokenRamID, "endpoint": fake.server.URL,
		}), nil), http.StatusCreated), "channel")
	channelID := stringField(t, channel, "id")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/signatures",
		mustJSON(t, map[string]any{"name": "Hive"}), nil), http.StatusCreated)
	sigList := arrayField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/groups/"+groupID+"/signatures", "", nil), http.StatusOK), "items")
	sigID := stringField(t, sigList[0].(map[string]any), "id")
	smsApproveSignatureRow(t, pool, sigID)
	tpl := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/templates",
		mustJSON(t, map[string]any{"name": "令牌模板", "category": "otp", "content": "【Hive】您的验证码是{{code}}，5分钟内有效。"}), nil), http.StatusCreated), "template")
	tplID := stringField(t, tpl, "id")
	smsApproveTemplateRow(t, pool, tplID, "SMS_TOK", "Hive")
	msg := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/send",
		mustJSON(t, map[string]any{
			"groupId": groupID, "templateId": tplID, "to": "13500135000",
			"params": map[string]string{"code": "333333"},
		}), nil), http.StatusOK), "message")
	msgID := stringField(t, msg, "id")
	_ = channelID
	if res := doBearer(t, adminEnv, http.MethodPost, "/api/sms/messages/"+msgID+"/sync", "", secret); res.status != http.StatusForbidden {
		t.Fatalf("sms:read token sync status = %d, want 403 (body %s)", res.status, res.body)
	}
}

func TestSMSUsageBucketDaySeries(t *testing.T) {
	pool := requireDatabase(t)
	smsEnv(t, pool)
	suffix := randomSuffix(t)
	_, adminName := smsSeed(t, pool, "us", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")

	group := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups",
			mustJSON(t, map[string]any{"slug": "usg" + suffix, "name": "用量组"}), nil),
		http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	ctx := context.Background()
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	insertMsg := func(created time.Time, hashChar string) string {
		var id string
		if err := pool.QueryRow(ctx, `
INSERT INTO sms_messages (group_id, provider, to_masked, to_hash, status, created_at, updated_at)
VALUES ($1::uuid, 'aliyun', '138****0000', $2, 'sent', $3, $3) RETURNING id::text`,
			groupID, strings.Repeat(hashChar, 64), created).Scan(&id); err != nil {
			t.Fatalf("insert message: %v", err)
		}
		return id
	}
	insertEv := func(messageID, outcome string, segments int, at time.Time) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
INSERT INTO sms_usage_events (group_id, message_id, provider, segments, outcome, created_at)
VALUES ($1::uuid, $2::uuid, 'aliyun', $3, $4, $5)`, groupID, messageID, segments, outcome, at); err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}
	m1 := insertMsg(day1, "a")
	insertEv(m1, "sent", 2, day1)
	insertEv(m1, "delivered", 2, day1.Add(time.Minute))
	m2 := insertMsg(day1, "b")
	insertEv(m2, "failed", 1, day1.Add(2*time.Minute))
	m3 := insertMsg(day2, "c")
	insertEv(m3, "sent", 1, day2)
	insertEv(m3, "delivered", 1, day2.Add(time.Minute))

	from := url.QueryEscape(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Format(time.RFC3339))
	to := url.QueryEscape(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC).Format(time.RFC3339))
	res := assertStatus(t, adminEnv.do(t, http.MethodGet,
		"/api/sms/usage?groupId="+groupID+"&bucket=day&from="+from+"&to="+to, "", nil), http.StatusOK)
	series := arrayField(t, res, "series")
	if len(series) != 2 {
		t.Fatalf("series = %v, want 2 buckets", series)
	}
	first := series[0].(map[string]any)
	second := series[1].(map[string]any)
	if first["day"] != "2026-12-20" || second["day"] != "2026-12-21" {
		t.Fatalf("series days = %v / %v", first["day"], second["day"])
	}
	if numberField(t, first, "total") != 2 || numberField(t, first, "delivered") != 1 || numberField(t, first, "failed") != 1 || numberField(t, first, "segments") != 3 {
		t.Fatalf("day1 bucket = %v", first)
	}
	if numberField(t, second, "total") != 1 || numberField(t, second, "delivered") != 1 || numberField(t, second, "segments") != 1 {
		t.Fatalf("day2 bucket = %v", second)
	}
	summary := objectField(t, res, "summary")
	if numberField(t, summary, "total") != 3 || numberField(t, summary, "delivered") != 2 || numberField(t, summary, "failed") != 1 || numberField(t, summary, "segments") != 4 {
		t.Fatalf("summary = %v", summary)
	}
	// No price / plaintext in series response.
	text := strings.ToLower(mustJSON(t, res))
	for _, forbidden := range []string{"price", "amount", "cost", "cents"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("series response contains %q", forbidden)
		}
	}

	// Omitting bucket keeps the original response shape (no series).
	plain := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/usage?groupId="+groupID, "", nil), http.StatusOK)
	if _, ok := plain["series"]; ok {
		t.Errorf("usage without bucket returned series: %v", plain)
	}
	// bucket=day with an empty window MUST still include "series": [] (distinct
	// from the no-series legacy shape) so the client can render an all-zero card.
	emptyFrom := url.QueryEscape(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339))
	emptyTo := url.QueryEscape(time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC).Format(time.RFC3339))
	emptyRes := adminEnv.do(t, http.MethodGet,
		"/api/sms/usage?groupId="+groupID+"&bucket=day&from="+emptyFrom+"&to="+emptyTo, "", nil)
	empty := assertStatus(t, emptyRes, http.StatusOK)
	rawEmpty := string(emptyRes.body)
	if !strings.Contains(rawEmpty, `"series":[]`) {
		t.Fatalf("empty bucket=day response missing series:[]: %s", rawEmpty)
	}
	if emptySeries, ok := empty["series"].([]any); !ok || len(emptySeries) != 0 {
		t.Fatalf("empty window series = %v, want []", empty["series"])
	}
	// Invalid bucket → 400 validation.
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodGet,
		"/api/sms/usage?groupId="+groupID+"&bucket=week", "", nil), http.StatusBadRequest), "E_VALIDATION")

	// Account without any sms capability cannot read series.
	_, noCapName := smsSeed(t, pool, "usm", false)
	noCapEnv := newTestEnv(t, pool, nil)
	loginOK(t, noCapEnv, noCapName, "sms test password 123")
	if res := noCapEnv.do(t, http.MethodGet,
		"/api/sms/usage?groupId="+groupID+"&bucket=day", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("no-capability series status = %d, want 403", res.status)
	}

	// Cleanup rows created by this test.
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sms_groups WHERE id = $1::uuid`, groupID)
	})
}

func TestSMSMessageListFailedIncludesDeliveryFailed(t *testing.T) {
	pool := requireDatabase(t)
	smsEnv(t, pool)
	suffix := randomSuffix(t)
	_, adminName := smsSeed(t, pool, "mf", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")

	group := objectField(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/sms/groups",
			mustJSON(t, map[string]any{"slug": "mfg" + suffix, "name": "筛选组"}), nil),
		http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	insertMsg := func(status, hashChar string) string {
		var id string
		if err := pool.QueryRow(context.Background(), `
INSERT INTO sms_messages (group_id, provider, to_masked, to_hash, status)
VALUES ($1::uuid, 'aliyun', '138****0000', $2, $3) RETURNING id::text`,
			groupID, strings.Repeat(hashChar, 64), status).Scan(&id); err != nil {
			t.Fatalf("insert message: %v", err)
		}
		return id
	}
	failedID := insertMsg("failed", "a")
	deliveryFailedID := insertMsg("delivery_failed", "b")
	deliveredID := insertMsg("delivered", "c")
	_ = deliveredID

	// status=failed covers both send failures and delivery failures (same "失败"
	// figure as the KPI/usage aggregation).
	res := assertStatus(t, adminEnv.do(t, http.MethodGet,
		"/api/sms/messages?groupId="+groupID+"&status=failed", "", nil), http.StatusOK)
	items := arrayField(t, res, "items")
	ids := map[string]bool{}
	for _, raw := range items {
		ids[stringField(t, raw.(map[string]any), "id")] = true
	}
	if !ids[failedID] || !ids[deliveryFailedID] || ids[deliveredID] {
		t.Fatalf("status=failed items = %v, want failed+delivery_failed only", ids)
	}
	if numberField(t, res, "total") != 2 {
		t.Fatalf("status=failed total = %v, want 2", res["total"])
	}
	// delivery_failed remains an exact single-status filter.
	exact := assertStatus(t, adminEnv.do(t, http.MethodGet,
		"/api/sms/messages?groupId="+groupID+"&status=delivery_failed", "", nil), http.StatusOK)
	exactItems := arrayField(t, exact, "items")
	if len(exactItems) != 1 || stringField(t, exactItems[0].(map[string]any), "id") != deliveryFailedID {
		t.Fatalf("status=delivery_failed items = %v, want only %s", exactItems, deliveryFailedID)
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sms_groups WHERE id = $1::uuid`, groupID)
	})
}
