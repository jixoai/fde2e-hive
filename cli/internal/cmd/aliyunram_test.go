package cmd

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

const aliyunRAMAccountFixture = `{
  "account": {
    "id": "r-1",
    "name": "主账户",
    "description": "短信上游",
    "accessKeyIdMask": "LTAI••••7890",
    "secretsConfigured": true,
    "region": "cn-hangzhou",
    "endpoint": "https://dysmsapi.aliyuncs.com/",
    "status": "active",
    "channelCount": 1,
    "lastCheckedAt": "2026-01-01T00:00:00Z",
    "lastCheckOk": true,
    "createdAt": "2026-01-01T00:00:00Z",
    "updatedAt": "2026-01-01T00:00:00Z"
  }
}`

func TestAliyunRAMCommands(t *testing.T) {
	const rawAK = "LTAI-TEST-RAW-7890"
	const rawSK = "aliyun-secret-raw-value"

	t.Run("list", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"items":[` + mustStripOuterGroup(aliyunRAMAccountFixture) + `]}`
		})
		code, stdout, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "list")
		if code != 0 {
			t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
		}
		calls := log.snapshot()
		if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/aliyun-ram/accounts" {
			t.Fatalf("calls = %#v", calls)
		}
		for _, header := range []string{"ID", "NAME", "REGION", "STATUS", "ACCESSKEY", "CHANNELS", "LASTCHECK"} {
			mustContain(t, stdout, header, "list header")
		}
		mustContain(t, stdout, "主账户", "list name")
		mustContain(t, stdout, "LTAI••••7890", "list mask")
		mustNotContain(t, stdout, rawSK, "list secret")
		mustNotContain(t, stderr, rawSK, "list stderr secret")
	})

	t.Run("get", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, aliyunRAMAccountFixture
		})
		code, stdout, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "get", "r-1")
		if code != 0 {
			t.Fatalf("get exit = %d\nstderr=%s", code, stderr)
		}
		calls := log.snapshot()
		if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/aliyun-ram/accounts/r-1" {
			t.Fatalf("calls = %#v", calls)
		}
		mustContain(t, stdout, "LTAI••••7890", "get mask")
		mustContain(t, stdout, "https://dysmsapi.aliyuncs.com/", "get endpoint")
	})

	t.Run("create requires --yes and hides secrets", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, aliyunRAMAccountFixture
		})
		code, _, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "create",
			"--name", "主账户", "--access-key-id", rawAK, "--access-key-secret", rawSK)
		if code != 2 {
			t.Fatalf("create without --yes exit = %d, want 2\nstderr=%s", code, stderr)
		}
		if log.count() != 0 {
			t.Fatalf("requests before confirm = %d", log.count())
		}
		mustContain(t, stderr, "密钥不回显", "plan secret note")
		mustNotContain(t, stderr, rawAK, "plan raw access key")
		mustNotContain(t, stderr, rawSK, "plan raw secret")

		code, stdout, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "create",
			"--name", "主账户", "--description", "短信上游", "--region", "cn-hangzhou",
			"--endpoint", "https://dysmsapi.aliyuncs.com/",
			"--access-key-id", rawAK, "--access-key-secret", rawSK, "--yes")
		if code != 0 {
			t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPost || call.Path != "/api/aliyun-ram/accounts" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["name"] != "主账户" || body["accessKeyId"] != rawAK || body["accessKeySecret"] != rawSK {
			t.Fatalf("body = %#v", body)
		}
		if body["status"] != "active" || body["region"] != "cn-hangzhou" || body["description"] != "短信上游" {
			t.Fatalf("body = %#v", body)
		}
		mustContain(t, stdout, "LTAI••••7890", "create mask output")
		mustNotContain(t, stdout, rawAK, "stdout raw access key")
		mustNotContain(t, stdout, rawSK, "stdout secret")
		mustNotContain(t, stderr, rawAK, "stderr raw access key")
		mustNotContain(t, stderr, rawSK, "stderr secret")

		// Missing required flags → usage error, no request.
		app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, aliyunRAMAccountFixture
		})
		code, _, _ = runCLI(t, app2, "", "aliyun-ram", "accounts", "create", "--name", "主账户", "--yes")
		if code != 2 || log2.count() != 0 {
			t.Fatalf("create missing creds exit = %d requests = %d, want 2/0", code, log2.count())
		}
	})

	t.Run("create reads secret files", func(t *testing.T) {
		dir := t.TempDir()
		akPath := filepath.Join(dir, "ak.txt")
		skPath := filepath.Join(dir, "sk.txt")
		if err := os.WriteFile(akPath, []byte(rawAK+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skPath, []byte(rawSK+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, aliyunRAMAccountFixture
		})
		code, _, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "create",
			"--name", "主账户", "--access-key-id-file", akPath, "--access-key-secret-file", skPath, "--yes")
		if code != 0 {
			t.Fatalf("create with files exit = %d\nstderr=%s", code, stderr)
		}
		body := decodeCallBody(t, log.snapshot()[0].Body)
		if body["accessKeyId"] != rawAK || body["accessKeySecret"] != rawSK {
			t.Fatalf("body = %#v", body)
		}
	})

	t.Run("update partial fields", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, aliyunRAMAccountFixture
		})
		code, _, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "update", "r-1", "--description", "新描述", "--yes")
		if code != 0 {
			t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPut || call.Path != "/api/aliyun-ram/accounts/r-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["description"] != "新描述" {
			t.Fatalf("body = %#v", body)
		}
		for _, absent := range []string{"name", "region", "endpoint", "status", "accessKeyId", "accessKeySecret"} {
			if _, ok := body[absent]; ok {
				t.Fatalf("partial update must not send %s: %#v", absent, body)
			}
		}

		// No fields → usage error, no request.
		app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, aliyunRAMAccountFixture
		})
		code, _, _ = runCLI(t, app2, "", "aliyun-ram", "accounts", "update", "r-1", "--yes")
		if code != 2 || log2.count() != 0 {
			t.Fatalf("empty update exit = %d requests = %d, want 2/0", code, log2.count())
		}

		// AccessKey secret without id → usage error.
		code, _, _ = runCLI(t, app2, "", "aliyun-ram", "accounts", "update", "r-1", "--access-key-secret", rawSK, "--yes")
		if code != 2 || log2.count() != 0 {
			t.Fatalf("unpaired secret exit = %d requests = %d, want 2/0", code, log2.count())
		}

		// Rotating both secrets requires --yes and doesn't leak them.
		code, _, stderr = runCLI(t, app2, "", "aliyun-ram", "accounts", "update", "r-1",
			"--access-key-id", rawAK, "--access-key-secret", rawSK)
		if code != 2 || log2.count() != 0 {
			t.Fatalf("update without --yes exit = %d requests = %d, want 2/0", code, log2.count())
		}
		mustNotContain(t, stderr, rawAK, "update plan raw access key")
		mustNotContain(t, stderr, rawSK, "update plan raw secret")
		code, stdout, stderr := runCLI(t, app2, "", "aliyun-ram", "accounts", "update", "r-1",
			"--access-key-id", rawAK, "--access-key-secret", rawSK, "--yes")
		if code != 0 {
			t.Fatalf("update secrets exit = %d\nstderr=%s", code, stderr)
		}
		body2 := decodeCallBody(t, log2.snapshot()[0].Body)
		if body2["accessKeyId"] != rawAK || body2["accessKeySecret"] != rawSK {
			t.Fatalf("body = %#v", body2)
		}
		mustNotContain(t, stdout, rawAK, "update stdout raw access key")
		mustNotContain(t, stdout, rawSK, "update stdout secret")
		mustNotContain(t, stderr, rawSK, "update stderr secret")
	})

	t.Run("delete requires --yes", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true}`
		})
		code, _, _ := runCLI(t, app, "", "aliyun-ram", "accounts", "delete", "r-1")
		if code != 2 || log.count() != 0 {
			t.Fatalf("delete without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		code, stdout, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "delete", "r-1", "--yes")
		if code != 0 {
			t.Fatalf("delete exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodDelete || call.Path != "/api/aliyun-ram/accounts/r-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		mustContain(t, stdout, "true", "delete ok output")
	})

	t.Run("test needs no --yes", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true,"provider":"aliyun","latencyMs":123,"checkedAt":"2026-01-01T00:00:00Z"}`
		})
		code, stdout, stderr := runCLI(t, app, "", "aliyun-ram", "accounts", "test", "r-1")
		if code != 0 {
			t.Fatalf("test exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPost || call.Path != "/api/aliyun-ram/accounts/r-1/test" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		mustContain(t, stdout, "OK", "test ok header")
		mustContain(t, stdout, "PROVIDER", "test provider header")
		mustContain(t, stdout, "LATENCYMS", "test latency header")
		mustContain(t, stdout, "aliyun", "test provider")
		mustContain(t, stdout, "123", "test latency")
	})
}
