package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// createOrgViaRequest submits an org creation request as username and
// approves it as adminEnv, returning the new org id (owner=requester).
func createOrgViaRequest(t *testing.T, pool *pgxpool.Pool, userEnv, adminEnv *testEnv, name, username string) string {
	t.Helper()
	res := userEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{"name": name}), nil)
	body := assertStatus(t, res, http.StatusOK)
	reqID := stringField(t, objectField(t, body, "request"), "id")
	app := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+reqID+"/approve", `{}`, nil)
	approved := assertStatus(t, app, http.StatusOK)
	orgID := stringField(t, approved, "id")
	t.Cleanup(func() {
		// Remove any members/invites/grants before the org cascade cleanup.
		_, _ = pool.Exec(context.Background(), `UPDATE orgs SET status='dissolved', dissolved_at=COALESCE(dissolved_at, now()) WHERE id=$1::text::uuid`, orgID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id=$1::text::uuid`, orgID)
	})
	_ = username
	return orgID
}

func addOrgMemberDirect(t *testing.T, pool *pgxpool.Pool, env *testEnv, orgID, username string) {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/members", mustJSON(t, map[string]any{"username": username}), nil)
	assertStatus(t, res, http.StatusOK)
}

// TestOrgUserAndAdminGovernance covers /api/me/orgs* + /api/admin/orgs*:
// members/roles/seats, invitations, app grants, owner transfer, leave, dissolve.
func TestOrgUserAndAdminGovernance(t *testing.T) {
	pool := requireDatabase(t)
	adminEnv := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	adminName := "orgad" + suffix
	adminPass := "org admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPass})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote org admin: %v", err)
	}
	loginOK(t, adminEnv, adminName, adminPass)

	ownerName := "orgow" + suffix
	ownerPass := "org owner password 123"
	ownerID := seedAccount(t, pool, accountSeed{Username: ownerName, Password: ownerPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, ownerID)
	ownerEnv := newTestEnv(t, pool, nil)
	loginOK(t, ownerEnv, ownerName, ownerPass)

	orgID := createOrgViaRequest(t, pool, ownerEnv, adminEnv, "远山团队", ownerName)

	// Member B and C joined via admin add.
	memberName := "orgmb" + suffix
	memberPass := "org member password 123"
	memberID := seedAccount(t, pool, accountSeed{Username: memberName, Password: memberPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, memberID)
	memberEnv := newTestEnv(t, pool, nil)
	loginOK(t, memberEnv, memberName, memberPass)
	addOrgMemberDirect(t, pool, adminEnv, orgID, memberName)

	thirdName := "orgmc" + suffix
	thirdPass := "org member c password 123"
	thirdID := seedAccount(t, pool, accountSeed{Username: thirdName, Password: thirdPass, Realm: "external"})
	thirdEnv := newTestEnv(t, pool, nil)
	loginOK(t, thirdEnv, thirdName, thirdPass)
	addOrgMemberDirect(t, pool, adminEnv, orgID, thirdName)

	// Owner lists members (owner/admin only); plain member is forbidden.
	list := assertStatus(t, ownerEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/members", "", nil), http.StatusOK)
	if items := arrayField(t, list, "items"); len(items) != 3 {
		t.Fatalf("org members = %d, want 3: %s", len(items), list)
	}
	if res := memberEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/members", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("member list members status = %d, want 403", res.status)
	}
	// Stranger cannot see the org.
	strangerEnv := newTestEnv(t, pool, nil)
	strangerName := "orgst" + suffix
	strangerPass := "org stranger password 123"
	seedAccount(t, pool, accountSeed{Username: strangerName, Password: strangerPass, Realm: "external"})
	loginOK(t, strangerEnv, strangerName, strangerPass)
	if res := strangerEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID, "", nil); res.status != http.StatusForbidden && res.status != http.StatusNotFound {
		t.Fatalf("stranger org get status = %d, want 403/404", res.status)
	}

	// Promote member to admin, then admin -> member; member trying to set role is 403.
	promote := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/members/"+memberID+"/role", mustJSON(t, map[string]any{"role": "admin"}), nil)
	assertStatus(t, promote, http.StatusOK)
	if res := memberEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/members/"+thirdID+"/role", mustJSON(t, map[string]any{"role": "admin"}), nil); res.status != http.StatusOK {
		t.Fatalf("org admin set role status = %d (body %s)", res.status, res.body)
	}
	fourthName := "orgmd" + suffix
	fourthPass := "org member d password 123"
	seedAccount(t, pool, accountSeed{Username: fourthName, Password: fourthPass, Realm: "external"})
	fourthEnv := newTestEnv(t, pool, nil)
	loginOK(t, fourthEnv, fourthName, fourthPass)
	addOrgMemberDirect(t, pool, adminEnv, orgID, fourthName)
	if res := fourthEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/members/"+otherOrSelfID(t, pool, ownerName)+"/role", mustJSON(t, map[string]any{"role": "member"}), nil); res.status != http.StatusForbidden {
		t.Fatalf("plain member set role status = %d, want 403", res.status)
	}

	// Seats: create org with seatLimit=2 and try adding a third beyond limit -> 409.
	seatEnv := newTestEnv(t, pool, nil)
	seatName := "orgse" + suffix
	seatPass := "org seat owner 123"
	seatID := seedAccount(t, pool, accountSeed{Username: seatName, Password: seatPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, seatID)
	loginOK(t, seatEnv, seatName, seatPass)
	seatReq := assertStatus(t, seatEnv.do(t, http.MethodPost, "/api/me/org-creation-requests", mustJSON(t, map[string]any{"name": "小团队"}), nil), http.StatusOK)
	seatReqID := stringField(t, objectField(t, seatReq, "request"), "id")
	seatApprove := adminEnv.do(t, http.MethodPost, "/api/admin/org-creation-requests/"+seatReqID+"/approve", mustJSON(t, map[string]any{"seatLimit": 2}), nil)
	seatOrg := assertStatus(t, seatApprove, http.StatusOK)
	seatOrgID := stringField(t, seatOrg, "id")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE orgs SET status='dissolved', dissolved_at=COALESCE(dissolved_at, now()) WHERE id=$1::text::uuid`, seatOrgID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id=$1::text::uuid`, seatOrgID)
	})
	s1 := "orgs1" + suffix
	seedAccount(t, pool, accountSeed{Username: s1, Password: memberPass, Realm: "external"})
	s2 := "orgs2" + suffix
	seedAccount(t, pool, accountSeed{Username: s2, Password: memberPass, Realm: "external"})
	addOrgMemberDirect(t, pool, adminEnv, seatOrgID, s1)
	full := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+seatOrgID+"/members", mustJSON(t, map[string]any{"username": s2}), nil)
	if full.status != http.StatusConflict {
		t.Fatalf("seat-limit add status = %d, want 409 (body %s)", full.status, full.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.member.add' AND result='failed'`); n == 0 {
		t.Error("seat-limit denial wrote no failed audit")
	}

	// PATCH admin org seatLimit validation and update.
	badSeat := adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"seatLimit": 0}), nil)
	if badSeat.status != http.StatusBadRequest {
		t.Errorf("seatLimit=0 status = %d, want 400", badSeat.status)
	}
	upd := assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"seatLimit": 10, "name": "远山团队二代"}), nil), http.StatusOK)
	if upd["seatLimit"] != float64(10) || upd["name"] != "远山团队二代" {
		t.Errorf("org update = %v", upd)
	}

	// Org grants: internal-only refused with failed audit; external slug granted and inherited by member.
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slug": "audit:read"}), nil); res.status != http.StatusBadRequest {
		t.Fatalf("internal-only org grant status = %d, want 400 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='audit:read'`, orgID); n != 0 {
		t.Error("internal-only org grant was written")
	}
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slug": "chat.basic"}), nil), http.StatusOK)
	// Plain member inherits org grant in /api/auth/me.
	meThird := decode(t, thirdEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	hasInherited := false
	for _, raw := range meThird["capabilities"].([]any) {
		c := raw.(map[string]any)
		if c["capability"] == "chat.basic" && c["inherited"] == true {
			hasInherited = true
		}
	}
	if !hasInherited {
		t.Errorf("member /me missing inherited chat.basic: %v", meThird["capabilities"])
	}
	// Non-member cannot see it.
	meStranger := decode(t, strangerEnv.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	for _, raw := range meStranger["capabilities"].([]any) {
		if raw.(map[string]any)["capability"] == "chat.basic" && raw.(map[string]any)["inherited"] == true {
			t.Errorf("non-member inherited chat.basic from another org")
		}
	}
	grants := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/orgs/"+orgID+"/grants", "", nil), http.StatusOK)
	if len(arrayField(t, grants, "items")) != 1 {
		t.Errorf("org grants = %s", grants)
	}

	// Invitation create: one-time plaintext, sha256 stored, list hides code, revoke works.
	invRes := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/invitations", mustJSON(t, map[string]any{
		"target": memberName, "role": "member",
	}), nil)
	invBody := assertStatus(t, invRes, http.StatusOK)
	inv := objectField(t, invBody, "invitation")
	invID := stringField(t, inv, "id")
	plainCode := stringField(t, invBody, "code")
	if len(plainCode) < 16 {
		t.Fatalf("org invite code too short: %q", plainCode)
	}
	var storedHash, storedHint string
	if err := pool.QueryRow(context.Background(), `SELECT code_hash, code_hint FROM org_invitations WHERE id=$1::text::uuid`, invID).Scan(&storedHash, &storedHint); err != nil {
		t.Fatalf("load org invitation: %v", err)
	}
	if storedHash != sha256HexOf(plainCode) || strings.Contains(storedHint, plainCode) {
		t.Errorf("org invitation stored hash/hint mismatch")
	}
	_ = assertStatus(t, ownerEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/invitations", "", nil), http.StatusOK)
	if strings.Contains(string(invListRaw(t, ownerEnv, orgID)), plainCode) {
		t.Error("org invitation list leaks plaintext code")
	}
	// Revoke invitation.
	assertStatus(t, ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/invitations/"+invID+"/revoke", `{}`, nil), http.StatusOK)
	if res := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/invitations/"+invID+"/revoke", `{}`, nil); res.status != http.StatusConflict {
		t.Errorf("second revoke status = %d, want 409", res.status)
	}
	// Admin listings also work.
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/orgs/"+orgID+"/invitations", "", nil), http.StatusOK)
	assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/orgs/"+orgID, "", nil), http.StatusOK)

	// Org app grant/revoke: chat is public_on and visible external.
	grantApp := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/chat", `{}`, nil)
	assertStatus(t, grantApp, http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM app_authorizations WHERE org_id=$1::text::uuid AND status='active'`, orgID); n != 1 {
		t.Errorf("org app_authorizations active = %d, want 1", n)
	}
	apps := assertStatus(t, ownerEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/apps", "", nil), http.StatusOK)
	if len(arrayField(t, apps, "items")) != 1 {
		t.Errorf("org apps = %s", apps)
	}
	// internal_only app cannot be granted by org owner.
	if res := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/dive", `{}`, nil); res.status != http.StatusBadRequest {
		t.Errorf("org grant internal_only status = %d, want 400", res.status)
	}
	// Admin app authorization list/grant/revoke for account.
	authList := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/apps/chat/authorizations", "", nil), http.StatusOK)
	if len(arrayField(t, authList, "items")) == 0 {
		t.Error("admin app authorizations list empty after org grant")
	}
	if res := ownerEnv.do(t, http.MethodDelete, "/api/me/orgs/"+orgID+"/apps/chat", "", nil); res.status != http.StatusOK {
		t.Errorf("org revoke app status = %d (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM app_authorizations WHERE org_id=$1::text::uuid AND status='active'`, orgID); n != 0 {
		t.Errorf("org app_authorizations after revoke = %d, want 0", n)
	}

	// Rename by member -> 403; by owner -> ok.
	rename := ownerEnv.do(t, http.MethodPatch, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"name": "远山新名"}), nil)
	assertStatus(t, rename, http.StatusOK)
	if res := fourthEnv.do(t, http.MethodPatch, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"name": "无权改名"}), nil); res.status != http.StatusForbidden {
		t.Errorf("member rename status = %d, want 403", res.status)
	}

	// Member remove: owner removes fourth (plain member), fourth can't re-read.
	fourthID := otherOrSelfID(t, pool, fourthName)
	assertStatus(t, ownerEnv.do(t, http.MethodDelete, "/api/me/orgs/"+orgID+"/members/"+fourthID, "", nil), http.StatusOK)
	if res := fourthEnv.do(t, http.MethodGet, "/api/me/orgs/"+orgID, "", nil); res.status != http.StatusForbidden && res.status != http.StatusNotFound {
		t.Errorf("removed member org get status = %d", res.status)
	}

	// Owner transfer to member admin: old owner demoted, org owner_account_id updated.
	transfer := ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/owner", mustJSON(t, map[string]any{"accountId": memberID}), nil)
	assertStatus(t, transfer, http.StatusOK)
	var newOwner string
	if err := pool.QueryRow(context.Background(), `SELECT owner_account_id::text FROM orgs WHERE id=$1::text::uuid`, orgID).Scan(&newOwner); err != nil {
		t.Fatalf("load new owner: %v", err)
	}
	if newOwner != memberID {
		t.Errorf("new owner = %s, want %s", newOwner, memberID)
	}
	var oldRole string
	if err := pool.QueryRow(context.Background(), `SELECT role FROM org_members WHERE org_id=$1::text::uuid AND account_id=$2::text::uuid`, orgID, ownerID).Scan(&oldRole); err != nil {
		t.Fatalf("load old owner role: %v", err)
	}
	if oldRole != "admin" {
		t.Errorf("old owner role = %s, want admin", oldRole)
	}
	// Old owner leaves; new owner dissolves the org.
	assertStatus(t, ownerEnv.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/leave", `{}`, nil), http.StatusOK)
	// Non-owner dissolve -> 403 + failed audit.
	if res := ownerEnv.do(t, http.MethodDelete, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"confirmName": "远山新名"}), nil); res.status != http.StatusForbidden && res.status != http.StatusNotFound {
		t.Errorf("non-owner dissolve status = %d", res.status)
	}
	// Missing / mismatched confirmName -> 400 + failed audit, org stays active.
	badDissolve := memberEnv.do(t, http.MethodDelete, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"confirmName": "错误名称"}), nil)
	if badDissolve.status != http.StatusBadRequest {
		t.Errorf("wrong confirmName dissolve status = %d, want 400 (body %s)", badDissolve.status, badDissolve.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.dissolve' AND result='failed' AND meta->>'reason'='confirm_name_mismatch' AND target_id=$1`, orgID); n == 0 {
		t.Error("confirmName mismatch wrote no failed audit")
	}
	dissolve := memberEnv.do(t, http.MethodDelete, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"confirmName": "远山新名"}), nil)
	assertStatus(t, dissolve, http.StatusOK)
	var status string
	var dissolvedAt *time.Time
	if err := pool.QueryRow(context.Background(), `SELECT status, dissolved_at FROM orgs WHERE id=$1::text::uuid`, orgID).Scan(&status, &dissolvedAt); err != nil {
		t.Fatalf("load dissolved org: %v", err)
	}
	if status != "dissolved" || dissolvedAt == nil {
		t.Errorf("org after dissolve = status %s dissolvedAt %v", status, dissolvedAt)
	}
	for _, table := range []string{"org_members", "org_invitations"} {
		if n := countRows(t, pool, `SELECT count(*) FROM `+table+` WHERE org_id=$1::text::uuid`, orgID); n != 0 {
			t.Errorf("%s after dissolve = %d, want 0", table, n)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM app_authorizations WHERE org_id=$1::text::uuid AND status='active'`, orgID); n != 0 {
		t.Errorf("active app authorizations after dissolve = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.dissolve' AND target_id=$1`, orgID); n == 0 {
		t.Error("dissolve wrote no audit")
	}
	// Admin cannot dissolve (no admin org delete endpoint; org delete route gone).
	if res := adminEnv.do(t, http.MethodDelete, "/api/admin/orgs/"+orgID, "", nil); res.status != http.StatusMethodNotAllowed && res.status != http.StatusNotFound {
		t.Errorf("admin DELETE org status = %d, want 404/405", res.status)
	}
}

func TestAdminOrgMemberCreateByUsername(t *testing.T) {
	pool := requireDatabase(t)
	adminEnv, _ := adminLoginEnv(t, pool, randomSuffix(t))
	suffix := randomSuffix(t)
	ownerName := "omco" + suffix
	ownerPass := "org member create owner 123"
	ownerID := seedAccount(t, pool, accountSeed{Username: ownerName, Password: ownerPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, ownerID)
	ownerEnv := newTestEnv(t, pool, nil)
	loginOK(t, ownerEnv, ownerName, ownerPass)
	orgID := createOrgViaRequest(t, pool, ownerEnv, adminEnv, "成员创建组织", ownerName)

	// New username: creates external human account with one-time password and joins with role=admin.
	newUser := "omnew" + suffix
	res := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/members", mustJSON(t, map[string]any{
		"username": newUser, "displayName": "新成员", "role": "admin",
	}), nil)
	body := assertStatus(t, res, http.StatusOK)
	if body["ok"] != true {
		t.Errorf("member create ok = %v", body["ok"])
	}
	acc := objectField(t, body, "account")
	accountID := stringField(t, acc, "id")
	if acc["realm"] != "external" || acc["actorKind"] != "human" || acc["mustChangePassword"] != true {
		t.Errorf("created member account = %v", acc)
	}
	if acc["displayName"] != "新成员" {
		t.Errorf("created member displayName = %v", acc["displayName"])
	}
	if initial := stringField(t, body, "initialPassword"); len(initial) < 10 {
		t.Errorf("initialPassword too short")
	}
	if body["generated"] != true {
		t.Errorf("generated = %v, want true", body["generated"])
	}
	member := objectField(t, body, "member")
	if member["accountId"] != accountID || member["role"] != "admin" || member["status"] != "active" {
		t.Errorf("member = %v", member)
	}
	// Account is external human with customer default template (chat.basic).
	var realm, actorKind string
	var mustChange bool
	if err := pool.QueryRow(context.Background(), `SELECT realm, actor_kind, must_change_password FROM accounts WHERE id=$1::uuid`, accountID).Scan(&realm, &actorKind, &mustChange); err != nil {
		t.Fatalf("load created member: %v", err)
	}
	if realm != "external" || actorKind != "human" || !mustChange {
		t.Errorf("db created member = realm %s kind %s mustChange %v", realm, actorKind, mustChange)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic'`, accountID); n != 1 {
		t.Errorf("created member chat.basic grants = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.member.add' AND meta->>'accountId'=$1`, accountID); n == 0 {
		t.Error("member add wrote no audit")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='account.create' AND target_id=$1`, accountID); n == 0 {
		t.Error("member account creation wrote no account.create audit")
	}
	// Existing username now joins as member (no new account, no initialPassword).
	existingRes := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/members", mustJSON(t, map[string]any{
		"username": newUser, "role": "member",
	}), nil)
	if existingRes.status != http.StatusConflict {
		// Already an active member -> 409
		t.Fatalf("re-add existing active member status = %d, want 409 (body %s)", existingRes.status, existingRes.body)
	}
	// A brand new username with explicit password creates account with that password, generated=false.
	explicitUser := "omexp" + suffix
	explicitPass := "explicit member pass 123"
	expRes := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/members", mustJSON(t, map[string]any{
		"username": explicitUser, "password": explicitPass,
	}), nil)
	expBody := assertStatus(t, expRes, http.StatusOK)
	if expBody["generated"] == true || expBody["initialPassword"] != explicitPass {
		t.Errorf("explicit password member = generated %v initial %v", expBody["generated"], expBody["initialPassword"])
	}
	expID := stringField(t, objectField(t, expBody, "account"), "id")
	expEnv := newTestEnv(t, pool, nil)
	if res := expEnv.login(t, explicitUser, explicitPass); res.status != http.StatusOK {
		t.Errorf("created member login status = %d (body %s)", res.status, res.body)
	}
	// Cleanup created accounts (must not be org owners, so plain cleanup).
	_ = expID
	// PATCH role alias accepts the same body as POST.
	patchRes := adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID+"/members/"+accountID+"/role", mustJSON(t, map[string]any{"role": "member"}), nil)
	assertStatus(t, patchRes, http.StatusOK)
	// Admin org invitation create returns {invitation, code}.
	invRes := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/invitations", mustJSON(t, map[string]any{
		"role": "member", "target": explicitUser,
	}), nil)
	invBody := assertStatus(t, invRes, http.StatusOK)
	if _, hasCode := invBody["code"].(string); !hasCode {
		t.Errorf("admin org invitation create missing code: %v", invBody)
	}
	if _, ok := invBody["invitation"].(map[string]any); !ok {
		t.Errorf("admin org invitation create missing invitation: %v", invBody)
	}
	// PUT org grants body {slugs: []}.
	putGrants := adminEnv.do(t, http.MethodPut, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slugs": []string{"chat.basic"}}), nil)
	assertStatus(t, putGrants, http.StatusOK)
}

func invListRaw(t *testing.T, env *testEnv, orgID string) []byte {
	t.Helper()
	res := env.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/invitations", "", nil)
	assertStatus(t, res, http.StatusOK)
	return res.body
}

func otherOrSelfID(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM accounts WHERE username=$1`, username).Scan(&id); err != nil {
		t.Fatalf("load account id %s: %v", username, err)
	}
	return id
}

// cleanupOwnedOrgsOnRemove removes any orgs owned by accountID before the
// seedAccount cleanup deletes the account (orgs.owner_account_id is RESTRICT).
func cleanupOwnedOrgsOnRemove(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `UPDATE orgs SET status='dissolved', dissolved_at=COALESCE(dissolved_at, now()) WHERE owner_account_id=$1::text::uuid AND status <> 'dissolved'`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM orgs WHERE owner_account_id=$1::text::uuid`, accountID)
	})
}
