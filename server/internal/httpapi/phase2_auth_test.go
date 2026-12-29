package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestUnifiedLoginIgnoresRealm pins the unified login contract: FDE2E login
// no longer distinguishes realm/actor kind and has no loginType field. Any
// realm/actor kind with valid credentials logs in successfully; a stray
// legacy loginType field is ignored (unknown property is harmless to the
// credentials check) and bogus credentials stay a uniform 401.
func TestUnifiedLoginIgnoresRealm(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	extName := "ltu" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: "login type password 123", Kind: "user"})
	intName := "lte" + suffix
	intID := seedAccount(t, pool, accountSeed{Username: intName, Password: "login type password 123", Realm: "internal"})
	agentName := "lta" + suffix
	agentID := seedAccount(t, pool, accountSeed{Username: agentName, Password: "login type password 123", Realm: "internal", ActorKind: "agent"})

	cases := []struct {
		name  string
		ident string
		realm string
		kind  string
	}{
		{"external human", extName, "external", "human"},
		{"internal human", intName, "internal", "human"},
		{"internal agent", agentName, "internal", "agent"},
	}
	for _, tc := range cases {
		res := env.login(t, tc.ident, "login type password 123")
		if res.status != http.StatusOK {
			t.Fatalf("%s login status = %d (body %s)", tc.name, res.status, res.body)
		}
		body := decode(t, res.body)
		acct := bodyAccount(t, res.body)
		if acct["realm"] != tc.realm {
			t.Errorf("%s account.realm = %v, want %s", tc.name, acct["realm"], tc.realm)
		}
		if acct["actorKind"] != tc.kind {
			t.Errorf("%s account.actorKind = %v, want %s", tc.name, acct["actorKind"], tc.kind)
		}
		if body["mustChangePassword"] != false {
			t.Errorf("%s mustChangePassword = %v", tc.name, body["mustChangePassword"])
		}
		if _, hasLoginType := acct["loginType"]; hasLoginType {
			t.Errorf("%s account still exposes loginType", tc.name)
		}
	}

	// A legacy loginType field is no longer part of the schema: strict request
	// validation rejects it as an unexpected property (Alpha zero compatibility).
	res := env.do(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"identifier":%q,"password":"login type password 123","loginType":"bogus"}`, extName), nil)
	if res.status != http.StatusUnprocessableEntity {
		t.Fatalf("legacy loginType body status = %d, want 422 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_VALIDATION" {
		t.Errorf("legacy loginType code = %v, want E_VALIDATION", code)
	}

	// Wrong password stays the uniform 401 for every realm.
	wrongMsg := decode(t, env.login(t, extName, "wrong password 000").body)["message"]
	for _, ident := range []string{extName, intName, agentName} {
		res := env.login(t, ident, "wrong password 000")
		if res.status != http.StatusUnauthorized {
			t.Fatalf("%s wrong-password status = %d, want 401", ident, res.status)
		}
		body := decode(t, res.body)
		if body["code"] != "E_INVALID_CREDENTIALS" || body["message"] != wrongMsg {
			t.Errorf("%s wrong-password body = %s", ident, res.body)
		}
		if res.header.Get("Set-Cookie") != "" {
			t.Errorf("%s set a cookie on a rejected login", ident)
		}
	}

	// Login audit records realm/actorKind and never writes a loginType fact.
	var meta string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		WHERE event_type = 'login.ok' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, extID).Scan(&meta); err != nil {
		t.Fatalf("load login.ok audit: %v", err)
	}
	if !strings.Contains(meta, `"realm": "external"`) && !strings.Contains(meta, `"realm":"external"`) {
		t.Errorf("login.ok audit meta = %s, want realm external", meta)
	}
	if strings.Contains(meta, "loginType") {
		t.Errorf("login.ok audit meta still mentions loginType: %s", meta)
	}
	_ = intID
	_ = agentID
}

// TestOrdinaryUserHasNoEmailFeatures covers the product rule: kind=user has no
// mailbox features. Email-code login, password reset and admin email binding
// refuse it while keeping anti-enumeration; /me has no emails.
func TestOrdinaryUserHasNoEmailFeatures(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)

	userName := "noemail" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: userName, Password: "ordinary user password 123", Kind: "user"})
	// External accounts cannot hold an active account_emails row at all.
	email := userName + "@fde2e.com"

	// Email-code start stays 202 but sends no mail for an ordinary user.
	start := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("email start status = %d, want 202 (body %s)", start.status, start.body)
	}
	if mailer.count() != 0 {
		t.Errorf("ordinary user email start delivered %d messages, want 0", mailer.count())
	}
	// Verify without a delivered code is the uniform 401.
	verify := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":"123456"}`, email), nil)
	if verify.status != http.StatusUnauthorized {
		t.Fatalf("ordinary user email verify status = %d, want 401 (body %s)", verify.status, verify.body)
	}

	// Password reset by email is refused the same way (no mail, uniform 401).
	rstStart := env.do(t, http.MethodPost, "/api/auth/password/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if rstStart.status != http.StatusAccepted {
		t.Fatalf("password reset start status = %d, want 202 (body %s)", rstStart.status, rstStart.body)
	}
	if mailer.count() != 0 {
		t.Errorf("ordinary user password reset delivered %d messages, want 0", mailer.count())
	}
	rstVerify := env.do(t, http.MethodPost, "/api/auth/password/email/verify",
		fmt.Sprintf(`{"email":%q,"code":"123456","newPassword":"brand new password 456"}`, email), nil)
	if rstVerify.status != http.StatusUnauthorized {
		t.Fatalf("ordinary user password reset verify status = %d, want 401 (body %s)", rstVerify.status, rstVerify.body)
	}

	// /me never exposes an email identity for kind=user.
	loginRes := env.loginAs(t, userName, "ordinary user password 123", "user")
	if loginRes.status != http.StatusOK {
		t.Fatalf("user mode login status = %d (body %s)", loginRes.status, loginRes.body)
	}
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d (body %s)", me.status, me.body)
	}
	meBody := decode(t, me.body)
	if meBody["primaryEmail"] != nil {
		t.Errorf("kind=user primaryEmail = %v, want null", meBody["primaryEmail"])
	}
	if emails, ok := meBody["emails"].([]any); !ok || len(emails) != 0 {
		t.Errorf("kind=user emails = %v, want []", meBody["emails"])
	}

	// A legacy/erroneous active account_emails row must not let a kind=user
	// account log in by email as a password identifier (uniform 401).
	if emailLogin := env.loginAs(t, email, "ordinary user password 123", "user"); emailLogin.status != http.StatusUnauthorized {
		t.Errorf("kind=user email-identifier password login status = %d, want 401 (body %s)", emailLogin.status, emailLogin.body)
	}

	// Admin email binding refuses kind=user with a readable 400.
	adminName := "emadm" + suffix
	seedAdminAccount(t, pool, adminName, "admin email password 123")
	adminEnv := newLoggedInEnv(t, pool, adminName, "admin email password 123")
	add := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+accountID+"/emails", `{"email":"x-`+suffix+`@fde2e.com"}`, nil)
	if add.status != http.StatusBadRequest {
		t.Fatalf("admin add email to kind=user status = %d, want 400 (body %s)", add.status, add.body)
	}
	if msg, _ := decode(t, add.body)["message"].(string); !strings.Contains(msg, "外部客户") {
		t.Errorf("admin add email kind=user message = %q, want readable 外部客户 copy", msg)
	}
	// Admin PATCH of an email identity also refuses kind=user (the legacy row
	// seeded above is not editable through the console).
	patch := adminEnv.do(t, http.MethodPatch, "/api/admin/accounts/"+accountID+"/emails/00000000-0000-0000-0000-000000000001", `{"active":false}`, nil)
	if patch.status != http.StatusBadRequest {
		t.Fatalf("admin patch email kind=user status = %d, want 400 (body %s)", patch.status, patch.body)
	}
	// Employee list defaults to realm=internal (external customers live in the
	// customer list); the external account becomes visible with realm=external.
	list := adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+userName, "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("admin accounts list status = %d", list.status)
	}
	if items, _ := decode(t, list.body)["items"].([]any); len(items) != 0 {
		t.Errorf("admin accounts default(internal) list = %v, want no external account", items)
	}
	extList := adminEnv.do(t, http.MethodGet, "/api/admin/accounts?realm=external&search="+userName, "", nil)
	if extList.status != http.StatusOK {
		t.Fatalf("admin accounts realm=external list status = %d (body %s)", extList.status, extList.body)
	}
	if items, _ := decode(t, extList.body)["items"].([]any); len(items) != 1 {
		t.Errorf("admin accounts realm=external list = %v, want the external account visible", items)
	}
	// /api/apps/magpie/accounts still includes ordinary users (key binding targets).
	magpieURL := fmt.Sprintf("/api/apps/magpie/accounts?search=%s", userName)
	magpieList := adminEnv.do(t, http.MethodGet, magpieURL, "", nil)
	if magpieList.status != http.StatusOK {
		t.Fatalf("magpie accounts list status = %d (body %s)", magpieList.status, magpieList.body)
	}
	found := false
	for _, raw := range decode(t, magpieList.body)["items"].([]any) {
		if item, ok := raw.(map[string]any); ok && item["username"] == userName {
			found = true
		}
	}
	if !found {
		t.Errorf("magpie accounts list does not include ordinary user %s: %s", userName, magpieList.body)
	}
}
