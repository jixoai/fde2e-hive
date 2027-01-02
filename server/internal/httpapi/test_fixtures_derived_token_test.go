package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

// TestTestFixturesAttachmentTokenSurvivesQuickAccessDerive pins issue #76: a
// fixture-minted attachment token MUST use the same deterministic derivation
// as production (key -> token row id). Therefore GET /api/agent-quick-access
// must treat the fixture token as current (no legacy random-token rotation)
// and the fixture plaintext must still authenticate via X-Hive-Token
// afterwards. Before the fix the fixture minted a random plaintext, the
// quick-access endpoint rotated it as a legacy token, and the following
// /api/auth/me returned 401.
func TestTestFixturesAttachmentTokenSurvivesQuickAccessDerive(t *testing.T) {
	pool := requireDatabase(t)
	env, _, _ := adminFixtureEnv(t, pool, fixtureEnabledConfig(60))
	suffix := randomSuffix(t)
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name": "derived-token-" + suffix,
		"accounts": []map[string]any{
			{"key": "mentor", "username": "fxmnt" + suffix},
			{"key": "agent", "actorKind": "agent", "capabilities": []string{"mail.basic"}},
		},
		"steps": []map[string]any{
			{"op": "attach_agent", "agent": "agent", "mentor": "mentor", "label": "att"},
			{"op": "issue_attachment_token", "agent": "agent", "mentor": "mentor", "label": "att-token", "scopes": []string{"account:read"}, "expiresInDays": 7},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body %s)", create.status, create.body)
	}
	created := decode(t, create.body)
	runID := stringField(t, objectField(t, created, "run"), "id")
	if runID == "" {
		t.Fatalf("create response missing run id: %s", create.body)
	}
	cleanupRunsHTTP(t, pool, runID)

	handles := objectField(t, created, "handles")
	accounts := objectField(t, handles, "accounts")
	mentor := objectField(t, accounts, "mentor")
	agent := objectField(t, accounts, "agent")
	tokens := objectField(t, handles, "tokens")
	tok := objectField(t, tokens, "att-token")
	plain := stringField(t, tok, "plaintext")
	tokenID := stringField(t, tok, "id")
	prefix := stringField(t, tok, "prefix")
	if len(plain) != 48 || !strings.HasPrefix(plain, "hive_") {
		t.Fatalf("fixture attachment token plaintext = %q (len %d), want hive_ + 43 chars", plain, len(plain))
	}
	if prefix != plain[:12] {
		t.Fatalf("fixture attachment token prefix = %q, want %q", prefix, plain[:12])
	}
	attachments := objectField(t, handles, "attachments")
	att := objectField(t, attachments, "att")
	attID := stringField(t, att, "id")
	if attID == "" {
		t.Fatalf("create response missing attachment id: %s", create.body)
	}

	// Mentor browser session (accounts login -> hive exchange) triggers the
	// quick-access ensure/derive pass.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, stringField(t, mentor, "username"), stringField(t, mentor, "password"))
	exchangeHiveSession(t, mentorEnv, "/")
	quick := mentorEnv.do(t, http.MethodGet, "/api/agent-quick-access", "", nil)
	if quick.status != http.StatusOK {
		t.Fatalf("quick access status = %d, want 200 (body %s)", quick.status, quick.body)
	}
	items := arrayField(t, decode(t, quick.body), "items")
	if len(items) != 1 {
		t.Fatalf("quick access items = %d, want 1 (%s)", len(items), quick.body)
	}

	// Critical regression assertion first: the fixture plaintext must still
	// authenticate after quick access (old code rotates it and returns 401).
	authEnv := newTestEnv(t, pool, nil)
	me := authEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain)
	if me.status != http.StatusOK {
		t.Fatalf("fixture attachment token /api/auth/me after quick access = %d, want 200 (before the fix the legacy rotation invalidates the fixture plaintext; body %s)", me.status, me.body)
	}
	if got := stringField(t, objectField(t, decode(t, me.body), "account"), "username"); got != stringField(t, agent, "username") {
		t.Fatalf("fixture token authenticated as %q, want agent %q", got, stringField(t, agent, "username"))
	}

	// Quick access reuses the same derived plaintext (no rotation/issue).
	item := items[0].(map[string]any)
	if got := stringField(t, item, "quickLoginToken"); got != plain {
		t.Fatalf("quick access token = %q, want fixture plaintext %q (fixture and production derivations diverged)", got, plain)
	}
	if got := stringField(t, item, "quickLoginTokenPrefix"); got != prefix {
		t.Errorf("quick access prefix = %q, want fixture prefix %q", got, prefix)
	}
	if got := stringField(t, item, "agentAccountId"); got != stringField(t, agent, "id") {
		t.Errorf("quick access agentAccountId = %q, want %q", got, stringField(t, agent, "id"))
	}

	// The fixture token row stayed active with the same id; no legacy rotation.
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id=$1::uuid AND attachment_id=$2::uuid AND revoked_at IS NULL`, tokenID, attID); n != 1 {
		t.Errorf("fixture attachment token row active = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.rotate' AND meta->>'attachmentId'=$1`, attID); n != 0 {
		t.Errorf("quick access wrote %d legacy rotate audit rows for the fixture token, want 0", n)
	}

	// Cleanup via the admin API (two-phase, no mailboxes in this scenario).
	del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if del.status != http.StatusOK {
		t.Fatalf("cleanup status = %d, want 200 (body %s)", del.status, del.body)
	}
	if state := decode(t, del.body)["state"]; state != testfixture.StateCleaned {
		t.Errorf("cleanup state = %v, want %s", state, testfixture.StateCleaned)
	}
}
