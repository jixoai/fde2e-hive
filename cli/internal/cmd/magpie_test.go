package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const magpieServiceFixture = `{
  "service": {
    "id": "11111111-2222-3333-4444-555555555555",
    "slug": "fde2e",
    "name": "FDE2E 默认",
    "baseUrl": "https://fde2e.aiweb.xin",
    "enabled": true,
    "isDefault": true,
    "webKeyConfigured": true,
    "webKeyMask": "••••••••",
    "userKeyCount": 2
  }
}`

const magpieGrantFixture = `{
  "mode": "add",
  "amountCents": 500,
  "total": 2,
  "succeeded": 1,
  "failed": [
    {"accountId": "acct-2", "username": "bob", "error": "Magpie 上游请求失败"}
  ]
}`

func TestMagpieServicesCreateRequiresYesAndHidesKey(t *testing.T) {
	secret := "magpie-web-key-super-secret"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, magpieServiceFixture
	})
	code, _, stderr := runCLI(t, app, "", "magpie", "services", "create",
		"--slug", "fde2e", "--name", "FDE2E 默认", "--base-url", "https://fde2e.aiweb.xin",
		"--web-key", secret)
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "新增 Magpie 服务 fde2e", "plan")
	mustNotContain(t, stderr, secret, "plan secret")
	if log.count() != 0 {
		t.Fatalf("requests = %d, want 0 before confirmation", log.count())
	}

	code, stdout, stderr := runCLI(t, app, "", "magpie", "services", "create",
		"--slug", "fde2e", "--name", "FDE2E 默认", "--base-url", "https://fde2e.aiweb.xin",
		"--web-key", secret, "--yes")
	if code != 0 {
		t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/api/apps/magpie/services" {
		t.Fatalf("calls = %#v", calls)
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["slug"] != "fde2e" || body["webKey"] != secret {
		t.Fatalf("body = %#v", body)
	}
	mustNotContain(t, stdout, secret, "stdout secret")
	mustContain(t, stdout, "••••••••", "mask output")
	mustContain(t, stdout, "https://fde2e.aiweb.xin", "baseUrl output")
}

func TestMagpieServicesCreateFromFile(t *testing.T) {
	secret := "magpie-file-web-key"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, magpieServiceFixture
	})
	path := writeTempSecret(t, secret)
	code, stdout, stderr := runCLI(t, app, "", "magpie", "services", "create",
		"--slug", "fde2e", "--name", "FDE2E", "--base-url", "https://fde2e.aiweb.xin",
		"--web-key-file", path, "--yes")
	if code != 0 {
		t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["webKey"] != secret {
		t.Fatalf("webKey from file not sent: %#v", body)
	}
	mustNotContain(t, stdout, secret, "stdout secret")
}

func writeTempSecret(t *testing.T, secret string) string {
	t.Helper()
	path := t.TempDir() + "/secret.txt"
	if err := writeSecretFile(path, secret+"\n"); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	return path
}

func TestMagpieServicesListAndTest(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if strings.HasSuffix(call.Path, "/test") {
			return http.StatusOK, `{"ok":true,"baseUrl":"https://fde2e.aiweb.xin","keyCount":13,"latencyMs":42}`
		}
		return http.StatusOK, `{"items":[{"id":"11111111-2222-3333-4444-555555555555","slug":"fde2e","name":"FDE2E 默认","baseUrl":"https://fde2e.aiweb.xin","enabled":true,"isDefault":true,"webKeyConfigured":true,"webKeyMask":"••••••••","userKeyCount":2}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "magpie", "services", "list")
	if code != 0 {
		t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "fde2e", "list slug")
	mustContain(t, stdout, "FDE2E 默认", "list name")
	if calls := log.snapshot(); calls[0].Path != "/api/apps/magpie/services" {
		t.Fatalf("path = %s", calls[0].Path)
	}

	code, stdout, stderr = runCLI(t, app, "", "magpie", "services", "test", "svc-1")
	if code != 0 {
		t.Fatalf("test exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[1].Method != http.MethodPost || calls[1].Path != "/api/apps/magpie/services/svc-1/test" {
		t.Fatalf("test call = %#v", calls[1])
	}
	mustContain(t, stderr, "13 个网关 Key", "test summary")
	mustContain(t, stdout, "https://fde2e.aiweb.xin", "test baseUrl")
}

func TestMagpieGroupsUpdateConcurrency(t *testing.T) {
	fixture := `{
		"group":{"key":"normal","name":"普通组","defaultBalanceCents":0,"concurrency":8,"memberCount":2},
		"apply":{"total":2,"succeeded":1,"failed":[{"accountId":"acct-2","username":"bob","error":"Magpie Web 登录失败"}]}
	}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr := runCLI(t, app, "", "magpie", "groups", "update", "normal", "--concurrency", "8")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "并发将批量下发", "plan")
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	code, stdout, stderr := runCLI(t, app, "", "magpie", "groups", "update", "normal", "--concurrency", "8", "--yes")
	if code != 0 {
		t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPut || calls[0].Path != "/api/apps/magpie/groups/normal" {
		t.Fatalf("call = %#v", calls[0])
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["concurrency"] != float64(8) {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stderr, "并发批量下发：成功 1 / 共 2", "apply summary")
	mustContain(t, stderr, "bob", "failed detail")
	mustContain(t, stdout, "普通组", "group output")
}

func TestMagpieBalancesGrantTargetsAndPartialFailure(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, magpieGrantFixture
	})
	code, _, _ := runCLI(t, app, "", "magpie", "balances", "grant", "--amount-cents", "500")
	if code != 2 {
		t.Fatalf("missing target exit = %d, want 2", code)
	}
	code, _, _ = runCLI(t, app, "", "magpie", "balances", "grant", "--group", "normal", "--account", "acct-1", "--amount-cents", "500", "--yes")
	if code != 2 {
		t.Fatalf("both targets exit = %d, want 2", code)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	code, _, stderr := runCLI(t, app, "", "magpie", "balances", "grant", "--group", "normal", "--amount-cents", "500", "--mode", "set")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	code, stdout, stderr := runCLI(t, app, "", "magpie", "balances", "grant", "--group", "normal", "--amount-cents", "500", "--mode", "set", "--yes")
	if code != 0 {
		t.Fatalf("grant exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPost || calls[0].Path != "/api/apps/magpie/balances/grant" {
		t.Fatalf("call = %#v", calls[0])
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["groupKey"] != "normal" || body["amountCents"] != float64(500) || body["mode"] != "set" {
		t.Fatalf("body = %#v", body)
	}
	if _, has := body["accountIds"]; has {
		t.Fatalf("group grant must not send accountIds: %#v", body)
	}
	mustContain(t, stderr, "成功 1 / 共 2", "grant summary")
	mustContain(t, stderr, "bob", "failed detail")
	mustContain(t, stdout, "SUCCEEDED", "grant table")

	// Account targets accept repeated/comma-separated ids.
	code, _, stderr = runCLI(t, app, "", "magpie", "balances", "grant", "--account", "acct-1,acct-2", "--amount-cents", "500", "--yes")
	if code != 0 {
		t.Fatalf("account grant exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	accounts, _ := body["accountIds"].([]any)
	if len(accounts) != 2 || accounts[0] != "acct-1" || accounts[1] != "acct-2" || body["mode"] != "add" {
		t.Fatalf("body = %#v", body)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(magpieGrantFixture), &raw); err != nil {
		t.Fatal(err)
	}
}

func TestMagpieBindingsUpdate(t *testing.T) {
	fixture := `{"binding":{"accountId":"acct-1","username":"alice","groupKey":"vip","groupName":"VIP 组","balanceCents":1000,"concurrency":6,"magpieKeyMasked":"sk-magpie-key-…abcdef"}}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fixture
	})
	code, _, stderr := runCLI(t, app, "", "magpie", "bindings", "update", "acct-1", "--group", "vip")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "调整用户 Magpie Key acct-1", "plan")
	code, stdout, stderr := runCLI(t, app, "", "magpie", "bindings", "update", "acct-1", "--group", "vip", "--balance-cents", "1000", "--yes")
	if code != 0 {
		t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPut || calls[0].Path != "/api/apps/magpie/bindings/acct-1" {
		t.Fatalf("call = %#v", calls[0])
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["groupKey"] != "vip" || body["balanceCents"] != float64(1000) {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stdout, "VIP 组", "binding output")
	mustContain(t, stdout, "1000", "binding balance")
}
