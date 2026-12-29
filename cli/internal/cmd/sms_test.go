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
	secret := "aliyun-secret-value"
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","region":"cn-hangzhou","config":{"endpoint":"https://dysmsapi.aliyuncs.com","accessKeyIdMask":"AKID••••7890"},"secretsConfigured":true,"accessKeyIdMask":"AKID••••7890","status":"active","priority":100}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fixture
	})
	code, stdout, stderr := runCLI(t, app, "", "sms", "channels", "create", "g-1",
		"--name", "阿里云", "--status", "active",
		"--access-key-id", "AKID-TEST-7890", "--access-key-secret", secret,
		"--endpoint", "https://dysmsapi.aliyuncs.com", "--yes")
	if code != 0 {
		t.Fatalf("channel create exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["accessKeyId"] != "AKID-TEST-7890" || body["accessKeySecret"] != secret {
		t.Fatalf("body missing credentials: %#v", body)
	}
	mustNotContain(t, stdout, secret, "stdout secret")
	mustNotContain(t, stdout, "AKID-TEST-7890", "stdout raw access key")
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
	fixture := `{"channel":{"id":"c-1","groupId":"g-1","name":"阿里云","provider":"aliyun","region":"cn-hangzhou","config":{"endpoint":"https://dysmsapi.aliyuncs.com","defaultSignName":"Hive"},"status":"active","priority":100}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr := runCLI(t, app, "", "sms", "channels", "update", "c-1",
		"--endpoint", "https://new.example.com", "--yes")
	if code != 0 {
		t.Fatalf("channel update exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	cfg, _ := body["config"].(map[string]any)
	if cfg["endpoint"] != "https://new.example.com" {
		t.Fatalf("config.endpoint = %#v", cfg)
	}
	if _, ok := cfg["defaultSignName"]; ok {
		t.Fatalf("partial --endpoint update must not send defaultSignName: %#v", cfg)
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
