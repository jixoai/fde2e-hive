package httpapi_test

// Contract + domain tests for the accounts/capability-administration slice.
// They run against the isolated Go dev database (TEST_DATABASE_URL); every
// fixture uses a unique username suffix and registers its own cleanup.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ---------------------------------------------------------------------------
// slice-local helpers
// ---------------------------------------------------------------------------

func seedAdminAccount(t *testing.T, pool *pgxpool.Pool, username, password string) string {
	t.Helper()
	id := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, id); err != nil {
		t.Fatalf("promote %s to admin: %v", username, err)
	}
	return id
}

func newLoggedInEnv(t *testing.T, pool *pgxpool.Pool, username, password string) *testEnv {
	t.Helper()
	env := newTestEnv(t, pool, nil)
	loginOK(t, env, username, password)
	return env
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	return string(raw)
}

func assertStatus(t *testing.T, res httpResult, want int) map[string]any {
	t.Helper()
	if res.status != want {
		t.Fatalf("status = %d, want %d; body: %s", res.status, want, res.body)
	}
	if len(res.body) == 0 {
		return nil
	}
	return decode(t, res.body)
}

func assertErrorCode(t *testing.T, body map[string]any, want string) {
	t.Helper()
	code, _ := body["code"].(string)
	if code != want {
		t.Fatalf("error code = %q, want %q; body: %v", code, want, body)
	}
	if message, _ := body["message"].(string); message == "" {
		t.Errorf("error response has no human message: %v", body)
	}
}

func objectField(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not an object: %v", key, body[key])
	}
	return value
}

func arrayField(t *testing.T, body map[string]any, key string) []any {
	t.Helper()
	value, ok := body[key].([]any)
	if !ok {
		t.Fatalf("field %q is not an array: %v", key, body[key])
	}
	return value
}

func numberField(t *testing.T, body map[string]any, key string) float64 {
	t.Helper()
	value, ok := body[key].(float64)
	if !ok {
		t.Fatalf("field %q is not a number: %v", key, body[key])
	}
	return value
}

func stringField(t *testing.T, body map[string]any, key string) string {
	t.Helper()
	value, ok := body[key].(string)
	if !ok {
		t.Fatalf("field %q is not a string: %v", key, body[key])
	}
	return value
}

func mapKeys(items []any, key string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			if value, ok := object[key].(string); ok {
				out = append(out, value)
			}
		}
	}
	return out
}

func accountIDFromResponse(t *testing.T, body map[string]any) string {
	t.Helper()
	account := objectField(t, body, "account")
	return stringField(t, account, "id")
}

// ---------------------------------------------------------------------------
// Authorization gates
// ---------------------------------------------------------------------------

func TestAccountsAdminEndpointsRequireAdmin(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	userID := seedAccount(t, pool, accountSeed{Username: "u" + suffix, Password: "regular password 123"})
	userEnv := newLoggedInEnv(t, pool, "u"+suffix, "regular password 123")
	anon := newTestEnv(t, pool, nil)

	type endpoint struct {
		method string
		path   string
		body   string
	}
	endpoints := []endpoint{
		{http.MethodGet, "/api/admin/accounts", ""},
		{http.MethodPost, "/api/admin/accounts", `{"username":"blockedx"}`},
		{http.MethodPost, "/api/admin/accounts/" + userID + "/ban", "{}"},
		{http.MethodPost, "/api/admin/accounts/" + userID + "/unban", "{}"},
		{http.MethodPost, "/api/admin/accounts/" + userID + "/reset-initial-password", "{}"},
		{http.MethodGet, "/api/admin/accounts/" + userID + "/capabilities", ""},
		{http.MethodPut, "/api/admin/accounts/" + userID + "/capabilities", `{"grants":[]}`},
		{http.MethodPost, "/api/admin/accounts/" + userID + "/capabilities", `{"capability":"domains:read"}`},
		{http.MethodDelete, "/api/admin/accounts/" + userID + "/capabilities/domains:read", ""},
	}

	for _, ep := range endpoints {
		t.Run("anonymous "+ep.method+" "+ep.path, func(t *testing.T) {
			res := anon.do(t, ep.method, ep.path, ep.body, nil)
			body := assertStatus(t, res, http.StatusUnauthorized)
			assertErrorCode(t, body, "E_UNAUTHENTICATED")
		})
		t.Run("user "+ep.method+" "+ep.path, func(t *testing.T) {
			res := userEnv.do(t, ep.method, ep.path, ep.body, nil)
			body := assertStatus(t, res, http.StatusForbidden)
			assertErrorCode(t, body, "E_FORBIDDEN")
		})
	}
}

// ---------------------------------------------------------------------------
// Admin account list
// ---------------------------------------------------------------------------

func TestAccountsAdminListPaginationAndSearch(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	prefix := "p" + suffix
	firstID := seedAccount(t, pool, accountSeed{Username: prefix + "a", Password: "list password 123"})
	seedAccount(t, pool, accountSeed{Username: prefix + "b", Password: "list password 123"})
	seedAccount(t, pool, accountSeed{Username: "q" + suffix, Password: "list password 123"})
	grantCapability(t, pool, firstID, "domains:read", nil)
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")

	res := adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+prefix+"&page=1&pageSize=1", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	if got := numberField(t, body, "total"); got != 2 {
		t.Errorf("total = %v, want 2", got)
	}
	if got := numberField(t, body, "page"); got != 1 {
		t.Errorf("page = %v, want 1", got)
	}
	if got := numberField(t, body, "pageSize"); got != 1 {
		t.Errorf("pageSize = %v, want 1", got)
	}
	pageOne := arrayField(t, body, "items")
	if len(pageOne) != 1 {
		t.Fatalf("page 1 items = %d, want 1", len(pageOne))
	}

	res = adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+prefix+"&page=2&pageSize=1", "", nil)
	body = assertStatus(t, res, http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 1 {
		t.Fatalf("page 2 items = %d, want 1", len(items))
	}

	// pageSize is clamped by normalizePage even when huma accepts the value.
	res = adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+prefix+"&pageSize=500", "", nil)
	body = assertStatus(t, res, http.StatusOK)
	if got := numberField(t, body, "pageSize"); got != 100 {
		t.Errorf("clamped pageSize = %v, want 100", got)
	}

	// Every row carries the admin-only fields; ban columns are an explicit
	// null (schema gap) and capabilities is always an array.
	res = adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+prefix, "", nil)
	body = assertStatus(t, res, http.StatusOK)
	items := arrayField(t, body, "items")
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("item is not an object: %v", raw)
		}
		if value, present := item["banReason"]; !present || value != nil {
			t.Errorf("banReason = %v (present %v), want null", value, present)
		}
		if value, present := item["banExpires"]; !present || value != nil {
			t.Errorf("banExpires = %v (present %v), want null", value, present)
		}
		if _, ok := item["capabilities"].([]any); !ok {
			t.Errorf("capabilities is not an array: %v", item["capabilities"])
		}
		if item["roleLabel"] == nil || item["technical"] == nil {
			t.Errorf("account row lost human/technical fields: %v", item)
		}
	}

	// The badge set comes from the batch query, not N+1 single lookups.
	var first *map[string]any
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["id"] == firstID {
			first = &item
		}
	}
	if first == nil {
		t.Fatalf("first account %s missing from list: %v", firstID, items)
	}
	badges := arrayField(t, *first, "capabilities")
	if len(badges) != 1 {
		t.Fatalf("badges = %v, want 1", badges)
	}
	badge := badges[0].(map[string]any)
	if badge["capability"] != "domains:read" || badge["source"] != "manual" {
		t.Errorf("badge = %v, want domains:read/manual", badge)
	}
}

// ---------------------------------------------------------------------------
// Admin account creation
// ---------------------------------------------------------------------------

func TestAccountsAdminCreateAccount(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	username := "c" + suffix

	res := adminEnv.do(t, http.MethodPost, "/api/admin/accounts", mustJSON(t, map[string]any{
		"username":    username,
		"displayName": "测试账号",
	}), nil)
	body := assertStatus(t, res, http.StatusOK)
	account := objectField(t, body, "account")
	createdID := accountIDFromResponse(t, body)
	cleanupAccount(t, pool, createdID)

	initialPassword := stringField(t, body, "initialPassword")
	if len(initialPassword) != 16 {
		t.Errorf("initialPassword length = %d, want 16", len(initialPassword))
	}
	if generated, _ := body["generated"].(bool); !generated {
		t.Errorf("generated = %v, want true", body["generated"])
	}
	checks := map[string]any{
		"username":                 username,
		"displayName":              "测试账号",
		"kind":                     "personal",
		"role":                     "user",
		"status":                   "active",
		"createdVia":               "internal",
		"mustChangePassword":       true,
		"initialPasswordExpiresAt": nil,
	}
	for field, want := range checks {
		if field == "initialPasswordExpiresAt" {
			if account[field] == nil {
				t.Errorf("initialPasswordExpiresAt missing, want a timestamp")
			}
			continue
		}
		if account[field] != want {
			t.Errorf("account.%s = %v, want %v", field, account[field], want)
		}
	}
	if _, ok := account["technical"].(map[string]any); !ok {
		t.Errorf("account.technical missing: %v", account)
	}

	// The plaintext password appears exactly once: never in a later list and
	// never in audit metadata.
	listRes := adminEnv.do(t, http.MethodGet, "/api/admin/accounts?search="+username, "", nil)
	assertStatus(t, listRes, http.StatusOK)
	if strings.Contains(string(listRes.body), initialPassword) {
		t.Errorf("initial password leaked into the account list response")
	}
	if leaked := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, initialPassword); leaked != 0 {
		t.Errorf("initial password leaked into %d audit rows", leaked)
	}
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'account.create'`, createdID); facts == 0 {
		t.Errorf("missing account.create audit fact")
	}
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'register.internal'`, createdID); facts == 0 {
		t.Errorf("missing register.internal audit fact")
	}

	// The account can log in with the one-time password and is then held by
	// the must-change gate.
	createdEnv := newTestEnv(t, pool, nil)
	loginBody := assertStatus(t, createdEnv.login(t, username, initialPassword), http.StatusOK)
	if mustChange, _ := loginBody["mustChangePassword"].(bool); !mustChange {
		t.Errorf("mustChangePassword = %v, want true", loginBody["mustChangePassword"])
	}
	gateRes := createdEnv.do(t, http.MethodGet, "/api/overview", "", nil)
	gateBody := assertStatus(t, gateRes, http.StatusForbidden)
	assertErrorCode(t, gateBody, "E_PASSWORD_CHANGE_REQUIRED")

	// Validation and conflict paths.
	cases := []struct {
		name string
		body map[string]any
		code int
		err  string
	}{
		{"short password", map[string]any{"username": "s" + suffix, "password": "short"}, http.StatusBadRequest, "E_VALIDATION"},
		{"short username", map[string]any{"username": "ab", "password": "valid password 123"}, http.StatusBadRequest, "E_VALIDATION"},
		{"invalid characters", map[string]any{"username": "bad name", "password": "valid password 123"}, http.StatusBadRequest, "E_VALIDATION"},
		{"unknown kind", map[string]any{"username": "k" + suffix, "kind": "bogus"}, http.StatusBadRequest, "E_VALIDATION"},
		{"sub without parent", map[string]any{"username": "m" + suffix, "kind": "sub"}, http.StatusBadRequest, "E_VALIDATION"},
		{"sub with unknown parent", map[string]any{"username": "n" + suffix, "kind": "sub",
			"parentAccountId": "00000000-0000-4000-8000-000000000000"}, http.StatusBadRequest, "E_VALIDATION"},
		{"duplicate username", map[string]any{"username": username, "password": "another password 123"}, http.StatusConflict, "E_CONFLICT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := adminEnv.do(t, http.MethodPost, "/api/admin/accounts", mustJSON(t, tc.body), nil)
			assertErrorCode(t, assertStatus(t, res, tc.code), tc.err)
		})
	}

	// An explicit parent creates a sub account in one call.
	parentID := seedAccount(t, pool, accountSeed{Username: "r" + suffix, Password: "parent password 123"})
	res = adminEnv.do(t, http.MethodPost, "/api/admin/accounts", mustJSON(t, map[string]any{
		"username":        "e" + suffix,
		"kind":            "sub",
		"parentAccountId": parentID,
	}), nil)
	body = assertStatus(t, res, http.StatusOK)
	child := objectField(t, body, "account")
	cleanupAccount(t, pool, accountIDFromResponse(t, body))
	if child["kind"] != "sub" || child["parentAccountId"] != parentID {
		t.Errorf("created child = %v, want kind=sub parent=%s", child, parentID)
	}
}

// ---------------------------------------------------------------------------
// Ban / unban
// ---------------------------------------------------------------------------

func TestAccountsBanUnbanRevokesSessions(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminID := seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	targetUsername := "t" + suffix
	targetPassword := "target password 123"
	targetID := seedAccount(t, pool, accountSeed{Username: targetUsername, Password: targetPassword})
	targetEnv := newLoggedInEnv(t, pool, targetUsername, targetPassword)

	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, targetID); sessions != 1 {
		t.Fatalf("precondition sessions = %d, want 1", sessions)
	}
	turnUsername := "4102444800:" + targetID + ":ban01"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO turn_credentials (account_id, username, expires_at)
		VALUES ($1::uuid, $2, '2100-01-01T00:00:00Z')`, targetID, turnUsername); err != nil {
		t.Fatalf("seed turn credential: %v", err)
	}
	// A live chat site Bearer session must be revoked by the ban and must not
	// come back after unban (it is a separate credential surface).
	chatHash := sha256HexOf("chat-session-" + suffix)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, chatHash, targetID); err != nil {
		t.Fatalf("seed chat session: %v", err)
	}

	banPath := "/api/admin/accounts/" + targetID + "/ban"
	body := assertStatus(t, adminEnv.do(t, http.MethodPost, banPath, mustJSON(t, map[string]any{"reason": "测试封禁"}), nil), http.StatusOK)
	if ok, _ := body["ok"].(bool); !ok {
		t.Errorf("ban response ok = %v, want true", body["ok"])
	}
	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, targetID); sessions != 0 {
		t.Errorf("sessions after ban = %d, want 0", sessions)
	}
	if active := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id = $1::uuid AND revoked_at IS NULL`, targetID); active != 0 {
		t.Errorf("chat sessions after ban = %d, want 0", active)
	}
	meRes := targetEnv.do(t, http.MethodGet, "/api/auth/me", "", nil)
	assertErrorCode(t, assertStatus(t, meRes, http.StatusUnauthorized), "E_UNAUTHENTICATED")
	loginRes := targetEnv.login(t, targetUsername, targetPassword)
	assertErrorCode(t, assertStatus(t, loginRes, http.StatusUnauthorized), "E_INVALID_CREDENTIALS")
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'account.ban'`, targetID); facts == 0 {
		t.Errorf("missing account.ban audit fact")
	}
	if revoked := countRows(t, pool, `
		SELECT count(*) FROM turn_credentials
		WHERE account_id = $1::uuid AND revoked_at IS NOT NULL`, targetID); revoked != 1 {
		t.Errorf("TURN credentials revoked on ban = %d, want 1", revoked)
	}

	// Idempotent: banning twice (the second without a body) and unbanning
	// twice both succeed.
	assertStatus(t, adminEnv.do(t, http.MethodPost, banPath, "", nil), http.StatusOK)
	unbanPath := "/api/admin/accounts/" + targetID + "/unban"
	assertStatus(t, adminEnv.do(t, http.MethodPost, unbanPath, "", nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodPost, unbanPath, "", nil), http.StatusOK)
	assertStatus(t, targetEnv.login(t, targetUsername, targetPassword), http.StatusOK)
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'account.unban'`, targetID); facts < 2 {
		t.Errorf("account.unban audit facts = %d, want >= 2", facts)
	}
	// Unban restores the account but does not resurrect revoked TURN
	// credentials; a fresh /ice claim mints a new username.
	if revoked := countRows(t, pool, `
		SELECT count(*) FROM turn_credentials
		WHERE account_id = $1::uuid AND revoked_at IS NOT NULL`, targetID); revoked != 1 {
		t.Errorf("TURN credentials still revoked after unban = %d, want 1", revoked)
	}

	// An administrator cannot ban their own account.
	selfBan := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+adminID+"/ban", "{}", nil)
	assertErrorCode(t, assertStatus(t, selfBan, http.StatusConflict), "E_CONFLICT")

	// Malformed and unknown ids are 404, never a database 500.
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/admin/accounts/not-a-uuid/ban", "{}", nil), http.StatusNotFound), "E_NOT_FOUND")
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/admin/accounts/00000000-0000-4000-8000-000000000000/ban", "{}", nil), http.StatusNotFound), "E_NOT_FOUND")
}

// ---------------------------------------------------------------------------
// Reset initial password
// ---------------------------------------------------------------------------

func TestAccountsResetInitialPassword(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	targetUsername := "r" + suffix
	oldPassword := "old target password 123"
	targetID := seedAccount(t, pool, accountSeed{Username: targetUsername, Password: oldPassword})
	targetEnv := newLoggedInEnv(t, pool, targetUsername, oldPassword)

	res := adminEnv.do(t, http.MethodPost, "/api/admin/accounts/"+targetID+"/reset-initial-password", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	newPassword := stringField(t, body, "initialPassword")
	if len(newPassword) != 16 {
		t.Errorf("initialPassword length = %d, want 16", len(newPassword))
	}
	if newPassword == oldPassword {
		t.Errorf("reset returned the old password")
	}
	if mustChange, _ := body["mustChangePassword"].(bool); !mustChange {
		t.Errorf("mustChangePassword = %v, want true", body["mustChangePassword"])
	}

	// Resetting a credential revokes every live session.
	assertErrorCode(t, assertStatus(t,
		targetEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusUnauthorized), "E_UNAUTHENTICATED")
	assertErrorCode(t, assertStatus(t, targetEnv.login(t, targetUsername, oldPassword), http.StatusUnauthorized), "E_INVALID_CREDENTIALS")
	loginBody := assertStatus(t, targetEnv.login(t, targetUsername, newPassword), http.StatusOK)
	if mustChange, _ := loginBody["mustChangePassword"].(bool); !mustChange {
		t.Errorf("login mustChangePassword = %v, want true", loginBody["mustChangePassword"])
	}

	flags := countRows(t, pool, `
		SELECT count(*) FROM accounts
		WHERE id = $1::uuid AND must_change_password AND initial_password_expires_at IS NOT NULL`, targetID)
	if flags != 1 {
		t.Errorf("forced-change flags not persisted for %s", targetID)
	}
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'password.reset'`, targetID); facts == 0 {
		t.Errorf("missing password.reset audit fact")
	}
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodPost, "/api/admin/accounts/00000000-0000-4000-8000-000000000000/reset-initial-password", "", nil),
		http.StatusNotFound), "E_NOT_FOUND")
}

// ---------------------------------------------------------------------------
// Capability catalog
// ---------------------------------------------------------------------------

func TestAccountsCapabilityCatalog(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	seedAccount(t, pool, accountSeed{Username: "u" + suffix, Password: "catalog password 123"})
	userEnv := newLoggedInEnv(t, pool, "u"+suffix, "catalog password 123")

	body := assertStatus(t, userEnv.do(t, http.MethodGet, "/api/capabilities/catalog", "", nil), http.StatusOK)
	groups := arrayField(t, body, "groups")
	items := arrayField(t, body, "items")
	if len(groups) != 16 {
		t.Fatalf("groups = %d, want 16", len(groups))
	}
	if len(items) != 42 {
		t.Fatalf("items = %d, want 42", len(items))
	}

	firstGroup := groups[0].(map[string]any)
	if firstGroup["id"] != "domains" || firstGroup["name"] != "域名" {
		t.Errorf("first group = %v, want domains/域名", firstGroup)
	}
	firstThree := mapKeys(items[:3], "slug")
	wantFirstThree := []string{"domains:read", "domains:write", "domains:release"}
	for i, want := range wantFirstThree {
		if firstThree[i] != want {
			t.Errorf("items[%d].slug = %q, want %q", i, firstThree[i], want)
		}
	}

	riskCounts := map[string]int{}
	slugs := map[string]string{}
	groupIDs := map[string]bool{}
	for _, raw := range groups {
		group := raw.(map[string]any)
		groupIDs[stringField(t, group, "id")] = true
	}
	for _, raw := range items {
		item := raw.(map[string]any)
		risk := stringField(t, item, "risk")
		riskCounts[risk]++
		slugs[stringField(t, item, "slug")] = risk
		if !groupIDs[stringField(t, item, "group")] {
			t.Errorf("item %v references unknown group", item)
		}
	}
	if riskCounts["read"] != 16 || riskCounts["write"] != 18 || riskCounts["danger"] != 8 {
		t.Errorf("risk distribution = %v, want read=16 write=18 danger=8", riskCounts)
	}
	for slug, want := range map[string]string{
		"domains:read":       "read",
		"domains:release":    "danger",
		"accounts:ban":       "danger",
		"capabilities:write": "danger",
		"webrtc:issue":       "write",
		"settings:read":      "read",
	} {
		if got, ok := slugs[slug]; !ok || got != want {
			t.Errorf("catalog[%s].risk = %q (present %v), want %q", slug, got, ok, want)
		}
	}

	anon := newTestEnv(t, pool, nil)
	assertErrorCode(t, assertStatus(t,
		anon.do(t, http.MethodGet, "/api/capabilities/catalog", "", nil), http.StatusUnauthorized), "E_UNAUTHENTICATED")
}

// ---------------------------------------------------------------------------
// Capability replace / single grant / revoke
// ---------------------------------------------------------------------------

func TestAccountsCapabilitiesReplaceAndGrant(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	targetID := seedAccount(t, pool, accountSeed{Username: "t" + suffix, Password: "caps password 123"})
	base := "/api/admin/accounts/" + targetID + "/capabilities"

	// Empty state.
	body := assertStatus(t, adminEnv.do(t, http.MethodGet, base, "", nil), http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 0 {
		t.Errorf("initial items = %d, want 0", len(items))
	}
	if effective := arrayField(t, body, "effective"); len(effective) != 0 {
		t.Errorf("initial effective = %d, want 0", len(effective))
	}
	if body["parentAccountId"] != nil {
		t.Errorf("parentAccountId = %v, want null", body["parentAccountId"])
	}
	if inherited, _ := body["inheritedFromParent"].(bool); inherited {
		t.Errorf("inheritedFromParent = true, want false for a personal account")
	}

	// Whole-set replace.
	expires := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	putBody := map[string]any{"grants": []map[string]any{
		{"capability": "domains:read"},
		{"capability": "domains:write", "expiresAt": expires},
	}}
	body = assertStatus(t, adminEnv.do(t, http.MethodPut, base, mustJSON(t, putBody), nil), http.StatusOK)
	items := arrayField(t, body, "items")
	if len(items) != 2 {
		t.Fatalf("items after PUT = %d, want 2", len(items))
	}
	if effective := arrayField(t, body, "effective"); len(effective) != 2 {
		t.Errorf("effective after PUT = %d, want 2", len(effective))
	}
	foundExpiry := false
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["capability"] == "domains:write" && item["expiresAt"] != nil {
			foundExpiry = true
		}
		if _, ok := item["technical"].(map[string]any); !ok {
			t.Errorf("capability %v has no technical object", item)
		}
	}
	if !foundExpiry {
		t.Errorf("domains:write expiresAt not rendered: %v", items)
	}

	// Idempotent: the same PUT twice leaves exactly two rows.
	assertStatus(t, adminEnv.do(t, http.MethodPut, base, mustJSON(t, putBody), nil), http.StatusOK)
	if rows := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, targetID); rows != 2 {
		t.Errorf("direct grant rows = %d, want 2", rows)
	}

	// Duplicate slugs inside one request are deduped before the jsonb recordset
	// (otherwise PostgreSQL raises 21000) and must not fail.
	dupBody := map[string]any{"grants": []map[string]any{
		{"capability": "domains:read"},
		{"capability": "domains:read", "expiresAt": expires},
	}}
	body = assertStatus(t, adminEnv.do(t, http.MethodPut, base, mustJSON(t, dupBody), nil), http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 1 {
		t.Errorf("deduped items = %d, want 1", len(items))
	}

	// Unknown slugs are a 400, not a foreign-key 500.
	unknownBody := map[string]any{"grants": []map[string]any{{"capability": "nope:read"}}}
	unknownRes := adminEnv.do(t, http.MethodPut, base, mustJSON(t, unknownBody), nil)
	assertErrorCode(t, assertStatus(t, unknownRes, http.StatusBadRequest), "E_VALIDATION")

	// huma marks the non-pointer grants field required, so a missing key is a
	// schema-level 422 E_VALIDATION (the handler's nil check is the fallback).
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodPut, base, `{}`, nil), http.StatusUnprocessableEntity), "E_VALIDATION")

	// Single grant + revoke.
	body = assertStatus(t, adminEnv.do(t, http.MethodPost, base, mustJSON(t, map[string]any{
		"capability": "tunnels:read",
	}), nil), http.StatusOK)
	granted := objectField(t, body, "capability")
	if granted["capability"] != "tunnels:read" || granted["source"] != "manual" {
		t.Errorf("granted capability = %v, want tunnels:read/manual", granted)
	}
	body = assertStatus(t, adminEnv.do(t, http.MethodGet, base, "", nil), http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 2 {
		t.Errorf("items after single grant = %d, want 2", len(items))
	}

	assertStatus(t, adminEnv.do(t, http.MethodDelete, base+"/tunnels:read", "", nil), http.StatusOK)
	notFound := adminEnv.do(t, http.MethodDelete, base+"/tunnels:read", "", nil)
	assertErrorCode(t, assertStatus(t, notFound, http.StatusNotFound), "E_NOT_FOUND")
	if rows := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, targetID); rows != 1 {
		t.Errorf("direct grant rows after revoke = %d, want 1", rows)
	}

	// An empty array clears everything.
	body = assertStatus(t, adminEnv.do(t, http.MethodPut, base, `{"grants":[]}`, nil), http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 0 {
		t.Errorf("items after clear = %d, want 0", len(items))
	}
	if rows := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, targetID); rows != 0 {
		t.Errorf("direct grant rows after clear = %d, want 0", rows)
	}

	// Audit facts exist for both directions.
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'capability.grant'`, targetID); facts == 0 {
		t.Errorf("missing capability.grant audit facts")
	}
	if facts := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'capability.revoke'`, targetID); facts == 0 {
		t.Errorf("missing capability.revoke audit facts")
	}

	// Malformed account ids are 404 on every capability route.
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodGet, "/api/admin/accounts/not-a-uuid/capabilities", "", nil), http.StatusNotFound), "E_NOT_FOUND")
}

// ---------------------------------------------------------------------------
// Capability inheritance (derived, not copied)
// ---------------------------------------------------------------------------

func TestAccountsCapabilitiesInheritance(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	parentID := seedAccount(t, pool, accountSeed{Username: "p" + suffix, Password: "parent password 123"})
	childID := seedAccount(t, pool, accountSeed{
		Username: "s" + suffix,
		Password: "child password 123",
		Kind:     "sub",
		ParentID: parentID,
	})
	grantCapability(t, pool, parentID, "domains:read", nil)
	past := time.Now().Add(-time.Hour)
	grantCapability(t, pool, parentID, "tunnels:read", &past)

	body := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/accounts/"+childID+"/capabilities", "", nil), http.StatusOK)
	if items := arrayField(t, body, "items"); len(items) != 0 {
		t.Errorf("child direct items = %d, want 0 (inheritance must not copy rows)", len(items))
	}
	if body["parentAccountId"] != parentID {
		t.Errorf("parentAccountId = %v, want %s", body["parentAccountId"], parentID)
	}
	if inherited, _ := body["inheritedFromParent"].(bool); !inherited {
		t.Errorf("inheritedFromParent = false, want true for a sub account")
	}
	effective := arrayField(t, body, "effective")
	if len(effective) != 1 {
		t.Fatalf("effective = %v, want only the unexpired parent grant", effective)
	}
	capability := effective[0].(map[string]any)
	if capability["capability"] != "domains:read" {
		t.Errorf("effective capability = %v, want domains:read", capability["capability"])
	}
	if inherited, _ := capability["inheritedFromParent"].(bool); !inherited {
		t.Errorf("inherited = false, want true")
	}
	if rows := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid`, childID); rows != 0 {
		t.Errorf("child grant rows = %d, want 0", rows)
	}
}

// ---------------------------------------------------------------------------
// Sub accounts: quota, parent rules, listing
// ---------------------------------------------------------------------------

func TestAccountsSubAccountsQuotaAndParentRules(t *testing.T) {
	pool := requireDatabase(t)
	t.Setenv("SUB_ACCOUNT_LIMIT", "3")
	suffix := randomSuffix(t)

	mainUsername := "m" + suffix
	mainID := seedAccount(t, pool, accountSeed{Username: mainUsername, Password: "main password 123"})
	mainEnv := newLoggedInEnv(t, pool, mainUsername, "main password 123")

	body := assertStatus(t, mainEnv.do(t, http.MethodGet, "/api/accounts/sub", "", nil), http.StatusOK)
	if got := numberField(t, body, "limit"); got != 3 {
		t.Errorf("limit = %v, want 3", got)
	}
	if got := numberField(t, body, "total"); got != 0 {
		t.Errorf("initial total = %v, want 0", got)
	}
	if _, ok := body["items"].([]any); !ok {
		t.Errorf("items is not an array: %v", body["items"])
	}

	// One explicitly-passworded child.
	res := mainEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username":    "s" + suffix + "1",
		"displayName": "子账号一",
		"password":    "child password 123",
	}), nil)
	body = assertStatus(t, res, http.StatusOK)
	child := objectField(t, body, "account")
	childID := accountIDFromResponse(t, body)
	cleanupAccount(t, pool, childID)
	if child["kind"] != "sub" || child["parentAccountId"] != mainID {
		t.Errorf("child = %v, want kind=sub parent=%s", child, mainID)
	}
	if generated, _ := body["generated"].(bool); generated {
		t.Errorf("generated = true, want false for an explicit password")
	}
	if body["initialPassword"] != "child password 123" {
		t.Errorf("initialPassword = %v, want the supplied password", body["initialPassword"])
	}
	if body["parentAccountId"] != mainID {
		t.Errorf("response parentAccountId = %v, want %s", body["parentAccountId"], mainID)
	}

	// Two generated-password children fill the quota.
	for i := 2; i <= 3; i++ {
		res = mainEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
			"username": "s" + suffix + fmt.Sprint(i),
		}), nil)
		body = assertStatus(t, res, http.StatusOK)
		cleanupAccount(t, pool, accountIDFromResponse(t, body))
		if generated, _ := body["generated"].(bool); !generated {
			t.Errorf("child %d generated = false, want true", i)
		}
		if password, _ := body["initialPassword"].(string); len(password) != 16 {
			t.Errorf("child %d initialPassword length = %d, want 16", i, len(password))
		}
	}

	// The fourth child exceeds SUB_ACCOUNT_LIMIT.
	res = mainEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username": "s" + suffix + "4",
	}), nil)
	assertErrorCode(t, assertStatus(t, res, http.StatusConflict), "E_CONFLICT")

	// The parent sees exactly its quota worth of children.
	body = assertStatus(t, mainEnv.do(t, http.MethodGet, "/api/accounts/sub", "", nil), http.StatusOK)
	if got := numberField(t, body, "total"); got != 3 {
		t.Errorf("sub total = %v, want 3", got)
	}
	if items := arrayField(t, body, "items"); len(items) != 3 {
		t.Errorf("sub items = %d, want 3", len(items))
	} else if items[0].(map[string]any)["parentUsername"] != mainUsername {
		t.Errorf("parentUsername = %v, want %s", items[0].(map[string]any)["parentUsername"], mainUsername)
	}

	// A sub account cannot manage sub accounts.
	subParentID := seedAccount(t, pool, accountSeed{Username: "o" + suffix, Password: "other parent password 123"})
	subActorUsername := "c" + suffix
	seedAccount(t, pool, accountSeed{
		Username: subActorUsername,
		Password: "sub actor password 123",
		Kind:     "sub",
		ParentID: subParentID,
	})
	subEnv := newLoggedInEnv(t, pool, subActorUsername, "sub actor password 123")
	assertErrorCode(t, assertStatus(t,
		subEnv.do(t, http.MethodGet, "/api/accounts/sub", "", nil), http.StatusForbidden), "E_FORBIDDEN")
	assertErrorCode(t, assertStatus(t, subEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username": "x" + suffix,
	}), nil), http.StatusForbidden), "E_FORBIDDEN")

	// A personal account may not open a child under someone else's account.
	res = mainEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username":        "y" + suffix,
		"parentAccountId": subParentID,
	}), nil)
	assertErrorCode(t, assertStatus(t, res, http.StatusForbidden), "E_FORBIDDEN")

	// Admins may open a child for any personal parent and filter the list.
	seedAdminAccount(t, pool, "a"+suffix, "admin password 123")
	adminEnv := newLoggedInEnv(t, pool, "a"+suffix, "admin password 123")
	res = adminEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username":        "z" + suffix,
		"parentAccountId": subParentID,
	}), nil)
	body = assertStatus(t, res, http.StatusOK)
	cleanupAccount(t, pool, accountIDFromResponse(t, body))
	if body["parentAccountId"] != subParentID {
		t.Errorf("admin-created child parent = %v, want %s", body["parentAccountId"], subParentID)
	}
	body = assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/accounts/sub?parentAccountId="+mainID, "", nil), http.StatusOK)
	if got := numberField(t, body, "total"); got != 3 {
		t.Errorf("admin filtered total = %v, want 3", got)
	}

	// A sub parent is rejected with a validation error (two-level model).
	res = adminEnv.do(t, http.MethodPost, "/api/accounts/sub", mustJSON(t, map[string]any{
		"username":        "w" + suffix,
		"parentAccountId": childID,
	}), nil)
	assertErrorCode(t, assertStatus(t, res, http.StatusBadRequest), "E_VALIDATION")

	// Malformed parent filters are a 400.
	assertErrorCode(t, assertStatus(t,
		adminEnv.do(t, http.MethodGet, "/api/accounts/sub?parentAccountId=not-a-uuid", "", nil), http.StatusBadRequest), "E_VALIDATION")
}
