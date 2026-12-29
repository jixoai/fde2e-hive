package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// TestAliyunRAMAccountsAndChannelBinding covers the admin-only RAM account
// vault (secrets write-only, sealed at rest, audited without plaintext), the
// channel binding contract (active account required, disabled → 409), and the
// SMS-side option endpoint permissions.
func TestAliyunRAMAccountsAndChannelBinding(t *testing.T) {
	pool := requireDatabase(t)
	fake := newFakeAliyunSMS(t)
	smsEnv(t, pool)

	_, adminName := smsSeed(t, pool, "ar", true)
	adminEnv := smsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	suffix := randomSuffix(t)

	// ---------------------------------------------------------------------
	// admin-only: a non-admin gets 403 on every management endpoint.
	// ---------------------------------------------------------------------
	memberID, memberName := smsSeed(t, pool, "ar2", false)
	memberEnv := newTestEnv(t, pool, nil)
	loginOK(t, memberEnv, memberName, "sms test password 123")
	validCreate := mustJSON(t, map[string]any{
		"name": "越权-" + suffix, "accessKeyId": "AKID-DENY-12345678", "accessKeySecret": "SECRET-DENY",
	})
	validUpdate := mustJSON(t, map[string]any{"name": "越权改名-" + suffix})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/aliyun-ram/accounts", ""},
		{http.MethodPost, "/api/aliyun-ram/accounts", validCreate},
		{http.MethodGet, "/api/aliyun-ram/accounts/00000000-0000-4000-8000-000000000000", ""},
		{http.MethodPut, "/api/aliyun-ram/accounts/00000000-0000-4000-8000-000000000000", validUpdate},
		{http.MethodDelete, "/api/aliyun-ram/accounts/00000000-0000-4000-8000-000000000000", ""},
		{http.MethodPost, "/api/aliyun-ram/accounts/00000000-0000-4000-8000-000000000000/test", ""},
	} {
		res := memberEnv.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}

	// ---------------------------------------------------------------------
	// create: AK/SK required as a pair, never echoed, sealed at rest.
	// ---------------------------------------------------------------------
	badPair := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "缺密钥-" + suffix, "accessKeyId": "AKID-ONLY-1234567890", "accessKeySecret": "",
	}), nil)
	assertErrorCode(t, assertStatus(t, badPair, http.StatusBadRequest), "E_VALIDATION")

	const (
		ak1 = "AKID-RAM-TEST-1234567890"
		sk1 = "SECRET-RAM-VALUE-XYZ"
	)
	createRes := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "RAM账户-" + suffix, "description": "主短信账户",
		"accessKeyId": ak1, "accessKeySecret": sk1,
	}), nil)
	if res := createRes; res.status == http.StatusCreated && res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("create Cache-Control = %q, want no-store", res.header.Get("Cache-Control"))
	}
	created := assertStatus(t, createRes, http.StatusCreated)["account"].(map[string]any)
	accountID := stringField(t, created, "id")
	if created["name"] != "RAM账户-"+suffix || created["description"] != "主短信账户" ||
		created["status"] != "active" || created["usageCount"] != float64(0) {
		t.Errorf("created account = %v", created)
	}
	for _, forbidden := range []string{"region", "endpoint", "channelCount"} {
		if _, present := created[forbidden]; present {
			t.Errorf("created account still exposes %q: %v", forbidden, created)
		}
	}
	if usedBy, ok := created["usedBy"].([]any); !ok || len(usedBy) != 0 {
		t.Errorf("fresh account usedBy = %v, want empty array", created["usedBy"])
	}
	if created["secretsConfigured"] != true || created["accessKeyIdMask"] != "AKID••••7890" {
		t.Errorf("created account secret fields = %v", created)
	}
	if created["lastCheckedAt"] != nil || created["lastCheckOk"] != nil {
		t.Errorf("fresh account last check fields = %v / %v, want null", created["lastCheckedAt"], created["lastCheckOk"])
	}
	if strings.Contains(string(createRes.body), sk1) || strings.Contains(string(createRes.body), ak1) {
		t.Errorf("create response leaked plaintext credentials: %s", createRes.body)
	}

	// Ciphertext at rest: sealed differs from plaintext and is decryptable only
	// through the service (AAD bound). No plaintext column exists.
	var storedAK, storedSK string
	if err := pool.QueryRow(context.Background(),
		`SELECT encode(access_key_id_sealed, 'escape'), encode(access_key_secret_sealed, 'escape')
		   FROM aliyun_ram_accounts WHERE id = $1::uuid`, accountID).Scan(&storedAK, &storedSK); err != nil {
		t.Fatalf("load sealed ram account: %v", err)
	}
	if storedAK == "" || storedSK == "" {
		t.Fatal("sealed columns are empty")
	}
	if strings.Contains(storedAK+storedSK, sk1) || strings.Contains(storedAK+storedSK, ak1) {
		t.Errorf("sealed columns contain plaintext: %q %q", storedAK, storedSK)
	}
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'aliyun.ram.account.create' AND target_id = $1`, accountID).Scan(&auditMeta); err != nil {
		t.Fatalf("load create audit meta: %v", err)
	}
	if strings.Contains(auditMeta, sk1) || strings.Contains(auditMeta, ak1) {
		t.Errorf("audit meta leaked credentials: %s", auditMeta)
	}

	// Duplicate name conflicts.
	dup := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "RAM账户-" + suffix, "accessKeyId": "AKID-OTHER-12345678", "accessKeySecret": "SECRET-OTHER",
	}), nil)
	assertErrorCode(t, assertStatus(t, dup, http.StatusConflict), "E_CONFLICT")

	// Detail and list return only masks.
	detailRes := adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+accountID, "", nil)
	detail := assertStatus(t, detailRes, http.StatusOK)["account"].(map[string]any)
	if detail["accessKeyIdMask"] != "AKID••••7890" || detail["secretsConfigured"] != true {
		t.Errorf("detail secret fields = %v", detail)
	}
	if strings.Contains(string(detailRes.body), sk1) || strings.Contains(string(detailRes.body), ak1) {
		t.Errorf("detail leaked plaintext credentials: %s", detailRes.body)
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/00000000-0000-4000-8000-000000000000", "", nil); res.status != http.StatusNotFound {
		t.Errorf("missing account detail status = %d, want 404", res.status)
	}

	// ---------------------------------------------------------------------
	// test: success persists lastCheckedAt/lastCheckOk and audits.
	// ---------------------------------------------------------------------
	testRes := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts/"+accountID+"/test", "", nil)
	if testRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("test Cache-Control = %q, want no-store", testRes.header.Get("Cache-Control"))
	}
	testBody := assertStatus(t, testRes, http.StatusOK)
	if testBody["ok"] != true || testBody["provider"] != "aliyun-sts" {
		t.Errorf("account test body = %v", testBody)
	}
	checked := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+accountID, "", nil), http.StatusOK)["account"].(map[string]any)
	if checked["lastCheckOk"] != true || checked["lastCheckedAt"] == nil {
		t.Errorf("after successful test lastCheck* = %v / %v", checked["lastCheckOk"], checked["lastCheckedAt"])
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'aliyun.ram.account.test' AND target_id = $1`, accountID); n != 1 {
		t.Errorf("test audits = %d, want 1", n)
	}

	// Failure: STS rejects with a raw message that must not be echoed;
	// lastCheckOk flips to false and the failure still persists. The STS
	// endpoint is configurable so tests can point it at a rejecting stub.
	rejectingUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"Code":"isp.RAM_PERMISSION_DENY","Message":"RAW-UPSTREAM-SECRET-DETAIL","RequestId":"r-x"}`))
	}))
	defer rejectingUpstream.Close()
	rejectEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.SMSAllowLoopback = true
		cfg.AliyunSTSEndpoint = rejectingUpstream.URL
	})
	loginOK(t, rejectEnv, adminName, "sms test password 123")
	badAccountRes := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "坏账户-" + suffix, "accessKeyId": "AKID-BAD-1234567890",
		"accessKeySecret": "SECRET-BAD-XYZ",
	}), nil)
	badAccountID := stringField(t, assertStatus(t, badAccountRes, http.StatusCreated)["account"].(map[string]any), "id")
	badTest := rejectEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts/"+badAccountID+"/test", "", nil)
	assertErrorCode(t, assertStatus(t, badTest, http.StatusBadGateway), "E_ALIYUN_PROVIDER")
	if strings.Contains(string(badTest.body), "RAW-UPSTREAM-SECRET-DETAIL") ||
		strings.Contains(string(badTest.body), "SECRET-BAD-XYZ") || strings.Contains(string(badTest.body), "AKID-BAD") {
		t.Errorf("failed test leaked upstream raw message or credential: %s", badTest.body)
	}
	badChecked := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+badAccountID, "", nil), http.StatusOK)["account"].(map[string]any)
	if badChecked["lastCheckOk"] != false || badChecked["lastCheckedAt"] == nil {
		t.Errorf("after failed test lastCheck* = %v / %v", badChecked["lastCheckOk"], badChecked["lastCheckedAt"])
	}

	// ---------------------------------------------------------------------
	// update: partial patch; AK/SK must be paired; empty endpoint keeps old.
	// ---------------------------------------------------------------------
	onlyAK := adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+accountID,
		mustJSON(t, map[string]any{"accessKeyId": "AKID-NEW-1234567890"}), nil)
	assertErrorCode(t, assertStatus(t, onlyAK, http.StatusBadRequest), "E_VALIDATION")

	// Create a disabled account first to exercise channel validation below.
	disabledRes := adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts", mustJSON(t, map[string]any{
		"name": "停用账户-" + suffix, "accessKeyId": "AKID-OFF-1234567890",
		"accessKeySecret": "SECRET-OFF-XYZ", "status": "disabled",
	}), nil)
	disabledID := stringField(t, assertStatus(t, disabledRes, http.StatusCreated)["account"].(map[string]any), "id")

	patchRes := adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+accountID, mustJSON(t, map[string]any{
		"description": "改描述",
		"accessKeyId": "AKID-ROTATED-1234567890", "accessKeySecret": "SECRET-ROTATED-VALUE",
	}), nil)
	patched := assertStatus(t, patchRes, http.StatusOK)["account"].(map[string]any)
	if patched["description"] != "改描述" ||
		patched["accessKeyIdMask"] != "AKID••••7890" || patched["status"] != "active" {
		t.Errorf("patched account = %v", patched)
	}
	if strings.Contains(string(patchRes.body), "SECRET-ROTATED-VALUE") || strings.Contains(string(patchRes.body), "AKID-ROTATED-1234567890") {
		t.Errorf("update response leaked plaintext credentials: %s", patchRes.body)
	}
	var updateAudit string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'aliyun.ram.account.update' AND target_id = $1 ORDER BY id DESC LIMIT 1`, accountID).Scan(&updateAudit); err != nil {
		t.Fatalf("load update audit meta: %v", err)
	}
	if strings.Contains(updateAudit, "SECRET-ROTATED-VALUE") || strings.Contains(updateAudit, "AKID-ROTATED") {
		t.Errorf("update audit leaked credentials: %s", updateAudit)
	}
	// After rotation the old sealed value no longer verifies; test still works
	// with the new credentials.
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/aliyun-ram/accounts/"+accountID+"/test", "", nil), http.StatusOK)

	// ---------------------------------------------------------------------
	// sms-ram-accounts-list permissions and payload shape.
	// ---------------------------------------------------------------------
	group := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups",
		mustJSON(t, map[string]any{"slug": "ram" + suffix, "name": "RAM 组"}), nil), http.StatusCreated), "group")
	groupID := stringField(t, group, "id")

	// No SMS access at all → 403.
	if res := memberEnv.do(t, http.MethodGet, "/api/sms/ram-accounts", "", nil); res.status != http.StatusForbidden {
		t.Errorf("no-access ram-accounts list status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Viewer is not a manager → 403.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/groups/"+groupID+"/members/"+memberID,
		mustJSON(t, map[string]any{"role": "viewer"}), nil), http.StatusOK)
	if res := memberEnv.do(t, http.MethodGet, "/api/sms/ram-accounts", "", nil); res.status != http.StatusForbidden {
		t.Errorf("viewer ram-accounts list status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Manager can list options; payload excludes endpoint and secrets.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/groups/"+groupID+"/members/"+memberID,
		mustJSON(t, map[string]any{"role": "manager"}), nil), http.StatusOK)
	optRes := memberEnv.do(t, http.MethodGet, "/api/sms/ram-accounts", "", nil)
	if optRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("ram-accounts list Cache-Control = %q, want no-store", optRes.header.Get("Cache-Control"))
	}
	options := arrayField(t, assertStatus(t, optRes, http.StatusOK), "items")
	if len(options) < 2 {
		t.Fatalf("options = %v, want at least the created accounts", options)
	}
	foundOption := false
	for _, raw := range options {
		option := raw.(map[string]any)
		if option["id"] == accountID {
			foundOption = true
			if option["name"] != "RAM账户-"+suffix ||
				option["accessKeyIdMask"] != "AKID••••7890" || option["status"] != "active" {
				t.Errorf("option = %v", option)
			}
			for _, forbidden := range []string{"region", "endpoint", "accessKeyId", "accessKeySecret", "secretsConfigured"} {
				if _, present := option[forbidden]; present {
					t.Errorf("option leaked field %q: %v", forbidden, option)
				}
			}
		}
	}
	if !foundOption {
		t.Errorf("created account missing from options: %v", options)
	}
	if strings.Contains(string(optRes.body), sk1) || strings.Contains(string(optRes.body), ak1) {
		t.Errorf("options response leaked plaintext credentials: %s", optRes.body)
	}
	// sms:admin (global capability) also passes without any group membership.
	capID, capName := smsSeed(t, pool, "ar3", false)
	grantCapability(t, pool, capID, "sms:admin", nil)
	capEnv := newTestEnv(t, pool, nil)
	loginOK(t, capEnv, capName, "sms test password 123")
	assertStatus(t, capEnv.do(t, http.MethodGet, "/api/sms/ram-accounts", "", nil), http.StatusOK)
	// A personal token without sms:read is refused by the scope gate.
	tok := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/tokens",
		mustJSON(t, map[string]any{"name": "no-sms", "scopes": []string{"account:read"}}), nil), http.StatusCreated)
	if res := doBearer(t, adminEnv, http.MethodGet, "/api/sms/ram-accounts", "", stringField(t, tok, "token")); res.status != http.StatusForbidden {
		t.Errorf("token without sms:read ram-accounts status = %d, want 403 (body %s)", res.status, res.body)
	}

	// ---------------------------------------------------------------------
	// channel binding validation.
	// ---------------------------------------------------------------------
	// Missing/invalid/disabled ramAccountId → 400 E_VALIDATION.
	for _, name := range []string{"missing", "bogus", "disabled"} {
		body := map[string]any{"name": "绑定-" + name + suffix, "provider": "aliyun"}
		switch name {
		case "missing":
			body["ramAccountId"] = ""
		case "bogus":
			body["ramAccountId"] = "00000000-0000-4000-8000-000000000000"
		case "disabled":
			body["ramAccountId"] = disabledID
		}
		res := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/channels", mustJSON(t, body), nil)
		assertErrorCode(t, assertStatus(t, res, http.StatusBadRequest), "E_VALIDATION")
		if !strings.Contains(string(res.body), "阿里云 RAM 账户不存在或已停用") {
			t.Errorf("channel create %s message = %s", name, res.body)
		}
	}

	chRes := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
		"name": "绑定通道-" + suffix, "provider": "aliyun", "status": "active",
		"ramAccountId": accountID, "endpoint": fake.server.URL,
		"config": map[string]any{"defaultSignName": "Hive"},
	}), nil)
	channel := objectField(t, assertStatus(t, chRes, http.StatusCreated), "channel")
	channelID := stringField(t, channel, "id")
	if channel["ramAccountId"] != accountID || channel["ramAccountName"] != "RAM账户-"+suffix ||
		channel["ramAccountStatus"] != "active" || channel["accessKeyIdMask"] != "AKID••••7890" ||
		channel["secretsConfigured"] != true {
		t.Errorf("channel binding fields = %v", channel)
	}
	if channel["region"] != "cn-hangzhou" || channel["endpoint"] != strings.TrimRight(fake.server.URL, "/") {
		t.Errorf("channel region/endpoint = %v / %v", channel["region"], channel["endpoint"])
	}
	if cfg := channel["config"].(map[string]any); cfg["defaultSignName"] != "Hive" {
		t.Errorf("channel config = %v", channel["config"])
	}
	if _, present := channel["config"].(map[string]any)["endpoint"]; present {
		t.Errorf("channel config still exposes endpoint: %v", channel["config"])
	}

	// Update: switching to a disabled account is rejected; a valid switch works.
	badSwitch := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+channelID,
		mustJSON(t, map[string]any{"ramAccountId": disabledID}), nil)
	assertErrorCode(t, assertStatus(t, badSwitch, http.StatusBadRequest), "E_VALIDATION")
	goodSwitch := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+channelID,
		mustJSON(t, map[string]any{"ramAccountId": accountID, "config": map[string]any{"defaultSignName": "Hive2"}}), nil)
	switched := objectField(t, assertStatus(t, goodSwitch, http.StatusOK), "channel")
	if switched["ramAccountId"] != accountID || switched["config"].(map[string]any)["defaultSignName"] != "Hive2" {
		t.Errorf("switched channel = %v", switched)
	}

	// Prepare a sendable template/signature to exercise send/test/sync against
	// the bound account, then disable the account.
	sig := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/signatures",
		mustJSON(t, map[string]any{"name": "Hive"}), nil), http.StatusCreated), "signature")
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/sms/signatures/"+stringField(t, sig, "id"),
		mustJSON(t, map[string]any{"status": "approved"}), nil), http.StatusOK)
	tpl := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/templates",
		mustJSON(t, map[string]any{
			"name": "验证码", "category": "otp", "content": "【Hive】您的验证码是{{code}}，5分钟内有效。",
		}), nil), http.StatusCreated), "template")
	tplID := stringField(t, tpl, "id")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/templates/"+tplID+"/approve",
		mustJSON(t, map[string]any{"providerRefs": map[string]any{
			"aliyun": map[string]any{"templateCode": "SMS_RAM", "signName": "Hive"},
		}}), nil), http.StatusOK)
	sent := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "13800138000", "params": map[string]string{"code": "123456"},
	}), nil), http.StatusOK), "message")
	msgID := stringField(t, sent, "id")

	// A draft channel may be created bound to an active account.
	draftChannel := objectField(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/groups/"+groupID+"/channels", mustJSON(t, map[string]any{
			"name": "草稿通道-" + suffix, "provider": "aliyun", "status": "draft",
			"ramAccountId": accountID,
		}), nil), http.StatusCreated), "channel")
	draftChannelID := stringField(t, draftChannel, "id")

	// Disable the account while the channel is still active: allowed, but the
	// channel's send/test/sync now fail with 409.
	disabledPut := adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+accountID,
		mustJSON(t, map[string]any{"status": "disabled"}), nil)
	if acct := assertStatus(t, disabledPut, http.StatusOK)["account"].(map[string]any); acct["status"] != "disabled" {
		t.Errorf("disabled account status = %v", acct)
	}
	sendDisabled := adminEnv.do(t, http.MethodPost, "/api/sms/send", mustJSON(t, map[string]any{
		"groupId": groupID, "templateId": tplID, "to": "13900139000", "params": map[string]string{"code": "222222"},
	}), nil)
	sendBody := assertStatus(t, sendDisabled, http.StatusConflict)
	assertErrorCode(t, sendBody, "E_CONFLICT")
	if !strings.Contains(string(sendDisabled.body), "绑定的阿里云 RAM 账户已停用") {
		t.Errorf("disabled send body = %s", sendDisabled.body)
	}
	chTestDisabled := adminEnv.do(t, http.MethodPost, "/api/sms/channels/"+channelID+"/test", "", nil)
	assertErrorCode(t, assertStatus(t, chTestDisabled, http.StatusConflict), "E_CONFLICT")
	syncDisabled := adminEnv.do(t, http.MethodPost, "/api/sms/messages/"+msgID+"/sync", "", nil)
	assertErrorCode(t, assertStatus(t, syncDisabled, http.StatusConflict), "E_CONFLICT")

	// Enabling a channel bound to a disabled account is rejected at update time,
	// and the channel's own test sees the disabled account.
	enableDisabled := adminEnv.do(t, http.MethodPut, "/api/sms/channels/"+draftChannelID,
		mustJSON(t, map[string]any{"status": "active"}), nil)
	assertErrorCode(t, assertStatus(t, enableDisabled, http.StatusBadRequest), "E_VALIDATION")
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodPost,
		"/api/sms/channels/"+draftChannelID+"/test", "", nil), http.StatusConflict), "E_CONFLICT")
	// Binding a new channel to a disabled account is rejected too (POST must be active).
	bindDisabled := adminEnv.do(t, http.MethodPost, "/api/sms/groups/"+groupID+"/channels",
		mustJSON(t, map[string]any{"name": "停用绑定-" + suffix, "provider": "aliyun", "ramAccountId": disabledID}), nil)
	assertErrorCode(t, assertStatus(t, bindDisabled, http.StatusBadRequest), "E_VALIDATION")

	// Re-enable the account and confirm the channel works again.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/aliyun-ram/accounts/"+accountID,
		mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/sms/channels/"+channelID+"/test", "", nil), http.StatusOK)

	// ---------------------------------------------------------------------
	// delete: bound account → 409 E_CONFLICT; unbinding allows delete.
	// ---------------------------------------------------------------------
	delBound := adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+accountID, "", nil)
	assertErrorCode(t, assertStatus(t, delBound, http.StatusConflict), "E_CONFLICT")
	if n := countRows(t, pool, `SELECT count(*) FROM aliyun_ram_accounts WHERE id = $1::uuid`, accountID); n != 1 {
		t.Errorf("account deleted despite binding")
	}
	boundAcct := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+accountID, "", nil), http.StatusOK)["account"].(map[string]any)
	if boundAcct["usageCount"] != float64(2) {
		t.Errorf("usageCount after binding = %v, want 2", boundAcct["usageCount"])
	}
	usedBy := arrayField(t, boundAcct, "usedBy")
	if len(usedBy) != 1 {
		t.Fatalf("usedBy = %v, want one sms entry", usedBy)
	}
	usage := usedBy[0].(map[string]any)
	if usage["service"] != "sms" || usage["resource"] != "channel" || usage["count"] != float64(2) {
		t.Errorf("usedBy entry = %v", usage)
	}

	// Removing channels bound to the account unbinds it; while a draft channel
	// still references the account, delete stays 409.
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/sms/channels/"+channelID, "", nil), http.StatusOK)
	assertErrorCode(t, assertStatus(t, adminEnv.do(t, http.MethodDelete,
		"/api/aliyun-ram/accounts/"+accountID, "", nil), http.StatusConflict), "E_CONFLICT")
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/sms/channels/"+draftChannelID, "", nil), http.StatusOK)
	delOK := adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+accountID, "", nil)
	assertStatus(t, delOK, http.StatusOK)
	if res := adminEnv.do(t, http.MethodGet, "/api/aliyun-ram/accounts/"+accountID, "", nil); res.status != http.StatusNotFound {
		t.Errorf("deleted account detail status = %d, want 404", res.status)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'aliyun.ram.account.delete' AND target_id = $1`, accountID); n != 1 {
		t.Errorf("delete audits = %d, want 1", n)
	}
	// Deleted account disappears from the options list.
	optionsAfter := arrayField(t, assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/sms/ram-accounts", "", nil), http.StatusOK), "items")
	for _, raw := range optionsAfter {
		if raw.(map[string]any)["id"] == accountID {
			t.Errorf("deleted account still in options")
		}
	}

	// Cleanup the remaining test-created accounts (no bindings).
	for _, id := range []string{badAccountID, disabledID} {
		assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+id, "", nil), http.StatusOK)
	}
}
