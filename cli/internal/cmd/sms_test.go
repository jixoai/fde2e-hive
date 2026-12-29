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
    "memberCount": 1,
    "channelCount": 1,
    "signatureCount": 1,
    "templateCount": 2,
    "myRole": "manager",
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
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","ramAccountId":"r-1","ramAccountName":"主账户","ramAccountStatus":"active","config":{"defaultSignName":"Hive"},"secretsConfigured":true,"accessKeyIdMask":"AKID••••7890","status":"active","priority":100}}`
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
	for _, forbidden := range []string{"accessKeyId", "accessKeySecret", "region", "endpoint"} {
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
	// Removed flags are gone (Alpha 零兼容).
	code, _, _ = runCLI(t, app2, "", "sms", "channels", "create", "g-1", "--name", "阿里云",
		"--region", "cn-hangzhou", "--ram-account-id", "r-1", "--yes")
	if code != 2 {
		t.Fatalf("removed --region flag exit = %d, want 2", code)
	}
}

func TestSMSRAMAccountsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[{"id":"r-1","name":"主账户","description":"短信上游","region":"cn-hangzhou","accessKeyIdMask":"LTAI••••7890","status":"active"}]}`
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
	mustContain(t, stdout, "REGION", "header REGION")
	mustContain(t, stdout, "ACCESSKEY", "header ACCESSKEY")
	mustContain(t, stdout, "STATUS", "header STATUS")
	mustContain(t, stdout, "主账户", "name")
	mustContain(t, stdout, "LTAI••••7890", "mask")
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
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","ramAccountId":"r-1","ramAccountName":"主账户","ramAccountStatus":"active","config":{"defaultSignName":"Hive"},"status":"active","priority":100}}`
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
}
