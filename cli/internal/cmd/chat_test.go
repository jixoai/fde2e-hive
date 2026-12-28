package cmd

import (
	"net/http"
	"strings"
	"testing"
)

const chatConfigFixture = `{
  "enabled": true,
  "magpieServiceId": "11111111-2222-3333-4444-555555555555",
  "magpieServiceName": "FDE2E 默认",
  "baseUrl": "https://fde2e.aiweb.xin",
  "showModelSelector": true,
  "model": "auto/deepseek-v4.1-flash",
  "models": ["auto/deepseek-v4.1-flash"],
  "systemPrompt": "你是测试助手",
  "updatedAt": "2026-12-28T00:00:00Z",
  "updatedBy": "admin"
}`

const chatTestFixture = `{
  "ok": true,
  "baseUrl": "https://fde2e.aiweb.xin",
  "models": [
    {"id": "auto/deepseek-v4.1-flash", "displayName": "DeepSeek V4.1 Flash"},
    {"id": "openai/gpt-5", "displayName": "gpt-5"}
  ],
  "count": 2,
  "latencyMs": 42
}`

func TestChatConfigGet(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "chat", "config", "get")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/apps/chat/config" {
		t.Fatalf("calls = %#v", calls)
	}
	mustContain(t, stdout, "https://fde2e.aiweb.xin", "baseUrl")
	mustContain(t, stdout, "11111111-2222-3333-4444-555555555555", "magpieServiceId")
	mustContain(t, stdout, "MAGPIESERVICEID", "magpieServiceId header")
	mustContain(t, stdout, "BASEURL", "baseUrl header")
	mustContain(t, stdout, "SHOWMODELSELECTOR", "showModelSelector header")
	mustContain(t, stdout, "auto/deepseek-v4.1-flash", "model")
}

func TestChatConfigSetRequiresYes(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set", "--enabled")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "保存 Chat 应用配置", "plan")
	mustContain(t, stderr, "--yes", "refusal")
	if log.count() != 0 {
		t.Fatalf("requests = %d, want 0 before confirmation", log.count())
	}

	code, stdout, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--enabled", "--model", "auto/deepseek-v4.1-flash", "--yes")
	if code != 0 {
		t.Fatalf("set exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 2 || calls[0].Method != http.MethodGet || calls[1].Method != http.MethodPut {
		t.Fatalf("calls = %#v", calls)
	}
	if calls[1].Path != "/api/apps/chat/config" {
		t.Fatalf("path = %s", calls[1].Path)
	}
	body := decodeCallBody(t, calls[1].Body)
	if body["enabled"] != true ||
		body["magpieServiceId"] != "11111111-2222-3333-4444-555555555555" ||
		body["showModelSelector"] != true ||
		body["model"] != "auto/deepseek-v4.1-flash" {
		t.Fatalf("body = %#v", body)
	}
	if _, ok := body["baseUrl"]; ok {
		t.Fatalf("chat set must not send baseUrl: %#v", body)
	}
	if _, ok := body["apiKey"]; ok {
		t.Fatalf("chat set must not send apiKey: %#v", body)
	}
	if _, ok := body["models"]; !ok {
		t.Fatalf("existing models should be preserved in PUT body: %#v", body)
	}
	if body["systemPrompt"] != "你是测试助手" {
		t.Fatalf("existing systemPrompt should be preserved: %#v", body)
	}
	mustContain(t, stdout, "auto/deepseek-v4.1-flash", "model output")
}

func TestChatConfigSetFlags(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--magpie-service-id", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"--show-model-selector=false",
		"--yes")
	if code != 0 {
		t.Fatalf("set exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[1].Body)
	if body["magpieServiceId"] != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || body["showModelSelector"] != false {
		t.Fatalf("body = %#v", body)
	}
	// Flag validation rejects the removed --base-url.
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	if code, _, _ := runCLI(t, app2, "", "chat", "config", "set", "--base-url", "https://x", "--yes"); code != 2 {
		t.Fatalf("--base-url exit = %d, want 2", code)
	}
	if log2.count() != 0 {
		t.Fatalf("requests = %d", log2.count())
	}
}

func TestChatConfigSetClearKeyIsRejected(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, _ := runCLI(t, app, "", "chat", "config", "set", "--clear-api-key", "--yes")
	if code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestChatConfigTest(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatTestFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "chat", "config", "test")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/api/apps/chat/test" {
		t.Fatalf("calls = %#v", calls)
	}
	mustContain(t, stdout, "auto/deepseek-v4.1-flash", "model id")
	mustContain(t, stdout, "DeepSeek V4.1 Flash", "display name")
	mustContain(t, stderr, "连接成功：2 个模型", "summary")
	if !strings.Contains(stderr, "42 ms") {
		t.Fatalf("stderr missing latency: %s", stderr)
	}

	// Explicit service id + temporary key are sent; baseUrl is rejected as an
	// unknown flag.
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatTestFixture
	})
	if code, _, stderr := runCLI(t, app2, "", "chat", "config", "test",
		"--magpie-service-id", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"--api-key", "sk-temp-key") ; code != 0 {
		t.Fatalf("test with service exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log2.snapshot()[0].Body)
	if body["magpieServiceId"] != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || body["apiKey"] != "sk-temp-key" {
		t.Fatalf("test body = %#v", body)
	}
	if _, has := body["baseUrl"]; has {
		t.Fatalf("test body must not send baseUrl: %#v", body)
	}
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatTestFixture
	})
	if code, _, _ := runCLI(t, app3, "", "chat", "config", "test", "--base-url", "https://x"); code != 2 {
		t.Fatalf("--base-url exit = %d, want 2", code)
	}
	if log3.count() != 0 {
		t.Fatalf("requests = %d", log3.count())
	}
}
