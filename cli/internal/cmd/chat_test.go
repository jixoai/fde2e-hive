package cmd

import (
	"net/http"
	"os"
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
  "models": [
    {"id": "auto/deepseek-v4.1-flash", "displayName": "DeepSeek V4.1 Flash", "thinkingEffort": "high", "maxContextTokens": 128000, "temperature": 0.2, "thinkingBudgetTokens": 4096},
    {"id": "other/model", "displayName": "other/model", "thinkingEffort": null, "maxContextTokens": null, "temperature": null, "thinkingBudgetTokens": null}
  ],
  "groupOverrides": {
    "vip": {
      "mode": "append",
      "model": null,
      "models": [
        {"id": "vip/extra", "displayName": "VIP Extra", "thinkingEffort": "max", "maxContextTokens": null, "temperature": null, "thinkingBudgetTokens": null}
      ]
    },
    "svip": {"mode": "inherit", "model": null, "models": []}
  },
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
	mustContain(t, stdout, "MODELS", "models header")
	mustContain(t, stdout, "auto/deepseek-v4.1-flash(DeepSeek V4.1 Flash)", "model summary")
	mustContain(t, stdout, "other/model", "second model summary")
	mustContain(t, stdout, "GROUPS", "groups header")
	mustContain(t, stdout, "svip:inherit, vip:append", "group overrides summary")
}

func TestChatConfigSetModelsAndGroupOverrides(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	// --models updates the id list while preserving metadata of existing ids
	// and adding default metadata for new ids.
	code, _, stderr := runCLI(t, app, "", "chat", "config", "set",
		"--models", "other/model,auto/deepseek-v4.1-flash,new/model", "--yes")
	if code != 0 {
		t.Fatalf("set --models exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[1].Body)
	models, _ := body["models"].([]any)
	if len(models) != 3 {
		t.Fatalf("models = %#v", body["models"])
	}
	if got := objectOf(models[0]); got["id"] != "other/model" || got["thinkingEffort"] != nil {
		t.Fatalf("first model = %#v", got)
	}
	if got := objectOf(models[1]); got["id"] != "auto/deepseek-v4.1-flash" || got["displayName"] != "DeepSeek V4.1 Flash" ||
		got["thinkingEffort"] != "high" || got["maxContextTokens"] != float64(128000) ||
		got["temperature"] != float64(0.2) || got["thinkingBudgetTokens"] != float64(4096) {
		t.Fatalf("preserved existing metadata = %#v", got)
	}
	if got := objectOf(models[2]); got["id"] != "new/model" || got["displayName"] != "new/model" ||
		got["thinkingEffort"] != nil || got["maxContextTokens"] != nil ||
		got["temperature"] != nil || got["thinkingBudgetTokens"] != nil {
		t.Fatalf("new model default metadata = %#v", got)
	}

	// --models-json accepts an inline JSON array and --group-overrides-json an
	// inline JSON object.
	app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr = runCLI(t, app2, "", "chat", "config", "set",
		"--models-json", `[{"id":"m/a","displayName":"Model A","thinkingEffort":"xhigh","maxContextTokens":4096}]`,
		"--group-overrides-json", `{"vip":{"mode":"overwrite","model":"m/a","models":[{"id":"m/a","displayName":"Model A","thinkingEffort":null,"maxContextTokens":null}]}}`,
		"--yes")
	if code != 0 {
		t.Fatalf("set json flags exit = %d\nstderr=%s", code, stderr)
	}
	body2 := decodeCallBody(t, log2.snapshot()[1].Body)
	models2, _ := body2["models"].([]any)
	if len(models2) != 1 || objectOf(models2[0])["thinkingEffort"] != "xhigh" {
		t.Fatalf("models-json body = %#v", body2["models"])
	}
	overrides2, _ := body2["groupOverrides"].(map[string]any)
	if objectOf(overrides2["vip"])["mode"] != "overwrite" || objectOf(overrides2["vip"])["model"] != "m/a" {
		t.Fatalf("group-overrides-json body = %#v", body2["groupOverrides"])
	}

	// --models-json reads a file path when it exists.
	dir := t.TempDir()
	modelsFile := dir + "/models.json"
	if err := os.WriteFile(modelsFile, []byte(`[{"id":"file/model","displayName":"File Model","thinkingEffort":null,"maxContextTokens":null}]`), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}
	app3, log3 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	code, _, stderr = runCLI(t, app3, "", "chat", "config", "set", "--models-json", modelsFile, "--yes")
	if code != 0 {
		t.Fatalf("set models file exit = %d\nstderr=%s", code, stderr)
	}
	models3, _ := decodeCallBody(t, log3.snapshot()[1].Body)["models"].([]any)
	if len(models3) != 1 || objectOf(models3[0])["id"] != "file/model" {
		t.Fatalf("models from file = %#v", models3)
	}

	// --models and --models-json are mutually exclusive; malformed JSON is a
	// usage error.
	app4, log4 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	if code, _, _ := runCLI(t, app4, "", "chat", "config", "set", "--models", "a", "--models-json", "[]", "--yes"); code != 2 {
		t.Fatalf("conflicting model flags exit = %d, want 2", code)
	}
	if log4.count() != 0 {
		t.Fatalf("requests = %d, want 0", log4.count())
	}
	app5, log5 := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, chatConfigFixture
	})
	if code, _, _ := runCLI(t, app5, "", "chat", "config", "set", "--models-json", "{", "--yes"); code != 2 {
		t.Fatalf("malformed models-json exit = %d, want 2", code)
	}
	if log5.count() != 0 {
		t.Fatalf("requests = %d, want 0", log5.count())
	}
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
	models, ok := body["models"].([]any)
	if !ok || len(models) != 2 {
		t.Fatalf("existing model objects should be preserved in PUT body: %#v", body["models"])
	}
	firstModel := objectOf(models[0])
	if firstModel["id"] != "auto/deepseek-v4.1-flash" || firstModel["displayName"] != "DeepSeek V4.1 Flash" ||
		firstModel["thinkingEffort"] != "high" || firstModel["maxContextTokens"] != float64(128000) {
		t.Fatalf("model metadata lost in PUT body: %#v", firstModel)
	}
	overrides, ok := body["groupOverrides"].(map[string]any)
	if !ok || objectOf(overrides["vip"])["mode"] != "append" || objectOf(overrides["svip"])["mode"] != "inherit" {
		t.Fatalf("existing groupOverrides should be preserved verbatim: %#v", body["groupOverrides"])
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
		"--api-key", "sk-temp-key"); code != 0 {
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
