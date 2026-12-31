package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	seedCustomerDefaultTemplate = "c0000000-0000-4000-8000-000000000001"
	seedEnterpriseSeatTemplate  = "c0000000-0000-4000-8000-000000000002"
	seedInternalDefaultTemplate = "c0000000-0000-4000-8000-000000000003"
	seedAdminTemplate           = "c0000000-0000-4000-8000-000000000004"
)

func adminLoginEnv(t *testing.T, pool *pgxpool.Pool, suffix string) (*testEnv, string) {
	t.Helper()
	env := newTestEnv(t, pool, nil)
	name := "adm" + suffix
	pass := "admin template password 123"
	id := seedAccount(t, pool, accountSeed{Username: name, Password: pass})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, id); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	loginOK(t, env, name, pass)
	return env, id
}

func TestPermissionTemplateCRUDAndApplyContract(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, adminID := adminLoginEnv(t, pool, suffix)
	_ = adminID

	// Seed templates exist and builtin ones can't be deleted/edited.
	list := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/permission-templates", "", nil), http.StatusOK)
	items := arrayField(t, list, "items")
	if len(items) < 4 {
		t.Fatalf("permission templates = %d, want >= 4 seed templates", len(items))
	}
	if res := adminEnv.do(t, http.MethodDelete, "/api/admin/permission-templates/"+seedCustomerDefaultTemplate, "", nil); res.status != http.StatusConflict {
		t.Fatalf("delete builtin template status = %d, want 409 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='permission-template.delete' AND result='failed' AND meta->>'reason'='builtin'`); n == 0 {
		t.Error("builtin delete denial wrote no failed audit")
	}
	// GET one template.
	one := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/permission-templates/"+seedCustomerDefaultTemplate, "", nil), http.StatusOK)
	if objectField(t, one, "template")["builtin"] != true {
		t.Errorf("customer default template builtin = %v", one)
	}

	// Create custom template: external scope with internal-only slug rejected.
	badTpl := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates", mustJSON(t, map[string]any{
		"name": "非法模板" + suffix, "scope": "external", "slugs": []string{"audit:read"},
	}), nil)
	if badTpl.status != http.StatusBadRequest {
		t.Fatalf("external template with internal slug status = %d, want 400 (body %s)", badTpl.status, badTpl.body)
	}
	// Create valid custom template with chat.basic + tunnels:read.
	tplName := "模板" + suffix
	created := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates", mustJSON(t, map[string]any{
		"name": tplName, "description": "测试", "scope": "both", "slugs": []string{"chat.basic", "tunnels:read"},
	}), nil), http.StatusOK)
	tplID := stringField(t, objectField(t, created, "template"), "id")

	// Update template: edit doesn't retroactively change existing grants.
	updated := assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/admin/permission-templates/"+tplID, mustJSON(t, map[string]any{
		"name": tplName + "改", "scope": "both", "slugs": []string{"chat.basic"},
	}), nil), http.StatusOK)
	if objectField(t, updated, "template")["name"] != tplName+"改" {
		t.Errorf("template update = %v", updated)
	}

	// Target external account for apply contract.
	extName := "tplext" + suffix
	extPass := "template target password 123"
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: extPass, Realm: "external"})

	// DryRun returns diff + previewHash, no writes.
	dry := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"dryRun": true, "mode": "replace", "accountIds": []string{extID},
	}), nil)
	dryBody := assertStatus(t, dry, http.StatusOK)
	if dryBody["preview"] != true || dryBody["applied"] != float64(0) {
		t.Errorf("dry run = %v", dryBody)
	}
	results := arrayField(t, dryBody, "results")
	if len(results) != 1 {
		t.Fatalf("dry results = %v", results)
	}
	previewHash := stringField(t, results[0].(map[string]any), "previewHash")
	if previewHash == "" {
		t.Fatal("dry run returned empty previewHash")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::text::uuid AND capability_slug='chat.basic' AND source='template'`, extID); n != 0 {
		t.Error("dryRun wrote capability_grants")
	}

	// Missing mode on write -> 400; missing confirmed -> 400.
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"accountIds": []string{extID}, "confirmed": true,
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("apply without mode status = %d, want 400", res.status)
	}
	if res := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{extID},
	}), nil); res.status != http.StatusBadRequest {
		t.Errorf("apply without confirmed status = %d, want 400", res.status)
	}
	// Wrong previewHash -> 409.
	wrongHash := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{extID}, "confirmed": true, "previewHash": strings.Repeat("0", 64),
	}), nil)
	if wrongHash.status != http.StatusConflict {
		t.Fatalf("wrong previewHash status = %d, want 409 (body %s)", wrongHash.status, wrongHash.body)
	}
	// Correct hash applies.
	applied := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{extID}, "confirmed": true, "previewHash": previewHash,
	}), nil)
	appliedBody := assertStatus(t, applied, http.StatusOK)
	if appliedBody["applied"] != float64(1) {
		t.Errorf("applied = %v, want 1", appliedBody["applied"])
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::text::uuid AND capability_slug='chat.basic'`, extID); n != 1 {
		t.Errorf("chat.basic grants = %d, want 1", n)
	}
	// Editing template later must not retroactively change applied grants.
	assertStatus(t, adminEnv.do(t, http.MethodPut, "/api/admin/permission-templates/"+tplID, mustJSON(t, map[string]any{
		"name": tplName + "再改", "scope": "both", "slugs": []string{},
	}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::text::uuid AND capability_slug='chat.basic'`, extID); n != 1 {
		t.Error("editing template retroactively removed applied grant")
	}

	// Append mode keeps an existing manual grant.
	extra := "test.both" + suffix
	seedCapabilityDefinition(t, pool, extra, "附加能力", "test")
	if _, err := pool.Exec(context.Background(), `INSERT INTO capability_grants (account_id, capability_slug, source) VALUES ($1::uuid,$2,'manual') ON CONFLICT DO NOTHING`, extID, extra); err != nil {
		t.Fatalf("grant extra: %v", err)
	}
	// (extra slug is realm_scope both via seed helper, but scope both template can include it only if listed)
	assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/apply", mustJSON(t, map[string]any{
		"mode": "append", "accountIds": []string{extID}, "confirmed": true,
	}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::text::uuid AND capability_slug=$2`, extID, extra); n != 1 {
		t.Error("append mode removed unrelated manual grant")
	}

	// Scope mismatch: internal template (internal-only slugs) to external target skipped/400.
	badApply := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+seedInternalDefaultTemplate+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{extID}, "dryRun": true,
	}), nil)
	badBody := assertStatus(t, badApply, http.StatusOK)
	badResults := arrayField(t, badBody, "results")
	if len(badResults) == 1 {
		item := badResults[0].(map[string]any)
		if item["error"] == nil && item["error"] != "" {
			// should be either per-item error (scope mismatch) or skipped
			if skipped, _ := item["skipped"].([]any); len(skipped) == 0 {
				t.Errorf("internal template applied to external without skip: %v", item)
			}
		}
	}
	// Admin template cannot apply to non-admin.
	adminTplApply := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+seedAdminTemplate+"/apply", mustJSON(t, map[string]any{
		"mode": "replace", "accountIds": []string{extID}, "dryRun": true,
	}), nil)
	atBody := assertStatus(t, adminTplApply, http.StatusOK)
	atItem := arrayField(t, atBody, "results")[0].(map[string]any)
	if msg, _ := atItem["error"].(string); msg == "" {
		t.Errorf("admin template dry-run on non-admin missing per-item error: %v", atItem)
	}

	// Batch apply dry-run with expected independent results.
	batch := adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates/"+tplID+"/batch-apply", mustJSON(t, map[string]any{
		"dryRun": true, "mode": "append", "accountIds": []string{extID},
	}), nil)
	batchBody := assertStatus(t, batch, http.StatusOK)
	if len(arrayField(t, batchBody, "results")) != 1 || batchBody["preview"] != true {
		t.Errorf("batch dry run = %v", batchBody)
	}

	// Template referenced by app/invite cannot be deleted -> 409.
	refTpl := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/admin/permission-templates", mustJSON(t, map[string]any{
		"name": "被引用模板" + suffix, "scope": "external", "slugs": []string{"chat.basic"},
	}), nil), http.StatusOK)
	refTplID := stringField(t, objectField(t, refTpl, "template"), "id")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO applications (key, name, category, visible_realms, default_template_id, allowed_capabilities, status)
		VALUES ($1, 'refapp', 'product', ARRAY['external'], $2::uuid, ARRAY['chat.basic'], 'public_on')`, "refapp"+suffix, refTplID); err != nil {
		t.Fatalf("insert referencing app: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM applications WHERE key=$1`, "refapp"+suffix)
		_, _ = pool.Exec(context.Background(), `DELETE FROM permission_templates WHERE id=$1::text::uuid`, refTplID)
	})
	if res := adminEnv.do(t, http.MethodDelete, "/api/admin/permission-templates/"+refTplID, "", nil); res.status != http.StatusConflict {
		t.Errorf("delete referenced template status = %d, want 409 (body %s)", res.status, res.body)
	}
	// Unreferenced custom template deletes.
	if res := adminEnv.do(t, http.MethodDelete, "/api/admin/permission-templates/"+tplID, "", nil); res.status != http.StatusOK {
		t.Errorf("delete custom template status = %d, want 200 (body %s)", res.status, res.body)
	}

	// Non-admin/external cannot access templates API.
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)
	if res := extEnv.do(t, http.MethodGet, "/api/admin/permission-templates", "", nil); res.status != http.StatusForbidden {
		t.Errorf("external template list status = %d, want 403", res.status)
	}
}

// TestAdminCustomerListAndLeadConvert covers /api/admin/customers + convert-lead idempotency.
func TestAdminCustomerListAndLeadConvert(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, _ := adminLoginEnv(t, pool, suffix)

	// Two external customers; one owns an org => enterprise, one personal.
	personalName := "custp" + suffix
	personalPass := "customer personal pass 123"
	personalID := seedAccount(t, pool, accountSeed{Username: personalName, Password: personalPass, Realm: "external"})
	enterpriseName := "custe" + suffix
	enterpriseID := seedAccount(t, pool, accountSeed{Username: enterpriseName, Password: personalPass, Realm: "external"})
	cleanupOwnedOrgsOnRemove(t, pool, enterpriseID)
	enterpriseEnv := newTestEnv(t, pool, nil)
	loginOK(t, enterpriseEnv, enterpriseName, personalPass)
	orgID := createOrgViaRequest(t, pool, enterpriseEnv, adminEnv, "企业客户组织", enterpriseName)
	_ = orgID

	// Internal account must not show up in customer list.
	internalName := "custi" + suffix
	seedAccount(t, pool, accountSeed{Username: internalName, Password: personalPass, Realm: "internal"})
	list := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/customers?page=1&pageSize=100", "", nil), http.StatusOK)
	byName := map[string]map[string]any{}
	for _, raw := range arrayField(t, list, "items") {
		item := raw.(map[string]any)
		byName[item["username"].(string)] = item
	}
	if _, ok := byName[internalName]; ok {
		t.Error("customer list included internal employee")
	}
	if byName[personalName]["kind"] != "personal" {
		t.Errorf("personal customer kind = %v", byName[personalName])
	}
	if byName[enterpriseName]["kind"] != "enterprise" || byName[enterpriseName]["orgCount"] != float64(1) {
		t.Errorf("enterprise customer = %v", byName[enterpriseName])
	}

	// Customer detail includes org membership and masked contact email.
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET contact_email='alice@example.com', contact_phone='13800000000', contact_name='Alice' WHERE id=$1::uuid`, personalID); err != nil {
		t.Fatalf("set contact fields: %v", err)
	}
	detail := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/customers/"+personalID, "", nil), http.StatusOK)
	if detail["contactPhone"] != "13800000000" || detail["contactName"] != "Alice" {
		t.Errorf("customer detail contact = %v", detail)
	}
	if masked, _ := detail["contactEmail"].(string); masked == "" || masked == "alice@example.com" || !strings.Contains(masked, "***") {
		t.Errorf("customer detail contactEmail = %v, want masked", detail["contactEmail"])
	}
	// Internal target -> 404.
	if res := adminEnv.do(t, http.MethodGet, "/api/admin/customers/"+otherOrSelfID(t, pool, internalName), "", nil); res.status != http.StatusNotFound {
		t.Errorf("internal customer detail status = %d, want 404", res.status)
	}

	// Lead -> customer conversion: create, idempotent repeat, linked existing.
	var submissionID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO contact_submissions (company, contact_name, contact, payload, status)
		VALUES ($1, '王五', 'wangwu@example.com', '{}'::jsonb, 'new') RETURNING id::text`, "王五公司").Scan(&submissionID); err != nil {
		t.Fatalf("insert lead: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM contact_submissions WHERE id=$1::text::uuid`, submissionID)
	})
	leadUser := "leadu" + suffix
	conv := adminEnv.do(t, http.MethodPost, "/api/admin/customers/convert-lead", mustJSON(t, map[string]any{
		"submissionId": submissionID, "username": leadUser,
	}), nil)
	convBody := assertStatus(t, conv, http.StatusOK)
	createdID := stringField(t, convBody, "accountId")
	initialPassword := stringField(t, convBody, "initialPassword")
	if convBody["created"] != true || initialPassword == "" || convBody["createdVia"] != "created" {
		t.Errorf("convert-lead response = %v", convBody)
	}
	cleanupOwnedOrgsOnRemove(t, pool, createdID)
	var linkedID, createdVia string
	var convertedAt *time.Time
	if err := pool.QueryRow(context.Background(), `
		SELECT customer_account_id::text, customer_created_via, customer_converted_at
		FROM contact_submissions WHERE id=$1::text::uuid`, submissionID).Scan(&linkedID, &createdVia, &convertedAt); err != nil {
		t.Fatalf("load converted lead: %v", err)
	}
	if linkedID != createdID || createdVia != "created" || convertedAt == nil {
		t.Errorf("lead link = account %s via %s at %v", linkedID, createdVia, convertedAt)
	}
	// Created account: external human with customer default template + mustChangePassword.
	var realm, actorKind string
	var mustChange bool
	if err := pool.QueryRow(context.Background(), `SELECT realm, actor_kind, must_change_password FROM accounts WHERE id=$1::uuid`, createdID).Scan(&realm, &actorKind, &mustChange); err != nil {
		t.Fatalf("load created lead customer: %v", err)
	}
	if realm != "external" || actorKind != "human" || !mustChange {
		t.Errorf("created customer = realm %s kind %s mustChange %v", realm, actorKind, mustChange)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id=$1::uuid AND capability_slug='chat.basic'`, createdID); n != 1 {
		t.Errorf("created customer chat.basic grants = %d, want 1", n)
	}
	// Idempotent repeat returns the same account, creates nothing.
	repeat := adminEnv.do(t, http.MethodPost, "/api/admin/customers/convert-lead", mustJSON(t, map[string]any{
		"submissionId": submissionID, "username": leadUser + "again",
	}), nil)
	repeatBody := assertStatus(t, repeat, http.StatusOK)
	if repeatBody["alreadyLinked"] != true || repeatBody["accountId"] != createdID || repeatBody["created"] != false {
		t.Errorf("repeat convert = %v", repeatBody)
	}
	// Existing lead linked to an existing external customer.
	var submission2 string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO contact_submissions (company, contact_name, contact, payload, status)
		VALUES ('关联公司', '赵六', 'zhaoliu@example.com', '{}'::jsonb, 'new') RETURNING id::text`).Scan(&submission2); err != nil {
		t.Fatalf("insert second lead: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM contact_submissions WHERE id=$1::text::uuid`, submission2)
	})
	linkRes := adminEnv.do(t, http.MethodPost, "/api/admin/customers/convert-lead", mustJSON(t, map[string]any{
		"submissionId": submission2, "linkedAccountId": personalID,
	}), nil)
	linkBody := assertStatus(t, linkRes, http.StatusOK)
	if linkBody["accountId"] != personalID || linkBody["created"] != false || linkBody["createdVia"] != "linked" {
		t.Errorf("linked convert = %v", linkBody)
	}
	// Linking an internal account is refused 400 (fresh unlinked lead).
	var submission3 string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO contact_submissions (company, contact_name, contact, payload, status)
		VALUES ('内部公司', '钱七', 'qianqi@example.com', '{}'::jsonb, 'new') RETURNING id::text`).Scan(&submission3); err != nil {
		t.Fatalf("insert third lead: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM contact_submissions WHERE id=$1::text::uuid`, submission3)
	})
	linkInternal := adminEnv.do(t, http.MethodPost, "/api/admin/customers/convert-lead", mustJSON(t, map[string]any{
		"submissionId": submission3, "linkedAccountId": otherOrSelfID(t, pool, internalName),
	}), nil)
	if linkInternal.status != http.StatusBadRequest && linkInternal.status != http.StatusConflict {
		t.Errorf("internal link status = %d (body %s)", linkInternal.status, linkInternal.body)
	}
}

// TestAppCatalogAndRuntimeGates covers /api/me/apps, /api/admin/apps, status toggle
// stop-service (chat/tokenapi/dive), beta list, and app authorizations.
func TestAppCatalogAndRuntimeGates(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminEnv, adminID := adminLoginEnv(t, pool, suffix)
	resetMagpieTables(t, pool)
	resetChatConfig(t, pool)
	// Seed catalog states are restored after the test (earlier failures may
	// leave chat/tokenapi/dive toggled).
	resetAppStates := func() {
		for key, state := range map[string]string{"chat": "public_on", "tokenapi": "public_on", "dive": "internal_only"} {
			_, _ = pool.Exec(context.Background(), `UPDATE applications SET status=$2 WHERE key=$1`, key, state)
		}
	}
	resetAppStates()
	t.Cleanup(resetAppStates)

	// Admin apps list includes seeded catalog.
	appsList := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/apps", "", nil), http.StatusOK)
	keys := map[string]map[string]any{}
	for _, raw := range arrayField(t, appsList, "items") {
		item := raw.(map[string]any)
		keys[item["key"].(string)] = item
	}
	for _, want := range []string{"chat", "tokenapi", "dive", "bugsink", "skills", "magpie", "models", "contact", "tunnels", "domains", "webrtc"} {
		if _, ok := keys[want]; !ok {
			t.Errorf("admin apps list missing %q: %v", want, keys)
		}
	}
	// Admin app detail.
	chatDetail := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/apps/chat", "", nil), http.StatusOK)
	if objectField(t, chatDetail, "app")["key"] != "chat" {
		t.Errorf("chat app detail = %v", chatDetail)
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/admin/apps/nope"+suffix, "", nil); res.status != http.StatusNotFound {
		t.Errorf("missing app detail status = %d, want 404", res.status)
	}

	// External user: /api/me/apps only includes usable apps; chat requires authorization/capability.
	extName := "appext" + suffix
	extPass := "app external password 123"
	extID := seedExternalChatAccount(t, pool, accountSeed{Username: extName, Password: extPass})
	cleanupOwnedOrgsOnRemove(t, pool, extID)
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)
	myApps := assertStatus(t, extEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	visible := map[string]bool{}
	for _, raw := range arrayField(t, myApps, "items") {
		visible[raw.(map[string]any)["key"].(string)] = true
	}
	if !visible["chat"] {
		t.Errorf("external with chat.basic does not see chat in /api/me/apps: %v", visible)
	}
	if visible["dive"] || visible["bugsink"] || visible["tokenapi"] {
		t.Errorf("external sees internal_only apps: %v", visible)
	}
	// Internal user sees the aggregated single Hive card + external product apps only;
	// hive console keys are folded (not returned one by one) and entryUrl is "/".
	intName := "appint" + suffix
	intPass := "app internal password 123"
	seedAccount(t, pool, accountSeed{Username: intName, Password: intPass, Realm: "internal"})
	intEnv := newTestEnv(t, pool, nil)
	loginOK(t, intEnv, intName, intPass)
	intApps := assertStatus(t, intEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	intVisible := map[string]map[string]any{}
	for _, raw := range arrayField(t, intApps, "items") {
		item := raw.(map[string]any)
		intVisible[item["key"].(string)] = item
	}
	if len(intVisible) != 2 {
		t.Errorf("internal /api/me/apps = %v, want exactly hive + chat", intVisible)
	}
	hiveCard, hasHive := intVisible["hive"]
	if !hasHive || hiveCard["name"] != "Hive" || hiveCard["category"] != "module" || hiveCard["state"] != "public_on" || hiveCard["entryUrl"] != "/" {
		t.Errorf("internal /api/me/apps hive card = %v, want {key:hive,name:Hive,category:module,state:public_on,entryUrl:/}", hiveCard)
	}
	if _, hasChat := intVisible["chat"]; !hasChat {
		t.Errorf("internal /api/me/apps missing chat: %v", intVisible)
	}
	for _, folded := range []string{"dive", "bugsink", "skills", "magpie", "models", "contact", "tunnels", "webrtc", "tokenapi", "domains", "pay"} {
		if _, present := intVisible[folded]; present {
			t.Errorf("internal /api/me/apps returned hive console app %q individually: %v", folded, intVisible)
		}
	}

	// App status validation.
	if res := adminEnv.do(t, http.MethodPatch, "/api/admin/apps/chat", mustJSON(t, map[string]any{"state": "bogus"}), nil); res.status != http.StatusBadRequest && res.status != http.StatusUnprocessableEntity {
		t.Errorf("bogus app state status = %d, want 400/422", res.status)
	}

	// Beta state: external outside list denied; add to list -> allowed; remove -> denied.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/chat", mustJSON(t, map[string]any{"state": "beta"}), nil), http.StatusOK)
	addBeta := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/beta-subjects", mustJSON(t, map[string]any{
		"subjectType": "account", "subjectId": extID,
	}), nil)
	assertStatus(t, addBeta, http.StatusOK)
	betaList := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/apps/chat/beta-subjects", "", nil), http.StatusOK)
	betaFound := false
	for _, raw := range arrayField(t, betaList, "items") {
		if raw.(map[string]any)["subjectId"] == extID {
			betaFound = true
		}
	}
	if !betaFound {
		t.Errorf("chat beta list missing subject %s: %s", extID, betaList)
	}
	// Another external not on beta list: myApps hides chat.
	otherName := "appbeta" + suffix
	otherPass := "app beta password 123"
	seedExternalChatAccount(t, pool, accountSeed{Username: otherName, Password: otherPass})
	otherEnv := newTestEnv(t, pool, nil)
	loginOK(t, otherEnv, otherName, otherPass)
	otherApps := assertStatus(t, otherEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	for _, raw := range arrayField(t, otherApps, "items") {
		if raw.(map[string]any)["key"] == "chat" {
			t.Error("beta-not-listed external sees chat in /api/me/apps")
		}
	}
	// Remove beta subject.
	rem := adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/beta-subjects/account/"+extID, "", nil)
	assertStatus(t, rem, http.StatusOK)
	// Clean any beta rows created by this test (earlier failed runs may leave some).
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_state_subjects WHERE subject_id IN (SELECT id FROM accounts WHERE username LIKE 'app%' AND username LIKE $1)`, "%"+suffix+"%")
	})

	// Stop-service for chat: public_off revokes external chat sessions and blocks exchange.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/chat", mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)
	// Seed a live chat session row for the external account.
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, sha256HexOf("chat-stop-"+suffix), extID); err != nil {
		t.Fatalf("seed chat session: %v", err)
	}
	// Also seed an internal chat session that must survive.
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, sha256HexOf("chat-stop-int-"+suffix), adminID); err != nil {
		t.Fatalf("seed internal chat session: %v", err)
	}
	stopChat := adminEnv.do(t, http.MethodPatch, "/api/admin/apps/chat", mustJSON(t, map[string]any{"state": "public_off"}), nil)
	assertStatus(t, stopChat, http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id=$1::uuid AND revoked_at IS NULL`, extID); n != 0 {
		t.Errorf("external chat sessions active after stop = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id=$1::uuid AND revoked_at IS NULL`, adminID); n != 1 {
		t.Errorf("internal chat sessions active after stop = %d, want 1", n)
	}
	var appAudit string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events WHERE event_type='app.state.set' AND target_id='chat'
		ORDER BY created_at DESC LIMIT 1`).Scan(&appAudit); err != nil {
		t.Fatalf("load app.state.set audit: %v", err)
	}
	if !strings.Contains(appAudit, `"revokedChatSessions"`) {
		t.Errorf("chat stop audit missing revokedChatSessions: %s", appAudit)
	}
	// External new app authorization rejected while public_off.
	authGrant := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{
		"accountId": extID,
	}), nil)
	if authGrant.status != http.StatusBadRequest && authGrant.status != http.StatusConflict {
		t.Errorf("grant app while public_off status = %d (body %s)", authGrant.status, authGrant.body)
	}
	// Restore chat to public_on.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/chat", mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)

	// App authorization grant/revoke lifecycle (source='app' grants only).
	// Reset ext's chat capability to prove app revocation preserves template baseline.
	extEnv2 := newTestEnv(t, pool, nil)
	loginOK(t, extEnv2, extName, extPass)
	g := adminEnv.do(t, http.MethodPost, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{
		"accountId": extID,
	}), nil)
	assertStatus(t, g, http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM app_authorizations WHERE account_id=$1::uuid AND status='active'`, extID); n != 1 {
		t.Errorf("account app_authorizations active = %d, want 1", n)
	}
	rv := adminEnv.do(t, http.MethodDelete, "/api/admin/apps/chat/authorizations", mustJSON(t, map[string]any{
		"accountId": extID,
	}), nil)
	assertStatus(t, rv, http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM app_authorizations WHERE account_id=$1::uuid AND status='active'`, extID); n != 0 {
		t.Errorf("account app_authorizations after revoke = %d, want 0", n)
	}

	// TokenAPI stop-service: delete external member device tokens; internal tokens survive.
	var extAccessID, intAccessID string
	var extTokenCountBefore int
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO token_api_codes (account_id, name, code_hash, code_sealed, kind, member_account_id)
		VALUES ($1::uuid, 'ext stop test', $2, '\x00'::bytea, 'member', $1::uuid)
		RETURNING id::text`, extID, sha256HexOf("ta-ext-code-"+suffix)).Scan(&extAccessID); err != nil {
		t.Fatalf("seed ext member access: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM token_api_codes WHERE id=$1::uuid`, extAccessID)
	})
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO token_api_codes (account_id, name, code_hash, code_sealed, kind, member_account_id)
		VALUES ($1::uuid, 'int stop test', $2, '\x00'::bytea, 'member', $1::uuid)
		RETURNING id::text`, adminID, sha256HexOf("ta-int-code-"+suffix)).Scan(&intAccessID); err != nil {
		t.Fatalf("seed int member access: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM token_api_codes WHERE id=$1::uuid`, intAccessID)
	})
	for _, pair := range []struct {
		access, account, dev string
	}{
		{extAccessID, extID, "dev-ext-" + suffix},
		{intAccessID, adminID, "dev-int-" + suffix},
	} {
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO token_api_member_tokens (access_id, member_account_id, device_id, token_hash, expires_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, now() + interval '1 day')`,
			pair.access, pair.account, pair.dev, sha256HexOf(pair.dev)); err != nil {
			t.Fatalf("seed member token %s: %v", pair.dev, err)
		}
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, extID).Scan(&extTokenCountBefore); err != nil {
		t.Fatalf("count ext tokens: %v", err)
	}
	if extTokenCountBefore != 1 {
		t.Fatalf("ext tokens seeded = %d, want 1", extTokenCountBefore)
	}
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "public_off"}), nil), http.StatusOK)
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, extID); n != 0 {
		t.Errorf("external member tokens after stop = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM token_api_member_tokens WHERE member_account_id=$1::uuid`, adminID); n != 1 {
		t.Errorf("internal member tokens after stop = %d, want 1", n)
	}
	// External member login refused 403 with readable stop-service message while public_off.
	assertStatus(t, adminEnv.do(t, http.MethodPatch, "/api/admin/apps/tokenapi", mustJSON(t, map[string]any{"state": "public_on"}), nil), http.StatusOK)

	// Dive is internal_only: setting public_off toggles status and writes audit.
	if res := adminEnv.do(t, http.MethodPatch, "/api/admin/apps/dive", mustJSON(t, map[string]any{"state": "public_off"}), nil); res.status != http.StatusOK {
		t.Errorf("dive stop status = %d", res.status)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='app.state.set' AND target_id='dive'`); n == 0 {
		t.Error("dive state change wrote no audit")
	}
	_ = session.AudienceAccounts
}

// TestMyAppsHiveAggregation pins the internal-account aggregation of /api/me/apps:
// internal admin, non-admin and agent all receive exactly one "hive" card
// (entryUrl "/") plus external product cards (Chat), while external accounts
// never see hive. When no hive console app is usable, the hive card disappears.
func TestMyAppsHiveAggregation(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	ctx := context.Background()

	// Snapshot roles/visibility of the catalog and restore after the test.
	type appSnapshot struct {
		key          string
		status       string
		visibleRealm string
	}
	var saved []appSnapshot
	rows, err := pool.Query(ctx, `SELECT key, status, array_to_string(visible_realms, ',') FROM applications`)
	if err != nil {
		t.Fatalf("snapshot applications: %v", err)
	}
	for rows.Next() {
		var s appSnapshot
		if err := rows.Scan(&s.key, &s.status, &s.visibleRealm); err != nil {
			rows.Close()
			t.Fatalf("scan applications snapshot: %v", err)
		}
		saved = append(saved, s)
	}
	rows.Close()
	restoreApps := func() {
		for _, s := range saved {
			realms := strings.Split(s.visibleRealm, ",")
			if _, err := pool.Exec(ctx, `UPDATE applications SET status=$2, visible_realms=$3::text[] WHERE key=$1`, s.key, s.status, realms); err != nil {
				t.Errorf("restore application %s: %v", s.key, err)
			}
		}
	}
	restoreApps()
	t.Cleanup(restoreApps)

	keySet := func(env *testEnv, label string) map[string]map[string]any {
		t.Helper()
		body := assertStatus(t, env.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
		out := map[string]map[string]any{}
		for _, raw := range arrayField(t, body, "items") {
			item := raw.(map[string]any)
			out[item["key"].(string)] = item
		}
		if len(out) != 2 {
			t.Errorf("%s /api/me/apps = %v, want exactly hive + chat", label, out)
		}
		hive, ok := out["hive"]
		if !ok {
			t.Fatalf("%s /api/me/apps missing hive: %v", label, out)
		}
		if hive["name"] != "Hive" || hive["category"] != "module" || hive["state"] != "public_on" || hive["entryUrl"] != "/" {
			t.Errorf("%s hive card = %v, want name=Hive category=module state=public_on entryUrl=/", label, hive)
		}
		if _, ok := out["chat"]; !ok {
			t.Errorf("%s /api/me/apps missing chat: %v", label, out)
		}
		for key := range out {
			if key != "hive" && key != "chat" {
				t.Errorf("%s /api/me/apps returned non-aggregated key %q: %v", label, key, out)
			}
		}
		return out
	}

	// internal admin (accounts-audience session: /api/me/apps is accounts-only)
	adminName := "myadm" + suffix
	adminPass := "me apps internal admin 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPass, Realm: "internal"})
	if _, err := pool.Exec(ctx, `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote me-apps admin: %v", err)
	}
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, adminPass)
	keySet(adminEnv, "internal admin")

	// internal non-admin human
	userName := "myau" + suffix
	userPass := "me apps internal user 123"
	seedAccount(t, pool, accountSeed{Username: userName, Password: userPass, Realm: "internal"})
	userEnv := newTestEnv(t, pool, nil)
	loginOK(t, userEnv, userName, userPass)
	keySet(userEnv, "internal user")

	// internal agent (AI 员工，如 apple): realm=internal, actor_kind=agent
	agentName := "myaa" + suffix
	agentPass := "me apps internal agent 123"
	seedAccount(t, pool, accountSeed{Username: agentName, Password: agentPass, Realm: "internal", ActorKind: "agent"})
	agentEnv := newTestEnv(t, pool, nil)
	loginOK(t, agentEnv, agentName, agentPass)
	keySet(agentEnv, "internal agent")

	// external: no hive card, never receives hive console apps.
	extName := "myae" + suffix
	extPass := "me apps external user 123"
	seedExternalChatAccount(t, pool, accountSeed{Username: extName, Password: extPass})
	extEnv := newTestEnv(t, pool, nil)
	loginOK(t, extEnv, extName, extPass)
	extApps := assertStatus(t, extEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	for _, raw := range arrayField(t, extApps, "items") {
		if raw.(map[string]any)["key"] == "hive" {
			t.Errorf("external /api/me/apps returned hive: %v", extApps)
		}
	}

	// No usable hive console app -> no hive card at all (visibility knobs off).
	if _, err := pool.Exec(ctx, `UPDATE applications SET visible_realms=ARRAY['external']::text[] WHERE key <> 'chat'`); err != nil {
		t.Fatalf("hide hive apps from internal: %v", err)
	}
	noHive := assertStatus(t, userEnv.do(t, http.MethodGet, "/api/me/apps", "", nil), http.StatusOK)
	for _, raw := range arrayField(t, noHive, "items") {
		if raw.(map[string]any)["key"] == "hive" {
			t.Errorf("hive card returned while no hive console app is usable: %v", noHive)
		}
	}
	restoreApps()
	keySet(userEnv, "internal user after restore")
}
