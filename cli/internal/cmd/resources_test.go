package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

const tokensFixture = `{
  "total": 2,
  "items": [
    {
      "id": "tok-1",
      "name": "laptop",
      "start": "hive_abc",
      "scopes": ["account:read", "tokens:read"],
      "expiresAt": "2030-01-01T00:00:00Z",
      "createdAt": "2026-01-01T00:00:00Z",
      "lastRequest": null
    },
    {
      "id": "tok-2",
      "name": "ci",
      "start": "hive_def",
      "scopes": ["audit:read"],
      "expiresAt": null,
      "createdAt": "2026-02-01T00:00:00Z",
      "lastRequest": "2026-02-02T00:00:00Z"
    }
  ]
}`

func TestTokensListJSONIsStableArray(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tokens" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, tokensFixture)
	}))

	code, first, stderr := runCLI(t, app, "", "tokens", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	trimmed := strings.TrimSpace(first)
	if !strings.HasPrefix(trimmed, "[") || !strings.HasSuffix(trimmed, "]") {
		t.Fatalf("tokens list -o json is not a JSON array:\n%s", first)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(first), &items); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, first)
	}
	if len(items) != 2 || items[0]["id"] != "tok-1" || items[1]["id"] != "tok-2" {
		t.Fatalf("items = %#v", items)
	}
	if strings.Contains(first, "PREFIX") || strings.Contains(first, "NAME") {
		t.Fatalf("JSON output contains table headers:\n%s", first)
	}

	_, second, _ := runCLI(t, app, "", "tokens", "list", "-o", "json")
	if first != second {
		t.Fatalf("JSON output is not stable across runs:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestTokensListTable(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, tokensFixture)
	}))
	code, stdout, stderr := runCLI(t, app, "", "tokens", "list")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"ID", "NAME", "PREFIX", "SCOPES", "tok-1", "laptop", "hive_abc", "account:read,tokens:read"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table missing %q:\n%s", want, stdout)
		}
	}
}

func TestTokensListYAML(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, tokensFixture)
	}))
	code, stdout, stderr := runCLI(t, app, "", "tokens", "list", "-o", "yaml")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "id: tok-1") {
		t.Fatalf("yaml = %s", stdout)
	}
}

// TestListPagingMetadataMatchesContract guards the stderr status line: only
// fields the server contract actually returned may be printed. Unpaged lists
// (tokens: {items,total}) must not grow a fabricated page=0 pageSize=0.
func TestListPagingMetadataMatchesContract(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, tokensFixture)
	}))
	code, _, stderr := runCLI(t, app, "", "tokens", "list")
	if code != 0 {
		t.Fatalf("tokens list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "total=2", "unpaged status line")
	mustNotContain(t, stderr, "page=", "unpaged status line")
	mustNotContain(t, stderr, "pageSize=", "unpaged status line")

	app, _ = apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"total":1,"page":2,"pageSize":5,"items":[{
			"id":"acct-1","username":"alice","displayName":"Alice",
			"role":"admin","roleLabel":"管理员","realm":"internal","realmLabel":"内部员工",
			"actorKind":"human","actorKindLabel":"人类",
			"status":"active","statusLabel":"正常","createdAt":"2026-01-01T00:00:00Z"}]}`)
	}))
	code, _, stderr = runCLI(t, app, "", "accounts", "list", "--page", "2", "--page-size", "5")
	if code != 0 {
		t.Fatalf("accounts list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "total=1", "paged status line")
	mustContain(t, stderr, "page=2", "paged status line")
	mustContain(t, stderr, "pageSize=5", "paged status line")
}

func TestAccountsListQuery(t *testing.T) {
	var query string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/admin/accounts" {
			t.Errorf("path = %s", r.URL.Path)
		}
		query = r.URL.RawQuery
		writeJSON(w, http.StatusOK, `{
  "total": 1,
  "page": 2,
  "pageSize": 5,
  "items": [
    {
      "id": "acct-1",
      "username": "alice",
      "displayName": "Alice",
      "role": "admin",
      "roleLabel": "管理员",
      "realm": "internal",
      "realmLabel": "内部员工",
      "actorKind": "human",
      "actorKindLabel": "人类",
      "status": "active",
      "statusLabel": "正常",
      "createdAt": "2026-01-01T00:00:00Z",
      "banned": false
    }
  ]
}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "accounts", "list", "--page", "2", "--page-size", "5", "--search", "alice", "-o", "json")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"page=2", "pageSize=5", "search=alice"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q missing %q", query, want)
		}
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(stdout), &items); err != nil || len(items) != 1 || items[0]["username"] != "alice" {
		t.Fatalf("items = %s (err=%v)", stdout, err)
	}
}

func TestAccountsListTableLabels(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"total":1,"page":1,"pageSize":20,"items":[{
			"id":"acct-1","username":"alice","displayName":"Alice",
			"role":"admin","roleLabel":"管理员","realm":"internal","realmLabel":"内部员工",
			"actorKind":"human","actorKindLabel":"人类",
			"status":"active","statusLabel":"正常","createdAt":"2026-01-01T00:00:00Z"}]}`)
	}))
	code, stdout, _ := runCLI(t, app, "", "accounts", "list")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	for _, want := range []string{"USERNAME", "alice", "管理员", "内部员工", "人类", "正常"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table missing %q:\n%s", want, stdout)
		}
	}
}

func TestAuditListQueryAndTable(t *testing.T) {
	var query string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/audit" {
			t.Errorf("path = %s", r.URL.Path)
		}
		query = r.URL.RawQuery
		writeJSON(w, http.StatusOK, `{"total":1,"page":1,"pageSize":10,"items":[{
			"id":"evt-1","type":"cli.authorize","actor":{"id":"acct-1","username":"alice"},
			"ip":"203.0.113.5","meta":{},"createdAt":"2026-01-01T00:00:00Z"}]}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "audit", "list",
		"--page", "1", "--page-size", "10", "--type", "cli",
		"--since", "2026-01-01", "--until", "2026-01-31", "--all")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"page=1", "pageSize=10", "type=cli", "since=2026-01-01", "until=2026-01-31", "all=1"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q missing %q", query, want)
		}
	}
	for _, want := range []string{"TIME", "TYPE", "ACTOR", "cli.authorize", "alice", "203.0.113.5"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table missing %q:\n%s", want, stdout)
		}
	}
}

func TestAuditAllFlagForms(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantAll string
	}{
		{"bare", []string{"--all"}, "all=1"},
		{"space value", []string{"--all", "1"}, "all=1"},
		{"equals value", []string{"--all=true"}, "all=1"},
		{"explicit false", []string{"--all", "0"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var query string
			app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.RawQuery
				writeJSON(w, http.StatusOK, `{"total":0,"items":[]}`)
			}))
			args := append([]string{"audit", "list"}, tc.args...)
			code, _, stderr := runCLI(t, app, "", args...)
			if code != 0 {
				t.Fatalf("exit = %d\nstderr=%s", code, stderr)
			}
			if tc.wantAll == "" {
				if strings.Contains(query, "all=") {
					t.Fatalf("query %q should not contain all", query)
				}
			} else if !strings.Contains(query, tc.wantAll) {
				t.Fatalf("query %q missing %q", query, tc.wantAll)
			}
		})
	}
}

func TestAuditListItemWithoutActor(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"total":1,"items":[{
			"id":"evt-2","type":"system.prune","actor":null,"ip":null,"meta":{},"createdAt":"2026-01-01T00:00:00Z"}]}`)
	}))
	code, stdout, _ := runCLI(t, app, "", "audit", "list")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout, "系统") {
		t.Fatalf("system actor should render as 系统:\n%s", stdout)
	}
}

func TestSettingsGet(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/admin/settings/auth" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{"registrationMode":"invite","initialPasswordTtlHours":24}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "settings", "get")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"KEY", "VALUE", "registrationMode", "invite", "initialPasswordTtlHours", "24"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table missing %q:\n%s", want, stdout)
		}
	}

	code, stdout, _ = runCLI(t, app, "", "settings", "get", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(stdout), &settings); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if settings["registrationMode"] != "invite" {
		t.Fatalf("settings = %#v", settings)
	}
}

func TestMultiProfileCredentialsAreIsolated(t *testing.T) {
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("default profile must not be called in this test")
	}))
	defer serverA.Close()
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer acme-value" {
			t.Errorf("Authorization = %q", got)
		}
		writeJSON(w, http.StatusOK, meJSON("acme-user", "user", "external"))
	}))
	defer serverB.Close()

	app := testApp(t, serverA)
	configPath := app.configPathForTest(t)
	writeTwoProfiles(t, configPath, serverA.URL, serverB.URL)
	seedProfileCredential(t, app, "acme", credentials.Credential{
		Token: "acme-value", TokenID: "tok-acme", Origin: serverB.URL, ExpiresAt: "2030-01-01T00:00:00Z",
	})

	code, stdout, stderr := runCLI(t, app, "", "--profile", "acme", "auth", "whoami", "-o", "json")
	if code != 0 {
		t.Fatalf("acme whoami exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "acme-user") {
		t.Fatalf("stdout = %s", stdout)
	}

	code, _, stderr = runCLI(t, app, "", "auth", "whoami")
	if code != 1 {
		t.Fatalf("default whoami exit = %d, want 1", code)
	}
	if !strings.Contains(stderr, "未登录") {
		t.Fatalf("default whoami stderr = %s", stderr)
	}
}
