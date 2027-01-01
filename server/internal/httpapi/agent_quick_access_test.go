package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// Derivation unit tests (deterministic, distinct per id, hash matches)
// ---------------------------------------------------------------------------

// TestAgentQuickAccessTokenDerivation drives the derivation through the real
// API: the returned plaintext must be 48 chars ("hive_" + 43), its sha256 must
// equal the stored token_hash, and two distinct token rows (two attachments)
// must carry distinct plaintexts.
func TestAgentQuickAccessTokenDerivation(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "quick derive password 123"
	_, adminName, agentA, agentAName := seedAdminAndAgent(t, pool, suffix, password)
	agentB := seedAccount(t, pool, accountSeed{Username: "agqb" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	mentorName := "mntq" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})

	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	for _, agentID := range []string{agentA, agentB} {
		create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
			mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
		if create.status != http.StatusCreated {
			t.Fatalf("create attachment status = %d, body %s", create.status, create.body)
		}
	}

	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	res := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("quick access status = %d, body %s", res.status, res.body)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	items := arrayField(t, decode(t, res.body), "items")
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (%s)", len(items), res.body)
	}
	seen := map[string]bool{}
	for _, raw := range items {
		item := raw.(map[string]any)
		token := stringField(t, item, "quickLoginToken")
		prefix := stringField(t, item, "quickLoginTokenPrefix")
		if len(token) != 48 || !strings.HasPrefix(token, "hive_") {
			t.Errorf("quickLoginToken = %q len=%d, want hive_ + 43 chars (48)", token, len(token))
		}
		if prefix != token[:12] {
			t.Errorf("prefix = %q, want first 12 chars of plaintext", prefix)
		}
		if seen[token] {
			t.Errorf("two attachments returned the same derived plaintext")
		}
		seen[token] = true
	}

	// Deterministic: a second call returns the exact same plaintexts (no new
	// rows, no audit rows).
	beforeTokens := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE account_id IN ($1::text::uuid, $2::text::uuid) AND issued_via='attachment'`, agentA, agentB)
	beforeAudit := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type IN ('agent.attachment.token.issue','agent.attachment.token.rotate') AND meta->>'reason' IN ('quick_access','quick_access_upgrade')`)
	res2 := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if res2.status != http.StatusOK {
		t.Fatalf("second quick access status = %d, body %s", res2.status, res2.body)
	}
	var firstTokens, secondTokens []string
	for _, raw := range arrayField(t, decode(t, res.body), "items") {
		firstTokens = append(firstTokens, stringField(t, raw.(map[string]any), "quickLoginToken"))
	}
	for _, raw := range arrayField(t, decode(t, res2.body), "items") {
		secondTokens = append(secondTokens, stringField(t, raw.(map[string]any), "quickLoginToken"))
	}
	if strings.Join(firstTokens, ",") != strings.Join(secondTokens, ",") {
		t.Errorf("repeated call changed plaintexts: %v vs %v", firstTokens, secondTokens)
	}
	afterTokens := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE account_id IN ($1::text::uuid, $2::text::uuid) AND issued_via='attachment'`, agentA, agentB)
	if afterTokens != beforeTokens {
		t.Errorf("repeated call created new token rows: %d -> %d", beforeTokens, afterTokens)
	}
	afterAudit := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type IN ('agent.attachment.token.issue','agent.attachment.token.rotate') AND meta->>'reason' IN ('quick_access','quick_access_upgrade')`)
	if afterAudit != beforeAudit {
		t.Errorf("repeated call wrote new audit rows: %d -> %d", beforeAudit, afterAudit)
	}

	// The stored token_hash equals sha256(plaintext) and the derived plaintext
	// actually authenticates: token exchange yields an AI employee session.
	var tokenHash string
	var tokenID string
	if err := pool.QueryRow(context.Background(), `
		SELECT id::text, token_hash FROM api_tokens
		WHERE attachment_id = (SELECT id FROM agent_attachments WHERE agent_account_id = $1::text::uuid AND mentor_account_id = $2::text::uuid AND revoked_at IS NULL)
		  AND revoked_at IS NULL`, agentA, mentorID).Scan(&tokenID, &tokenHash); err != nil {
		t.Fatalf("load stored attachment token: %v", err)
	}
	if tokenHash != sha256HexOf(firstTokens[0]) && tokenHash != sha256HexOf(firstTokens[1]) {
		t.Errorf("stored token_hash does not match sha256(returned plaintext)")
	}
	var matchedPlain string
	for _, raw := range arrayField(t, decode(t, res.body), "items") {
		item := raw.(map[string]any)
		if stringField(t, item, "agentAccountId") == agentA {
			matchedPlain = stringField(t, item, "quickLoginToken")
		}
	}
	if matchedPlain == "" {
		t.Fatalf("no quick access item for agent A")
	}
	exchangeEnv := newTestEnv(t, pool, nil)
	ex := exchangeEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": matchedPlain}), nil)
	if ex.status != http.StatusOK {
		t.Fatalf("token exchange with derived token status = %d, body %s", ex.status, ex.body)
	}
	cookie := sessionTokenFromSetCookie(t, ex)
	if cookie == "" {
		t.Fatalf("no session cookie from derived token exchange")
	}
	useSessionToken(t, exchangeEnv, cookie)
	me := assertStatus(t, exchangeEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	acct := objectField(t, me, "account")
	if got := stringField(t, acct, "username"); got != agentAName {
		t.Errorf("derived token authenticated as %q, want %q", got, agentAName)
	}
	if !mustBool(t, me, "tokenLogin") {
		t.Errorf("derived token session must be a token-login session")
	}

	// Plaintext / full URL never appear in audit_events or response-adjacent
	// logs (audit table is the durable record; check meta and summary text).
	for _, plain := range firstTokens {
		if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%' OR summary LIKE '%' || $1 || '%'`, plain); n != 0 {
			t.Errorf("audit leaked quick access plaintext (%d rows)", n)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, "?token="+plain); n != 0 {
			t.Errorf("audit leaked full quick-login URL (%d rows)", n)
		}
	}
	// The audit rows for the quick-access issue/upgrade write the reason only.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.issue' AND meta->>'reason'='quick_access' AND result='ok'`); n == 0 {
		t.Errorf("quick access wrote no issue audit with reason=quick_access")
	}
	_ = tokenID
}

// TestAgentQuickAccessScopeAndAuth pins mentor relation filtering (not admin
// role), non-internal 403, and token-session / machine credential refusal.
func TestAgentQuickAccessScopeAndAuth(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "quick scope password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mntqs" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	otherName := "othqs" + suffix
	seedAccount(t, pool, accountSeed{Username: otherName, Password: password})
	extName := "extqs" + suffix
	seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external"})

	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create attachment status = %d, body %s", create.status, create.body)
	}
	_ = attachmentIDFromResponse(t, decode(t, create.body))

	// Non-mentor internal human (admin or not): empty list, no rows leaked.
	otherEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, otherEnv, otherName, password)
	exchangeHiveSession(t, otherEnv, "/")
	if got := otherEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil); got.status != http.StatusOK ||
		len(arrayField(t, decode(t, got.body), "items")) != 0 {
		t.Errorf("non-mentor quick access = %d %s, want empty items", got.status, got.body)
	}
	// Admin who is not the mentor also sees nothing (relation-gated, not role).
	adminList := adminEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if adminList.status != http.StatusOK {
		t.Fatalf("admin quick access status = %d, body %s", adminList.status, adminList.body)
	}
	for _, raw := range arrayField(t, decode(t, adminList.body), "items") {
		if got := stringField(t, raw.(map[string]any), "agentAccountId"); got == agentID {
			t.Errorf("admin non-mentor sees mentor's attachment row: %s", adminList.body)
		}
	}

	// External account: 403.
	extEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, extEnv, extName, password)
	if got := extEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil); got.status != http.StatusForbidden {
		t.Errorf("external quick access status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Machine credential (Bearer PAT): 403.
	seedPAT(t, pool, mentorID, "hive_pat_quick_machine_"+suffix, "{account:read}")
	mEnv := newTestEnv(t, pool, nil)
	if got := mEnv.doToken(t, http.MethodGet, "/api/agent-quick-access", "", "hive_pat_quick_machine_"+suffix); got.status != http.StatusForbidden {
		t.Errorf("machine credential quick access status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Token-login session (derived from the attachment token): 403 (scoped).
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	first := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if first.status != http.StatusOK || len(arrayField(t, decode(t, first.body), "items")) != 1 {
		t.Fatalf("mentor quick access = %d %s, want 1 item", first.status, first.body)
	}
	derived := stringField(t, arrayField(t, decode(t, first.body), "items")[0].(map[string]any), "quickLoginToken")
	tokenLoginEnv := newTestEnv(t, pool, nil)
	ex := tokenLoginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": derived}), nil)
	if ex.status != http.StatusOK {
		t.Fatalf("token exchange status = %d, body %s", ex.status, ex.body)
	}
	useSessionToken(t, tokenLoginEnv, sessionTokenFromSetCookie(t, ex))
	if got := tokenLoginEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil); got.status != http.StatusForbidden {
		t.Errorf("token-login session quick access status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Anonymous: 401.
	anonEnv := newTestEnv(t, pool, nil)
	if got := anonEnv.doAnon(t, http.MethodGet, "/api/agent-quick-access", "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("anonymous quick access status = %d, want 401 (body %s)", got.status, got.body)
	}

}

// TestAgentQuickAccessLegacyUpgradeRenewAndExclusion pins the token state
// machine: legacy random active token is rotated to derived, expired token is
// renewed, revoked/expired attachments are excluded, and expiry respects the
// attachment expiry.
func TestAgentQuickAccessLegacyUpgradeRenewAndExclusion(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "quick legacy password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mntql" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	grantCapability(t, pool, agentID, "mail.basic", nil)

	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create attachment status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))

	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")

	// Issue a legacy random token directly in DB (hash of random plaintext that
	// is NOT the derivation of its id).
	legacyPlain := "hive_" + strings.Repeat("L", 43)
	var legacyID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, expires_at, issued_via, attachment_id)
		VALUES ($1::text::uuid, '挂靠令牌 · legacy', $2, $3, ARRAY['account:read']::text[], now() + interval '10 days', 'attachment', $4::text::uuid)
		RETURNING id::text`, agentID, legacyPlain[:12], session.HashToken(legacyPlain), attID).Scan(&legacyID); err != nil {
		t.Fatalf("seed legacy token: %v", err)
	}

	res := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("quick access status = %d, body %s", res.status, res.body)
	}
	items := arrayField(t, decode(t, res.body), "items")
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	item := items[0].(map[string]any)
	newPlain := stringField(t, item, "quickLoginToken")
	if newPlain == legacyPlain {
		t.Fatalf("legacy random token was returned unchanged (must upgrade/rotate)")
	}
	if len(newPlain) != 48 || !strings.HasPrefix(newPlain, "hive_") {
		t.Errorf("upgraded plaintext = %q, want hive_ + 43", newPlain)
	}
	// Old legacy token revoked + audit rotate with reason quick_access_upgrade.
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id=$1::text::uuid AND revoked_at IS NOT NULL`, legacyID); n != 1 {
		t.Errorf("legacy token not revoked after upgrade")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.rotate' AND meta->>'attachmentId'=$1 AND meta->>'reason'='quick_access_upgrade'`, attID); n == 0 {
		t.Errorf("legacy upgrade wrote no rotate audit with reason=quick_access_upgrade")
	}
	// New derived token is active and its id matches the returned plaintext's hash.
	var derivedHash string
	if err := pool.QueryRow(context.Background(), `
		SELECT token_hash FROM api_tokens WHERE attachment_id=$1::text::uuid AND revoked_at IS NULL`, attID).Scan(&derivedHash); err != nil {
		t.Fatalf("load upgraded token: %v", err)
	}
	if derivedHash != session.HashToken(newPlain) {
		t.Errorf("upgraded stored hash != sha256(returned plaintext)")
	}
	// Old legacy plaintext no longer authenticates.
	oldEnv := newTestEnv(t, pool, nil)
	if got := oldEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": legacyPlain}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("legacy plaintext still authenticates after upgrade: status %d", got.status)
	}

	// Expired token (unrevoked) -> renewed on next call, expiresAt extends.
	if _, err := pool.Exec(context.Background(),
		`UPDATE api_tokens SET expires_at = now() - interval '1 hour' WHERE attachment_id=$1::text::uuid AND revoked_at IS NULL`, attID); err != nil {
		t.Fatalf("expire derived token: %v", err)
	}
	renewed := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if renewed.status != http.StatusOK {
		t.Fatalf("quick access after expiry status = %d, body %s", renewed.status, renewed.body)
	}
	renewedItems := arrayField(t, decode(t, renewed.body), "items")
	if len(renewedItems) != 1 {
		t.Fatalf("renewed items = %d, want 1", len(renewedItems))
	}
	renewedItem := renewedItems[0].(map[string]any)
	if renewedToken := stringField(t, renewedItem, "quickLoginToken"); renewedToken == newPlain || len(renewedToken) != 48 {
		t.Errorf("expired token not renewed: old %q new %q", newPlain, renewedToken)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.issue' AND meta->>'attachmentId'=$1 AND meta->>'reason'='quick_access'`, attID); n == 0 {
		t.Errorf("renewal wrote no issue audit with reason=quick_access")
	}
	// Only one active token row remains; the expired one was revoked first.
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE attachment_id=$1::text::uuid AND revoked_at IS NULL`, attID); n != 1 {
		t.Errorf("active token rows = %d, want 1", n)
	}

	// Attachment expiry caps the token expiry.
	if _, err := pool.Exec(context.Background(),
		`UPDATE api_tokens SET expires_at = now() - interval '1 hour' WHERE attachment_id=$1::text::uuid AND revoked_at IS NULL`, attID); err != nil {
		t.Fatalf("expire token again: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE agent_attachments SET expires_at = now() + interval '2 hours' WHERE id=$1::text::uuid`, attID); err != nil {
		t.Fatalf("cap attachment expiry: %v", err)
	}
	capped := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if capped.status != http.StatusOK {
		t.Fatalf("capped quick access status = %d, body %s", capped.status, capped.body)
	}
	cappedItem := arrayField(t, decode(t, capped.body), "items")[0].(map[string]any)
	expRaw, _ := cappedItem["quickLoginTokenExpiresAt"].(string)
	exp, err := time.Parse(time.RFC3339, expRaw)
	if err != nil {
		t.Fatalf("parse quickLoginTokenExpiresAt %q: %v", expRaw, err)
	}
	if exp.After(time.Now().Add(3 * time.Hour)) {
		t.Errorf("token expiry %s exceeds attachment expiry cap (2h)", exp)
	}

	// Revoked attachment -> excluded from the list (no token ensured).
	revoke := adminEnv.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke attachment status = %d, body %s", revoke.status, revoke.body)
	}
	afterRevoke := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if afterRevoke.status != http.StatusOK || len(arrayField(t, decode(t, afterRevoke.body), "items")) != 0 {
		t.Errorf("revoked attachment still in quick access: %d %s", afterRevoke.status, afterRevoke.body)
	}
}

// TestAgentQuickAccessSkipsExpiredRowInList pins the per-row inactive race
// (review P1-4): when one of the caller's attachments expires after the list
// read (simulated by placing the expiry in the past just before a second
// request while another attachment stays active), the endpoint returns 200 with
// the remaining active row instead of failing the whole request with 404.
func TestAgentQuickAccessSkipsExpiredRowInList(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "quick race password 123"
	_, adminName, agentActive, _ := seedAdminAndAgent(t, pool, suffix, password)
	agentExpiring := seedAccount(t, pool, accountSeed{Username: "agqe" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	mentorName := "mntqe" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})

	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	var expiringAttID string
	for _, agentID := range []string{agentActive, agentExpiring} {
		create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
			mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
		if create.status != http.StatusCreated {
			t.Fatalf("create attachment status = %d, body %s", create.status, create.body)
		}
		if agentID == agentExpiring {
			expiringAttID = attachmentIDFromResponse(t, decode(t, create.body))
		}
	}

	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	first := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if first.status != http.StatusOK || len(arrayField(t, decode(t, first.body), "items")) != 2 {
		t.Fatalf("first quick access = %d %s, want 2 items", first.status, first.body)
	}

	// One attachment expires just before the next list read (the list SQL excludes
	// it; also simulate the lock-time race by setting expires_at in the past).
	if _, err := pool.Exec(context.Background(),
		`UPDATE agent_attachments SET expires_at = now() - interval '1 second' WHERE id=$1::text::uuid`, expiringAttID); err != nil {
		t.Fatalf("expire one attachment: %v", err)
	}
	second := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if second.status != http.StatusOK {
		t.Fatalf("second quick access after one row expired = %d, want 200 (body %s)", second.status, second.body)
	}
	items := arrayField(t, decode(t, second.body), "items")
	if len(items) != 1 {
		t.Fatalf("items after one row expired = %d, want 1 (%s)", len(items), second.body)
	}
	if got := stringField(t, items[0].(map[string]any), "agentAccountId"); got != agentActive {
		t.Errorf("remaining item agent = %q, want the still-active agent %q", got, agentActive)
	}

	// Now expire the remaining attachment too: 200 with empty items, never 404.
	if _, err := pool.Exec(context.Background(),
		`UPDATE agent_attachments SET expires_at = now() - interval '1 second' WHERE mentor_account_id=$1::text::uuid`, mentorID); err != nil {
		t.Fatalf("expire remaining attachments: %v", err)
	}
	third := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if third.status != http.StatusOK || len(arrayField(t, decode(t, third.body), "items")) != 0 {
		t.Errorf("all-expired quick access = %d %s, want 200 with empty items", third.status, third.body)
	}
}

// TestDefaultAttachmentOnAgentCreate pins the owner requirement: creating an
// internal AI employee through the admin API attaches it to the default
// HiveOwner inside the same transaction, leaving the response shape unchanged.
func TestDefaultAttachmentOnAgentCreate(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "default attach password 123"
	adminID := seedAdminAccount(t, pool, "daa"+suffix, password)
	// AdminUsername points at this admin explicitly.
	adminEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AdminUsername = "daa" + suffix })
	loginOK(t, adminEnv, "daa"+suffix, password)

	agentName := "daagt" + suffix
	res := adminEnv.do(t, http.MethodPost, "/api/admin/accounts",
		mustJSON(t, map[string]any{"username": agentName, "actorKind": "agent"}), nil)
	body := assertStatus(t, res, http.StatusOK)
	agentID := accountIDFromResponse(t, body)
	cleanupAccount(t, pool, agentID)
	if _, ok := body["account"]; !ok {
		t.Fatalf("response missing account: %s", res.body)
	}
	if got := stringField(t, objectField(t, body, "account"), "actorKind"); got != "agent" {
		t.Errorf("actorKind = %q, want agent", got)
	}

	// Active attachment to the configured admin, created_by = operator, no expiry.
	var attID, createdBy string
	var expiresAt *time.Time
	if err := pool.QueryRow(context.Background(), `
		SELECT id::text, COALESCE(created_by::text, ''), expires_at FROM agent_attachments
		WHERE agent_account_id=$1::text::uuid AND mentor_account_id=$2::text::uuid AND revoked_at IS NULL`,
		agentID, adminID).Scan(&attID, &createdBy, &expiresAt); err != nil {
		t.Fatalf("default attachment missing: %v", err)
	}
	if createdBy != adminID {
		t.Errorf("default attachment created_by = %q, want operator %q", createdBy, adminID)
	}
	if expiresAt != nil {
		t.Errorf("default attachment expires_at = %v, want NULL", expiresAt)
	}
	// Audit with auto/reason/default_owner + operatorId.
	if n := countRows(t, pool, `
		SELECT count(*) FROM audit_events
		WHERE event_type='agent.attachment.create' AND meta->>'attachmentId'=$1
		  AND meta->>'agentAccountId'=$2 AND meta->>'mentorAccountId'=$3
		  AND meta->>'reason'='default_owner' AND (meta->>'auto')::boolean`,
		attID, agentID, adminID); n != 1 {
		t.Errorf("default attachment audit rows = %d, want 1 with auto/reason fields", n)
	}

	// Fallback to the earliest active internal admin when AdminUsername is unset.
	noCfgEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AdminUsername = "" })
	loginOK(t, noCfgEnv, "daa"+suffix, password)
	res2 := noCfgEnv.do(t, http.MethodPost, "/api/admin/accounts",
		mustJSON(t, map[string]any{"username": "daf" + suffix, "actorKind": "agent"}), nil)
	body2 := assertStatus(t, res2, http.StatusOK)
	agentID2 := accountIDFromResponse(t, body2)
	cleanupAccount(t, pool, agentID2)
	if n := countRows(t, pool, `
		SELECT count(*) FROM agent_attachments
		WHERE agent_account_id=$1::text::uuid AND revoked_at IS NULL
		  AND mentor_account_id = (
		    SELECT id FROM accounts WHERE realm='internal' AND actor_kind='human' AND role='admin' AND status='active'
		    ORDER BY created_at ASC, id ASC LIMIT 1)`, agentID2); n != 1 {
		t.Errorf("fallback default attachment rows = %d, want 1 to earliest admin", n)
	}
	// Human creation does NOT attach.
	res3 := adminEnv.do(t, http.MethodPost, "/api/admin/accounts",
		mustJSON(t, map[string]any{"username": "dah" + suffix}), nil)
	body3 := assertStatus(t, res3, http.StatusOK)
	humanID := accountIDFromResponse(t, body3)
	cleanupAccount(t, pool, humanID)
	if n := countRows(t, pool, `SELECT count(*) FROM agent_attachments WHERE agent_account_id=$1::text::uuid`, humanID); n != 0 {
		t.Errorf("human account got %d attachment rows, want 0", n)
	}
}
