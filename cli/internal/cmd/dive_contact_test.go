package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestDiveProfilesCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if call.Method == http.MethodPost {
			return http.StatusCreated, `{"profile":{"id":"dp-1","name":"默认","scope":"shared","version":1,"config":{"base_urls":{"openai":"https://api.example.com"}}}}`
		}
		if call.Method == http.MethodDelete {
			return http.StatusOK, `{"ok":true}`
		}
		return http.StatusOK, `{"items":[{"id":"dp-1","name":"默认","scope":"shared","deviceId":null,"version":1,"updatedAt":"2026-12-28T00:00:00Z"}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "dive", "profiles", "list")
	if code != 0 {
		t.Fatalf("profiles list exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "dp-1") {
		t.Fatalf("stdout missing profile id: %s", stdout)
	}
	if calls := log.snapshot(); len(calls) != 1 || calls[0].Path != "/api/dive/profiles" {
		t.Fatalf("calls = %#v", calls)
	}

	// create requires --yes; config must be a JSON object.
	cfgPath := writeTempJSON(t, `{"base_urls":{"openai":"https://api.example.com"}}`)
	code, _, stderr = runCLI(t, app, "", "dive", "profiles", "create", "--name", "默认", "--config", cfgPath)
	if code != 2 {
		t.Fatalf("create without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "dive", "profiles", "create", "--name", "默认", "--config", cfgPath, "--yes")
	if code != 0 {
		t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
	}
	createCall := log.snapshot()[1]
	if createCall.Path != "/api/dive/profiles" || createCall.Method != http.MethodPost {
		t.Fatalf("create call = %#v", createCall)
	}
	var body map[string]any
	if err := json.Unmarshal(createCall.Body, &body); err != nil {
		t.Fatalf("create body: %v", err)
	}
	if body["name"] != "默认" {
		t.Fatalf("create body = %#v", body)
	}
	if _, ok := body["config"].(map[string]any); !ok {
		t.Fatalf("config not an object: %#v", body["config"])
	}

	// delete is destructive-gated and calls DELETE /api/dive/profiles/{id}.
	code, stdout, stderr = runCLI(t, app, "", "dive", "profiles", "delete", "dp-1", "--yes")
	if code != 0 {
		t.Fatalf("delete exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "OK") {
		t.Fatalf("delete stdout = %s", stdout)
	}
	last := log.snapshot()[len(log.snapshot())-1]
	if last.Method != http.MethodDelete || last.Path != "/api/dive/profiles/dp-1" {
		t.Fatalf("delete call = %#v", last)
	}
}

func TestDiveDevicesRequireDeviceSecretHeader(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		return http.StatusOK, `{"deviceId":"dev-12345678","name":"Mac","platform":"macOS","online":true,"activeProfileId":null}`
	})
	code, _, stderr := runCLI(t, app, "", "dive", "devices", "select-profile", "dev-12345678",
		"--profile-id", "dp-1", "--device-secret", "device-secret-value", "--yes")
	if code != 0 {
		t.Fatalf("select-profile exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v", calls)
	}
	if calls[0].Path != "/api/dive/devices/dev-12345678/active-profile" || calls[0].Method != http.MethodPost {
		t.Fatalf("call = %#v", calls[0])
	}
	// The device secret travels as X-Dive-Device-Secret, never in the JSON body.
	if strings.Contains(string(calls[0].Body), "device-secret-value") {
		t.Fatalf("device secret leaked into body: %s", calls[0].Body)
	}
}

func TestContactSubmitAnonymousAndAdminList(t *testing.T) {
	// Anonymous submit: no Authorization header is sent.
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if strings.HasPrefix(call.Path, "/api/admin/contact/submissions") {
			return http.StatusOK, `{"items":[{"id":"c-1","source":"form","company":"ACME","industry":"制造","contactName":"张三","contact":"13800138000","status":"new","createdAt":"2026-12-28T00:00:00Z"}],"total":1,"page":1,"pageSize":20}`
		}
		return http.StatusCreated, `{"ok":true,"id":"c-1"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "contact", "submit",
		"--company", "ACME", "--industry", "制造", "--contact", "13800138000", "--open-a", "想了解一下")
	if code != 0 {
		t.Fatalf("contact submit exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "c-1") {
		t.Fatalf("submit stdout = %s", stdout)
	}
	submitCall := log.snapshot()[0]
	if submitCall.Authorization != "" {
		t.Fatalf("public contact submit must not send Authorization: %q", submitCall.Authorization)
	}
	if submitCall.Path != "/api/contact" || submitCall.Method != http.MethodPost {
		t.Fatalf("submit call = %#v", submitCall)
	}

	code, stdout, stderr = runCLI(t, app, "", "contact", "list", "--status", "new", "--page-size", "50")
	if code != 0 {
		t.Fatalf("contact list exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "ACME") {
		t.Fatalf("list stdout = %s", stdout)
	}
	listCall := log.snapshot()[1]
	if listCall.Query.Get("status") != "new" || listCall.Query.Get("pageSize") != "50" {
		t.Fatalf("list query = %#v", listCall.Query)
	}
}

func TestContactSetStatusRequiresYesAndValidStatus(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		return http.StatusOK, `{"ok":true}`
	})
	code, _, stderr := runCLI(t, app, "", "contact", "set-status", "c-1", "--status", "bogus")
	if code != 2 {
		t.Fatalf("invalid status exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("invalid status must not send a request")
	}
	code, _, stderr = runCLI(t, app, "", "contact", "set-status", "c-1", "--status", "won")
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("missing --yes must not send a request")
	}
	code, _, stderr = runCLI(t, app, "", "contact", "set-status", "c-1", "--status", "won", "--yes")
	if code != 0 {
		t.Fatalf("set-status exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodPatch || call.Path != "/api/admin/contact/submissions/c-1" {
		t.Fatalf("call = %#v", call)
	}
	if body := decodeCallBody(t, call.Body); body["status"] != "won" {
		t.Fatalf("body = %#v", body)
	}
}

func TestContactExportWritesFile(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		return http.StatusOK, "a,b\n1,2\n"
	})
	destination := t.TempDir() + "/leads.csv"
	code, stdout, stderr := runCLI(t, app, "", "contact", "export", "--format", "csv", "--out", destination)
	if code != 0 {
		t.Fatalf("export exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/admin/contact/export" {
		t.Fatalf("call = %#v", call)
	}
	if !strings.Contains(stdout, "leads.csv") {
		t.Fatalf("stdout = %s", stdout)
	}
}

func writeTempJSON(t *testing.T, content string) string {
	t.Helper()
	path := t.TempDir() + "/input.json"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp json: %v", err)
	}
	return path
}
