package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

var setCookieValuePattern = regexp.MustCompile(`hive_session=([^;]+)`)

// loginAccountsSession logs the caller in on the accounts host (unified login),
// without the admin-only hive-audience promotion used by loginOK.
func loginAccountsSession(t *testing.T, env *testEnv, username, password string) {
	t.Helper()
	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("accounts login %s status = %d, body %s", username, res.status, res.body)
	}
}

// exchangeHiveSession swaps the current accounts session for a hive-audience
// session via POST /api/auth/sso/issue -> /api/auth/sso/exchange (the real
// accounts-login -> hive handoff).
func exchangeHiveSession(t *testing.T, env *testEnv, redirectTo string) string {
	t.Helper()
	issue := env.do(t, http.MethodPost, "/api/auth/sso/issue",
		mustJSON(t, map[string]any{"redirectTo": redirectTo}), nil)
	assertStatus(t, issue, http.StatusOK)
	code := stringField(t, decode(t, issue.body), "ssoCode")
	if len(code) < 32 {
		t.Fatalf("ssoCode length = %d, want >= 32 random chars", len(code))
	}
	ex := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": code}), nil)
	assertStatus(t, ex, http.StatusOK)
	cookieHeader := ex.header.Get("Set-Cookie")
	m := setCookieValuePattern.FindStringSubmatch(cookieHeader)
	if len(m) != 2 {
		t.Fatalf("exchange Set-Cookie = %q, want hive_session cookie", cookieHeader)
	}
	token := m[1]
	u := serverURL(t, env)
	// Replace any accounts cookie with the hive host-only session cookie.
	env.client.Jar.SetCookies(u, []*http.Cookie{{Name: session.CookieName, Value: token, Path: "/"}})
	return token
}

func orgPublicID(t *testing.T, pool *pgxpool.Pool, start time.Time) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(),
		`SELECT id::text FROM orgs WHERE created_at >= $1 ORDER BY created_at DESC LIMIT 1`, start).Scan(&id); err != nil {
		t.Fatalf("load created org: %v", err)
	}
	return id
}

// ---------------------------------------------------------------------------
// SSO issue / exchange
// ---------------------------------------------------------------------------

func TestSSOIssueAndExchange(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	adminName := "ssoa" + suffix
	password := "sso admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote sso admin: %v", err)
	}
	userName := "ssou" + suffix
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	extName := "ssoe" + suffix
	seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external"})

	// Anonymous exchange with a bogus code is 401 and audited, no session.
	bad := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": strings.Repeat("x", 40)}), nil)
	if bad.status != http.StatusUnauthorized {
		t.Fatalf("bogus exchange status = %d, want 401 (body %s)", bad.status, bad.body)
	}
	if bad.header.Get("Cache-Control") != "no-store" {
		t.Errorf("exchange Cache-Control = %q, want no-store", bad.header.Get("Cache-Control"))
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'sso.exchange.fail' AND result = 'failed'`); n == 0 {
		t.Error("bogus exchange wrote no failed audit")
	}

	// Non-admin internal and external accounts cannot issue a code.
	for _, ident := range []string{userName, extName} {
		loginAccountsSession(t, env, ident, password)
		res := env.do(t, http.MethodPost, "/api/auth/sso/issue", mustJSON(t, map[string]any{"redirectTo": "/users"}), nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("%s issue status = %d, want 403 (body %s)", ident, res.status, res.body)
		}
		if n := countRows(t, pool,
			`SELECT count(*) FROM audit_events WHERE event_type = 'sso.issue.fail' AND account_id = (SELECT id FROM accounts WHERE username = $1) AND result = 'failed'`,
			ident); n == 0 {
			t.Errorf("%s issue denial wrote no failed audit", ident)
		}
	}

	// Admin accounts session: redirectTo whitelist rejects external / protocol-relative.
	loginAccountsSession(t, env, adminName, password)
	for _, badRedirect := range []string{
		"https://evil.example/users", "//evil.example/users", "https://hive.fde2e.com.evil.example/users",
		// Backslash and percent-encoded backslash relative paths: browsers
		// reinterpret /\host/x as an authority delimiter (open redirect).
		"/\\evil.example/x", "/%5cevil.example/x", "/%5Cevil.example/x",
		"/%2f%2fevil.example/x",
		"/users\nevil", "/users evil",
	} {
		res := env.do(t, http.MethodPost, "/api/auth/sso/issue",
			mustJSON(t, map[string]any{"redirectTo": badRedirect}), nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("redirectTo %q status = %d, want 400 (body %s)", badRedirect, res.status, res.body)
		}
	}

	// Issue + exchange gives a hive host-only session usable on /api/admin/*.
	before := time.Now()
	code := func() string {
		res := env.do(t, http.MethodPost, "/api/auth/sso/issue", mustJSON(t, map[string]any{"redirectTo": "https://hive.fde2e.com/users?tab=1"}), nil)
		body := assertStatus(t, res, http.StatusOK)
		if res.header.Get("Cache-Control") != "no-store" {
			t.Errorf("issue Cache-Control = %q, want no-store", res.header.Get("Cache-Control"))
		}
		return stringField(t, body, "ssoCode")
	}()
	var storedHash, storedRedirect, storedTarget, storedAccount string
	var expiresAt time.Time
	if err := pool.QueryRow(context.Background(), `
		SELECT code_hash, redirect_to, target, account_id::text, expires_at
		FROM sso_codes WHERE code_hash = $1`, sha256HexOf(code)).
		Scan(&storedHash, &storedRedirect, &storedTarget, &storedAccount, &expiresAt); err != nil {
		t.Fatalf("load stored sso code: %v", err)
	}
	if storedRedirect != "/users?tab=1" || storedTarget != "hive" || storedAccount != adminID {
		t.Errorf("stored sso code = redirect %q target %q account %q", storedRedirect, storedTarget, storedAccount)
	}
	// Relative redirectTo is accepted and normalized before storage.
	rel := env.do(t, http.MethodPost, "/api/auth/sso/issue", mustJSON(t, map[string]any{"redirectTo": "/users?tab=2"}), nil)
	if rel.status != http.StatusOK {
		t.Fatalf("relative redirectTo issue status = %d body %s", rel.status, rel.body)
	}
	relCode := stringField(t, decode(t, rel.body), "ssoCode")
	var relStored string
	if err := pool.QueryRow(context.Background(), `SELECT redirect_to FROM sso_codes WHERE code_hash = $1`, sha256HexOf(relCode)).Scan(&relStored); err != nil {
		t.Fatalf("load relative redirect: %v", err)
	}
	if relStored != "/users?tab=2" {
		t.Errorf("stored relative redirect = %q, want /users?tab=2", relStored)
	}
	if time.Until(expiresAt) > 70*time.Second || time.Until(expiresAt) < 10*time.Second {
		t.Errorf("sso code TTL = %v, want ~60s", time.Until(expiresAt))
	}
	_ = before
	ex := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": code}), nil)
	body := assertStatus(t, ex, http.StatusOK)
	if ex.header.Get("Cache-Control") != "no-store" {
		t.Errorf("exchange Cache-Control = %q, want no-store", ex.header.Get("Cache-Control"))
	}
	if got := body["account"].(map[string]any)["role"]; got != "admin" {
		t.Errorf("exchange account role = %v, want admin", got)
	}
	m := setCookieValuePattern.FindStringSubmatch(ex.header.Get("Set-Cookie"))
	if len(m) != 2 {
		t.Fatalf("exchange Set-Cookie missing hive_session: %q", ex.header.Get("Set-Cookie"))
	}
	env.client.Jar.SetCookies(serverURL(t, env), []*http.Cookie{{Name: session.CookieName, Value: m[1], Path: "/"}})
	var audience string
	if err := pool.QueryRow(context.Background(),
		`SELECT audience FROM sessions WHERE token_hash = $1`, session.HashToken(m[1])).Scan(&audience); err != nil {
		t.Fatalf("load hive session audience: %v", err)
	}
	if audience != session.AudienceHive {
		t.Errorf("exchange session audience = %q, want hive", audience)
	}
	// The hive session reaches admin APIs.
	list := env.do(t, http.MethodGet, "/api/admin/accounts?page=1&pageSize=1", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("hive session admin list status = %d (body %s)", list.status, list.body)
	}
	// And the accounts-audience surface rejects the hive session.
	if me := env.do(t, http.MethodGet, "/api/me/orgs", "", nil); me.status != http.StatusForbidden {
		t.Errorf("hive session /api/me/orgs status = %d, want 403", me.status)
	}

	// Replay is rejected 401 and audited.
	replay := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": code}), nil)
	if replay.status != http.StatusUnauthorized {
		t.Fatalf("replay status = %d, want 401 (body %s)", replay.status, replay.body)
	}

	// Expired code is rejected 401.
	expiredRes := env.do(t, http.MethodPost, "/api/auth/sso/issue", mustJSON(t, map[string]any{"redirectTo": "/users"}), nil)
	// Note: env now has a hive session; /api/auth/sso/issue requires accounts audience.
	if expiredRes.status != http.StatusForbidden {
		t.Errorf("hive session sso issue status = %d, want 403", expiredRes.status)
	}

	// accounts admin session: external account cannot exchange even with a
	// forged valid row; non-admin cannot exchange.
	loginAccountsSession(t, env, extName, password)
	issueExt := env.do(t, http.MethodPost, "/api/auth/sso/issue", mustJSON(t, map[string]any{"redirectTo": "/users"}), nil)
	if issueExt.status != http.StatusForbidden {
		t.Fatalf("external issue status = %d, want 403", issueExt.status)
	}
	loginAccountsSession(t, env, adminName, password)
	nonAdminCode := "non-admin-code-" + suffix + "-0123456789abcdef"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO sso_codes (code_hash, account_id, redirect_to, target, expires_at)
		VALUES ($1, (SELECT id FROM accounts WHERE username = $2), '/users', 'hive', now() + interval '60 seconds')`,
		sha256HexOf(nonAdminCode), userName); err != nil {
		t.Fatalf("seed non-admin sso code: %v", err)
	}
	nonAdminEx := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": nonAdminCode}), nil)
	if nonAdminEx.status != http.StatusUnauthorized {
		t.Fatalf("non-admin exchange status = %d, want 401 (body %s)", nonAdminEx.status, nonAdminEx.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'sso.exchange.fail' AND meta->>'reason' = 'not_admin' AND result = 'failed'`); n == 0 {
		t.Error("non-admin exchange wrote no failed audit with reason not_admin")
	}
	// Expired admin code rejected.
	expiredCode := "expired-admin-code-" + suffix + "-0123456789abcdef"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO sso_codes (code_hash, account_id, redirect_to, target, expires_at)
		VALUES ($1, $2::uuid, '/users', 'hive', now() - interval '1 minute')`,
		sha256HexOf(expiredCode), adminID); err != nil {
		t.Fatalf("seed expired sso code: %v", err)
	}
	exp := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": expiredCode}), nil)
	if exp.status != http.StatusUnauthorized {
		t.Fatalf("expired exchange status = %d, want 401 (body %s)", exp.status, exp.body)
	}
	// External account coded row also rejected.
	extCode := "external-code-" + suffix + "-0123456789abcdef"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO sso_codes (code_hash, account_id, redirect_to, target, expires_at)
		VALUES ($1, (SELECT id FROM accounts WHERE username = $2), '/users', 'hive', now() + interval '60 seconds')`,
		sha256HexOf(extCode), extName); err != nil {
		t.Fatalf("seed external sso code: %v", err)
	}
	extEx := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": extCode}), nil)
	if extEx.status != http.StatusUnauthorized {
		t.Fatalf("external exchange status = %d, want 401 (body %s)", extEx.status, extEx.body)
	}
	// Forged accounts session calling /api/admin/* is 403 (audience boundary).
	loginAccountsSession(t, env, adminName, password)
	if res := env.do(t, http.MethodGet, "/api/admin/accounts", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("accounts admin session /api/admin status = %d, want 403", res.status)
	}
}

// ---------------------------------------------------------------------------
// Org creation request flow (Owner delta: apply -> admin review)
// ---------------------------------------------------------------------------

func TestOrgCreationRequestFlow(t *testing.T) {
	pool := requireDatabase(t)
	adminEnv := newTestEnv(t, pool, nil)
	userEnv := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	adminName := "ocreva" + suffix
	adminPass := "org review admin 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPass})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	loginOK(t, adminEnv, adminName, adminPass)

	userName := "ocreu" + suffix
	userPass := "org requester password 123"
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: userPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, userID)
	loginOK(t, userEnv, userName, userPass)

	// Self-service org creation route is gone (404) or refused with failed audit.
	createRes := userEnv.do(t, http.MethodPost, "/api/me/orgs", mustJSON(t, map[string]any{"name": "自助组织"}), nil)
	if createRes.status != http.StatusNotFound && createRes.status != http.StatusMethodNotAllowed && createRes.status != http.StatusForbidden {
		t.Fatalf("POST /api/me/orgs status = %d, want 403/404/405 (body %s)", createRes.status, createRes.body)
	}

	// /me exposes orgRequestCount (0 before any request).
	meBefore := decode(t, userEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	acctBefore := meBefore["account"].(map[string]any)
	if acctBefore["orgRequestCount"] != float64(0) {
		t.Errorf("orgRequestCount before request = %v, want 0", acctBefore["orgRequestCount"])
	}
	if acctBefore["workMailbox"] != nil {
		t.Errorf("workMailbox for external = %v, want null", acctBefore["workMailbox"])
	}

	// Submit request.
	submit := userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{
		"name": "远山设计", "note": "团队 6 人",
	}), nil)
	submitted := assertStatus(t, submit, http.StatusOK)
	reqObj := objectField(t, submitted, "request")
	reqID := stringField(t, reqObj, "id")
	if reqObj["status"] != "pending" || reqObj["name"] != "远山设计" {
		t.Fatalf("submitted request = %v", reqObj)
	}
	if acct := decode(t, userEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)["account"].(map[string]any); acct["orgRequestCount"] != float64(1) {
		t.Errorf("orgRequestCount after submit = %v, want 1", acct["orgRequestCount"])
	}

	// Duplicate pending -> 409 (partial unique index).
	dup := userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{"name": "另一个"}), nil)
	if dup.status != http.StatusConflict {
		t.Fatalf("duplicate request status = %d, want 409 (body %s)", dup.status, dup.body)
	}

	// List own requests.
	ownList := assertStatus(t, userEnv.do(t, http.MethodGet, "/api/me/org-creation-requests", "", nil), http.StatusOK)
	if items := arrayField(t, ownList, "items"); len(items) != 1 {
		t.Fatalf("own requests = %v, want 1", items)
	}

	// Withdraw pending -> withdrawn.
	withdraw := assertStatus(t, userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests/"+reqID+"/withdraw", `{}`, nil), http.StatusOK)
	if withdrew := objectField(t, withdraw, "request"); withdrew["status"] != "withdrawn" {
		t.Fatalf("withdrawn status = %v", withdrew["status"])
	}
	// Withdrawing non-pending -> 409.
	again := userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests/"+reqID+"/withdraw", `{}`, nil)
	if again.status != http.StatusConflict {
		t.Fatalf("second withdraw status = %d, want 409 (body %s)", again.status, again.body)
	}
	// Withdrawn does not count toward orgRequestCount.
	if acct := decode(t, userEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)["account"].(map[string]any); acct["orgRequestCount"] != float64(0) {
		t.Errorf("orgRequestCount after withdraw = %v, want 0", acct["orgRequestCount"])
	}

	// Resubmit.
	req2 := assertStatus(t, userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{"name": "远山设计"}), nil), http.StatusOK)
	req2ID := stringField(t, objectField(t, req2, "request"), "id")

	// External admin call -> 403 (hive internal admin only). Use an external
	// admin attempt: promote external account role=admin is prevented by DB;
	// so exercise non-admin internal and external calling /api/admin.
	if res := userEnv.do(t, http.MethodGet, "/api/admin/org-creation-requests", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("external admin list status = %d, want 403", res.status)
	}
	internalName := "ocrei" + suffix
	internalID := seedAccount(t, pool, accountSeed{Username: internalName, Password: adminPass})
	_ = internalID
	internalEnv := newTestEnv(t, pool, nil)
	loginOK(t, internalEnv, internalName, adminPass) // non-admin internal session (accounts audience) -> 403 on admin path
	if res := internalEnv.do(t, http.MethodGet, "/api/admin/org-creation-requests", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin internal admin list status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Admin list pending includes requester info; search filters by org name / requester.
	list := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/org-creation-requests?status=pending", "", nil), http.StatusOK)
	found := false
	for _, raw := range arrayField(t, list, "items") {
		item := raw.(map[string]any)
		if item["id"] == req2ID {
			found = true
			if item["requesterUsername"] != userName || item["requesterAccountId"] != userID {
				t.Errorf("admin request item requester = %v", item)
			}
			if item["requesterName"] == "" {
				t.Errorf("admin request item missing requesterName: %v", item)
			}
		}
	}
	if !found {
		t.Fatalf("pending admin list missing request %s: %s", req2ID, list)
	}
	// search matches org name and requester username; non-matching search yields empty.
	for _, query := range []string{"search=" + url.QueryEscape("远山"), "search=" + url.QueryEscape(userName)} {
		searched := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/org-creation-requests?status=pending&"+query, "", nil), http.StatusOK)
		if len(arrayField(t, searched, "items")) != 1 || arrayField(t, searched, "items")[0].(map[string]any)["id"] != req2ID {
			t.Errorf("search %q returned %s, want request %s", query, searched, req2ID)
		}
		if searched["total"] != float64(1) {
			t.Errorf("search %q total = %v, want 1", query, searched["total"])
		}
	}
	noMatch := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/org-creation-requests?status=pending&search="+url.QueryEscape("不存在的组织名xyz"), "", nil), http.StatusOK)
	if len(arrayField(t, noMatch, "items")) != 0 || noMatch["total"] != float64(0) {
		t.Errorf("non-matching search = %s, want empty", noMatch)
	}

	// Approve: creates org owned by requester, seat_limit default 5, request approved+orgId.
	approve := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req2ID+"/approve", `{}`, nil), http.StatusOK)
	orgID := stringField(t, approve, "id")
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID) })
	if approve["role"] != "owner" || approve["status"] != "active" || approve["seatLimit"] != float64(5) {
		t.Errorf("approved org summary = %v", approve)
	}
	var dbOwner, dbCreatedBy string
	var dbSeat int
	var reqStatus string
	var reqOrgID *string
	if err := pool.QueryRow(context.Background(), `
		SELECT o.owner_account_id::text, o.created_by::text, o.seat_limit,
		       r.status, r.org_id::text
		FROM orgs o JOIN org_creation_requests r ON r.id = $2::text::uuid
		WHERE o.id = $1::text::uuid`, orgID, req2ID).Scan(&dbOwner, &dbCreatedBy, &dbSeat, &reqStatus, &reqOrgID); err != nil {
		t.Fatalf("load approved org/request: %v", err)
	}
	if dbOwner != userID || dbCreatedBy != adminID || dbSeat != 5 {
		t.Errorf("approved org db = owner %s createdBy %s seat %d", dbOwner, dbCreatedBy, dbSeat)
	}
	if reqStatus != "approved" || reqOrgID == nil || *reqOrgID != orgID {
		t.Errorf("request after approve = status %s org %v", reqStatus, reqOrgID)
	}
	memberRole := ""
	if err := pool.QueryRow(context.Background(),
		`SELECT role FROM org_members WHERE org_id = $1::text::uuid AND account_id = $2::text::uuid`, orgID, userID).Scan(&memberRole); err != nil {
		t.Fatalf("load owner member: %v", err)
	}
	if memberRole != "owner" {
		t.Errorf("owner member role = %q, want owner", memberRole)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'org.creation.request.approve' AND meta->>'requestId' = $1`, req2ID); n == 0 {
		t.Error("approve wrote no audit")
	}
	// Non-pending approve -> 409 (+ failed audit).
	againApprove := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req2ID+"/approve", `{}`, nil)
	if againApprove.status != http.StatusConflict {
		t.Fatalf("non-pending approve status = %d, want 409 (body %s)", againApprove.status, againApprove.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'org.creation.request.approve' AND result = 'failed' AND meta->>'reason' = 'not_pending'`); n == 0 {
		t.Error("non-pending approve wrote no failed audit")
	}

	// The user now sees the org in /api/me/orgs as owner.
	myOrgs := assertStatus(t, userEnv.do(t, http.MethodGet, "/api/me/orgs", "", nil), http.StatusOK)
	foundOrg := false
	for _, raw := range arrayField(t, myOrgs, "items") {
		item := raw.(map[string]any)
		if item["id"] == orgID {
			foundOrg = true
			if item["role"] != "owner" || item["seatLimit"] != float64(5) || item["seatsUsed"] != float64(1) {
				t.Errorf("my org summary = %v", item)
			}
		}
	}
	if !foundOrg {
		t.Fatalf("approved org not in /api/me/orgs: %s", myOrgs)
	}

	// Reject flow: submit another request for a second user; reject requires reason.
	rejectUser := "ocrer" + suffix
	rejectPass := "org reject password 123"
	rejectID := seedAccount(t, pool, accountSeed{Username: rejectUser, Password: rejectPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, rejectID)
	_ = rejectID
	rejectEnv := newTestEnv(t, pool, nil)
	loginOK(t, rejectEnv, rejectUser, rejectPass)
	req3 := assertStatus(t, rejectEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{"name": "被拒组织"}), nil), http.StatusOK)
	req3ID := stringField(t, objectField(t, req3, "request"), "id")
	noReason := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req3ID+"/reject", `{}`, nil)
	if noReason.status != http.StatusBadRequest && noReason.status != http.StatusUnprocessableEntity {
		t.Fatalf("reject without reason status = %d, want 400/422 (body %s)", noReason.status, noReason.body)
	}
	blankReason := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req3ID+"/reject", mustJSON(t, map[string]any{"reason": "   "}), nil)
	if blankReason.status != http.StatusBadRequest {
		t.Fatalf("blank reject reason status = %d, want 400 (body %s)", blankReason.status, blankReason.body)
	}
	rej := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req3ID+"/reject", mustJSON(t, map[string]any{"reason": "资料不完整"}), nil), http.StatusOK)
	rejReq := objectField(t, rej, "request")
	if rejReq["status"] != "rejected" || rejReq["rejectReason"] != "资料不完整" || rejReq["orgId"] != nil {
		t.Errorf("rejected request = %v", rejReq)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM orgs WHERE name = '被拒组织'`); n != 0 {
		t.Errorf("rejected request created orgs = %d, want 0", n)
	}
	// Non-pending reject -> 409.
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+req3ID+"/reject", mustJSON(t, map[string]any{"reason": "again"}), nil); res.status != http.StatusConflict {
		t.Errorf("non-pending reject status = %d, want 409 (body %s)", res.status, res.body)
	}

	// Admin direct create: owner must be an active external human; seat_limit default 5.
	directOwnerName := "ocrd" + suffix
	directOwnerID := seedAccount(t, pool, accountSeed{Username: directOwnerName, Password: rejectPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, directOwnerID)
	direct := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs", mustJSON(t, map[string]any{
		"name": "直接创建组织", "ownerAccountId": directOwnerID,
	}), nil), http.StatusOK)
	directOrgID := stringField(t, direct, "id")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, directOrgID)
	})
	if direct["seatLimit"] != float64(5) || direct["role"] != "owner" {
		t.Errorf("direct org summary = %v", direct)
	}
	// Invalid owner (internal account) -> 400.
	internalOwner := seedAccount(t, pool, accountSeed{Username: "ocrx" + suffix, Password: rejectPass, Realm: "internal"})
	badOwner := adminEnv.do(t, http.MethodPost, "/api/admin/orgs", mustJSON(t, map[string]any{
		"name": "非法组织", "ownerAccountId": internalOwner,
	}), nil)
	if badOwner.status != http.StatusBadRequest {
		t.Errorf("internal owner direct create status = %d, want 400 (body %s)", badOwner.status, badOwner.body)
	}
	// /me sees no mailbox and 0 requests for a fresh external account.
	freshEnv := newTestEnv(t, pool, nil)
	loginOK(t, freshEnv, directOwnerName, rejectPass)
	freshMe := decode(t, freshEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	freshAcct := freshMe["account"].(map[string]any)
	if freshAcct["orgCount"] != float64(1) || freshAcct["orgRequestCount"] != float64(0) || freshAcct["workMailbox"] != nil {
		t.Errorf("direct owner /me fields = orgCount %v count %v mailbox %v", freshAcct["orgCount"], freshAcct["orgRequestCount"], freshAcct["workMailbox"])
	}
}

// ---------------------------------------------------------------------------
// /me workMailbox (internal active mailbox)
// ---------------------------------------------------------------------------

func TestMeWorkMailboxField(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "wmb" + suffix
	password := "work mailbox field 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password, Realm: "internal"})
	loginOK(t, env, username, password)

	meNoBox := decode(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil).body)["account"].(map[string]any)
	if meNoBox["workMailbox"] != nil {
		t.Errorf("workMailbox without mailbox = %v, want null", meNoBox["workMailbox"])
	}
	if _, present := meNoBox["workMailbox"]; !present {
		t.Error("workMailbox key missing from /me account")
	}

	// Seed an active mailbox for the account.
	address := "wmb" + suffix + "@fde2e.com"
	local := "wmb" + suffix
	var mailboxID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, display_name, status, quota_bytes, provider_account_id)
		VALUES ($1, $2, 'fde2e.com', 'account', $3::uuid, $4, 'active', 536870912, 'engine-x')
		RETURNING id::text`, address, local, accountID, username).Scan(&mailboxID); err != nil {
		t.Fatalf("seed active mailbox: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM mailboxes WHERE id = $1::uuid`, mailboxID) })
	meBox := decode(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil).body)["account"].(map[string]any)
	if meBox["workMailbox"] != address {
		t.Errorf("workMailbox = %v, want %s", meBox["workMailbox"], address)
	}
	// Suspending the mailbox hides it again.
	if _, err := pool.Exec(context.Background(), `UPDATE mailboxes SET status='suspended' WHERE id=$1::uuid`, mailboxID); err != nil {
		t.Fatalf("suspend mailbox: %v", err)
	}
	meSusp := decode(t, env.do(t, http.MethodGet, "/api/auth/me", "", nil).body)["account"].(map[string]any)
	if meSusp["workMailbox"] != nil {
		t.Errorf("workMailbox when suspended = %v, want null", meSusp["workMailbox"])
	}
}

var _ = json.Marshal
var _ = fmt.Sprintf
var _ = url.Parse
