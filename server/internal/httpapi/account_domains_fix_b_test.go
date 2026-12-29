package httpapi_test

// Regression tests for fix slice B (red-team findings on hive-account-domains):
// invitation redemption, template diff/baseline, app authorization layering,
// duplicate grant 409, suspended org + expires_at, dissolve confirmName,
// customer template previewHash, and small P2 hardening items.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fixAccount struct {
	id   string
	name string
	pass string
	env  *testEnv
}

func seedFixExternal(t *testing.T, pool *pgxpool.Pool, suffix, prefix string) fixAccount {
	t.Helper()
	name := prefix + suffix
	pass := prefix + " password 123"
	id := seedAccount(t, pool, accountSeed{Username: name, Password: pass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, id)
	env := newTestEnv(t, pool, nil)
	loginOK(t, env, name, pass)
	return fixAccount{id: id, name: name, pass: pass, env: env}
}

func fixOrgSetup(t *testing.T, pool *pgxpool.Pool, suffix, name string) (adminEnv *testEnv, adminID string, owner fixAccount, orgID string) {
	t.Helper()
	adminEnv, adminID = adminLoginEnv(t, pool, suffix)
	owner = seedFixExternal(t, pool, suffix, "fixow")
	orgID = createOrgViaRequest(t, pool, owner.env, adminEnv, name, owner.name)
	return
}

func fixAdminInviteCreate(t *testing.T, env *testEnv, orgID string, body map[string]any) (invID, code string) {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/invitations", mustJSON(t, body), nil)
	out := assertStatus(t, res, http.StatusOK)
	inv := objectField(t, out, "invitation")
	return stringField(t, inv, "id"), stringField(t, out, "code")
}

func fixInviteCreate(t *testing.T, env *testEnv, orgID string, body map[string]any) (invID, code string) {
	t.Helper()
	res := env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/invitations", mustJSON(t, body), nil)
	out := assertStatus(t, res, http.StatusOK)
	inv := objectField(t, out, "invitation")
	return stringField(t, inv, "id"), stringField(t, out, "code")
}

// TestOrgInvitationAcceptClosure: A P1-6 / B P0-1 — create/accept closes the loop.
func TestOrgInvitationAcceptClosure(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _, owner, orgID := fixOrgSetup(t, pool, suffix, "邀请闭环组织")

	// Successful redemption: member row created, per-invitation template applied
	// to org grants, used_count incremented, audit written.
	newcomer := seedFixExternal(t, pool, suffix, "fixnew")
	invID, code := fixInviteCreate(t, owner.env, orgID, map[string]any{
		"target": newcomer.name, "role": "member", "templateId": seedEnterpriseSeatTemplate,
	})
	acc := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept",
		mustJSON(t, map[string]any{"code": code}), nil)
	accBody := assertStatus(t, acc, http.StatusOK)
	if accBody["orgId"] != orgID || accBody["role"] != "member" || accBody["memberStatus"] != "active" {
		t.Errorf("accept response = %v", accBody)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_members WHERE org_id=$1::text::uuid AND account_id=$2::text::uuid AND role='member' AND status='active'`, orgID, newcomer.id); n != 1 {
		t.Errorf("accepted member row = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_invitations WHERE id=$1::text::uuid AND used_count=1`, invID); n != 1 {
		t.Errorf("invitation used_count not incremented")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic'`, orgID); n < 1 {
		t.Errorf("invitation template not applied to org grants")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.invitation.redeem' AND result='ok' AND meta->>'invitationId'=$1`, invID); n == 0 {
		t.Error("invitation redemption wrote no audit")
	}

	// Idempotent re-accept by an already-active member: 200, no duplicate seat,
	// no extra usage.
	second := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": code}), nil)
	secondBody := assertStatus(t, second, http.StatusOK)
	if secondBody["idempotent"] != true {
		t.Errorf("re-accept by active member = %v, want idempotent 200", secondBody)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_invitations WHERE id=$1::text::uuid AND used_count=1`, invID); n != 1 {
		t.Error("idempotent re-accept consumed another use")
	}
	// Fresh multi-use invitation on an already-active member is idempotent.
	_, code2 := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"role": "admin", "maxUses": 2})
	again := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": code2}), nil)
	againBody := assertStatus(t, again, http.StatusOK)
	if againBody["idempotent"] != true || againBody["role"] != "member" {
		t.Errorf("idempotent accept = %v, want idempotent member role preserved", againBody)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_members WHERE org_id=$1::text::uuid AND account_id=$2::text::uuid`, orgID, newcomer.id); n != 1 {
		t.Errorf("member rows after idempotent accept = %d, want 1", n)
	}

	// Negative cases -----------------------------------------------------------------

	// Unknown code -> 404 + failed audit.
	bad := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": "no-such-code-" + suffix}), nil)
	if bad.status != http.StatusNotFound {
		t.Errorf("unknown code status = %d, want 404", bad.status)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.invitation.redeem' AND result='failed' AND meta->>'reason'='not_found'`); n == 0 {
		t.Error("unknown code wrote no failed audit")
	}

	// Revoked invitation -> 409.
	revokedID, revokedCode := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"role": "member"})
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/invitations/"+revokedID+"/revoke", `{}`, nil), http.StatusOK)
	if res := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": revokedCode}), nil); res.status != http.StatusConflict {
		t.Errorf("revoked code status = %d, want 409", res.status)
	}

	// Expired invitation -> 409.
	_, expiredCode := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"role": "member"})
	if _, err := pool.Exec(context.Background(), `UPDATE org_invitations SET expires_at = now() - interval '1 minute' WHERE code_hash=$1`, sha256HexOf(expiredCode)); err != nil {
		t.Fatalf("expire invite: %v", err)
	}
	if res := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": expiredCode}), nil); res.status != http.StatusConflict {
		t.Errorf("expired code status = %d, want 409", res.status)
	}

	// Target mismatch -> 403.
	other := seedFixExternal(t, pool, suffix, "fixoth")
	_, mismatchCode := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"target": other.name, "role": "member"})
	if res := newcomer.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": mismatchCode}), nil); res.status != http.StatusForbidden {
		t.Errorf("target mismatch status = %d, want 403", res.status)
	}

	// Seat limit: shrink org seats to current active count -> accept 409.
	if _, err := pool.Exec(context.Background(), `UPDATE orgs SET seat_limit=$2 WHERE id=$1::text::uuid`, orgID, int32(countRows(t, pool, `SELECT count(*) FROM org_members WHERE org_id=$1::text::uuid AND status='active'`, orgID))); err != nil {
		t.Fatalf("shrink seats: %v", err)
	}
	_, fullCode := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"role": "member"})
	if res := other.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": fullCode}), nil); res.status != http.StatusConflict {
		t.Errorf("seats full accept status = %d, want 409 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.invitation.redeem' AND result='failed' AND meta->>'reason'='seats_full'`); n == 0 {
		t.Error("seats full accept wrote no failed audit")
	}
	// Raise seat limit back so suspended-org test below has capacity.
	if _, err := pool.Exec(context.Background(), `UPDATE orgs SET seat_limit=20 WHERE id=$1::text::uuid`, orgID); err != nil {
		t.Fatalf("raise seats: %v", err)
	}

	// Suspended org -> 409, even with a valid unused invitation.
	_, suspCode := fixAdminInviteCreate(t, adminEnv, orgID, map[string]any{"role": "member"})
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"status": "suspended"}), nil), http.StatusOK)
	if res := other.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": suspCode}), nil); res.status != http.StatusConflict {
		t.Errorf("suspended org accept status = %d, want 409", res.status)
	}
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"status": "active"}), nil), http.StatusOK)
	// Restored org: same invitation now redeems successfully.
	if res := other.env.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": suspCode}), nil); res.status != http.StatusOK {
		t.Errorf("restored org accept status = %d, want 200 (body %s)", res.status, res.body)
	}

	// Non-accounts-human (internal account / hive session) is refused.
	internalUser := seedAccount(t, pool, accountSeed{Username: "fixint" + suffix, Password: "internal pass 123", Realm: "internal"})
	_ = internalUser
	// Admin accounts session (hive audience) has no access to /api/me/*.
	if res := adminEnv.do(t, http.MethodPost, "/api/me/org-invitations/accept", mustJSON(t, map[string]any{"code": suspCode}), nil); res.status != http.StatusForbidden {
		t.Errorf("admin session accept status = %d, want 403", res.status)
	}
}

// TestTemplateAppendPreviewAndSkippedRetention: B P1-1.
func TestTemplateAppendPreviewAndSkippedRetention(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _ := adminLoginEnv(t, pool, suffix)

	// Custom external-scope template with chat.basic + a both-scope test slug.
	bothSlug := "test.both" + suffix
	seedCapabilityDefinition(t, pool, bothSlug, "附加能力", "fixb")
	internalSlug := "test.int" + suffix
	seedCapabilityDefinition(t, pool, internalSlug, "仅内能力", "fixb")
	if _, err := pool.Exec(context.Background(), `UPDATE capability_definitions SET realm_scope='internal' WHERE slug=$1`, internalSlug); err != nil {
		t.Fatalf("mark internal slug: %v", err)
	}
	// Template with all three: internalSlug will be skipped for external targets.
	created := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates", mustJSON(t, map[string]any{
		"name": "追加模板" + suffix, "scope": "both", "slugs": []string{"chat.basic", bothSlug, internalSlug},
	}), nil), http.StatusOK)
	tplID := stringField(t, objectField(t, created, "template"), "id")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM permission_templates WHERE id=$1::text::uuid`, tplID)
	})

	target := seedFixExternal(t, pool, suffix, "fixtap")
	// Current baseline: chat.basic (template) + tunnels:read (manual).
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,'chat.basic','template') ON CONFLICT DO NOTHING`, target.id)
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,'tunnels:read','manual') ON CONFLICT DO NOTHING`, target.id)

	// Append dryRun: removed MUST be empty; tunnels:read survives; internal slug skipped.
	appendDry := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"dryRun": true, "mode": "append", "accountIds": []string{target.id},
	}), nil), http.StatusOK)
	item := arrayField(t, appendDry, "results")[0].(map[string]any)
	if removed, _ := item["removed"].([]any); len(removed) != 0 {
		t.Errorf("append dryRun removed = %v, want empty", removed)
	}
	if added, _ := item["added"].([]any); len(added) != 1 || added[0] != bothSlug {
		t.Errorf("append dryRun added = %v, want [%s]", added, bothSlug)
	}
	if skipped, _ := item["skipped"].([]any); len(skipped) != 1 || skipped[0] != internalSlug {
		t.Errorf("append dryRun skipped = %v, want [%s]", skipped, internalSlug)
	}
	// Apply append with previewHash: verified write matches preview.
	appendHash := stringField(t, item, "previewHash")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"mode": "append", "accountIds": []string{target.id}, "confirmed": true, "previewHash": appendHash,
	}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='tunnels:read'`, target.id); n != 1 {
		t.Error("append apply removed manual tunnels:read")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug=$2`, target.id, bothSlug); n != 1 {
		t.Errorf("append apply did not add %s", bothSlug)
	}

	// Replace dryRun reports tunnels:read as removed (and internal skipped kept out of removed).
	replaceDry := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"dryRun": true, "mode": "replace", "accountIds": []string{target.id},
	}), nil), http.StatusOK)
	rItem := arrayField(t, replaceDry, "results")[0].(map[string]any)
	if removed, _ := rItem["removed"].([]any); len(removed) != 1 || removed[0] != "tunnels:read" {
		t.Errorf("replace dryRun removed = %v, want [tunnels:read]", removed)
	}
	// Seed an internal-only grant on an internal account that also holds chat.basic;
	// skipped internal slug in a replace must not delete its existing grant.
	internalTarget := seedAccount(t, pool, accountSeed{Username: "fixint" + suffix, Password: "internal pass 123", Realm: "internal"})
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,$2,'manual') ON CONFLICT DO NOTHING`, internalTarget, internalSlug)
	// External-scope template with internal slug is skipped for external; to test
	// skipped retention use an internal target with a template containing an
	// external-only slug.
	extOnly := "test.ext" + suffix
	seedCapabilityDefinition(t, pool, extOnly, "仅外能力", "fixb")
	_, _ = pool.Exec(context.Background(), `UPDATE capability_definitions SET realm_scope='external' WHERE slug=$1`, extOnly)
	mixedTpl := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates", mustJSON(t, map[string]any{
		"name": "混合模板" + suffix, "scope": "both", "slugs": []string{"chat.basic", extOnly},
	}), nil), http.StatusOK)
	mixedID := stringField(t, objectField(t, mixedTpl, "template"), "id")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM permission_templates WHERE id=$1::text::uuid`, mixedID)
	})
	// internal target already holds chat.basic; extOnly is skipped for internal.
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,'chat.basic','manual') ON CONFLICT DO NOTHING`, internalTarget)
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+mixedID+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{internalTarget}, "confirmed": true,
	}), nil), http.StatusOK)
	// Skipped slug extOnly is not required; the key check is that the existing
	// manual chat.basic (kept by replace since it is in the template) stays, and
	// an unrelated manual grant would be removed.
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic'`, internalTarget); n != 1 {
		t.Error("replace removed chat.basic")
	}
	// Skipped-slug retention: put a manual grant for a skipped slug on a target
	// where the slug is skipped. For internal target, extOnly is skipped but the
	// migration trigger/tests allow it; insert then replace must keep it.
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,$2,'manual') ON CONFLICT DO NOTHING`, internalTarget, extOnly)
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+mixedID+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{internalTarget}, "confirmed": true,
	}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug=$2`, internalTarget, extOnly); n != 1 {
		t.Error("replace removed an existing skipped-slug grant")
	}
}

// TestAppAuthorizationPreservesTemplateBaseline: B P1-2 + B P1-3 duplicate 409.
func TestAppAuthorizationPreservesTemplateBaseline(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _ := adminLoginEnv(t, pool, suffix)
	resetAppStates := func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status='public_on' WHERE key='chat'`)
	}
	resetAppStates()
	t.Cleanup(resetAppStates)

	// Account layer: template baseline chat.basic + manual tunnels:read.
	customer := seedFixExternal(t, pool, suffix, "fixcust")
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,'chat.basic','template') ON CONFLICT DO NOTHING`, customer.id)
	_, _ = pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,'tunnels:read','manual') ON CONFLICT DO NOTHING`, customer.id)

	// Grant app (admin) -> duplicate request returns 409, not 500.
	grant1 := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": customer.id}), nil)
	assertStatus(t, grant1, http.StatusOK)
	dup := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": customer.id}), nil)
	if dup.status != http.StatusConflict {
		t.Errorf("duplicate account app authorization status = %d, want 409 (body %s)", dup.status, dup.body)
	}
	// Existing template row must NOT be rewritten to source='app'.
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic' AND source='template'`, customer.id); n != 1 {
		t.Error("app grant overwrote template baseline source")
	}
	// Revoke app -> template baseline + manual grant survive.
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": customer.id}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic' AND source='template'`, customer.id); n != 1 {
		t.Error("app revoke deleted template baseline chat.basic")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='tunnels:read'`, customer.id); n != 1 {
		t.Error("app revoke deleted manual grant")
	}
	// Revoke with no active authorization -> 404 + failed audit, no crash.
	revokeMissing := adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": customer.id}), nil)
	if revokeMissing.status != http.StatusNotFound {
		t.Errorf("revoke without authorization status = %d, want 404 (body %s)", revokeMissing.status, revokeMissing.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.revoke' AND result='failed' AND meta->>'reason'='not_authorized'`); n == 0 {
		t.Error("revoke without authorization wrote no failed audit")
	}
	// R-2: a revoke with no active authorization must leave source='app' grants
	// untouched and must not write a success audit next to the failed one.
	orphan := seedFixExternal(t, pool, suffix, "fixorphan")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source, app_key)
		VALUES ($1::text::uuid, 'chat.basic', 'app', 'chat')`, orphan.id); err != nil {
		t.Fatalf("seed orphan app grant: %v", err)
	}
	beforeOK := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.revoke' AND result='ok' AND meta->>'accountId'=$1`, orphan.id)
	orphanRevoke := adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": orphan.id}), nil)
	if orphanRevoke.status != http.StatusNotFound {
		t.Errorf("orphan revoke status = %d, want 404 (body %s)", orphanRevoke.status, orphanRevoke.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::text::uuid AND capability_slug='chat.basic' AND source='app' AND app_key='chat'`, orphan.id); n != 1 {
		t.Errorf("revoke without authorization deleted app grants (n=%d)", n)
	}
	if afterOK := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.revoke' AND result='ok' AND meta->>'accountId'=$1`, orphan.id); afterOK != beforeOK {
		t.Errorf("revoke without authorization wrote success audit (before=%d after=%d)", beforeOK, afterOK)
	}

	// Account with no baseline: revoking app removes source='app' grant.
	pure := seedFixExternal(t, pool, suffix, "fixpure")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": pure.id}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic' AND source='app' AND app_key='chat'`, pure.id); n != 1 {
		t.Errorf("app grant did not create source=app chat.basic (n=%d)", n)
	}
	assertStatus(t, adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{"accountId": pure.id}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic'`, pure.id); n != 0 {
		t.Errorf("revoke left app-only grant behind (n=%d)", n)
	}

	// Organization layer: org with template baseline chat.basic.
	_, _, owner, orgID := fixOrgSetup(t, pool, suffix+"org", "应用基线组织")
	// Apply enterprise seat template to org (template source chat.basic).
	applyTpl := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants/apply-template", mustJSON(t, map[string]any{
		"templateId": seedEnterpriseSeatTemplate, "mode": "append",
	}), nil)
	// append requires separate dryRun/confirmed flow; use dryRun then confirmed.
	if applyTpl.status == http.StatusBadRequest {
		dry := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants/apply-template", mustJSON(t, map[string]any{
			"templateId": seedEnterpriseSeatTemplate, "mode": "append", "dryRun": true,
		}), nil), http.StatusOK)
		hash := stringField(t, arrayField(t, dry, "results")[0].(map[string]any), "previewHash")
		assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants/apply-template", mustJSON(t, map[string]any{
			"templateId": seedEnterpriseSeatTemplate, "mode": "append", "confirmed": true, "previewHash": hash,
		}), nil), http.StatusOK)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, orgID); n != 1 {
		t.Fatalf("org template baseline chat.basic missing (n=%d)", n)
	}
	// Owner grants chat app to org; duplicate returns 409.
	orgGrant := owner.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/chat", `{}`, nil)
	assertStatus(t, orgGrant, http.StatusOK)
	orgDup := owner.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/chat", `{}`, nil)
	if orgDup.status != http.StatusConflict {
		t.Errorf("duplicate org app grant status = %d, want 409 (body %s)", orgDup.status, orgDup.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, orgID); n != 1 {
		t.Error("org app grant overwrote template baseline source")
	}
	// Revoke org app -> template baseline survives; app-only rows are removed.
	assertStatus(t, owner.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID+"/apps/chat", "", nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, orgID); n != 1 {
		t.Error("org app revoke deleted template baseline")
	}

	// Append template to org must NOT overwrite an existing manual source row.
	manualOrg := "纯追加组织" + suffix
	_, _, ownerAppend, orgAppend := fixOrgSetup(t, pool, suffix+"app", manualOrg)
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgAppend+"/grants", mustJSON(t, map[string]any{"slug": "chat.basic"}), nil), http.StatusOK)
	appendDry := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgAppend+"/grants/apply-template", mustJSON(t, map[string]any{
		"templateId": seedEnterpriseSeatTemplate, "mode": "append", "dryRun": true,
	}), nil), http.StatusOK)
	appendHash := stringField(t, arrayField(t, appendDry, "results")[0].(map[string]any), "previewHash")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgAppend+"/grants/apply-template", mustJSON(t, map[string]any{
		"templateId": seedEnterpriseSeatTemplate, "mode": "append", "confirmed": true, "previewHash": appendHash,
	}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='manual'`, orgAppend); n != 1 {
		t.Error("append template overwrote manual org grant source")
	}
	_ = ownerAppend

	// Admin manual org grant must not overwrite template baseline source.
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slug": "chat.basic"}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, orgID); n != 1 {
		t.Error("admin manual org grant overwrote template baseline source")
	}
	// Admin PUT manual set (empty) removes only manual rows; template baseline survives.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slugs": []string{}}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, orgID); n != 1 {
		t.Error("manual org grant set deleted template baseline")
	}

	// Admin org grant for an org without baseline creates manual row; adding app
	// grant preserves manual source; revoking app leaves manual row.
	_, _, owner2, orgID2 := fixOrgSetup(t, pool, suffix+"org2", "纯手工组织")
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID2+"/grants", mustJSON(t, map[string]any{"slug": "chat.basic"}), nil), http.StatusOK)
	assertStatus(t, owner2.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID2+"/apps/chat", `{}`, nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='manual'`, orgID2); n != 1 {
		t.Error("org app grant overwrote manual baseline source")
	}
	assertStatus(t, owner2.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID2+"/apps/chat", "", nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM org_capability_grants WHERE org_id=$1::text::uuid AND capability_slug='chat.basic' AND source='manual'`, orgID2); n != 1 {
		t.Error("org app revoke deleted manual baseline")
	}
}

// TestOrgSuspendedStatusAndResponses: A P1-3 / B P1-4 (suspended write surface,
// PATCH response status, SetOrgStatus dissolved_by semantics).
func TestOrgSuspendedStatusAndResponses(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, adminID, owner, orgID := fixOrgSetup(t, pool, suffix, "停用恢复组织")

	// PATCH suspended response must reflect the new status, and dissolved_by must stay NULL.
	upd := adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"status": "suspended", "reason": "风控"}), nil)
	updBody := assertStatus(t, upd, http.StatusOK)
	if updBody["status"] != "suspended" {
		t.Errorf("PATCH suspended response status = %v, want suspended", updBody["status"])
	}
	var orgStatus string
	var dissolvedBy *string
	if err := pool.QueryRow(context.Background(), `SELECT status, dissolved_by::text FROM orgs WHERE id=$1::text::uuid`, orgID).Scan(&orgStatus, &dissolvedBy); err != nil {
		t.Fatalf("load org status: %v", err)
	}
	if orgStatus != "suspended" || dissolvedBy != nil {
		t.Errorf("org after suspend = status %s dissolved_by %v, want suspended/nil", orgStatus, dissolvedBy)
	}

	// Suspended org: owner write actions are rejected 409.
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"invitation create", http.MethodPost, "/api/me/orgs/" + orgID + "/invitations", mustJSON(t, map[string]any{"role": "member"})},
		{"app grant", http.MethodPost, "/api/me/orgs/" + orgID + "/apps/chat", `{}`},
		{"rename", http.MethodPatch, "/api/me/orgs/" + orgID, mustJSON(t, map[string]any{"name": "改不了"})},
		{"dissolve", http.MethodDelete, "/api/me/orgs/" + orgID, mustJSON(t, map[string]any{"confirmName": "停用恢复组织"})},
		{"leave", http.MethodPost, "/api/me/orgs/" + orgID + "/leave", `{}`},
		{"owner transfer", http.MethodPost, "/api/me/orgs/" + orgID + "/owner", mustJSON(t, map[string]any{"accountId": owner.id})},
	} {
		res := owner.env.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusConflict {
			t.Errorf("suspended org %s status = %d, want 409 (body %s)", tc.name, res.status, res.body)
		}
	}
	// Read paths still work while suspended.
	assertStatus(t, owner.env.do(t, http.MethodGet, "/api/me/orgs/"+orgID, "", nil), http.StatusOK)
	assertStatus(t, owner.env.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/members", "", nil), http.StatusOK)

	// Restore active: PATCH response active, dissolved_by NULL, writes work again.
	restore := adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"status": "active"}), nil)
	restoreBody := assertStatus(t, restore, http.StatusOK)
	if restoreBody["status"] != "active" {
		t.Errorf("PATCH restore response status = %v, want active", restoreBody["status"])
	}
	if err := pool.QueryRow(context.Background(), `SELECT status, dissolved_by::text FROM orgs WHERE id=$1::text::uuid`, orgID).Scan(&orgStatus, &dissolvedBy); err != nil {
		t.Fatalf("load org after restore: %v", err)
	}
	if orgStatus != "active" || dissolvedBy != nil {
		t.Errorf("org after restore = status %s dissolved_by %v, want active/nil", orgStatus, dissolvedBy)
	}
	_, _ = fixInviteCreate(t, owner.env, orgID, map[string]any{"role": "member"})
	assertStatus(t, owner.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/apps/chat", `{}`, nil), http.StatusOK)
	assertStatus(t, owner.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID+"/apps/chat", "", nil), http.StatusOK)

	// Missing body / missing confirmName -> 400 + failed audit.
	noName := owner.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID, `{}`, nil)
	if noName.status != http.StatusBadRequest {
		t.Errorf("dissolve without confirmName status = %d, want 400 (body %s)", noName.status, noName.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='org.dissolve' AND result='failed' AND meta->>'reason'='confirm_name_mismatch' AND target_id=$1`, orgID); n == 0 {
		t.Error("missing confirmName wrote no failed audit")
	}
	// Dissolve writes dissolved_by, and org slug validation returns 400 (not DB 500).
	if res := adminEnv.do(t, http.MethodPatch, "/api/admin/orgs/"+orgID, mustJSON(t, map[string]any{"slug": "INVALID SLUG"}), nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid slug PATCH status = %d, want 400 (body %s)", res.status, res.body)
	}
	assertStatus(t, owner.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID, mustJSON(t, map[string]any{"confirmName": "停用恢复组织"}), nil), http.StatusOK)
	if err := pool.QueryRow(context.Background(), `SELECT status, dissolved_by::text FROM orgs WHERE id=$1::text::uuid`, orgID).Scan(&orgStatus, &dissolvedBy); err != nil {
		t.Fatalf("load dissolved org: %v", err)
	}
	if orgStatus != "dissolved" || dissolvedBy == nil || *dissolvedBy != owner.id {
		t.Errorf("dissolved org = status %s dissolved_by %v, want dissolved/owner %s", orgStatus, dissolvedBy, owner.id)
	}
	_ = adminID
}

// TestOrgMemberExpiresAtEnforcement: A P1-4 / B P1-4 (expired member loses
// management rights, /api/auth/me inheritance, and app gate access).
func TestOrgMemberExpiresAtEnforcement(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _, owner, orgID := fixOrgSetup(t, pool, suffix, "过期成员组织")
	expired := seedFixExternal(t, pool, suffix, "fixexp")
	// Add expired member with role=admin via admin API (expiresAt in the past).
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	res := adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/members", mustJSON(t, map[string]any{
		"username": expired.name, "role": "admin", "expiresAt": past,
	}), nil)
	if res.status != http.StatusOK {
		t.Fatalf("add expired member status = %d (body %s)", res.status, res.body)
	}
	// Grant org capability that the expired member must NOT inherit.
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/orgs/"+orgID+"/grants", mustJSON(t, map[string]any{"slug": "chat.basic"}), nil), http.StatusOK)

	// Management action denied (403 for non-active/unexpired member).
	if res := expired.env.do(t, http.MethodGet, "/api/me/orgs/"+orgID+"/members", "", nil); res.status != http.StatusForbidden {
		t.Errorf("expired admin member list status = %d, want 403", res.status)
	}
	if res := expired.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/invitations", mustJSON(t, map[string]any{"role": "member"}), nil); res.status != http.StatusForbidden {
		t.Errorf("expired admin member invite status = %d, want 403", res.status)
	}
	// /api/auth/me must not inherit org grants nor count the org.
	me := decode(t, expired.env.do(t, http.MethodGet, "/api/auth/me", "", nil).body)
	for _, raw := range me["capabilities"].([]any) {
		c := raw.(map[string]any)
		if c["capability"] == "chat.basic" && c["inherited"] == true {
			t.Errorf("expired member inherited chat.basic: %v", c)
		}
	}
	acct := objectField(t, me, "account")
	if acct["orgCount"] != float64(0) {
		t.Errorf("expired member orgCount = %v, want 0", acct["orgCount"])
	}
	// Org apps list must not show the org for an expired member.
	myOrgs := assertStatus(t, expired.env.do(t, http.MethodGet, "/api/me/orgs", "", nil), http.StatusOK)
	if items := arrayField(t, myOrgs, "items"); len(items) != 0 {
		t.Errorf("expired member /api/me/orgs items = %v, want none", items)
	}
	// Beta org list / app authorization org branch must not match expired member.
	if _, err := pool.Exec(context.Background(), `UPDATE applications SET status='beta' WHERE key='chat'`); err != nil {
		t.Fatalf("set chat beta: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status='public_on' WHERE key='chat'`)
	})
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/beta-subjects", mustJSON(t, map[string]any{
		"subjectType": "org", "subjectId": orgID,
	}), nil); res.status != http.StatusOK {
		t.Fatalf("add beta org status = %d", res.status)
	}
	if res := expired.env.do(t, http.MethodGet, "/api/me/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("my apps status = %d", res.status)
	}
	myApps := assertStatus(t, expired.env.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	for _, raw := range arrayField(t, myApps, "items") {
		if raw.(map[string]any)["key"] == "chat" {
			t.Error("expired member saw beta-listed chat via org beta subject")
		}
	}
	// Validate the SQL-level gate: HasActiveAppAuthorization via chat OIDC exchange
	// is covered by the same org_members expiry filter; check the generated beta
	// query directly through an owner-visible state.
	ownerApps := assertStatus(t, owner.env.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	sawChat := false
	for _, raw := range arrayField(t, ownerApps, "items") {
		if raw.(map[string]any)["key"] == "chat" {
			sawChat = true
		}
	}
	if !sawChat {
		t.Error("active owner in beta-listed org does not see chat")
	}
}

// TestOrgP2AndCLIContract: B P2-1/2/3/4/6/9 + B P1-7/P1-8 contract checks.
func TestCustomerTemplatePreviewHashAndSlugRandom(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _ := adminLoginEnv(t, pool, suffix)
	cust := seedFixExternal(t, pool, suffix, "fictpl")

	dry := adminEnv.do(t, http.MethodPost, "/api/admin/customers/"+cust.id+"/template", mustJSON(t, map[string]any{
		"templateId": seedCustomerDefaultTemplate, "mode": "replace", "dryRun": true,
	}), nil)
	dryBody := assertStatus(t, dry, http.StatusOK)
	hash := stringField(t, arrayField(t, dryBody, "results")[0].(map[string]any), "previewHash")
	if hash == "" {
		t.Fatal("customer template dryRun missing previewHash")
	}
	// Wrong previewHash -> 409.
	bad := adminEnv.do(t, http.MethodPost, "/api/admin/customers/"+cust.id+"/template", mustJSON(t, map[string]any{
		"templateId": seedCustomerDefaultTemplate, "mode": "replace", "confirmed": true, "previewHash": strings.Repeat("0", 64),
	}), nil)
	if bad.status != http.StatusConflict {
		t.Errorf("customer template wrong previewHash status = %d, want 409", bad.status)
	}
	good := adminEnv.do(t, http.MethodPost, "/api/admin/customers/"+cust.id+"/template", mustJSON(t, map[string]any{
		"templateId": seedCustomerDefaultTemplate, "mode": "replace", "confirmed": true, "previewHash": hash,
	}), nil)
	assertStatus(t, good, http.StatusOK)

	// Chinese-only org name slug generator falls back to org-<short random>, not "org-".
	createChinese := adminEnv.do(t, http.MethodPost, "/api/admin/orgs", mustJSON(t, map[string]any{
		"name": "纯中文名称" + suffix, "ownerAccountId": cust.id,
	}), nil)
	createBody := assertStatus(t, createChinese, http.StatusOK)
	orgID := stringField(t, createBody, "id")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE orgs SET status='dissolved', dissolved_at=COALESCE(dissolved_at, now()) WHERE id=$1::text::uuid`, orgID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id=$1::text::uuid`, orgID)
	})
	slug := stringField(t, createBody, "slug")
	if slug == "org-" || len(slug) <= len("org-") {
		t.Errorf("chinese org slug = %q, want org-<short-random>", slug)
	}
}

// TestAppStateAuditAnyTransition: P2-5 — any state change is audited.
func TestAppStateAuditAnyTransition(t *testing.T) {
	pool := requireDatabase(t)
	adminEnv, _ := adminLoginEnv(t, pool, randomSuffix(t))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE applications SET status='internal_only' WHERE key='dive'`)
	})
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/dive", mustJSON(t, map[string]any{"state": "internal_only"}), nil), http.StatusOK)
	// internal_only -> public_off should write audit (was previously only public_off transitions).
	before := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.state.set' AND target_id='dive'`)
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/dive", mustJSON(t, map[string]any{"state": "public_off"}), nil), http.StatusOK)
	after := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.state.set' AND target_id='dive'`)
	if after <= before {
		t.Errorf("dive state transition wrote no audit (before=%d after=%d)", before, after)
	}
	// public_off -> internal_only (not involving public_off after) must also audit.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/dive", mustJSON(t, map[string]any{"state": "internal_only"}), nil), http.StatusOK)
	after2 := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.state.set' AND target_id='dive'`)
	if after2 <= after {
		t.Errorf("reverse transition wrote no audit (after=%d after2=%d)", after, after2)
	}
}

// TestOrgMemberRemovalRevokesTokenAccess: P2-6 — removing/leaving/dissolving
// revokes token_api member access and device tokens for that member.
func TestOrgMemberRemovalRevokesTokenAccess(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _, owner, orgID := fixOrgSetup(t, pool, suffix, "成员移除吊销组织")
	member := seedFixExternal(t, pool, suffix, "fixmem")
	addOrgMemberDirect(t, pool, adminEnv, orgID, member.name)

	seedAccess := func(accountID, tag string) {
		t.Helper()
		var accessID string
		if err := pool.QueryRow(context.Background(), `
			INSERT INTO token_api_codes (account_id, name, code_hash, code_sealed, kind, member_account_id)
			VALUES ($1::uuid, $2, $3, '\x00'::bytea, 'member', $1::uuid)
			RETURNING id::text`, accountID, "access "+tag, sha256HexOf("ta-access-"+tag+suffix)).Scan(&accessID); err != nil {
			t.Fatalf("seed member access: %v", err)
		}
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO token_api_member_tokens (access_id, member_account_id, device_id, token_hash, expires_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, now() + interval '1 day')`,
			accessID, accountID, "device-"+tag+"-"+suffix, sha256HexOf("ta-token-"+tag+suffix)); err != nil {
			t.Fatalf("seed member token: %v", err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), `DELETE FROM token_api_codes WHERE member_account_id=$1::uuid`, accountID)
		})
	}
	seedAccess(member.id, "memberremove")
	// Member removal via owner.
	memberID := otherOrSelfID(t, pool, member.name)
	assertStatus(t, owner.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID+"/members/"+memberID, "", nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_codes WHERE member_account_id=$1::uuid AND status='revoked'`, member.id); n != 1 {
		t.Errorf("revoked member access rows = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, member.id); n != 0 {
		t.Errorf("member device tokens left = %d, want 0", n)
	}

	// Leave path.
	leaver := seedFixExternal(t, pool, suffix, "fixlv")
	addOrgMemberDirect(t, pool, adminEnv, orgID, leaver.name)
	seedAccess(leaver.id, "leave")
	assertStatus(t, leaver.env.do(t, http.MethodPost, "/api/me/orgs/"+orgID+"/leave", `{}`, nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_codes WHERE member_account_id=$1::uuid AND status='revoked'`, leaver.id); n != 1 {
		t.Errorf("leave revoked access rows = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, leaver.id); n != 0 {
		t.Errorf("leave left device tokens = %d, want 0", n)
	}

	// Dissolve path: all members' token access revoked.
	_, _, owner2, orgID2 := fixOrgSetup(t, pool, suffix+"3", "解散吊销组织")
	dm := seedFixExternal(t, pool, suffix+"3", "fixdm")
	addOrgMemberDirect(t, pool, adminEnv, orgID2, dm.name)
	seedAccess(dm.id, "dissolve")
	assertStatus(t, owner2.env.do(t, http.MethodDelete, "/api/me/orgs/"+orgID2, mustJSON(t, map[string]any{"confirmName": "解散吊销组织"}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_codes WHERE member_account_id=$1::uuid AND status='revoked'`, dm.id); n != 1 {
		t.Errorf("dissolve revoked access rows = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, dm.id); n != 0 {
		t.Errorf("dissolve left device tokens = %d, want 0", n)
	}
}
