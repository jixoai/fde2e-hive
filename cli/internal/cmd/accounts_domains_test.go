package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

// Tests for the hive-account-domains CLI slice (tasks 6.3/6.4): modular
// accounts tree, legacy command rejection, and accounts-origin login split.

func TestAccountsCommandTree(t *testing.T) {
	app, _ := apiTestApp(t, nil)
	root := app.newRootCommand()
	index := commandIndex(root)

	for _, want := range []string{
		"hive accounts list",
		"hive accounts show",
		"hive accounts create",
		"hive accounts reset-password",
		"hive accounts set-status",
		"hive accounts set-role",
		"hive accounts grants get",
		"hive accounts grants grant",
		"hive accounts grants revoke",
		"hive accounts grants set",
		"hive accounts templates list",
		"hive accounts templates show",
		"hive accounts templates create",
		"hive accounts templates update",
		"hive accounts templates delete",
		"hive accounts templates apply",
		"hive accounts templates batch-apply",
		"hive accounts apps list",
		"hive accounts apps show",
		"hive accounts apps set-status",
		"hive accounts apps beta-add",
		"hive accounts apps beta-remove",
		"hive accounts customers list",
		"hive accounts customers show",
		"hive accounts customers convert-lead",
		"hive accounts orgs list",
		"hive accounts orgs show",
		"hive accounts orgs create",
		"hive accounts orgs set-status",
		"hive accounts orgs members list",
		"hive accounts orgs members create",
		"hive accounts orgs members remove",
		"hive accounts orgs members role",
		"hive accounts orgs invitations list",
		"hive accounts orgs invitations create",
		"hive accounts orgs invitations revoke",
		"hive accounts orgs grants grant",
		"hive accounts orgs grants revoke",
		"hive accounts orgs grants apply-template",
	} {
		if _, ok := index[want]; !ok {
			t.Errorf("缺少命令 %q", want)
		}
	}
	for _, removed := range []string{
		"hive subaccounts",
		"hive subaccounts list",
		"hive subaccounts create",
		"hive accounts capabilities",
		"hive accounts grant",
		"hive accounts revoke-capability",
		"hive accounts set-capabilities",
		"hive employee",
		"hive customer",
	} {
		if _, ok := index[removed]; ok {
			t.Errorf("Alpha 零兼容命令仍存在：%q", removed)
		}
	}
	// Product app command families stay untouched.
	for _, kept := range []string{"hive dive profiles list", "hive chat config get", "hive token-api templates list"} {
		if _, ok := index[kept]; !ok {
			t.Errorf("产品应用命令被误删：%q", kept)
		}
	}
}

func TestLegacyCommandsRejectedWithHint(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("legacy commands must not reach the API")
		return http.StatusOK, `{}`
	})
	cases := []struct {
		args []string
		hint string
	}{
		{[]string{"accounts", "capabilities", "acct-1"}, "hive accounts grants get <id>"},
		{[]string{"accounts", "grant", "acct-1", "--capability", "tokens:read"}, "hive accounts grants grant"},
		{[]string{"accounts", "revoke-capability", "acct-1", "--capability", "tokens:read"}, "hive accounts grants revoke"},
		{[]string{"accounts", "set-capabilities", "acct-1", "--capability", "tokens:read"}, "hive accounts grants set"},
		{[]string{"subaccounts", "list"}, "hive accounts orgs members list"},
		{[]string{"subaccounts", "create", "--username", "kid"}, "hive accounts orgs members create"},
	}
	for _, tc := range cases {
		code, stdout, stderr := runCLI(t, app, "", tc.args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", tc.args, code, stderr)
		}
		if stdout != "" {
			t.Errorf("%v stdout must be empty, got %q", tc.args, stdout)
		}
		if !strings.Contains(stderr, "unknown command") && !strings.Contains(stderr, "unknown flag") {
			t.Errorf("%v stderr missing unknown command/flag:\n%s", tc.args, stderr)
		}
		if !strings.Contains(stderr, tc.hint) {
			t.Errorf("%v stderr missing hint %q:\n%s", tc.args, tc.hint, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("legacy commands made %d requests", log.count())
	}
}

func TestAccountsListRealmOrgQuery(t *testing.T) {
	var query url.Values
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/orgs/org-1":
			// Server has no admin orgId filter on the accounts list; CLI reads
			// the org detail and filters the current page locally.
			return http.StatusOK, `{"org":{"id":"org-1","name":"Acme"},"members":[
{"accountId":"acct-1","role":"member","status":"active"}],"invitations":[],"grants":[],"authorizations":[]}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/accounts":
			query = call.Query
			return http.StatusOK, `{"total":2,"page":1,"pageSize":20,"items":[
{"id":"acct-1","username":"cust","displayName":"Cust","realm":"external","actorKind":"human","role":"user","status":"active","createdAt":"2026-01-01T00:00:00Z"},
{"id":"acct-2","username":"other","displayName":"Other","realm":"external","actorKind":"human","role":"user","status":"active","createdAt":"2026-01-01T00:00:00Z"}]}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "list",
		"--realm", "external", "--org", "org-1", "--actor-kind", "human", "--role", "user", "--status", "active")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for key, want := range map[string]string{
		"realm": "external", "actorKind": "human",
		"role": "user", "status": "active", "page": "1", "pageSize": "20",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("query %s = %q, want %q (all=%v)", key, got, want, query)
		}
	}
	if query.Get("orgId") != "" {
		t.Errorf("orgId must not be sent (server ignores unknown query params): %v", query)
	}
	if calls := log.snapshot(); len(calls) != 2 || calls[0].Path != "/api/admin/accounts" || calls[1].Path != "/api/admin/orgs/org-1" {
		t.Fatalf("calls = %d (%s, %s)", len(calls), calls[0].Path, calls[len(calls)-1].Path)
	}
	mustContain(t, stdout, "external", "realm column")
	mustContain(t, stdout, "human", "actor column")
	mustContain(t, stdout, "Cust", "in-org account")
	mustNotContain(t, stdout, "Other", "non-member account")

	for _, args := range [][]string{
		{"accounts", "list", "--realm", "people"},
		{"accounts", "list", "--actor-kind", "robot"},
		{"accounts", "list", "--role", "root"},
		{"accounts", "list", "--status", "deleted"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsShowAndSetRole(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		if index == 0 {
			if call.Method != http.MethodGet || call.Path != "/api/admin/accounts/acct-1" {
				t.Errorf("show call = %s %s", call.Method, call.Path)
			}
			return http.StatusOK, `{"account":{"id":"acct-1","username":"alice","displayName":"Alice",
"realm":"internal","realmLabel":"内部员工","actorKind":"human","actorKindLabel":"人类",
"role":"user","status":"active","mustChangePassword":false,"contactEmail":"a@example.com","createdAt":"2026-01-01T00:00:00Z",
"orgs":[{"orgId":"org-1","name":"Acme","role":"admin"}]}}`
		}
		if call.Method != http.MethodPatch || call.Path != "/api/admin/accounts/acct-1/role" {
			t.Errorf("set-role call = %s %s", call.Method, call.Path)
		}
		return http.StatusOK, `{"account":{"id":"acct-1","username":"alice","role":"admin","status":"active"}}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "show", "acct-1")
	if code != 0 {
		t.Fatalf("show exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"alice", "内部员工", "人类", "Acme（admin）", "a@example.com"} {
		mustContain(t, stdout, want, "account show")
	}

	code, _, stderr = runCLI(t, app, "", "accounts", "set-role", "acct-1", "--role", "admin")
	if code != 2 {
		t.Fatalf("set-role without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 1 {
		t.Fatalf("refusal must not call the API (calls=%d)", log.count())
	}
	mustContain(t, stderr, "--yes", "set-role refusal")

	code, _, stderr = runCLI(t, app, "", "accounts", "set-role", "acct-1", "--role", "admin", "--yes")
	if code != 0 {
		t.Fatalf("set-role exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	body := decodeCallBody(t, calls[1].Body)
	if body["role"] != "admin" {
		t.Fatalf("set-role body = %#v", body)
	}
	code, _, _ = runCLI(t, app, "", "accounts", "set-role", "acct-1", "--role", "root", "--yes")
	if code != 2 {
		t.Fatalf("invalid role exit = %d, want 2", code)
	}
}

func TestAccountsTemplatesApplyPreviewAndConfirm(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		if call.Method != http.MethodPost || (call.Path != "/api/admin/permission-templates/tpl-1/apply" &&
			call.Path != "/api/admin/permission-templates/tpl-1/batch-apply") {
			t.Errorf("apply call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		bodies = append(bodies, body)
		if body["dryRun"] == true {
			return http.StatusOK, `{"templateId":"tpl-1","mode":"replace","preview":true,"applied":0,"results":[{"targetType":"org","targetId":"org-1","added":["chat.basic"],"removed":[],"unchanged":[],"skipped":["mail.basic"],"previewHash":"hash-1"}]}`
		}
		return http.StatusOK, `{"templateId":"tpl-1","mode":"append","preview":false,"applied":1,"results":[{"targetType":"org","targetId":"org-1","added":["chat.basic"],"removed":[],"unchanged":[],"skipped":["mail.basic"],"applied":true}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "templates", "apply", "tpl-1",
		"--org", "org-1", "--mode", "replace", "--preview")
	if code != 0 {
		t.Fatalf("preview exit = %d\nstderr=%s", code, stderr)
	}
	if len(bodies) != 1 || bodies[0]["dryRun"] != true || bodies[0]["orgId"] != "org-1" || bodies[0]["mode"] != "replace" {
		t.Fatalf("preview body = %#v", bodies)
	}
	mustContain(t, stdout, "previewHash: hash-1", "preview hash")
	mustContain(t, stdout, "chat.basic", "preview diff")
	mustContain(t, stdout, "mail.basic", "preview skipped")

	code, _, stderr = runCLI(t, app, "", "accounts", "templates", "apply", "tpl-1",
		"--org", "org-1", "--mode", "append", "--yes")
	if code != 0 {
		t.Fatalf("apply exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3 (preview + dryRun + confirmed)", len(calls))
	}
	if bodies[1]["dryRun"] != true || bodies[1]["mode"] != "append" {
		t.Fatalf("dryRun body = %#v", bodies[1])
	}
	if bodies[2]["confirmed"] != true || bodies[2]["previewHash"] != "hash-1" || bodies[2]["dryRun"] != nil {
		t.Fatalf("confirmed body = %#v", bodies[2])
	}
	_ = stderr

	// batch-apply sends accountIds and rejects missing accounts
	code, _, _ = runCLI(t, app, "", "accounts", "templates", "batch-apply", "tpl-1", "--yes")
	if code != 2 {
		t.Fatalf("batch-apply without --account exit = %d, want 2", code)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "templates", "batch-apply", "tpl-1",
		"--account", "acct-1", "--account", "acct-2", "--yes")
	if code != 0 {
		t.Fatalf("batch-apply exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	if calls[len(calls)-1].Path != "/api/admin/permission-templates/tpl-1/batch-apply" {
		t.Fatalf("batch-apply path = %s", calls[len(calls)-1].Path)
	}
	if calls[len(calls)-2].Path != "/api/admin/permission-templates/tpl-1/batch-apply" {
		t.Fatalf("batch-apply dryRun path = %s", calls[len(calls)-2].Path)
	}
	lastConfirmed := decodeCallBody(t, calls[len(calls)-1].Body)
	ids, _ := lastConfirmed["accountIds"].([]any)
	if len(ids) != 2 || ids[0] != "acct-1" || ids[1] != "acct-2" {
		t.Fatalf("batch accountIds = %#v", lastConfirmed)
	}
}

func TestAccountsTemplatesCRUDAndDeleteGate(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/permission-templates":
			return http.StatusOK, `{"items":[
{"id":"tpl-1","name":"客户默认","description":"","scope":"external","builtin":true,"slugs":["chat.basic"],"updatedAt":"2026-01-01T00:00:00Z"},
{"id":"tpl-2","name":"内部员工默认","description":"","scope":"internal","builtin":true,"slugs":["mail.basic","chat.basic"],"updatedAt":"2026-01-01T00:00:00Z"}]}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/permission-templates":
			return http.StatusCreated, `{"template":{"id":"tpl-3","name":"自定义","description":"","scope":"both","builtin":false,"slugs":["chat.basic"]}}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/permission-templates/tpl-3":
			return http.StatusOK, `{"template":{"id":"tpl-3","name":"自定义","description":"旧说明","scope":"both","builtin":false,"slugs":["chat.basic","audit:read"]}}`
		case call.Method == http.MethodPut && call.Path == "/api/admin/permission-templates/tpl-3":
			return http.StatusOK, `{"template":{"id":"tpl-3","name":"自定义2","description":"旧说明","scope":"both","builtin":false,"slugs":["chat.basic","audit:read"]}}`
		case call.Method == http.MethodDelete && call.Path == "/api/admin/permission-templates/tpl-1":
			return http.StatusConflict, `{"code":"E_CONFLICT","message":"种子模板不可删除","hint":"只能删除自定义模板"}`
		case call.Method == http.MethodDelete && call.Path == "/api/admin/permission-templates/tpl-3":
			return http.StatusOK, `{"ok":true}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "templates", "list", "--scope", "external")
	if code != 0 {
		t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "客户默认", "templates list")
	if calls := log.snapshot(); calls[0].Path != "/api/admin/permission-templates" || len(calls[0].Query) != 0 {
		t.Fatalf("list call = %s query=%v", calls[0].Path, calls[0].Query)
	}
	if strings.Contains(stdout, "内部员工默认") {
		t.Fatalf("scope filter must drop internal templates:\n%s", stdout)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "templates", "create",
		"--name", "自定义", "--scope", "both", "--slug", "chat.basic", "--yes")
	if code != 0 {
		t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "tpl-3", "template create")

	code, _, stderr = runCLI(t, app, "", "accounts", "templates", "update", "tpl-3",
		"--name", "自定义2", "--yes")
	if code != 0 {
		t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[len(calls)-2].Method != http.MethodGet || calls[len(calls)-2].Path != "/api/admin/permission-templates/tpl-3" {
		t.Fatalf("update must GET current template first: %#v", calls[len(calls)-2])
	}
	if calls[len(calls)-1].Method != http.MethodPut || calls[len(calls)-1].Path != "/api/admin/permission-templates/tpl-3" {
		t.Fatalf("update call = %s %s", calls[len(calls)-1].Method, calls[len(calls)-1].Path)
	}
	updateBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if updateBody["name"] != "自定义2" || updateBody["scope"] != "both" || updateBody["description"] != "旧说明" {
		t.Fatalf("update body must carry full template with overrides: %#v", updateBody)
	}
	if slugs, _ := updateBody["slugs"].([]any); len(slugs) != 2 || slugs[0] != "chat.basic" {
		t.Fatalf("update slugs = %#v", updateBody["slugs"])
	}

	code, _, _ = runCLI(t, app, "", "accounts", "templates", "delete", "tpl-1", "--yes")
	if code != 1 {
		t.Fatalf("seed template delete exit = %d, want 1 (409 passthrough)", code)
	}
	code, stdout, stderr = runCLI(t, app, "", "accounts", "templates", "delete", "tpl-3", "--yes")
	if code != 0 {
		t.Fatalf("delete exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "已删除", "delete output")

	// create validation
	for _, args := range [][]string{
		{"accounts", "templates", "create", "--scope", "both", "--slug", "chat.basic", "--yes"},
		{"accounts", "templates", "create", "--name", "x", "--scope", "both", "--yes"},
		{"accounts", "templates", "create", "--name", "x", "--scope", "public", "--slug", "chat.basic", "--yes"},
		{"accounts", "templates", "update", "tpl-3", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsAppsCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/apps":
			return http.StatusOK, `{"items":[
{"key":"chat","name":"Chat","description":"聊天","category":"product","entryRoute":"/apps/chat","state":"public_on","visibleRealms":["internal","external"],"defaultTemplateId":"tpl-1","allowedCapabilities":["chat.basic"]},
{"key":"dive","name":"Dive","description":"远程配置","category":"product","entryRoute":"/apps/dive","state":"beta","visibleRealms":["external"],"defaultTemplateId":"tpl-2","allowedCapabilities":["dive:read","dive:write"],"betaSubjectCount":1,"authorizationCount":2}]}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/apps/dive":
			return http.StatusOK, `{"app":{"key":"dive","name":"Dive","description":"远程配置","category":"product","entryRoute":"/apps/dive","state":"beta","visibleRealms":["external"],"defaultTemplateId":"tpl-2","allowedCapabilities":["dive:read","dive:write"],"betaSubjectCount":1,"authorizationCount":2,"updatedAt":"2026-01-01T00:00:00Z"}}`
		case call.Method == http.MethodPatch && call.Path == "/api/admin/apps/dive":
			body := decodeCallBody(t, call.Body)
			if body["state"] != "public_on" {
				t.Errorf("set-status body = %#v", body)
			}
			return http.StatusOK, `{"app":{"key":"dive","name":"Dive","state":"public_on","visibleRealms":["external"]}}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/apps/dive/beta-subjects":
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodDelete && call.Path == "/api/admin/apps/dive/beta-subjects/org/org-1":
			return http.StatusOK, `{"ok":true}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "apps", "list", "--state", "beta", "--realm", "external")
	if code != 0 {
		t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "dive", "apps list")
	if strings.Contains(stdout, "chat") {
		t.Fatalf("state filter must drop chat:\n%s", stdout)
	}
	if calls := log.snapshot(); calls[0].Path != "/api/admin/apps" || len(calls[0].Query) != 0 {
		t.Fatalf("list call = %s query=%v (server takes no query params)", calls[0].Path, calls[0].Query)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "apps", "show", "dive")
	if code != 0 {
		t.Fatalf("show exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "/apps/dive", "app entry route")
	mustContain(t, stdout, "external", "app visible realms")
	mustContain(t, stdout, "dive:read", "app allowed capabilities")

	code, _, stderr = runCLI(t, app, "", "accounts", "apps", "set-status", "dive", "--state", "public_on", "--yes")
	if code != 0 {
		t.Fatalf("set-status exit = %d\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "apps", "beta-add", "dive", "--org", "org-1", "--yes")
	if code != 0 {
		t.Fatalf("beta-add exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	betaBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if betaBody["subjectType"] != "org" || betaBody["subjectId"] != "org-1" {
		t.Fatalf("beta body = %#v", betaBody)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "apps", "beta-remove", "dive", "--org", "org-1", "--yes")
	if code != 0 {
		t.Fatalf("beta-remove exit = %d\nstderr=%s", code, stderr)
	}
	for _, args := range [][]string{
		{"accounts", "apps", "beta-add", "dive", "--yes"},
		{"accounts", "apps", "beta-add", "dive", "--account", "a", "--org", "o", "--yes"},
		{"accounts", "apps", "set-status", "dive", "--state", "open", "--yes"},
		{"accounts", "apps", "list", "--state", "weird"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsCustomersCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/customers":
			return http.StatusOK, `{"total":1,"page":1,"pageSize":20,"items":[{
"id":"cust-1","username":"cust","displayName":"Cust","banned":false,"kind":"enterprise","orgCount":1,
"createdAt":"2026-01-01T00:00:00Z","realm":"external","actorKind":"human"}]}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/customers/cust-1":
			return http.StatusOK, `{"customer":{"id":"cust-1","username":"cust","displayName":"Cust","banned":false,"kind":"enterprise","orgCount":1,
"createdAt":"2026-01-01T00:00:00Z","realm":"external","actorKind":"human"},
"orgs":[{"id":"org-1","name":"Acme","status":"active","role":"owner","memberStatus":"active","isOwner":true}],
"directCapabilities":["chat.basic"],"effectiveCapabilities":["chat.basic","mail.basic"],
"appAuthorizations":[{"id":"auth-1","appKey":"chat","subjectType":"account","status":"active"}],
"contactPhone":null,"contactEmail":"c***@example.com","contactName":"Cust Name"}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/customers/convert-lead":
			return http.StatusOK, `{"submissionId":"lead-1","accountId":"cust-2","created":true,"alreadyLinked":false,"createdVia":"created","initialPassword":"Lead-Pass-1"}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/customers/cust-2":
			return http.StatusOK, `{"customer":{"id":"cust-2","username":"lead-user","displayName":"Lead","banned":false,"kind":"personal","orgCount":0,"createdAt":"2026-01-01T00:00:00Z","realm":"external","actorKind":"human"},"orgs":[],"directCapabilities":[],"effectiveCapabilities":[],"appAuthorizations":[],"contactPhone":null,"contactEmail":null,"contactName":null}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/customers/cust-2/template":
			body := decodeCallBody(t, call.Body)
			if body["dryRun"] == true {
				return http.StatusOK, `{"templateId":"tpl-1","mode":"replace","preview":true,"applied":0,"results":[{"targetType":"account","targetId":"cust-2","added":["chat.basic"],"removed":[],"unchanged":[],"previewHash":"cust-hash"}]}`
			}
			return http.StatusOK, `{"templateId":"tpl-1","mode":"replace","preview":false,"applied":1,"results":[{"targetType":"account","targetId":"cust-2","added":["chat.basic"],"removed":[],"unchanged":[],"applied":true}]}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})
	code, stdout, stderr := runCLI(t, app, "", "accounts", "customers", "list", "--status", "active", "--search", "cust")
	if code != 0 {
		t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "Cust", "customer display")
	mustContain(t, stdout, "企业", "customer kind label")
	calls := log.snapshot()
	if calls[0].Path != "/api/admin/customers" || calls[0].Query.Get("status") != "active" || calls[0].Query.Get("search") != "cust" {
		t.Fatalf("list path=%s query=%v", calls[0].Path, calls[0].Query)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "customers", "show", "cust-1")
	if code != 0 {
		t.Fatalf("show exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"Acme（owner）", "chat.basic", "mail.basic", "chat（active）", "c***@example.com", "Cust Name"} {
		mustContain(t, stdout, want, "customer show")
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "customers", "convert-lead",
		"--lead", "lead-1", "--username", "lead-user", "--password", "Lead-Pass-1", "--yes")
	if code != 0 {
		t.Fatalf("convert-lead exit = %d\nstderr=%s", code, stderr)
	}
	if strings.Contains(stdout, "Lead-Pass-1") {
		t.Fatalf("stdout leaked one-time password:\n%s", stdout)
	}
	mustContain(t, stderr, "Lead-Pass-1", "convert-lead password")
	mustContain(t, stdout, "cust-2", "convert-lead account id")
	calls = log.snapshot()
	body := decodeCallBody(t, calls[len(calls)-1].Body)
	if body["submissionId"] != "lead-1" || body["username"] != "lead-user" || body["password"] != "Lead-Pass-1" {
		t.Fatalf("convert-lead body = %#v", body)
	}
	if _, legacy := body["leadId"]; legacy {
		t.Fatalf("convert-lead must use submissionId (server field): %#v", body)
	}

	// link an existing customer instead of creating one
	code, _, stderr = runCLI(t, app, "", "accounts", "customers", "convert-lead",
		"--lead", "lead-1", "--linked-account", "cust-1", "--yes")
	if code != 0 {
		t.Fatalf("convert-lead linked exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	linkedBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if linkedBody["linkedAccountId"] != "cust-1" || linkedBody["submissionId"] != "lead-1" {
		t.Fatalf("linked convert-lead body = %#v", linkedBody)
	}

	// customer template apply: preview then confirmed
	code, stdout, stderr = runCLI(t, app, "", "accounts", "customers", "apply-template", "cust-2",
		"--template", "tpl-1", "--preview")
	if code != 0 {
		t.Fatalf("customers apply-template preview exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "cust-hash", "customer preview hash")
	code, _, stderr = runCLI(t, app, "", "accounts", "customers", "apply-template", "cust-2",
		"--template", "tpl-1", "--mode", "append", "--yes")
	if code != 0 {
		t.Fatalf("customers apply-template exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	last := decodeCallBody(t, calls[len(calls)-1].Body)
	if last["confirmed"] != true || last["templateId"] != "tpl-1" || last["mode"] != "append" {
		t.Fatalf("customer confirm body = %#v", last)
	}

	for _, args := range [][]string{
		{"accounts", "customers", "convert-lead", "--username", "u", "--yes"},
		{"accounts", "customers", "convert-lead", "--lead", "l", "--yes"},
		{"accounts", "customers", "convert-lead", "--lead", "l", "--username", "u", "--linked-account", "c", "--yes"},
		{"accounts", "customers", "apply-template", "cust-2", "--yes"},
		{"accounts", "customers", "apply-template", "cust-2", "--template", "tpl-1", "--mode", "magic", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsOrgsCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/orgs":
			return http.StatusOK, `{"total":1,"page":1,"pageSize":20,"items":[
{"id":"org-1","name":"Acme","slug":"acme","status":"active","ownerAccountId":"acct-1","ownerUsername":"owner","ownerDisplayName":"Owner","seatLimit":5,"seatsUsed":2,"memberCount":2,"appCount":1,"createdAt":"2026-01-01T00:00:00Z"}]}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/orgs/org-1":
			return http.StatusOK, `{"org":{"id":"org-1","name":"Acme","slug":"acme","status":"active","ownerAccountId":"acct-1","ownerUsername":"owner","ownerDisplayName":"Owner","seatLimit":5,"seatsUsed":2,"memberCount":2,"appCount":1,"createdAt":"2026-01-01T00:00:00Z"},
"members":[{"accountId":"acct-2","username":"member","displayName":"Member","role":"member","status":"active","joinedAt":"2026-01-01T00:00:00Z"}],
"invitations":[],"grants":[],"authorizations":[]}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs":
			return http.StatusOK, `{"id":"org-2","name":"New Org","slug":"new-org","status":"active","ownerAccountId":"acct-9","ownerUsername":"owner9","seatLimit":3,"seatsUsed":1,"createdAt":"2026-01-01T00:00:00Z"}`
		case call.Method == http.MethodPatch && call.Path == "/api/admin/orgs/org-1":
			body := decodeCallBody(t, call.Body)
			if body["status"] != "suspended" || body["reason"] != "abuse" {
				t.Errorf("set-status body = %#v", body)
			}
			return http.StatusOK, `{"id":"org-1","name":"Acme","slug":"acme","status":"suspended","ownerAccountId":"acct-1","ownerUsername":"owner","seatLimit":5,"seatsUsed":0,"createdAt":"2026-01-01T00:00:00Z"}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs/org-1/members":
			body := decodeCallBody(t, call.Body)
			if body["username"] == "kid2" {
				return http.StatusOK, `{"ok":true,"account":{"id":"acct-3","username":"kid2","realm":"external","actorKind":"human","status":"active","mustChangePassword":true,"createdAt":"2026-01-01T00:00:00Z"},
"member":{"accountId":"acct-3","username":"kid2","displayName":"kid2","role":"member","status":"active","joinedAt":"2026-01-01T00:00:00Z"},
"initialPassword":"Sub-Pass-1","generated":true}`
			}
			return http.StatusOK, `{"ok":true,"member":{"accountId":"acct-9","username":"old","displayName":"Old","role":"admin","status":"active","joinedAt":"2026-01-01T00:00:00Z"}}`
		case call.Method == http.MethodDelete && call.Path == "/api/admin/orgs/org-1/members/acct-2":
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodPatch && call.Path == "/api/admin/orgs/org-1/members/acct-2/role":
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/orgs/org-1/invitations":
			return http.StatusOK, `{"items":[
{"id":"inv-1","target":"member@example.com","role":"member","status":"active","expiresAt":"2027-01-01T00:00:00Z","createdAt":"2026-01-01T00:00:00Z"}]}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs/org-1/invitations":
			return http.StatusOK, `{"invitation":{"id":"inv-2","target":null,"role":"admin","status":"active","expiresAt":"2027-01-01T00:00:00Z","createdAt":"2026-01-01T00:00:00Z"},"code":"PLAIN-INVITE-CODE"}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs/org-1/invitations/inv-2/revoke":
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodGet && call.Path == "/api/admin/orgs/org-1/grants":
			return http.StatusOK, `{"items":[{"slug":"chat.basic","name":"Chat 基础","source":"manual","templateId":null,"appKey":null,"grantedAt":"2026-01-01T00:00:00Z"}]}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs/org-1/grants":
			body := decodeCallBody(t, call.Body)
			if body["slug"] != "chat.basic" {
				t.Errorf("org grant body = %#v (server expects slug)", body)
			}
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodDelete && call.Path == "/api/admin/orgs/org-1/grants/chat.basic":
			return http.StatusOK, `{"ok":true}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/orgs/org-1/grants/apply-template":
			body := decodeCallBody(t, call.Body)
			if body["dryRun"] == true {
				return http.StatusOK, `{"templateId":"tpl-2","mode":"append","preview":true,"applied":0,"results":[{"targetType":"org","targetId":"org-1","added":["chat.basic"],"removed":[],"unchanged":[],"skipped":["mail.basic"],"previewHash":"org-hash"}]}`
			}
			return http.StatusOK, `{"templateId":"tpl-2","mode":"append","preview":false,"applied":1,"results":[{"targetType":"org","targetId":"org-1","added":["chat.basic"],"removed":[],"unchanged":[],"skipped":["mail.basic"],"applied":true}]}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})

	code, stdout, stderr := runCLI(t, app, "", "accounts", "orgs", "list", "--status", "active")
	if code != 0 {
		t.Fatalf("orgs list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "Acme", "orgs list")
	if calls := log.snapshot(); calls[0].Query.Get("status") != "active" || calls[0].Query.Get("page") != "1" {
		t.Fatalf("query = %v", calls[0].Query)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "show", "org-1")
	if code != 0 {
		t.Fatalf("orgs show exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "acme", "orgs show slug")

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "create",
		"--name", "New Org", "--owner", "acct-9", "--seat-limit", "3", "--yes")
	if code != 0 {
		t.Fatalf("orgs create exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	createBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if createBody["name"] != "New Org" || createBody["ownerAccountId"] != "acct-9" || createBody["seatLimit"] != float64(3) {
		t.Fatalf("create body = %#v", createBody)
	}

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "set-status", "org-1", "--status", "suspended", "--reason", "abuse", "--yes")
	if code != 0 {
		t.Fatalf("orgs set-status exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	if calls[len(calls)-1].Method != http.MethodPatch || calls[len(calls)-1].Path != "/api/admin/orgs/org-1" {
		t.Fatalf("set-status call = %s %s", calls[len(calls)-1].Method, calls[len(calls)-1].Path)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "list", "--org", "org-1")
	if code != 0 {
		t.Fatalf("members list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "member", "members list")
	mustContain(t, stderr, "total=1", "members total")
	if calls := log.snapshot(); calls[len(calls)-1].Path != "/api/admin/orgs/org-1" {
		t.Fatalf("members list must read org detail: %s", calls[len(calls)-1].Path)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "create", "org-1",
		"--username", "kid2", "--display-name", "Kid Two", "--role", "member", "--yes")
	if code != 0 {
		t.Fatalf("members create exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	createMemberBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if createMemberBody["username"] != "kid2" || createMemberBody["displayName"] != "Kid Two" || createMemberBody["role"] != "member" {
		t.Fatalf("member create body = %#v", createMemberBody)
	}
	mustContain(t, stderr, "Sub-Pass-1", "member initial password")
	mustContain(t, stdout, "acct-3", "member account id")

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "create", "org-1",
		"--account", "acct-9", "--role", "admin", "--yes")
	if code != 0 {
		t.Fatalf("existing member create exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	existingBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if existingBody["accountId"] != "acct-9" || existingBody["role"] != "admin" {
		t.Fatalf("existing member body = %#v", existingBody)
	}
	if _, ok := existingBody["username"]; ok {
		t.Fatalf("existing account join must not send username: %#v", existingBody)
	}

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "remove", "org-1", "acct-2", "--yes")
	if code != 0 {
		t.Fatalf("members remove exit = %d\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "members", "role", "org-1", "acct-2", "--role", "admin", "--yes")
	if code != 0 {
		t.Fatalf("members role exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	roleBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if roleBody["role"] != "admin" {
		t.Fatalf("role body = %#v", roleBody)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "invitations", "list", "org-1")
	if code != 0 {
		t.Fatalf("invitations list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "member@example.com", "invitation target")
	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "invitations", "create", "org-1",
		"--role", "admin", "--template", "tpl-1", "--ttl", "7d", "--max-uses", "2", "--yes")
	if code != 0 {
		t.Fatalf("invitations create exit = %d\nstderr=%s", code, stderr)
	}
	if strings.Contains(stdout, "PLAIN-INVITE-CODE") {
		t.Fatalf("stdout leaked one-time code:\n%s", stdout)
	}
	mustContain(t, stderr, "PLAIN-INVITE-CODE", "invite code")
	calls = log.snapshot()
	inviteBody := decodeCallBody(t, calls[len(calls)-1].Body)
	if inviteBody["role"] != "admin" || inviteBody["templateId"] != "tpl-1" || inviteBody["maxUses"] != float64(2) {
		t.Fatalf("invite body = %#v", inviteBody)
	}
	if _, ok := inviteBody["expiresAt"]; !ok {
		t.Fatalf("invite body missing expiresAt: %#v", inviteBody)
	}

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "invitations", "revoke", "org-1", "inv-2", "--yes")
	if code != 0 {
		t.Fatalf("invitations revoke exit = %d\nstderr=%s", code, stderr)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "grants", "list", "org-1")
	if code != 0 {
		t.Fatalf("orgs grants list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "chat.basic", "orgs grants list")

	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "grants", "grant", "org-1",
		"--capability", "chat.basic", "--expires-at", "30d", "--yes")
	if code != 0 {
		t.Fatalf("orgs grants grant exit = %d\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "grants", "revoke", "org-1", "--capability", "chat.basic", "--yes")
	if code != 0 {
		t.Fatalf("orgs grants revoke exit = %d\nstderr=%s", code, stderr)
	}

	code, stdout, stderr = runCLI(t, app, "", "accounts", "orgs", "grants", "apply-template", "org-1",
		"--template", "tpl-2", "--preview")
	if code != 0 {
		t.Fatalf("apply-template preview exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "org-hash", "org preview hash")
	mustContain(t, stdout, "mail.basic", "org skipped")
	code, _, stderr = runCLI(t, app, "", "accounts", "orgs", "grants", "apply-template", "org-1",
		"--template", "tpl-2", "--mode", "append", "--yes")
	if code != 0 {
		t.Fatalf("apply-template exit = %d\nstderr=%s", code, stderr)
	}
	calls = log.snapshot()
	last := decodeCallBody(t, calls[len(calls)-1].Body)
	if last["confirmed"] != true || last["templateId"] != "tpl-2" || last["mode"] != "append" {
		t.Fatalf("org confirmed body = %#v", last)
	}

	// validation
	for _, args := range [][]string{
		{"accounts", "orgs", "create", "--name", "x", "--yes"},
		{"accounts", "orgs", "create", "--name", "x", "--owner", "a", "--seat-limit", "0", "--yes"},
		{"accounts", "orgs", "set-status", "org-1", "--status", "closed", "--yes"},
		{"accounts", "orgs", "members", "list"},
		{"accounts", "orgs", "members", "list", "org-1", "--org", "org-2"},
		{"accounts", "orgs", "members", "role", "org-1", "a", "--role", "root", "--yes"},
		{"accounts", "orgs", "invitations", "create", "org-1", "--max-uses", "101", "--yes"},
		{"accounts", "orgs", "invitations", "create", "org-1", "--role", "owner", "--yes"},
		{"accounts", "orgs", "grants", "grant", "org-1", "--yes"},
		{"accounts", "orgs", "grants", "apply-template", "org-1", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsOrgRequestsCommands(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == "/api/admin/org-creation-requests":
			return http.StatusOK, `{"total":1,"page":1,"pageSize":20,"items":[
{"id":"req-1","requesterAccountId":"acct-1","requesterName":"Alice","requesterUsername":"alice","requesterEmail":"alice@example.com",
"name":"Acme","note":"need org","status":"pending","rejectReason":null,"reviewedBy":null,"reviewedAt":null,"orgId":null,"createdAt":"2026-01-01T00:00:00Z"}]}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/org-creation-requests/req-1/approve":
			body := decodeCallBody(t, call.Body)
			if body["seatLimit"] != float64(8) {
				t.Errorf("approve body = %#v", body)
			}
			return http.StatusOK, `{"id":"org-9","name":"Acme","slug":"acme","role":"owner","status":"active","seatLimit":8,"seatsUsed":1}`
		case call.Method == http.MethodPost && call.Path == "/api/admin/org-creation-requests/req-1/reject":
			body := decodeCallBody(t, call.Body)
			if body["reason"] != "信息不完整" {
				t.Errorf("reject body = %#v", body)
			}
			return http.StatusOK, `{"request":{"id":"req-1","name":"Acme","note":"need org","status":"rejected","rejectReason":"信息不完整","orgId":null,"reviewedBy":"acct-admin","reviewedAt":"2026-01-01T00:00:00Z","createdAt":"2026-01-01T00:00:00Z"}}`
		}
		t.Errorf("unexpected call %s %s", call.Method, call.Path)
		return http.StatusNotFound, `{}`
	})

	code, stdout, stderr := runCLI(t, app, "", "accounts", "org-requests", "list",
		"--status", "pending", "--search", "Acme", "--page", "2", "--page-size", "10")
	if code != 0 {
		t.Fatalf("org-requests list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "req-1", "request id")
	mustContain(t, stdout, "alice", "requester")
	mustContain(t, stdout, "pending", "request status")
	calls := log.snapshot()
	query := calls[0].Query
	if query.Get("status") != "pending" || query.Get("search") != "Acme" || query.Get("page") != "2" || query.Get("pageSize") != "10" {
		t.Fatalf("org-requests query = %v", query)
	}

	// approve is destructive-gated
	code, _, stderr = runCLI(t, app, "", "accounts", "org-requests", "approve", "req-1", "--seat-limit", "8")
	if code != 2 {
		t.Fatalf("approve without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 1 {
		t.Fatalf("refusal must not call API: calls=%d", log.count())
	}
	code, stdout, stderr = runCLI(t, app, "", "accounts", "org-requests", "approve", "req-1", "--seat-limit", "8", "--yes")
	if code != 0 {
		t.Fatalf("approve exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "org-9", "approved org id")

	// reject requires --reason and --yes
	code, _, _ = runCLI(t, app, "", "accounts", "org-requests", "reject", "req-1", "--yes")
	if code != 2 {
		t.Fatalf("reject without --reason exit = %d, want 2", code)
	}
	code, _, stderr = runCLI(t, app, "", "accounts", "org-requests", "reject", "req-1", "--reason", "信息不完整")
	if code != 2 {
		t.Fatalf("reject without --yes exit = %d, want 2\nstderr=%s", code, stderr)
	}
	code, stdout, stderr = runCLI(t, app, "", "accounts", "org-requests", "reject", "req-1", "--reason", "信息不完整", "--yes")
	if code != 0 {
		t.Fatalf("reject exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "rejected", "rejected status")
	mustContain(t, stdout, "信息不完整", "reject reason")

	for _, args := range [][]string{
		{"accounts", "org-requests", "list", "--status", "bogus"},
		{"accounts", "org-requests", "approve", "req-1", "--seat-limit", "0", "--yes"},
		{"accounts", "org-requests", "approve", "req-1", "--seat-limit", "101", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestAccountsGroupRejectsUnknownSubcommand(t *testing.T) {
	app, _ := apiTestApp(t, nil)
	for _, args := range [][]string{
		{"accounts", "grants", "bogus"},
		{"accounts", "templates", "bogus"},
		{"accounts", "orgs", "bogus"},
		{"accounts", "orgs", "members", "bogus"},
		{"accounts", "apps", "bogus"},
		{"accounts", "customers", "bogus"},
		{"accounts", "org-requests", "bogus"},
		{"accounts", "orgs", "requests", "list"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
		if !strings.Contains(stderr, "unknown command") {
			t.Errorf("%v stderr = %s", args, stderr)
		}
	}
}

func TestLoginSplitsAccountsAndHiveOrigins(t *testing.T) {
	var mu sync.Mutex
	var accountsCalls, hiveCalls []string

	accountsMux := http.NewServeMux()
	accountsMux.HandleFunc("/api/cli/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("exchange method = %s", r.Method)
		}
		mu.Lock()
		accountsCalls = append(accountsCalls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode exchange body: %v", err)
		}
		if body["code"] != testCode || len(body["codeVerifier"]) != 43 {
			t.Errorf("exchange body = %#v", body)
		}
		writeJSON(w, http.StatusOK, `{"token":"`+testIssuedCredential+`","tokenId":"tok-1","name":"cli","scopes":["account:read"],"expiresAt":"2030-01-01T00:00:00Z"}`)
	})
	accountsMux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("hive /api/auth/me must not be called on the accounts origin")
		http.NotFound(w, r)
	})
	accountsServer := httptest.NewServer(accountsMux)
	defer accountsServer.Close()

	hiveMux := http.NewServeMux()
	hiveMux.HandleFunc("/api/cli/token", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("cli token exchange must not hit the hive origin")
		http.NotFound(w, r)
	})
	hiveMux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testIssuedCredential {
			t.Errorf("me Authorization = %q", got)
			hiveError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "请先登录", "", "")
			return
		}
		mu.Lock()
		hiveCalls = append(hiveCalls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "internal"))
	})
	hiveMux.HandleFunc("/api/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testIssuedCredential {
			t.Errorf("business call Authorization = %q", got)
			hiveError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "请先登录", "", "")
			return
		}
		mu.Lock()
		hiveCalls = append(hiveCalls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		writeJSON(w, http.StatusOK, `{"total":0,"page":1,"pageSize":20,"items":[]}`)
	})
	hiveServer := httptest.NewServer(hiveMux)
	defer hiveServer.Close()

	app := testApp(t, hiveServer)
	configPath := app.configPathForTest(t)
	writeTestConfigOrigins(t, configPath, hiveServer.URL, accountsServer.URL)

	var openedURL string
	app.OpenBrowser = func(raw string) error {
		openedURL = raw
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Errorf("authorize URL invalid: %v", err)
			return err
		}
		query := parsed.Query()
		go func() {
			callback := query.Get("redirect_uri")
			target := callback + "?code=" + url.QueryEscape(testCode) + "&state=" + url.QueryEscape(query.Get("state"))
			response, err := http.Get(target)
			if err == nil {
				_ = response.Body.Close()
			}
		}()
		return nil
	}

	code, _, stderr := runCLI(t, app, "", "auth", "login")
	if code != 0 {
		t.Fatalf("login exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.HasPrefix(openedURL, accountsServer.URL+"/cli/authorize?") {
		t.Fatalf("authorize URL = %q, want prefix %q", openedURL, accountsServer.URL+"/cli/authorize?")
	}
	if strings.Contains(openedURL, hiveServer.URL) {
		t.Fatalf("authorize URL pointed at hive origin: %q", openedURL)
	}
	cred, found, err := app.CredStore.Get("default")
	if err != nil || !found {
		t.Fatalf("credential not saved: found=%v err=%v", found, err)
	}
	if cred.Token != testIssuedCredential || cred.Origin != hiveServer.URL {
		t.Fatalf("credential = %#v (origin must stay the hive origin)", cred)
	}
	mu.Lock()
	if len(accountsCalls) != 1 || accountsCalls[0] != "POST /api/cli/token" {
		t.Fatalf("accounts origin calls = %#v", accountsCalls)
	}
	if len(hiveCalls) != 1 || hiveCalls[0] != "GET /api/auth/me" {
		t.Fatalf("hive origin calls after login = %#v", hiveCalls)
	}
	mu.Unlock()

	// Business API calls after login use the hive origin with the Bearer token.
	code, _, stderr = runCLI(t, app, "", "accounts", "list")
	if code != 0 {
		t.Fatalf("accounts list exit = %d\nstderr=%s", code, stderr)
	}
	mu.Lock()
	if len(hiveCalls) != 2 || hiveCalls[1] != "GET /api/admin/accounts" {
		t.Fatalf("hive origin calls after login = %#v", hiveCalls)
	}
	mu.Unlock()
}

func TestAccountsOriginFlagAndEnvOverride(t *testing.T) {
	newResponder := func(t *testing.T, seen *[]string) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/tokens" {
				http.NotFound(w, r)
				return
			}
			*seen = append(*seen, r.Host)
			writeJSON(w, http.StatusOK, `{"total":0,"items":[]}`)
		}))
	}
	var hiveSeen, accountsSeen []string
	hiveServer := newResponder(t, &hiveSeen)
	defer hiveServer.Close()
	accountsServer := newResponder(t, &accountsSeen)
	defer accountsServer.Close()

	// Flag beats env; env beats profile.
	flagApp := testApp(t, hiveServer)
	writeTestConfigOrigins(t, flagApp.configPathForTest(t), hiveServer.URL, accountsServer.URL)
	flagApp.Getenv = func(key string) string {
		if key == "HIVE_ACCOUNTS_ORIGIN" || key == "ACCOUNTS_ORIGIN" {
			return accountsServer.URL
		}
		return ""
	}
	seedCredential(t, flagApp, credentials.Credential{Token: "api-test-value", TokenID: "tok-1", Origin: hiveServer.URL})
	r, err := flagApp.resolve()
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if r.AccountsOrigin != accountsServer.URL || r.Origin != hiveServer.URL {
		t.Fatalf("resolved = %+v", r)
	}
	// Explicit flag on a fresh invocation.
	code, _, stderr := runCLI(t, flagApp, "", "--accounts-origin", accountsServer.URL, "tokens", "list")
	if code != 0 {
		t.Fatalf("tokens list exit = %d\nstderr=%s", code, stderr)
	}
	if len(hiveSeen) == 0 || hiveSeen[0] != strings.TrimPrefix(hiveServer.URL, "http://") {
		t.Fatalf("business request hosts = %v, want %s", hiveSeen, hiveServer.URL)
	}
	if len(accountsSeen) != 0 {
		t.Fatalf("accounts origin must not receive business calls: %v", accountsSeen)
	}

	envApp := testApp(t, hiveServer)
	writeTestConfigOrigins(t, envApp.configPathForTest(t), hiveServer.URL, "https://profile-accounts.example.com")
	envApp.Getenv = func(key string) string {
		switch key {
		case "HIVE_ACCOUNTS_ORIGIN":
			return "https://hive-env-accounts.example.com"
		case "ACCOUNTS_ORIGIN":
			return "https://env-accounts.example.com"
		}
		return ""
	}
	r, err = envApp.resolve()
	if err != nil {
		t.Fatalf("resolve env: %v", err)
	}
	if r.AccountsOrigin != "https://hive-env-accounts.example.com" {
		t.Fatalf("HIVE_ACCOUNTS_ORIGIN precedence: got %q", r.AccountsOrigin)
	}
	envApp.Getenv = func(key string) string {
		if key == "ACCOUNTS_ORIGIN" {
			return "https://env-accounts.example.com"
		}
		return ""
	}
	r, err = envApp.resolve()
	if err != nil {
		t.Fatalf("resolve accounts env: %v", err)
	}
	if r.AccountsOrigin != "https://env-accounts.example.com" {
		t.Fatalf("ACCOUNTS_ORIGIN precedence: got %q", r.AccountsOrigin)
	}
}

func TestAccountsOriginRejectsInvalidEnv(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	app.Getenv = func(key string) string {
		if key == "ACCOUNTS_ORIGIN" {
			return "ftp://bad.example.com"
		}
		return ""
	}
	code, _, stderr := runCLI(t, app, "", "tokens", "list")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "accounts_origin", "invalid accounts origin hint")
}
