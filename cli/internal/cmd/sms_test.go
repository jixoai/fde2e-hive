package cmd

import (
	"net/http"
	"strings"
	"testing"
)

const smsGroupFixture = `{
  "group": {
    "id": "g-1",
    "slug": "ops",
    "name": "运营组",
    "description": "",
    "status": "active",
    "channelCount": 1,
    "signatureCount": 1,
    "templateCount": 2,
    "canSend": true,
    "canWrite": true,
    "canManage": true
  }
}`

func TestSMSGroupsListAndCreate(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[` + strings.TrimSpace(mustStripOuterGroup(smsGroupFixture)) + `],"total":1}`
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "groups", "list")
	if code != 0 {
		t.Fatalf("groups list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "运营组", "group name")
	for _, gone := range []string{"ROLE", "myRole", "memberCount"} {
		mustNotContain(t, stdout, gone, "removed group column")
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/sms/groups" {
		t.Fatalf("calls = %#v", calls)
	}

	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, smsGroupFixture
	})
	code, _, stderr = runCLI(t, app2, "", "sms", "groups", "create", "--slug", "ops", "--name", "运营组")
	if code != 2 {
		t.Fatalf("create without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log2.count() != 0 {
		t.Fatalf("requests before confirm = %d", log2.count())
	}
	code, stdout, stderr = runCLI(t, app2, "", "sms", "groups", "create", "--slug", "ops", "--name", "运营组", "--yes")
	if code != 0 {
		t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log2.snapshot()[0].Body)
	if body["slug"] != "ops" || body["name"] != "运营组" {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stdout, "g-1", "created id")
}

func mustStripOuterGroup(fixture string) string {
	start := strings.Index(fixture, "{")
	inner := strings.Index(fixture[start+1:], "{")
	end := strings.LastIndex(fixture, "}")
	if start < 0 || inner < 0 || end < 0 {
		return fixture
	}
	innerStart := start + 1 + inner
	// Strip the trailing closing brace of the inner object plus whitespace.
	return strings.TrimSpace(fixture[innerStart:end])
}

func TestSMSChannelCreateHidesSecrets(t *testing.T) {
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","region":"cn-hangzhou","endpoint":"https://dysmsapi.aliyuncs.com/","ramAccountId":"r-1","ramAccountName":"主账户","ramAccountStatus":"active","config":{"defaultSignName":"Hive"},"secretsConfigured":true,"accessKeyIdMask":"AKID••••7890","status":"active","priority":100}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fixture
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "channels", "create", "g-1",
		"--name", "阿里云", "--status", "active", "--ram-account-id", "r-1",
		"--default-sign", "Hive", "--yes")
	if code != 0 {
		t.Fatalf("channel create exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["ramAccountId"] != "r-1" || body["name"] != "阿里云" {
		t.Fatalf("body = %#v", body)
	}
	if body["region"] != "cn-hangzhou" {
		t.Fatalf("channel create must default region to cn-hangzhou: %#v", body)
	}
	if _, ok := body["endpoint"]; ok {
		t.Fatalf("channel create without --endpoint must not send endpoint: %#v", body)
	}
	for _, forbidden := range []string{"accessKeyId", "accessKeySecret"} {
		if _, ok := body[forbidden]; ok {
			t.Fatalf("channel create body must not carry %s: %#v", forbidden, body)
		}
	}
	cfg, _ := body["config"].(map[string]any)
	if _, ok := cfg["endpoint"]; ok {
		t.Fatalf("config must not carry endpoint: %#v", cfg)
	}
	if cfg["defaultSignName"] != "Hive" {
		t.Fatalf("config.defaultSignName = %#v", cfg)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPost || call.Path != "/api/sms/groups/g-1/channels" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	for _, header := range []string{"ID", "NAME", "PROVIDER", "REGION", "ENDPOINT", "RAM-ACCOUNT", "RAM-ACCOUNT-STATUS", "STATUS", "PRIORITY", "MASK"} {
		mustContain(t, stdout, header, "channel table header")
	}
	mustContain(t, stdout, "cn-hangzhou", "channel region output")
	mustContain(t, stdout, "https://dysmsapi.aliyuncs.com/", "channel endpoint output")
	mustNotContain(t, stdout, "AKID-TEST-7890", "stdout raw access key")
	mustNotContain(t, stdout, "aliyun-secret-value", "stdout secret")
	mustContain(t, stdout, "AKID••••7890", "masked access key")
	mustContain(t, stdout, "主账户", "ram account name")
	mustContain(t, stdout, "RAM-ACCOUNT-STATUS", "header")

	// Missing --ram-account-id is rejected before any request.
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fixture
	})
	code, _, _ = runCLI(t, app2, "", "sms", "channels", "create", "g-1", "--name", "阿里云", "--yes")
	if code != 2 {
		t.Fatalf("create without --ram-account-id exit = %d, want 2", code)
	}
	if log2.count() != 0 {
		t.Fatalf("requests = %d, want 0", log2.count())
	}
	// Explicit --region / --endpoint are sent through to the API.
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fixture
	})
	code, stdout, stderr = runCLI(t, app3, "", "sms", "channels", "create", "g-1", "--name", "阿里云",
		"--region", "cn-shanghai", "--endpoint", "https://sms.example.test/",
		"--ram-account-id", "r-1", "--yes")
	if code != 0 {
		t.Fatalf("channel create with region/endpoint exit = %d\nstderr=%s", code, stderr)
	}
	body3 := decodeCallBody(t, log3.snapshot()[0].Body)
	if body3["region"] != "cn-shanghai" || body3["endpoint"] != "https://sms.example.test/" {
		t.Fatalf("body = %#v", body3)
	}
	if log3.snapshot()[0].Method != http.MethodPost || log3.snapshot()[0].Path != "/api/sms/groups/g-1/channels" {
		t.Fatalf("call = %s %s", log3.snapshot()[0].Method, log3.snapshot()[0].Path)
	}
	_ = stdout
}

func TestSMSRAMAccountsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[{"id":"r-1","name":"主账户","description":"通用凭据","accessKeyIdMask":"LTAI••••7890","status":"active"}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "ram-accounts", "list")
	if code != 0 {
		t.Fatalf("ram-accounts list exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodGet || call.Path != "/api/sms/ram-accounts" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	mustContain(t, stdout, "ID", "header ID")
	mustContain(t, stdout, "NAME", "header NAME")
	mustContain(t, stdout, "ACCESSKEY", "header ACCESSKEY")
	mustContain(t, stdout, "STATUS", "header STATUS")
	mustContain(t, stdout, "主账户", "name")
	mustContain(t, stdout, "LTAI••••7890", "mask")
	mustNotContain(t, stdout, "REGION", "must not show region column (RAM accounts are generic credentials)")
	mustNotContain(t, stdout, "ENDPOINT", "must not show endpoint column")
}

func TestSMSSendRequiresYesAndMasksPhone(t *testing.T) {
	fixture := `{"message":{"id":"m-1","status":"sent","toMasked":"138****8000","provider":"aliyun","providerMessageId":"biz-1"},"duplicate":false}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "send",
		"--group-id", "g-1", "--template-id", "t-1", "--to", "13800138000", "--param", "code=123456")
	if code != 2 {
		t.Fatalf("send without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustNotContain(t, stderr, "13800138000", "plan must mask phone")
	if log.count() != 0 {
		t.Fatalf("requests before confirm = %d", log.count())
	}
	code, stdout, stderr = runCLI(t, app, "", "sms", "send",
		"--group-id", "g-1", "--template-id", "t-1", "--to", "13800138000",
		"--param", "code=123456", "--request-id", "req-1", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["groupId"] != "g-1" || body["templateId"] != "t-1" || body["requestId"] != "req-1" {
		t.Fatalf("body = %#v", body)
	}
	params, _ := body["params"].(map[string]any)
	if params["code"] != "123456" {
		t.Fatalf("params = %#v", params)
	}
	mustContain(t, stdout, "138****8000", "masked phone output")
}

func TestSMSPartialUpdatesSendOnlyChangedFields(t *testing.T) {
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","region":"cn-hangzhou","endpoint":"https://dysmsapi.aliyuncs.com/","ramAccountId":"r-1","ramAccountName":"主账户","ramAccountStatus":"active","config":{"defaultSignName":"Hive"},"status":"active","priority":100}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr := runCLI(t, app, "", "sms", "channels", "update", "c-1",
		"--ram-account-id", "r-2", "--yes")
	if code != 0 {
		t.Fatalf("channel update exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["ramAccountId"] != "r-2" {
		t.Fatalf("body = %#v", body)
	}
	if _, ok := body["config"]; ok {
		t.Fatalf("partial --ram-account-id update must not send config: %#v", body)
	}
	if _, ok := body["name"]; ok {
		t.Fatalf("partial update must not send name: %#v", body)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPut || call.Path != "/api/sms/channels/c-1" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}

	// --region / --endpoint are partial: only changed fields are sent.
	app5, log5 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr = runCLI(t, app5, "", "sms", "channels", "update", "c-1",
		"--region", "cn-shanghai", "--yes")
	if code != 0 {
		t.Fatalf("channel region update exit = %d\nstderr=%s", code, stderr)
	}
	body5 := decodeCallBody(t, log5.snapshot()[0].Body)
	if body5["region"] != "cn-shanghai" {
		t.Fatalf("body = %#v", body5)
	}
	for _, absent := range []string{"endpoint", "name", "ramAccountId", "status", "priority", "config"} {
		if _, ok := body5[absent]; ok {
			t.Fatalf("partial --region update must not send %s: %#v", absent, body5)
		}
	}
	app6, log6 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr = runCLI(t, app6, "", "sms", "channels", "update", "c-1",
		"--endpoint", "https://sms.example.test/", "--yes")
	if code != 0 {
		t.Fatalf("channel endpoint update exit = %d\nstderr=%s", code, stderr)
	}
	body6 := decodeCallBody(t, log6.snapshot()[0].Body)
	if body6["endpoint"] != "https://sms.example.test/" {
		t.Fatalf("body = %#v", body6)
	}
	if _, ok := body6["region"]; ok {
		t.Fatalf("partial --endpoint update must not send region: %#v", body6)
	}

	// --default-sign only carries config.defaultSignName.
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr = runCLI(t, app3, "", "sms", "channels", "update", "c-1",
		"--default-sign", "新签名", "--yes")
	if code != 0 {
		t.Fatalf("channel default-sign update exit = %d\nstderr=%s", code, stderr)
	}
	body3 := decodeCallBody(t, log3.snapshot()[0].Body)
	cfg3, _ := body3["config"].(map[string]any)
	if cfg3["defaultSignName"] != "新签名" {
		t.Fatalf("config = %#v", body3)
	}
	if len(cfg3) != 1 {
		t.Fatalf("config must only contain defaultSignName: %#v", cfg3)
	}
	if _, ok := body3["ramAccountId"]; ok {
		t.Fatalf("partial update must not send ramAccountId: %#v", body3)
	}

	// No flags → usage error, no request.
	app4, log4 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, _ = runCLI(t, app4, "", "sms", "channels", "update", "c-1", "--yes")
	if code != 2 || log4.count() != 0 {
		t.Fatalf("empty update exit = %d requests = %d, want 2/0", code, log4.count())
	}

	tplFixture := `{"template":{"id":"t-1","groupId":"g-1","name":"通知","category":"notification","status":"approved","version":1,"content":"您好{{name}}"}}`
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, tplFixture
	})
	code, _, stderr = runCLI(t, app2, "", "sms", "templates", "update", "t-1",
		"--template-code", "SMS_9", "--yes")
	if code != 0 {
		t.Fatalf("template update exit = %d\nstderr=%s", code, stderr)
	}
	tplBody := decodeCallBody(t, log2.snapshot()[0].Body)
	refs, _ := tplBody["providerRefs"].(map[string]any)
	aliyun, _ := refs["aliyun"].(map[string]any)
	if aliyun["templateCode"] != "SMS_9" {
		t.Fatalf("providerRefs = %#v", refs)
	}
	if _, ok := aliyun["signName"]; ok {
		t.Fatalf("partial --template-code update must not send signName: %#v", aliyun)
	}
}

func TestSMSMessagesAndUsage(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if strings.HasPrefix(call.Path, "/api/sms/usage") {
			if call.Query.Get("bucket") == "day" {
				return http.StatusOK, `{"summary":{"total":3,"sent":0,"delivered":2,"failed":1,"deliveryFailed":0,"segments":4},"items":[{"provider":"aliyun","groupId":"g-1","outcome":"delivered","count":2,"segments":3}],"series":[{"day":"2026-12-20","total":2,"sent":0,"delivered":1,"failed":1,"deliveryFailed":0,"segments":3},{"day":"2026-12-21","total":1,"sent":0,"delivered":1,"failed":0,"deliveryFailed":0,"segments":1}]}`
			}
			return http.StatusOK, `{"summary":{"total":1,"sent":1,"delivered":1,"failed":0,"deliveryFailed":0,"segments":1},"items":[{"provider":"aliyun","groupId":"g-1","outcome":"sent","count":1,"segments":1}]}`
		}
		if strings.Contains(call.Path, "/messages/m-1") {
			return http.StatusOK, `{"message":{"id":"m-1","status":"delivered","toMasked":"138****8000","attempts":[{"attempt":1,"status":"sent"}]}}`
		}
		return http.StatusOK, `{"items":[{"id":"m-1","status":"sent","toMasked":"138****8000","provider":"aliyun"}],"total":1,"page":1,"pageSize":20}`
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "messages", "list", "--group-id", "g-1")
	if code != 0 {
		t.Fatalf("messages list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "138****8000", "masked phone in list")
	code, stdout, stderr = runCLI(t, app, "", "sms", "messages", "get", "m-1")
	if code != 0 {
		t.Fatalf("messages get exit = %d\nstderr=%s", code, stderr)
	}
	code, stdout, stderr = runCLI(t, app, "", "sms", "usage", "--group-id", "g-1")
	if code != 0 {
		t.Fatalf("usage exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "aliyun", "usage provider row")
	calls := log.snapshot()
	if calls[2].Path != "/api/sms/usage" || calls[2].Query.Get("groupId") != "g-1" {
		t.Fatalf("usage call = %s?%s", calls[2].Path, calls[2].Query.Encode())
	}
	mustNotContain(t, strings.ToLower(stdout), "price", "usage output must not carry price fields")

	// --bucket day forwards the query and prints the per-day rows.
	code, stdout, stderr = runCLI(t, app, "", "sms", "usage", "--group-id", "g-1", "--bucket", "day")
	if code != 0 {
		t.Fatalf("usage --bucket day exit = %d\nstderr=%s", code, stderr)
	}
	dayCall := log.snapshot()[3]
	if dayCall.Path != "/api/sms/usage" || dayCall.Query.Get("bucket") != "day" || dayCall.Query.Get("groupId") != "g-1" {
		t.Fatalf("usage day call = %s?%s", dayCall.Path, dayCall.Query.Encode())
	}
	mustContain(t, stdout, "2026-12-20", "usage --bucket day day row")
	mustContain(t, stdout, "2026-12-21", "usage --bucket day second day row")
}

func TestSMSSignatureSubmitAndSync(t *testing.T) {
	sigFixture := `{"signature":{"id":"s-1","groupId":"g-1","name":"Hive","provider":"aliyun","status":"submitted","notes":""}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, sigFixture
	})
	// Missing --qualification-id / --sign-source → usage error, no request.
	code, _, _ := runCLI(t, app, "", "sms", "signatures", "submit", "s-1", "--yes")
	if code != 2 || log.count() != 0 {
		t.Fatalf("submit without flags exit = %d requests = %d, want 2/0", code, log.count())
	}
	code, _, _ = runCLI(t, app, "", "sms", "signatures", "submit", "s-1",
		"--qualification-id", "12345", "--yes")
	if code != 2 || log.count() != 0 {
		t.Fatalf("submit without --sign-source exit = %d requests = %d, want 2/0", code, log.count())
	}
	// Destructive gate without --yes refuses and sends nothing.
	code, _, stderr := runCLI(t, app, "", "sms", "signatures", "submit", "s-1",
		"--qualification-id", "12345", "--sign-source", "3")
	if code != 2 || log.count() != 0 {
		t.Fatalf("submit without --yes exit = %d requests = %d, want 2/0\nstderr=%s", code, log.count(), stderr)
	}
	code, stdout, stderr := runCLI(t, app, "", "sms", "signatures", "submit", "s-1",
		"--qualification-id", "12345", "--sign-source", "3", "--sign-type", "1", "--remark", "官网签名", "--yes")
	if code != 0 {
		t.Fatalf("submit exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPost || call.Path != "/api/sms/signatures/s-1/submit" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	body := decodeCallBody(t, call.Body)
	if body["qualificationId"] != float64(12345) || body["signSource"] != float64(3) ||
		body["signType"] != float64(1) || body["remark"] != "官网签名" {
		t.Fatalf("submit body = %#v", body)
	}
	mustContain(t, stdout, "submitted", "submitted status")
	mustContain(t, stdout, "Hive", "signature name")

	// Optional --sign-type/--remark omitted when not passed.
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, sigFixture
	})
	code, _, stderr = runCLI(t, app2, "", "sms", "signatures", "submit", "s-1",
		"--qualification-id", "1", "--sign-source", "0", "--yes")
	if code != 0 {
		t.Fatalf("minimal submit exit = %d\nstderr=%s", code, stderr)
	}
	body2 := decodeCallBody(t, log2.snapshot()[0].Body)
	if _, ok := body2["signType"]; ok {
		t.Fatalf("omitted --sign-type sent: %#v", body2)
	}
	if _, ok := body2["remark"]; ok {
		t.Fatalf("omitted --remark sent: %#v", body2)
	}

	// Sync is non-destructive (no --yes) and calls POST /sync.
	syncFixture := `{"signature":{"id":"s-1","name":"Hive","status":"approved"},"changed":true}`
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, syncFixture
	})
	code, stdout, stderr = runCLI(t, app3, "", "sms", "signatures", "sync", "s-1")
	if code != 0 {
		t.Fatalf("sync exit = %d\nstderr=%s", code, stderr)
	}
	syncCall := log3.snapshot()[0]
	if syncCall.Method != http.MethodPost || syncCall.Path != "/api/sms/signatures/s-1/sync" {
		t.Fatalf("sync call = %s %s", syncCall.Method, syncCall.Path)
	}
	mustContain(t, stdout, "approved", "synced status")
	mustContain(t, stdout, "true", "changed flag")
}

func TestSMSTemplateSubmitAndSync(t *testing.T) {
	tplFixture := `{"template":{"id":"t-1","groupId":"g-1","name":"验证码","category":"otp","status":"submitted","version":1,"providerRefs":{"aliyun":{"templateCode":"SMS_NEW","signName":"FDE2E"}}}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, tplFixture
	})
	// Destructive gate without --yes refuses and sends nothing.
	code, _, stderr := runCLI(t, app, "", "sms", "templates", "submit", "t-1")
	if code != 2 || log.count() != 0 {
		t.Fatalf("template submit without --yes exit = %d requests = %d, want 2/0\nstderr=%s", code, log.count(), stderr)
	}
	code, stdout, stderr := runCLI(t, app, "", "sms", "templates", "submit", "t-1",
		"--sign-name", "FDE2E", "--remark", "测试", "--template-rule", `{"code":"numberCaptcha"}`, "--yes")
	if code != 0 {
		t.Fatalf("template submit exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPost || call.Path != "/api/sms/templates/t-1/submit" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	body := decodeCallBody(t, call.Body)
	if body["signName"] != "FDE2E" || body["remark"] != "测试" || body["templateRule"] != `{"code":"numberCaptcha"}` {
		t.Fatalf("template submit body = %#v", body)
	}
	mustContain(t, stdout, "SMS_NEW", "template code")
	mustContain(t, stdout, "submitted", "status")

	// Without optional flags the body is empty (server resolves defaults).
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, tplFixture
	})
	code, _, stderr = runCLI(t, app2, "", "sms", "templates", "submit", "t-1", "--yes")
	if code != 0 {
		t.Fatalf("minimal template submit exit = %d\nstderr=%s", code, stderr)
	}
	if body2 := decodeCallBody(t, log2.snapshot()[0].Body); len(body2) != 0 {
		t.Fatalf("minimal template submit body = %#v, want empty", body2)
	}

	// Sync: non-destructive, calls POST /sync.
	syncFixture := `{"template":{"id":"t-1","name":"验证码","status":"approved","providerRefs":{"aliyun":{"templateCode":"SMS_NEW"}}},"changed":true}`
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, syncFixture
	})
	code, stdout, stderr = runCLI(t, app3, "", "sms", "templates", "sync", "t-1")
	if code != 0 {
		t.Fatalf("template sync exit = %d\nstderr=%s", code, stderr)
	}
	syncCall := log3.snapshot()[0]
	if syncCall.Method != http.MethodPost || syncCall.Path != "/api/sms/templates/t-1/sync" {
		t.Fatalf("sync call = %s %s", syncCall.Method, syncCall.Path)
	}
	mustContain(t, stdout, "approved", "synced template status")
}

func TestSMSTemplateSubmitMarketingNote(t *testing.T) {
	fixture := `{"template":{"id":"t-2","groupId":"g-1","name":"推广","category":"marketing","status":"submitted","version":1,"providerRefs":{"aliyun":{"templateCode":"SMS_MKT","signName":"FDE2E"}}},"note":"推广短信（marketing）仅企业认证账号可申请，审核可能被阿里云拒绝"}`
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "templates", "submit", "t-2", "--sign-name", "FDE2E", "--yes")
	if code != 0 {
		t.Fatalf("marketing template submit exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "企业认证", "marketing note")
	mustContain(t, stdout, "SMS_MKT", "template code")
}

func TestSMSSyncRemoteTemplatesAndSignatures(t *testing.T) {
	tplFixture := `{"imported":1,"updated":1,"unchanged":0,"skipped":1,"items":[
		{"key":"SMS_100","name":"验证码","status":"approved","action":"imported"},
		{"key":"SMS_200","name":"通知","status":"rejected","action":"updated"},
		{"key":"SMS_300","name":"促销","status":"approved","action":"skipped"}]}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, tplFixture
	})
	// Destructive gate: without --yes, no request.
	code, _, _ := runCLI(t, app, "", "sms", "templates", "sync-remote", "g-1")
	if code != 2 || log.count() != 0 {
		t.Fatalf("sync-remote without --yes exit = %d requests = %d, want 2/0", code, log.count())
	}
	code, stdout, stderr := runCLI(t, app, "", "sms", "templates", "sync-remote", "g-1", "--yes")
	if code != 0 {
		t.Fatalf("templates sync-remote exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPost || call.Path != "/api/sms/groups/g-1/templates/sync-remote" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	for _, want := range []string{"IMPORTED", "UPDATED", "SMS_100", "imported", "SMS_200", "updated", "SMS_300", "skipped"} {
		mustContain(t, stdout, want, "sync-remote template output")
	}

	sigFixture := `{"imported":0,"updated":1,"unchanged":0,"skipped":0,"items":[
		{"key":"FDE2E","name":"FDE2E","status":"approved","action":"updated"}]}`
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, sigFixture
	})
	code, stdout, stderr = runCLI(t, app2, "", "sms", "signatures", "sync-remote", "g-1", "--yes")
	if code != 0 {
		t.Fatalf("signatures sync-remote exit = %d\nstderr=%s", code, stderr)
	}
	sigCall := log2.snapshot()[0]
	if sigCall.Method != http.MethodPost || sigCall.Path != "/api/sms/groups/g-1/signatures/sync-remote" {
		t.Fatalf("call = %s %s", sigCall.Method, sigCall.Path)
	}
	mustContain(t, stdout, "FDE2E", "sync-remote signature key")
	mustContain(t, stdout, "updated", "sync-remote signature action")
}

func TestSMSRemovedLocalReviewAndMembersCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{}`
	})
	for _, tc := range []struct {
		args []string
		hint string
	}{
		{[]string{"sms", "templates", "approve", "t-1", "--yes"}, "审核归阿里云"},
		{[]string{"sms", "members", "list", "g-1"}, "独立能力"},
		{[]string{"sms", "members", "set", "g-1", "a-1", "viewer", "--yes"}, "独立能力"},
		{[]string{"sms", "members", "remove", "g-1", "a-1", "--yes"}, "独立能力"},
	} {
		code, _, stderr := runCLI(t, app, "", tc.args...)
		if code == 0 {
			t.Fatalf("removed command %v unexpectedly succeeded", tc.args)
		}
		mustContain(t, stderr, tc.hint, "removed command hint")
	}
	if log.count() != 0 {
		t.Fatalf("removed commands must not send requests, got %d", log.count())
	}
	// Signature update no longer accepts --status.
	code, _, _ := runCLI(t, app, "", "sms", "signatures", "update", "s-1", "--status", "approved", "--yes")
	if code != 2 || log.count() != 0 {
		t.Fatalf("signatures update --status exit = %d requests = %d, want 2/0", code, log.count())
	}
}
