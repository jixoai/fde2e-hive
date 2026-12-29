package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// smsAppFixture seeds an admin session, a group, a bound RAM account and an
// ACTIVE channel pointing at the fake Dysmsapi server.
type smsAppFixture struct {
	env          *testEnv
	adminEnv     *testEnv
	groupID      string
	channelID    string
	ramAccountID string
	fake         *fakeAliyunSMS
	suffix       string
}

func seedSMSAppFixture(t *testing.T, pool *pgxpool.Pool, prefix string) *smsAppFixture {
	t.Helper()
	fake := newFakeAliyunSMS(t)
	smsEnv(t, pool)
	_, adminName := smsSeed(t, pool, prefix, true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	group := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "app" + suffix, "name": "申请组"}), nil), http.StatusCreated), "group")
	groupID := stringField(t, group, "id")
	ramID := smsCreateRamAccount(t, adminEnv, "申请账户-"+suffix, "AKID-APP-1234567890", "SECRET-APP-XYZ")
	channel := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
			"name": "申请通道-" + suffix, "provider": "aliyun", "status": "active",
			"ramAccountId": ramID, "endpoint": fake.server.URL,
		}), nil), http.StatusCreated), "channel")
	return &smsAppFixture{
		env: adminEnv, adminEnv: adminEnv, groupID: groupID,
		channelID: stringField(t, channel, "id"), ramAccountID: ramID, fake: fake, suffix: suffix,
	}
}

func (fx *smsAppFixture) createSignature(t *testing.T, name string) string {
	t.Helper()
	sig := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures", mustJSON(t, map[string]any{"name": name}), nil),
		http.StatusCreated), "signature")
	return stringField(t, sig, "id")
}

func (fx *smsAppFixture) createTemplate(t *testing.T, name, category, content string) string {
	t.Helper()
	tpl := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates", mustJSON(t, map[string]any{
			"name": name, "category": category, "content": content,
		}), nil), http.StatusCreated), "template")
	return stringField(t, tpl, "id")
}

func (fx *smsAppFixture) approveSignature(t *testing.T, sigID string) {
	t.Helper()
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+sigID,
		mustJSON(t, map[string]any{"status": "approved"}), nil), http.StatusOK)
}

func (fx *smsAppFixture) appCallsWithAction(action string) []map[string]string {
	fx.fake.mu.Lock()
	defer fx.fake.mu.Unlock()
	var out []map[string]string
	for _, call := range fx.fake.appCalls {
		if call["Action"] == action {
			out = append(out, call)
		}
	}
	return out
}

func (fx *smsAppFixture) setReject(code string) {
	fx.fake.mu.Lock()
	defer fx.fake.mu.Unlock()
	fx.fake.rejectCode = code
}

func lastAuditMeta(t *testing.T, pool *pgxpool.Pool, eventType, targetID string) (int, string) {
	t.Helper()
	var n int
	var meta string
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*), COALESCE((SELECT meta::text FROM audit_events
		   WHERE event_type = $1 AND target_id = $2 ORDER BY id DESC LIMIT 1), '')
		 FROM audit_events WHERE event_type = $1 AND target_id = $2`, eventType, targetID).Scan(&n, &meta); err != nil {
		t.Fatalf("load audit %s: %v", eventType, err)
	}
	return n, meta
}

func TestSMSProviderApplicationSignatureSubmitAndSync(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "sa")

	sigID := fx.createSignature(t, "Hive")
	if n := countRows(t, pool, `SELECT count(*) FROM sms_signatures WHERE id = $1::uuid AND status = 'draft'`, sigID); n != 1 {
		t.Fatalf("new signature not draft")
	}

	// Submit: params travel to CreateSmsSign, local status becomes submitted,
	// audit is written without any credential material.
	submitRes := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/signatures/"+sigID+"/submit", mustJSON(t, map[string]any{
			"qualificationId": 12345, "signSource": 3, "signType": 1, "remark": "官网签名",
		}), nil)
	submitBody := assertStatus(t, submitRes, http.StatusOK)
	if stringField(t, objectField(t, submitBody, "signature"), "status") != "submitted" {
		t.Errorf("submit response = %s", submitRes.body)
	}
	calls := fx.appCallsWithAction("CreateSmsSign")
	if len(calls) != 1 {
		t.Fatalf("CreateSmsSign calls = %d, want 1", len(calls))
	}
	if calls[0]["SignName"] != "Hive" || calls[0]["SignSource"] != "3" ||
		calls[0]["QualificationId"] != "12345" || calls[0]["SignType"] != "1" ||
		calls[0]["Remark"] != "官网签名" || calls[0]["Version"] != "2017-05-25" {
		t.Errorf("CreateSmsSign params = %v", calls[0])
	}
	if strings.Contains(string(submitRes.body), "SECRET-APP-XYZ") || strings.Contains(string(submitRes.body), "AKID-APP-1234567890") {
		t.Errorf("submit response leaked credentials: %s", submitRes.body)
	}
	nf, meta := lastAuditMeta(t, pool, "sms.signature.submit", sigID)
	if nf != 1 {
		t.Errorf("sms.signature.submit audits = %d, want 1", nf)
	}
	if strings.Contains(meta, "SECRET-APP-XYZ") || strings.Contains(meta, "AKID-APP") {
		t.Errorf("submit audit leaked credentials: %s", meta)
	}
	if !strings.Contains(meta, `"qualificationId": 12345`) || !strings.Contains(meta, `"signSource": 3`) {
		t.Errorf("submit audit meta = %s", meta)
	}

	// Already-submitted signature cannot be submitted again (409, no upstream).
	again := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 3}), nil)
	assertErrorCode(t, assertStatus(t, again, http.StatusConflict), "E_CONFLICT")
	if len(fx.appCallsWithAction("CreateSmsSign")) != 1 {
		t.Errorf("resubmit called provider unexpectedly")
	}

	// Sync maps 1 → approved.
	fx.fake.mu.Lock()
	fx.fake.signStatus = "1"
	fx.fake.mu.Unlock()
	syncRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/sync", "", nil)
	syncBody := assertStatus(t, syncRes, http.StatusOK)
	if syncBody["changed"] != true || stringField(t, objectField(t, syncBody, "signature"), "status") != "approved" {
		t.Errorf("sync 1 = %s", syncRes.body)
	}
	if runs := fx.appCallsWithAction("GetSmsSign"); len(runs) != 1 || runs[0]["SignName"] != "Hive" {
		t.Errorf("GetSmsSign calls = %v", runs)
	}
	nf, meta = lastAuditMeta(t, pool, "sms.signature.sync", sigID)
	if nf != 1 || !strings.Contains(meta, `"to": "approved"`) {
		t.Errorf("sync audit n=%d meta=%s", nf, meta)
	}
	if strings.Contains(string(syncRes.body), "RAW-REJECT-SECRET") || strings.Contains(meta, "RAW-REJECT-SECRET") {
		t.Errorf("sync leaked upstream reject info: body=%s meta=%s", syncRes.body, meta)
	}

	// Approved stays approved when upstream still reports approved (no audit spam).
	stable := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/sync", "", nil), http.StatusOK)
	if stable["changed"] != false || stringField(t, objectField(t, stable, "signature"), "status") != "approved" {
		t.Errorf("stable sync = %v", stable)
	}
	if nf, _ := lastAuditMeta(t, pool, "sms.signature.sync", sigID); nf != 1 {
		t.Errorf("no-op sync wrote audit: %d", nf)
	}

	// Remaining status mappings on fresh signatures: 0 submitted, 2 rejected,
	// 10 disabled. Rejected can be re-submitted.
	sigStates := []struct {
		status string
		seed   string
		resub  bool
	}{
		{"submitted", "0", false},
		{"rejected", "2", true},
		{"disabled", "10", false},
	}
	for _, tc := range sigStates {
		t.Run(tc.status, func(t *testing.T) {
			id := fx.createSignature(t, "Hive"+tc.status)
			fx.approveSignature(t, id)
			fx.fake.mu.Lock()
			fx.fake.signStatus = tc.seed
			fx.fake.mu.Unlock()
			res := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+id+"/sync", "", nil), http.StatusOK)
			if stringField(t, objectField(t, res, "signature"), "status") != tc.status {
				t.Errorf("status = %v, want %s", objectField(t, res, "signature")["status"], tc.status)
			}
			if tc.resub {
				fx.fake.mu.Lock()
				fx.fake.rejectCode = ""
				fx.fake.mu.Unlock()
				fx.fake.mu.Lock()
				fx.fake.signStatus = "0"
				fx.fake.mu.Unlock()
				re := assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
					"/api/sms/signatures/"+id+"/submit", mustJSON(t, map[string]any{
						"qualificationId": 1, "signSource": 0,
					}), nil), http.StatusOK)
				if stringField(t, objectField(t, re, "signature"), "status") != "submitted" {
					t.Errorf("resubmit rejected signature = %v", re)
				}
			}
		})
	}
}

func TestSMSProviderApplicationTemplateSubmitAndSync(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "ta")
	sigID := fx.createSignature(t, "FDE2E")
	fx.approveSignature(t, sigID)

	tplID := fx.createTemplate(t, "验证码", "otp", "【FDE2E】您的验证码是{{code}}，5分钟内有效。")

	// Explicit rule with wrong key set → 400 and no upstream call.
	badRule := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E", "templateRule": `{"pin":"numberCaptcha"}`}), nil)
	assertErrorCode(t, assertStatus(t, badRule, http.StatusBadRequest), "E_VALIDATION")
	if len(fx.appCallsWithAction("CreateSmsTemplate")) != 0 {
		t.Fatal("invalid templateRule still called provider")
	}

	// Auto rule + submit: {{}}→${}, 【sign】 stripped, TemplateType 0, rule generated.
	submitRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	submitBody := assertStatus(t, submitRes, http.StatusOK)
	tpl := objectField(t, submitBody, "template")
	if stringField(t, tpl, "status") != "submitted" {
		t.Errorf("submit status = %v", tpl["status"])
	}
	refs := objectField(t, tpl, "providerRefs")
	aliyunRef := objectField(t, refs, "aliyun")
	if stringField(t, aliyunRef, "templateCode") != "SMS_NEW" || stringField(t, aliyunRef, "signName") != "FDE2E" {
		t.Errorf("providerRefs = %v", refs)
	}
	calls := fx.appCallsWithAction("CreateSmsTemplate")
	if len(calls) != 1 {
		t.Fatalf("CreateSmsTemplate calls = %d, want 1", len(calls))
	}
	call := calls[0]
	if call["TemplateName"] != "验证码" ||
		call["TemplateContent"] != "您的验证码是${code}，5分钟内有效。" ||
		call["TemplateType"] != "0" ||
		call["RelatedSignName"] != "FDE2E" ||
		call["TemplateRule"] != `{"code":"numberCaptcha"}` {
		t.Errorf("CreateSmsTemplate params = %v", call)
	}
	if _, ok := call["Remark"]; ok {
		t.Errorf("omitted remark sent: %v", call["Remark"])
	}
	nf, meta := lastAuditMeta(t, pool, "sms.template.submit", tplID)
	if nf != 1 || !strings.Contains(meta, `"templateCode": "SMS_NEW"`) {
		t.Errorf("template submit audit n=%d meta=%s", nf, meta)
	}

	// Submitted template cannot be submitted again.
	again := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit", mustJSON(t, map[string]any{}), nil)
	assertErrorCode(t, assertStatus(t, again, http.StatusConflict), "E_CONFLICT")

	// Sync: 1 → approved; then send uses the saved templateCode (closed loop).
	fx.fake.mu.Lock()
	fx.fake.templateStatus = "1"
	fx.fake.mu.Unlock()
	syncRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil)
	syncBody := assertStatus(t, syncRes, http.StatusOK)
	if syncBody["changed"] != true || stringField(t, objectField(t, syncBody, "template"), "status") != "approved" {
		t.Errorf("template sync 1 = %s", syncRes.body)
	}
	if runs := fx.appCallsWithAction("GetSmsTemplate"); len(runs) != 1 || runs[0]["TemplateCode"] != "SMS_NEW" {
		t.Errorf("GetSmsTemplate calls = %v", runs)
	}
	if strings.Contains(string(syncRes.body), "RAW-REJECT-SECRET") {
		t.Errorf("template sync leaked reject info: %s", syncRes.body)
	}
	sendBody := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": fx.groupID, "templateId": tplID, "to": "13800138000",
		"params": map[string]string{"code": "123456"},
	}), nil), http.StatusOK)
	if stringField(t, objectField(t, sendBody, "message"), "status") != "sent" {
		t.Errorf("send after sync = %v", sendBody)
	}
	fx.fake.mu.Lock()
	sendCall := fx.fake.sendCalls[len(fx.fake.sendCalls)-1]
	fx.fake.mu.Unlock()
	if sendCall["TemplateCode"] != "SMS_NEW" || sendCall["SignName"] != "FDE2E" {
		t.Errorf("SendSms params after template submit = %v", sendCall)
	}

	// Explicit rule accepted; notification maps TemplateType 1 + others rule.
	notifID := fx.createTemplate(t, "通知", "notification", "【FDE2E】您好{{name}}，订单已发货。")
	notifRes := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+notifID+"/submit",
		mustJSON(t, map[string]any{
			"signName": "FDE2E", "templateRule": `{"name":"others"}`, "remark": "通知模板",
		}), nil), http.StatusOK)
	_ = notifRes
	notifCalls := fx.appCallsWithAction("CreateSmsTemplate")
	notifCall := notifCalls[len(notifCalls)-1]
	if notifCall["TemplateType"] != "1" || notifCall["TemplateContent"] != "您好${name}，订单已发货。" ||
		notifCall["TemplateRule"] != `{"name":"others"}` || notifCall["Remark"] != "通知模板" {
		t.Errorf("notification CreateSmsTemplate params = %v", notifCall)
	}

	// Template sync rejected/disabled/submitted mappings.
	stateCases := []struct {
		raw  string
		want string
	}{{"2", "rejected"}, {"10", "disabled"}, {"0", "submitted"}, {"1", "approved"}}
	for _, tc := range stateCases {
		fx.fake.mu.Lock()
		fx.fake.templateStatus = tc.raw
		fx.fake.mu.Unlock()
		res := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil), http.StatusOK)
		if stringField(t, objectField(t, res, "template"), "status") != tc.want {
			t.Errorf("template status %s = %v, want %s", tc.raw, objectField(t, res, "template")["status"], tc.want)
		}
	}
}

func TestSMSProviderApplicationValidation(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "tv")

	// Template name >30 chars rejected before any upstream call.
	longTpl := fx.createTemplate(t, strings.Repeat("名", 31), "notification", "您好{{name}}。")
	sigID := fx.createSignature(t, "FDE2E")
	fx.approveSignature(t, sigID)
	longRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+longTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, longRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(longRes.body), "30") {
		t.Errorf("long name message = %s", longRes.body)
	}

	// Related sign not approved → 409 and no upstream call.
	draftSigID := fx.createSignature(t, "未过签")
	_ = draftSigID
	unapprovedTpl := fx.createTemplate(t, "通知", "notification", "您好{{name}}。")
	unapprovedRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "未过签"}), nil)
	assertErrorCode(t, assertStatus(t, unapprovedRes, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(unapprovedRes.body), "未过签") {
		t.Errorf("unapproved sign message = %s", unapprovedRes.body)
	}
	// Explicit unknown signName is also 409 (never silently uses another sign).
	unknownRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "不存在签名"}), nil)
	assertErrorCode(t, assertStatus(t, unknownRes, http.StatusConflict), "E_CONFLICT")
	if len(fx.appCallsWithAction("CreateSmsTemplate")) != 0 {
		t.Fatal("validation failure still called provider")
	}

	// No templateCode → sync 409, without an upstream call.
	noCodeRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, noCodeRes, http.StatusConflict), "E_CONFLICT")
	if len(fx.appCallsWithAction("GetSmsTemplate")) != 0 {
		t.Fatal("sync without templateCode called provider")
	}

	// Signature submit body validation: qualificationId must be positive
	// (schema minimum yields 422 E_VALIDATION).
	badQual := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 0, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, badQual, http.StatusUnprocessableEntity), "E_VALIDATION")
	badSource := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 9}), nil)
	assertErrorCode(t, assertStatus(t, badSource, http.StatusUnprocessableEntity), "E_VALIDATION")

	// Disabled bound RAM account → 409 on submit (same semantics as send),
	// checked before any upstream call.
	draftSig2 := fx.createSignature(t, "停用账户签名")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+fx.ramAccountID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil), http.StatusOK)
	disabledSig := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+draftSig2+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, disabledSig, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(disabledSig.body), "停用") {
		t.Errorf("disabled account message = %s", disabledSig.body)
	}
}

func TestSMSProviderApplicationChannelAndErrors(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "te")

	// Group with no active channel → 409 on signature submit for a member
	// scoped to that group (signature/template must belong to that group).
	emptyGroup := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups", mustJSON(t, map[string]any{"slug": "noch" + fx.suffix, "name": "无通道组"}), nil),
		http.StatusCreated), "group")
	emptyGroupID := stringField(t, emptyGroup, "id")
	sig := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+emptyGroupID+"/signatures", mustJSON(t, map[string]any{"name": "Chless"}), nil),
		http.StatusCreated), "signature")
	noChannel := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+stringField(t, sig, "id")+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, noChannel, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(noChannel.body), "没有已启用的短信通道") {
		t.Errorf("no channel message = %s", noChannel.body)
	}

	// Upstream error: 502 E_SMS_PROVIDER with fixed text; raw upstream
	// Message and RejectInfo must not appear in response or audit rows.
	sigID := fx.createSignature(t, "Hive")
	fx.setReject("NoPermission")
	failRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, failRes, http.StatusBadGateway), "E_SMS_PROVIDER")
	if !strings.Contains(string(failRes.body), "AccessKey 权限不足") {
		t.Errorf("NoPermission mapping missing: %s", failRes.body)
	}
	for _, secret := range []string{"RAW-REJECT-SECRET", "RAW-UPSTREAM-SECRET"} {
		if strings.Contains(string(failRes.body), secret) {
			t.Errorf("error response echoed %s: %s", secret, failRes.body)
		}
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'sms.signature.submit' AND target_id = $1`, sigID); n != 0 {
		t.Errorf("failed submit wrote audit: %d", n)
	}
	// Signature stays draft after failed upstream submission.
	if n := countRows(t, pool, `SELECT count(*) FROM sms_signatures WHERE id = $1::uuid AND status = 'draft'`, sigID); n != 1 {
		t.Errorf("failed submit changed status")
	}

	// Sync upstream error is also 502 fixed text.
	fx.setReject("")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil), http.StatusOK)
	fx.setReject("isp.RAM_PERMISSION_DENY")
	syncFail := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, syncFail, http.StatusBadGateway), "E_SMS_PROVIDER")
	for _, secret := range []string{"RAW-REJECT-SECRET", "RAW-UPSTREAM-SECRET"} {
		if strings.Contains(string(syncFail.body), secret) {
			t.Errorf("sync error response echoed %s: %s", secret, syncFail.body)
		}
	}
	// No audit rows contain the raw text.
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type LIKE 'sms.%' AND (meta::text LIKE '%RAW-REJECT-SECRET%' OR meta::text LIKE '%RAW-UPSTREAM-SECRET%')`); n != 0 {
		t.Errorf("audit rows leaked upstream raw text: %d", n)
	}

	// Read-only token (sms:read) cannot submit or sync; upstream is not called.
	fx.setReject("")
	tok := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "sms-read-app", "scopes": []string{"sms:read"}}), nil), http.StatusCreated)
	readSecret := stringField(t, tok, "token")
	before := len(fx.appCallsWithAction("CreateSmsSign")) + len(fx.appCallsWithAction("GetSmsSign"))
	sigID2 := fx.createSignature(t, "只读签名")
	for _, path := range []string{"/api/sms/signatures/" + sigID2 + "/submit", "/api/sms/signatures/" + sigID2 + "/sync"} {
		body := ""
		if strings.HasSuffix(path, "/submit") {
			body = mustJSON(t, map[string]any{"qualificationId": 1, "signSource": 0})
		}
		res := doBearer(t, fx.adminEnv, http.MethodPost, path, body, readSecret)
		assertErrorCode(t, assertStatus(t, res, http.StatusForbidden), "E_FORBIDDEN")
	}
	tplID := fx.createTemplate(t, "只读模板", "notification", "您好{{name}}。")
	for _, path := range []string{"/api/sms/templates/" + tplID + "/submit", "/api/sms/templates/" + tplID + "/sync"} {
		body := ""
		if strings.HasSuffix(path, "/submit") {
			body = mustJSON(t, map[string]any{})
		}
		res := doBearer(t, fx.adminEnv, http.MethodPost, path, body, readSecret)
		assertErrorCode(t, assertStatus(t, res, http.StatusForbidden), "E_FORBIDDEN")
	}
	after := len(fx.appCallsWithAction("CreateSmsSign")) + len(fx.appCallsWithAction("GetSmsSign"))
	if after != before {
		t.Errorf("sms:read token still called provider (%d → %d)", before, after)
	}

	// Group viewer (read-only role) is also 403.
	memberID, memberName := smsSeed(t, pool, "appv", false)
	memberEnv := newTestEnv(t, pool, nil)
	loginOK(t, memberEnv, memberName, "sms test password 123")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/sms/groups/"+fx.groupID+"/members/"+memberID,
		mustJSON(t, map[string]any{"role": "viewer"}), nil), http.StatusOK)
	viewerSigID := fx.createSignature(t, "查看签名")
	viewerRes := memberEnv.do(t, http.MethodPost, "/api/sms/signatures/"+viewerSigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, viewerRes, http.StatusForbidden), "E_FORBIDDEN")
}
