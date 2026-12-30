package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// cleanupSMSGroupFixture removes a seedSMSAppFixture group, its RAM account
// and the audit rows that target them so shared test DBs stay clean.
func cleanupSMSGroupFixture(t *testing.T, pool *pgxpool.Pool, groupID, ramID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `
DELETE FROM audit_events
WHERE target_id = $1 OR target_id = $2
   OR target_id IN (SELECT id::text FROM sms_channels WHERE group_id = $1::uuid)
   OR target_id IN (SELECT id::text FROM sms_signatures WHERE group_id = $1::uuid)
   OR target_id IN (SELECT id::text FROM sms_templates WHERE group_id = $1::uuid)
   OR meta->>'groupId' = $1 OR meta->>'ramAccountId' = $2`, groupID, ramID)
		_, _ = pool.Exec(ctx, `DELETE FROM sms_groups WHERE id = $1::uuid`, groupID)
		_, _ = pool.Exec(ctx, `DELETE FROM aliyun_ram_accounts WHERE id = $1::uuid`, ramID)
	})
}

func (fx *smsAppFixture) seedTemplateState(t *testing.T, name, category, content, status, code, signName string) string {
	t.Helper()
	id := fx.createTemplate(t, name, category, content)
	refs := `{}`
	if code != "" {
		refs = `{"aliyun":{"templateCode":"` + code + `"`
		if signName != "" {
			refs += `,"signName":"` + signName + `"`
		}
		refs += `}}`
	}
	if _, err := fx.pool.Exec(context.Background(),
		`UPDATE sms_templates SET status = $2, provider_refs = $3::jsonb WHERE id = $1::uuid`, id, status, refs); err != nil {
		t.Fatalf("seed template state: %v", err)
	}
	return id
}

func TestSMSSyncRemoteTemplatesHTTP(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "sr")
	cleanupSMSGroupFixture(t, pool, fx.groupID, fx.ramAccountID)

	// Local rows: one pure draft (not in Aliyun), one submitted template whose
	// remote row is approved and carries the missing signName, one locally
	// approved template whose remote row was rejected, and a local draft whose
	// name collides with a new remote template.
	localDraft := fx.seedTemplateState(t, "本地草稿模板", "notification", "您好{{name}}，本地草稿。", "draft", "", "")
	localSubmitted := fx.seedTemplateState(t, "提交过的模板", "notification", "您好{{name}}，订单已发货。", "submitted", "SMS_10", "")
	localApproved := fx.seedTemplateState(t, "本地已通过模板", "notification", "您好{{name}}，订单已签收。", "approved", "SMS_11", "Hive")
	collideDraft := fx.seedTemplateState(t, "撞名草稿", "notification", "您好{{name}}，撞名。", "draft", "", "")

	fx.fake.mu.Lock()
	fx.fake.templateListItems = []map[string]any{
		{"TemplateCode": "SMS_10", "TemplateName": "通知甲", "TemplateContent": "您好${name}，订单已发货。",
			"AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 1, "SignatureName": "FDE2E", "Reason": "RAW-REJECT-SECRET"},
		{"TemplateCode": "SMS_11", "TemplateName": "通知乙", "TemplateContent": "您好${name}，订单已签收。",
			"AuditStatus": "AUDIT_STATE_NOT_PASS", "OuterTemplateType": 1, "RelatedSignName": "Hive", "Reason": "RAW-REJECT-SECRET"},
		{"TemplateCode": "SMS_13", "TemplateName": "验证码新", "TemplateContent": "您的验证码是${code}，5分钟内有效。",
			"AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 0, "SignatureName": "FDE2E"},
		{"TemplateCode": "SMS_14", "TemplateName": "待审通知", "TemplateContent": "您好${name}，待审核。",
			"AuditStatus": "AUDIT_STATE_INIT", "OuterTemplateType": 1},
		{"TemplateCode": "SMS_15", "TemplateName": "推广新", "TemplateContent": "会员${name}专享优惠，拒收请回复R",
			"AuditStatus": "AUDIT_STATE_NOT_PASS", "OuterTemplateType": 2, "RelatedSignName": "FDE2E"},
		{"TemplateCode": "SMS_16", "TemplateName": "坏内容", "TemplateContent": "验证码${a}${b}。",
			"AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 0},
		{"TemplateCode": "SMS_17", "TemplateName": "残余占位", "TemplateContent": "验证码 ${bad-name} 请查收。",
			"AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 1},
		{"TemplateCode": "SMS_18", "TemplateName": "超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称超长模板名称",
			"TemplateContent": "您好${name}，正常。", "AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 1},
		{"TemplateCode": "SMS_12", "TemplateName": "撞名草稿", "TemplateContent": "您好${name}，撞名。",
			"AuditStatus": "AUDIT_STATE_PASS", "OuterTemplateType": 1},
	}
	fx.fake.mu.Unlock()

	// sms:read cannot trigger sync-remote (403, no upstream call).
	readTok := assertStatus(t, fx.adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "sms-read-sync", "scopes": []string{"sms:read"}}), nil), http.StatusCreated)
	readSecret := stringField(t, readTok, "token")
	beforeCalls := len(fx.listCalls())
	readRes := doBearer(t, fx.adminEnv, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates/sync-remote", "", readSecret)
	assertErrorCode(t, assertStatus(t, readRes, http.StatusForbidden), "E_FORBIDDEN")
	if len(fx.listCalls()) != beforeCalls {
		t.Fatal("sms:read sync-remote called provider")
	}

	syncRes := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates/sync-remote", "", nil)
	syncBody := assertStatus(t, syncRes, http.StatusOK)
	if syncRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("sync-remote Cache-Control = %q, want no-store", syncRes.header.Get("Cache-Control"))
	}
	if numberField(t, syncBody, "imported") != 3 || numberField(t, syncBody, "updated") != 2 ||
		numberField(t, syncBody, "unchanged") != 0 || numberField(t, syncBody, "skipped") != 4 {
		t.Fatalf("sync-remote counts = %v, want imported=3 updated=2 unchanged=0 skipped=4", syncBody)
	}
	items := arrayField(t, syncBody, "items")
	if len(items) != 9 {
		t.Fatalf("items = %d, want 9", len(items))
	}
	byKey := map[string]map[string]any{}
	for _, raw := range items {
		item := raw.(map[string]any)
		byKey[stringField(t, item, "key")] = item
	}
	for key, want := range map[string]map[string]string{
		"SMS_10": {"status": "approved", "action": "updated"},
		"SMS_11": {"status": "rejected", "action": "updated"},
		"SMS_13": {"status": "approved", "action": "imported"},
		"SMS_14": {"status": "submitted", "action": "imported"},
		"SMS_15": {"status": "rejected", "action": "imported"},
		"SMS_16": {"status": "approved", "action": "skipped"},
		"SMS_17": {"status": "approved", "action": "skipped"},
		"SMS_18": {"status": "approved", "action": "skipped"},
		"SMS_12": {"status": "approved", "action": "skipped"},
	} {
		item := byKey[key]
		if item == nil {
			t.Errorf("missing item %s: %v", key, byKey)
			continue
		}
		if item["status"] != want["status"] || item["action"] != want["action"] {
			t.Errorf("item %s = %v, want %v", key, item, want)
		}
		if _, hasReason := item["reason"]; hasReason {
			t.Errorf("item %s carries upstream reason field: %v", key, item)
		}
	}
	// No upstream audit text or credentials in response / stored audit rows.
	if strings.Contains(string(syncRes.body), "RAW-REJECT-SECRET") || strings.Contains(string(syncRes.body), "SECRET-APP-XYZ") {
		t.Errorf("sync-remote response leaked upstream text: %s", syncRes.body)
	}
	n, meta := lastAuditMeta(t, pool, "sms.template.sync_remote", fx.groupID)
	if n != 1 || !strings.Contains(meta, `"imported": 3`) || !strings.Contains(meta, `"updated": 2`) ||
		!strings.Contains(meta, `"skipped": 4`) {
		t.Errorf("sync-remote audit n=%d meta=%s", n, meta)
	}
	if strings.Contains(meta, "RAW-REJECT-SECRET") {
		t.Errorf("sync-remote audit leaked upstream text: %s", meta)
	}

	// Local draft untouched, local-only rows not deleted, collision draft kept.
	if got := fx.getTemplate(t, localDraft); got["status"] != "draft" {
		t.Errorf("unmatched local draft changed: %v", got)
	}
	if got := fx.getTemplate(t, collideDraft); got["status"] != "draft" || got["content"] != "您好{{name}}，撞名。" {
		t.Errorf("name-collision local draft changed: %v", got)
	}

	// Matched local rows took the provider status; missing signName got filled.
	sub := fx.getTemplate(t, localSubmitted)
	if sub["status"] != "approved" {
		t.Errorf("matched submitted template status = %v, want approved", sub["status"])
	}
	if ref := objectField(t, objectField(t, sub, "providerRefs"), "aliyun"); stringField(t, ref, "signName") != "FDE2E" ||
		stringField(t, ref, "templateCode") != "SMS_10" {
		t.Errorf("matched template providerRefs = %v", ref)
	}
	if got := fx.getTemplate(t, localApproved); got["status"] != "rejected" {
		t.Errorf("locally approved template remote rejection status = %v, want rejected", got["status"])
	}

	// Imported template: neutral dialect, derived variables, category, refs.
	importedList := arrayField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodGet,
		"/api/sms/groups/"+fx.groupID+"/templates?status=approved", "", nil), http.StatusOK), "items")
	var imported map[string]any
	for _, raw := range importedList {
		tpl := raw.(map[string]any)
		if ref := objectField(t, tpl, "providerRefs"); stringField(t, objectField(t, ref, "aliyun"), "templateCode") == "SMS_13" {
			imported = tpl
		}
	}
	if imported == nil {
		t.Fatalf("imported SMS_13 not listed as approved: %v", importedList)
	}
	if imported["name"] != "验证码新" || imported["category"] != "otp" ||
		imported["content"] != "您的验证码是{{code}}，5分钟内有效。" {
		t.Errorf("imported template = %v", imported)
	}
	vars := arrayField(t, imported, "variables")
	if len(vars) != 1 || stringField(t, vars[0].(map[string]any), "key") != "code" {
		t.Errorf("imported variables = %v", vars)
	}
	if ref := objectField(t, objectField(t, imported, "providerRefs"), "aliyun"); stringField(t, ref, "signName") != "FDE2E" {
		t.Errorf("imported providerRefs = %v", ref)
	}
	// Imported rejected marketing template kept its provider status.
	rejectedList := arrayField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodGet,
		"/api/sms/groups/"+fx.groupID+"/templates?status=rejected", "", nil), http.StatusOK), "items")
	foundMarketing := false
	for _, raw := range rejectedList {
		tpl := raw.(map[string]any)
		if tpl["name"] == "推广新" && tpl["category"] == "marketing" {
			foundMarketing = true
		}
	}
	if !foundMarketing {
		t.Errorf("imported marketing template missing from rejected list: %v", rejectedList)
	}

	// Second run is idempotent: no new imports/updates, same rows unchanged.
	second := assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates/sync-remote", "", nil), http.StatusOK)
	if numberField(t, second, "imported") != 0 || numberField(t, second, "updated") != 0 ||
		numberField(t, second, "unchanged") != 5 || numberField(t, second, "skipped") != 4 {
		t.Errorf("second sync counts = %v, want imported=0 updated=0 unchanged=5 skipped=4", second)
	}
	if nRows := countRows(t, pool, `SELECT count(*) FROM sms_templates WHERE group_id = $1::uuid`, fx.groupID); nRows != 7 {
		// 4 local + 3 imported = 7; SMS_16 (invalid content) and SMS_12 (name collision) skipped.
		t.Errorf("template rows after two syncs = %d, want 7", nRows)
	}
}

func TestSMSSyncRemoteSignaturesHTTP(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "ss")
	cleanupSMSGroupFixture(t, pool, fx.groupID, fx.ramAccountID)

	// Local draft not listed upstream stays draft; local draft matching an
	// upstream approved name takes the provider status; local approved matching
	// an upstream rejected name is downgraded.
	localOnlyDraft := fx.createSignature(t, "本地草稿签")
	localDraftMatch := fx.createSignature(t, "FDE2E")
	localApproved := fx.createSignature(t, "旧通过签")
	fx.approveSignature(t, localApproved)

	fx.fake.mu.Lock()
	fx.fake.signListItems = []map[string]any{
		{"SignName": "FDE2E", "AuditStatus": "AUDIT_STATE_PASS", "Reason": "RAW-REJECT-SECRET"},
		{"SignName": "旧通过签", "AuditStatus": "AUDIT_STATE_NOT_PASS", "Reason": "RAW-REJECT-SECRET"},
		{"SignName": "新签名", "AuditStatus": "AUDIT_STATE_PASS"},
		{"SignName": "取消签名", "AuditStatus": "AUDIT_SATE_CANCEL"},
		{"SignName": "乱状态", "AuditStatus": "AUDIT_STATE_WHAT"},
		{"SignName": "", "AuditStatus": "AUDIT_STATE_PASS"},
		{"SignName": "短", "AuditStatus": "AUDIT_STATE_PASS"},
		{"SignName": "超长签名名称超长签名名称超长签名名称超长签名名称超长签名名称超长签名名称超长签名名称", "AuditStatus": "AUDIT_STATE_PASS"},
	}
	fx.fake.mu.Unlock()

	res := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures/sync-remote", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	if numberField(t, body, "imported") != 2 || numberField(t, body, "updated") != 2 ||
		numberField(t, body, "unchanged") != 0 || numberField(t, body, "skipped") != 2 {
		t.Fatalf("signature sync counts = %v, want imported=2 updated=2 unchanged=0 skipped=2", body)
	}
	items := arrayField(t, body, "items")
	if len(items) != 6 {
		t.Fatalf("signature sync items = %d, want 6 (unknown/empty rows skipped by adapter)", len(items))
	}
	byKey := map[string]map[string]any{}
	for _, raw := range items {
		item := raw.(map[string]any)
		byKey[stringField(t, item, "key")] = item
	}
	for key, want := range map[string][2]string{
		"FDE2E": {"approved", "updated"},
		"旧通过签":  {"rejected", "updated"},
		"新签名":   {"approved", "imported"},
		"取消签名":  {"disabled", "imported"},
		"短":     {"approved", "skipped"},
	} {
		item := byKey[key]
		if item == nil || item["status"] != want[0] || item["action"] != want[1] {
			t.Errorf("signature item %s = %v, want %v", key, item, want)
		}
	}
	if strings.Contains(string(res.body), "RAW-REJECT-SECRET") {
		t.Errorf("signature sync leaked upstream text: %s", res.body)
	}
	n, meta := lastAuditMeta(t, pool, "sms.signature.sync_remote", fx.groupID)
	if n != 1 || !strings.Contains(meta, `"imported": 2`) || !strings.Contains(meta, `"skipped": 2`) || strings.Contains(meta, "RAW-REJECT-SECRET") {
		t.Errorf("signature sync audit n=%d meta=%s", n, meta)
	}

	// Local draft absent upstream remains draft; matched draft moved to
	// approved; matched approved downgraded to rejected.
	for id, want := range map[string]string{
		localOnlyDraft:  "draft",
		localDraftMatch: "approved",
		localApproved:   "rejected",
	} {
		if got := countRows(t, pool, `SELECT count(*) FROM sms_signatures WHERE id = $1::uuid AND status = $2`, id, want); got != 1 {
			t.Errorf("signature %s status != %s", id, want)
		}
	}

	// Second run: all four rows unchanged.
	second := assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures/sync-remote", "", nil), http.StatusOK)
	if numberField(t, second, "imported") != 0 || numberField(t, second, "updated") != 0 ||
		numberField(t, second, "unchanged") != 4 || numberField(t, second, "skipped") != 2 {
		t.Errorf("second signature sync = %v, want unchanged=4 skipped=2", second)
	}

	// sms:write non-admin may run sync-remote; sms:read may not.
	writerID, writerName := smsSeed(t, pool, "ssw", false)
	grantCapability(t, pool, writerID, "sms:write", nil)
	writerEnv := smsEnv(t, pool)
	loginOK(t, writerEnv, writerName, "sms test password 123")
	if res := writerEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures/sync-remote", "", nil); res.status != http.StatusOK {
		t.Errorf("sms:write sync-remote status = %d (body %s)", res.status, res.body)
	}
	readerID, readerName := smsSeed(t, pool, "ssr", false)
	grantCapability(t, pool, readerID, "sms:read", nil)
	readerEnv := smsEnv(t, pool)
	loginOK(t, readerEnv, readerName, "sms test password 123")
	readRes := readerEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, readRes, http.StatusForbidden), "E_FORBIDDEN")
}

func TestSMSSyncRemoteErrors(t *testing.T) {
	pool := requireDatabase(t)
	fx := seedSMSAppFixture(t, pool, "se")
	cleanupSMSGroupFixture(t, pool, fx.groupID, fx.ramAccountID)

	// Provider list error: 502 E_SMS_PROVIDER fixed text; raw upstream
	// Message/RejectInfo never leak into response or audits.
	fx.fake.mu.Lock()
	fx.fake.rejectCode = "NoPermission"
	fx.fake.mu.Unlock()
	for _, path := range []string{
		"/api/sms/groups/" + fx.groupID + "/signatures/sync-remote",
		"/api/sms/groups/" + fx.groupID + "/templates/sync-remote",
	} {
		res := fx.adminEnv.do(t, http.MethodPost, path, "", nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusBadGateway), "E_SMS_PROVIDER")
		if !strings.Contains(string(res.body), "AccessKey 权限不足") {
			t.Errorf("%s error mapping missing: %s", path, res.body)
		}
		for _, secret := range []string{"RAW-REJECT-SECRET", "RAW-UPSTREAM-SECRET"} {
			if strings.Contains(string(res.body), secret) {
				t.Errorf("%s echoed %s: %s", path, secret, res.body)
			}
		}
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type IN ('sms.signature.sync_remote','sms.template.sync_remote') AND target_id = $1`, fx.groupID); n != 0 {
		t.Errorf("failed sync-remote wrote audit: %d", n)
	}
	fx.fake.mu.Lock()
	fx.fake.rejectCode = ""
	fx.fake.mu.Unlock()

	// Disabled group → 409 (both endpoints).
	otherGroup := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups", mustJSON(t, map[string]any{"slug": "sd" + fx.suffix, "name": "停用同步组"}), nil),
		http.StatusCreated), "group")
	otherGroupID := stringField(t, otherGroup, "id")
	assertStatus(t, fx.adminEnv.do(t, http.MethodPatch, "/api/sms/groups/"+otherGroupID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil), http.StatusOK)
	disabledSig := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+otherGroupID+"/signatures/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, disabledSig, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(disabledSig.body), "分组已停用") {
		t.Errorf("disabled group message = %s", disabledSig.body)
	}
	disabledTpl := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+otherGroupID+"/templates/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, disabledTpl, http.StatusConflict), "E_CONFLICT")

	// Group without any channel → 409 没有已启用的短信通道.
	noChannelGroup := objectField(t, assertStatus(t, fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups", mustJSON(t, map[string]any{"slug": "sn" + fx.suffix, "name": "无通道同步组"}), nil),
		http.StatusCreated), "group")
	noChannelID := stringField(t, noChannelGroup, "id")
	noChannel := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+noChannelID+"/templates/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, noChannel, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(noChannel.body), "没有已启用的短信通道") {
		t.Errorf("no channel message = %s", noChannel.body)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sms_groups WHERE id = ANY($1::uuid[])`,
			[]string{otherGroupID, noChannelID})
	})

	// Disabled bound RAM account → 409 停用.
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+fx.ramAccountID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil), http.StatusOK)
	disabledRAM := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/signatures/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, disabledRAM, http.StatusConflict), "E_CONFLICT")
	if !strings.Contains(string(disabledRAM.body), "停用") {
		t.Errorf("disabled RAM message = %s", disabledRAM.body)
	}
	// Re-enable, then clear credentials → 503 and no upstream call.
	assertStatus(t, fx.adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+fx.ramAccountID,
		mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)
	if _, err := pool.Exec(context.Background(), `
UPDATE aliyun_ram_accounts SET access_key_id_sealed = NULL, access_key_secret_sealed = NULL
WHERE id = $1::uuid`, fx.ramAccountID); err != nil {
		t.Fatalf("clear ram sealed columns: %v", err)
	}
	before := len(fx.listCalls())
	missingCreds := fx.adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+fx.groupID+"/templates/sync-remote", "", nil)
	assertErrorCode(t, assertStatus(t, missingCreds, http.StatusServiceUnavailable), "E_UNAVAILABLE")
	if len(fx.listCalls()) != before {
		t.Error("missing credentials still called provider")
	}
}

func (fx *smsAppFixture) listCalls() []map[string]string {
	fx.fake.mu.Lock()
	defer fx.fake.mu.Unlock()
	out := make([]map[string]string, len(fx.fake.listCalls))
	copy(out, fx.fake.listCalls)
	return out
}

func (fx *smsAppFixture) getTemplate(t *testing.T, id string) map[string]any {
	t.Helper()
	res := assertStatus(t, fx.adminEnv.do(t, http.MethodGet, "/api/sms/templates/"+id, "", nil), http.StatusOK)
	return objectField(t, res, "template")
}
