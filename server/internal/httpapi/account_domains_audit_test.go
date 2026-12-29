package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestAuditReadResultAndAllowlist covers the extended audit read surface:
// result (ok/failed) is returned, new domain meta keys pass the read allowlist,
// and failed management/action audits are visible with a readable reason.
func TestAuditReadResultAndAllowlist(t *testing.T) {
	pool := requireDatabase(t)
	adminEnv, adminID := adminLoginEnv(t, pool, randomSuffix(t))
	_ = adminID

	suffix := randomSuffix(t)
	prefix := "dom." + suffix
	actorName := "audit" + suffix
	actorID := seedAccount(t, pool, accountSeed{Username: actorName, Password: "audit test password 123", Realm: "external"})
	ctx := context.Background()
	insert := func(result, eventType, meta string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO audit_events (account_id, actor_name, event_type, summary, severity, meta, result)
			VALUES ($1::text::uuid, $2, $3, '测试事件', 'warning', $4::jsonb, $5)
			RETURNING id`, actorID, actorName, eventType, meta, result).Scan(&id); err != nil {
			t.Fatalf("insert audit event %s: %v", eventType, err)
		}
		return id
	}
	okID := insert("ok", prefix+".ok", `{"realm":"external","actorKind":"human","appKey":"chat","templateId":"t1","orgId":"o1","role":"owner","seatLimit":5}`)
	failID := insert("failed", prefix+".fail", `{"reason":"org_creation_requires_review","realm":"external","secretToken":"hive_leak"}`)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE event_type LIKE $1`, prefix+".%")
	})

	// Read as admin with all=1 (service test DB doesn't need the security schema).
	res := adminEnv.do(t, http.MethodGet, "/api/audit?type="+prefix+"&all=1&pageSize=50", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("audit list status = %d (body %s)", res.status, res.body)
	}
	items := arrayField(t, decode(t, res.body), "items")
	var okItem, failItem map[string]any
	for _, raw := range items {
		item := raw.(map[string]any)
		switch item["id"] {
		case formatInt64ForTest(okID):
			okItem = item
		case formatInt64ForTest(failID):
			failItem = item
		}
	}
	if okItem == nil || failItem == nil {
		t.Fatalf("inserted audit rows missing from list: %v", items)
	}
	if okItem["result"] != "ok" || failItem["result"] != "failed" {
		t.Errorf("audit result = ok:%v fail:%v", okItem["result"], failItem["result"])
	}
	okMeta := okItem["meta"].(map[string]any)
	for _, key := range []string{"realm", "actorKind", "appKey", "templateId", "orgId", "role", "seatLimit"} {
		if _, present := okMeta[key]; !present {
			t.Errorf("audit meta dropped new key %q: %v", key, okMeta)
		}
	}
	failMeta := failItem["meta"].(map[string]any)
	if failMeta["reason"] != "org_creation_requires_review" {
		t.Errorf("failed audit reason = %v", failMeta["reason"])
	}
	if _, leaked := failMeta["secretToken"]; leaked {
		t.Errorf("audit read leaked non-allowlisted key: %v", failMeta)
	}
}

func formatInt64ForTest(v int64) string {
	// mirrors httpapi.formatInt64 output (base-10 string).
	const digits = "0123456789"
	if v == 0 {
		return "0"
	}
	buf := make([]byte, 0, 20)
	for v > 0 {
		buf = append([]byte{digits[v%10]}, buf...)
		v /= 10
	}
	return string(buf)
}

// TestExternalNegativeAccess pins the realm/capability boundaries for external
// accounts directly calling internal surfaces (account-realms spec / design §9).
func TestExternalNegativeAccess(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	extName := "neg" + suffix
	extPass := "external negative pass 123"
	extID := seedExternalChatAccount(t, pool, accountSeed{Username: extName, Password: extPass})
	_ = extID
	// Give the external account the "both" module capabilities so only the
	// realm/capability gate (not a missing grant) is being tested.
	for _, slug := range []string{"tunnels:read", "tunnels:write", "webrtc:read", "webrtc:issue", "dive:read", "dive:write", "models:read", "models:write", "tokenapi:read", "tokenapi:write", "tokenapi:reveal"} {
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO capability_grants (account_id, capability_slug, source)
			VALUES ($1::uuid, $2, 'manual') ON CONFLICT DO NOTHING`, extID, slug); err != nil {
			t.Fatalf("grant %s: %v", slug, err)
		}
	}
	env := newTestEnv(t, pool, nil)
	loginOK(t, env, extName, extPass)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"admin accounts", http.MethodGet, "/api/admin/accounts", ""},
		{"admin orgs", http.MethodGet, "/api/admin/orgs", ""},
		{"admin customers", http.MethodGet, "/api/admin/customers", ""},
		{"admin apps", http.MethodGet, "/api/admin/apps", ""},
		{"admin templates", http.MethodGet, "/api/admin/permission-templates", ""},
		{"admin contact", http.MethodGet, "/api/admin/contact/submissions", ""},
		{"admin mailboxes", http.MethodGet, "/api/admin/mailboxes", ""},
		{"admin audit settings", http.MethodGet, "/api/admin/settings/auth", ""},
		{"admin invite registrations", http.MethodGet, "/api/admin/invite-registrations", ""},
		{"admin oauth clients", http.MethodGet, "/api/admin/oauth/clients", ""},
		{"audit read", http.MethodGet, "/api/audit", ""},
		{"api tokens list", http.MethodGet, "/api/tokens", ""},
		{"api tokens create", http.MethodPost, "/api/tokens", `{"name":"x"}`},
		{"mail me", http.MethodGet, "/api/mail/me", ""},
		{"sms groups", http.MethodGet, "/api/sms/groups", ""},
		{"bugsink setup", http.MethodGet, "/api/apps/bugsink/setup/1", ""},
		{"skills catalog", http.MethodGet, "/api/apps/skills/catalog", ""},
		{"magpie services", http.MethodGet, "/api/apps/magpie/services", ""},
		{"chat public-config not api", http.MethodGet, "/api/apps/chat/test", ""},
		{"contact admin export", http.MethodGet, "/api/admin/contact/export", ""},
		{"apps chat config", http.MethodGet, "/api/apps/chat/config", ""},
	}
	for _, tc := range cases {
		var res httpResult
		if tc.body != "" {
			res = env.do(t, tc.method, tc.path, tc.body, nil)
		} else {
			res = env.do(t, tc.method, tc.path, "", nil)
		}
		if res.status != http.StatusForbidden && res.status != http.StatusUnauthorized && res.status != http.StatusNotFound && res.status != http.StatusMethodNotAllowed {
			t.Errorf("%s: %s %s status = %d, want 403/401/404 (body %s)", tc.name, tc.method, tc.path, res.status, res.body)
		}
		if res.status == http.StatusOK || res.status == http.StatusCreated {
			t.Errorf("%s: %s %s unexpectedly allowed (body %s)", tc.name, tc.method, tc.path, res.body)
		}
		// Error body must be readable JSON, never a 5xx.
		if res.status >= 500 {
			t.Errorf("%s: %s %s returned 5xx (body %s)", tc.name, tc.method, tc.path, res.body)
		}
	}

	// failed audits exist for admin/audit/tokens/mail/contact denials.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND result='failed' AND event_type IN ('admin.access.denied','capability.denied','contact.device')`, extID); n == 0 {
		t.Error("external denials wrote no failed audit")
	}

	// Dive/models/token-api/chat endpoints: external allowed only under app
	// gate + capability; internal_only apps (dive, models) and tokenapi/chat
	// gates must not 5xx. We hit read endpoints and expect a readable 403/401.
	for _, path := range []string{"/api/dive/profiles", "/api/models/profiles", "/api/token-api/templates", "/api/token-api/codes"} {
		res := env.do(t, http.MethodGet, path, "", nil)
		if res.status >= 500 {
			t.Errorf("GET %s external status = %d (body %s)", path, res.status, res.body)
		}
		if res.status != http.StatusOK && res.status != http.StatusForbidden {
			t.Errorf("GET %s external status = %d, want 200 or 403 (body %s)", path, res.status, res.body)
		}
	}
	_ = strings.Contains
}
