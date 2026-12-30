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
	pool         *pgxpool.Pool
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
		env: adminEnv, adminEnv: adminEnv, pool: pool, groupID: groupID,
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

// approveSignature seeds an approved local signature row directly. Manual
// local approval no longer exists (review belongs to Aliyun); tests that need
// an approved signature prerequisite seed the row.
func (fx *smsAppFixture) approveSignature(t *testing.T, sigID string) {
	t.Helper()
	smsApproveSignatureRow(t, fx.pool, sigID)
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
				fx.fake.signStatus = "0"
				fx.fake.mu.Unlock()
				createsBefore := len(fx.appCallsWithAction("CreateSmsSign"))
				re := assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
					"/api/sms/signatures/"+id+"/submit", mustJSON(t, map[string]any{
						"qualificationId": 1, "signSource": 0, "remark": "重新提交说明",
					}), nil), http.StatusOK)
				if stringField(t, objectField(t, re, "signature"), "status") != "submitted" {
					t.Errorf("resubmit rejected signature = %v", re)
				}
				// Rejected resubmission uses UpdateSmsSign, never CreateSmsSign.
				if len(fx.appCallsWithAction("CreateSmsSign")) != createsBefore {
					t.Errorf("rejected resubmit called CreateSmsSign")
				}
				updates := fx.appCallsWithAction("UpdateSmsSign")
				if len(updates) != 1 || updates[0]["SignName"] != "Hive"+tc.status ||
					updates[0]["QualificationId"] != "1" || updates[0]["SignSource"] != "0" ||
					updates[0]["Remark"] != "重新提交说明" {
					t.Errorf("UpdateSmsSign calls = %v", updates)
				}
				if nf, meta := lastAuditMeta(t, pool, "sms.signature.submit", id); nf != 1 ||
					!strings.Contains(meta, `"resubmit": true`) || !strings.Contains(meta, `"from": "rejected"`) {
					t.Errorf("resubmit audit n=%d meta=%s", nf, meta)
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
	if nf, meta := lastAuditMeta(t, pool, "sms.template.sync", tplID); nf != 1 ||
		!strings.Contains(meta, `"to": "approved"`) || !strings.Contains(meta, `"from": "submitted"`) {
		t.Errorf("template sync audit n=%d meta=%s", nf, meta)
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

	// Marketing template: TemplateType=2 and the response carries the
	// enterprise-certification note (does not block submission).
	fx.fake.mu.Lock()
	fx.fake.templateCode = "SMS_MKT"
	fx.fake.mu.Unlock()
	mktID := fx.createTemplate(t, "推广", "marketing", "【FDE2E】会员{{name}}专享优惠，拒收请回复R")
	mktRes := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+mktID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil), http.StatusOK)
	if note := stringField(t, mktRes, "note"); !strings.Contains(note, "企业认证") {
		t.Errorf("marketing submit note = %q, want enterprise-cert note", note)
	}
	mktCalls := fx.appCallsWithAction("CreateSmsTemplate")
	mktCall := mktCalls[len(mktCalls)-1]
	if mktCall["TemplateType"] != "2" || mktCall["TemplateContent"] != "会员${name}专享优惠，拒收请回复R" ||
		mktCall["TemplateRule"] != `{"name":"others"}` {
		t.Errorf("marketing CreateSmsTemplate params = %v", mktCall)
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

	// Related sign not approved → 409 and no upstream call; the conflict
	// message must not echo the caller-supplied sign name.
	draftSigID := fx.createSignature(t, "未过签")
	_ = draftSigID
	unapprovedTpl := fx.createTemplate(t, "通知", "notification", "您好{{name}}。")
	unapprovedRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "未过签"}), nil)
	assertErrorCode(t, assertStatus(t, unapprovedRes, http.StatusConflict), "E_CONFLICT")
	if strings.Contains(string(unapprovedRes.body), "未过签") {
		t.Errorf("unapproved sign 409 echoed caller input: %s", unapprovedRes.body)
	}
	// Explicit unknown signName is also 409 (never silently uses another sign).
	unknownRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "不存在签名"}), nil)
	assertErrorCode(t, assertStatus(t, unknownRes, http.StatusConflict), "E_CONFLICT")
	if strings.Contains(string(unknownRes.body), "不存在签名") {
		t.Errorf("unknown sign 409 echoed caller input: %s", unknownRes.body)
	}
	// signName longer than 25 characters violates the schema (422) and the
	// rejected value is not reflected in the error body.
	tooLongSign := strings.Repeat("签", 26)
	maxLenRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/submit",
		mustJSON(t, map[string]any{"signName": tooLongSign}), nil)
	assertErrorCode(t, assertStatus(t, maxLenRes, http.StatusUnprocessableEntity), "E_VALIDATION")
	if strings.Contains(string(maxLenRes.body), tooLongSign) {
		t.Errorf("signName maxLength error echoed input: %s", maxLenRes.body)
	}

	// Dialect: a mismatched prefix leaves 【】 in the converted content → 400.
	mismatchTpl := fx.createTemplate(t, "通知前缀", "notification", "【Hive】您好{{name}}。")
	mismatchRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+mismatchTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, mismatchRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(mismatchRes.body), "【】") {
		t.Errorf("mismatched prefix message = %s", mismatchRes.body)
	}
	// Literal ${price} is not Hive dialect → 400.
	literalTpl := fx.createTemplate(t, "价格", "notification", "价格 ${price} 元，{{name}} 下单。")
	literalRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+literalTpl+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, literalRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(literalRes.body), "${") {
		t.Errorf("literal ${ message = %s", literalRes.body)
	}
	if len(fx.appCallsWithAction("CreateSmsTemplate")) != 0 {
		t.Fatal("validation failure still called provider")
	}

	// Draft template cannot be synced: the state gate fires before the code
	// check, without an upstream call.
	draftSyncRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+unapprovedTpl+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, draftSyncRes, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(draftSyncRes.body), "模板未提交审核，无法同步审核状态") {
		t.Errorf("draft sync message = %s", draftSyncRes.body)
	}
	if len(fx.appCallsWithAction("GetSmsTemplate")) != 0 {
		t.Fatal("draft sync called provider")
	}

	// Signature submit body validation: qualificationId must be positive
	// (schema minimum yields 422 E_VALIDATION).
	badQual := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 0, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, badQual, http.StatusUnprocessableEntity), "E_VALIDATION")
	badSource := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 9}), nil)
	assertErrorCode(t, assertStatus(t, badSource, http.StatusUnprocessableEntity), "E_VALIDATION")

	// Signature name provider precheck (2–18 runes, no brackets/spaces) runs
	// before any upstream or channel work; local registration still allows
	// 2–25 so the precheck is what rejects these names.
	spaceSig := fx.createSignature(t, "Hive 名")
	spaceRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+spaceSig+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, spaceRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(spaceRes.body), "2–18") {
		t.Errorf("sign name precheck message = %s", spaceRes.body)
	}
	longSig := fx.createSignature(t, strings.Repeat("签", 20))
	longSigRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+longSig+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, longSigRes, http.StatusBadRequest), "E_VALIDATION")
	// The precheck runs before the signature/active-channel/credential work
	// and before any upstream call. No upstream call happened in this test yet,
	// so the disabled-account case below is what must be reached next instead.
	if n := len(fx.appCallsWithAction("CreateSmsSign")); n != 0 {
		t.Errorf("precheck failure called provider: %d", n)
	}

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

	// Non-admin with sms:write may submit and sync; every response carries
	// Cache-Control: no-store.
	mgrID, mgrName := smsSeed(t, pool, "appm", false)
	grantCapability(t, pool, mgrID, "sms:write", nil)
	mgrEnv := smsEnv(t, pool)
	loginOK(t, mgrEnv, mgrName, "sms test password 123")
	mgrSigID := fx.createSignature(t, "经管理理")
	mgrSubmit := mgrEnv.do(t, http.MethodPost, "/api/sms/signatures/"+mgrSigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	mgrBody := assertStatus(t, mgrSubmit, http.StatusOK)
	if mgrSubmit.header.Get("Cache-Control") != "no-store" {
		t.Errorf("manager submit Cache-Control = %q, want no-store", mgrSubmit.header.Get("Cache-Control"))
	}
	if stringField(t, objectField(t, mgrBody, "signature"), "status") != "submitted" {
		t.Errorf("manager submit = %v", mgrBody)
	}
	mgrSync := mgrEnv.do(t, http.MethodPost, "/api/sms/signatures/"+mgrSigID+"/sync", "", nil)
	assertStatus(t, mgrSync, http.StatusOK)
	if mgrSync.header.Get("Cache-Control") != "no-store" {
		t.Errorf("manager sync Cache-Control = %q, want no-store", mgrSync.header.Get("Cache-Control"))
	}
	fx.approveSignature(t, mgrSigID)
	mgrTplID := fx.createTemplate(t, "管理模板", "notification", "您好{{name}}。")
	mgrTplSubmit := mgrEnv.do(t, http.MethodPost, "/api/sms/templates/"+mgrTplID+"/submit",
		mustJSON(t, map[string]any{"signName": "经管理理"}), nil)
	assertStatus(t, mgrTplSubmit, http.StatusOK)
	if mgrTplSubmit.header.Get("Cache-Control") != "no-store" {
		t.Errorf("manager template submit Cache-Control = %q, want no-store", mgrTplSubmit.header.Get("Cache-Control"))
	}

	// Disabled group: submit/sync return 409 (same as send).
	disabledGroup := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups", mustJSON(t, map[string]any{"slug": "dis" + fx.suffix, "name": "停用组"}), nil),
		http.StatusCreated), "group")
	disabledGroupID := stringField(t, disabledGroup, "id")
	disabledRamID := smsCreateRamAccount(t, fx.adminEnv, "停用组账户-"+fx.suffix, "AKID-DIS-1234567890", "SECRET-DIS-XYZ")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+disabledGroupID+"/channels",
		mustJSON(t, map[string]any{
			"name": "停用组通道", "provider": "aliyun", "status": "active",
			"ramAccountId": disabledRamID, "endpoint": fx.fake.server.URL,
		}), nil), http.StatusCreated)
	disabledSig := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+disabledGroupID+"/signatures", mustJSON(t, map[string]any{"name": "停铭"}), nil),
		http.StatusCreated), "signature")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPatch, "/api/sms/groups/"+disabledGroupID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil), http.StatusOK)
	disabledGroupSubmit := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/signatures/"+stringField(t, disabledSig, "id")+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, disabledGroupSubmit, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(disabledGroupSubmit.body), "分组已停用") {
		t.Errorf("disabled group message = %s", disabledGroupSubmit.body)
	}

	// sms:read-only account is also 403 on submit/sync/sync-remote.
	readerID, readerName := smsSeed(t, pool, "appv", false)
	grantCapability(t, pool, readerID, "sms:read", nil)
	readerEnv := newTestEnv(t, pool, nil)
	loginOK(t, readerEnv, readerName, "sms test password 123")
	viewerSigID := fx.createSignature(t, "查看签名")
	viewerRes := readerEnv.do(t, http.MethodPost, "/api/sms/signatures/"+viewerSigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, viewerRes, http.StatusForbidden), "E_FORBIDDEN")
	for _, path := range []string{
		"/api/sms/groups/" + fx.groupID + "/signatures/sync-remote",
		"/api/sms/groups/" + fx.groupID + "/templates/sync-remote",
	} {
		res := readerEnv.do(t, http.MethodPost, path, "", nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusForbidden), "E_FORBIDDEN")
	}
}

func TestSMSProviderApplicationEditResetsCodeAndRejectedResubmit(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "er")
	sigID := fx.createSignature(t, "FDE2E")
	fx.approveSignature(t, sigID)

	tplID := fx.createTemplate(t, "验证码", "otp", "【FDE2E】您的验证码是{{code}}，5分钟内有效。")
	submitRes := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil), http.StatusOK)
	aliyunRef := objectField(t, objectField(t, objectField(t, submitRes, "template"), "providerRefs"), "aliyun")
	if stringField(t, aliyunRef, "templateCode") != "SMS_NEW" {
		t.Fatalf("submit providerRefs = %v", aliyunRef)
	}
	fx.fake.mu.Lock()
	fx.fake.templateStatus = "1"
	fx.fake.mu.Unlock()
	assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil), http.StatusOK)

	// P1-2: editing content of an approved template resets draft and clears the
	// stale templateCode (signName kept) so the old code cannot be synced/sent.
	editRes := assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/sms/templates/"+tplID,
		mustJSON(t, map[string]any{"content": "【FDE2E】您的验证码是{{code}}，10分钟内有效。"}), nil), http.StatusOK)
	edited := objectField(t, editRes, "template")
	editedRef := objectField(t, objectField(t, edited, "providerRefs"), "aliyun")
	if stringField(t, edited, "status") != "draft" || numberField(t, edited, "version") != 2 {
		t.Errorf("edited template = %v", edited)
	}
	if _, present := editedRef["templateCode"]; present || stringField(t, editedRef, "signName") != "FDE2E" {
		t.Errorf("edited providerRefs = %v, want templateCode cleared + signName kept", editedRef)
	}
	// draft + no code: /sync is a 409 and never calls GetSmsTemplate.
	syncDraft := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, syncDraft, http.StatusConflict), "E_CONFLICT")
	// draft: /send is refused (not approved), even with a request that used to work.
	sendDraft := fx.adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": fx.groupID, "templateId": tplID, "to": "13800138000",
		"params": map[string]string{"code": "123456"},
	}), nil)
	assertErrorCode(t, assertStatus(t, sendDraft, http.StatusConflict), "E_CONFLICT")
	// A direct providerRefs patch without content change cannot resurrect send either
	// (status stays draft).
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/sms/templates/"+tplID,
		mustJSON(t, map[string]any{"providerRefs": map[string]any{"aliyun": map[string]any{"templateCode": "SMS_OLD"}}}), nil), http.StatusOK)
	if sendRow := fx.adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": fx.groupID, "templateId": tplID, "to": "13800138000",
		"params": map[string]string{"code": "123456"},
	}), nil); sendRow.status != http.StatusConflict {
		t.Errorf("draft send with direct code patch status = %d, want 409", sendRow.status)
	}
	// Back to draft without code for the resubmit path.
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/sms/templates/"+tplID,
		mustJSON(t, map[string]any{"content": "【FDE2E】您的验证码是{{code}}，15分钟内有效。"}), nil), http.StatusOK)

	// Draft → submit creates a new application (CreateSmsTemplate) with a new code.
	fx.fake.mu.Lock()
	fx.fake.templateCode = "SMS_V3"
	fx.fake.mu.Unlock()
	resubmitDraft := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil), http.StatusOK)
	draftRef := objectField(t, objectField(t, objectField(t, resubmitDraft, "template"), "providerRefs"), "aliyun")
	if stringField(t, draftRef, "templateCode") != "SMS_V3" || len(fx.appCallsWithAction("CreateSmsTemplate")) != 2 {
		t.Errorf("resubmit after edit = %v, creates=%d", draftRef, len(fx.appCallsWithAction("CreateSmsTemplate")))
	}

	// P1-3: template rejected upstream → sync → submit goes through
	// UpdateSmsTemplate with the stored templateCode (never CreateSmsTemplate).
	fx.fake.mu.Lock()
	fx.fake.templateStatus = "2"
	fx.fake.templateCode = "" // UpdateSmsTemplate echoes RequestId only
	fx.fake.mu.Unlock()
	rejSync := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil), http.StatusOK)
	if stringField(t, objectField(t, rejSync, "template"), "status") != "rejected" {
		t.Fatalf("template rejected sync = %v", rejSync)
	}
	createsBefore := len(fx.appCallsWithAction("CreateSmsTemplate"))
	rejSubmit := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E", "remark": "已按反馈修改"}), nil), http.StatusOK)
	rejTpl := objectField(t, rejSubmit, "template")
	rejRef := objectField(t, objectField(t, rejTpl, "providerRefs"), "aliyun")
	if stringField(t, rejTpl, "status") != "submitted" || stringField(t, rejRef, "templateCode") != "SMS_V3" {
		t.Errorf("rejected resubmit template = %v refs=%v", rejTpl, rejRef)
	}
	if len(fx.appCallsWithAction("CreateSmsTemplate")) != createsBefore {
		t.Errorf("rejected template resubmit called CreateSmsTemplate")
	}
	updates := fx.appCallsWithAction("UpdateSmsTemplate")
	if len(updates) != 1 || updates[0]["TemplateCode"] != "SMS_V3" ||
		updates[0]["TemplateName"] != "验证码" || updates[0]["Remark"] != "已按反馈修改" ||
		updates[0]["TemplateContent"] != "您的验证码是${code}，15分钟内有效。" ||
		updates[0]["TemplateType"] != "0" || updates[0]["RelatedSignName"] != "FDE2E" ||
		updates[0]["TemplateRule"] != `{"code":"numberCaptcha"}` {
		t.Errorf("UpdateSmsTemplate params = %v", updates)
	}
	if nf, meta := lastAuditMeta(t, pool, "sms.template.submit", tplID); nf != 3 ||
		!strings.Contains(meta, `"from": "rejected"`) || !strings.Contains(meta, `"resubmit": true`) {
		t.Errorf("resubmit audit n=%d meta=%s", nf, meta)
	}

	// Rejected template whose providerRefs lost its templateCode cannot be
	// resubmitted in place → 409, no upstream call.
	if _, err := pool.Exec(context.Background(),
		`UPDATE sms_templates SET status = 'rejected', provider_refs = '{"aliyun":{"signName":"FDE2E"}}'::jsonb WHERE id = $1::uuid`, tplID); err != nil {
		t.Fatalf("strip template code: %v", err)
	}
	noCodeResubmit := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, noCodeResubmit, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(noCodeResubmit.body), "templateCode") {
		t.Errorf("rejected without code message = %s", noCodeResubmit.body)
	}
	if len(fx.appCallsWithAction("UpdateSmsTemplate")) != 1 {
		t.Errorf("409 resubmit still called provider")
	}
}

// P2-1: an unknown but identifier-shaped upstream Code must not be reflected in
// the HTTP error body (only the known whitelist may appear in hints/details).
func TestSMSProviderUnknownCodeNotReflected(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "uc")
	sigID := fx.createSignature(t, "Hive")
	fx.setReject("isv.UNKNOWN_X")
	res := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, res, http.StatusBadGateway), "E_SMS_PROVIDER")
	if strings.Contains(string(res.body), "isv.UNKNOWN_X") {
		t.Errorf("unknown provider code reflected in response: %s", res.body)
	}
	// A known code may still appear in hint/detail.
	fx.approveSignature(t, sigID)
	fx.setReject("TemplateNameExist")
	tplID := fx.createTemplate(t, "通知", "notification", "您好{{name}}。")
	tplRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/submit",
		mustJSON(t, map[string]any{}), nil)
	assertErrorCode(t, assertStatus(t, tplRes, http.StatusBadGateway), "E_SMS_PROVIDER")
	if !strings.Contains(string(tplRes.body), "模板名称已存在") {
		t.Errorf("known TemplateNameExist mapping missing: %s", tplRes.body)
	}
	if strings.Contains(string(tplRes.body), "RAW-UPSTREAM-SECRET") || strings.Contains(string(tplRes.body), "RAW-REJECT-SECRET") {
		t.Errorf("known code response echoed raw upstream text: %s", tplRes.body)
	}
}

// P2: signature naming/sync rules. Only draft signatures may be renamed:
// submitted/rejected/approved signatures already carry an upstream SignName
// (a rejected resubmit goes through UpdateSmsSign keyed by that name), so a
// rename must be a 409 and a rejected resubmit must keep the first-submitted
// name. A draft signature cannot be synced (409, no GetSmsSign call).
func TestSMSProviderSignatureRenameAndDraftSyncGates(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "rn")

	// Draft rename is allowed.
	draftID := fx.createSignature(t, "草稿签")
	renameDraftRes := fx.adminEnv.do(t, http.MethodPut,
		"/api/sms/signatures/"+draftID, mustJSON(t, map[string]any{"name": "改名草稿"}), nil)
	renameDraft := assertStatus(t, renameDraftRes, http.StatusOK)
	if stringField(t, objectField(t, renameDraft, "signature"), "name") != "改名草稿" {
		t.Errorf("draft rename = %s", renameDraftRes.body)
	}

	// Draft signature sync is a 409 gate before any upstream call.
	getsBefore := len(fx.appCallsWithAction("GetSmsSign"))
	draftSync := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+draftID+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, draftSync, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(draftSync.body), "签名未提交审核，无法同步审核状态") {
		t.Errorf("draft signature sync message = %s", draftSync.body)
	}
	if len(fx.appCallsWithAction("GetSmsSign")) != getsBefore {
		t.Fatal("draft signature sync called provider")
	}

	// Submitted signature cannot be renamed.
	sigID := fx.createSignature(t, "审核签")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil), http.StatusOK)
	renamedSubmitted := fx.adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+sigID,
		mustJSON(t, map[string]any{"name": "提交中文"}), nil)
	assertErrorCode(t, assertStatus(t, renamedSubmitted, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(renamedSubmitted.body), "审核中或已通过的签名不能改名") {
		t.Errorf("submitted rename message = %s", renamedSubmitted.body)
	}

	// Approved signature cannot be renamed.
	fx.fake.mu.Lock()
	fx.fake.signStatus = "1"
	fx.fake.mu.Unlock()
	assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/sync", "", nil), http.StatusOK)
	renamedApproved := fx.adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+sigID,
		mustJSON(t, map[string]any{"name": "通过中文"}), nil)
	assertErrorCode(t, assertStatus(t, renamedApproved, http.StatusConflict), "E_CONFLICT")

	// Rejected signature cannot be renamed either; resubmitting must send the
	// same SignName as the first CreateSmsSign via UpdateSmsSign.
	fx.fake.mu.Lock()
	fx.fake.signStatus = "2"
	fx.fake.mu.Unlock()
	rejSyncRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/sync", "", nil)
	rejSync := assertStatus(t, rejSyncRes, http.StatusOK)
	if stringField(t, objectField(t, rejSync, "signature"), "status") != "rejected" {
		t.Fatalf("signature rejected sync = %s", rejSyncRes.body)
	}
	renamedRejected := fx.adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+sigID,
		mustJSON(t, map[string]any{"name": "拒绝中文"}), nil)
	assertErrorCode(t, assertStatus(t, renamedRejected, http.StatusConflict), "E_CONFLICT")
	if n := countRows(t, pool, `SELECT count(*) FROM sms_signatures WHERE id = $1::uuid AND name = '审核签'`, sigID); n != 1 {
		t.Errorf("rejected rename changed the stored name")
	}
	createsBefore := len(fx.appCallsWithAction("CreateSmsSign"))
	resubRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1, "remark": "按反馈修改"}), nil)
	resub := assertStatus(t, resubRes, http.StatusOK)
	if stringField(t, objectField(t, resub, "signature"), "status") != "submitted" {
		t.Errorf("resubmit response = %s", resubRes.body)
	}
	if len(fx.appCallsWithAction("CreateSmsSign")) != createsBefore {
		t.Errorf("rejected resubmit called CreateSmsSign")
	}
	creates := fx.appCallsWithAction("CreateSmsSign")
	updates := fx.appCallsWithAction("UpdateSmsSign")
	if len(creates) != 1 || creates[0]["SignName"] != "审核签" {
		t.Fatalf("CreateSmsSign calls = %v", creates)
	}
	if len(updates) != 1 || updates[0]["SignName"] != creates[0]["SignName"] || updates[0]["Remark"] != "按反馈修改" {
		t.Errorf("UpdateSmsSign calls = %v, want SignName %q", updates, creates[0]["SignName"])
	}
}

// P2-5: provider-dialect content validation runs BEFORE signature resolution,
// so content with 【】 / literal ${ is a 400 even when the template's group has
// no approved signature (which would otherwise be a 409).
func TestSMSProviderTemplateContentValidationPrecedesSignatureResolution(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "cv")
	// fx.groupID has an active channel but no signatures at all.
	bracketTpl := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates", mustJSON(t, map[string]any{
			"name": "括号模板", "category": "notification", "content": "【Hive】您好{{name}}。",
		}), nil), http.StatusCreated), "template")
	bracketRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+stringField(t, bracketTpl, "id")+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, bracketRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(bracketRes.body), "【】") {
		t.Errorf("no-approved-sign content message = %s", bracketRes.body)
	}
	dollarTpl := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates", mustJSON(t, map[string]any{
			"name": "美元模板", "category": "notification", "content": "价格 ${price} 元，{{name}} 下单。",
		}), nil), http.StatusCreated), "template")
	dollarRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+stringField(t, dollarTpl, "id")+"/submit",
		mustJSON(t, map[string]any{"signName": "FDE2E"}), nil)
	assertErrorCode(t, assertStatus(t, dollarRes, http.StatusBadRequest), "E_VALIDATION")
	if !strings.Contains(string(dollarRes.body), "${") {
		t.Errorf("no-approved-sign literal ${ message = %s", dollarRes.body)
	}
	// Valid content with no approved signature still reports 409.
	validTpl := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates", mustJSON(t, map[string]any{
			"name": "正常模板", "category": "notification", "content": "您好{{name}}。",
		}), nil), http.StatusCreated), "template")
	validRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+stringField(t, validTpl, "id")+"/submit",
		mustJSON(t, map[string]any{}), nil)
	assertErrorCode(t, assertStatus(t, validRes, http.StatusConflict), "E_CONFLICT")
	if len(fx.appCallsWithAction("CreateSmsTemplate")) != 0 {
		t.Errorf("content validation failure called provider")
	}
}

// P2-9: bound RAM account without sealed credentials → 503 on submit/sync.
func TestSMSProviderApplicationMissingCredentials503(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "nc")
	sigID := fx.createSignature(t, "Hive")
	if _, err := pool.Exec(context.Background(), `
UPDATE aliyun_ram_accounts SET access_key_id_sealed = NULL, access_key_secret_sealed = NULL
WHERE id = $1::uuid`, fx.ramAccountID); err != nil {
		t.Fatalf("clear ram sealed columns: %v", err)
	}
	submitRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/signatures/"+sigID+"/submit",
		mustJSON(t, map[string]any{"qualificationId": 12345, "signSource": 1}), nil)
	assertErrorCode(t, assertStatus(t, submitRes, http.StatusServiceUnavailable), "E_UNAVAILABLE")

	// Template submit/sync hit the same config path (template sync needs a code
	// first, so seed one directly).
	tplID := fx.createTemplate(t, "通知", "notification", "您好{{name}}。")
	if _, err := pool.Exec(context.Background(), `
UPDATE sms_templates SET status = 'submitted',
       provider_refs = '{"aliyun":{"templateCode":"SMS_NC","signName":"Hive"}}'::jsonb
WHERE id = $1::uuid`, tplID); err != nil {
		t.Fatalf("seed submitted template: %v", err)
	}
	syncRes := fx.adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, syncRes, http.StatusServiceUnavailable), "E_UNAVAILABLE")
	if len(fx.appCallsWithAction("CreateSmsSign")) != 0 || len(fx.appCallsWithAction("GetSmsTemplate")) != 0 {
		t.Errorf("missing credentials still called provider")
	}
}
