package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func tokenAPIMemberCreate(t *testing.T, env *testEnv, body string) httpResult {
	t.Helper()
	return env.do(t, http.MethodPost, "/api/token-api/members", body, nil)
}

func tokenAPIMemberLogin(t *testing.T, env *testEnv, body string) httpResult {
	t.Helper()
	return env.do(t, http.MethodPost, "/api/token-api/member/login", body, nil)
}

func tokenAPIMemberLoginBody(t *testing.T, identifier, password, deviceID, secret string) string {
	t.Helper()
	payload := map[string]any{
		"identifier": identifier, "password": password,
		"deviceId": deviceID, "deviceSecret": secret,
		"name": "Member Mac", "platform": "macOS", "appVersion": "0.1.0",
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func tokenAPIMemberRef(t *testing.T, member map[string]any) map[string]any {
	t.Helper()
	ref, ok := member["member"].(map[string]any)
	if !ok {
		t.Fatalf("member object missing member ref: %v", member)
	}
	return ref
}

func wsMemberHello(t *testing.T, conn *websocket.Conn, memberToken, deviceID, secret, name, platform string) {
	t.Helper()
	wsSend(t, conn, map[string]any{
		"type": "hello", "memberToken": memberToken, "deviceId": deviceID, "deviceSecret": secret,
		"name": name, "platform": platform, "appVersion": "0.1.0",
	})
}

func wsReadCloseStatus(t *testing.T, conn *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, _, err := conn.Read(ctx)
		if err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// seedOrgForMember creates an active organization owned by ownerID with
// memberID as an active external human member (replaces the legacy
// parent_id sub-account fixture).
func seedOrgForMember(t *testing.T, pool *pgxpool.Pool, ownerID, memberID string) string {
	t.Helper()
	var orgID string
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin org tx: %v", err)
	}
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO orgs (name, owner_account_id) VALUES ($1, $2::uuid) RETURNING id::text`,
		"Org "+randomSuffix(t), ownerID).Scan(&orgID); err != nil {
		_ = tx.Rollback(context.Background())
		t.Fatalf("insert org: %v", err)
	}
	if _, err := tx.Exec(context.Background(),
		`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'member')`,
		orgID, ownerID, memberID); err != nil {
		_ = tx.Rollback(context.Background())
		t.Fatalf("insert org members: %v", err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID)
	})
	return orgID
}

// seedMemberAccount creates an external organization member account owned by
// parentID's organization (replaces the legacy kind=sub fixture).
func seedMemberAccount(t *testing.T, pool *pgxpool.Pool, username, password, parentID string) string {
	t.Helper()
	id := seedAccountWithDefaults(t, pool, accountSeed{
		Username: username, Password: password, Realm: "external",
	})
	// The owner must be an external account to own an organization; convert the
	// seeded owner lazily when the first member is added.
	var realm string
	if err := pool.QueryRow(context.Background(), `SELECT realm FROM accounts WHERE id = $1::uuid`, parentID).Scan(&realm); err != nil {
		t.Fatalf("load owner realm: %v", err)
	}
	if realm != "external" {
		if _, err := pool.Exec(context.Background(),
			`UPDATE accounts SET realm = 'external' WHERE id = $1::uuid AND role <> 'admin' AND NOT EXISTS (SELECT 1 FROM mailboxes WHERE owner_account_id = $1::uuid AND status <> 'deleted')`, parentID); err != nil {
			t.Fatalf("convert owner to external: %v", err)
		}
	}
	seedOrgForMember(t, pool, parentID, id)
	return id
}

// ---------------------------------------------------------------------------
// governance: create/list/update/revoke/restore/delete/devices
// ---------------------------------------------------------------------------

func TestTokenAPIMembersGovernance(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "mo" + suffix
	ownerPass := "token api member owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})

	loginOK(t, env, ownerUser, ownerPass)

	// Non-admin can enable a sub account under themselves.
	subUser := "ms" + suffix
	subPass := "token api member sub 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)
	res := tokenAPIMemberCreate(t, env, `{"username":"`+strings.ToUpper(subUser)+`"}`)
	if res.status != http.StatusCreated {
		t.Fatalf("create member status = %d, body %s", res.status, res.body)
	}
	member := objectField(t, decode(t, res.body), "member")
	memberID := stringField(t, member, "id")
	ref := tokenAPIMemberRef(t, member)
	if ref["accountId"] != subID || ref["username"] != subUser {
		t.Fatalf("member ref = %v, want account %s/%s", ref, subID, subUser)
	}
	if stringField(t, member, "kind") != "member" || numberField(t, member, "maxDevices") != 3 {
		t.Fatalf("member kind/maxDevices = %v/%v, want member/3", member["kind"], member["maxDevices"])
	}
	if stringField(t, member, "codeMasked") == "" || regexp.MustCompile(`TK-[A-Z0-9]{4}-[A-Z0-9]{4}-[A-Z0-9]{4}-[A-Z0-9]{4}`).Match(res.body) {
		t.Fatalf("member response leaked a usable code: %s", res.body)
	}
	// Audit: metadata only, never code plaintext.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.member.create'`, ownerID); n != 1 {
		t.Fatalf("member create audit rows = %d, want 1", n)
	}
	// Duplicate (including revoked later) conflicts with readable 409.
	dup := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`)
	if dup.status != http.StatusConflict || decode(t, dup.body)["code"] != "E_CONFLICT" {
		t.Fatalf("duplicate member status = %d body %s, want 409 conflict", dup.status, dup.body)
	}

	// Cannot enable other people's sub, a personal account, or an unknown/other parent's child.
	otherUser := "mt" + suffix
	otherPass := "token api member other 123"
	otherID := seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: otherPass})
	otherSub := "mu" + suffix
	seedMemberAccount(t, pool, otherSub, otherPass, otherID)
	for _, body := range []string{
		`{"username":"` + otherUser + `"}`,
		`{"username":"` + otherSub + `"}`,
		`{"username":"nosuch` + suffix + `"}`,
	} {
		res := tokenAPIMemberCreate(t, env, body)
		if res.status != http.StatusForbidden && res.status != http.StatusBadRequest && res.status != http.StatusNotFound {
			t.Fatalf("forbidden member create %s status = %d body %s", body, res.status, res.body)
		}
		if res.status == http.StatusCreated {
			t.Fatalf("forbidden member create succeeded: %s", body)
		}
	}

	// List only kind=member; guest codes are excluded from members and vice versa.
	guestCode, guestPlain := tokenAPICreateCode(t, env, "guest", 3)
	guestID := stringField(t, guestCode, "id")
	list := env.do(t, http.MethodGet, "/api/token-api/members", "", nil)
	if list.status != http.StatusOK || !strings.Contains(string(list.body), memberID) || strings.Contains(string(list.body), guestID) {
		t.Fatalf("members list status = %d body %s", list.status, list.body)
	}
	codesList := env.do(t, http.MethodGet, "/api/token-api/codes", "", nil)
	if codesList.status != http.StatusOK || !strings.Contains(string(codesList.body), guestID) || strings.Contains(string(codesList.body), memberID) {
		t.Fatalf("codes list status = %d body %s", codesList.status, codesList.body)
	}

	// Get detail by member id; guest id on members endpoint is 404 and member id
	// on codes endpoints is 404.
	if res := env.do(t, http.MethodGet, "/api/token-api/members/"+guestID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("members get guest id status = %d, want 404", res.status)
	}
	if res := env.do(t, http.MethodGet, "/api/token-api/codes/"+memberID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("codes get member id status = %d, want 404", res.status)
	}
	// Reveal on a member row returns 400 E_VALIDATION with readable message.
	revMember := env.do(t, http.MethodPost, "/api/token-api/codes/"+memberID+"/reveal", "", nil)
	if revMember.status != http.StatusBadRequest || decode(t, revMember.body)["code"] != "E_VALIDATION" {
		t.Fatalf("reveal member status = %d body %s, want 400 E_VALIDATION", revMember.status, revMember.body)
	}
	if !strings.Contains(string(revMember.body), "成员账号没有授权码明文") {
		t.Fatalf("reveal member message = %s", revMember.body)
	}
	// Guest reveal still works (regression).
	if res := env.do(t, http.MethodPost, "/api/token-api/codes/"+guestID+"/reveal", "", nil); res.status != http.StatusOK ||
		stringField(t, decode(t, res.body), "plaintext") != guestPlain {
		t.Fatalf("guest reveal status = %d body %s", res.status, res.body)
	}

	// Update name and seats; lowering seats below bound devices conflicts after login.
	if res := env.do(t, http.MethodPatch, "/api/token-api/members/"+memberID, `{"name":"Alice","maxDevices":5}`, nil); res.status != http.StatusOK {
		t.Fatalf("update member status = %d body %s", res.status, res.body)
	}
	loginRes := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-device-0001", "member-secret-0001"))
	if loginRes.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", loginRes.status, loginRes.body)
	}
	if res := env.do(t, http.MethodPatch, "/api/token-api/members/"+memberID, `{"maxDevices":0}`, nil); res.status != http.StatusBadRequest {
		t.Fatalf("invalid seats status = %d body %s, want 400", res.status, res.body)
	}

	// Revoke -> login 403; restore -> login succeeds again.
	rev := env.do(t, http.MethodPost, "/api/token-api/members/"+memberID+"/revoke", "", nil)
	if rev.status != http.StatusOK || stringField(t, objectField(t, decode(t, rev.body), "member"), "status") != "revoked" {
		t.Fatalf("revoke member status = %d body %s", rev.status, rev.body)
	}
	blocked := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-device-0001", "member-secret-0001"))
	if blocked.status != http.StatusForbidden || !strings.Contains(string(blocked.body), "尚未启用 Token API 或已注销") {
		t.Fatalf("login after revoke status = %d body %s, want 403 readable", blocked.status, blocked.body)
	}
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusConflict {
		t.Fatalf("create after revoke status = %d body %s, want 409 (row still exists)", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/token-api/members/"+memberID+"/restore", "", nil); res.status != http.StatusOK {
		t.Fatalf("restore member status = %d body %s", res.status, res.body)
	}

	// Device unbind removes the device seat.
	if res := env.do(t, http.MethodDelete, "/api/token-api/members/"+memberID+"/devices/member-device-0001", "", nil); res.status != http.StatusOK {
		t.Fatalf("unbind member device status = %d body %s", res.status, res.body)
	}
	detail := objectField(t, decode(t, env.do(t, http.MethodGet, "/api/token-api/members/"+memberID, "", nil).body), "member")
	if numberField(t, detail, "deviceCount") != 0 {
		t.Fatalf("deviceCount after unbind = %v, want 0", detail["deviceCount"])
	}

	// Delete member; login now 403 and list no longer includes it.
	if res := env.do(t, http.MethodDelete, "/api/token-api/members/"+memberID, "", nil); res.status != http.StatusOK {
		t.Fatalf("delete member status = %d body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/token-api/members/"+memberID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("get deleted member status = %d, want 404", res.status)
	}
	if res := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-device-0001", "member-secret-0001")); res.status != http.StatusForbidden {
		t.Fatalf("login after delete status = %d body %s, want 403", res.status, res.body)
	}
}

func TestTokenAPIMembersAdminListAndIsolation(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "ma" + suffix
	ownerPass := "token api member admin 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)
	subUser := "mb" + suffix
	subPass := "token api member sub pass 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)
	created := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`","name":"Member B","maxDevices":2}`)
	if created.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", created.status, created.body)
	}
	memberID := stringField(t, objectField(t, decode(t, created.body), "member"), "id")

	// Another account sees nothing and is refused all=1.
	otherEnv := tokenAPIEnv(t, pool, nil)
	otherUser := "mc" + suffix
	otherPass := "token api other member 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: otherPass})
	loginOK(t, otherEnv, otherUser, otherPass)
	if res := otherEnv.do(t, http.MethodGet, "/api/token-api/members/"+memberID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-account member get status = %d, want 404", res.status)
	}
	if res := otherEnv.do(t, http.MethodPatch, "/api/token-api/members/"+memberID, `{"name":"x"}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-account member update status = %d, want 404", res.status)
	}
	if res := otherEnv.do(t, http.MethodDelete, "/api/token-api/members/"+memberID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-account member delete status = %d, want 404", res.status)
	}
	if res := otherEnv.do(t, http.MethodGet, "/api/token-api/members?all=1", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin all=1 status = %d, want 403", res.status)
	}
	// Cross-account create target is refused.
	if res := tokenAPIMemberCreate(t, otherEnv, `{"username":"`+subUser+`"}`); res.status != http.StatusForbidden {
		t.Fatalf("cross-account create target status = %d body %s, want 403", res.status, res.body)
	}

	// Admin can enable any active account and list all=1.
	adminUser := "md" + suffix
	adminPass := "token api admin member 123"
	seedAdminAccount(t, pool, adminUser, adminPass)
	adminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, adminEnv, adminUser, adminPass)
	personalUser := "me" + suffix
	personalPass := "token api personal member 123"
	personalID := seedAccountWithDefaults(t, pool, accountSeed{Username: personalUser, Password: personalPass})
	adminCreated := tokenAPIMemberCreate(t, adminEnv, `{"username":"`+personalUser+`"}`)
	if adminCreated.status != http.StatusCreated {
		t.Fatalf("admin create member status = %d body %s", adminCreated.status, adminCreated.body)
	}
	adminMember := objectField(t, decode(t, adminCreated.body), "member")
	if tokenAPIMemberRef(t, adminMember)["accountId"] != personalID {
		t.Fatalf("admin member ref = %v", adminMember["member"])
	}
	all := adminEnv.do(t, http.MethodGet, "/api/token-api/members?all=1", "", nil)
	if all.status != http.StatusOK || !strings.Contains(string(all.body), memberID) || !strings.Contains(string(all.body), stringField(t, adminMember, "id")) {
		t.Fatalf("admin all=1 status = %d body %s", all.status, all.body)
	}
	// Banned account cannot be enabled.
	bannedUser := "mf" + suffix
	bannedID := seedAccountWithDefaults(t, pool, accountSeed{Username: bannedUser, Password: "token api banned member 123", Status: "banned"})
	_ = bannedID
	if res := tokenAPIMemberCreate(t, adminEnv, `{"username":"`+bannedUser+`"}`); res.status != http.StatusBadRequest {
		t.Fatalf("banned target create status = %d body %s, want 400", res.status, res.body)
	}
	_ = subID
}

// ---------------------------------------------------------------------------
// member login security semantics
// ---------------------------------------------------------------------------

func TestTokenAPIMemberLoginSecurity(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "ml" + suffix
	ownerPass := "token api member login owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)

	subUser := "mn" + suffix
	subPass := "token api member login sub 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)

	// Not enabled yet -> password succeeds but 403 readable; no token row created.
	before := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0001", "member-login-sec-0001"))
	if before.status != http.StatusForbidden {
		t.Fatalf("login before enable status = %d body %s, want 403", before.status, before.body)
	}
	if !strings.Contains(string(before.body), "尚未启用 Token API 或已注销") {
		t.Fatalf("login before enable message = %s", before.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id = $1::uuid`, subID); n != 0 {
		t.Fatalf("member token rows before enable = %d, want 0", n)
	}

	// Enable with 2 seats (default). Wrong password / unknown account are 401.
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", res.status, res.body)
	}
	wrong := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, "wrong password 000", "member-login-dev-0001", "member-login-sec-0001"))
	if wrong.status != http.StatusUnauthorized || decode(t, wrong.body)["code"] != "E_INVALID_CREDENTIALS" {
		t.Fatalf("wrong password status = %d body %s, want 401 E_INVALID_CREDENTIALS", wrong.status, wrong.body)
	}
	unknown := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, "nouser"+suffix, subPass, "member-login-dev-0001", "member-login-sec-0001"))
	if unknown.status != http.StatusUnauthorized || decode(t, unknown.body)["code"] != "E_INVALID_CREDENTIALS" {
		t.Fatalf("unknown account status = %d body %s, want 401 E_INVALID_CREDENTIALS", unknown.status, unknown.body)
	}

	// Success: hm_ token returned once, stored only as sha256, 30 day TTL, audit metadata only.
	ok := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0001", "member-login-sec-0001"))
	if ok.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", ok.status, ok.body)
	}
	if !strings.Contains(ok.header.Get("Cache-Control"), "no-store") {
		t.Fatalf("member login Cache-Control = %q, want no-store", ok.header.Get("Cache-Control"))
	}
	payload := decode(t, ok.body)
	tokenPlain, _ := payload["token"].(string)
	if !strings.HasPrefix(tokenPlain, "hm_") || len(tokenPlain) < 20 {
		t.Fatalf("member token = %q, want hm_...", tokenPlain)
	}
	expiresAt, _ := payload["expiresAt"].(string)
	parsed, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil || parsed.Before(time.Now().Add(29*24*time.Hour)) || parsed.After(time.Now().Add(31*24*time.Hour)) {
		t.Fatalf("expiresAt = %q, want ~30 days", expiresAt)
	}
	access := objectField(t, payload, "access")
	if stringField(t, access, "kind") != "member" || tokenAPIMemberRef(t, access)["accountId"] != subID {
		t.Fatalf("login access = %v", access)
	}
	accessID := stringField(t, access, "id")
	var storedHash string
	if err := pool.QueryRow(context.Background(), `
SELECT token_hash FROM token_api_member_tokens WHERE access_id = $1::uuid AND device_id = 'member-login-dev-0001'`, accessID).Scan(&storedHash); err != nil {
		t.Fatalf("load member token: %v", err)
	}
	if storedHash == tokenPlain || storedHash != sha256HexOf(tokenPlain) {
		t.Fatalf("stored token_hash = %q, want sha256(token)", storedHash)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.member.login'`, subID); n != 1 {
		t.Fatalf("member login audit rows = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.member.login' AND meta::text LIKE $2`, subID, "%"+tokenPlain+"%"); n != 0 {
		t.Fatalf("audit meta leaked token plaintext")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.member.login' AND meta::text LIKE $2`, subID, "%"+subPass+"%"); n != 0 {
		t.Fatalf("audit meta leaked password")
	}

	// Re-login same device replaces the token row (still one row).
	ok2 := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0001", "member-login-sec-0001"))
	if ok2.status != http.StatusOK {
		t.Fatalf("re-login status = %d body %s", ok2.status, ok2.body)
	}
	token2 := stringField(t, decode(t, ok2.body), "token")
	if token2 == tokenPlain {
		t.Fatal("re-login reused the previous token plaintext")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE access_id = $1::uuid AND device_id = 'member-login-dev-0001'`, accessID); n != 1 {
		t.Fatalf("member token rows after re-login = %d, want 1", n)
	}

	// Same deviceId with wrong secret is rejected (device binds the identity).
	badSecret := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0001", "different-secret-999"))
	if badSecret.status != http.StatusForbidden {
		t.Fatalf("wrong deviceSecret status = %d body %s, want 403", badSecret.status, badSecret.body)
	}

	// Device limit: second device refused with readable 409 conflict.
	limitBody := tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0002", "member-login-sec-0002")
	// Lower seats to 1 first.
	patch := env.do(t, http.MethodPatch, "/api/token-api/members/"+accessID, `{"maxDevices":1}`, nil)
	if patch.status != http.StatusOK {
		t.Fatalf("patch member seats status = %d body %s", patch.status, patch.body)
	}
	limit := tokenAPIMemberLogin(t, env, limitBody)
	if limit.status != http.StatusConflict || decode(t, limit.body)["code"] != "E_CONFLICT" {
		t.Fatalf("device limit login status = %d body %s, want 409 E_CONFLICT", limit.status, limit.body)
	}
	if !strings.Contains(string(limit.body), "设备席位已满") {
		t.Fatalf("device limit message = %s", limit.body)
	}
	// Raise back to 3 for the remaining checks.
	if res := env.do(t, http.MethodPatch, "/api/token-api/members/"+accessID, `{"maxDevices":3}`, nil); res.status != http.StatusOK {
		t.Fatalf("patch member seats back status = %d body %s", res.status, res.body)
	}

	// Banned member account shares the credential-failure 401.
	bannedUser := "mo" + suffix
	bannedPass := "token api banned member login 123"
	seedMemberAccount(t, pool, bannedUser, bannedPass, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+bannedUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create banned member status = %d body %s", res.status, res.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET status = 'banned' WHERE username = $1`, bannedUser); err != nil {
		t.Fatalf("ban member account: %v", err)
	}
	banned := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, bannedUser, bannedPass, "member-login-dev-0003", "member-login-sec-0003"))
	if banned.status != http.StatusUnauthorized && banned.status != http.StatusForbidden {
		t.Fatalf("banned login status = %d body %s, want 401/403", banned.status, banned.body)
	}

	// mustChangePassword rejects with E_PASSWORD_CHANGE_REQUIRED.
	firstUser := "mp" + suffix
	firstPass := "token api first login 123"
	seedMemberAccount(t, pool, firstUser, firstPass, ownerID)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = true WHERE id = (SELECT id FROM accounts WHERE username = $1)`, firstUser); err != nil {
		t.Fatalf("flag must change: %v", err)
	}
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+firstUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create must-change member status = %d body %s", res.status, res.body)
	}
	must := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, firstUser, firstPass, "member-login-dev-0004", "member-login-sec-0004"))
	if must.status != http.StatusForbidden || decode(t, must.body)["code"] != "E_PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("mustChangePassword status = %d body %s, want 403 E_PASSWORD_CHANGE_REQUIRED", must.status, must.body)
	}
	if !strings.Contains(string(must.body), "account.fde2e.com") || strings.Contains(string(must.body), "Hive 网页") {
		t.Fatalf("mustChangePassword message = %s, want account.fde2e.com without hardcoded Hive wording", must.body)
	}

	// Expired initial password is rejected with E_INITIAL_PASSWORD_EXPIRED.
	expiredUser := "mq" + suffix
	expiredPass := "token api expired login 123"
	past := time.Now().Add(-time.Hour)
	seedMemberAccount(t, pool, expiredUser, expiredPass, ownerID)
	if _, err := pool.Exec(context.Background(), `UPDATE credentials SET expires_at = $2 WHERE account_id = (SELECT id FROM accounts WHERE username = $1)`, expiredUser, past); err != nil {
		t.Fatalf("expire credential: %v", err)
	}
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+expiredUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create expired member status = %d body %s", res.status, res.body)
	}
	expired := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, expiredUser, expiredPass, "member-login-dev-0005", "member-login-sec-0005"))
	if expired.status != http.StatusForbidden || decode(t, expired.body)["code"] != "E_INITIAL_PASSWORD_EXPIRED" {
		t.Fatalf("expired credential status = %d body %s, want 403 E_INITIAL_PASSWORD_EXPIRED", expired.status, expired.body)
	}

	// Public route ignores session cookies: a fresh client with no session works.
	fresh := tokenAPIEnv(t, pool, nil)
	if res := tokenAPIMemberLogin(t, fresh, tokenAPIMemberLoginBody(t, subUser, subPass, "member-login-dev-0001", "member-login-sec-0001")); res.status != http.StatusOK {
		t.Fatalf("public member login without session status = %d body %s", res.status, res.body)
	}
}

// ---------------------------------------------------------------------------
// scopes
// ---------------------------------------------------------------------------

func TestTokenAPIMembersScopes(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "mv" + suffix
	ownerPass := "token api member scope 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)
	subUser := "mw" + suffix
	subPass := "token api member scope sub 123"
	seedMemberAccount(t, pool, subUser, subPass, ownerID)
	readToken := tokenAPIToken(t, env, "tokenapi:read")
	writeToken := tokenAPIToken(t, env, "tokenapi:write")

	// Anonymous management endpoints are session-gated.
	anon := tokenAPIEnv(t, pool, nil)
	if res := anon.do(t, http.MethodGet, "/api/token-api/members", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous members list status = %d, want 401", res.status)
	}
	if res := anon.do(t, http.MethodPost, "/api/token-api/members", `{"username":"`+subUser+`"}`, nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous members create status = %d, want 401", res.status)
	}
	// Read only: list ok, create 403.
	if res := doBearer(t, env, http.MethodGet, "/api/token-api/members", "", readToken); res.status != http.StatusOK {
		t.Fatalf("read PAT members list status = %d body %s", res.status, res.body)
	}
	if res := doBearer(t, env, http.MethodPost, "/api/token-api/members", `{"username":"`+subUser+`"}`, readToken); res.status != http.StatusForbidden {
		t.Fatalf("read PAT members create status = %d body %s, want 403", res.status, res.body)
	}
	// Write only: list 403, create allowed.
	if res := doBearer(t, env, http.MethodGet, "/api/token-api/members", "", writeToken); res.status != http.StatusForbidden {
		t.Fatalf("write PAT members list status = %d body %s, want 403", res.status, res.body)
	}
	created := doBearer(t, env, http.MethodPost, "/api/token-api/members", `{"username":"`+subUser+`"}`, writeToken)
	if created.status != http.StatusCreated {
		t.Fatalf("write PAT members create status = %d body %s", created.status, created.body)
	}
	memberID := stringField(t, objectField(t, decode(t, created.body), "member"), "id")
	// A write PAT self-service token cannot use all=1 to cross accounts.
	if res := doBearer(t, env, http.MethodGet, "/api/token-api/members?all=1", "", readToken); res.status != http.StatusForbidden {
		t.Fatalf("PAT all=1 status = %d body %s, want 403", res.status, res.body)
	}
	// Write PAT cannot update/create members outside its own account (self-service PAT
	// is never admin console) -> cross-account create target is 403.
	otherUser := "mx" + suffix
	otherID := seedAccountWithDefaults(t, pool, accountSeed{Username: otherUser, Password: "token api member scope other 123"})
	_ = otherID
	if res := doBearer(t, env, http.MethodPost, "/api/token-api/members", `{"username":"`+ownerUser+`"}`, writeToken); res.status != http.StatusCreated {
		t.Fatalf("PAT create self (org owner) status = %d body %s, want 201", res.status, res.body)
	}
	// Member login is public and does not need any scope.
	sub := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-scope-dev-0001", "member-scope-sec-0001"))
	if sub.status != http.StatusOK {
		t.Fatalf("member login public status = %d body %s", sub.status, sub.body)
	}
	// Member management mutation with read PAT is 403.
	if res := doBearer(t, env, http.MethodPost, "/api/token-api/members/"+memberID+"/revoke", "", readToken); res.status != http.StatusForbidden {
		t.Fatalf("read PAT member revoke status = %d body %s, want 403", res.status, res.body)
	}
}

// ---------------------------------------------------------------------------
// template apply to member + WS full lifecycle
// ---------------------------------------------------------------------------

func TestTokenAPIMemberTemplateApplyAndWS(t *testing.T) {
	pool := requireDatabase(t)
	magpieSrv := fakeMagpieServer(t, "sk-magpie-key-…aaaaaa")
	env := tokenAPIEnv(t, pool, func(c *httpapi.Config) {
		c.Magpie = magpie.New(magpieSrv.URL, "web-key")
	})
	suffix := randomSuffix(t)
	ownerUser := "my" + suffix
	ownerPass := "token api member ws owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)

	subUser := "mz" + suffix
	subPass := "token api member ws sub 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)

	// Create member, template, and a guest code to verify independent params.
	created := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`)
	if created.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", created.status, created.body)
	}
	memberID := stringField(t, objectField(t, decode(t, created.body), "member"), "id")
	tpl := tokenAPICreateTemplate(t, env, "成员模板")
	tplID := stringField(t, tpl, "id")
	guestCode, _ := tokenAPICreateCode(t, env, "guest code", 3)
	guestID := stringField(t, guestCode, "id")
	apply := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": guestID, "params": map[string]string{"apiKey": "sk-magpie-key-bbb-bbbbbb"}},
		{"codeId": memberID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	})
	if apply.status != http.StatusOK {
		t.Fatalf("apply template status = %d body %s", apply.status, apply.body)
	}
	if numberField(t, decode(t, apply.body), "count") != 2 {
		t.Fatalf("apply count = %v, want 2", decode(t, apply.body)["count"])
	}
	memberDetail := objectField(t, decode(t, env.do(t, http.MethodGet, "/api/token-api/members/"+memberID, "", nil).body), "member")
	if tplRef, ok := memberDetail["template"].(map[string]any); !ok || tplRef["id"] != tplID {
		t.Fatalf("member template = %v, want %s", memberDetail["template"], tplID)
	}
	// Independent API keys: WS config + usage/service resolve the member's key.
	login := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-ws-dev-0001", "member-ws-sec-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", login.status, login.body)
	}
	memberToken := stringField(t, decode(t, login.body), "token")

	connA := wsDial(t, env)
	wsMemberHello(t, connA, memberToken, "member-ws-dev-0001", "member-ws-sec-0001", "Member Mac", "macOS")
	welcome := wsReadType(t, connA, "welcome")
	data := welcome["data"].(map[string]any)
	if data["kind"] != "member" {
		t.Fatalf("welcome kind = %v, want member", data["kind"])
	}
	memberRef, ok := data["member"].(map[string]any)
	if !ok || memberRef["accountId"] != subID || memberRef["username"] != subUser {
		t.Fatalf("welcome member = %v, want %s/%s", data["member"], subID, subUser)
	}
	codeRef := data["code"].(map[string]any)
	if codeRef["id"] != memberID {
		t.Fatalf("welcome code = %v, want access id %s", codeRef, memberID)
	}
	cfg := data["config"].(map[string]any)
	if cfg["apiKey"] != "sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("member welcome config apiKey = %v", cfg["apiKey"])
	}
	seats := data["seats"].(map[string]any)
	if numberField(t, seats, "maxDevices") != 3 || numberField(t, seats, "used") != 1 {
		t.Fatalf("member welcome seats = %v, want 3/1", seats)
	}
	devices := seats["devices"].([]any)
	if len(devices) != 1 || devices[0].(map[string]any)["self"] != true {
		t.Fatalf("member welcome devices = %v", devices)
	}

	// Second device logs in via REST and connects over WS; A gets seats broadcast.
	loginB := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-ws-dev-0002", "member-ws-sec-0002"))
	if loginB.status != http.StatusOK {
		t.Fatalf("member B login status = %d body %s", loginB.status, loginB.body)
	}
	memberTokenB := stringField(t, decode(t, loginB.body), "token")
	connB := wsDial(t, env)
	wsMemberHello(t, connB, memberTokenB, "member-ws-dev-0002", "member-ws-sec-0002", "Member Linux", "Linux")
	welcomeB := wsReadType(t, connB, "welcome")
	if seatsB := welcomeB["data"].(map[string]any)["seats"].(map[string]any); numberField(t, seatsB, "used") != 2 {
		t.Fatalf("B seats used = %v, want 2", seatsB["used"])
	}
	seatsEvent := wsReadType(t, connA, "seats")
	if numberField(t, seatsEvent["data"].(map[string]any), "used") != 2 {
		t.Fatalf("A seats broadcast = %v, want used=2", seatsEvent)
	}

	// Updating member seats broadcasts seats to online member devices.
	if res := env.do(t, http.MethodPatch, "/api/token-api/members/"+memberID, `{"maxDevices":5}`, nil); res.status != http.StatusOK {
		t.Fatalf("patch member seats status = %d body %s", res.status, res.body)
	}
	seatsAfterPatch := wsReadType(t, connA, "seats")
	if numberField(t, seatsAfterPatch["data"].(map[string]any), "maxDevices") != 5 {
		t.Fatalf("seats after patch = %v, want maxDevices=5", seatsAfterPatch)
	}

	// Wrong deviceSecret on WS is rejected (never bypasses the secret check).
	connBadSecret := wsDial(t, env)
	wsMemberHello(t, connBadSecret, memberToken, "member-ws-dev-0001", "wrong-member-secret-x", "Fake", "macOS")
	badSecretMsg := wsReadType(t, connBadSecret, "error")
	if badSecretMsg["error"].(map[string]any)["code"] != "invalid_device_secret" {
		t.Fatalf("bad member secret error = %v, want invalid_device_secret", badSecretMsg)
	}
	// Device mismatch: token belongs to dev-0001 but hello says dev-0002.
	connMismatch := wsDial(t, env)
	wsMemberHello(t, connMismatch, memberToken, "member-ws-dev-0002", "member-ws-sec-0002", "Fake", "macOS")
	mismatchMsg := wsReadType(t, connMismatch, "error")
	if mismatchMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("device mismatch error = %v, want invalid_member_token", mismatchMsg)
	}
	// Forged/expired tokens are rejected.
	connForged := wsDial(t, env)
	wsMemberHello(t, connForged, "hm_forged_token_value_000000000000000000000000000", "member-ws-dev-0001", "member-ws-sec-0001", "Fake", "macOS")
	forgedMsg := wsReadType(t, connForged, "error")
	if forgedMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("forged token error = %v, want invalid_member_token", forgedMsg)
	}
	if _, err := pool.Exec(context.Background(), `
UPDATE token_api_member_tokens SET expires_at = now() - interval '1 minute'
WHERE access_id = $1::uuid AND device_id = 'member-ws-dev-0002'`, memberID); err != nil {
		t.Fatalf("expire member token: %v", err)
	}
	connExpired := wsDial(t, env)
	wsMemberHello(t, connExpired, memberTokenB, "member-ws-dev-0002", "member-ws-sec-0002", "Expired", "Linux")
	expiredMsg := wsReadType(t, connExpired, "error")
	if expiredMsg["error"].(map[string]any)["code"] != "invalid_member_token" || !strings.Contains(string(expiredMsg["error"].(map[string]any)["message"].(string)), "过期") {
		t.Fatalf("expired token error = %v, want invalid_member_token readable", expiredMsg)
	}

	// Service + usage queries use the member access template API key.
	wsSend(t, connA, map[string]any{"type": "service.query", "id": "ms1"})
	serviceMsg := wsReadType(t, connA, "service.result")
	if serviceMsg["id"] != "ms1" || serviceMsg["data"].(map[string]any)["name"] != "token-api-test" {
		t.Fatalf("member service result = %v", serviceMsg)
	}
	wsSend(t, connA, map[string]any{
		"type": "usage.query", "id": "mu1",
		"params": map[string]any{"period": "24h"},
	})
	usageMsg := wsReadType(t, connA, "usage.result")
	usageData := usageMsg["data"].(map[string]any)
	if usageMsg["id"] != "mu1" || usageData["period"] != "last:24h" {
		t.Fatalf("member usage result = %v", usageMsg)
	}

	// Template update pushes config to the online member device.
	updatedBody := strings.Replace(tokenAPITemplateBody, "28444", "28445", 1)
	if res := env.do(t, http.MethodPut, "/api/token-api/templates/"+tplID,
		`{"body":`+mustJSONString(updatedBody)+`}`, nil); res.status != http.StatusOK {
		t.Fatalf("update template status = %d body %s", res.status, res.body)
	}
	cfgEvent := wsReadType(t, connA, "config")
	if cfgEvent["data"].(map[string]any)["config"].(map[string]any)["apiKey"] != "sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("member config push = %v", cfgEvent)
	}
	// Re-apply template with new key pushes config too.
	if res := tokenAPIApply(t, env, tplID, []map[string]any{
		{"codeId": memberID, "params": map[string]string{"apiKey": "sk-magpie-key-aaa-aaaaaa"}},
	}); res.status != http.StatusOK {
		t.Fatalf("re-apply member template status = %d body %s", res.status, res.body)
	}
	_ = wsReadType(t, connA, "config")

	// Revoke member access closes A with revoked frame + 4001.
	rev := env.do(t, http.MethodPost, "/api/token-api/members/"+memberID+"/revoke", "", nil)
	if rev.status != http.StatusOK {
		t.Fatalf("revoke member status = %d body %s", rev.status, rev.body)
	}
	revokedMsg := wsReadType(t, connA, "revoked")
	if revokedMsg["type"] != "revoked" {
		t.Fatalf("member revoked frame = %v", revokedMsg)
	}
	if status := wsReadCloseStatus(t, connA); status != 4001 {
		t.Fatalf("member revoke close status = %v, want 4001", status)
	}
	// Reconnect with the old memberToken after revoke reports member_revoked.
	connRevoked := wsDial(t, env)
	wsMemberHello(t, connRevoked, memberToken, "member-ws-dev-0001", "member-ws-sec-0001", "Member Mac", "macOS")
	revErr := wsReadType(t, connRevoked, "error")
	if revErr["error"].(map[string]any)["code"] != "member_revoked" {
		t.Fatalf("member revoked reconnect error = %v, want member_revoked", revErr)
	}

	// Restore, reconnect, then unbind device A: A gets unbound + 4003.
	if res := env.do(t, http.MethodPost, "/api/token-api/members/"+memberID+"/restore", "", nil); res.status != http.StatusOK {
		t.Fatalf("restore member status = %d body %s", res.status, res.body)
	}
	// Re-login A to refresh its token after revoke/restore (same device).
	loginA2 := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-ws-dev-0001", "member-ws-sec-0001"))
	if loginA2.status != http.StatusOK {
		t.Fatalf("member re-login status = %d body %s", loginA2.status, loginA2.body)
	}
	memberTokenA2 := stringField(t, decode(t, loginA2.body), "token")
	connA2 := wsDial(t, env)
	wsMemberHello(t, connA2, memberTokenA2, "member-ws-dev-0001", "member-ws-sec-0001", "Member Mac", "macOS")
	_ = wsReadType(t, connA2, "welcome")
	// B's token was expired above; log B in again to observe unbind broadcast later.
	loginB2 := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "member-ws-dev-0002", "member-ws-sec-0002"))
	if loginB2.status != http.StatusOK {
		t.Fatalf("member B re-login status = %d body %s", loginB2.status, loginB2.body)
	}
	connB2 := wsDial(t, env)
	wsMemberHello(t, connB2, stringField(t, decode(t, loginB2.body), "token"), "member-ws-dev-0002", "member-ws-sec-0002", "Member Linux", "Linux")
	_ = wsReadType(t, connB2, "welcome")
	if res := env.do(t, http.MethodDelete, "/api/token-api/members/"+memberID+"/devices/member-ws-dev-0001", "", nil); res.status != http.StatusOK {
		t.Fatalf("unbind member device status = %d body %s", res.status, res.body)
	}
	unbound := wsReadType(t, connA2, "unbound")
	if unbound["type"] != "unbound" {
		t.Fatalf("member unbound frame = %v", unbound)
	}
	if status := wsReadCloseStatus(t, connA2); status != 4003 {
		t.Fatalf("member unbind close status = %v, want 4003", status)
	}
	seatsAfterUnbind := wsReadType(t, connB2, "seats")
	if numberField(t, seatsAfterUnbind["data"].(map[string]any), "used") != 1 {
		t.Fatalf("seats after member unbind = %v, want used=1", seatsAfterUnbind)
	}

	// Banning the member account closes the online member session and refuses new ones.
	adminUser := "mba" + suffix
	adminPass := "token api member ban admin 123"
	seedAdminAccount(t, pool, adminUser, adminPass)
	loginOK(t, env, adminUser, adminPass)
	ban := env.do(t, http.MethodPost, "/api/admin/accounts/"+subID+"/ban", `{"reason":"member ban test"}`, nil)
	if ban.status != http.StatusOK {
		t.Fatalf("ban member account status = %d body %s", ban.status, ban.body)
	}
	banMsg := wsReadType(t, connB2, "error")
	if banMsg["error"].(map[string]any)["code"] != "account_banned" {
		t.Fatalf("member ban ws error = %v, want account_banned", banMsg)
	}
	_ = wsReadCloseStatus(t, connB2)
	connBanned := wsDial(t, env)
	wsMemberHello(t, connBanned, stringField(t, decode(t, loginB2.body), "token"), "member-ws-dev-0002", "member-ws-sec-0002", "Member Linux", "Linux")
	banErr := wsReadType(t, connBanned, "error")
	if banErr["error"].(map[string]any)["code"] != "account_banned" {
		t.Fatalf("banned member reconnect error = %v, want account_banned", banErr)
	}
}

// Guest authorization-code WS flow remains intact with the member DTO/WS changes
// (kind=guest, member=null, code branch still works).
func TestTokenAPIGuestRegression(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "mg" + suffix
	password := "token api guest regression 123"
	seedAccountWithDefaults(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	code, plaintext := tokenAPICreateCode(t, env, "guest regression", 3)
	if stringField(t, code, "kind") != "guest" || code["member"] != nil {
		t.Fatalf("guest code kind/member = %v/%v, want guest/null", code["kind"], code["member"])
	}
	conn := wsDial(t, env)
	wsHello(t, conn, plaintext, "guest-reg-dev-0001", "guest-reg-sec-0001", "Guest Mac", "macOS")
	welcome := wsReadType(t, conn, "welcome")
	data := welcome["data"].(map[string]any)
	if data["kind"] != "guest" {
		t.Fatalf("guest welcome kind = %v", data["kind"])
	}
	if _, ok := data["member"]; ok && data["member"] != nil {
		t.Fatalf("guest welcome member = %v, want absent/null", data["member"])
	}
}

// Password rotation (self change, admin reset, email reset) must invalidate
// hm_ member device tokens, close live member WebSockets, and reject stale
// device tokens on reconnect; the member can log in again with the new password.
func TestTokenAPIMemberCredentialRotationInvalidatesTokens(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	ownerUser := "mro" + suffix
	ownerPass := "token api rotation owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	env := tokenAPIEnv(t, pool, nil)
	loginOK(t, env, ownerUser, ownerPass)

	// --- path 1: member self change-password ---
	subUser := "mrc" + suffix
	subOld := "member rotate old 123"
	subNew := "member rotate new 456"
	subID := seedMemberAccount(t, pool, subUser, subOld, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create change-pw member status = %d body %s", res.status, res.body)
	}
	login := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subOld, "rot-dev-change-0001", "rot-sec-change-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", login.status, login.body)
	}
	token := stringField(t, decode(t, login.body), "token")
	conn := wsDial(t, env)
	wsMemberHello(t, conn, token, "rot-dev-change-0001", "rot-sec-change-0001", "Rot Mac", "macOS")
	_ = wsReadType(t, conn, "welcome")

	// Member logs into Hive web on the same server instance (one hub per API
	// process in production) and changes its password.
	if res := env.loginAs(t, subUser, subOld, "user"); res.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", res.status, res.body)
	}
	chg := env.do(t, http.MethodPost, "/api/auth/password",
		`{"oldPassword":"`+subOld+`","newPassword":"`+subNew+`"}`, nil)
	if chg.status != http.StatusOK {
		t.Fatalf("member change password status = %d body %s", chg.status, chg.body)
	}
	// Restore the owner session for the remaining admin operations below.
	if res := env.loginAs(t, ownerUser, ownerPass, "user"); res.status != http.StatusOK {
		t.Fatalf("owner login status = %d body %s", res.status, res.body)
	}
	// Live WebSocket receives invalid_member_token and closes.
	rotMsg := wsReadType(t, conn, "error")
	if rotMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("change-password ws error = %v, want invalid_member_token", rotMsg)
	}
	_ = wsReadCloseStatus(t, conn)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id = $1::uuid`, subID); n != 0 {
		t.Fatalf("member token rows after password change = %d, want 0", n)
	}
	// Old token can no longer bind WS.
	connStale := wsDial(t, env)
	wsMemberHello(t, connStale, token, "rot-dev-change-0001", "rot-sec-change-0001", "Rot Mac", "macOS")
	staleMsg := wsReadType(t, connStale, "error")
	if staleMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("stale token after password change error = %v", staleMsg)
	}
	// Re-login with the new password succeeds and issues a fresh token.
	relogin := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subNew, "rot-dev-change-0001", "rot-sec-change-0001"))
	if relogin.status != http.StatusOK {
		t.Fatalf("member re-login after change status = %d body %s", relogin.status, relogin.body)
	}
	connFresh := wsDial(t, env)
	wsMemberHello(t, connFresh, stringField(t, decode(t, relogin.body), "token"), "rot-dev-change-0001", "rot-sec-change-0001", "Rot Mac", "macOS")
	_ = wsReadType(t, connFresh, "welcome")

	// --- path 2: admin reset-initial-password ---
	sub2User := "mra" + suffix
	sub2Old := "member rotate admin 123"
	sub2ID := seedMemberAccount(t, pool, sub2User, sub2Old, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+sub2User+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create admin-reset member status = %d body %s", res.status, res.body)
	}
	login2 := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, sub2User, sub2Old, "rot-dev-admin-0001", "rot-sec-admin-0001"))
	if login2.status != http.StatusOK {
		t.Fatalf("member2 login status = %d body %s", login2.status, login2.body)
	}
	token2 := stringField(t, decode(t, login2.body), "token")
	conn2 := wsDial(t, env)
	wsMemberHello(t, conn2, token2, "rot-dev-admin-0001", "rot-sec-admin-0001", "Rot Admin", "macOS")
	_ = wsReadType(t, conn2, "welcome")
	_ = conn2
	adminUser := "mradm" + suffix
	adminPass := "token api rotation admin 123"
	seedAdminAccount(t, pool, adminUser, adminPass)
	adminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, adminEnv, adminUser, adminPass)
	// conn2 must live on the same API instance (one hub per process) that
	// performs the admin reset.
	_ = conn2.CloseNow()
	conn2 = wsDial(t, adminEnv)
	wsMemberHello(t, conn2, token2, "rot-dev-admin-0001", "rot-sec-admin-0001", "Rot Admin", "macOS")
	_ = wsReadType(t, conn2, "welcome")
	reset := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+sub2ID+"/reset-initial-password", "", nil)
	if reset.status != http.StatusOK {
		t.Fatalf("admin reset initial password status = %d body %s", reset.status, reset.body)
	}
	rotMsg2 := wsReadType(t, conn2, "error")
	if rotMsg2["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("admin reset ws error = %v, want invalid_member_token", rotMsg2)
	}
	_ = wsReadCloseStatus(t, conn2)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id = $1::uuid`, sub2ID); n != 0 {
		t.Fatalf("member2 token rows after admin reset = %d, want 0", n)
	}
	conn2Stale := wsDial(t, env)
	wsMemberHello(t, conn2Stale, token2, "rot-dev-admin-0001", "rot-sec-admin-0001", "Rot Admin", "macOS")
	stale2 := wsReadType(t, conn2Stale, "error")
	if stale2["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("stale token after admin reset error = %v", stale2)
	}

	// --- path 3: external member has no email identity (external realm is
	// barred from account_emails/mailboxes), so email reset is unreachable. ---
	mailer := &fakeSystemMailer{}
	mailEnv := newTestEnv(t, pool, func(c *httpapi.Config) {
		c.AuthSecret = testAuthSecret
		c.SystemMailer = mailer
	})
	if res := mailEnv.loginAs(t, ownerUser, ownerPass, "user"); res.status != http.StatusOK {
		t.Fatalf("owner login status = %d body %s", res.status, res.body)
	}
	sub3User := "mre" + suffix
	sub3Old := "member rotate email 123"
	sub3ID := seedMemberAccount(t, pool, sub3User, sub3Old, ownerID)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO account_emails (account_id, address, source, is_primary)
		VALUES ($1::uuid, $2, 'mailbox', true)`, sub3ID, sub3User+"@fde2e.com"); err == nil {
		t.Fatalf("seeding an active account_emails row on an external member succeeded, want constraint rejection")
	}
	if res := tokenAPIMemberCreate(t, mailEnv, `{"username":"`+sub3User+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", res.status, res.body)
	}
	start := mailEnv.do(t, http.MethodPost, "/api/auth/password/email/start",
		`{"email":"`+sub3User+`@fde2e.com"}`, nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("email reset start for external member status = %d body %s, want 202 (anti-enumeration)", start.status, start.body)
	}
	if mailer.count() != 0 {
		t.Fatalf("email reset delivered %d messages for external member, want 0", mailer.count())
	}

}

// The WS bind re-checks account-level gates even when the hm_ token row itself
// still exists and is not expired: must_change_password, an expired password
// credential, and a token created before the last password update are rejected.
func TestTokenAPIMemberWSBindRechecksCredentialGates(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "mgo" + suffix
	ownerPass := "token api gate owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)

	subUser := "mgs" + suffix
	subPass := "token api gate sub 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create gate member status = %d body %s", res.status, res.body)
	}
	login := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "gate-dev-0001", "gate-sec-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("gate member login status = %d body %s", login.status, login.body)
	}
	token := stringField(t, decode(t, login.body), "token")

	// must_change_password flips on after the token was issued.
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = true WHERE id = $1::uuid`, subID); err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}
	connMust := wsDial(t, env)
	wsMemberHello(t, connMust, token, "gate-dev-0001", "gate-sec-0001", "Gate", "macOS")
	mustMsg := wsReadType(t, connMust, "error")
	if mustMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("must_change_password bind error = %v", mustMsg)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = false WHERE id = $1::uuid`, subID); err != nil {
		t.Fatalf("clear must_change_password: %v", err)
	}

	// Password credential expired.
	if _, err := pool.Exec(context.Background(), `UPDATE credentials SET expires_at = now() - interval '1 minute' WHERE account_id = $1::uuid AND provider = 'password'`, subID); err != nil {
		t.Fatalf("expire credential: %v", err)
	}
	connExp := wsDial(t, env)
	wsMemberHello(t, connExp, token, "gate-dev-0001", "gate-sec-0001", "Gate", "macOS")
	expMsg := wsReadType(t, connExp, "error")
	if expMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("expired credential bind error = %v", expMsg)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE credentials SET expires_at = NULL WHERE account_id = $1::uuid AND provider = 'password'`, subID); err != nil {
		t.Fatalf("clear credential expiry: %v", err)
	}

	// Token created before the credential's updated_at (late-binding check).
	if _, err := pool.Exec(context.Background(), `UPDATE token_api_member_tokens SET created_at = now() - interval '2 hours' WHERE member_account_id = $1::uuid`, subID); err != nil {
		t.Fatalf("age token: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE credentials SET updated_at = now() - interval '1 hour' WHERE account_id = $1::uuid AND provider = 'password'`, subID); err != nil {
		t.Fatalf("backdate credential: %v", err)
	}
	connOld := wsDial(t, env)
	wsMemberHello(t, connOld, token, "gate-dev-0001", "gate-sec-0001", "Gate", "macOS")
	oldMsg := wsReadType(t, connOld, "error")
	if oldMsg["error"].(map[string]any)["code"] != "invalid_member_token" {
		t.Fatalf("pre-update token bind error = %v", oldMsg)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE credentials SET updated_at = now() - interval '3 hours' WHERE account_id = $1::uuid AND provider = 'password'`, subID); err != nil {
		t.Fatalf("restore credential timestamp: %v", err)
	}
	// Sanity: with the gates restored the same token still binds.
	connOK := wsDial(t, env)
	wsMemberHello(t, connOK, token, "gate-dev-0001", "gate-sec-0001", "Gate", "macOS")
	_ = wsReadType(t, connOK, "welcome")
}

// ---------------------------------------------------------------------------
// A-axis P0-1/P1-7 regressions: TokenAPI status gate matrix and org membership
// ---------------------------------------------------------------------------

func appStatusForTest(t *testing.T, pool *pgxpool.Pool, key string) string {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM applications WHERE key = $1`, key).Scan(&status); err != nil {
		t.Fatalf("load app status %s: %v", key, err)
	}
	return status
}

func restoreAppStatusForTest(t *testing.T, pool *pgxpool.Pool, key, status string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status = $2, updated_at = now() WHERE key = $1`, key, status)
	})
}

func TestTokenAPIAppStateGateMatrix(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	adminEnv, adminID := adminLoginEnv(t, pool, randomSuffix(t))
	_ = adminID
	suffix := randomSuffix(t)
	origStatus := appStatusForTest(t, pool, "tokenapi")
	restoreAppStatusForTest(t, pool, "tokenapi", origStatus)

	ownerUser := "sg" + suffix
	ownerPass := "token api state gate owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)
	subUser := "sgm" + suffix
	subPass := "token api state gate member 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", res.status, res.body)
	}
	// Guest authorization code created while public_on: the public_off stop must
	// also reject the guest WS handshake (not only member login).
	_, guestPlain := tokenAPICreateCode(t, env, "state gate guest", 3)
	// Member login before stop yields a device token used for the stopped member WS.
	preLogin := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0001", "sg-sec-0001"))
	if preLogin.status != http.StatusOK {
		t.Fatalf("pre-stop member login status = %d body %s", preLogin.status, preLogin.body)
	}
	memberToken := stringField(t, decode(t, preLogin.body), "token")

	// public_off: external member login and both WS handshakes are refused with
	// readable stop errors and failed audit facts.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "public_off"}), nil), http.StatusOK)
	stopped := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0001", "sg-sec-0001"))
	if stopped.status != http.StatusForbidden || !strings.Contains(string(stopped.body), "已停止服务") {
		t.Fatalf("public_off member login status = %d body %s, want 403 stop-service", stopped.status, stopped.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'app.access.denied' AND result = 'failed' AND meta->>'reason' = 'app_status_public_off' AND meta->>'scene' = 'member-login'`, subID); n == 0 {
		t.Error("public_off member login wrote no app.access.denied failed audit")
	}
	connGuestStopped := wsDial(t, env)
	wsHello(t, connGuestStopped, guestPlain, "sg-guest-dev-0001", "sg-guest-sec-0001", "Guest", "macOS")
	guestErr := wsReadType(t, connGuestStopped, "error")
	if guestErr["error"].(map[string]any)["code"] != "app_stopped" {
		t.Fatalf("public_off guest ws error = %v, want app_stopped", guestErr)
	}
	connMemberStopped := wsDial(t, env)
	wsMemberHello(t, connMemberStopped, memberToken, "sg-dev-0001", "sg-sec-0001", "Member", "macOS")
	memberErr := wsReadType(t, connMemberStopped, "error")
	if memberErr["error"].(map[string]any)["code"] != "app_stopped" {
		t.Fatalf("public_off member ws error = %v, want app_stopped", memberErr)
	}

	// internal_only: external member login is refused (matrix: internal only).
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "internal_only"}), nil), http.StatusOK)
	internalOnly := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0002", "sg-sec-0002"))
	if internalOnly.status != http.StatusForbidden || !strings.Contains(string(internalOnly.body), "未对当前账号开放") {
		t.Fatalf("internal_only member login status = %d body %s, want 403", internalOnly.status, internalOnly.body)
	}

	// beta: an external account outside the beta list is refused; adding the
	// account to the list restores member login.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "beta"}), nil), http.StatusOK)
	notListed := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0003", "sg-sec-0003"))
	if notListed.status != http.StatusForbidden || !strings.Contains(string(notListed.body), "名单内") {
		t.Fatalf("beta-not-listed member login status = %d body %s, want 403 beta denial", notListed.status, notListed.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'app.access.denied' AND result = 'failed' AND meta->>'reason' = 'not_in_beta_list'`, subID); n == 0 {
		t.Error("beta-not-listed member login wrote no app.access.denied failed audit")
	}
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/apps/tokenapi/beta-subjects", mustJSON(t, map[string]any{
		"subjectType": "account", "subjectId": subID,
	}), nil), http.StatusOK)
	listed := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0004", "sg-sec-0004"))
	if listed.status != http.StatusOK {
		t.Fatalf("beta-listed member login status = %d body %s, want 200", listed.status, listed.body)
	}
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/admin/apps/tokenapi/beta-subjects/account/"+subID, "", nil), http.StatusOK)
	// public_on requires an active app authorization or an allowed capability
	// grant: a bare external member without either is refused.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)
	if _, err := pool.Exec(context.Background(), `DELETE FROM capability_grants WHERE account_id = $1::uuid AND capability_slug IN ('tokenapi:read','tokenapi:write','tokenapi:reveal')`, subID); err != nil {
		t.Fatalf("remove tokenapi capabilities from member: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE capability_grants SET expires_at = now() WHERE account_id = $1::uuid AND capability_slug IN ('tokenapi:read','tokenapi:write','tokenapi:reveal')`, subID); err != nil {
		t.Fatalf("expire tokenapi capabilities from member: %v", err)
	}
	unauthorized := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0005", "sg-sec-0005"))
	if unauthorized.status != http.StatusForbidden || !strings.Contains(string(unauthorized.body), "授权") {
		t.Fatalf("public_on unauthorized member login status = %d body %s, want 403", unauthorized.status, unauthorized.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'app.access.denied' AND result = 'failed' AND meta->>'reason' = 'app_not_authorized'`, subID); n == 0 {
		t.Error("public_on unauthorized member login wrote no app.access.denied failed audit")
	}
	// Grant the allowed capability back: member login is restored.
	if _, err := pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid, 'tokenapi:read', 'manual') ON CONFLICT (account_id, capability_slug) DO UPDATE SET expires_at = NULL`, subID); err != nil {
		t.Fatalf("grant tokenapi:read: %v", err)
	}
	restored := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "sg-dev-0006", "sg-sec-0006"))
	if restored.status != http.StatusOK {
		t.Fatalf("public_on capability-authorized member login status = %d body %s, want 200", restored.status, restored.body)
	}
}

func TestTokenAPIMemberOrgMembershipGate(t *testing.T) {
	pool := requireDatabase(t)
	env := tokenAPIEnv(t, pool, nil)
	suffix := randomSuffix(t)
	ownerUser := "og" + suffix
	ownerPass := "token api org gate owner 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass})
	loginOK(t, env, ownerUser, ownerPass)
	subUser := "ogm" + suffix
	subPass := "token api org gate member 123"
	subID := seedMemberAccount(t, pool, subUser, subPass, ownerID)
	if res := tokenAPIMemberCreate(t, env, `{"username":"`+subUser+`"}`); res.status != http.StatusCreated {
		t.Fatalf("create member status = %d body %s", res.status, res.body)
	}
	var orgID string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM orgs WHERE owner_account_id = $1::uuid`, ownerID).Scan(&orgID); err != nil {
		t.Fatalf("load owner org: %v", err)
	}
	login := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "og-dev-0001", "og-sec-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("member login status = %d body %s", login.status, login.body)
	}
	memberToken := stringField(t, decode(t, login.body), "token")

	// Expired org membership rejects login.
	if _, err := pool.Exec(context.Background(), `UPDATE org_members SET expires_at = now() - interval '1 minute' WHERE org_id = $1::uuid AND account_id = $2::uuid`, orgID, subID); err != nil {
		t.Fatalf("expire member: %v", err)
	}
	expired := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "og-dev-0001", "og-sec-0001"))
	if expired.status != http.StatusForbidden || !strings.Contains(string(expired.body), "已不再属于该组织") {
		t.Fatalf("expired org member login status = %d body %s, want 403", expired.status, expired.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE org_members SET expires_at = NULL WHERE org_id = $1::uuid AND account_id = $2::uuid`, orgID, subID); err != nil {
		t.Fatalf("restore member expiry: %v", err)
	}

	// Removing the member from the owner's org invalidates login and the
	// existing member WS token (which has not yet expired in the database).
	if _, err := pool.Exec(context.Background(), `DELETE FROM org_members WHERE org_id = $1::uuid AND account_id = $2::uuid`, orgID, subID); err != nil {
		t.Fatalf("remove org member: %v", err)
	}
	removed := tokenAPIMemberLogin(t, env, tokenAPIMemberLoginBody(t, subUser, subPass, "og-dev-0001", "og-sec-0001"))
	if removed.status != http.StatusForbidden || !strings.Contains(string(removed.body), "已不再属于该组织") {
		t.Fatalf("removed org member login status = %d body %s, want 403", removed.status, removed.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token-api.member.gate.denied' AND result = 'failed' AND meta->>'reason' = 'org_membership_invalid'`, subID); n == 0 {
		t.Error("removed org member login wrote no failed gate audit")
	}
	conn := wsDial(t, env)
	wsMemberHello(t, conn, memberToken, "og-dev-0001", "og-sec-0001", "Member", "macOS")
	removedMsg := wsReadType(t, conn, "error")
	if removedMsg["error"].(map[string]any)["code"] != "org_membership_invalid" {
		t.Fatalf("removed org member ws error = %v, want org_membership_invalid", removedMsg)
	}
}

// R-1 regression: member accesses created by an internal admin or by an
// organization admin (not the org owner) must still be able to log in and
// bind a member WebSocket while the member remains an active, unexpired
// member of an active organization.
func TestTokenAPIMemberAccessByAdminAndOrgAdmin(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)

	// --- org admin (non-owner) enables an organization member ---
	ownerUser := "oa" + suffix
	ownerPass := "token api r1 owner pass 123"
	ownerID := seedAccountWithDefaults(t, pool, accountSeed{Username: ownerUser, Password: ownerPass, Realm: "external"})
	// The owner must be external to own an organization.
	orgAdminUser := "oaa" + suffix
	orgAdminPass := "token api r1 org admin 123"
	orgAdminID := seedAccountWithDefaults(t, pool, accountSeed{Username: orgAdminUser, Password: orgAdminPass, Realm: "external"})
	memberUser := "oam" + suffix
	memberPass := "token api r1 member pass 123"
	memberID := seedAccountWithDefaults(t, pool, accountSeed{Username: memberUser, Password: memberPass, Realm: "external"})
	// Second member in the same org for the admin-created path.
	adminMemberUser := "oam2" + suffix
	adminMemberPass := "token api r1 member2 pass 123"
	adminMemberID := seedAccountWithDefaults(t, pool, accountSeed{Username: adminMemberUser, Password: adminMemberPass, Realm: "external"})
	// Single org containing owner + org admin + member (seedOrgForMember
	// would create one org per call, so insert members into one org).
	var orgID string
	{
		tx, err := pool.Begin(context.Background())
		if err != nil {
			t.Fatalf("begin org tx: %v", err)
		}
		if err := tx.QueryRow(context.Background(),
			`INSERT INTO orgs (name, owner_account_id) VALUES ($1, $2::uuid) RETURNING id::text`,
			"Org "+suffix, ownerID).Scan(&orgID); err != nil {
			_ = tx.Rollback(context.Background())
			t.Fatalf("insert org: %v", err)
		}
		if _, err := tx.Exec(context.Background(),
			`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'admin'), ($1::uuid, $4::uuid, 'member'), ($1::uuid, $5::uuid, 'member')`,
			orgID, ownerID, orgAdminID, memberID, adminMemberID); err != nil {
			_ = tx.Rollback(context.Background())
			t.Fatalf("insert org members: %v", err)
		}
		if err := tx.Commit(context.Background()); err != nil {
			t.Fatalf("commit org: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID)
	})
	orgAdminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, orgAdminEnv, orgAdminUser, orgAdminPass)
	created := tokenAPIMemberCreate(t, orgAdminEnv, `{"username":"`+memberUser+`"}`)
	if created.status != http.StatusCreated {
		t.Fatalf("org-admin create member status = %d body %s", created.status, created.body)
	}
	login := tokenAPIMemberLogin(t, orgAdminEnv, tokenAPIMemberLoginBody(t, memberUser, memberPass, "r1-dev-0001", "r1-sec-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("org-admin-created member login status = %d body %s", login.status, login.body)
	}
	memberToken := stringField(t, decode(t, login.body), "token")
	conn := wsDial(t, orgAdminEnv)
	wsMemberHello(t, conn, memberToken, "r1-dev-0001", "r1-sec-0001", "Member", "macOS")
	if msg := wsReadType(t, conn, "welcome"); msg["type"] != "welcome" {
		t.Fatalf("org-admin-created member ws welcome = %v", msg)
	}

	// --- internal admin enables an external account belonging to an org ---
	adminUser := "ra" + suffix
	adminPass := "token api r1 admin pass 123"
	seedAdminAccount(t, pool, adminUser, adminPass)
	adminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, adminEnv, adminUser, adminPass)
	adminCreated := tokenAPIMemberCreate(t, adminEnv, `{"username":"`+adminMemberUser+`"}`)
	if adminCreated.status != http.StatusCreated {
		t.Fatalf("admin create member status = %d body %s", adminCreated.status, adminCreated.body)
	}
	adminLogin := tokenAPIMemberLogin(t, adminEnv, tokenAPIMemberLoginBody(t, adminMemberUser, adminMemberPass, "r1-dev-0002", "r1-sec-0002"))
	if adminLogin.status != http.StatusOK {
		t.Fatalf("admin-created member login status = %d body %s", adminLogin.status, adminLogin.body)
	}
	adminMemberToken := stringField(t, decode(t, adminLogin.body), "token")
	adminConn := wsDial(t, adminEnv)
	wsMemberHello(t, adminConn, adminMemberToken, "r1-dev-0002", "r1-sec-0002", "Member", "macOS")
	if msg := wsReadType(t, adminConn, "welcome"); msg["type"] != "welcome" {
		t.Fatalf("admin-created member ws welcome = %v", msg)
	}

	// Removing the admin-created member from the org invalidates its access.
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM org_members WHERE account_id = $1::uuid AND role = 'member'`, adminMemberID); err != nil {
		t.Fatalf("remove org member: %v", err)
	}
	adminRemoved := tokenAPIMemberLogin(t, adminEnv, tokenAPIMemberLoginBody(t, adminMemberUser, adminMemberPass, "r1-dev-0002", "r1-sec-0002"))
	if adminRemoved.status != http.StatusForbidden {
		t.Fatalf("removed admin-created member login status = %d body %s, want 403", adminRemoved.status, adminRemoved.body)
	}
	// Removing the org-admin-created member invalidates its access.
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM org_members WHERE account_id = $1::uuid AND role = 'member'`, memberID); err != nil {
		t.Fatalf("remove org member: %v", err)
	}
	removed := tokenAPIMemberLogin(t, orgAdminEnv, tokenAPIMemberLoginBody(t, memberUser, memberPass, "r1-dev-0001", "r1-sec-0001"))
	if removed.status != http.StatusForbidden {
		t.Fatalf("removed member login status = %d body %s, want 403", removed.status, removed.body)
	}
}

// Admin-enabled internal human accounts (no org membership) remain valid
// Token API members. This is the production shape created before the
// account-domains refactor; rejecting them broke existing member logins/WS.
func TestTokenAPIMemberInternalHumanAccountLoginAndWS(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)

	adminUser := "iha" + suffix
	adminPass := "token api internal member admin 123"
	seedAdminAccount(t, pool, adminUser, adminPass)
	adminEnv := tokenAPIEnv(t, pool, nil)
	loginOK(t, adminEnv, adminUser, adminPass)

	memberUser := "ihm" + suffix
	memberPass := "token api internal member pass 123"
	memberID := seedAccountWithDefaults(t, pool, accountSeed{
		Username: memberUser, Password: memberPass, Realm: "internal", ActorKind: "human",
	})
	created := tokenAPIMemberCreate(t, adminEnv, `{"username":"`+memberUser+`"}`)
	if created.status != http.StatusCreated {
		t.Fatalf("admin create internal member status = %d body %s", created.status, created.body)
	}
	if got := tokenAPIMemberRef(t, objectField(t, decode(t, created.body), "member"))["accountId"]; got != memberID {
		t.Fatalf("member ref accountId = %v, want %s", got, memberID)
	}

	login := tokenAPIMemberLogin(t, adminEnv, tokenAPIMemberLoginBody(t, memberUser, memberPass, "ih-dev-0001", "ih-sec-0001"))
	if login.status != http.StatusOK {
		t.Fatalf("internal member login status = %d body %s, want 200", login.status, login.body)
	}
	memberToken := stringField(t, decode(t, login.body), "token")
	conn := wsDial(t, adminEnv)
	wsMemberHello(t, conn, memberToken, "ih-dev-0001", "ih-sec-0001", "Internal Member", "macOS")
	if msg := wsReadType(t, conn, "welcome"); msg["type"] != "welcome" {
		t.Fatalf("internal member ws welcome = %v", msg)
	}

	// Non-human accounts (internal agents) cannot be enabled as members.
	agentUser := "ihg" + suffix
	agentPass := "token api internal agent pass 123"
	seedAccountWithDefaults(t, pool, accountSeed{
		Username: agentUser, Password: agentPass, Realm: "internal", ActorKind: "agent",
	})
	agentCreate := tokenAPIMemberCreate(t, adminEnv, `{"username":"`+agentUser+`"}`)
	if agentCreate.status != http.StatusBadRequest {
		t.Fatalf("admin create internal agent member status = %d body %s, want 400", agentCreate.status, agentCreate.body)
	}
}
