package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestLoginTypeMatchesAccountKind pins the dual-mode login contract:
// loginType=user only accepts kind=user; enterprise only accepts personal/sub.
// A mismatch is indistinguishable from wrong credentials (uniform 401).
func TestLoginTypeMatchesAccountKind(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	userName := "ltu" + suffix
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: "login type password 123", Kind: "user"})
	entName := "lte" + suffix
	entID := seedAccount(t, pool, accountSeed{Username: entName, Password: "login type password 123", Kind: "personal"})
	subName := "lts" + suffix
	subID := seedAccount(t, pool, accountSeed{Username: subName, Password: "login type password 123", Kind: "sub", ParentID: entID})

	// Matching mode succeeds.
	if res := env.loginAs(t, userName, "login type password 123", "user"); res.status != http.StatusOK {
		t.Fatalf("user mode login status = %d (body %s)", res.status, res.body)
	} else if got := bodyAccount(t, res.body)["kind"]; got != "user" {
		t.Errorf("user mode account.kind = %v, want user", got)
	}
	for _, name := range []string{entName, subName} {
		if res := env.loginAs(t, name, "login type password 123", "enterprise"); res.status != http.StatusOK {
			t.Fatalf("enterprise mode login %s status = %d (body %s)", name, res.status, res.body)
		}
	}

	// Mismatched modes are uniform 401 invalid_credentials (same message as a
	// wrong password) and never mint a session.
	wrongMsg := decode(t, env.loginAs(t, userName, "wrong password 000", "user").body)["message"]
	cases := []struct {
		name      string
		ident     string
		loginType string
	}{
		{"user kind in enterprise mode", userName, "enterprise"},
		{"enterprise kind in user mode", entName, "user"},
		{"sub kind in user mode", subName, "user"},
	}
	for _, tc := range cases {
		res := env.loginAs(t, tc.ident, "login type password 123", tc.loginType)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401 (body %s)", tc.name, res.status, res.body)
		}
		body := decode(t, res.body)
		if body["code"] != "E_INVALID_CREDENTIALS" {
			t.Errorf("%s code = %v, want E_INVALID_CREDENTIALS", tc.name, body["code"])
		}
		if body["message"] != wrongMsg {
			t.Errorf("%s message = %v, want %v", tc.name, body["message"], wrongMsg)
		}
		if res.header.Get("Set-Cookie") != "" {
			t.Errorf("%s set a cookie on a rejected login", tc.name)
		}
	}
	// Audit meta can carry loginType without leaking it to the client.
	var meta string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		WHERE event_type = 'login.fail' AND account_id = $1::uuid
		  AND meta->>'loginType' = 'enterprise'
		ORDER BY created_at DESC LIMIT 1`, userID).Scan(&meta); err != nil {
		t.Fatalf("load mismatch login.fail audit: %v", err)
	}
	if !strings.Contains(meta, `"reason": "invalid_credentials"`) && !strings.Contains(meta, `"reason":"invalid_credentials"`) {
		t.Errorf("mismatch audit meta = %s, want invalid_credentials", meta)
	}
	if subID == "" {
		t.Fatal("sub account seed failed")
	}

	// loginType is required.
	for _, body := range []string{
		fmt.Sprintf(`{"identifier":%q,"password":"login type password 123"}`, userName),
		fmt.Sprintf(`{"identifier":%q,"password":"login type password 123","loginType":"bogus"}`, userName),
	} {
		res := env.do(t, http.MethodPost, "/api/auth/login", body, nil)
		if res.status != http.StatusUnprocessableEntity && res.status != http.StatusBadRequest {
			t.Errorf("missing/invalid loginType status = %d, want 4xx validation (body %s)", res.status, res.body)
		}
		decoded := decode(t, res.body)
		if decoded["code"] != "E_VALIDATION" {
			t.Errorf("missing/invalid loginType code = %v, want E_VALIDATION (body %s)", decoded["code"], res.body)
		}
		var details []any
		if tech, _ := decoded["technical"].(map[string]any); tech != nil {
			details, _ = tech["details"].([]any)
		}
		var pointsAtLoginType bool
		for _, raw := range details {
			d, _ := raw.(map[string]any)
			if d == nil {
				continue
			}
			if d["location"] == "body.loginType" {
				pointsAtLoginType = true
			}
			// A missing required property is reported by Huma at "body" with
			// the property name in the message; the handler-side empty/enum
			// check reports "body.loginType" directly.
			if d["location"] == "body" {
				if msg, _ := d["message"].(string); strings.Contains(msg, "loginType") {
					pointsAtLoginType = true
				}
			}
		}
		if !pointsAtLoginType {
			t.Errorf("missing/invalid loginType details do not locate loginType: %s", res.body)
		}
	}
	// An explicitly empty loginType goes through the handler check and points
	// at body.loginType.
	empty := env.do(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"identifier":%q,"password":"login type password 123","loginType":""}`, userName), nil)
	if empty.status != http.StatusBadRequest && empty.status != http.StatusUnprocessableEntity {
		t.Fatalf("empty loginType status = %d, want 4xx validation (body %s)", empty.status, empty.body)
	}
	if body := decode(t, empty.body); body["code"] != "E_VALIDATION" || !strings.Contains(string(empty.body), "body.loginType") {
		t.Errorf("empty loginType = %s, want E_VALIDATION at body.loginType", empty.body)
	}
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
	// Even a legacy/erroneous account_emails row must not enable email login.
	email := userName + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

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
	if msg, _ := decode(t, add.body)["message"].(string); !strings.Contains(msg, "普通用户") {
		t.Errorf("admin add email kind=user message = %q, want readable 普通用户 copy", msg)
	}
	// Admin PATCH of an email identity also refuses kind=user (the legacy row
	// seeded above is not editable through the console).
	patch := adminEnv.do(t, http.MethodPatch, "/api/admin/accounts/"+accountID+"/emails/00000000-0000-0000-0000-000000000001", `{"active":false}`, nil)
	if patch.status != http.StatusBadRequest {
		t.Fatalf("admin patch email kind=user status = %d, want 400 (body %s)", patch.status, patch.body)
	}
	// The account list still omits kind=user rows (enterprise management surface).
	list := adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+userName, "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("admin accounts list status = %d", list.status)
	}
	if items, _ := decode(t, list.body)["items"].([]any); len(items) != 0 {
		t.Errorf("admin accounts list exposed kind=user: %v", items)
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
