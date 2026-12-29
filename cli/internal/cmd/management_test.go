package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Phase-2 management surface: accounts create/reset-password, subaccounts,
// capabilities catalog, overview, webrtc, health. Each test pins the wire shape
// (method+path+body) and the one-time-secret discipline.

func readJSONBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	return body
}

func TestAccountsCreateGeneratesPasswordToStderr(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody map[string]any
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotBody = readJSONBody(t, r)
		writeJSON(w, http.StatusCreated, `{
			"account": {"id":"acct-9","username":"newbie","displayName":"新同事","role":"user","realm":"internal","actorKind":"human","status":"active","mustChangePassword":true,"createdAt":"2026-11-14T00:00:00Z","technical":{}},
			"initialPassword": "Temp-Pass-123",
			"generated": true
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "accounts", "create", "--username", "newbie", "--display-name", "新同事", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/admin/accounts" {
		t.Fatalf("wire = %s %s", gotMethod, gotPath)
	}
	if gotBody["username"] != "newbie" || gotBody["realm"] != "internal" || gotBody["actorKind"] != "human" {
		t.Fatalf("body = %#v", gotBody)
	}
	if _, legacy := gotBody["kind"]; legacy {
		t.Fatalf("body must not carry legacy kind: %#v", gotBody)
	}
	if strings.Contains(stdout, "Temp-Pass-123") {
		t.Fatalf("stdout leaked the one-time password:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Temp-Pass-123") {
		t.Fatalf("stderr missing password:\n%s", stderr)
	}
}

func TestAccountsCreatePasswordOutFile(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, `{
			"account": {"id":"acct-9","username":"newbie","realm":"internal","actorKind":"human","status":"active","createdAt":"2026-11-14T00:00:00Z","technical":{}},
			"initialPassword": "Temp-Pass-456",
			"generated": true
		}`)
	}))
	outPath := filepath.Join(t.TempDir(), "pw.txt")

	code, stdout, stderr := runCLI(t, app, "", "accounts", "create", "--username", "newbie", "--yes", "--password-out", outPath)
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if strings.Contains(stdout+stderr, "Temp-Pass-456") {
		t.Fatalf("secret was printed instead of written:\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	content, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read password file: %v", err)
	}
	if strings.TrimSpace(string(content)) != "Temp-Pass-456" {
		t.Fatalf("file content = %q", content)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestAccountsCreateRequiresYesWithoutTTY(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	code, _, stderr := runCLI(t, app, "", "accounts", "create", "--username", "newbie")
	if code == 0 {
		t.Fatalf("expected failure without --yes")
	}
	if !strings.Contains(stderr, "--yes") {
		t.Fatalf("stderr should mention --yes:\n%s", stderr)
	}
}

func TestAccountsCreateRejectsLegacyKindAndParent(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	for _, args := range [][]string{
		{"accounts", "create", "--username", "kid", "--kind", "sub", "--yes"},
		{"accounts", "create", "--username", "kid", "--parent", "acct-1", "--yes"},
		{"accounts", "create", "--username", "kid", "--realm", "people", "--yes"},
		{"accounts", "create", "--username", "kid", "--actor-kind", "robot", "--yes"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	code, _, stderr := runCLI(t, app, "", "accounts", "create", "--username", "kid", "--parent", "acct-1", "--yes")
	if code != 2 || !strings.Contains(stderr, "unknown flag: --parent") {
		t.Fatalf("--parent must be rejected as unknown flag: code=%d stderr=%s", code, stderr)
	}
}

func TestAccountsCreateExternalAgent(t *testing.T) {
	var gotBody map[string]any
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody = readJSONBody(t, r)
		writeJSON(w, http.StatusCreated, `{
			"account": {"id":"acct-10","username":"bot","realm":"internal","actorKind":"agent","status":"active","mustChangePassword":true,"createdAt":"2026-11-14T00:00:00Z","technical":{}},
			"initialPassword": "Bot-Pass-1",
			"generated": true
		}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "accounts", "create", "--username", "bot",
		"--realm", "internal", "--actor-kind", "agent", "--contact-name", "Bot", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if gotBody["realm"] != "internal" || gotBody["actorKind"] != "agent" || gotBody["contactName"] != "Bot" {
		t.Fatalf("body = %#v", gotBody)
	}
	if strings.Contains(stdout, "Bot-Pass-1") || !strings.Contains(stderr, "Bot-Pass-1") {
		t.Fatalf("one-time password handling: stdout=%s stderr=%s", stdout, stderr)
	}
}

func TestAccountsResetPassword(t *testing.T) {
	var gotPath string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(w, http.StatusOK, `{"initialPassword":"Reset-999","mustChangePassword":true}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "accounts", "reset-password", "acct-9", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.HasSuffix(gotPath, "/api/admin/accounts/acct-9/reset-initial-password") {
		t.Fatalf("path = %s", gotPath)
	}
	if strings.Contains(stdout, "Reset-999") {
		t.Fatalf("stdout leaked password")
	}
	if !strings.Contains(stderr, "Reset-999") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestOrgsMembersListReportsTotal(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Server contract: org detail carries the members array; there is no
		// separate admin members-list endpoint.
		if r.URL.Path != "/api/admin/orgs/org-1" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{
			"org":{"id":"org-1","name":"Acme","status":"active"},
			"members":[
				{"orgId":"org-1","accountId":"acct-1","username":"kid","displayName":"Kid","role":"member","status":"active","statusLabel":"正常"},
				{"orgId":"org-1","accountId":"acct-0","username":"owner","displayName":"Owner","role":"owner","status":"active","statusLabel":"正常"}
			],
			"invitations":[],"grants":[],"authorizations":[]
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "accounts", "orgs", "members", "list", "--org", "org-1")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "kid") || !strings.Contains(stdout, "member") {
		t.Fatalf("table missing rows:\n%s", stdout)
	}
	if !strings.Contains(stderr, "total=2") {
		t.Fatalf("total not reported to stderr:\n%s", stderr)
	}

	// positional orgId works too
	var positionalPath string
	app2, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		positionalPath = r.URL.Path
		writeJSON(w, http.StatusOK, `{"org":{"id":"org-2"},"members":[]}`)
	}))
	code, _, stderr = runCLI(t, app2, "", "accounts", "orgs", "members", "list", "org-2")
	if code != 0 {
		t.Fatalf("positional exit = %d stderr=%s", code, stderr)
	}
	if positionalPath != "/api/admin/orgs/org-2" {
		t.Fatalf("positional path = %s", positionalPath)
	}
}

func TestOrgsMembersCreate(t *testing.T) {
	var gotBody map[string]any
	var gotPath string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		gotPath = r.URL.Path
		gotBody = readJSONBody(t, r)
		writeJSON(w, http.StatusCreated, `{
			"account":{"id":"sub-2","username":"kid2","realm":"external","actorKind":"human","status":"active","createdAt":"2026-11-14T00:00:00Z","technical":{}},
			"member":{"accountId":"sub-2","role":"member","status":"active"},
			"initialPassword":"Sub-Pass-1",
			"generated":true
		}`)
	}))

	code, _, stderr := runCLI(t, app, "", "accounts", "orgs", "members", "create", "org-1",
		"--username", "kid2", "--role", "member", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if gotPath != "/api/admin/orgs/org-1/members" {
		t.Fatalf("path = %s", gotPath)
	}
	if gotBody["username"] != "kid2" || gotBody["role"] != "member" {
		t.Fatalf("body = %#v", gotBody)
	}
	if !strings.Contains(stderr, "Sub-Pass-1") {
		t.Fatalf("stderr = %s", stderr)
	}

	// Existing account join path.
	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "create", "org-1",
		"--account", "acct-9", "--role", "admin", "--yes")
	if code != 0 {
		t.Fatalf("existing account exit = %d stderr=%s", code, stderr)
	}
	if gotBody["accountId"] != "acct-9" || gotBody["role"] != "admin" {
		t.Fatalf("body = %#v", gotBody)
	}
}

func TestCapabilitiesCatalogGrouping(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/capabilities/catalog" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{
			"groups":[{"id":"account","name":"账号"},{"id":"apps","name":"应用"}],
			"items":[
				{"slug":"account:read","name":"查看账号","group":"account","risk":"read","description":"读"},
				{"slug":"skills:read","name":"查看技能库","group":"apps","risk":"read","description":"读"}
			]
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "capabilities", "catalog")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "account:read") || !strings.Contains(stdout, "账号") {
		t.Fatalf("table missing rows:\n%s", stdout)
	}

	code, filtered, stderr := runCLI(t, app, "", "capabilities", "catalog", "--group", "apps")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(filtered, "skills:read") || strings.Contains(filtered, "account:read") {
		t.Fatalf("group filter failed:\n%s", filtered)
	}
}

func TestOverviewRendersMetrics(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/overview" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{
			"account":{"id":"acct-1","username":"alice","role":"admin","roleLabel":"管理员","realm":"internal","actorKind":"human","status":"active","createdAt":"2026-01-01T00:00:00Z","technical":{}},
			"summary":{"capabilitiesCount":12,"domainsActive":2,"tokensActive":3,"tunnelsActive":1},
			"metrics":[{"key":"client-tunnels","label":"客户端隧道","value":2,"unit":"个","description":"生效中","href":"/tunnels?mode=tunnel"}],
			"recentActivity":[{"id":"1","type":"auth.login","typeLabel":"登录","severity":"info","severityLabel":"信息","summary":"alice 登录","actorName":"alice","occurredAt":"2026-11-14T00:00:00Z","relativeTime":"刚刚","technical":{}}],
			"technical":{"counts":{"capabilitiesCount":12,"domainsActive":2,"tokensActive":3,"tunnelsActive":1},"generatedAt":"2026-11-14T00:00:00Z"}
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "overview")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	for _, want := range []string{"alice", "隧道", "alice 登录"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}
}

func TestWebrtcIceKeepsCredentialOffStdout(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/webrtc/ice" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{
			"expiresAt":"2100-01-01T00:00:00Z","mode":"long","ttl":2308000000,
			"quota":{"bandwidthKbps":2000,"accountBandwidthKbps":20000,"availableKbps":18000,"activeCredentials":1},
			"iceServers":[
				{"urls":["stun:webrtc.fde2e.com:3479"]},
				{"urls":["turn:webrtc.fde2e.com:3479?transport=udp"],"username":"1700000000:acct","credential":"turn-secret-value"}
			]
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "webrtc", "ice")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if strings.Contains(stdout, "turn-secret-value") {
		t.Fatalf("stdout leaked the TURN credential:\n%s", stdout)
	}
	if !strings.Contains(stderr, "turn-secret-value") {
		t.Fatalf("stderr missing credential:\n%s", stderr)
	}
	if !strings.Contains(stdout, "stun:webrtc.fde2e.com:3479") {
		t.Fatalf("stdout missing ICE servers:\n%s", stdout)
	}
}

func TestWebrtcUsage(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/webrtc/usage" {
			t.Errorf("path = %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{"bandwidthKbps":2000,"accountBandwidthKbps":20000,"allocatedKbps":8000,"availableKbps":10000,"activeCredentials":1,"activeCredential":{"username":"1700000000:acct","createdAt":"2026-11-14T00:00:00Z","expiresAt":"2100-01-01T00:00:00Z"}}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "webrtc", "usage")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "2000 kbps") || !strings.Contains(stdout, "ACTIVE-CREDS") {
		t.Fatalf("stdout = %s", stdout)
	}
	if strings.Contains(stdout, "credential=") {
		t.Fatalf("usage must not print credentials")
	}
}

func TestWebrtcRevokeIdempotentMessage(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/webrtc/credentials/revoke" {
			t.Errorf("wire = %s %s", r.Method, r.URL.Path)
		}
		writeJSON(w, http.StatusOK, `{"ok":true,"revoked":0}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "webrtc", "revoke", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "revoked=0") {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestHealthDoesNotRequireCredential(t *testing.T) {
	server := newNotFoundServer(t)
	app := testApp(t, server)
	// No seeded credential: health must still work.
	code, _, stderr := runCLI(t, app, "", "health")
	if code == 0 {
		t.Fatalf("expected non-zero for a 404 health endpoint")
	}
	if strings.Contains(stderr, "未登录") {
		t.Fatalf("health must not require login: %s", stderr)
	}
}

func TestHealthReportsStatuses(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz", "/v1/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))

	code, stdout, stderr := runCLI(t, app, "", "health")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "/healthz") || !strings.Contains(stdout, "200") {
		t.Fatalf("stdout = %s", stdout)
	}
}
