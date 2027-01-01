package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const capabilityAdminFixture = `{
  "items": [
    {"capability":"tokens:read","name":"查看令牌","description":"读取令牌列表","group":"security",
     "source":"manual","sourceLabel":"手动授予","expiresAt":null,
     "inheritedFromOrg":false,"inheritedFromOrgId":null}
  ],
  "effective": [
    {"capability":"tokens:read","name":"查看令牌","description":"读取令牌列表","group":"security",
     "source":"manual","sourceLabel":"手动授予","expiresAt":null,
     "inheritedFromOrg":false,"inheritedFromOrgId":null},
    {"capability":"audit:read","name":"查看审计","description":"读取审计事件","group":"security",
     "source":"manual","sourceLabel":"手动授予","expiresAt":null,
     "inheritedFromOrg":true,"inheritedFromOrgId":"org-1"}
  ],
  "inheritedFromOrg": false
}`

const inviteFixture = `{
  "id":"inv-1","code":"ABCD-EFGH-IJKL-MNOP","createdBy":"acct-1","note":"team onboarding",
  "maxUses":1,"usedCount":0,"grants":["tokens:read"],
  "expiresAt":"2026-11-18T00:00:00Z","revokedAt":null,
  "createdAt":"2026-11-11T00:00:00Z","status":"active"
}`

const authSettingsFixture = `{"registrationMode":"invite","initialPasswordTtlHours":24}`

const apiTokenFixture = `{
  "id":"tok-1","name":"ci","start":"hive_SEC",
  "scopes":["tokens:read","audit:read"],
  "expiresAt":"2026-12-11T00:00:00Z",
  "createdAt":"2026-11-11T00:00:00Z",
  "lastRequest":null
}`

func TestAccountsSetStatus(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true}`
	})
	code, _, stderr := runCLI(t, app, "", "accounts", "set-status", "acct-1",
		"--status", "suspended", "--reason", "spam")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stderr, "停用账号 acct-1", "plan")
	mustContain(t, stderr, "--yes", "refusal")

	code, stdout, stderr := runCLI(t, app, "", "accounts", "set-status", "acct-1",
		"--status", "suspended", "--reason", "spam", "--yes")
	if code != 0 {
		t.Fatalf("ban exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodPost ||
		calls[0].Path != "/api/admin/accounts/acct-1/ban" {
		t.Fatalf("calls = %#v", calls)
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["reason"] != "spam" {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stdout, "已停用", "ban output")

	code, stdout, stderr = runCLI(t, app, "", "accounts", "set-status", "acct-1",
		"--status", "active", "--yes")
	if code != 0 {
		t.Fatalf("unban exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	if calls[1].Path != "/api/admin/accounts/acct-1/unban" {
		t.Fatalf("path = %s", calls[1].Path)
	}
	if len(calls[1].Body) != 0 {
		t.Fatalf("unban body = %s, want empty", calls[1].Body)
	}
	mustContain(t, stdout, "已启用", "unban output")

	code, stdout, stderr = runCLI(t, app, "", "accounts", "set-status", "acct-1",
		"--status", "active", "-o", "json", "--yes")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil || payload["ok"] != true {
		t.Fatalf("json = %s (err=%v)", stdout, err)
	}
}

func TestAccountsSetStatusValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("validation failures must not call the API")
		return http.StatusOK, `{}`
	})
	for _, args := range [][]string{
		{"accounts", "set-status", "acct-1", "--yes"},
		{"accounts", "set-status", "acct-1", "--status", "weird", "--yes"},
		{"accounts", "set-status", "acct-1", "--status", "active", "--reason", "x", "--yes"},
		{"accounts", "set-status", "", "--status", "active", "--yes"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestAccountsGrantsGet(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, capabilityAdminFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "grants", "get", "acct-1")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"CAPABILITY", "tokens:read", "查看令牌", "手动授予"} {
		mustContain(t, stdout, want, "capability table")
	}
	mustContain(t, stderr, "直接授予 1 项；有效 2 项", "summary")
	if calls := log.snapshot(); calls[0].Path != "/api/admin/accounts/acct-1/capabilities" {
		t.Fatalf("path = %s", calls[0].Path)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "grants", "get", "acct-1", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	items, _ := payload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %#v", payload["items"])
	}
}

func TestAccountsGrantsGrant(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"capability":{"capability":"tokens:read","name":"查看令牌",
"description":"读取令牌列表","group":"security","source":"manual","sourceLabel":"手动授予",
"expiresAt":"2027-01-01T00:00:00Z","inheritedFromOrg":false,"inheritedFromOrgId":null}}`
	})
	// Pin the CLI clock so the --expires-at future-date assertion never becomes
	// a wall-clock time bomb (2027-01-01T00:00:00Z must always be after "now").
	app.Now = func() time.Time { return time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC) }
	code, stdout, stderr := runCLI(t, app, "", "accounts", "grants", "grant", "acct-1",
		"--capability", "tokens:read", "--expires-at", "2027-01-01T00:00:00Z")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPost || calls[0].Path != "/api/admin/accounts/acct-1/capabilities" {
		t.Fatalf("call = %#v", calls[0])
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["capability"] != "tokens:read" || body["expiresAt"] != "2027-01-01T00:00:00Z" {
		t.Fatalf("body = %#v", body)
	}
	for _, want := range []string{"tokens:read", "手动授予", "2027-01-01T00:00:00Z"} {
		mustContain(t, stdout, want, "grant output")
	}

	for _, args := range [][]string{
		{"accounts", "grants", "grant", "acct-1"},
		{"accounts", "grants", "grant", "acct-1", "--capability", "tokens:read", "--expires-at", "tomorrow"},
		{"accounts", "grants", "grant", "acct-1", "--capability", "tokens:read", "--expires-at", "2020-01-01T00:00:00Z"},
		// boundary: deadline == injected clock -> deadline.After(now) is false -> usage error
		{"accounts", "grants", "grant", "acct-1", "--capability", "tokens:read", "--expires-at", "2026-11-11T12:00:00Z"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsGrantsRevoke(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true}`
	})
	code, _, stderr := runCLI(t, app, "", "accounts", "grants", "revoke", "acct-1", "--capability", "tokens:read")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stderr, "--yes", "refusal")

	code, stdout, stderr := runCLI(t, app, "", "accounts", "grants", "revoke", "acct-1",
		"--capability", "tokens:read", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	wantPath := "/api/admin/accounts/acct-1/capabilities/tokens:read"
	if calls[0].Method != http.MethodDelete || calls[0].Path != wantPath {
		t.Fatalf("call = %s %s (want %s)", calls[0].Method, calls[0].Path, wantPath)
	}
	mustContain(t, stdout, "已回收", "revoke output")
}

func TestAccountsGrantsSet(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, capabilityAdminFixture
	})
	code, _, stderr := runCLI(t, app, "", "accounts", "grants", "set", "acct-1",
		"--capability", "tokens:read")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}

	code, stdout, stderr := runCLI(t, app, "", "accounts", "grants", "set", "acct-1",
		"--capability", "tokens:read", "--capability", "audit:read", "--capability", "tokens:read", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPut {
		t.Fatalf("method = %s", calls[0].Method)
	}
	body := decodeCallBody(t, calls[0].Body)
	grants, _ := body["grants"].([]any)
	if len(grants) != 2 {
		t.Fatalf("grants = %#v (duplicates must be removed)", body["grants"])
	}
	first, _ := grants[0].(map[string]any)
	if first["capability"] != "tokens:read" {
		t.Fatalf("grants[0] = %#v", grants[0])
	}
	mustContain(t, stdout, "CAPABILITY", "set output")

	code, stdout, stderr = runCLI(t, app, "", "accounts", "grants", "set", "acct-1", "--clear", "--yes")
	if code != 0 {
		t.Fatalf("clear exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	grants, ok := body["grants"].([]any)
	if !ok || len(grants) != 0 {
		t.Fatalf("grants = %#v, want an empty array", body["grants"])
	}

	for _, args := range [][]string{
		{"accounts", "grants", "set", "acct-1", "--yes"},
		{"accounts", "grants", "set", "acct-1", "--clear", "--capability", "tokens:read", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestInviteRegistrationsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"total":1,"page":1,"pageSize":20,"items":[` + inviteFixture + `]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "invite-registrations", "list", "--page", "1", "--page-size", "20")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"CODE(HINT)", "ABCD-EFGH-IJKL-MNOP", "0/1", "team onboarding"} {
		mustContain(t, stdout, want, "invite table")
	}
	if calls := log.snapshot(); calls[0].Query.Get("pageSize") != "20" {
		t.Fatalf("query = %v", calls[0].Query)
	}
}

func TestInviteRegistrationsCreate(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		code := fmt.Sprintf("CODE-%04d-AAAA-BBBB", index+1)
		return http.StatusOK, fmt.Sprintf(`{"inviteRegistration":{
"id":"inv-%d","code":%q,"createdBy":"acct-1","note":"team","maxUses":3,"usedCount":0,
"grants":["tokens:read"],"expiresAt":"2026-11-18T00:00:00Z","revokedAt":null,
"createdAt":"2026-11-11T00:00:00Z","status":"active"}}`, index+1, code)
	})
	code, stdout, stderr := runCLI(t, app, "", "invite-registrations", "create", "--count", "2", "--ttl", "7d",
		"--grant", "tokens:read", "--note", "team", "--max-uses", "3")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	for _, call := range calls {
		if call.Method != http.MethodPost || call.Path != "/api/admin/invite-registrations" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["note"] != "team" || body["maxUses"] != float64(3) {
			t.Fatalf("body = %#v", body)
		}
		grants, _ := body["grants"].([]any)
		if len(grants) != 1 || grants[0] != "tokens:read" {
			t.Fatalf("grants = %#v", body["grants"])
		}
		if _, ok := body["expiresAt"].(string); !ok {
			t.Fatalf("expiresAt missing: %#v", body)
		}
	}
	mustContain(t, stdout, "CODE-0001-AAAA-BBBB", "created codes")
	mustContain(t, stdout, "CODE-0002-AAAA-BBBB", "created codes")
	mustContain(t, stderr, "邀请注册已创建：邀请码明文只在本次输出中出现一次", "warning")

	code, stdout, stderr = runCLI(t, app, "", "invite-registrations", "create", "--count", "2", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var invites []map[string]any
	if err := json.Unmarshal([]byte(stdout), &invites); err != nil || len(invites) != 2 {
		t.Fatalf("json = %s (err=%v)", stdout, err)
	}
}

func TestInviteRegistrationsCreatePartialFailure(t *testing.T) {
	app, _ := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if index == 0 {
			return http.StatusOK, `{"inviteRegistration":` + inviteFixture + `}`
		}
		return http.StatusInternalServerError, `{"code":"E_INTERNAL","message":"内部错误"}`
	})
	code, _, stderr := runCLI(t, app, "", "invite-registrations", "create", "--count", "2")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "已成功创建 1 个邀请注册", "partial failure")
}

func TestInviteRegistrationsRevoke(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"inviteRegistration":{"id":"inv-1","code":"AB**","createdBy":"acct-1",
"note":null,"maxUses":1,"usedCount":0,"grants":[],"expiresAt":null,"revokedAt":"2026-11-11T00:00:00Z",
"createdAt":"2026-11-11T00:00:00Z","status":"revoked"}}`
	})
	code, _, stderr := runCLI(t, app, "", "invite-registrations", "revoke", "inv-1")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	code, stdout, stderr := runCLI(t, app, "", "invite-registrations", "revoke", "inv-1", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if calls := log.snapshot(); calls[0].Path != "/api/admin/invite-registrations/inv-1/revoke" {
		t.Fatalf("path = %s", calls[0].Path)
	}
	mustContain(t, stdout, "已吊销", "revoke output")
}

func TestSettingsSet(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, authSettingsFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "settings", "set", "registrationMode", "invite")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPut || calls[0].Path != "/api/admin/settings/auth" {
		t.Fatalf("call = %s %s", calls[0].Method, calls[0].Path)
	}
	body := decodeCallBody(t, calls[0].Body)
	if len(body) != 1 || body["registrationMode"] != "invite" {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stdout, "registrationMode", "settings table")
	mustContain(t, stdout, "invite", "settings table")
	mustContain(t, stderr, "已更新 registrationMode=invite", "confirmation")

	code, _, stderr = runCLI(t, app, "", "settings", "set", "initialPasswordTtlHours", "48")
	if code != 0 {
		t.Fatalf("ttl exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	if body["initialPasswordTtlHours"] != float64(48) {
		t.Fatalf("body = %#v", body)
	}

	for _, args := range [][]string{
		{"settings", "set", "unknown", "x"},
		{"settings", "set", "registrationMode", "sometimes"},
		{"settings", "set", "initialPasswordTtlHours", "0"},
		{"settings", "set", "initialPasswordTtlHours", "721"},
		{"settings", "set", "initialPasswordTtlHours", "abc"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestTokensCreate(t *testing.T) {
	const secret = "hive_PLAINTEXT_TOKEN_VALUE"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"token":%q,"apiKey":%s}`, secret, apiTokenFixture)
	})
	code, stdout, stderr := runCLI(t, app, "", "tokens", "create", "--name", "ci",
		"--scopes", "tokens:read,audit:read", "--expires-in-days", "7")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[0].Method != http.MethodPost || calls[0].Path != "/api/tokens" {
		t.Fatalf("call = %s %s", calls[0].Method, calls[0].Path)
	}
	body := decodeCallBody(t, calls[0].Body)
	if body["name"] != "ci" || body["expiresInDays"] != float64(7) {
		t.Fatalf("body = %#v", body)
	}
	scopes, _ := body["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "tokens:read" {
		t.Fatalf("scopes = %#v", body["scopes"])
	}
	if count := strings.Count(stdout+stderr, secret); count != 1 {
		t.Fatalf("token printed %d times, want 1:\nstdout=%s\nstderr=%s", count, stdout, stderr)
	}
	mustContain(t, stderr, "一次性令牌只显示这一次", "warning")
	mustNotContain(t, stdout, secret, "stdout")
	for _, want := range []string{"ID", "tok-1", "hive_SEC", "tokens:read,audit:read"} {
		mustContain(t, stdout, want, "metadata table")
	}

	code, stdout, stderr = runCLI(t, app, "", "tokens", "create", "--name", "ci", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var apiKey map[string]any
	if err := json.Unmarshal([]byte(stdout), &apiKey); err != nil {
		t.Fatalf("stdout is not apiKey JSON: %v\n%s", err, stdout)
	}
	if apiKey["id"] != "tok-1" {
		t.Fatalf("apiKey = %#v", apiKey)
	}
	mustNotContain(t, stdout, secret, "json stdout")
}

func TestTokensCreateTokenOut(t *testing.T) {
	const secret = "hive_PLAINTEXT_TOKEN_VALUE"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"token":%q,"apiKey":%s}`, secret, apiTokenFixture)
	})
	path := filepath.Join(t.TempDir(), "token.txt")
	code, stdout, stderr := runCLI(t, app, "", "tokens", "create", "--name", "ci", "--token-out", path)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v (err=%v)", info, err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.TrimSpace(string(content)) != secret {
		t.Fatalf("content = %q", content)
	}
	if strings.Contains(stdout+stderr, secret) {
		t.Fatalf("token must not be printed when --token-out is used:\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	mustContain(t, stderr, "0600", "token-out confirmation")
}

func TestTokensCreateValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("validation failures must not call the API")
		return http.StatusOK, `{}`
	})
	for _, args := range [][]string{
		{"tokens", "create"},
		{"tokens", "create", "--name", ""},
		{"tokens", "create", "--name", "ci", "--expires-in-days", "0"},
		{"tokens", "create", "--name", "ci", "--expires-in-days", "91"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestTokensRevoke(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		revoked := index == 0
		return http.StatusOK, fmt.Sprintf(`{"ok":true,"revoked":%t,"apiKey":%s}`, revoked, apiTokenFixture)
	})
	code, _, stderr := runCLI(t, app, "", "tokens", "revoke", "tok-1")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}

	code, stdout, stderr := runCLI(t, app, "", "tokens", "revoke", "tok-1", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if calls := log.snapshot(); calls[0].Method != http.MethodDelete ||
		calls[0].Path != "/api/tokens/tok-1" {
		t.Fatalf("call = %s %s", calls[0].Method, calls[0].Path)
	}
	mustContain(t, stdout, "已吊销", "revoke output")

	code, stdout, stderr = runCLI(t, app, "", "tokens", "revoke", "tok-1", "--yes")
	if code != 0 {
		t.Fatalf("idempotent exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "此前已吊销", "idempotent output")

	code, stdout, stderr = runCLI(t, app, "", "tokens", "revoke", "tok-1", "--yes", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if _, ok := payload["apiKey"]; !ok {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestAdminCommandsReportNotFound(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusNotFound, `{"code":"E_NOT_FOUND","message":"账号不存在"}`
	})
	code, _, stderr := runCLI(t, app, "", "accounts", "set-status", "missing",
		"--status", "suspended", "--yes")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "账号不存在", "stderr")
}

func TestAdminCommandsReportForbidden(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusForbidden, `{"code":"E_FORBIDDEN","message":"此操作需要管理员权限"}`
	})
	code, _, stderr := runCLI(t, app, "", "invite-registrations", "list")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "需要管理员能力", "admin hint")
}

func TestAccountsCommandsAppearInHelp(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	for _, args := range [][]string{
		{"accounts", "--help"},
		{"tokens", "--help"},
		{"settings", "--help"},
		{"invite-registrations", "--help"},
		{"tunnels", "--help"},
	} {
		code, stdout, stderr := runCLI(t, app, "", args...)
		if code != 0 {
			t.Fatalf("%v exit = %d\nstderr=%s", args, code, stderr)
		}
		if strings.TrimSpace(stdout) == "" {
			t.Fatalf("%v produced no help text", args)
		}
	}
}
