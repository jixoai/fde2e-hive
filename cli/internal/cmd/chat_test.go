package cmd

import (
	"net/http"
	"strings"
	"testing"
)

const chatConfigFixture = `{
  "enabled": true,
  "baseUrl": "https://fde2e.aiweb.xin",
  "apiKeyConfigured": true,
  "apiKeyMask": "••••••••",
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
	mustContain(t, stdout, "••••••••", "mask")
	mustContain(t, stdout, "auto/deepseek-v4.1-flash", "model")
}

func TestChatConfigSetRequiresYesAndSecretConfig(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if call.Method == http.MethodGet {
			return http.StatusOK, chatConfigFixture
		}
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--enabled", "--api-key", "sk-cli-secret-123")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "保存 Chat 应用配置", "plan")
	mustContain(t, stderr, "--yes", "refusal")
	if log.count() != 0 {
		t.Fatalf("requests = %d, want 0 before confirmation", log.count())
	}

	code, stdout, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--enabled", "--api-key", "sk-cli-secret-123", "--model", "auto/deepseek-v4.1-flash", "--yes")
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
	if body["enabled"] != true || body["apiKey"] != "sk-cli-secret-123" ||
		body["baseUrl"] != "https://fde2e.aiweb.xin" || body["model"] != "auto/deepseek-v4.1-flash" {
		t.Fatalf("body = %#v", body)
	}
	if _, ok := body["models"]; !ok {
		t.Fatalf("existing models should be preserved in PUT body: %#v", body)
	}
	if body["systemPrompt"] != "你是测试助手" {
		t.Fatalf("existing systemPrompt should be preserved: %#v", body)
	}
	mustNotContain(t, stdout, "sk-cli-secret-123", "stdout secret")
	mustContain(t, stdout, "••••••••", "mask output")
}

func TestChatConfigSetClearKey(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--clear-api-key", "--enabled=false", "--yes")
	if code != 0 {
		t.Fatalf("clear exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 2 || calls[1].Method != http.MethodPut {
		t.Fatalf("calls = %#v", calls)
	}
	body := decodeCallBody(t, calls[1].Body)
	if body["clearApiKey"] != true || body["enabled"] != false {
		t.Fatalf("body = %#v", body)
	}
	if _, ok := body["apiKey"]; ok {
		t.Fatalf("clear without apiKey must not send apiKey: %#v", body)
	}
}

func TestChatConfigSetRejectsConflictingKeyFlags(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--api-key", "sk-x", "--clear-api-key", "--yes")
	if code != 2 {
		t.Fatalf("conflict exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "不能同时提供", "conflict")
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
}
